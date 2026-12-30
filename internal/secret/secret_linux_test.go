//go:build linux && !android

package secret

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// These tests run the backend against a fake Secret Service on a private bus
// started for the test. They never reach the keyring of whoever runs them.

const (
	fakeCollectionPath = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	errIsLocked        = "org.freedesktop.Secret.Error.IsLocked"
)

type fakeItem struct {
	attrs map[string]string
	label string
	value []byte
}

// fakeKeyring is an in-memory Secret Service with one collection.
type fakeKeyring struct {
	conn *dbus.Conn

	mu      sync.Mutex
	items   map[dbus.ObjectPath]*fakeItem
	seq     int
	locked  bool // the collection and everything in it
	dismiss bool // the user closes the unlock prompt instead of answering
	prompts int  // prompts actually shown
}

func (k *fakeKeyring) newPrompt() dbus.ObjectPath {
	k.seq++
	path := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/secrets/prompt/p%d", k.seq))
	_ = k.conn.Export(fakePrompt{k, path}, path, ssPrompt)
	return path
}

type fakeService struct{ k *fakeKeyring }

func (s fakeService) OpenSession(algorithm string, _ dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	if algorithm != "plain" {
		return dbus.MakeVariant(""), "/", dbus.MakeFailedError(errors.New("unsupported algorithm"))
	}
	return dbus.MakeVariant(""), "/org/freedesktop/secrets/session/s1", nil
}

func (s fakeService) SearchItems(attrs map[string]string) (unlocked, locked []dbus.ObjectPath, _ *dbus.Error) {
	s.k.mu.Lock()
	defer s.k.mu.Unlock()
	found := []dbus.ObjectPath{}
	for path, item := range s.k.items {
		if reflect.DeepEqual(item.attrs, attrs) {
			found = append(found, path)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i] < found[j] })
	if s.k.locked {
		return []dbus.ObjectPath{}, found, nil
	}
	return found, []dbus.ObjectPath{}, nil
}

func (s fakeService) Unlock(objects []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	s.k.mu.Lock()
	defer s.k.mu.Unlock()
	if !s.k.locked {
		return objects, noPrompt, nil
	}
	return []dbus.ObjectPath{}, s.k.newPrompt(), nil
}

type fakePrompt struct {
	k    *fakeKeyring
	path dbus.ObjectPath
}

func (p fakePrompt) Prompt(string) *dbus.Error {
	p.k.mu.Lock()
	p.k.prompts++
	dismissed := p.k.dismiss
	if !dismissed {
		p.k.locked = false
	}
	p.k.mu.Unlock()
	go func() { _ = p.k.conn.Emit(p.path, ssPrompt+".Completed", dismissed, dbus.MakeVariant("")) }()
	return nil
}

func (p fakePrompt) Dismiss() *dbus.Error { return nil }

type fakeCollection struct{ k *fakeKeyring }

func (c fakeCollection) CreateItem(props map[string]dbus.Variant, sec ssSecret, replace bool) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	c.k.mu.Lock()
	defer c.k.mu.Unlock()
	if c.k.locked {
		return "/", noPrompt, &dbus.Error{Name: errIsLocked}
	}
	attrs, _ := props[ssItem+".Attributes"].Value().(map[string]string)
	label, _ := props[ssItem+".Label"].Value().(string)
	if replace {
		for path, item := range c.k.items {
			if reflect.DeepEqual(item.attrs, attrs) {
				item.label, item.value = label, sec.Value
				return path, noPrompt, nil
			}
		}
	}
	c.k.seq++
	path := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/secrets/collection/test/%d", c.k.seq))
	c.k.items[path] = &fakeItem{attrs: attrs, label: label, value: sec.Value}
	_ = c.k.conn.Export(fakeItemObject{c.k, path}, path, ssItem)
	return path, noPrompt, nil
}

type fakeProperties struct{ k *fakeKeyring }

func (p fakeProperties) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if iface != ssCollection || name != "Locked" {
		return dbus.MakeVariant(""), dbus.MakeFailedError(errors.New("no such property"))
	}
	p.k.mu.Lock()
	defer p.k.mu.Unlock()
	return dbus.MakeVariant(p.k.locked), nil
}

type fakeItemObject struct {
	k    *fakeKeyring
	path dbus.ObjectPath
}

func (i fakeItemObject) GetSecret(session dbus.ObjectPath) (ssSecret, *dbus.Error) {
	i.k.mu.Lock()
	defer i.k.mu.Unlock()
	item := i.k.items[i.path]
	if i.k.locked || item == nil {
		return ssSecret{Session: session, Parameters: []byte{}, Value: []byte{}}, &dbus.Error{Name: errIsLocked}
	}
	return ssSecret{Session: session, Parameters: []byte{}, Value: item.value, ContentType: "text/plain"}, nil
}

func (i fakeItemObject) Delete() (dbus.ObjectPath, *dbus.Error) {
	i.k.mu.Lock()
	defer i.k.mu.Unlock()
	delete(i.k.items, i.path)
	_ = i.k.conn.Export(nil, i.path, ssItem)
	return noPrompt, nil
}

