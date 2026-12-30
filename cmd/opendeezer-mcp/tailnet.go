package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

// A player reached over HTTPS, such as one in a tailnet, is controlled only when
// the user listed its origin and paired with it:
//
//	opendeezer-mcp pair https://desk.example.ts.net:8443
//
// The agent picks among those origins. It can neither add one nor see or replace
// the session, which stays in a private file of this computer. The player ties the
// session to this device and forgets it after 12 hours or a restart.
const sessionFile = "mcp-sessions.json"

var sessionMu sync.Mutex // serializes read-modify-write of sessionFile

func isHTTPS(base string) bool { return strings.HasPrefix(base, "https://") }

// approvedOrigins are the HTTPS players the user listed: in tailnet.json or its
// environment variables, among the Connect peers, or as the default device.
func approvedOrigins(def string) ([]string, config.Tailnet, error) {
	cfg, err := config.LoadTailnet(nil)
	if err != nil {
		return nil, cfg, err
	}
	var out []string
	for _, raw := range slices.Concat([]string{def}, cfg.Peers, config.LoadPeers()) {
		e, err := endpoint.Parse(raw)
		if err == nil && e.Scheme == "https" && !slices.Contains(out, e.Origin()) {
			out = append(out, e.Origin())
		}
	}
	return out, cfg, nil
}

// loadSessions returns the sessions by origin. A missing or damaged file means none.
func loadSessions() map[string]string {
	all := map[string]string{}
	dir, err := config.Dir()
	if err != nil {
		return all
	}
	b, err := os.ReadFile(filepath.Join(dir, sessionFile))
	if err != nil || json.Unmarshal(b, &all) != nil || all == nil {
		return map[string]string{}
	}
	return all
}

func changeSessions(change func(map[string]string)) error {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	all := loadSessions()
	change(all)
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return config.WriteFile(sessionFile, string(b))
}

// newClient builds the client of a device. An HTTPS player gets the session the
// user paired for, and nothing else.
func newClient(base, token, account string) *control.Client {
	if !isHTTPS(base) {
		return control.NewClient(base, token, account)
	}
	c := control.NewClient(base, "", "")
	if s := loadSessions()[base]; s != "" {
		c.SetSession(s, func() {
			_ = changeSessions(func(all map[string]string) {
				if all[base] == s {
					delete(all, base)
				}
			})
		})
	}
	return c
}

func needsPairing(base string) error {
	return fmt.Errorf("%s is not paired: the user has to run \"opendeezer-mcp pair %s\" in a terminal on this computer and type the code the player shows, then select it again", base, base)
}

// pair is the "pair" command. The code comes from the user's terminal, never from
// the agent or the command line.
func pair(def, addr string, in io.Reader, out io.Writer) error {
	e, err := endpoint.Parse(addr)
	if err != nil || e.Scheme != "https" {
		return errors.New("give the player's full HTTPS address, such as https://desk.example.ts.net:8443")
	}
	approved, _, err := approvedOrigins(def)
	if err != nil {
		return err
	}
	if !slices.Contains(approved, e.Origin()) {
		return fmt.Errorf("add %s to the peers in tailnet.json first", e.Origin())
	}
	fmt.Fprintf(out, "Code shown by the player at %s: ", e.Origin())
	code, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && code == "" {
		return errors.New("no code")
	}
	session, err := control.NewClient(e.Origin(), "", "").Pair(code)
	if err != nil {
		return err
	}
	if err := changeSessions(func(all map[string]string) { all[e.Origin()] = session }); err != nil {
		return err
	}
	fmt.Fprintln(out, "Paired for at most 12 hours. An agent can now select this player.")
	return nil
}

// listedDevice is a row of list_devices. Paired is set for HTTPS players only.
type listedDevice struct {
	discovery.Device
	Paired *bool `json:"paired,omitempty"`
}

// listed are the approved HTTPS players. None is contacted: listing an address
// must not tell anybody about this computer.
func listed(origins []string) []listedDevice {
	var out []listedDevice
	sessions := loadSessions()
	for _, o := range origins {
		paired := sessions[o] != ""
		out = append(out, listedDevice{discovery.Device{Name: strings.TrimPrefix(o, "https://"), Addr: o}, &paired})
	}
	return out
}
