// Package peers connects this device, as a controller, to OpenDeezer Connect hosts
// and remembers the ones it paired with. Every frontend shares it.
package peers

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

// file maps canonical origin to the session token that host issued. A token lives at
// most 12 hours and dies with the host process, so a stale one is normal.
const file = "peer-sessions.json"

// secureSessions has the sessions of HTTPS players, by canonical origin. They end with
// this process, unless KeepSecure was called.
var secureSessions = make(map[string]string)

var mu sync.Mutex // serializes read-modify-write of file, and guards routes and keep

var keep bool

// KeepSecure stores the sessions of HTTPS players in file too. It is for the phone and
// TV apps, whose process the system ends whenever it likes, and which no other app can
// read the files of: without it the player, maybe far away, would have to show a new
// code each time. The player accepts a session from the device that paired only, for at
// most 12 hours. Call it at the start. Devices with a Route need their sessions in memory.
func KeepSecure() {
	mu.Lock()
	defer mu.Unlock()
	keep = true
}

// inMemory reports whether base's session is one of secureSessions. Call it with mu held.
func inMemory(base string) bool { return !keep && strings.HasPrefix(base, "https://") }

// Dialer connects to the device behind an origin.
type Dialer = func(ctx context.Context, network, addr string) (net.Conn, error)

type route struct {
	owner string
	dial  Dialer
}

var routes = map[string]route{} // by canonical origin

// Route sends the connections to origin through dial instead of looking its name
// up. owner says which device and user had the name: when that changes, the
// session of the former one is dropped, so the new one never sees it.
func Route(origin, owner string, dial Dialer) {
	mu.Lock()
	defer mu.Unlock()
	if r, ok := routes[origin]; ok && r.owner != owner {
		delete(secureSessions, origin)
	}
	routes[origin] = route{owner, dial}
}

func newClient(base, token, account string) *control.Client {
	c := control.NewClient(base, token, account)
	mu.Lock()
	r, ok := routes[base]
	mu.Unlock()
	if ok {
		c.SetDialer(r.dial)
	}
	return c
}

// Client returns a control client for the host at addr ("host", "host:port" or a
// URL). It sends the paired session when there is one, next to the caller's token
// and account id, and forgets a session the host no longer accepts.
func Client(addr, token, account string) *control.Client {
	base, _ := config.NormalizePeer(addr)
	c := newClient(base, token, account)
	if s := session(base); s != "" {
		c.SetSession(s, func() { forget(base, s) })
	}
	return c
}

// Pair trades the 6-digit code shown on the host at addr for a session, and
// stores it for Client.
func Pair(addr, code string) error {
	base, _ := config.NormalizePeer(addr)
	if base == "" {
		return errors.New("no device address")
	}
	s, err := newClient(base, "", "").Pair(code)
	if err != nil {
		return err
	}
	return remember(base, s)
}

func remember(base, s string) error {
	mu.Lock()
	defer mu.Unlock()
	if inMemory(base) {
		secureSessions[base] = s
		return nil
	}
	all := load()
	all[base] = s
	return save(all)
}

// Paired reports whether there is a session for the device at addr. The device may
// have ended it meanwhile.
func Paired(addr string) bool {
	base, _ := config.NormalizePeer(addr)
	return session(base) != ""
}

// ForgetAll drops every stored session. Call it when the user logs out.
func ForgetAll() {
	mu.Lock()
	defer mu.Unlock()
	clear(secureSessions)
	if len(load()) > 0 {
		_ = save(map[string]string{})
	}
}

func session(hp string) string {
	mu.Lock()
	defer mu.Unlock()
	if inMemory(hp) {
		return secureSessions[hp]
	}
	return load()[hp]
}

// forget drops hp's session, unless pairing replaced it in the meantime.
func forget(hp, s string) {
	mu.Lock()
	defer mu.Unlock()
	if inMemory(hp) {
		if secureSessions[hp] == s {
			delete(secureSessions, hp)
		}
		return
	}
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
