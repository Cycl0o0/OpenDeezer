package scrobble

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

const (
	Private = iota
	LastFM
	ListenBrainz
)

const sharingFile = "listening.json"

// Each provider consent is specific to both a local Family profile and a
// provider account. A replacement credential never inherits a prior opt-in.
type preferences struct {
	Private   bool               `json:"private"`
	Providers map[string]consent `json:"providers,omitempty"`
}

type consent struct {
	Profile string `json:"profile"`
	Enabled bool   `json:"enabled"`
}

func loadPreferences() (preferences, error) {
	dir, err := config.Dir()
	if err != nil {
		return preferences{Private: true}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, sharingFile))
	if os.IsNotExist(err) {
		return preferences{}, nil
	}
	var v preferences
	if err != nil || json.Unmarshal(b, &v) != nil || strings.TrimSpace(string(b)) == "null" {
		return preferences{Private: true}, errors.New("cannot read listening settings")
	}
	return v, nil
}

// PrivateListening applies at startup even before queue replay or Discord IPC.
func PrivateListening() bool { v, _ := loadPreferences(); return v.Private }

func fingerprint(value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// Gate service reconfiguration on the profile which opted in. Including
// the provider name prevents an accidental cross-service identity match.
func (v preferences) consentFor(owner string, service int) (string, bool) {
	if owner == "" {
		return "", false
	}
	key := ""
	switch service {
	case LastFM:
		cfg := config.LoadLastfm()
		sess, ok := lastfm.LoadSession()
		if ok && cfg.HasKey() && cfg.Enabled {
			key = "lastfm/" + fingerprint(strings.ToLower(sess.Name))
		}
	case ListenBrainz:
		if token := config.ListenBrainzToken(); token != "" {
			key = "listenbrainz/" + fingerprint(token)
		}
	}
	if key == "" {
		return "", false
	}
	grant := v.Providers[key]
	if grant.Profile != "" && grant.Profile != owner {
		return "", false
	}
	return key, grant.Enabled && grant.Profile == owner
}

// Atomic rename protects readers from torn JSON, but two players could
// both read an unclaimed credential and start submitting as different
// profiles. Serialize the entire read, bind and publish operation on a
// separate inode. On contention leave sharing off until the next retry.
func lockPreferences() (*os.File, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return config.TryLockFile(filepath.Join(dir, sharingFile+".lock"))
}

// Terminal starts only after login. Existing terminal configurations already
// opt in explicitly, so bind them on first use, before any queue can drain.
func Terminal(profile string) (*lastfm.Scrobbler, *Player) {
	if profile == "" {
		return nil, nil
	}
	lock, err := lockPreferences()
	if err != nil {
		return nil, nil
	}
	defer func() { _ = lock.Close() }()
	v, err := loadPreferences()
	if err != nil || v.Private {
		return nil, nil
	}
	return v.workers(fingerprint(profile), true)
}

func (v preferences) workers(owner string, terminal bool) (*lastfm.Scrobbler, *Player) {
	var fm *lastfm.Scrobbler
	var lb *Player
	var fmKey, lbKey string
	cfg := config.LoadLastfm()
	var sess lastfm.Session
	if cfg.Enabled && cfg.HasKey() {
		if current, ok := lastfm.LoadSession(); ok {
			sess = current
			fmKey = "lastfm/" + fingerprint(strings.ToLower(sess.Name))
		}
	}
	token := config.ListenBrainzToken()
	if token != "" {
		lbKey = "listenbrainz/" + fingerprint(token)
	}
	if terminal {
		changed := false
		for _, key := range []string{fmKey, lbKey} {
			if key != "" && v.Providers[key].Profile == "" {
				if v.Providers == nil {
					v.Providers = make(map[string]consent)
				}
				v.Providers[key] = consent{owner, true}
				changed = true
			}
		}
		if changed && !v.save() {
			return nil, nil
		}
	}
	if fmKey != "" && v.Providers[fmKey] == (consent{owner, true}) {
		fm = lastfm.StartFor(cfg, sess)
	}
	if lbKey != "" && v.Providers[lbKey] == (consent{owner, true}) {
		lb = start(token, nil, time.Now)
	}
	return fm, lb
}

func (v preferences) save() bool {
	b, err := json.Marshal(v)
	return err == nil && config.WriteFile(sharingFile, string(b)) == nil
}

// Native owns one set of workers per signed-in engine. Sampling and settings
// transitions share a lock so an old snapshot cannot enter a fresh tracker.
// Call its methods without engine or playback locks held.
type Native struct {
	approval *lastFMApproval
	mu       sync.Mutex
	owner    string
	prefs    preferences
	sample   func() (lastfm.Play, discord.State)
	desktop  bool
	fm       *lastfm.Scrobbler
	lb       *Player
	presence discord.Presence
	stop     chan struct{}
}

func (n *Native) Bind(owner string, desktop bool, sample func() (lastfm.Play, discord.State)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stopLocked()
	n.owner, n.sample, n.desktop = fingerprint(owner), sample, desktop
	n.prefs, _ = n.currentPreferencesLocked()
	n.startLocked()
}

func (n *Native) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stopLocked()
	n.owner = ""
	n.sample = nil
}

