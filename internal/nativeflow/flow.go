// Package nativeflow owns the Flow sessions shared by the desktop and mobile
// bindings. A preview is independent of the currently playing queue.
package nativeflow

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// Access runs a short local operation under the engine queue lock. The
// callback gets a nil queue when controlling a remote player. Writes also
// run under the engine's next-track guard. Never fetch while inside Access.
type Access func(write bool, fn func(*deezer.Client, *queue.Queue))

// Store keeps at most one browsed page and one live queue per engine.
// Call serializes local state with the supplied Access callback.
type Store struct {
	review          *reviewPage
	preview, active *mix
}

type mix struct {
	buffered                      []deezer.Track
	handle                        string
	client                        *deezer.Client
	flow                          *deezer.FlowSession
	cancel                        context.CancelFunc
	ctx                           context.Context
	first                         []deezer.Track
	version                       uint64
	choices                       map[string]deezer.FlowTuner
	edited                        map[string]bool
	seen                          map[string]bool
	fetching, controls, exhausted bool
}

type request struct {
	Index     *int    `json:"index"`
	Action    string  `json:"action"`
	Handle    string  `json:"handle"`
	Version   *uint64 `json:"version"`
	Tuner     string  `json:"tuner"`
	Track     string  `json:"track"`
	Confirmed bool    `json:"confirmed"`
}

type choice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Result is the native reply. Only an ok activation or append returns a new Version.
type Result struct {
	Status   string               `json:"status"`
	Handle   string               `json:"handle,omitempty"`
	Version  uint64               `json:"version,omitempty"`
	Tracks   []bridge.Track       `json:"tracks,omitempty"`
	Tuners   []choice             `json:"tuners,omitempty"`
	Settings *deezer.FlowSettings `json:"settings,omitempty"`
}

func status(s string) Result { return Result{Status: s} }

// Clear runs under the same queue lock as Access on listener replacement.
func (s *Store) Clear() {
	s.closeReview()
	if s.preview != nil {
		s.discard(s.preview)
	}
	s.EndQueue()
}

// EndQueue drops only the playing mix. A separately browsed page remains
// selectable when another controller replaces the music queue.
func (s *Store) EndQueue() {
	if s.active != nil {
		s.discard(s.active)
	}
}

func (s *Store) discard(f *mix) {
	f.cancel()
	if s.preview == f {
		s.preview = nil
	}
	if s.active == f {
		s.active = nil
	}
}

func (s *Store) lookup(handle string) *mix {
	if s.active != nil && s.active.handle == handle {
		return s.active
	}
	if s.preview != nil && s.preview.handle == handle {
		return s.preview
	}
	return nil
}

