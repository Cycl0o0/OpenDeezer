//go:build linux && !android

package system

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Opt-in only in an isolated Linux network namespace. The non-persistent
// device disappears with its descriptor. No daemon or tailnet enrollment.
func TestLinuxTUNIngress(t *testing.T) {
	if os.Getenv("OPENDEEZER_TEST_ISOLATED_TUN") != "1" {
		t.Skip("requires disposable Linux network namespace")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0 {
			t.Fatal("requires an isolated namespace with only loopback up")
		}
	}
	ips := []netip.Addr{netip.MustParseAddr("100.80.1.1"), netip.MustParseAddr("fd7a:115c:a1e0::1")}
	create := func() (*os.File, link) {
		fd, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fd.Close() })
		req, err := unix.NewIfreq("odtest0")
		if err != nil {
			t.Fatal(err)
		}
		req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
		if err := unix.IoctlIfreq(int(fd.Fd()), unix.TUNSETIFF, req); err != nil {
			t.Fatal(err)
		}
		ip := func(args ...string) {
			t.Helper()
			if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
				t.Fatalf("ip %v: %s (%v)", args, out, err)
			}
		}
		ip("link", "set", "odtest0", "up")
		ip("addr", "add", ips[0].String()+"/32", "dev", "odtest0")
		ip("-6", "addr", "add", ips[1].String()+"/128", "dev", "odtest0")
		// The IPv6 local table normally selects the address-owning TUN.
		// Make loopback an actual alternative route in this throwaway namespace.
		ip("-6", "route", "replace", "local", ips[1].String()+"/128", "dev", "lo", "metric", "1")
		dev, err := findDevice(ips)
		if err != nil {
			t.Fatal(err)
		}
		return fd, dev
	}
	fd, dev := create()
	if _, err := findDevice([]netip.Addr{netip.MustParseAddr("127.0.0.1")}); !errors.Is(err, ErrInterface) {
		t.Fatal("loopback admitted as TUN")
	}
	for _, ip := range ips {
		source := net.IPv4(127, 0, 0, 1)
		if ip.Is6() {
			source = net.IPv6loopback
		}
		dial := net.Dialer{
			Timeout:   time.Second,
			LocalAddr: &net.TCPAddr{IP: source},
			Control: func(_, _ string, raw syscall.RawConn) error {
				var failure error
				err := raw.Control(func(fd uintptr) {
					failure = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, "lo")
				})
				if err != nil {
					return err
				}
				return failure
			},
		}
		// Prove the loopback route actually reaches this address if the
		// interface restriction is absent. A routing failure alone is not a test.
		plain, err := net.Listen("tcp", netip.AddrPortFrom(ip, 0).String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = plain.Close() }()
		probe, err := dial.DialContext(t.Context(), "tcp", plain.Addr().String())
		if err != nil {
			t.Fatalf("positive control for %v: %v", ip, err)
		}
		_ = probe.Close()
		_ = plain.Close()

		ln, err := listenOnDevice(t.Context(), dev.name, netip.AddrPortFrom(ip, 0))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		bound := ln.Addr().(*net.TCPAddr).AddrPort()
		if bound.Addr() != ip || bound.Port() == 0 {
			t.Fatal("unexpected bind")
		}
		// Force a separate ingress device and a literal loopback source.
		dial.Timeout = 300 * time.Millisecond
		conn, err := dial.DialContext(t.Context(), "tcp", bound.String())
		if err == nil {
			_ = conn.Close()
			t.Fatalf("explicit loopback reached %v", ip)
		}
		if err := ln.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := fd.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := findDevice(ips); err != ErrInterface {
		t.Fatal("missing TUN accepted")
	}
	_, replacement := create()
	if replacement.name != dev.name || replacement.index == dev.index {
		t.Fatal("replacement interface was not distinguished")
	}
}
