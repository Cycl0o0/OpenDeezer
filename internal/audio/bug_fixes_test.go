package audio

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

type mockOutput struct {
	lostHandler func(string)
}

func (m *mockOutput) start(read func(out []byte) int) error { return nil }
func (m *mockOutput) devices() ([]Device, error)            { return nil, nil }
func (m *mockOutput) setDevice(id string) error             { return nil }
func (m *mockOutput) currentDevice() string                 { return "" }
func (m *mockOutput) suspend(on bool) error                 { return nil }
func (m *mockOutput) setLostHandler(fn func(string))        { m.lostHandler = fn }
func (m *mockOutput) close()                                {}
func (m *mockOutput) deviceDown() bool                      { return false }
func (m *mockOutput) latencyFrames() int                    { return 0 }

func TestB4ErroredFinish(t *testing.T) {
	out := &mockOutput{}
	p := &Player{out: out, stopMgr: make(chan struct{})}
	p.state.Store(int32(Stopped))
	p.lastErr.Store("")
	p.format.Store("")
	p.gainFac.Store(math.Float64bits(1))
	p.sleepGain.Store(math.Float64bits(1))
	p.gapless.Store(true)
	p.setVolume(1.0)
	p.out.setLostHandler(p.onDeviceLost)
	go p.manage()
	defer p.Close()

	src := newSource(&deezer.StreamPlan{Format: "MP3"}, 1000)
	defer src.kill()
	src.setErr(fmt.Errorf("test decode error"))
	src.eof.Store(true)

	p.cur.Store(src)
	p.state.Store(int32(Playing))

	finishedCalled := make(chan bool, 1)
	p.SetOnFinish(func(Finish) {
		finishedCalled <- true
	})

	select {
	case <-finishedCalled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("onFinish was not called on errored finish")
	}

	if p.State() != Errored {
		t.Errorf("player state = %v, want Errored", p.State())
	}
	if p.LastError() != "test decode error" {
		t.Errorf("player lastErr = %q, want %q", p.LastError(), "test decode error")
	}
}

func TestB16SetOnFinishRace(t *testing.T) {
	out := &mockOutput{}
	p := &Player{out: out, stopMgr: make(chan struct{})}
	p.state.Store(int32(Stopped))
	p.lastErr.Store("")
	p.format.Store("")
	p.gainFac.Store(math.Float64bits(1))
	p.sleepGain.Store(math.Float64bits(1))
	p.gapless.Store(true)
	p.setVolume(1.0)
	p.out.setLostHandler(p.onDeviceLost)
	go p.manage()
	defer p.Close()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			p.SetOnFinish(func(Finish) {})
			p.SetOnFinish(nil)
		}
		close(done)
	}()

	src := newSource(&deezer.StreamPlan{Format: "MP3"}, 1000)
	defer src.kill()
	p.cur.Store(src)
	p.state.Store(int32(Playing))

	<-done
}

func TestStreamClientRedirectsStayPublic(t *testing.T) {
	if streamHTTPClient.CheckRedirect == nil {
		t.Fatal("streamHTTPClient.CheckRedirect must be set")
	}
	for u, allowed := range map[string]bool{
		"https://cdn.example.com/ep.mp3": true,
		"http://cdn.example.com/ep.mp3":  true,
		"http://127.0.0.1:7654/status":   false,
		"http://169.254.169.254/latest":  false,
		"https://[::1]/x":                false,
		"ftp://cdn.example.com/ep.mp3":   false,
	} {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if err := streamHTTPClient.CheckRedirect(req, nil); (err == nil) != allowed {
			t.Errorf("stream redirect to %s: err = %v, allowed = %v", u, err, allowed)
		}
	}
}
