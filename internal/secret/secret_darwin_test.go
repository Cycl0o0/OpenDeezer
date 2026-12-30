//go:build darwin && !ios

package secret

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// fakeTool stands in for /usr/bin/security: it records what it was started
// with and answers from a canned result. No test here reaches a real keychain.
type fakeTool struct {
	stdin  string
	args   []string
	stdout string
	exit   int
	err    error
}

func (f *fakeTool) run(stdin string, args ...string) (string, int, error) {
	f.stdin, f.args = stdin, args
	return f.stdout, f.exit, f.err
}

func TestKeychainSetKeepsValueOutOfArguments(t *testing.T) {
	const value = "s3cret-Value_0123456789abcdef"
	tool := &fakeTool{}
	k := keychain{service: "opendeezer", run: tool.run}
	if err := k.Set("arl", value); err != nil {
		t.Fatal(err)
	}
	if len(tool.args) != 1 || tool.args[0] != "-i" {
		t.Fatalf("args = %q, want only -i", tool.args)
	}
	want := "add-generic-password -U -s opendeezer -a arl -X " + hex.EncodeToString([]byte(value)) + "\n"
	if tool.stdin != want {
		t.Errorf("stdin = %q, want %q", tool.stdin, want)
	}
	if strings.Contains(tool.stdin, value) {
		t.Error("the value was written unencoded")
	}
}

func TestKeychainSetRejectsWhatTheToolCannotRoundTrip(t *testing.T) {
	for name, value := range map[string]string{
		"empty":     "",
		"space":     "two words",
		"newline":   "line\nbreak",
		"non-ASCII": "clé",
		"too long":  strings.Repeat("a", maxValue+1),
	} {
		tool := &fakeTool{}
		k := keychain{service: "opendeezer", run: tool.run}
		err := k.Set("arl", value)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if tool.args != nil {
			t.Errorf("%s: the tool was started", name)
		}
		if err != nil && value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("%s: the error repeats the value", name)
		}
	}
}

func TestKeychainRejectsKeysThatNeedQuoting(t *testing.T) {
	for _, key := range []string{"", "a b", `a"b`, "a;b", "a\nb"} {
		tool := &fakeTool{}
		k := keychain{service: "opendeezer", run: tool.run}
		if err := k.Set(key, "value"); err == nil {
			t.Errorf("Set(%q): accepted", key)
		}
		if _, err := k.Get(key); err == nil {
			t.Errorf("Get(%q): accepted", key)
		}
		if err := k.Delete(key); err == nil {
			t.Errorf("Delete(%q): accepted", key)
		}
		if tool.args != nil {
			t.Errorf("key %q: the tool was started", key)
		}
	}
}

func TestKeychainGet(t *testing.T) {
	tool := &fakeTool{stdout: "the-value\n"}
	k := keychain{service: "opendeezer", run: tool.run}
	got, err := k.Get("arl")
	if err != nil || got != "the-value" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	want := []string{"find-generic-password", "-s", "opendeezer", "-a", "arl", "-w"}
	if strings.Join(tool.args, " ") != strings.Join(want, " ") {
		t.Errorf("args = %q, want %q", tool.args, want)
	}

	tool = &fakeTool{exit: exitNotFound}
	k = keychain{service: "opendeezer", run: tool.run}
	if _, err := k.Get("arl"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing item: %v, want ErrNotFound", err)
	}

	tool = &fakeTool{exit: 36}
	k = keychain{service: "opendeezer", run: tool.run}
	if _, err := k.Get("arl"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("failed read: %v, want a plain error", err)
	}

	tool = &fakeTool{err: ErrUnavailable}
	k = keychain{service: "opendeezer", run: tool.run}
	if _, err := k.Get("arl"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("tool did not run: %v, want ErrUnavailable", err)
	}
}

func TestKeychainSetReportsToolFailure(t *testing.T) {
	const value = "s3cret-Value"
	tool := &fakeTool{exit: 45}
	k := keychain{service: "opendeezer", run: tool.run}
	err := k.Set("arl", value)
	if err == nil {
		t.Fatal("a failed write was reported as saved")
	}
	if strings.Contains(err.Error(), value) || strings.Contains(err.Error(), hex.EncodeToString([]byte(value))) {
		t.Errorf("the error repeats the value: %v", err)
	}
}

func TestKeychainDelete(t *testing.T) {
	for _, exit := range []int{0, exitNotFound} {
		tool := &fakeTool{exit: exit}
		k := keychain{service: "opendeezer", run: tool.run}
		if err := k.Delete("arl"); err != nil {
			t.Errorf("exit %d: %v", exit, err)
		}
		want := "delete-generic-password -s opendeezer -a arl"
		if strings.Join(tool.args, " ") != want {
			t.Errorf("args = %q, want %q", tool.args, want)
		}
	}
	tool := &fakeTool{exit: 51}
	k := keychain{service: "opendeezer", run: tool.run}
	if err := k.Delete("arl"); err == nil {
		t.Error("a failed delete was reported as done")
	}
	tool = &fakeTool{err: ErrUnavailable}
	k = keychain{service: "opendeezer", run: tool.run}
	if err := k.Delete("arl"); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("the keychain did not answer: %v, want a plain error", err)
	}
}
