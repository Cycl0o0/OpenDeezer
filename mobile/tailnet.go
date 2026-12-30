package odmobile

// Players the user reaches over Tailscale. This device only controls them: they keep
// their own queue. corelib/tailnet.go is the desktop twin.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
)

// tailnetRow is a picker row for a saved player. Rows of the local network have none
// of the fields after Device.
type tailnetRow struct {
	discovery.Device
	Provider  string `json:"provider"`
	Reachable bool   `json:"reachable"`
	Paired    bool   `json:"paired"`
}

// scanDevices searches the local network and asks the saved players whether they are
// there, at the same time. Unlike on a computer neither replaces the other: a phone
// is at home in the morning and on a train at noon.
func scanDevices(id int32, timeout time.Duration, selfPort int) []any {
	rows := []any{}
	saved, err := config.SavedTailnet()
	if err != nil {
		odlog.Warn("tailscale: %v", err)
	}
	peers.WithScan(id, func(ctx context.Context) {
		var up []bool
		var wg sync.WaitGroup
		if len(saved.Peers) > 0 {
			// Names from the tailnet take longer to look up than local addresses.
			wg.Go(func() { up = peers.Reachable(ctx, max(timeout, 2*time.Second), saved.Peers) })
		}
		found := peers.Discover(ctx, timeout, selfPort)
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		for _, d := range found {
			rows = append(rows, d)
		}
		for i, origin := range saved.Peers {
			rows = append(rows, tailnetRow{
				discovery.Device{Name: strings.TrimPrefix(origin, "https://"), Addr: origin},
				"tailnet", up[i], peers.Paired(origin),
			})
		}
	})
	return rows
}

// AddTailnetPlayer saves the HTTPS address of a player for the device picker and
// returns it in its exact form, or "" when it is no such address or could not be
// saved. "https://" may be left out, and the address of the player's web remote,
// which its QR code holds, does as well.
func AddTailnetPlayer(address string) string {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	address = strings.TrimSuffix(strings.TrimSuffix(address, "/"), "/remote")
	e, err := peers.ParseEndpoint(address)
	if err != nil || e.Scheme != "https" || !strings.Contains(e.Host, ".") { // no certificate names just "desk"
		return ""
	}
	if !changeTailnetPlayers(func(all []string) []string { return append(all, e.Origin()) }) {
		return ""
	}
	return e.Origin()
}

// RemoveTailnetPlayer takes a player off the device picker. It keeps playing.
func RemoveTailnetPlayer(origin string) bool {
	return changeTailnetPlayers(func(all []string) []string {
		return slices.DeleteFunc(all, func(o string) bool { return o == origin })
	})
}

var tailnetMu sync.Mutex // serializes changeTailnetPlayers

func changeTailnetPlayers(change func([]string) []string) bool {
	tailnetMu.Lock()
	defer tailnetMu.Unlock()
	cfg, err := config.SavedTailnet()
	if err == nil {
		cfg.Peers = change(cfg.Peers)
		err = config.SaveTailnet(cfg)
	}
	if err != nil {
		odlog.Warn("tailscale: %v", err)
	}
	return err == nil
}

// ConnectedOwnMusic reports whether the connected device plays its own queue and
// takes no songs from here. Then the app's Next and Previous are DeviceNext and
// DevicePrev, and its songs, repeat and queue cannot be sent.
func ConnectedOwnMusic() bool {
	mu.Lock()
	defer mu.Unlock()
	return remoteCli != nil && remoteOwnMusic
}

// DeviceNext and DevicePrev move the connected device through its own queue. They do
// nothing when playing here. Call them off the UI thread.
func DeviceNext() {
	if routedRemote() != nil {
		engineNext()
	}
}

func DevicePrev() {
	if routedRemote() != nil {
		enginePrev()
	}
}

// takesSongs asks a player reached over HTTPS whether this device may choose its
// songs. Devices of the local network always could.
func takesSongs(rc *control.Client, addr string) bool {
	if !strings.HasPrefix(addr, "https://") {
		return true
	}
	who, err := rc.Identity()
	return err == nil && slices.Contains(who.Commands, "playTrack")
}
