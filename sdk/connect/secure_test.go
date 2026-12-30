// Lets this test binary trust the certificate of the made-up device below.
//go:debug x509usefallbackroots=1

package connect_test

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/sdk/connect"
)

// A program sets its fallback roots only once. All test servers have the same certificate.
var trustOnce sync.Once

func TestSecureClient(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com:8443" {
			t.Errorf("host %s", r.Host)
		}
		switch r.URL.Path {
		case "/.well-known/opendeezer":
			_, _ = io.WriteString(w, `{"kind":"player","protocol":"opendeezer-connect/1","instance":"abababababababababababababababab","auth":["session"]}`)
		case "/pair":
			_, _ = io.WriteString(w, `{"token":"issued"}`)
		case "/status":
			if r.Header.Get("X-OpenDeezer-Session") != "issued" {
				http.Error(w, `{"error":"pairing required"}`, http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"state":"playing"}`)
		}
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate()) // valid for example.com
	trustOnce.Do(func() { x509.SetFallbackRoots(pool) })
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}

	ep, err := connect.ParseEndpoint("https://Example.com:8443/")
	if err != nil || ep.Origin() != "https://example.com:8443" {
		t.Fatal(ep, err)
	}
	rc, err := connect.NewSecureClient(ep, dial)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Status(); !rc.NeedsPairing(err) {
		t.Fatalf("unpaired: %v", err)
	}
	token, err := rc.Pair("123456")
	if err != nil {
		t.Fatal(err)
	}
	rc.SetSession(token, nil)
	if st, err := rc.Status(); err != nil || st.State != "playing" {
		t.Fatal(st, err)
	}

	// Choosing the address does not weaken the check of the name.
	ep, err = connect.ParseEndpoint("https://desk.example.ts.net:8443")
	if err != nil {
		t.Fatal(err)
	}
	if rc, err = connect.NewSecureClient(ep, dial); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Whoami(); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("a certificate for another name was accepted: %v", err)
	}
}

func TestSecureClientRefusesHTTP(t *testing.T) {
	for _, addr := range []string{"192.0.2.7", "http://192.0.2.7:8443"} {
		ep, err := connect.ParseEndpoint(addr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := connect.NewSecureClient(ep, nil); err == nil {
			t.Errorf("%s was accepted", addr)
		}
	}
	if _, err := connect.NewSecureClient(connect.Endpoint{Scheme: "https", Host: "desk/x", Port: 1}, nil); err == nil {
		t.Error("a hand-made endpoint was not checked")
	}
}
