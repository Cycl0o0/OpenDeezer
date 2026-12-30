package system

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

const playerAnswer = `{"kind":"player","protocol":"opendeezer-connect/1","instance":"abababababababababababababababab","auth":["session"]}`

// madeUpTailnet answers for the daemon and for every device. No real daemon, no
// name lookup and no address outside this process is involved.
type madeUpTailnet struct {
	t     *testing.T
	mu    sync.Mutex
	st    status
	cert  tls.Certificate
	roots *x509.CertPool
	serve map[netip.Addr]http.HandlerFunc // what answers there; no entry: refused
	hang  bool                            // the others never answer, half of them after accepting
	calls []netip.AddrPort
	open  int // connections being made
	most  int
}

// newTailnet has a certificate that is valid for every name of example.ts.net.
func newTailnet(t *testing.T) *madeUpTailnet {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"*.example.ts.net"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	// A bubble's clock starts in the year 2000.
	leaf.NotBefore = time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf.NotAfter = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	n := &madeUpTailnet{t: t, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots: x509.NewCertPool(), serve: map[netip.Addr]http.HandlerFunc{}}
	n.roots.AddCert(parsed)
	n.st = status{BackendState: "Running", Self: device("me", 7, "me", "100.64.0.1"), Peer: map[string]node{}}
	n.st.CurrentTailnet.MagicDNSSuffix = "example.ts.net"
	return n
}

func device(id string, user uint64, name string, ips ...string) node {
	n := node{ID: id, UserID: user, DNSName: name + ".example.ts.net.", Online: true, InNetworkMap: true}
	for _, ip := range ips {
		n.TailscaleIPs = append(n.TailscaleIPs, netip.MustParseAddr(ip))
	}
	return n
}

func (n *madeUpTailnet) add(p node) { n.st.Peer[p.ID] = p }

