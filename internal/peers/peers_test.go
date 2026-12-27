package peers

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

func startHost(t *testing.T) *control.Server {
	t.Helper()
	s := control.New(control.Config{Addr: "127.0.0.1:0", SameAccountOnly: true},
		func() control.State { return control.State{State: "playing"} },
		func() control.Account { return control.Account{UserID: "42"} }, control.Commands{}, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func useTempConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	return dir
}

func TestPairStoresAndForgetsSession(t *testing.T) {
	dir := useTempConfig(t)
	host := startHost(t)
	if _, err := Client(host.Addr(), "", "").Status(); err == nil {
		t.Fatal("the host must refuse an unpaired controller")
	}
	if err := Pair(host.Addr(), "000"); err == nil {
		t.Fatal("a wrong code must fail")
	}
	if err := Pair(host.Addr(), host.EnablePairing()); err != nil {
		t.Fatal(err)
	}
	// A new client, as after a restart of the controller.
	if _, err := Client("http://"+host.Addr()+"/", "", "").Status(); err != nil {
		t.Fatalf("paired: %v", err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, file): 0o600} {
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", path, fi.Mode().Perm(), err, want)
			}
		}
	}
	host.DisablePairing() // revokes every session
	if _, err := Client(host.Addr(), "", "").Status(); err == nil {
		t.Fatal("a revoked session must fail")
	}
	if s := session(host.Addr()); s != "" {
		t.Fatal("the revoked session is still stored")
	}
}

func TestSessionGoesOnlyToItsHost(t *testing.T) {
	useTempConfig(t)
	a, b := startHost(t), startHost(t)
	if err := Pair(a.Addr(), a.EnablePairing()); err != nil {
		t.Fatal(err)
	}
	if session(b.Addr()) != "" {
		t.Fatal("host b got host a's session")
	}
	ForgetAll()
	if session(a.Addr()) != "" {
		t.Fatal("ForgetAll kept a session")
	}
}

func TestDamagedStoreMeansNoSession(t *testing.T) {
	useTempConfig(t)
	for _, content := range []string{"{", "null", "[]"} {
		if err := config.WriteFile(file, content); err != nil {
			t.Fatal(err)
		}
		if s := session("h:1"); s != "" {
			t.Errorf("%q: session %q", content, s)
		}
	}
}