// startBus runs a private session bus for the test and points the process at
// it, so nothing below can reach the real session bus.
func startBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon to run a private bus with")
	}
	// A short path: socket addresses are length-limited.
	dir, err := os.MkdirTemp("/tmp", "odbus")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "bus")
	addr := "unix:path=" + sock
	cmd := exec.Command(daemon, "--session", "--nofork", "--address="+addr)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		t.Skipf("dbus-daemon did not start: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
	})
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	for i := 0; i < 250; i++ {
		if _, err := os.Stat(sock); err == nil {
			return addr
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Skip("the private bus did not come up")
	return ""
}

// startKeyring serves a fake Secret Service on the private bus.
func startKeyring(t *testing.T) *fakeKeyring {
	t.Helper()
	addr := startBus(t)
	conn, err := dbus.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Auth(nil); err != nil {
		t.Fatal(err)
	}
	if err := conn.Hello(); err != nil {
		t.Fatal(err)
	}
	k := &fakeKeyring{conn: conn, items: map[dbus.ObjectPath]*fakeItem{}}
	for _, err := range []error{
		conn.Export(fakeService{k}, ssPath, ssService),
		conn.Export(fakeCollection{k}, fakeCollectionPath, ssCollection),
		conn.Export(fakeProperties{k}, fakeCollectionPath, dbusProps),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	reply, err := conn.RequestName(ssBus, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("could not own %s: %v (%d)", ssBus, err, reply)
	}
	return k
}

func TestSecretServiceRoundTrip(t *testing.T) {
	k := startKeyring(t)
	s := secretService{service: "opendeezer"}

	if _, err := s.Get("arl"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get before Set: %v, want ErrNotFound", err)
	}
	if err := s.Set("arl", "first-value"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("arl"); err != nil || got != "first-value" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if err := s.Set("arl", "second value, é\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("arl"); err != nil || got != "second value, é\n" {
		t.Fatalf("Get after replacing = %q, %v", got, err)
	}

	k.mu.Lock()
	if len(k.items) != 1 {
		t.Errorf("%d items after replacing, want 1", len(k.items))
	}
	for _, item := range k.items {
		want := map[string]string{"service": "opendeezer", "username": "arl"}
		if !reflect.DeepEqual(item.attrs, want) {
			t.Errorf("attributes = %v, want %v", item.attrs, want)
		}
		if item.label != "OpenDeezer (arl)" {
			t.Errorf("label = %q", item.label)
		}
	}
	k.mu.Unlock()

	// Another key is another item.
	if _, err := s.Get("other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get of another key: %v, want ErrNotFound", err)
	}

	if err := s.Delete("arl"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("arl"); err != nil {
		t.Fatalf("Delete of a missing key: %v", err)
	}
	if _, err := s.Get("arl"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete: %v, want ErrNotFound", err)
	}
}

func TestSecretServiceQuietNeverPrompts(t *testing.T) {
	k := startKeyring(t)
	s := secretService{service: "opendeezer"}
	if err := s.Set("arl", "value"); err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	k.locked = true
	k.mu.Unlock()

	q := Quiet(s)
	if _, err := q.Get("arl"); !errors.Is(err, ErrLocked) {
		t.Errorf("quiet Get on a locked keyring: %v, want ErrLocked", err)
	}
	if err := q.Set("arl", "other"); !errors.Is(err, ErrLocked) {
		t.Errorf("quiet Set on a locked keyring: %v, want ErrLocked", err)
	}
	if err := q.Delete("arl"); !errors.Is(err, ErrLocked) {
		t.Errorf("quiet Delete on a locked keyring: %v, want ErrLocked", err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.prompts != 0 {
		t.Errorf("%d prompts were shown", k.prompts)
	}
	for _, item := range k.items {
		if string(item.value) != "value" {
			t.Error("the locked item was changed")
		}
	}
}

func TestSecretServiceUnlocksThroughThePrompt(t *testing.T) {
	k := startKeyring(t)
	s := secretService{service: "opendeezer"}
	if err := s.Set("arl", "value"); err != nil {
		t.Fatal(err)
	}

	k.mu.Lock()
	k.locked = true
	k.mu.Unlock()
	if got, err := s.Get("arl"); err != nil || got != "value" {
		t.Fatalf("Get through the prompt = %q, %v", got, err)
	}

	k.mu.Lock()
	k.locked = true
	k.mu.Unlock()
	if err := s.Set("arl", "newer"); err != nil {
		t.Fatalf("Set through the prompt: %v", err)
	}
	if got, err := s.Get("arl"); err != nil || got != "newer" {
		t.Fatalf("Get = %q, %v", got, err)
	}

	k.mu.Lock()
	if k.prompts != 2 {
		t.Errorf("%d prompts shown, want 2", k.prompts)
	}
	k.locked, k.dismiss = true, true
	k.mu.Unlock()
	if _, err := s.Get("arl"); !errors.Is(err, ErrLocked) {
		t.Errorf("Get after the prompt was dismissed: %v, want ErrLocked", err)
	}
	if err := s.Set("arl", "refused"); !errors.Is(err, ErrLocked) {
		t.Errorf("Set after the prompt was dismissed: %v, want ErrLocked", err)
	}
}

func TestSecretServiceUnavailable(t *testing.T) {
	s := secretService{service: "opendeezer"}

	t.Run("no keyring on the bus", func(t *testing.T) {
		startBus(t)
		if _, err := s.Get("arl"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Get: %v, want ErrUnavailable", err)
		}
		if err := s.Set("arl", "value"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Set: %v, want ErrUnavailable", err)
		}
		if err := s.Delete("arl"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Delete: %v, want ErrUnavailable", err)
		}
	})

	t.Run("no bus", func(t *testing.T) {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "absent"))
		if _, err := s.Get("arl"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Get: %v, want ErrUnavailable", err)
		}
		if err := s.Set("arl", "value"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Set: %v, want ErrUnavailable", err)
		}
	})
}
