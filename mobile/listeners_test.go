package odmobile

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestNativePhoneConnectAndLoopback(t *testing.T) {
	resetControlGlobals()
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	if err := config.SaveControlToken(""); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "")
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "1")
	c := deezer.New("test")
	mu.Lock()
	previous := client
	client = c
	mu.Unlock()
	t.Cleanup(func() {
		WebRemoteSetEnabled(0)
		ConnectHostSetEnabled(0)
		hosts.Stop(controlhost.Loopback)
		resetControlGlobals()
		mu.Lock()
		client = previous
		mu.Unlock()
	})
	local := startControlServer(control.Config{Addr: "127.0.0.1:0", Token: "secret"}, c, false)
	if local == nil {
		t.Fatal("no loopback")
	}
	lan := mobileEnsureLANServer()
	if lan == nil {
		t.Fatal("no Connect")
	}
	WebRemoteSetEnabled(1)
	phone := hosts.Server(controlhost.WebRemote)
	if phone == nil || phone == lan || phone == local {
		t.Fatal("phone listener missing or shared")
	}
	if _, err := control.NewClient("http://127.0.0.1:"+portForTest(t, phone), "secret", "").Status(); err == nil {
		t.Fatal("accepted loopback token on phone listener")
	}
	browser := control.NewClient("http://127.0.0.1:"+portForTest(t, phone), "", "")
	if _, err := browser.Pair(phone.PairingCode()); err != nil {
		t.Fatal(err)
	}
	var info struct {
		Enabled           bool
		Code, ConnectCode string
	}
	if err := json.Unmarshal([]byte(WebRemoteInfo()), &info); err != nil || !info.Enabled || info.Code != "" || info.ConnectCode == "" {
		t.Fatal("consuming phone code hid listener or Connect code")
	}
	native := control.NewClient("http://127.0.0.1:"+portForTest(t, lan), "", "")
	code := hosts.ConnectCode()
	if code == "" {
		t.Fatalf("missing strict LAN code: strict=%v same=%t token=%t", config.LoadControl().RequirePairing, lan.RequiresConnectCode(), config.LoadControl().Token != "")
	}
	token, err := native.Pair(code)
	if err != nil {
		t.Fatal(err)
	}
	native.SetSession(token, nil)
	WebRemoteSetEnabled(0)
	assertPortClosed(t, phone)
	if _, err := native.Status(); err != nil {
		t.Fatalf("native grant lost: %v", err)
	}
	WebRemoteSetEnabled(1)
	phone = hosts.Server(controlhost.WebRemote)
	ConnectHostSetEnabled(0)
	assertPortClosed(t, lan)
	if !mobileServerListening(phone) {
		t.Fatal("Connect off closed phone")
	}
	WebRemoteSetEnabled(0)
	assertPortClosed(t, phone)
	if _, err := control.NewClient("http://"+local.Addr(), "secret", "").Status(); err != nil {
		t.Fatal(err)
	}
}

func portForTest(t *testing.T, s *control.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func assertPortClosed(t *testing.T, s *control.Server) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+portForTest(t, s), time.Second)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("orphaned socket at %s", s.Addr())
	}
}

func TestListenerReloginAndLogoutWithStreams(t *testing.T) {
	resetControlGlobals()
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "")
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "1")
	if err := config.SaveControlToken(""); err != nil {
		t.Fatal(err)
	}
	previous := curClient()
	publish := func(c *deezer.Client) {
		mu.Lock()
		client = c
		mu.Unlock()
	}
	t.Cleanup(func() { resetControlGlobals(); publish(previous) })
	old := deezer.New("old")
	publish(old)
	local := startControlServer(control.Config{Addr: "127.0.0.1:0", Token: "secret"}, old, false)
	if local == nil {
		t.Fatal("missing local API")
	}
	localAddr := local.Addr()
	lan := mobileEnsureLANServer()
	if lan == nil {
		t.Fatal("missing dynamic LAN")
	}
	WebRemoteSetEnabled(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	open := func(s *control.Server) <-chan control.State {
		t.Helper()
		if s == nil || s.PairingCode() == "" {
			t.Fatal("no active code")
		}
		rc := control.NewClient("http://127.0.0.1:"+portForTest(t, s), "", "")
		token, err := rc.Pair(s.PairingCode())
		if err != nil {
			t.Fatal(err)
		}
		rc.SetSession(token, nil)
		events, err := rc.Events(ctx)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case _, ok := <-events:
			if !ok {
				t.Fatal("stream ended before transition")
			}
		case <-time.After(time.Second):
			t.Fatal("missing initial state")
		}
		return events
	}
	closed := func(events <-chan control.State) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case _, ok := <-events:
				if !ok {
					return
				}
			case <-deadline:
				t.Fatal("previous session still streaming")
			}
		}
	}
	phone := hosts.Server(controlhost.WebRemote)
	phoneEvents, lanEvents := open(phone), open(lan)
	hosts.RevokeGrants()
	closed(phoneEvents)
	closed(lanEvents)
	WebRemoteSetEnabled(1)
	phoneEvents, lanEvents = open(phone), open(lan)
	fresh := deezer.New("fresh")
	publish(fresh)
	refreshControlServer(fresh)
	closed(phoneEvents)
	closed(lanEvents)
	if hosts.Server(controlhost.WebRemote) != nil || hosts.Server(controlhost.LAN) == lan || hosts.Server(controlhost.LAN) == nil {
		t.Fatal("incorrect listener ownership after login")
	}
	if _, err := control.NewClient("http://"+localAddr, "secret", "").Status(); err != nil {
		t.Fatal(err)
	}
	WebRemoteSetEnabled(1)
	phone = hosts.Server(controlhost.WebRemote)
	phoneEvents = open(phone)
	lan = hosts.Server(controlhost.LAN)
	Logout()
	closed(phoneEvents)
	assertPortClosed(t, phone)
	assertPortClosed(t, lan)
	assertPortClosed(t, local)
}
