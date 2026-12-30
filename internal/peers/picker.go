package peers

import (
	"context"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
)

// Discover gives UDP and anonymous configured-peer lookups one shared budget.
// Keep saved addresses selectable even on an offline network. Only selection
// may look up a session or request the player's state.
func Discover(parent context.Context, timeout time.Duration, selfPort int) []discovery.Device {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	var targets []string
	var origins []string
	var saved []discovery.Device
	seen := map[string]bool{}
	for _, raw := range config.LoadPeers() {
		e, err := ParseEndpoint(raw)
		if err != nil || seen[e.Address()] {
			continue
		}
		seen[e.Address()] = true
		if e.Scheme == "http" {
			targets = append(targets, e.Authority())
		}
		origins = append(origins, e.Origin())
		saved = append(saved, discovery.Device{Name: e.Address(), Addr: e.Address()})
	}

	// Each worker owns a distinct row. Join before publishing the picker.
	wg := probe(ctx, timeout, origins, func(i int, who control.Whoami) {
		d := &saved[i]
		if who.Name != "" {
			d.Name = who.Name
		}
		d.Client, d.Version = who.Client, who.Version
	})
	lan, _ := discovery.DiscoverContext(ctx, timeout, selfPort, targets...)
	wg.Wait()
	if parent.Err() != nil {
		return []discovery.Device{}
	}
	out := make([]discovery.Device, 0, len(lan)+len(saved))
	out = append(out, lan...)
	for _, d := range lan {
		delete(seen, d.Addr)
	}
	for _, d := range saved {
		if seen[d.Addr] {
			out = append(out, d)
		}
	}
	return out
}

// probe asks the devices at origins who they are, without credentials and within
// timeout for all of them. Wait for the result before reading what answered wrote.
func probe(ctx context.Context, timeout time.Duration, origins []string, answered func(i int, who control.Whoami)) *sync.WaitGroup {
	// Reserve time for later rows even if the first four hosts are offline.
	const workers = 4
	rounds := max(1, (len(origins)+workers-1)/workers)
	attempt := min(time.Second, timeout/time.Duration(rounds))
	jobs := make(chan int, len(origins))
	for i := range origins {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(len(origins), workers) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				one, stop := context.WithTimeout(ctx, attempt)
				who, err := control.NewClient(origins[i], "", "").WhoamiContext(one)
				stop()
				if err == nil {
					answered(i, who)
				}
			}
		})
	}
	return &wg
}

// Reachable tells for each saved origin whether a device answers there now.
func Reachable(ctx context.Context, timeout time.Duration, origins []string) []bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := make([]bool, len(origins))
	probe(ctx, timeout, origins, func(i int, _ control.Whoami) { out[i] = true }).Wait()
	return out
}

// Native pickers reserve a handle on the UI thread before dispatching work.
// Closing an old picker can never cancel a newer window's scan.
type scan struct {
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
}

var scans struct {
	sync.Mutex
	next   int32
	active map[int32]*scan
}

func NewScan() int32 {
	scans.Lock()
	defer scans.Unlock()
	if scans.active == nil {
		scans.active = make(map[int32]*scan)
	}
	for {
		scans.next++
		if scans.next <= 0 {
			scans.next = 1
		}
		if scans.active[scans.next] == nil {
			break
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	scans.active[scans.next] = &scan{ctx: ctx, cancel: cancel}
	return scans.next
}

func CancelScan(id int32) {
	scans.Lock()
	s := scans.active[id]
	delete(scans.active, id)
	scans.Unlock()
	if s != nil {
		s.cancel()
	}
}

func RunScan(id int32, timeout time.Duration, selfPort int) []discovery.Device {
	out := []discovery.Device{}
	WithScan(id, func(ctx context.Context) { out = Discover(ctx, timeout, selfPort) })
	return out
}

// WithScan runs another kind of search under the handle and releases it. It does
// nothing when the picker was closed meanwhile.
func WithScan(id int32, run func(context.Context)) {
	scans.Lock()
	s := scans.active[id]
	if s == nil || s.started {
		scans.Unlock()
		return
	}
	s.started = true
	scans.Unlock()
	defer CancelScan(id)
	run(s.ctx)
}
