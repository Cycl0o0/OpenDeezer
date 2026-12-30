package peers

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

func FuzzPickerOrigin(f *testing.F) {
	for _, s := range []string{"https://Player.Example./", "[::1]:7654", "fd7a::a", "https://[::1]:8443", "host", "http://user@host"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, err := ParseEndpoint(s)
		if err != nil {
			return
		}
		base, addr := config.NormalizePeer(s)
		again, err := ParseEndpoint(addr)
		if err != nil || again != e || base != e.Origin() {
			t.Fatalf("%q -> %q -> %+v", s, addr, again)
		}
	})
}

func TestOriginBoundaries(t *testing.T) {
	for _, s := range []string{"https://u@h", "https://h?", "h#", "h/path", "h:0", "h:65536", "https://::1", "[host]", "https://[::1%25lo0]", "127.1", "0x7f000001", "0x7f.0.0.1", "https://h:", "h//", "https://h/%2f"} {
		if _, err := ParseEndpoint(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	t.Setenv("OPENDEEZER_CONNECT_PEERS", "https://Desk.Example.,https://[::1]:8443,lan")
	useTempConfig(t)
	if got := config.PeerHostPorts(); len(got) != 1 || got[0] != "lan:7654" {
		t.Fatal(got)
	}
	if base, addr := config.NormalizePeer("https://Desk.Example./"); base != "https://desk.example:443" || addr != base {
		t.Fatal(base, addr)
	}
}

func TestHTTPSPickerSessions(t *testing.T) {
	useTempConfig(t)
	origin, addr := config.NormalizePeer("https://desk:7654")
	if err := save(map[string]string{origin: "stale", addr[len("https://"):]: "legacy", "http://" + addr[len("https://"):]: "lan"}); err != nil {
		t.Fatal(err)
	}
	if err := remember(origin, "secure"); err != nil {
		t.Fatal(err)
	}
	defer ForgetAll()
	if load()[origin] == "secure" {
		t.Fatal("saved secure grant to disk")
	}
	if session(origin) != "secure" || session("http://"+addr[len("https://"):]) != "lan" {
		t.Fatal("session crossed origins")
	}

	KeepSecure()
	defer func() { keep = false }()
	if err := remember(origin, "kept"); err != nil {
		t.Fatal(err)
	}
	if load()[origin] != "kept" || session(origin) != "kept" {
		t.Fatal("not there after a restart")
	}
	forget(origin, "kept")
	if session(origin) != "" || session("http://"+addr[len("https://"):]) != "lan" {
		t.Fatal("forgot the wrong one")
	}
	_ = remember(origin, "kept")
	if ForgetAll(); len(load()) != 0 {
		t.Fatal("left after signing out")
	}
}
