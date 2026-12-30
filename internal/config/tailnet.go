package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

// Tailnet records operator intent, never credentials or runtime readiness.
type Tailnet struct {
	Version     int      `json:"version"`
	Provider    string   `json:"provider"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Discovery   string   `json:"discovery"`
	Peers       []string `json:"peers,omitempty"`
	Controllers []string `json:"controllers,omitempty"` // optional stable node ID/user ID pairs
	PlayerTag   string   `json:"player_tag,omitempty"`  // tagged devices to suggest, next to the user's own
	Allow       []string `json:"allow,omitempty"`       // what paired devices may do besides playback, see TailnetAllow
}

// TailnetAllow names what the user can allow the devices paired with this player, all
// of them alike: to see and change its queue, to choose its songs (which the library
// is needed for), and to see what it played. Without any of these they control what is
// playing and see the current song.
var TailnetAllow = []string{"queue", "library", "history"}

func (c Tailnet) Hosting() bool { return c.Provider == "system" && c.Host != "off" }
func (c Tailnet) Browser() bool { return c.Host == "remote" || c.Host == "both" }

// Suggests reports whether the user asked to look for players in the tailnet.
func (c Tailnet) Suggests() bool { return c.Provider == "system" && c.Discovery == "peers" }

// TailnetFlags captures only flags explicitly supplied. Flag defaults must not
// mask environment variables or an operator's saved intent.
func TailnetFlags(fs *flag.FlagSet) {
	fs.String("tailscale", "off", "Tailscale provider: off or system (opens no port by itself)")
	fs.String("tailscale-host", "off", "Linux player: off, remote, connect or both. HTTPS certificates publish the node DNS name in public certificate logs")
	fs.Int("tailscale-port", 8443, "direct tailnet HTTPS port")
	fs.String("tailscale-discovery", "manual", "manual, or peers to ask your own tailnet devices whether they are players (Linux)")
	fs.String("tailscale-allow", "", "what paired devices may do besides playback: queue, library, history, comma separated (Linux player)")
	fs.String("tailscale-hostname", "", "reserved for embedded nodes; system mode uses the daemon name")
	fs.Var(&peerFlags{}, "tailscale-peer", "confirmed full HTTPS origin, repeatable or comma separated")
}

type peerFlags []string

func (p *peerFlags) String() string     { return strings.Join(*p, ",") }
func (p *peerFlags) Set(s string) error { *p = append(*p, s); return nil }

// SavedTailnet reads tailnet.json alone, without the environment.
func SavedTailnet() (Tailnet, error) {
	c := Tailnet{Version: 1, Provider: "off", Host: "off", Port: 8443, Discovery: "manual"}
	dir, err := Dir()
	if err != nil {
		return Tailnet{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "tailnet.json"))
	if err == nil {
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		c.Version = 0
		if d.Decode(&c) != nil || c.Version != 1 || d.Decode(new(any)) != io.EOF {
			return Tailnet{}, errors.New("invalid or unsupported tailnet.json (expected version 1)")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Tailnet{}, errors.New("cannot read tailnet.json")
	}
	return c, nil
}

// SaveTailnet checks c and writes it for the next start.
func SaveTailnet(c Tailnet) error {
	c.Version = 1
	if err := c.check(); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return WriteFile("tailnet.json", string(b))
}

// TailnetEnv names the settings the environment decides, by their JSON name. A
// settings page cannot change those.
func TailnetEnv() []string {
	out := []string{}
	for _, s := range [][2]string{{"", "provider"}, {"_HOST", "host"}, {"_PORT", "port"}, {"_DISCOVERY", "discovery"}, {"_PEERS", "peers"}, {"_ALLOW", "allow"}} {
		if _, ok := os.LookupEnv("OPENDEEZER_TAILSCALE" + s[0]); ok {
			out = append(out, s[1])
		}
	}
	return out
}

func LoadTailnet(fs *flag.FlagSet) (Tailnet, error) {
	c, err := SavedTailnet()
	if err != nil {
		return Tailnet{}, err
	}
	flags := map[string]string{}
	if fs != nil {
		fs.Visit(func(f *flag.Flag) {
			if strings.HasPrefix(f.Name, "tailscale") {
				flags[f.Name] = f.Value.String()
			}
		})
	}
	value := func(key, def string) string {
		if v, ok := flags[key]; ok {
			return v
		}
		key = strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
		if key == "TAILSCALE_PEER" {
			key += "S"
		}
		if v, ok := os.LookupEnv("OPENDEEZER_" + key); ok {
			return strings.TrimSpace(v)
		}
		return def
	}
	c.Provider = value("tailscale", c.Provider)
	c.Host = value("tailscale-host", c.Host)
	c.Port, err = strconv.Atoi(value("tailscale-port", strconv.Itoa(c.Port)))
	c.Discovery = value("tailscale-discovery", c.Discovery)
	if err != nil {
		c.Port = 0
	}
	if value("tailscale-hostname", "") != "" {
		return Tailnet{}, errors.New("system player supports the daemon hostname only")
	}
	c.Peers = strings.Split(value("tailscale-peer", strings.Join(c.Peers, ",")), ",")
	c.Allow = strings.Split(value("tailscale-allow", strings.Join(c.Allow, ",")), ",")
	if err := c.check(); err != nil {
		return Tailnet{}, err
	}
	return c, nil
}

// check refuses values nobody can mean and writes the peers in their exact form and
// what is allowed in one order, each one once.
func (c *Tailnet) check() error {
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("tailscale-port must be between 1 and 65535")
	}
	if c.Provider != "off" && c.Provider != "system" {
		return errors.New("tailscale must be off or system")
	}
	switch c.Host {
	case "connect", "remote", "both", "off":
	default:
		return errors.New("tailscale-host must be off, connect, remote or both")
	}
	if c.Discovery != "manual" && c.Discovery != "peers" {
		return errors.New("tailscale-discovery must be manual or peers")
	}
	if name, ok := strings.CutPrefix(c.PlayerTag, "tag:"); c.PlayerTag != "" &&
		(!ok || name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "") {
		return errors.New("player_tag must be one Tailscale tag, such as tag:player")
	}
	var allow []string
	for _, a := range c.Allow {
		a = strings.TrimSpace(a)
		if a != "" && !slices.Contains(TailnetAllow, a) {
			return errors.New("tailscale-allow takes queue, library and history")
		}
		allow = append(allow, a)
	}
	c.Allow = nil
	for _, a := range TailnetAllow {
		if slices.Contains(allow, a) {
			c.Allow = append(c.Allow, a)
		}
	}
	raw := c.Peers
	c.Peers = nil
	seen := map[string]bool{}
	for _, origin := range raw {
		if strings.TrimSpace(origin) == "" {
			continue
		}
		e, err := endpoint.Parse(origin)
		if err != nil || e.Scheme != "https" {
			return errors.New("tailscale-peer requires an exact HTTPS origin without a path or credentials")
		}
		if !seen[e.Origin()] {
			seen[e.Origin()] = true
			c.Peers = append(c.Peers, e.Origin())
		}
	}
	for _, id := range c.Controllers {
		stable, owner, ok := strings.Cut(id, "/")
		user, err := strconv.ParseUint(owner, 10, 64)
		if !ok || stable == "" || strings.ContainsAny(stable, " \t\r\n\x00") || err != nil || user == 0 || strconv.FormatUint(user, 10) != owner {
			return errors.New("controller must be a stable node ID followed by / and its numeric user ID")
		}
	}
	return nil
}

// TailnetInstance returns the opaque identifier the player advertises. This is
// independent of listener addresses, user IDs and rotating TLS certificates.
func TailnetInstance() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	const file = "tailnet-instance"
	path := filepath.Join(dir, file)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return "", err
		}
		out := hex.EncodeToString(id[:])
		return out, WriteFile(file, out)
	}
	if err != nil {
		return "", err
	}
	if _, err := hex.DecodeString(string(b)); len(b) != 32 || err != nil {
		return "", fmt.Errorf("invalid %s", file)
	}
	return string(b), nil
}
