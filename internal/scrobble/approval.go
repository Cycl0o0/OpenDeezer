package scrobble

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

// One attempt per player. Never hold the playback lock across provider calls.
type lastFMApproval struct {
	approved   *lastfm.Session
	staged     bool // this handle wrote the disabled provider session
	unlinkOnly bool
	id         string
	ctx        context.Context
	cancel     context.CancelFunc
	client     *lastfm.Client
	token      string
	busy       bool
}

// NewLastFMApproval reserves a handle before a UI queues network work.
// Rebinding even the same listener invalidates it via stopLocked.
func (n *Native) NewLastFMApproval(listener string) string {
	return n.newLastFMApproval(listener, false)
}

// NewLastFMDisconnect admits local removal while private listening stays on.
// The handle grants no permission to contact Last.fm.
func (n *Native) NewLastFMDisconnect(listener string) string {
	return n.newLastFMApproval(listener, true)
}

func (n *Native) newLastFMApproval(listener string, unlinkOnly bool) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if listener == "" || n.owner != fingerprint(listener) || (n.prefs.Private && !unlinkOnly) {
		return ""
	}
	n.cancelLastFMLocked()
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	a := &lastFMApproval{unlinkOnly: unlinkOnly, id: rand.Text(), ctx: ctx, cancel: cancel}
	n.approval = a
	context.AfterFunc(ctx, func() { n.CancelLastFM(a.id) })
	return a.id
}

func (n *Native) cancelLastFMLocked() {
	if a := n.approval; a != nil {
		n.approval = nil
		a.cancel()
	}
}

// CancelLastFM cannot dismiss a replacement screen's pending approval.
func (n *Native) CancelLastFM(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if a := n.approval; a != nil && a.id == id {
		n.cancelLastFMLocked()
	}
}

// LastFMURL requests a one-use browser URL with the listener's own API key.
// The API secret stays in memory until a successful exchange or cancellation.
func (n *Native) LastFMURL(id, key, secret string) string {
	return n.lastFMURL(id, &lastfm.Client{APIKey: strings.TrimSpace(key), Secret: strings.TrimSpace(secret)})
}

