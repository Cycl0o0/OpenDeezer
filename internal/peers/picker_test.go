package peers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
)

func pickerConfig(t *testing.T, addresses ...string) {
	t.Helper()
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("OPENDEEZER_CONNECT_PEERS", strings.Join(addresses, ","))
}

func TestScanCancellationIsPerPicker(t *testing.T) {
	started, ended := make(chan struct{}, 2), make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			ended <- struct{}{}
		case <-time.After(5 * time.Second):
			t.Error("request survived its picker")
		}
	}))
	defer srv.Close()
	pickerConfig(t, srv.URL)
	old, current := NewScan(), NewScan()
	defer CancelScan(current)
	CancelScan(old)
	if got := RunScan(old, time.Minute, 0); len(got) != 0 {
		t.Fatal("dismissed scan started on worker")
	}
	results := make(chan []discovery.Device, 1)
	go func() { results <- RunScan(current, time.Minute, 0) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
	}
	CancelScan(old)
	select {
	case <-ended:
		t.Fatal("an old dismissal cancelled a different picker")
	case <-time.After(25 * time.Millisecond):
	}
	CancelScan(current)
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("HTTP probe still running after dismissal")
	}
	select {
	case got := <-results:
		if len(got) != 0 {
			t.Fatal("closed picker published rows")
		}
	case <-time.After(time.Second):
		t.Fatal("worker still running after dismissal")
	}
}

func TestScanDeadlineStopsSlowProbesAndPreservesSavedOrder(t *testing.T) {
	// Fill the first wave. A single shared per-worker timeout would leave
	// the next player unreachable on every refresh.
	stopped := make(chan struct{}, 4)
	var addresses []string
	for range 4 {
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
				stopped <- struct{}{}
			case <-time.After(5 * time.Second):
				t.Error("probe outlived scan")
			}
		}))
		defer slow.Close()
		addresses = append(addresses, slow.Listener.Addr().String())
	}
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/whoami" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" ||
			r.Header.Get("X-OpenDeezer-Session") != "" || r.Header.Get("X-OpenDeezer-Token") != "" ||
			r.Header.Get("X-OpenDeezer-Account") != "" {
			t.Error("unexpected picker request")
		}
		fmt.Fprint(w, `{"name":"Office","version":"4.2"}`)
	}))
	defer fast.Close()
	b := fast.Listener.Addr().String()
	addresses = append(addresses, b, "https://"+b)
	pickerConfig(t, append(addresses, fast.URL)...)
	id := NewScan()
	rows := RunScan(id, 700*time.Millisecond, 0)
	for range 4 {
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("HTTP request continued after collection deadline")
		}
	}
	// Other processes sharing the discovery port can reply too.
	start := len(rows) - len(addresses)
	if start < 0 {
		t.Fatalf("missing saved peers: %+v", rows)
	}
	for i, addr := range addresses {
		row := rows[start+i]
		want := addr
		if addr == b {
			want = "Office"
		}
		if row.Addr != addr || row.Name != want {
			t.Fatalf("saved row %d: %+v, want %s at %s", i, row, want, addr)
		}
	}
	if rows := RunScan(id, time.Second, 0); len(rows) != 0 {
		t.Fatal("replayed completed scan")
	}
}
