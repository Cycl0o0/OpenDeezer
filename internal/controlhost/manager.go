// Package controlhost owns the listeners for one signed-in player. Each
// feature gets a fresh control.Server, including its pairing and event state.
package controlhost

import (
	"crypto/tls"
	"errors"
	"net"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

// ErrIngressConflict keeps the two kinds of hosting apart: legacy LAN and phone
// sockets have no verified ingress filter. Even a specific IP bind alone does not
// establish which interface a packet entered.
var ErrIngressConflict = errors.New("controlhost: disable LAN control and the phone web remote before enabling direct tailnet hosting, or disable tailnet hosting first")

type Feature int

const (
	Loopback Feature = iota
	LAN
	WebRemote
	Tailnet4
	Tailnet6
)

// Manager is ready to use as a zero value. Close is terminal so a delayed
// picker command cannot reopen a socket after logout.
type Manager struct {
	mu      sync.Mutex
	closed  bool
	servers map[Feature]*control.Server
}

// Start publishes a new server only after the bind succeeds. A failed
// replacement leaves all previously running listeners intact.
func (m *Manager) Start(feature Feature, s *control.Server) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return net.ErrClosed
	}
	switch feature {
	case Loopback:
		if !config.IsLoopbackAddr(s.Addr()) {
			return errors.New("controlhost: expected loopback address")
		}
	case LAN, WebRemote:
		if m.servers[Tailnet4] != nil || m.servers[Tailnet6] != nil {
			return ErrIngressConflict
		}
	default:
		return errors.New("controlhost: unknown feature")
	}
	for _, active := range m.servers {
		if active == s {
			return errors.New("controlhost: cannot share a server across listeners")
		}
	}
	ln, err := net.Listen("tcp", s.Addr())
	if err != nil {
		return err
	}
	if feature == Loopback && !config.IsLoopbackAddr(ln.Addr().String()) {
		_ = ln.Close()
		return errors.New("controlhost: expected loopback socket")
	}
	if err := s.StartOn(ln); err != nil {
		return err
	}
	m.publish(feature, s)
	return nil
}

// StartDirect takes ownership of a provider-bound TCP socket. Legacy listeners
// cannot be installed here. Stop both families before changing admission policy.
func (m *Manager) StartDirect(s *control.Server, ln net.Listener, cert func(*tls.ClientHelloInfo) (*tls.Certificate, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		_ = ln.Close()
		return net.ErrClosed
	}
	if m.servers[LAN] != nil || m.servers[WebRemote] != nil {
		_ = ln.Close()
		return ErrIngressConflict
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return errors.New("controlhost: expected provider TCP socket")
	}
	feature := Tailnet6
	if addr.IP.To4() != nil {
		feature = Tailnet4
	}
	if err := s.StartTLSOn(ln, cert); err != nil {
		return err
	}
	m.publish(feature, s)
	return nil
}

func (m *Manager) publish(feature Feature, s *control.Server) {
	if m.servers == nil {
		m.servers = make(map[Feature]*control.Server)
	}
	if old := m.servers[feature]; old != nil {
		old.Close()
	}
	m.servers[feature] = s
}

func (m *Manager) Stop(feature Feature) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.servers[feature]; s != nil {
		s.Close()
		delete(m.servers, feature)
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.stopAllLocked()
}

// StopAll closes the active profile while permitting a subsequent sign-in.
// The caller serializes this with feature toggles and client publication.
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopAllLocked()
}

func (m *Manager) stopAllLocked() {
	for feature, s := range m.servers {
		s.Close()
		delete(m.servers, feature)
	}
}

// RevokeGrants ends all remote access granted by the previous listener,
// including open pairing windows on a different socket.
func (m *Manager) RevokeGrants() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.RevokeGrants()
	}
}

// Server returns a snapshot. All listener changes go through the manager.
func (m *Manager) Server(feature Feature) *control.Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.servers[feature]
}

// StartControl retains the configured listener alongside optional features.
func (m *Manager) StartControl(s *control.Server) error {
	if config.IsLoopbackAddr(s.Addr()) {
		return m.Start(Loopback, s)
	}
	return m.Start(LAN, s)
}

func (m *Manager) NotifyStateChanged() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.NotifyStateChanged()
	}
}

func (m *Manager) NotifyFinished(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.NotifyFinished(id)
	}
}

// CheckDirect provides a clear conflict before requesting a public certificate.
// StartDirect repeats the check under the publication lock after preparation.
func (m *Manager) CheckDirect() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return net.ErrClosed
	}
	if m.servers[LAN] != nil || m.servers[WebRemote] != nil {
		return ErrIngressConflict
	}
	return nil
}

// StopOwned prevents an earlier monitor from stopping a replacement listener.
func (m *Manager) StopOwned(feature Feature, owner *control.Server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner != nil && m.servers[feature] == owner {
		owner.Close()
		delete(m.servers, feature)
	}
}
