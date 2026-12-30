package control

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	playerProbe    = "/.well-known/opendeezer"
	playerProtocol = "opendeezer-connect/1"
	maxProbeBytes  = 4096
)

// Only service metadata belongs on the unpaired endpoint. A caller must
// continue using its chosen origin regardless of this untrusted response.
type playerInfo struct {
	Kind     string   `json:"kind"`
	Protocol string   `json:"protocol"`
	Instance string   `json:"instance"`
	Auth     []string `json:"auth"`
}

func validInstance(id string) bool {
	if len(id) != 32 {
		return false
	}
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16
}

func (s *Server) handleService(w http.ResponseWriter, _ *http.Request) {
	auth := []string{"session"}
	if s.secure.BrowserOnly {
		auth = []string{"browser"}
	}
	writeJSON(w, playerInfo{Kind: "player", Protocol: playerProtocol, Instance: s.secure.InstanceID, Auth: auth})
}

var ErrIncompatiblePlayer = errors.New("control: unsupported OpenDeezer player service")

func (c *Client) probePlayer(ctx context.Context) (Whoami, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := ProbePlayer(ctx, c.http, c.base); err != nil {
		return Whoami{}, err
	}
	return Whoami{Auth: "session"}, nil
}

// ProbePlayer checks, without credentials, that a player which pairs with
// controllers answers at origin. hc decides how it is reached.
func ProbePlayer(ctx context.Context, hc *http.Client, origin string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+playerProbe, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrIncompatiblePlayer
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxProbeBytes+1))
	if err != nil {
		return err
	}
	var info playerInfo
	if len(b) > maxProbeBytes || json.Unmarshal(b, &info) != nil || info.Kind != "player" ||
		info.Protocol != playerProtocol || !validInstance(info.Instance) || !slices.Contains(info.Auth, "session") {
		return ErrIncompatiblePlayer
	}
	return nil
}

// Identity requests account details and authorized capabilities only after
// selection. The public picker has a separate credential-free method.
func (c *Client) Identity() (Whoami, error) {
	req, err := c.req(http.MethodGet, "/whoami")
	if err != nil {
		return Whoami{}, err
	}
	c.setCredentials(req)
	b, err := c.rawRequest(req)
	if err != nil {
		return Whoami{}, err
	}
	var who Whoami
	if err := json.Unmarshal(b, &who); err != nil {
		return Whoami{}, err
	}
	return who, nil
}

// SelectedState checks a manually entered HTTPS service before sending a saved
// grant. LAN compatibility hosts already speak /status and need no extra probe.
func (c *Client) SelectedState() (State, error) {
	if strings.HasPrefix(c.base, "https://") {
		if _, err := c.Whoami(); err != nil {
			return State{}, err
		}
	}

	st, err := c.Status()
	if err == nil && st.State == "" {
		return State{}, ErrIncompatiblePlayer
	}
	return st, err
}