func (n *madeUpTailnet) suggestions() *Suggestions {
	api := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/localapi/v0/status" {
			n.t.Errorf("the daemon was asked for %s", r.URL.Path)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		b, err := json.Marshal(n.st)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, err
	})
	return &Suggestions{
		open: func() (*daemon, error) { return &daemon{http: &http.Client{Transport: api}, roots: n.roots}, nil },
		dial: n.dial,
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (n *madeUpTailnet) dial(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	n.mu.Lock()
	n.calls = append(n.calls, to)
	n.open++
	n.most = max(n.most, n.open)
	h, hang := n.serve[to.Addr()], n.hang
	n.mu.Unlock()
	defer func() { n.mu.Lock(); n.open--; n.mu.Unlock() }()
	if h == nil {
		if hang && to.Addr().As4()[3]%2 == 0 {
			silent, _ := net.Pipe()
			return silent, nil
		}
		if hang {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("refused")
	}
	here, there := net.Pipe()
	go func() {
		c := tls.Server(there, &tls.Config{Certificates: []tls.Certificate{n.cert}})
		_ = http.Serve(&oneConn{c: c}, h)
	}()
	return here, nil
}

// oneConn is a listener for a single connection.
type oneConn struct{ c net.Conn }

func (l *oneConn) Accept() (net.Conn, error) {
	if l.c == nil {
		return nil, net.ErrClosed
	}
	c := l.c
	l.c = nil
	return c, nil
}
func (l *oneConn) Close() error   { return nil }
func (l *oneConn) Addr() net.Addr { return &net.TCPAddr{} }

func answers(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }
}

func names(list []Suggestion) (out []string) {
	for _, s := range list {
		out = append(out, s.Name)
	}
	return out
}

var askPeers = config.Tailnet{Provider: "system", Host: "off", Port: 8443, Discovery: "peers"}

func TestSuggestionsAskOnlyOwnDevices(t *testing.T) {
	n := newTailnet(t)
	add := func(p node, change func(*node)) {
		if change != nil {
			change(&p)
		}
		n.add(p)
		for _, ip := range p.TailscaleIPs {
			n.serve[ip] = answers(playerAnswer)
		}
	}
	add(device("desk", 7, "desk", "100.64.0.2", "fd7a:115c:a1e0::2"), nil)
	add(device("saved", 7, "saved", "100.64.0.3"), nil)
	add(device("tagged", 99, "rack", "100.64.0.4"), func(p *node) { p.Tags = []string{"tag:player"} })
	add(device("other", 8, "other", "100.64.0.5"), nil)
	add(device("offline", 7, "offline", "100.64.0.6"), func(p *node) { p.Online = false })
	add(device("expired", 7, "expired", "100.64.0.7"), func(p *node) { p.Expired = true })
	add(device("keyold", 7, "keyold", "100.64.0.8"), func(p *node) { p.KeyExpiry = time.Now().Add(-time.Minute) })
	add(device("shared", 7, "shared", "100.64.0.9"), func(p *node) { p.AltSharerUserID = 8 })
	add(device("sharee", 7, "sharee", "100.64.0.10"), func(p *node) { p.ShareeNode = true })
	add(device("left", 7, "left", "100.64.0.11"), func(p *node) { p.InNetworkMap = false })
	add(device("routed", 7, "routed", "192.168.1.9"), nil)
	add(device("twin1", 7, "twin", "100.64.0.12"), nil)
	add(device("twin2", 7, "twin", "100.64.0.13"), nil)
	add(device("same1", 7, "same1", "100.64.0.14"), nil)
	add(device("same2", 7, "same2", "100.64.0.14"), nil)
	add(device("evil", 7, "x", "100.64.0.15"), func(p *node) { p.DNSName = "\x1b[31mdesk\n.example.ts.net." })
	add(device("away", 7, "x", "100.64.0.16"), func(p *node) { p.DNSName = "desk.elsewhere.ts.net." })
	add(device("deep", 7, "a.b", "100.64.0.17"), nil)
	add(device("me", 7, "me2", "100.64.0.18"), nil)

	cfg := askPeers
	cfg.Peers = []string{"https://saved.example.ts.net:8443"}
	got, err := n.suggestions().Search(t.Context(), cfg)
	if err != nil || !slices.Equal(names(got), []string{"desk"}) || got[0].Origin != "https://desk.example.ts.net:8443" {
		t.Fatal(names(got), err)
	}
	if len(n.calls) != 1 || n.calls[0].String() != "100.64.0.2:8443" {
		t.Fatal("asked", n.calls)
	}
	// Tagged devices belong to nobody, so only the tag the user named is asked.
	cfg.PlayerTag = "tag:player"
	if got, err := n.suggestions().Search(t.Context(), cfg); err != nil || !slices.Equal(names(got), []string{"desk", "rack"}) {
		t.Fatal(names(got), err)
	}
	// A tagged device has no owner whose devices it could ask.
	n.st.Self.Tags = []string{"tag:other"}
	if got, err := n.suggestions().Search(t.Context(), askPeers); err != nil || len(got) != 0 {
		t.Fatal(names(got), err)
	}
}

// A device's web server is not a player, whatever it answers, and is not told
// anything about this one.
func TestSuggestionsIgnoreOtherServices(t *testing.T) {
	n := newTailnet(t)
	for i, h := range []http.HandlerFunc{
		answers(playerAnswer),
		answers("<html>router</html>"),
		answers(strings.Replace(playerAnswer, "connect/1", "connect/9", 1)),
		answers(strings.Replace(playerAnswer, "session", "browser", 1)),
		answers(playerAnswer + strings.Repeat(" ", 5000)),
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://d0.example.ts.net:8443"+r.URL.Path, http.StatusFound)
		},
	} {
		ip := fmt.Sprintf("100.64.1.%d", i)
		n.add(device(fmt.Sprintf("d%d", i), 7, fmt.Sprintf("d%d", i), ip))
		n.serve[netip.MustParseAddr(ip)] = func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/.well-known/opendeezer" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				t.Errorf("asked %s %s %v", r.Method, r.URL, r.Header)
			}
			for name := range r.Header {
				if strings.HasPrefix(name, "X-") {
					t.Errorf("sent %s", name)
				}
			}
			h(w, r)
		}
	}
	got, err := n.suggestions().Search(t.Context(), askPeers)
	if err != nil || !slices.Equal(names(got), []string{"d0"}) || len(n.calls) != 6 {
		t.Fatal(names(got), len(n.calls), err)
	}
	// Without a valid certificate nobody is a player.
	n.roots = x509.NewCertPool()
	if got, err := n.suggestions().Search(t.Context(), askPeers); err != nil || len(got) != 0 {
		t.Fatal(names(got), err)
	}
}

func TestSuggestionsBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newTailnet(t)
		n.hang = true
		for i := range 3000 {
			n.add(device(fmt.Sprintf("n%04d", i), 7, fmt.Sprintf("n%04d", i), fmt.Sprintf("100.65.%d.%d", i/250, i%250)))
		}
		last := netip.MustParseAddr("100.65.0.20")
		n.serve[last] = answers(playerAnswer)
		s := n.suggestions()
		start := time.Now()
		got, err := s.Search(t.Context(), askPeers)
		if took := time.Since(start); err != nil || took > 3*time.Second || n.most > 4 || len(n.calls) > 32 {
			t.Fatalf("%v: %d calls, %d at once, %v", took, len(n.calls), n.most, err)
		}
		// The player is the twenty-first device: a second search gets there.
		if len(got) != 0 {
			t.Fatal("the test expects a player the first search has no time for")
		}
		// Later than failures are remembered, it still goes on instead of starting over.
		time.Sleep(20 * time.Second)
		first := len(n.calls)
		if got, err = s.Search(t.Context(), askPeers); err != nil || !slices.Equal(names(got), []string{"n0020"}) {
			t.Fatal(names(got), err)
		}
		if slices.Contains(n.calls[first:], n.calls[0]) {
			t.Fatal("the second search began again")
		}
		// It stays listed while the search moves on, also once its answer is old.
		for range 30 {
			time.Sleep(5 * time.Second)
			if got, err = s.Search(t.Context(), askPeers); err != nil || !slices.Equal(names(got), []string{"n0020"}) {
				t.Fatal(names(got), err)
			}
		}
		// Refused at once: the count is the limit, not the time.
		n.hang, n.calls = false, nil
		if _, err := s.Search(t.Context(), askPeers); err != nil || len(n.calls) != 32 {
			t.Fatal(len(n.calls), err)
		}
		// Closing the picker ends every connection before the search returns.
		n.hang = true
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		start = time.Now()
		if got, err := s.Search(ctx, askPeers); err == nil || got != nil || time.Since(start) != 100*time.Millisecond || n.open != 0 {
			t.Fatal(names(got), err, time.Since(start), n.open)
		}
		synctest.Wait()
	})
}

// What was suggested is dialled only while it is still the same device of the
// same user, at the address the daemon gives now.
func TestSuggestedDeviceIsCheckedBeforeEachConnection(t *testing.T) {
	n := newTailnet(t)
	n.add(device("desk", 7, "desk", "100.64.0.2"))
	n.serve[netip.MustParseAddr("100.64.0.2")] = answers(playerAnswer)
	n.serve[netip.MustParseAddr("100.64.0.3")] = answers(playerAnswer)
	got, err := n.suggestions().Search(t.Context(), askPeers)
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	dial := func() error {
		c, err := got[0].Dial(t.Context(), "tcp", "ignored.example:1")
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	n.add(device("desk", 7, "desk", "100.64.0.3"))
	if err := dial(); err != nil || n.calls[len(n.calls)-1].String() != "100.64.0.3:8443" {
		t.Fatal(n.calls, err)
	}
	calls := len(n.calls)
	n.add(device("desk", 8, "desk", "100.64.0.3"))
	if err := dial(); err != ErrGone {
		t.Fatal("another owner:", err)
	}
	delete(n.st.Peer, "desk")
	n.add(device("new", 7, "desk", "100.64.0.3"))
	if err := dial(); err != ErrGone {
		t.Fatal("another device with the same name:", err)
	}
	n.st.BackendState = "Stopped"
	if err := dial(); err != ErrOffline || len(n.calls) != calls {
		t.Fatal(err, n.calls)
	}
}
