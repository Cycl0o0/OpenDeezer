package ui

import (
	"context"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	tea "github.com/charmbracelet/bubbletea"
)

// Only the explicit activation of a Flow list grants permission to extend
// this queue. A manual change to its contents ends automatic additions.
type flowQueue struct {
	mix             *deezer.FlowSession
	version         uint64
	pending, resume bool
	deferred        []deezer.Track
	seq             uint64
}

type flowBatchMsg struct {
	flow   *flowQueue
	tracks []deezer.Track
}

func (m *Model) linearFlow() bool {
	return m.flow != nil && m.flow.version == m.q.Version() && !m.episodeMode &&
		!m.q.Shuffle() && m.q.Repeat() == queue.RepeatOff && m.flow.mix.Current()
}

// Start early enough to leave the usual gapless preload path in charge.
func (m *Model) prefetchFlow() tea.Cmd {
	if !m.linearFlow() || m.flow.pending || m.q.Len()-m.q.Index() > 3 {
		return nil
	}
	f := m.flow
	f.pending = true
	if len(f.deferred) != 0 {
		tracks := f.deferred
		f.deferred = nil
		return func() tea.Msg { return flowBatchMsg{flow: f, tracks: tracks} }
	}
	return func() tea.Msg {
		tracks, _ := f.mix.Next()
		return flowBatchMsg{flow: f, tracks: tracks}
	}
}

func (m *Model) finishFlowBatch(msg flowBatchMsg) tea.Cmd {
	f := msg.flow
	if f == nil || f != m.flow || !f.pending {
		return nil
	}
	f.pending = false
	if f.version != m.q.Version() || m.episodeMode || !f.mix.Current() || len(msg.tracks) == 0 {
		// Exhaustion or failure leaves the existing queue playable. Do not
		// schedule another request on every transition through its last rows.
		m.flow = nil
		return nil
	}
	if !m.linearFlow() {
		// Next has already marked these rows as seen. Keep them until
		// linear playback resumes instead of spending a second request.
		f.deferred = msg.tracks
		f.resume = false
		return nil
	}
	atEnd := m.q.Index()+1 == m.q.Len()
	m.q.Append(msg.tracks...)
	f.version = m.q.Version()
	resume := f.resume && f.seq == m.playSeq
	f.resume = false
	if atEnd && resume && m.q.Next() {
		return m.playCurrent()
	}
	if atEnd && m.playing && !m.loading {
		return m.preloadNextCmd()
	}
	return nil
}

// A late radio reply may continue a natural finish only while it still
// belongs to this play request. Stop and a new selection both change playSeq.
func (m *Model) waitForFlow(msg trackFinishedMsg) {
	if msg.Err != "" || !m.playing || m.loading || !m.linearFlow() || !m.flow.pending {
		return
	}
	if t, ok := m.q.Current(); ok && t.ID == msg.trackID && m.q.Index()+1 == m.q.Len() {
		m.flow.resume = true
		m.flow.seq = m.playSeq
	}
}

type flowTunersMsg struct {
	source  *deezer.FlowSession
	options []deezer.FlowTuner
}

// Keep the first batch playable even if the optional header service stalls.
func flowTunersCmd(source *deezer.FlowSession) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		options, _ := source.Tuners(ctx)
		return flowTunersMsg{source, options}
	}
}
