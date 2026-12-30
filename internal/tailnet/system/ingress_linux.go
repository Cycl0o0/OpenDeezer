//go:build linux && !android

package system

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const daemonPath = "/var/run/tailscale/tailscaled.sock"

// Check the peer credentials on every Unix connection. Disabling connection
// reuse makes a daemon restart observable even if the addresses are unchanged.
func installed() (*daemon, error) {
	var daemonPID atomic.Int32
	api := localClient(func(ctx context.Context, _, _ string) (net.Conn, error) {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", daemonPath)
		if err != nil {
			return nil, ErrDaemon
		}
		raw, err := c.(*net.UnixConn).SyscallConn()
		var peer *unix.Ucred
		var sockErr error
		if err == nil {
			err = raw.Control(func(fd uintptr) { peer, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
		}
		if err != nil || sockErr != nil || peer == nil || peer.Uid != 0 || peer.Pid <= 0 || (!daemonPID.CompareAndSwap(0, peer.Pid) && daemonPID.Load() != peer.Pid) {
			_ = c.Close()
			return nil, ErrDaemon
		}
		return c, nil
	})
	return &daemon{http: api, device: findDevice, listen: listenOnDevice}, nil
}

// Only accept one active point-to-point TUN owning every requested address.
// Do not guess tailscale0, accept a physical NIC, or treat route prefixes as IPs.
func findDevice(ips []netip.Addr) (link, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return link{}, ErrInterface
	}
	var device link
	seen := map[netip.Addr]bool{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			return link{}, ErrInterface
		}
		for _, a := range addrs {
			addr, err := netip.ParsePrefix(a.String())
			if err != nil || !slices.Contains(ips, addr.Addr()) {
				continue
			}
			flags, err := os.ReadFile("/sys/class/net/" + iface.Name + "/tun_flags")
			bits, e := strconv.ParseUint(strings.TrimSpace(string(flags)), 0, 32)
			if err != nil || e != nil || bits&unix.IFF_TUN == 0 || iface.Flags&net.FlagPointToPoint == 0 ||
				seen[addr.Addr()] || device.index != 0 && device.index != iface.Index {
				return link{}, ErrInterface
			}
			seen[addr.Addr()] = true
			device = link{iface.Name, iface.Index}
		}
	}
	if len(seen) != len(ips) {
		return link{}, ErrInterface
	}
	return device, nil
}

func listenOnDevice(ctx context.Context, dev string, ap netip.AddrPort) (net.Listener, error) {
	network := "tcp6"
	if ap.Addr().Is4() {
		network = "tcp4"
	}
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var sockErr error
		err := raw.Control(func(fd uintptr) {
			sockErr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, dev)
			if sockErr != nil {
				return
			}
			v, e := unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE)
			if e != nil || strings.TrimRight(v, "\x00") != dev {
				sockErr = ErrInterface
			}
		})
		if err != nil || sockErr != nil {
			return ErrInterface
		}
		return nil
	}}
	ln, err := lc.Listen(ctx, network, ap.String())
	if err != nil {
		if errors.Is(err, ErrInterface) {
			return nil, ErrInterface
		}
		return nil, fmt.Errorf("cannot bind %s on port %d; check interface permissions or change --tailscale-port", network, ap.Port())
	}
	return ln, nil
}
