package control

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecurePairAndRedirect(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed redirect") }))
	defer sink.Close()
	tlsHost := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == playerProbe {
			if r.Header.Get("X-OpenDeezer-Session") != "" || r.Header.Get("X-OpenDeezer-Token") != "" || r.Header.Get("X-OpenDeezer-Account") != "" {
				t.Error("service discovery received credentials")
			}
			_, _ = w.Write([]byte(`{"kind":"player","protocol":"opendeezer-connect/1","instance":"1234567890abcdef1234567890abcdef","auth":["session"]}`))
			return
		}
		if r.URL.Path == "/pair" {
			_, _ = w.Write([]byte(`{"token":"secure"}`))
			return
		}
		if r.Header.Get("X-OpenDeezer-Session") != "secure" {
			t.Error("incorrect HTTPS session")
		}
		http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
	}))
	defer tlsHost.Close()
	c := NewClient(tlsHost.URL, "token", "account")
	c.http.Transport = tlsHost.Client().Transport
	token, err := c.Pair("123456")
	if err != nil {
		t.Fatal(err)
	}
	c.SetSession(token, nil)
	if _, err := c.Status(); err == nil {
		t.Fatal("accepted redirect")
	}
}

func TestCancelIdentityProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("probe left open")
		}
	}))
	defer host.Close()
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := NewClient(host.URL, "", "").WhoamiContext(ctx)
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("probe did not start")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestHTTPSRejectsForeignPlayerBeforeSendingSecrets(t *testing.T) {
	for _, body := range []string{
		`{"kind":"server","protocol":"opendeezer-connect/1","auth":["session"],"instance":"1234567890abcdef1234567890abcdef"}`,
		`{"kind":"player","protocol":"opendeezer-connect/99","auth":["session"],"instance":"1234567890abcdef1234567890abcdef"}`,
		`{"kind":"player","protocol":"opendeezer-connect/1","auth":["account"],"instance":"1234567890abcdef1234567890abcdef"}`,
		`{"kind":"player","protocol":"opendeezer-connect/1","auth":["session"],"instance":"1234567890abcdef1234567890abcdef"}` + strings.Repeat(" ", 4096),
		`null`,
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RequestURI() != playerProbe || r.Method != "GET" ||
				r.Header.Get("X-OpenDeezer-Session") != "" || r.Header.Get("X-OpenDeezer-Account") != "" ||
				r.Header.Get("X-OpenDeezer-Token") != "" {
				t.Errorf("unsupported peer got a credential or a non-probe request on %s", r.URL.Path)
			}
			_, _ = io.WriteString(w, body)
		}))
		c := NewClient(srv.URL, "ambient", "owner")
		c.http.Transport = srv.Client().Transport
		c.SetSession("secret", nil)
		if _, err := c.SelectedState(); !errors.Is(err, ErrIncompatiblePlayer) {
			t.Errorf("selection returned %v", err)
		}
		if _, err := c.Pair("123456"); !errors.Is(err, ErrIncompatiblePlayer) {
			t.Errorf("pair returned %v", err)
		}
		srv.Close()
	}
}

func TestTLSPlayerSelectionAndNativeGrant(t *testing.T) {
	host := httptest.NewUnstartedServer(nil)
	defer host.Close()
	p := &HTTPSPolicy{Origin: "https://" + host.Listener.Addr().String(), InstanceID: "1234567890abcdef1234567890abcdef",
		Admit: func(context.Context, string) (string, error) { return "approved-node", nil }}
	s := New(Config{HTTPS: p}, func() State { return State{State: "playing"} }, func() Account { return Account{Name: "Private name", UserID: "42"} }, Commands{}, nil)
	defer s.Close()
	h, err := s.handler()
	if err != nil {
		t.Fatal(err)
	}
	host.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-OpenDeezer-Account") != "" || r.Header.Get("X-OpenDeezer-Token") != "" {
			t.Error("ambient credential on HTTPS")
		}
		h.ServeHTTP(w, r)
	})
	host.StartTLS()
	c := NewClient(host.URL, "ambient", "42")
	c.http.Transport = host.Client().Transport
	if who, err := c.Whoami(); err != nil || who.Auth != "session" || who.Name != "" {
		t.Fatalf("public probe = %+v, %v", who, err)
	}
	if _, err := c.Identity(); !c.NeedsPairing(err) {
		t.Fatalf("identity before pairing: %v", err)
	}
	token, err := c.Pair(s.EnableConnectPairing())
	if err != nil {
		t.Fatal(err)
	}
	c.SetSession(token, nil)
	if state, err := c.SelectedState(); err != nil || state.State != "playing" {
		t.Fatalf("status: %v, %v", state, err)
	}
	if who, err := c.Identity(); err != nil || who.Name != "Private name" {
		t.Fatalf("identity: %+v, %v", who, err)
	}
	s.RevokeGrants()
	if _, err := c.Status(); !c.NeedsPairing(err) {
		t.Fatalf("stale grant returned %v", err)
	}
}

func TestSelectionRejectsUnrelatedSuccessDocument(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"success":true}`)
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "", "").SelectedState(); !errors.Is(err, ErrIncompatiblePlayer) {
		t.Fatalf("unexpected selection result %v", err)
	}
}
