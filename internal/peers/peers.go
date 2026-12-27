// Package peers connects this device, as a controller, to OpenDeezer Connect hosts
// and remembers the ones it paired with. Every frontend shares it.
package peers

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

// file maps host:port to the session token that host issued. A token lives at
// most 12 hours and dies with the host process, so a stale one is normal.
const file = "peer-sessions.json"

var mu sync.Mutex // serializes read-modify-write of file

// Client returns a control client for the host at addr ("host", "host:port" or a
// URL). It sends the paired session when there is one, next to the caller's token
// and account id, and forgets a session the host no longer accepts.
func Client(addr, token, account string) *control.Client {
	base, hp := config.NormalizePeer(addr)
	c := control.NewClient(base, token, account)
	if s := session(hp); s != "" {
		c.SetSession(s, func() { forget(hp, s) })
	}
	return c
}

// Pair trades the 6-digit code shown on the host at addr for a session, and
// stores it for Client.
func Pair(addr, code string) error {
	base, hp := config.NormalizePeer(addr)
	if hp == "" {
		return errors.New("no device address")
	}
	s, err := control.NewClient(base, "", "").Pair(code)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	all := load()
	all[hp] = s
	return save(all)
}

// ForgetAll drops every stored session. Call it when the user logs out.
func ForgetAll() {
	mu.Lock()
	defer mu.Unlock()
	if len(load()) > 0 {
		_ = save(map[string]string{})
	}
}

func session(hp string) string {
	mu.Lock()
	defer mu.Unlock()
	return load()[hp]
}

// forget drops hp's session, unless pairing replaced it in the meantime.
func forget(hp, s string) {
	mu.Lock()
	defer mu.Unlock()
	all := load()
	if all[hp] == s {
		delete(all, hp)
		_ = save(all)
	}
}

// load returns the stored sessions; a missing or damaged file means none.
func load() map[string]string {
	all := map[string]string{}
	dir, err := config.Dir()
	if err != nil {
		return all
	}
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || json.Unmarshal(b, &all) != nil || all == nil {
		return map[string]string{}
	}
	return all
}

func save(all map[string]string) error {
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return config.WriteFile(file, string(b))
}
