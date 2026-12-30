package main

// OpenDeezer Connect: discover other OpenDeezer instances on the LAN and route
// this client's playback to a chosen one (like Spotify Connect). When a device
// is connected, the playback exports below forward to its control API and read
// its status, so the native GUI's existing transport UI drives the remote device
// with only a small picker added.

/*
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// selfControlPort is this instance's control API port (0 if disabled), used to
// filter our own responder out of discovery results.
func selfControlPort() int {
	// Capture the shared server pointer under mu (every other reader/writer of
	// ctrlSrv does): reading it unlocked races the settings-toggle writers and a
	// nil store between the check and Addr() would panic across the cgo boundary.
	mu.Lock()
	srv := ctrlSrv
	mu.Unlock()
	if srv == nil {
		return 0
	}
	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(port)
	return p
}

var (
	remoteCli      *control.Client // non-nil => playback routed to a remote device
	remoteSt       control.State
	remoteAddr     string
	remoteStop     chan struct{}
	remoteQueueVer uint64 // bumps when the remote queue's track ids change, not on a cursor move
	// remoteOwnMusic: the device plays its own queue and takes no songs from here, as
	// a player reached over Tailscale does. Its songs do not end for this queue to go
	// on, and it plays on when this device lets go of it.
	remoteOwnMusic bool
)

// playsOwnMusic reports whether the routed device chooses its songs itself.
func playsOwnMusic() bool {
	mu.Lock()
	defer mu.Unlock()
	return remoteCli != nil && remoteOwnMusic
}

// errOwnMusic refuses to send such a device a song.
var errOwnMusic = errors.New("this device plays its own music")

// DZConnectedOwnMusic returns 1 while the connected device plays its own queue and
// takes no songs from here. Then a GUI's Next and Previous belong to DZDeviceNext and
// DZDevicePrev, and its songs, repeat and queue cannot be sent.
//
//export DZConnectedOwnMusic
func DZConnectedOwnMusic() C.int {
	if playsOwnMusic() {
		return 1
	}
	return 0
}

// DZDeviceNext and DZDevicePrev move the connected device through its own queue.
// They do nothing when playing here. Blocking: call them off the UI thread.
//
//export DZDeviceNext
func DZDeviceNext() {
	if routedRemote() != nil {
		engineNext()
	}
}

//export DZDevicePrev
func DZDevicePrev() {
	if routedRemote() != nil {
		enginePrev()
	}
}

// sameControlQueue reports whether two status queues are the same sequence of
// track ids. A cursor change (the current track) is not a content change.
func sameControlQueue(a, b []control.Track) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

// assignRemoteState stores st and bumps remoteQueueVer only when the queue's
// track ids changed. Caller holds mu.
func assignRemoteState(st control.State) {
	if !sameControlQueue(remoteSt.Queue, st.Queue) {
		remoteQueueVer++
	}
	remoteSt = st
}

// indexInQueue is the first row whose id matches, or -1. The control status
// has no queue index, so a duplicated id highlights the first copy.
func indexInQueue(q []control.Track, id string) int {
	if id == "" {
		return -1
	}
	for i := range q {
		if q[i].ID == id {
			return i
		}
	}
	return -1
}

// routedQueueSnapshot reports the connected device's queue. ok is false when
// playback is local. Do not call this while holding mu.
func routedQueueSnapshot() (ts []deezer.Track, index int, version uint64, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	if remoteCli == nil {
		return nil, 0, 0, false
	}
	ts = make([]deezer.Track, len(remoteSt.Queue))
	for i, t := range remoteSt.Queue {
		ct := t
		ts[i] = remoteTrack(&ct)
	}
	id := ""
	if remoteSt.Track != nil {
		id = remoteSt.Track.ID
	}
	return ts, indexInQueue(remoteSt.Queue, id), remoteQueueVer, true
}

// routedRemote returns the connected device's client (nil if playing locally).
func routedRemote() *control.Client {
	mu.Lock()
	defer mu.Unlock()
	return remoteCli
}

func remoteSnapshot() control.State {
	mu.Lock()
	defer mu.Unlock()
	return remoteSt
}

// DZSetClientInfo overrides the client id + device label this instance reports
// over discovery and /whoami (e.g. "macos", "OpenDeezer for macOS"). Call it
// BEFORE DZInit; it has no effect afterwards.
//
//export DZSetClientInfo
func DZSetClientInfo(client, device *C.char) {
	mu.Lock()
	if c := C.GoString(client); c != "" {
		clientID = c
	}
	if d := C.GoString(device); d != "" {
		deviceLabel = d
	}
	mu.Unlock()
}

// remoteTrack converts the track a Connect device reports to the engine's shape.
func remoteTrack(t *control.Track) deezer.Track {
	return deezer.Track{
		ID: t.ID, Name: t.Title, DurationMS: t.DurationMS,
		Artists:   []deezer.Artist{{ID: t.ArtistID, Name: t.Artist}},
		AlbumName: t.Album, Explicit: t.Explicit, ArtworkURL: t.ArtworkURL,
	}
}

// DZNowPlayingJSON returns the track actually playing right now as a jTrack:
// when routed to a device it is the remote's current track (so the controller's
// now-playing stays in sync); otherwise the local current track (which also
// reflects tracks started via the control API). "{}" when nothing is playing.
//
//export DZNowPlayingJSON
func DZNowPlayingJSON() *C.char {
	if routedRemote() != nil {
		if t := remoteSnapshot().Track; t != nil {
			return jsonStr(toJTrack(remoteTrack(t)), nil)
		}
		return jsonStr(map[string]any{}, nil)
	}
	if cur := currentTrack(); cur.ID != "" {
		return jsonStr(toJTrack(cur), nil)
	}
	return jsonStr(map[string]any{}, nil)
}

// DZDiscoverDevices retains the synchronous entry point for older clients.
//
//export DZDiscoverDevices
func DZDiscoverDevices(timeoutMS C.int) *C.char {
	return DZRunDeviceScan(DZNewDeviceScan(), timeoutMS)
}

// DZNewDeviceScan reserves a scan before scheduling the worker.
//
//export DZNewDeviceScan
func DZNewDeviceScan() C.int { return C.int(peers.NewScan()) }

// DZCancelDeviceScan stops this picker's network activity, even before dispatch.
//
//export DZCancelDeviceScan
func DZCancelDeviceScan(id C.int) { peers.CancelScan(int32(id)) }

// DZRunDeviceScan returns device rows and releases the handle. addr is what
// DZConnectDevice and DZPairDevice take. With Tailscale chosen in the settings, the
// rows are the players of the tailnet and also have "provider", "reachable" and
// "paired"; the search then takes up to three seconds.
//
//export DZRunDeviceScan
func DZRunDeviceScan(id, timeoutMS C.int) *C.char {
	if timeoutMS <= 0 {
		timeoutMS = 600
	}
	return jsonStr(scanDevices(int32(id), time.Duration(timeoutMS)*time.Millisecond), nil)
}

// connectNeedsPairing is whether the last DZConnectDevice failed because the
// host only accepts paired devices.
var connectNeedsPairing atomic.Bool

// DZConnectNeedsPairing returns 1 when the last DZConnectDevice call failed
// because that device requires pairing, so a GUI can say so instead of showing a
// generic failure.
//
//export DZConnectNeedsPairing
func DZConnectNeedsPairing() C.int {
	if connectNeedsPairing.Load() {
		return 1
	}
	return 0
}

// DZPairDevice trades the 6-digit code shown on the device at addr (host:port)
// for a session, stored for later DZConnectDevice calls. Returns 1 on success.
// Blocking: call it off the UI thread.
//
//export DZPairDevice
func DZPairDevice(addr, code *C.char) C.int {
	a := C.GoString(addr)
	if err := peers.Pair(a, C.GoString(code)); err != nil {
		odlog.Warn("pair %s: %v", a, err)
		return 0
	}
	return 1
}

// detachRemote releases the routed device and returns it with its address (nil and
// "" when playing locally). stop is false for a device that plays its own music. Its poller stops, and a reply that arrives late changes
// nothing anymore. It does not stop the device: that takes a network call.
func detachRemote() (rc *control.Client, addr string, stop bool) {
	mu.Lock()
	defer mu.Unlock()
	return detachRemoteLocked()
}

// detachRemoteLocked is detachRemote with mu held.
func detachRemoteLocked() (rc *control.Client, addr string, stop bool) {
	rc, addr, stop = remoteCli, remoteAddr, remoteCli != nil && !remoteOwnMusic
	if remoteStop != nil {
		close(remoteStop)
	}
	remoteCli, remoteSt, remoteAddr, remoteStop, remoteOwnMusic = nil, control.State{}, "", nil, false
	remoteQueueVer = 0
	return rc, addr, stop
}

// DZConnectDevice routes playback to the device at addr (host:port). Local
// playback is stopped (audio moves to the device). Returns 1 on success.
//
//export DZConnectDevice
func DZConnectDevice(addr *C.char) C.int {
	if connectDevice(C.GoString(addr)) {
		return 1
	}
	return 0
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

func connectDevice(a string) bool {
	c := curClient()
	if c == nil || a == "" {
		return false
	}
	owner := session.OwnerOf(c)
	// Authenticate to discovered devices with the (non-secret) account id only —
	// never the control token: a discovery reply is unauthenticated and spoofable,
	// so sending the shared token would leak it to an attacker's fake device.
	// A session from an earlier pairing is sent too: it only opens the device that
	// issued it.
	rc := peers.Client(a, "", c.UserID())
	// /whoami is served unauthenticated by design, so it can't prove the peer is
	// controllable. Require an AUTHENTICATED /status to succeed BEFORE stopping
	// local playback (mirrors mobile/odmobile.go): a token-protected or
	// different-account peer would otherwise 401 every command, leaving the user
	// with dead local audio and a "connected" UI that drives nothing. (B6)
	st, err := rc.SelectedState()
	connectNeedsPairing.Store(rc.NeedsPairing(err))
	if err != nil {
		odlog.Warn("connect %s: %v", a, err)
		return false
	}
	// Nothing is saved while a device plays, so keep the local position now.
	if err := saveSession(c); err != nil {
		odlog.Warn("save session: %v", err)
	}
	ownMusic := !takesSongs(rc, a)
	// Audio moves to the device: stop local playback (only now that the peer is
	// proven controllable) and route to it in one step, so that a local play still
	// resolving can neither start later nor slip in between.
	var oldRc *control.Client
	var oldAddr string
	var stopOld bool
	var stop chan struct{}
	if !guard.HaltIf(func() bool {
		now := curClient()
		return now == c && session.OwnerOf(now) == owner
	}, func() {
		withPlayer(func(p *audio.Player) { p.Stop() })
		clearPreloadedTrack()

		// Sync the engine's current-track with what's actually playing on the remote,
		// so now-playing / Discord RP / lyrics reflect the remote immediately.
		if st.Track != nil {
			setCurrentTrack(remoteTrack(st.Track))
		}

		oldRc, oldAddr, stopOld = detachRemote() // switching A->B: A is stopped below
		stop = make(chan struct{})
		mu.Lock()
		// A later detach must not revive a local refill sent before routing.
		queueMu.Lock()
		flowSessions.Clear()
		queueMu.Unlock()
		remoteCli, remoteAddr, remoteStop, remoteOwnMusic = rc, a, stop, ownMusic
		assignRemoteState(st)
		mu.Unlock()
	}) {
		// It was the previous listener who picked this device.
		odlog.Info("connect %s: dropped, another listener took over", a)
		return false
	}

	// Switching devices A->B: stop the OLD device so it doesn't keep playing
	// unattended. Fire-and-forget on its own goroutine (rc.Stop is a network
	// round-trip bounded by the control client's own HTTP timeout) so the connect
	// returns immediately. (B7) Picking the connected device again keeps it playing.
	if stopOld && oldAddr != a {
		go func() { _, _ = oldRc.Stop() }()
	}

	go remotePoller(rc, stop)
	// Normalize the host's repeat: this controller keeps repeat locally and never
	// forwards it (a Repeat-All would trap the host looping the single-item queue
	// we stream it). Send SetRepeat("off") once so a previously-set host repeat
	// can't strand playback. Best-effort, and only now: a device that was not
	// connected in the end keeps its setting. (B2)
	if ownMusic {
		odlog.Info("connect %s: it plays its own music", a)
	} else if _, e := rc.SetRepeat("off"); e != nil {
		odlog.Debug("connect %s: normalize repeat: %v", a, e)
	}
	odlog.Info("connected to device %s", a)
	return true
}

// DZDisconnectDevice returns control to local playback. It stops the remote
// device (so it doesn't keep playing unattended) before clearing the connection,
// unless that device plays its own music.
//
//export DZDisconnectDevice
func DZDisconnectDevice() {
	rc, _, stop := detachRemote()
	if rc == nil {
		return
	}
	forgetRemoteTrack()
	if stop {
		_, _ = rc.Stop() // halt the remote; ignore error (fire-and-forget)
	}
}

// DZConnectedDevice returns the connected device's address ("" if local).
//
//export DZConnectedDevice
func DZConnectedDevice() *C.char {
	mu.Lock()
	a := remoteAddr
	mu.Unlock()
	return C.CString(a)
}

// remotePoller refreshes the cached remote status once a second until stopped.
// Each poll also syncs the engine's current-track so now-playing / Discord RP /
// lyrics reflect what the remote is actually playing as it changes.
func remotePoller(rc *control.Client, stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if st, err := rc.Status(); err == nil {
				applyRemoteState(rc, st, true)
			}
		}
	}
}

// releaseSender detaches the Connect device when the command about to run comes from
// that same machine: someone there has picked this one to play on, and the last pick
// wins. Otherwise each would hand every command back to the other. The device is not
// told to stop: it already did when it picked this one.
func releaseSender(ip string) {
	mu.Lock()
	ours := remoteCli != nil && control.AtHost(remoteAddr, ip)
	if ours {
		detachRemoteLocked()
	}
	mu.Unlock()
	if ours {
		forgetRemoteTrack()
		odlog.Info("connect: %s now drives this device, playing here again", ip)
	}
}

// setRemoteState caches a status returned by a command issued to rc (so the UI
// updates without waiting for the next poll).
func setRemoteState(rc *control.Client, st control.State) { applyRemoteState(rc, st, false) }

// applyRemoteState records what rc reported and, with syncTrack, makes the track in
// it the current one. It applies ONLY while rc is the routed device: a late reply
// from a device we've since disconnected from, switched away from (A while B is now
// active) or that belonged to the previous listener must not bring back its state
// or its track, nor bump the finished counter for the wrong device. (B7)
func applyRemoteState(rc *control.Client, st control.State, syncTrack bool) {
	mu.Lock()
	active := remoteCli != nil && remoteCli == rc
	syncTrack = syncTrack && active && st.Track != nil
	if active {
		// The remote renders single tracks we send it; it has no queue of its own —
		// THIS device drives the queue. When the remote's track ends it goes playing
		// -> stopped near the end, so bump the finished counter to fire this device's
		// auto-advance, which then sends the next track (honoring repeat/shuffle).
		// Whichever reply sees it first counts, a command's or the poller's:
		// otherwise the next poll sees stopped -> stopped and never advances. The
		// position guard keeps a user-initiated mid-track stop from auto-advancing.
		if !remoteOwnMusic && remoteSt.State == "playing" && st.State == "stopped" &&
			remoteSt.DurationMS > 0 && remoteSt.PositionMS >= remoteSt.DurationMS-2000 {
			finished++
		}
		assignRemoteState(st)
	}
	if syncTrack {
		// Before mu is released, or the device could be detached and its track
		// cleared in between, and the track would come back.
		storeCurrentTrack(remoteTrack(st.Track), "")
	}
	mu.Unlock()
	if syncTrack {
		notifyControlState()
	}
}

// remoteStateInt maps a control State string to the audio.State int the GUIs use.
func remoteStateInt(s string) int {
	switch s {
	case "playing":
		return int(audio.Playing)
	case "paused":
		return int(audio.Paused)
	case "loading":
		return int(audio.Loading)
	case "error":
		return int(audio.Errored)
	default:
		return int(audio.Stopped)
	}
}