func (n *Native) stopLocked() {
	n.cancelLastFMLocked()
	n.stopWorkersLocked()
}

// A local install pauses workers without consuming the approved session.
// Logout, profile changes and privacy switches still use stopLocked.
func (n *Native) stopWorkersLocked() {
	if n.stop != nil {
		close(n.stop)
		n.stop = nil
	}
	// Cancel both transports before waiting for either provider to save.
	var workers sync.WaitGroup
	if n.fm != nil {
		workers.Go(n.fm.Pause)
	}
	if n.lb != nil {
		workers.Go(n.lb.Close)
	}
	if n.presence != nil {
		n.presence.Close()
	}
	workers.Wait()
	n.fm, n.lb, n.presence = nil, nil, nil
}

func (n *Native) startLocked() {
	if n.owner == "" || n.prefs.Private || n.sample == nil {
		return
	}
	n.fm, n.lb = n.prefs.workers(n.owner, false)
	if n.desktop {
		if id := config.LoadDiscordAppID(); id != "" {
			n.presence = discord.New(id)
		}
	}
	if n.fm == nil && n.lb == nil && n.presence == nil {
		return
	}
	n.stop = make(chan struct{})
	go n.run(n.stop)
}

func (n *Native) run(stop chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			n.mu.Lock()
			if stop != n.stop {
				n.mu.Unlock()
				return
			}
			play, activity := n.sample()
			n.fm.Observe(play)
			n.lb.Observe(play)
			if n.presence != nil {
				n.presence.Update(activity)
			}
			n.mu.Unlock()
		}
	}
}

// A failed privacy save can leave this player paused even though the file
// still permits submission. Only an explicit Private=false may resume it.
func (n *Native) currentPreferencesLocked() (preferences, error) {
	settings, err := loadPreferences()
	settings.Private = settings.Private || n.prefs.Private
	return settings, err
}

// Setting returns -1 for an unconfigured service. No credential reaches a UI.
func (n *Native) Setting(option int) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	var on bool
	switch option {
	case Private:
		on = n.prefs.Private
	case LastFM, ListenBrainz:
		key, enabled := n.prefs.consentFor(n.owner, option)
		if key == "" {
			return -1
		}
		on = enabled
	default:
		return -1
	}
	if on {
		return 1
	}
	return 0
}

func (n *Native) Set(option int, on bool) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.owner == "" {
		return false
	}
	lock, err := lockPreferences()
	if err != nil {
		if option == Private && on || (option == LastFM || option == ListenBrainz) && !on {
			n.stopLocked()
			n.prefs.Private = true
		}
		return false
	}
	defer func() { _ = lock.Close() }()
	settings, err := n.currentPreferencesLocked()
	if err != nil {
		n.stopLocked()
		n.prefs = preferences{Private: true}
		return false
	}
	switch option {
	case Private:
		settings.Private = on
	case LastFM, ListenBrainz:
		key, _ := settings.consentFor(n.owner, option)
		if key == "" {
			return false
		}
		if settings.Providers == nil {
			settings.Providers = make(map[string]consent)
		}
		settings.Providers[key] = consent{n.owner, on}
	default:
		return false
	}
	return n.applyLocked(settings)
}

// ConnectListenBrainz is a write-only native credential path. Never expose a
// previously saved token to the UI or let a second profile claim its queue.
func (n *Native) ConnectListenBrainz(value string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.owner == "" {
		return false
	}
	token := config.NormalizeListenBrainzToken(value)
	if token == "" {
		return false
	}
	lock, err := lockPreferences()
	if err != nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	settings, err := n.currentPreferencesLocked()
	if err != nil {
		n.stopLocked()
		n.prefs = preferences{Private: true}
		return false
	}
	key := "listenbrainz/" + fingerprint(token)
	if previous := settings.Providers[key]; previous.Profile != "" && previous.Profile != n.owner {
		return false
	}
	if previous := config.ListenBrainzToken(); previous != "" {
		if k, _ := settings.consentFor(n.owner, ListenBrainz); k == "" {
			return false
		}
	}
	if settings.Providers == nil {
		settings.Providers = make(map[string]consent)
	}
	// Reserve an unbound token without enabling it. An interrupted or
	// failed credential write must neither authorize future playback nor
	// leave a terminal free to claim another profile's queue.
	if settings.Providers[key].Profile == "" {
		settings.Providers[key] = consent{n.owner, false}
		if !settings.save() {
			return false
		}
	}
	if config.SaveListenBrainzToken(token) != nil {
		return false
	}
	settings.Providers[key] = consent{n.owner, true}
	return n.applyLocked(settings)
}

func (n *Native) applyLocked(settings preferences) bool {
	n.stopLocked()
	n.prefs = settings
	if !settings.save() {
		n.prefs.Private = true
		return false
	}
	n.startLocked()
	return true
}
