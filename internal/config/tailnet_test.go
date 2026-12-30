package config

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTailnetPrecedence(t *testing.T) {
	useTempConfigDir(t)
	for _, key := range []string{"TAILSCALE", "TAILSCALE_HOST", "TAILSCALE_DISCOVERY", "TAILSCALE_HOSTNAME", "TAILSCALE_PORT", "TAILSCALE_PEERS"} {
		t.Setenv("OPENDEEZER_"+key, "")
	}
	t.Setenv("OPENDEEZER_TAILSCALE_DISCOVERY", "manual")
	t.Setenv("OPENDEEZER_TAILSCALE", "off")
	t.Setenv("OPENDEEZER_TAILSCALE_HOST", "off")
	t.Setenv("OPENDEEZER_TAILSCALE_PORT", "8443")
	cfg, err := LoadTailnet(nil)
	if err != nil || cfg.Hosting() || cfg.Port != 8443 {
		t.Fatal(cfg, err)
	}
	if err := WriteFile("tailnet.json", `{"version":1,"host":"both","port":8888,"controllers":["nABC/123"]}`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENDEEZER_TAILSCALE", "system")
	t.Setenv("OPENDEEZER_TAILSCALE_HOST", "remote")
	t.Setenv("OPENDEEZER_TAILSCALE_PORT", "8000")
	fs := flag.NewFlagSet("pilot", flag.ContinueOnError)
	TailnetFlags(fs)
	if err := fs.Parse([]string{"--tailscale-port=9443", "--tailscale-peer=https://Desk.Example", "--tailscale-peer=https://desk.example:443,https://two.example:8443"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadTailnet(fs)
	if err != nil || !cfg.Hosting() || cfg.Host != "remote" || cfg.Port != 9443 || !slices.Equal(cfg.Controllers, []string{"nABC/123"}) || !slices.Equal(cfg.Peers, []string{"https://desk.example:443", "https://two.example:8443"}) {
		t.Fatal(cfg, err)
	}
	for _, origin := range []string{"desk:8443", "http://desk", "https://u:secret@desk", "https://desk/remote", "https://desk?token=secret"} {
		t.Setenv("OPENDEEZER_TAILSCALE_PEERS", origin)
		if _, err := LoadTailnet(nil); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid origin accepted or exposed: %v", err)
		}
	}
	id, err := TailnetInstance()
	if err != nil || len(id) != 32 {
		t.Fatal(err)
	}
	if next, err := TailnetInstance(); err != nil || next != id {
		t.Fatal("instance changed")
	}
}

// Nobody is asked anything until the user chose it, and only through the daemon.
func TestTailnetSuggestionsAreOptIn(t *testing.T) {
	useTempConfigDir(t)
	for _, key := range []string{"", "_HOST", "_DISCOVERY", "_HOSTNAME", "_PORT", "_PEERS"} {
		t.Setenv("OPENDEEZER_TAILSCALE"+key, "x")
		_ = os.Unsetenv("OPENDEEZER_TAILSCALE" + key)
	}
	for file, want := range map[string]bool{
		`{"version":1,"provider":"system"}`:                                               false,
		`{"version":1,"provider":"system","discovery":"peers"}`:                           true,
		`{"version":1,"provider":"off","discovery":"peers"}`:                              false,
		`{"version":1,"provider":"system","discovery":"peers","player_tag":"tag:player"}`: true,
	} {
		if err := WriteFile("tailnet.json", file); err != nil {
			t.Fatal(err)
		}
		if cfg, err := LoadTailnet(nil); err != nil || cfg.Suggests() != want || cfg.Hosting() {
			t.Fatal(file, cfg, err)
		}
	}
	for _, file := range []string{`{"version":1,"discovery":"lan"}`, `{"version":1,"player_tag":"player"}`, `{"version":1,"player_tag":"tag:"}`, `{"version":1,"player_tag":"tag:a b"}`} {
		if err := WriteFile("tailnet.json", file); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadTailnet(nil); err == nil {
			t.Fatal("accepted", file)
		}
	}
}

// Paired devices get what the user names, and nothing by a typing error.
func TestTailnetAllow(t *testing.T) {
	useTempConfigDir(t)
	for _, key := range []string{"", "_HOST", "_DISCOVERY", "_HOSTNAME", "_PORT", "_PEERS", "_ALLOW"} {
		t.Setenv("OPENDEEZER_TAILSCALE"+key, "x")
		_ = os.Unsetenv("OPENDEEZER_TAILSCALE" + key)
	}
	cfg, err := LoadTailnet(nil)
	if err != nil || len(cfg.Allow) != 0 {
		t.Fatal("something is allowed from the start:", cfg, err)
	}
	cfg.Allow = []string{"history", "queue", "history"}
	if err := SaveTailnet(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err := LoadTailnet(nil); err != nil || !slices.Equal(cfg.Allow, []string{"queue", "history"}) {
		t.Fatal(cfg, err)
	}
	t.Setenv("OPENDEEZER_TAILSCALE_ALLOW", " library ")
	if cfg, err := LoadTailnet(nil); err != nil || !slices.Equal(cfg.Allow, []string{"library"}) || !slices.Equal(TailnetEnv(), []string{"allow"}) {
		t.Fatal(cfg, err, TailnetEnv())
	}
	fs := flag.NewFlagSet("pilot", flag.ContinueOnError)
	TailnetFlags(fs)
	if err := fs.Parse([]string{"--tailscale-allow="}); err != nil {
		t.Fatal(err)
	}
	if cfg, err := LoadTailnet(fs); err != nil || len(cfg.Allow) != 0 {
		t.Fatal("the flag cannot take it back:", cfg, err)
	}
	for _, wrong := range []string{"all", "queue,equalizer", "Queue"} {
		t.Setenv("OPENDEEZER_TAILSCALE_ALLOW", wrong)
		if _, err := LoadTailnet(nil); err == nil {
			t.Fatal("accepted", wrong)
		}
		cfg.Allow = strings.Split(wrong, ",")
		if err := SaveTailnet(cfg); err == nil {
			t.Fatal("saved", wrong)
		}
	}
}

func TestTailnetRejectsUnknownIntent(t *testing.T) {
	useTempConfigDir(t)
	for _, input := range []string{`{"version":2}`, `{"version":1,"token":"secret"}`, `{"version":1,"controllers":["node"]}`, `{"version":1}{}`} {
		if err := WriteFile("tailnet.json", input); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadTailnet(nil); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
