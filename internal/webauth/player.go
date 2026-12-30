// Package webauth owns authentication shared by OpenDeezer HTTP services.
package webauth

import (
	"crypto/sha256"
	"time"
)

// PlayerSessions belongs to one listener. The caller serializes access with
// pairing and owner changes. All streams for a grant share one done channel.
type PlayerSessions struct {
	grants    map[[sha256.Size]byte]*grant
	owner     string
	peers     map[[sha256.Size]byte]uint64
	nextEpoch uint64
}

type grant struct {
	revokeDigest [sha256.Size]byte
	peerDigest   [sha256.Size]byte
	id           string
	expiry       time.Time
	done         chan struct{}
	timer        *time.Timer
}

// CheckOwner also invalidates grants on logout or login from an anonymous host.
func (p *PlayerSessions) CheckOwner(owner string) {
	if p.owner != owner {
		p.Clear()
		p.owner = owner
	}
}

func (p *PlayerSessions) Add(token, id string, expiry time.Time) {
	p.AddBound(token, token, id, "", expiry)
}

// AddBound authenticates only the peer-bound key. Retain the digest of the
// raw bearer separately so the owner can still revoke by token or device id.
func (p *PlayerSessions) AddBound(keyMaterial, token, id, peer string, expiry time.Time) {
	if keyMaterial == "" || token == "" {
		return
	}
	now := time.Now()
	for key, g := range p.grants {
		if !now.Before(g.expiry) {
			p.remove(key)
		}
	}
	if !expiry.After(now) {
		return
	}
	if p.grants == nil {
		p.grants = make(map[[sha256.Size]byte]*grant)
	}
	key := sha256.Sum256([]byte(keyMaterial))
	if p.grants[key] != nil {
		p.remove(key)
	}
	g := &grant{revokeDigest: sha256.Sum256([]byte(token)), id: id, expiry: minTime(expiry, now.Add(12*time.Hour)), done: make(chan struct{})}
	if peer != "" {
		g.peerDigest = sha256.Sum256([]byte(peer))
	}
	g.timer = time.AfterFunc(time.Until(g.expiry), func() { close(g.done) })
	p.grants[key] = g
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Watch returns nil for invalid credentials. Expiry closes the channel even
// when the player is idle and no further HTTP requests arrive.
func (p *PlayerSessions) Watch(token string) <-chan struct{} {
	if token == "" {
		return nil
	}
	g := p.grants[sha256.Sum256([]byte(token))]
	if g == nil || !time.Now().Before(g.expiry) {
		return nil
	}
	return g.done
}

func (p *PlayerSessions) remove(key [sha256.Size]byte) {
	g := p.grants[key]
	delete(p.grants, key)
	// If Stop fails, the expiry callback owns the close.
	if g.timer.Stop() {
		close(g.done)
	}
}

func (p *PlayerSessions) Revoke(idOrToken string) {
	if idOrToken == "" {
		return
	}
	digest := sha256.Sum256([]byte(idOrToken))
	for key, g := range p.grants {
		if g.revokeDigest == digest || g.id == idOrToken {
			p.remove(key)
			return
		}
	}
}

func (p *PlayerSessions) Clear() {
	for key := range p.grants {
		p.remove(key)
	}
}

// PeerEpoch identifies a continuous enrollment. A controller removed
// and subsequently readmitted gets a new epoch even under the same name.
func (p *PlayerSessions) PeerEpoch(peer string) (uint64, bool) {
	if p.peers == nil || peer == "" {
		return 0, true
	}
	epoch, ok := p.peers[sha256.Sum256([]byte(peer))]
	return epoch, ok
}

// RetainPeers invalidates grants for former owners even when their controllers
// are idle. A later policy change cannot resurrect the old bearer.
func (p *PlayerSessions) RetainPeers(current []string) {
	allowed := make(map[[sha256.Size]byte]uint64, len(current))
	for _, peer := range current {
		if peer == "" {
			continue
		}
		key := sha256.Sum256([]byte(peer))
		epoch, ok := p.peers[key]
		if !ok {
			p.nextEpoch++
			epoch = p.nextEpoch
		}
		allowed[key] = epoch
	}
	p.peers = allowed
	for k, g := range p.grants {
		if g.peerDigest != ([sha256.Size]byte{}) && allowed[g.peerDigest] == 0 {
			p.remove(k)
		}
	}
}
