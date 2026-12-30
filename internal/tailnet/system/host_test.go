package system

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
)

type testSocket struct {
	net.Listener
	bind net.Addr
}

func (s testSocket) Addr() net.Addr { return s.bind }

type testPeer struct{ net.Conn }

func (c testPeer) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("100.80.1.2"), Port: 1234}
}
func (s testSocket) Accept() (net.Conn, error) {
	c, err := s.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return testPeer{c}, nil
}

func testPair(t *testing.T, name string) ([]byte, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(45 * time.Minute), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if !pool.AppendCertsFromPEM(cert) {
		t.Fatal("root")
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), cert...), pool
}

// Every name the settings know grants something, and nothing grants the equalizer.
func TestScopes(t *testing.T) {
	want := map[string]control.Scope{"queue": control.QueueRead | control.QueueWrite, "library": control.Library, "history": control.History}
	for _, name := range config.TailnetAllow {
		if got := scopes([]string{name}); got == 0 || got != want[name] {
			t.Errorf("%s grants %b", name, got)
		}
	}
	if scopes(nil) != 0 || scopes(config.TailnetAllow)&control.Equalizer != 0 {
		t.Error("more than the user allowed")
	}
}

func TestSystemPlayer(t *testing.T) {
	const name = "desk.example.ts.net"
	pair, roots := testPair(t, name)
	var shared, offline, tagged, invalidCert, transferred, moved, replaced, partial atomic.Bool
	var holdRenewal atomic.Bool
	var changeOnLookup atomic.Int32
	renewing := make(chan struct{}, 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "local-tailscaled.sock" || r.Method != "GET" {
			t.Error("wrong LocalAPI request")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/localapi/v0/status":
			if offline.Load() {
				_, _ = io.WriteString(w, `{"BackendState":"Stopped"}`)
				return
			}
			fmt.Fprintf(w, `{"BackendState":"Running","Self":{"ID":"desk","UserID":7,"DNSName":"desk.example.ts.net.","TailscaleIPs":["%s","fd7a:115c:a1e0::1"],"Online":true},"CurrentTailnet":{"MagicDNSSuffix":"example.ts.net"},"CertDomains":["desk.example.ts.net"],"Peer":{"key":{"ID":"phone","UserID":%d,"InNetworkMap":true,"TailscaleIPs":["100.80.1.2"]}}}`, map[bool]string{true: "100.80.1.5", false: "100.80.1.1"}[moved.Load()], map[bool]int{true: 8, false: 7}[transferred.Load()])
		case "/localapi/v0/cert/" + name:
			if r.URL.Query().Get("type") != "pair" || r.URL.Query().Get("min_validity") != "1h0m0s" {
				t.Error("wrong certificate request")
			}
			if invalidCert.Load() {
				_, _ = io.WriteString(w, "bad certificate")
				return
			}
			if holdRenewal.Load() {
				select {
				case renewing <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				return
			}
			_, _ = w.Write(pair)
		case "/localapi/v0/whois":
			if r.URL.Query().Get("addr") != "100.80.1.2:1234" {
				t.Error("wrong socket peer")
			}
			if changeOnLookup.Load() > 0 && changeOnLookup.Add(-1) == 0 {
				shared.Store(true)
			}
			tags := "[]"
			if tagged.Load() {
				tags = `["tag:player"]`
			}
			fmt.Fprintf(w, `{"Node":{"Tags":%s,"StableID":"phone","User":7,"Sharer":%d,"Addresses":["100.80.1.2/32"]},"UserProfile":{"ID":7}}`, tags, map[bool]int{true: 9}[shared.Load()])
		default:
			t.Errorf("unknown API path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	var sockets []string
	d := daemon{http: localClient(func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", api.Listener.Addr().String())
	}), roots: roots,
		device: func(ips []netip.Addr) (link, error) {
			if len(ips) != 2 {
				return link{}, ErrInterface
			}
			if replaced.Load() {
				return link{"tun-test", 12}, nil
			}
			return link{"tun-test", 11}, nil
		},
		listen: func(ctx context.Context, dev string, ap netip.AddrPort) (net.Listener, error) {
			if dev != "tun-test" || partial.Load() && ap.Addr().Is6() {
				return nil, ErrInterface
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			sockets = append(sockets, ln.Addr().String())
			return testSocket{ln, net.TCPAddrFromAddrPort(ap)}, nil
		}}
	var hosts controlhost.Manager
	defer hosts.Close()
	open := func() (*Runtime, error) {
		return d.open(t.Context(), config.Tailnet{Provider: "system", Host: "both", Port: 8443, Allow: []string{"history"}}, &hosts, strings.Repeat("ab", 16), func(c control.Config) *control.Server {
			if c.HTTPS.Scopes != control.History {
				t.Error("paired devices got", c.HTTPS.Scopes)
			}
			return control.New(c, func() control.State { return control.State{State: "playing"} }, func() control.Account { return control.Account{UserID: "7"} }, control.Commands{}, nil)
		})
	}
	partial.Store(true)
	if player, err := open(); err != ErrInterface || player != nil || len(sockets) != 1 {
		t.Fatalf("partial bind %v sockets=%d", err, len(sockets))
	}
	closedSockets(t, sockets)
	sockets = nil
	partial.Store(false)
	invalidCert.Store(true)
	if bad, err := open(); err != ErrCertificate || bad != nil {
		t.Fatalf("invalid PEM: %v", err)
	}
	for _, addr := range sockets {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			_ = c.Close()
			t.Fatal("failed TLS leaked socket")
		}
	}
	sockets = nil
	invalidCert.Store(false)
	h, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if len(sockets) != 2 || h.Origin != "https://"+name+":8443" {
		t.Fatal("incorrect listener set")
	}
	var family atomic.Int32
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", sockets[family.Load()])
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 7 * time.Second}
	request := func(path, token, body string, want int) *http.Response {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r, err := http.NewRequest(method, h.Origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			r.Header.Set("X-OpenDeezer-Session", token)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			resp.Body.Close()
			t.Fatalf("%s: got %d want %d", path, resp.StatusCode, want)
		}
		return resp
	}
	for _, addr := range sockets {
		c, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", addr, &tls.Config{RootCAs: roots, ServerName: "wrong.example.ts.net"})
		if err == nil {
			_ = c.Close()
			t.Fatal("accepted wrong SNI")
		}
	}
	tagged.Store(true)
	request("/remote", "", "", 403).Body.Close()
	tagged.Store(false)
	request("/status", "", "", 401).Body.Close()
	request("/remote", "", "", 200).Body.Close()
	code := h.Player.EnablePairing()
	// Only WhoIs observes the transfer. The enrollment map still shows
	// the old owner throughout both lookups.
	changeOnLookup.Store(2)
	request("/pair", "", fmt.Sprintf(`{"code":%q}`, code), 403).Body.Close()
	if h.Player.PairingCode() != code {
		t.Fatal("transfer consumed the pairing code")
	}
	shared.Store(false)
	resp := request("/pair", "", fmt.Sprintf(`{"code":%q}`, code), 200)
	var session struct{ Token string }
	err = json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	if err != nil || session.Token == "" {
		t.Fatal("missing session")
	}
	family.Store(1)
	request("/status", session.Token, "", 200).Body.Close()
	request("/queue/add", session.Token, `{}`, 403).Body.Close()
	stream := request("/events", session.Token, "", 200)
	defer stream.Body.Close()
	hosts.NotifyFinished("track-42")
	reader := bufio.NewReader(stream.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("no finish event: %v", err)
		}
		if strings.Contains(line, "track-42") {
			break
		}
	}
	// A change of owner without a request from the old controller must
	// permanently invalidate the previous owner's bearer, even if it returns.
	holdRenewal.Store(true)
	transferred.Store(true)
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatalf("stream did not end cleanly on loss of admission: %v", err)
	}
	transferred.Store(false)
	request("/status", session.Token, "", 401).Body.Close()
	h.Player.EnablePairing()
	resp = request("/pair", "", fmt.Sprintf(`{"code":%q}`, h.Player.PairingCode()), 200)
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	request("/status", session.Token, "", 200).Body.Close()
	shared.Store(true)
	request("/status", session.Token, "", 403).Body.Close()
	shared.Store(false)
	request("/status", session.Token, "", 401).Body.Close()
	// A slow certificate operation must not delay idle admission checks.
	select {
	case <-renewing:
	case <-time.After(3 * time.Second):
		t.Fatal("no certificate renewal")
	}
	// Simulate daemon logout while idle. The monitor must stop both
	// families without needing a request to detect the change.
	offline.Store(true)
	select {
	case <-h.Done():
		if h.Err() != ErrOffline {
			t.Fatalf("unexpected stop: %v", h.Err())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon loss left host active")
	}
	closedSockets(t, sockets)
	holdRenewal.Store(false)
	for _, change := range []*atomic.Bool{&moved, &replaced} {
		offline.Store(false)
		sockets = nil
		next, err := open()
		if err != nil {
			t.Fatal(err)
		}
		change.Store(true)
		select {
		case <-next.Done():
			if next.Err() != ErrChanged {
				t.Fatalf("unexpected replacement outcome: %v", next.Err())
			}
		case <-time.After(4 * time.Second):
			next.Close()
			t.Fatal("listener survived provider change")
		}
		closedSockets(t, sockets)
		change.Store(false)
	}
}

func closedSockets(t *testing.T, sockets []string) {
	t.Helper()
	for _, addr := range sockets {
		if c, e := net.DialTimeout("tcp", addr, time.Second); e == nil {
			_ = c.Close()
			t.Error("listener still open")
		}
	}
}
