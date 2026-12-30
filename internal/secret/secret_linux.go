//go:build linux && !android

package secret

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// The Secret Service API, as GNOME Keyring, KWallet and KeePassXC serve it on
// the session bus. It is what libsecret talks to; going through the D-Bus
// module the app already has keeps a C library out of the build.
const (
	ssBus        = "org.freedesktop.secrets"
	ssPath       = dbus.ObjectPath("/org/freedesktop/secrets")
	ssService    = "org.freedesktop.Secret.Service"
	ssCollection = "org.freedesktop.Secret.Collection"
	ssItem       = "org.freedesktop.Secret.Item"
	ssPrompt     = "org.freedesktop.Secret.Prompt"
	dbusProps    = "org.freedesktop.DBus.Properties"

	// noPrompt is the path the service returns when nothing has to be asked.
	noPrompt = dbus.ObjectPath("/")

	// callTimeout bounds one method call.
	callTimeout = 10 * time.Second
	// promptTimeout is how long the user gets to answer an unlock dialog.
	promptTimeout = 90 * time.Second
)

// ssCollections are where a new item may go, in order of preference: the
// collection the user made the default, then the one unlocked at login.
var ssCollections = []dbus.ObjectPath{
	"/org/freedesktop/secrets/aliases/default",
	"/org/freedesktop/secrets/collection/login",
}

// secretService stores items in the user's keyring.
type secretService struct {
	service string
	silent  bool // never show an unlock prompt
}

func osStore() Store { return secretService{service: service} }

func (s secretService) Quiet() Store {
	s.silent = true
	return s
}

// ssSecret is the Secret struct of the API: (oayays).
type ssSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// ssSession is one private bus connection with an open Secret Service session.
// Closing the connection ends the session and drops any prompt left unanswered.
type ssSession struct {
	conn   *dbus.Conn
	path   dbus.ObjectPath
	silent bool
}

// attrs are the lookup attributes of the item saved under key. The names match
// what other keyring clients use, so `secret-tool lookup service opendeezer
// username <key>` finds it.
func (s secretService) attrs(key string) map[string]string {
	return map[string]string{"service": s.service, "username": key}
}

func (s secretService) open() (*ssSession, error) {
	// No auto-start: a machine without a session bus has no keyring to reach,
	// and launching a bus for it would leave a stray daemon behind.
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, fmt.Errorf("%w: no session bus", ErrUnavailable)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: no session bus", ErrUnavailable)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: no session bus", ErrUnavailable)
	}
	se := &ssSession{conn: conn, silent: s.silent}
	// "plain" sends values as they are. The session bus is a local socket only
	// this user can open, and any of the user's programs may ask the keyring
	// for the value anyway.
	var out dbus.Variant
	if err := se.call(ssPath, ssService+".OpenSession", "plain", dbus.MakeVariant("")).Store(&out, &se.path); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: no Secret Service on the session bus", ErrUnavailable)
	}
	return se, nil
}

func (se *ssSession) close() { _ = se.conn.Close() }

func (se *ssSession) call(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return se.conn.Object(ssBus, path).CallWithContext(ctx, method, 0, args...)
}

// search returns the items saved with attrs, split by whether they can be read
// right now.
func (se *ssSession) search(attrs map[string]string) (unlocked, locked []dbus.ObjectPath, err error) {
	err = se.call(ssPath, ssService+".SearchItems", attrs).Store(&unlocked, &locked)
	return unlocked, locked, failure("search", err)
}

// unlock opens the given items or collections, asking the user if it must.
func (se *ssSession) unlock(objects []dbus.ObjectPath) error {
	var opened []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := se.call(ssPath, ssService+".Unlock", objects).Store(&opened, &prompt); err != nil {
		return failure("unlock", err)
	}
	return se.answer(prompt)
}