func (n *Native) lastFMURL(id string, api *lastfm.Client) string {
	n.mu.Lock()
	a := n.approval
	if a == nil || a.id != id || a.unlinkOnly || a.client != nil || a.ctx.Err() != nil {
		n.mu.Unlock()
		return ""
	}
	if config.CheckLastfmCredentials() != nil || api.APIKey == "" || api.Secret == "" || len(api.APIKey) > 256 || len(api.Secret) > 256 ||
		strings.ContainsAny(api.APIKey+api.Secret, " \r\n\t") {
		n.cancelLastFMLocked()
		n.mu.Unlock()
		return ""
	}
	a.client = api
	n.mu.Unlock()

	token, err := api.AuthToken(a.ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.approval != a {
		return ""
	}
	if err != nil || a.ctx.Err() != nil {
		n.cancelLastFMLocked()
		return ""
	}
	a.token = token
	return api.AuthURL(token)
}

// FinishLastFM returns 1 for connected, 0 while awaiting browser approval,
// -1 for a stale or busy request, -2 for failure and -3 for a profile conflict.
// -4 means retry local admission only. An approved token is never exchanged twice.
func (n *Native) FinishLastFM(id string) int {
	n.mu.Lock()
	a := n.approval
	if a == nil || a.id != id || (a.token == "" && a.approved == nil) || a.busy || a.ctx.Err() != nil {
		n.mu.Unlock()
		return -1
	}
	if a.approved == nil {
		a.busy = true
		n.mu.Unlock()
		sess, err := a.client.Session(a.ctx, a.token)
		n.mu.Lock()
		if n.approval != a || a.ctx.Err() != nil {
			n.mu.Unlock()
			return -1
		}
		a.busy = false
		if lastfm.TokenNotApproved(err) {
			n.mu.Unlock()
			return 0
		}
		if err != nil || strings.TrimSpace(sess.Name) == "" || strings.TrimSpace(sess.Key) == "" {
			n.cancelLastFMLocked()
			n.mu.Unlock()
			return -2
		}
		a.approved = &sess
		a.token = ""
	}
	defer n.mu.Unlock()
	result := n.installLastFMLocked(a)
	if result != -4 {
		n.cancelLastFMLocked()
	}
	return result
}

func (n *Native) installLastFMLocked(a *lastFMApproval) int {
	api, session := a.client, *a.approved
	lock, err := lockPreferences()
	if err != nil {
		return -4
	}
	defer func() { _ = lock.Close() }()
	settings, err := n.currentPreferencesLocked()
	if err != nil || settings.Private || n.owner == "" {
		return -2
	}

	key := "lastfm/" + fingerprint(strings.ToLower(session.Name))
	if grant := settings.Providers[key]; grant.Profile != "" && grant.Profile != n.owner {
		return -3
	}
	if config.CheckLastfmCredentials() != nil {
		return -2
	}
	// A retry after saving the session but before publishing consent may
	// finish only its own interrupted write. Never revive a removed grant,
	// overwrite another login, or match on the account name alone.
	stored, exists := lastfm.LoadSession()
	disabled := consent{n.owner, false}
	if a.staged {
		cfg := config.LoadLastfm()
		if !exists || stored != session || settings.Providers[key] != disabled ||
			cfg.APIKey != api.APIKey || cfg.APISecret != api.Secret {
			return -3
		}
	} else if exists {
		return -3
	}

	if settings.Providers == nil {
		settings.Providers = make(map[string]consent)
	}
	// Reserve the identity disabled before changing either credential file.
	// An interrupted install must not start a worker on the next launch.
	settings.Providers[key] = disabled
	if !settings.save() {
		return -4
	}
	n.stopWorkersLocked()
	defer n.startLocked()
	n.prefs = settings
	if !a.staged {
		if config.SaveLastfmCredentials(api.APIKey, api.Secret) != nil || lastfm.SaveSession(session) != nil {
			return -4
		}
		a.staged = true
	}
	if config.SaveLastfmEnabled(true) != nil {
		return -4
	}
	settings.Providers[key] = consent{n.owner, true}
	if !settings.save() {
		// settings and n.prefs share the map. Restore the persisted disabled
		// reservation before restarting other opted-in providers.
		settings.Providers[key] = disabled
		return -4
	}
	return 1
}

// LastFMName returns only the account explicitly linked by this listener.
// Keep the grant check even for disabled sessions and during private listening.
func (n *Native) LastFMName(listener string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if listener == "" || fingerprint(listener) != n.owner {
		return ""
	}
	sess, ok := lastfm.LoadSession()
	if !ok || n.prefs.Providers["lastfm/"+fingerprint(strings.ToLower(sess.Name))].Profile != n.owner {
		return ""
	}
	return sess.Name
}

// DisconnectLastFM consumes a fresh handle issued for the displaying listener.
// Drop the queue before releasing the account so a later login cannot inherit it.
func (n *Native) DisconnectLastFM(id, name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.approval
	if a == nil || a.id != id || !a.unlinkOnly || a.ctx.Err() != nil || name == "" || n.owner == "" {
		return false
	}
	n.cancelLastFMLocked()
	lock, err := lockPreferences()
	if err != nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	settings, err := n.currentPreferencesLocked()
	if err != nil || config.CheckLastfmCredentials() != nil {
		return false
	}
	key := "lastfm/" + fingerprint(strings.ToLower(name))
	sess, ok := lastfm.LoadSession()
	if !ok || sess.Name != name || settings.Providers[key].Profile != n.owner {
		return false
	}
	settings.Providers[key] = consent{n.owner, false}
	n.stopLocked()
	n.prefs = settings
	defer n.startLocked()
	if !settings.save() || config.RemoveLastfmCredentials() != nil || lastfm.ClearSession() != nil {
		return false
	}
	delete(settings.Providers, key)
	return settings.save()
}
