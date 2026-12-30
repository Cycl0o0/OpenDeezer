package main

// Web remote C exports: enable/disable the phone web remote, query pairing info,
// and generate the QR code PNG the GUI can display for easy phone pairing.

/*
#include <stdlib.h>
#include <string.h>
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unsafe"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

// DZControlConfigJSON returns the current remote-control settings for the
// Settings UI: {enabled, addr, token, lan, running}. Lets a GUI show the same
// values env vars / config files provide, so they become editable in-app.
//
//export DZControlConfigJSON
func DZControlConfigJSON() *C.char {
	cfg := config.LoadControl()
	mu.Lock()
	running := ctrlSrv != nil
	addr := cfg.Addr
	if running {
		addr = ctrlSrv.Addr()
	}
	mu.Unlock()
	if addr == "" {
		addr = "127.0.0.1:7654"
	}
	return jsonStr(map[string]any{
		"enabled": cfg.Enabled || running,
		"addr":    addr,
		"token":   cfg.Token,
		"lan":     !config.IsLoopbackAddr(addr),
		"running": running,
	}, nil)
}

// resolveControlAddr turns a UI address hint into a bindable host:port.
func resolveControlAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	switch {
	case addr == "" || addr == "1" || addr == "on" || addr == "true":
		return "127.0.0.1:7654"
	case strings.HasPrefix(addr, ":"):
		return "0.0.0.0" + addr
	default:
		return addr
	}
}

// persistControlConfig atomically stores control.txt and control-token.txt with
// 0600 permissions inside a 0700 config directory.
func persistControlConfig(on bool, addr, tok string) {
	val := ""
	if on {
		if addr != "" {
			val = addr
		} else {
			val = "1"
		}
	}
	_ = config.SaveControlEnabled(on, val)
	_ = config.SaveControlToken(tok)
}

// DZSetControlConfig persists the remote-control settings to the config files the
// engine reads at startup (~/.config/opendeezer/{control.txt,control-token.txt})
// AND applies them live: (re)starts the control server when enabled (LAN binds
// require same-account auth when no token is set), stops it when disabled.
//
//export DZSetControlConfig
func DZSetControlConfig(enabled C.int, addr *C.char, token *C.char) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	on := enabled != 0
	a := strings.TrimSpace(C.GoString(addr))
	tok := strings.TrimSpace(C.GoString(token))

	// Persist for next launch (same files env/config provide today).
	persistControlConfig(on, a, tok)

	// Apply live: tear down any running server, then start fresh if enabled.
	mu.Lock()
	old := ctrlSrv
	ctrlSrv = nil
	// Clear the tracked config/account alongside the server pointer: leaving them
	// set while ctrlSrv is nil could let a later refreshControlServer rebuild from
	// a config that no longer matches the live server. (B5)
	ctrlCfg, ctrlSrvUserID = control.Config{}, ""
	ctrlStopped = false // these settings decide from here on, not an earlier logout
	c := client
	mu.Unlock()
	if old != nil {
		hosts.Stop(controlhost.Loopback)
		hosts.Stop(controlhost.LAN)
		refreshAdvertiser()
	}
	if !on {
		return
	}
	bind := resolveControlAddr(a)
	id, dev := clientInfo()
	ccfg := control.Config{
		Addr: bind, Token: tok,
		SameAccountOnly: !config.IsLoopbackAddr(bind) && tok == "",
		RequirePairing:  config.LoadControl().RequirePairing,
	}
	srv := control.New(ccfg, engineState, engineAccount, engineCommands(), c)
	srv.SetVersion(coreVersion)
	srv.SetClientInfo(id, dev)
	srv.SetEQ(engineEQ())
	if err := hosts.StartControl(srv); err != nil {
		return
	}
	// Publish the new server AND the config/account it was built from atomically,
	// so a later account refresh (refreshControlServer) rebuilds from the current
	// config instead of a stale one (which could resurrect an old token or drop
	// auth). (B5)
	mu.Lock()
	ctrlSrv = srv
	ctrlCfg = ccfg
	ctrlSrvUserID = ""
	if c != nil {
		ctrlSrvUserID = c.Account().UserID
	}
	mu.Unlock()
	refreshAdvertiser() // server rebuilt (possibly new port): re-point the responder (B10)
}

// DZRequirePairing reports whether other devices must pair with a code (or send
// the control token) before they can control this one. Off by default.
//
//export DZRequirePairing
func DZRequirePairing() C.int {
	if config.LoadControl().RequirePairing {
		return 1
	}
	return 0
}

// DZSetRequirePairing persists that setting and applies it to the running
// server. While off, any device on the network that knows the Deezer account id
// can control this one. Returns 1 when saved.
//
//export DZSetRequirePairing
func DZSetRequirePairing(on C.int) C.int {
	if err := setRequirePairing(on != 0); err != nil {
		odlog.Warn("save pairing setting: %v", err)
		return 0
	}
	return 1
}

func setRequirePairing(on bool) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if err := config.SaveRequirePairing(on); err != nil {
		return err
	}
	hosts.SetRequirePairing(on)
	mu.Lock()
	defer mu.Unlock()
	ctrlCfg.RequirePairing = on // a rebuild for another account keeps it
	return nil
}

// DZWebRemoteSetEnabled owns a dedicated pairing-only phone socket.
// Disabling closes the port and revokes paired browser streams.
//
//export DZWebRemoteSetEnabled
func DZWebRemoteSetEnabled(on C.int) {
	setPhoneEnabled(on != 0)
}

// DZWebRemoteInfoJSON returns a malloc'd JSON string (free with DZFree):
//
//	{"enabled":bool,"code":"123456","url":"http://<lanip>:<port>/remote","port":<int>}
//
// code and url are empty strings when the remote is disabled.
//
//export DZWebRemoteInfoJSON
func DZWebRemoteInfoJSON() *C.char {
	srv := hosts.Server(controlhost.WebRemote)
	if srv == nil {
		b, _ := json.Marshal(map[string]any{"enabled": false, "code": "", "url": "", "port": 0})
		return C.CString(string(b))
	}
	port := webRemotePort(srv)
	url := fmt.Sprintf("http://%s:%d/remote", lanIPv4(), port)
	b, _ := json.Marshal(map[string]any{
		"enabled":     true,
		"code":        srv.PairingCode(),
		"connectCode": hosts.ConnectCode(),
		"url":         url,
		"port":        port,
	})
	return C.CString(string(b))
}

// DZWebRemoteQRPNG returns a malloc'd PNG buffer (free with DZFreeBytes) for a
// QR code encoding the web remote URL, writing its size to *outLen. Returns
// nil/0 when the remote is disabled or the URL is unavailable.
//
//export DZWebRemoteQRPNG
func DZWebRemoteQRPNG(outLen *C.int) *C.uchar {
	*outLen = 0
	srv := hosts.Server(controlhost.WebRemote)
	if srv == nil {
		return nil
	}
	port := webRemotePort(srv)
	url := fmt.Sprintf("http://%s:%d/remote", lanIPv4(), port)

	b, err := qrcode.Encode(url, qrcode.Medium, 512)
	if err != nil || len(b) == 0 {
		return nil
	}
	p := C.malloc(C.size_t(len(b)))
	if p == nil {
		return nil
	}
	C.memcpy(p, unsafe.Pointer(&b[0]), C.size_t(len(b)))
	*outLen = C.int(len(b))
	return (*C.uchar)(p)
}

// webRemotePort returns the TCP port the control server is listening on.
func webRemotePort(srv *control.Server) int {
	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		return 7654
	}
	p, _ := strconv.Atoi(port)
	return p
}

// lanIPv4 returns the primary non-loopback IPv4 address of this machine,
// suitable for building a LAN-reachable URL. Falls back to "127.0.0.1".
func lanIPv4() string {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return "127.0.0.1"
}

// Feature transitions are serialized with account refresh. Phone grants
// belong to a separate store and never inherit the local MCP token.
func setPhoneEnabled(on bool) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if !on {
		hosts.StopPhone()
		phoneOwner = ""
		return
	}
	c := curClient()
	if c == nil {
		return
	}
	if phoneOwner != c.Account().UserID {
		hosts.StopPhone()
	}
	id, dev := clientInfo()
	err := hosts.EnablePhone(func(cfg control.Config) *control.Server {
		s := control.New(cfg, engineState, engineAccount, engineCommands(), c)
		s.SetVersion(coreVersion)
		s.SetClientInfo(id, dev)
		s.SetEQ(engineEQ())
		return s
	})
	if err != nil {
		odlog.Warn("phone remote: %v", err)
		return
	}
	phoneOwner = c.Account().UserID
	hosts.OpenConnectWindow()
}

// DZListeningSetting returns -1 for a missing service login, otherwise
// 0/1. Options are 0 private mode, 1 Last.fm, 2 ListenBrainz.
//
//export DZListeningSetting
func DZListeningSetting(option C.int) C.int { return C.int(listening.Setting(int(option))) }

//export DZSetListeningSetting
func DZSetListeningSetting(option, on C.int) C.int {
	if listening.Set(int(option), on != 0) {
		return 1
	}
	return 0
}

//export DZConnectListenBrainz
func DZConnectListenBrainz(token *C.char) C.int {
	if listening.ConnectListenBrainz(C.GoString(token)) {
		return 1
	}
	return 0
}

//export DZEndListening
func DZEndListening() { listening.Close() }
