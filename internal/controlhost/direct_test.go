package controlhost

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

// The socket runs on loopback. Report the exact address a test provider
// would have bound so CI needs neither an overlay interface nor root.
type providerSocket struct {
	net.Listener
	addr *net.TCPAddr
}

func (l providerSocket) Addr() net.Addr { return l.addr }

func TestDirectTLS(t *testing.T) {
	var manager Manager
	defer manager.Close()
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	var calls, admissions atomic.Int32
	lookup := func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		calls.Add(1)
		return &cert, nil
	}
	bind := func(ip net.IP) (providerSocket, *control.Server) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		socket := providerSocket{ln, &net.TCPAddr{IP: ip, Port: port}}
		policy := control.HTTPSPolicy{Origin: fmt.Sprintf("https://example.com:%d", port), InstanceID: "1234567890abcdef1234567890abcdef", Admit: func(_ context.Context, remote string) (string, error) {
			host, _, err := net.SplitHostPort(remote)
			if err != nil || host != "127.0.0.1" {
				return "", fmt.Errorf("wrong socket peer %s", remote)
			}
			admissions.Add(1)
			return "test-node", nil
		}}
		return socket, control.New(control.Config{Addr: socket.Addr().String(), HTTPS: &policy}, func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	}
	local := server("127.0.0.1:0", false)
	if err := manager.Start(Loopback, local); err != nil {
		t.Fatal(err)
	}
	for _, feature := range []Feature{LAN, WebRemote} {
		legacy := server("0.0.0.0:0", true)
		if err := manager.Start(feature, legacy); err != nil {
			t.Fatal(err)
		}
		refused, candidate := bind(net.IPv4(100, 78, 2, 3))
		if err := manager.StartDirect(candidate, refused, lookup); !errors.Is(err, ErrIngressConflict) {
			t.Fatalf("feature %d: %v", feature, err)
		}
		assertClosed(t, refused.Listener.Addr().String())
		if manager.Server(feature) != legacy {
			t.Fatal("failed start replaced legacy socket")
		}
		manager.Stop(feature)
	}
	socket, s := bind(net.IPv4(100, 78, 2, 3))
	addr := socket.Listener.Addr().String()
	if err := manager.StartDirect(s, socket, lookup); err != nil {
		t.Fatal(err)
	}
	for _, feature := range []Feature{LAN, WebRemote} {
		if err := manager.Start(feature, server("0.0.0.0:0", true)); !errors.Is(err, ErrIngressConflict) {
			t.Fatalf("legacy feature %d: %v", feature, err)
		}
	}
	if manager.Server(Loopback) != local {
		t.Fatal("lost loopback during direct start")
	}
	dialer := &net.Dialer{Timeout: time.Second}
	for _, name := range []string{"wrong.example.com", ""} {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: name, RootCAs: roots})
		if err == nil {
			_ = conn.Close()
			t.Fatalf("accepted SNI %q", name)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unapproved name reached certificate lookup")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	resp, err := client.Get("https://example.com:" + fmt.Sprint(socket.addr.Port) + "/.well-known/opendeezer")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || admissions.Load() != 1 {
		t.Fatalf("probe %d admissions %d", resp.StatusCode, admissions.Load())
	}
	next, nextServer := bind(net.IPv4(100, 78, 2, 3))
	if err := manager.StartDirect(nextServer, next, lookup); err != nil {
		t.Fatal(err)
	}
	assertClosed(t, addr)
	v6, second := bind(net.ParseIP("fd7a:115c:a1e0::1"))
	if err := manager.StartDirect(second, v6, lookup); err != nil {
		t.Fatal(err)
	}
	manager.Stop(Tailnet4)
	assertClosed(t, next.Listener.Addr().String())
	if err := manager.Start(LAN, server("0.0.0.0:0", true)); !errors.Is(err, ErrIngressConflict) {
		t.Fatalf("IPv6 still active: %v", err)
	}
	manager.Stop(Tailnet6)
	assertClosed(t, v6.Listener.Addr().String())
	if err := manager.Start(LAN, server("0.0.0.0:0", true)); err != nil {
		t.Fatal(err)
	}
}

func TestDirectRejectsWrongPolicyAndWildcard(t *testing.T) {
	var manager Manager
	defer manager.Close()
	for _, tc := range []struct {
		addr   string
		secure bool
	}{
		{"127.0.0.1:0", false}, {"0.0.0.0:0", true}, {"127.0.0.1:0", true},
	} {
		addr := tc.addr
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(time.Second))
		s := server(ln.Addr().String(), true)
		if tc.secure {
			policy := &control.HTTPSPolicy{InstanceID: "1234567890abcdef1234567890abcdef", Origin: fmt.Sprintf("https://example.com:%d", ln.Addr().(*net.TCPAddr).Port), Admit: func(context.Context, string) (string, error) { return "node", nil }}
			s = control.New(control.Config{Addr: ln.Addr().String(), HTTPS: policy}, nil, nil, control.Commands{}, nil)
		}
		if err := manager.StartDirect(s, ln, func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, nil }); err == nil {
			t.Fatalf("accepted unsafe socket %v", tc)
		}
		if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Fatal("listener leaked")
		}
	}
}
