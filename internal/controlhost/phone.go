package controlhost

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

// EnablePhone opens a pairing-only LAN port. The caller serializes feature
// toggles with changes to the signed-in client used by build.
func (m *Manager) EnablePhone(build func(control.Config) *control.Server) error {
	s := m.Server(WebRemote)
	if s == nil {
		s = build(control.Config{Addr: "0.0.0.0:0", WebRemote: true})
		if err := m.Start(WebRemote, s); err != nil {
			return err
		}
	}
	if s.EnablePairing() == "" {
		m.Stop(WebRemote)
		return errors.New("controlhost: could not generate phone code")
	}
	return nil
}

// OpenConnectWindow gives native settings a separate code for strict LAN
// Connect. Never expose the configured control token on the phone listener.
func (m *Manager) OpenConnectWindow() {
	if lan := m.Server(LAN); lan != nil && lan.RequiresConnectCode() {
		lan.EnableConnectPairing()
	}
}

func (m *Manager) ConnectCode() string {
	if lan := m.Server(LAN); lan != nil {
		return lan.PairingCode()
	}
	return ""
}

func (m *Manager) StopPhone() {
	m.Stop(WebRemote)
	if lan := m.Server(LAN); lan != nil {
		lan.CancelConnectWindow()
	}
}

// SetRequirePairing applies strict Connect mode to the current native hosts.
// Settings can change while the phone code is already on screen.
func (m *Manager) SetRequirePairing(on bool) {
	if local := m.Server(Loopback); local != nil {
		local.SetRequirePairing(on)
	}
	if lan := m.Server(LAN); lan != nil {
		lan.SetRequirePairing(on)
		if !on {
			lan.CancelConnectWindow()
		} else if m.Server(WebRemote) != nil {
			m.OpenConnectWindow()
		}
	}
}
