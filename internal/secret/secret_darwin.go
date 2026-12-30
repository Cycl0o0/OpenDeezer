//go:build darwin && !ios

package secret

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	// securityTool is the system's keychain command. Driving it needs no cgo
	// and no extra module.
	securityTool = "/usr/bin/security"

	// exitNotFound is how the tool reports errSecItemNotFound.
	exitNotFound = 44

	// toolTimeout is how long one call may take: long enough to type the password of
	// a locked keychain, and an end for a dialog nobody sees.
	toolTimeout = 90 * time.Second

	// maxValue keeps a command well inside the tool's line buffer.
	maxValue = 1024
)

// keychain stores generic passwords in the user's default keychain.
type keychain struct {
	service string
	// run starts the tool with args, feeds it stdin and returns its standard
	// output and exit code. err is set only when the tool did not run or did
	// not finish.
	run func(stdin string, args ...string) (stdout string, exit int, err error)
}

func osStore() Store { return keychain{service: service, run: runSecurity} }

func (k keychain) Get(key string) (string, error) {
	if !isWord(k.service) || !isWord(key) {
		return "", errors.New("secret: invalid key")
	}
	out, code, err := k.run("", "find-generic-password", "-s", k.service, "-a", key, "-w")
	switch {
	case err != nil:
		return "", err
	case code == exitNotFound:
		return "", ErrNotFound
	case code != 0:
		return "", toolError("read", code)
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// Set hands the value to the tool on its standard input, in hex, so it never
// appears in an argument list that other processes can read.
func (k keychain) Set(key, value string) error {
	if !isWord(k.service) || !isWord(key) {
		return errors.New("secret: invalid key")
	}
	if !isPrintable(value) || len(value) > maxValue {
		// The tool prints anything else back in another form.
		return errors.New("secret: the keychain backend only takes short printable ASCII values")
	}
	cmd := "add-generic-password -U -s " + k.service + " -a " + key +
		" -X " + hex.EncodeToString([]byte(value)) + "\n"
	_, code, err := k.run(cmd, "-i")
	switch {
	case err != nil:
		return err
	case code != 0:
		return toolError("write", code)
	}
	return nil
}

func (k keychain) Delete(key string) error {
	if !isWord(k.service) || !isWord(key) {
		return errors.New("secret: invalid key")
	}
	_, code, err := k.run("", "delete-generic-password", "-s", k.service, "-a", key)
	switch {
	case err != nil:
		// Not ErrUnavailable: there is always a keychain, and it still has the value.
		return fmt.Errorf("secret: keychain delete failed: %v", err)
	case code != 0 && code != exitNotFound:
		return toolError("delete", code)
	}
	return nil
}

// toolError names the failed step and the tool's exit code, and nothing else:
// what the tool printed is not repeated.
func toolError(step string, code int) error {
	return fmt.Errorf("secret: keychain %s failed (security exit %d)", step, code)
}

// isWord reports whether s can be written into a command without quoting.
func isWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// isPrintable reports whether s is non-empty and made only of visible ASCII.
func isPrintable(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func runSecurity(stdin string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout = &out // standard error is dropped
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0, nil
	case ctx.Err() != nil:
		return "", 0, fmt.Errorf("%w: the keychain did not answer", ErrUnavailable)
	case errors.As(err, &exit):
		return out.String(), exit.ExitCode(), nil
	}
	return "", 0, fmt.Errorf("%w: %s could not be run", ErrUnavailable, securityTool)
}