// Call accepts only a listener key captured when the view opened. No engine
// lock spans a network request. The handle is unique even across logins
// with identical track lists and the same Family member.
func (s *Store) Call(access Access, listener, raw string) Result {
	var req request
	if listener == "" {
		return status("listener")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 4096 || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !req.valid() {
		return status("invalid")
	}
	var work operation
	access(req.Action == "activate", func(c *deezer.Client, q *queue.Queue) {
		work = s.begin(c, q, listener, req)
	})
	if work.result.Status != "" {
		return work.result
	}
	work.fetch(req)
	access(req.Action == "next" && len(work.rows) > 0, func(c *deezer.Client, q *queue.Queue) {
		work.finish(s, c, q, listener, req)
	})
	return work.result
}

// An operation holds only the references captured before network I/O.
// Access serializes changes to the mix itself.
type operation struct {
	mix     *mix
	tuner   deezer.FlowTuner
	rows    []deezer.Track
	choices []deezer.FlowTuner
	err     error
	result  Result
}

func (s *Store) begin(c *deezer.Client, q *queue.Queue, listener string, req request) (op operation) {
	var f *mix
	if c == nil || session.OwnerOf(c).Key() != listener {
		op.result = status("listener")
		return
	}
	if s.active != nil && (q == nil || s.active.version != q.Version()) {
		s.discard(s.active)
	}
	if req.Action == "start" {
		flow := c.NewFlowSession()
		if session.FromIdentity(flow.Identity()).Key() != listener {
			op.result = status("listener")
			return
		}
		op.mix = s.open(c, flow)
		return
	}
	f = s.lookup(req.Handle)
	if f == nil {
		op.result = status("changed")
		return
	}
	if f.client != c || !f.flow.Current() {
		s.discard(f)
		op.result = status("listener")
		return
	}
	if req.Action == "close" {
		s.discard(f)
		op.result = status("ok")
		return
	}
	if req.Tuner != "" {
		var ok bool
		op.tuner, ok = f.choices[req.Tuner]
		if !ok {
			op.result = status("invalid")
			return
		}
	}
	switch req.Action {
	case "tune":
		flow, err := op.tuner.NewSession()
		if err != nil {
			op.result = status("listener")
			return
		}
		choices := f.choices
		f = s.open(c, flow)
		f.choices = choices
	case "activate":
		// Compare and install together. An identical list placed by another
		// controller still supersedes the version captured on the play gesture.
		if f != s.preview || q == nil || q.Version() != *req.Version {
			op.result = status("changed")
			return
		}
		if *req.Index < 0 || *req.Index >= len(f.first) {
			op.result = status("invalid")
			return
		}
		q.Set(f.first, *req.Index)
		s.EndQueue()
		s.active, s.preview = f, nil
		f.version = q.Version()
		f.first = nil
		op.result = Result{Status: "ok", Handle: f.handle, Version: f.version}
	case "next":
		if f != s.active || f.version != *req.Version {
			op.result = status("changed")
			return
		}
		if f.fetching {
			op.result = status("busy")
			return
		}
		if f.exhausted {
			op.result = status("empty")
			return
		}
		if !nearTail(q) {
			op.result = status("paused")
			return
		}
		op.rows, f.buffered = f.buffered, nil
		f.fetching = true
	default:
		if f.controls || len(f.seen) == 0 {
			op.result = status("busy")
			return
		}
		if req.Track != "" && !f.seen[req.Track] {
			op.result = status("invalid")
			return
		}
		if req.Action == "reset" {
			if !f.edited[req.Tuner] {
				op.result = status("changed")
				return
			}
			delete(f.edited, req.Tuner)
		}
		// A refresh supersedes the earlier review even when the new read
		// fails. Only a fresh complete settings reply may re-enable reset.
		if req.Action == "tuners" {
			f.choices = nil
			f.edited = nil
		}
		if req.Action == "settings" {
			delete(f.edited, req.Tuner)
		}
		f.controls = true
	}
	op.mix = f
	return
}

func (op *operation) fetch(req request) {
	// Requests can block for multiple pages. Closing or replacing a queue must
	// stay responsive, and a second tail poll must not spend the following batch.
	f := op.mix
	if req.Action == "start" || req.Action == "tune" || req.Action == "next" {
		if len(op.rows) == 0 {
			op.rows, op.err = f.flow.Next()
		}
	} else {
		ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
		defer cancel()
		switch req.Action {
		case "tuners":
			op.choices, op.err = f.flow.Tuners(ctx)
		case "settings":
			var settings deezer.FlowSettings
			settings, op.err = op.tuner.Settings(ctx)
			if op.err == nil {
				op.result.Settings = &settings
			}
		case "reset":
			op.err = op.tuner.Reset(ctx)
		case "ban", "allow":
			op.err = f.flow.SetTrackBanned(ctx, req.Track, req.Action == "ban")
		}
	}
}

func (op *operation) finish(s *Store, c *deezer.Client, q *queue.Queue, listener string, req request) {
	f, rows, choices, err := op.mix, op.rows, op.choices, op.err
	result := &op.result
	if c != f.client || !f.flow.Current() || session.OwnerOf(c).Key() != listener {
		s.discard(f)
		*result = status("listener")
		return
	}
	if s.lookup(f.handle) != f || (s.active == f && (q == nil || f.version != q.Version())) {
		s.discard(f)
		*result = status("changed")
		return
	}
	result.Status = "ok"
	result.Handle = f.handle
	switch req.Action {
	case "start", "tune", "next":
		f.fetching = false
		if err != nil || len(rows) == 0 {
			if s.preview == f {
				s.discard(f)
			}
			f.exhausted = err == nil
			*result = status("empty")
			if err != nil {
				*result = status("unavailable")
			}
			return
		}
		if req.Action == "next" {
			if !nearTail(q) {
				f.buffered = rows
				*result = status("paused")
				return
			}
			q.Append(rows...)
			f.version = q.Version()
			result.Version = f.version
		}
		for _, row := range rows {
			f.seen[row.ID] = true
		}
		if s.preview == f {
			f.first = rows
		}
		result.Tracks = bridge.FromTracks(rows)
	case "tuners":
		f.controls = false
		if err != nil && len(choices) == 0 {
			*result = status("unavailable")
			return
		}
		if err != nil {
			result.Status = "partial"
		}
		f.choices = make(map[string]deezer.FlowTuner)
		for _, t := range choices {
			f.choices[t.ID] = t
			result.Tuners = append(result.Tuners, choice{t.ID, t.Title})
		}
	case "settings":
		f.controls = false
		if err != nil {
			*result = status("unavailable")
			return
		}
		if f.edited == nil {
			f.edited = make(map[string]bool)
		}
		f.edited[req.Tuner] = result.Settings.Customizable && hasEdits(result.Settings)
	default:
		f.controls = false
		if err != nil {
			*result = status("unconfirmed")
		}
	}
}

func (s *Store) open(c *deezer.Client, flow *deezer.FlowSession) *mix {
	if s.preview != nil {
		s.discard(s.preview)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.preview = &mix{handle: rand.Text(), client: c, flow: flow, ctx: ctx, cancel: cancel, seen: make(map[string]bool), fetching: true}
	return s.preview
}

// Do not consume radio requests on every player poll. Moving the cursor
// back while a page loads defers it until the listener reaches the tail.
func nearTail(q *queue.Queue) bool {
	return q.Index() >= 0 && q.Len()-q.Index() <= 3 && q.Repeat() == queue.RepeatOff && !q.Shuffle()
}

func hasEdits(s *deezer.FlowSettings) bool {
	for _, section := range [][]deezer.FlowCluster{s.Considered, s.Excluded} {
		for _, row := range section {
			if row.Edited {
				return true
			}
		}
	}
	return false
}

func (r request) valid() bool {
	if r.Action == "start" {
		return r == (request{Action: "start"})
	}
	if r.Handle == "" {
		return false
	}
	want := request{Action: r.Action, Handle: r.Handle}
	switch r.Action {
	case "close", "tuners":
	case "next", "activate":
		if r.Action == "activate" {
			if r.Index == nil {
				return false
			}
			want.Index = r.Index
		}
		if r.Version == nil {
			return false
		}
		want.Version = r.Version
	case "tune", "settings", "reset":
		if r.Tuner == "" {
			return false
		}
		want.Tuner = r.Tuner
		want.Confirmed = r.Action == "reset"
	case "ban", "allow":
		if r.Track == "" {
			return false
		}
		want.Track = r.Track
		want.Confirmed = true
	default:
		return false
	}
	return want == r
}
