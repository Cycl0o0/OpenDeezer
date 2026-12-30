package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

// The -lastfm command sets up optional Last.fm scrobbling. Scrobbling is off
// until the user runs "login" with their own Last.fm API key; OpenDeezer does
// not include one.

// loginTries is how often "login" re-asks Last.fm before giving up on a token
// the user has not approved.
const loginTries = 5

// runLastfm implements -lastfm login|logout|status. api overrides the Last.fm
// client (tests); nil builds one from the user's configuration.
func runLastfm(cmd string, in io.Reader, out io.Writer, api *lastfm.Client) error {
	switch cmd {
	case "login":
		return lastfmLogin(in, out, api)
	case "logout":
		return lastfmLogout(out)
	case "status":
		return lastfmStatus(out)
	}
	return fmt.Errorf("unknown command %q (want login, logout or status)", cmd)
}

// lastfmKeyRequired explains how to supply the API key OpenDeezer does not ship.
func lastfmKeyRequired() error {
	path := "lastfm.json"
	if dir, err := config.Dir(); err == nil {
		path = filepath.Join(dir, path)
	}
	return fmt.Errorf("%w.\n"+
		"OpenDeezer does not include one. Create your own at\n"+
		"  https://www.last.fm/api/account/create\n"+
		"then put both values in %s:\n"+
		"  {\"apiKey\": \"...\", \"apiSecret\": \"...\"}\n"+
		"or set OPENDEEZER_LASTFM_API_KEY and OPENDEEZER_LASTFM_API_SECRET",
		lastfm.ErrNoAPIKey, path)
}

// lastfmLogin runs Last.fm's desktop login: the user approves a request token
// in their browser and it is exchanged for a session key. The password never
// passes through OpenDeezer. On success the session is stored in an owner-only
// file and scrobbling is turned on.
func lastfmLogin(in io.Reader, out io.Writer, api *lastfm.Client) error {
	cfg := config.LoadLastfm()
	if !cfg.HasKey() {
		return lastfmKeyRequired()
	}
	if api == nil {
		api = &lastfm.Client{APIKey: cfg.APIKey, Secret: cfg.APISecret}
	}
	ctx := context.Background()
	token, err := api.AuthToken(ctx)
	if err != nil {
		return fmt.Errorf("asking Last.fm for a login token: %w", err)
	}
	fmt.Fprintln(out, "Open this page in a browser, sign in to Last.fm and allow access:")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  "+api.AuthURL(token))
	fmt.Fprintln(out)

	lines := bufio.NewReader(in)
	var sess lastfm.Session
	for try := 1; ; try++ {
		fmt.Fprint(out, "Press Enter once you have allowed access (Ctrl-C to cancel): ")
		if _, err := lines.ReadString('\n'); err != nil {
			fmt.Fprintln(out)
			return errors.New("cancelled; nothing was saved")
		}
		sess, err = api.Session(ctx, token)
		if err == nil {
			break
		}
		if !lastfm.TokenNotApproved(err) || try == loginTries {
			return fmt.Errorf("opening the Last.fm session: %w", err)
		}
		fmt.Fprintln(out, "Last.fm reports that access has not been allowed yet.")
	}

	if err := lastfm.SaveSession(sess); err != nil {
		return fmt.Errorf("saving the session: %w", err)
	}
	if err := config.SaveLastfmEnabled(true); err != nil {
		return fmt.Errorf("logged in, but scrobbling could not be turned on: %w", err)
	}
	fmt.Fprintf(out, "Logged in to Last.fm as %s.\n", sess.Name)
	if config.LoadLastfm().Enabled {
		fmt.Fprintln(out, "Scrobbling is on. Restart OpenDeezer for it to take effect.")
	} else {
		fmt.Fprintln(out, "Scrobbling stays off because OPENDEEZER_LASTFM turns it off.")
	}
	fmt.Fprintln(out, "To stop: opendeezer -lastfm logout")
	return nil
}

// lastfmLogout forgets the session and the unsent scrobbles and turns
// scrobbling off. The API key in lastfm.json is kept.
func lastfmLogout(out io.Writer) error {
	if err := lastfm.ClearSession(); err != nil {
		return err
	}
	if config.LoadLastfm().Enabled {
		if err := config.SaveLastfmEnabled(false); err != nil {
			return fmt.Errorf("logged out, but scrobbling could not be turned off: %w", err)
		}
	}
	fmt.Fprintln(out, "Logged out. The Last.fm session and any unsent scrobbles were removed from this computer.")
	fmt.Fprintln(out, "Restart OpenDeezer for it to take effect.")
	fmt.Fprintln(out, "To also revoke the access on Last.fm: https://www.last.fm/settings/applications")
	return nil
}

// lastfmStatus prints the setup without ever printing a key or a secret.
func lastfmStatus(out io.Writer) error {
	cfg := config.LoadLastfm()
	onOff := "off"
	if cfg.Enabled {
		onOff = "on"
	}
	key := "missing (OpenDeezer does not include one; see: opendeezer -lastfm login)"
	if cfg.HasKey() {
		key = "set"
	}
	account := "not logged in"
	if sess, ok := lastfm.LoadSession(); ok {
		account = "logged in as " + sess.Name
	}
	fmt.Fprintln(out, "Last.fm scrobbling:", onOff)
	fmt.Fprintln(out, "API key and secret:", key)
	fmt.Fprintln(out, "Account:           ", account)
	fmt.Fprintln(out, "Waiting to be sent:", lastfm.Pending())
	return nil
}