// answer shows the prompt the service asked for and waits until the user is
// done with it. A quiet session does not show it and reports ErrLocked.
func (se *ssSession) answer(prompt dbus.ObjectPath) error {
	if prompt == noPrompt || prompt == "" {
		return nil
	}
	if se.silent {
		return ErrLocked
	}
	done := make(chan *dbus.Signal, 4)
	se.conn.Signal(done)
	defer se.conn.RemoveSignal(done)
	if err := se.conn.AddMatchSignal(dbus.WithMatchObjectPath(prompt), dbus.WithMatchInterface(ssPrompt)); err != nil {
		return failure("prompt", err)
	}
	if err := se.call(prompt, ssPrompt+".Prompt", "").Err; err != nil {
		return failure("prompt", err)
	}
	timeout := time.NewTimer(promptTimeout)
	defer timeout.Stop()
	for {
		select {
		case sig, ok := <-done:
			if !ok || sig == nil {
				return fmt.Errorf("%w: the session bus went away", ErrUnavailable)
			}
			if sig.Path != prompt || sig.Name != ssPrompt+".Completed" {
				continue
			}
			if len(sig.Body) > 0 {
				if dismissed, _ := sig.Body[0].(bool); dismissed {
					return ErrLocked
				}
			}
			return nil
		case <-timeout.C:
			se.conn.Object(ssBus, prompt).Call(ssPrompt+".Dismiss", dbus.FlagNoReplyExpected)
			return ErrLocked
		}
	}
}

// collection returns an unlocked collection to create an item in.
func (se *ssSession) collection() (dbus.ObjectPath, error) {
	for _, path := range ssCollections {
		var locked dbus.Variant
		if err := se.call(path, dbusProps+".Get", ssCollection, "Locked").Store(&locked); err != nil {
			continue // this keyring has no such collection
		}
		if isLocked, _ := locked.Value().(bool); isLocked {
			if err := se.unlock([]dbus.ObjectPath{path}); err != nil {
				return "", err
			}
		}
		return path, nil
	}
	return "", fmt.Errorf("%w: the keyring has no default collection", ErrUnavailable)
}

func (s secretService) Get(key string) (string, error) {
	se, err := s.open()
	if err != nil {
		return "", err
	}
	defer se.close()
	items, locked, err := se.search(s.attrs(key))
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		if len(locked) == 0 {
			return "", ErrNotFound
		}
		if err := se.unlock(locked); err != nil {
			return "", err
		}
		items = locked
	}
	var sec ssSecret
	if err := se.call(items[0], ssItem+".GetSecret", se.path).Store(&sec); err != nil {
		return "", failure("read", err)
	}
	return string(sec.Value), nil
}

func (s secretService) Set(key, value string) error {
	se, err := s.open()
	if err != nil {
		return err
	}
	defer se.close()
	coll, err := se.collection()
	if err != nil {
		return err
	}
	props := map[string]dbus.Variant{
		ssItem + ".Label":      dbus.MakeVariant("OpenDeezer (" + key + ")"),
		ssItem + ".Attributes": dbus.MakeVariant(s.attrs(key)),
	}
	sec := ssSecret{
		Session:     se.path,
		Parameters:  []byte{},
		Value:       []byte(value),
		ContentType: "text/plain; charset=utf8",
	}
	var item, prompt dbus.ObjectPath
	// replace=true: an item with the same attributes is overwritten.
	if err := se.call(coll, ssCollection+".CreateItem", props, sec, true).Store(&item, &prompt); err != nil {
		return failure("write", err)
	}
	return se.answer(prompt)
}

func (s secretService) Delete(key string) error {
	se, err := s.open()
	if err != nil {
		return err
	}
	defer se.close()
	items, locked, err := se.search(s.attrs(key))
	if err != nil {
		return err
	}
	if len(locked) > 0 {
		if err := se.unlock(locked); err != nil {
			return err
		}
		items = append(items, locked...)
	}
	for _, item := range items {
		var prompt dbus.ObjectPath
		if err := se.call(item, ssItem+".Delete").Store(&prompt); err != nil {
			return failure("delete", err)
		}
		if err := se.answer(prompt); err != nil {
			return err
		}
	}
	return nil
}

// failure names the step that failed. A service that is gone, or never
// answered, counts as no store at all. Of a D-Bus error only the name is kept,
// not the text the service put in it.
func failure(step string, err error) error {
	if err == nil {
		return nil
	}
	var derr dbus.Error
	if errors.As(err, &derr) {
		switch derr.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.NoReply",
			"org.freedesktop.DBus.Error.Timeout":
			return fmt.Errorf("%w: keyring %s: %s", ErrUnavailable, step, derr.Name)
		case "org.freedesktop.Secret.Error.IsLocked":
			return ErrLocked
		}
		return fmt.Errorf("secret: keyring %s failed: %s", step, derr.Name)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: keyring %s timed out", ErrUnavailable, step)
	}
	return fmt.Errorf("secret: keyring %s failed: %w", step, err)
}
