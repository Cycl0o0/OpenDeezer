// The made-up players below have a test certificate. Letting this binary trust it
// is the only way in, since the client offers no setting for that.
//go:debug x509usefallbackroots=1

package main

import (
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// A program sets its fallback roots only once. All test servers have the same certificate.
var trustOnce sync.Once

var trustTestCertificate = sync.OnceFunc(func() {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	trustOnce.Do(func() { x509.SetFallbackRoots(pool) })
})

// securePlayer is an HTTPS player with one code and one session. It fails the test
// when it is sent anything but its own session.
type securePlayer struct {
	*httptest.Server
	code    string
	session atomic.Value
	hits    atomic.Int32
}

func startSecurePlayer(t *testing.T) *securePlayer {
	t.Helper()
	trustTestCertificate()
	p := &securePlayer{code: "123456"}
	p.session.Store("issued")
	p.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		if r.Header.Get("X-OpenDeezer-Token") != "" || r.Header.Get("X-OpenDeezer-Account") != "" {
			t.Errorf("%s was sent a local credential", r.URL.Path)
		}
		switch r.URL.Path {
		case "/.well-known/opendeezer":
			_, _ = io.WriteString(w, `{"kind":"player","protocol":"opendeezer-connect/1","instance":"abababababababababababababababab","auth":["session"]}`)
			return
		case "/pair":
			var b struct{ Code string }
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.Code != p.code {
				http.Error(w, `{"error":"wrong code"}`, http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"token":"issued"}`)
			return
		}
		if s := r.Header.Get("X-OpenDeezer-Session"); s == "" || s != p.session.Load() {
			http.Error(w, `{"error":"pairing required"}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/whoami":
			_, _ = io.WriteString(w, `{"name":"rack","auth":"session"}`)
		case "/status":
			_, _ = io.WriteString(w, `{"state":"playing","track":{"id":"9","title":"Far Away"}}`)
		default:
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func useTempConfig(t *testing.T, tailnet string) string {
	t.Helper()
	for _, key := range []string{"TAILSCALE", "TAILSCALE_HOST", "TAILSCALE_DISCOVERY", "TAILSCALE_HOSTNAME", "TAILSCALE_PORT", "TAILSCALE_PEERS", "CONNECT_PEERS"} {
		t.Setenv("OPENDEEZER_"+key, "")
		_ = os.Unsetenv("OPENDEEZER_" + key)
	}
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	if err := config.WriteFile("tailnet.json", tailnet); err != nil {
		t.Fatal(err)
	}
	return dir
}

func call(name, args string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":{` + args + `}}}`
}

func failed(r rpcResp) bool { return r.Result.(map[string]any)["isError"] == true }

func TestApprovedPlayerNeedsPairing(t *testing.T) {
	p := startSecurePlayer(t)
	other := startSecurePlayer(t)
	dir := useTempConfig(t, `{"version":1,"provider":"system","peers":["`+p.URL+`"]}`)
	base, _ := startControl(t)

	resps := run(t, base,
		call("list_devices", ``),
		call("select_device", `"url":"`+p.URL+`"`),
		call("select_device", `"url":"`+p.URL+`","token":"issued"`),
		call("select_device", `"url":"`+p.URL+`","account":"1"`),
		call("select_device", `"url":"`+other.URL+`"`),
		call("get_status", ``),
	)
	if text := contentText(t, resps[0]); !strings.Contains(text, p.URL) || !strings.Contains(text, `"paired": false`) || !strings.Contains(text, `"count": 1`) {
		t.Fatal(text)
	}
	for i, want := range map[int]string{1: "opendeezer-mcp pair " + p.URL, 2: "no token or account", 3: "no token or account", 4: "approved"} {
		if text := contentText(t, resps[i]); !failed(resps[i]) || !strings.Contains(text, want) {
			t.Errorf("selection %d: %s", i, text)
		}
	}
	if other.hits.Load() != 0 {
		t.Error("a player nobody approved was contacted")
	}
	if text := contentText(t, resps[5]); !strings.Contains(text, `"title": "Song"`) {
		t.Fatalf("the working target was lost: %s", text)
	}

	// Only the user pairs, and only with an approved player.
	if err := pair(base, other.URL, strings.NewReader("123456\n"), io.Discard); err == nil || other.hits.Load() != 0 {
		t.Fatal("paired with a player nobody approved")
	}
	for _, addr := range []string{"127.0.0.1:7654", strings.Replace(p.URL, "https", "http", 1), ""} {
		if err := pair(base, addr, strings.NewReader("123456\n"), io.Discard); err == nil {
			t.Fatalf("paired with %q", addr)
		}
	}
	if err := pair(base, p.URL, strings.NewReader("000000\n"), io.Discard); err == nil || len(loadSessions()) != 0 {
		t.Fatal("a wrong code was accepted")
	}
	if err := pair(base, p.URL, strings.NewReader("123 456\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, sessionFile)); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}

	resps = run(t, base,
		call("list_devices", ``),
		call("select_device", `"url":"`+p.URL+`"`),
		call("get_status", ``),
		call("whoami", ``),
		call("select_device", ``),
		call("get_status", ``),
	)
	if text := contentText(t, resps[0]); !strings.Contains(text, `"paired": true`) {
		t.Fatal(text)
	}
	for i, want := range map[int]string{1: `"name": "rack"`, 2: "Far Away", 3: `"name": "rack"`, 5: `"title": "Song"`} {
		if text := contentText(t, resps[i]); failed(resps[i]) || !strings.Contains(text, want) {
			t.Errorf("answer %d: %s", i, text)
		}
	}
	for _, r := range resps {
		if strings.Contains(contentText(t, r), "issued") {
			t.Fatal("the agent was shown the session")
		}
	}

	// The player restarted: the session is worthless and is dropped.
	p.session.Store("another")
	resps = run(t, base, call("select_device", `"url":"`+p.URL+`"`))
	if text := contentText(t, resps[0]); !failed(resps[0]) || !strings.Contains(text, "opendeezer-mcp pair") || len(loadSessions()) != 0 {
		t.Fatal(text, loadSessions())
	}
}

// The player the server was started with may be an HTTPS one as well.
func TestDefaultHTTPSPlayer(t *testing.T) {
	p := startSecurePlayer(t)
	useTempConfig(t, `{"version":1,"provider":"system"}`)
	resps := run(t, p.URL, call("get_status", ``))
	if text := contentText(t, resps[0]); !failed(resps[0]) || !strings.Contains(text, "opendeezer-mcp pair "+p.URL) {
		t.Fatal(text)
	}
	if err := pair(p.URL, p.URL, strings.NewReader("123456"), io.Discard); err != nil {
		t.Fatal(err)
	}
	// A device of the local network that wants pairing is not mistaken for it.
	lan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/whoami" {
			_, _ = io.WriteString(w, `{"name":"lan","auth":"session"}`)
			return
		}
		http.Error(w, `{"error":"pairing required"}`, http.StatusUnauthorized)
	}))
	t.Cleanup(lan.Close)
	t.Setenv("OPENDEEZER_CONNECT_PEERS", lan.URL)
	resps = run(t, p.URL, call("get_status", ``), call("select_device", ``), call("select_device", `"url":"`+lan.URL+`"`))
	if text := contentText(t, resps[2]); !failed(resps[2]) || strings.Contains(text, "pair "+p.URL) || !strings.Contains(text, lan.URL) {
		t.Fatal(text)
	}
	if text := contentText(t, resps[0]); failed(resps[0]) || !strings.Contains(text, "Far Away") {
		t.Fatal(text)
	}
	if failed(resps[1]) {
		t.Fatal(contentText(t, resps[1]))
	}
}
