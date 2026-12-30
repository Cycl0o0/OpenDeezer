package audio

import odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"

// Progress belongs to one play, including its listener. Only the manager and
// control paths touch storage. Checkpoint captures order before dispatching I/O.
type Progress interface {
	Resume(durationMS int64) int64
	Checkpoint(positionMS int64) func() error
	End(positionMS int64, complete bool) error
}

func (p *Player) startProgress(s *source, progress Progress) {
	s.progress = progress
	pos := progress.Resume(s.durMS)
	if pos <= 0 {
		return
	}
	off := pos * bytesPerSec / 1000
	off -= off % frameBytes
	s.requestSeek(off)
	p.played.Store(off)
	s.savedMS = pos

	// History may have no duration, and dynamic ads can shorten a recording.
	// The first MP3 seek already needs the frame index. Check it in the
	// decoder's native rate before the decoder can seek past its last frame.
	s.checkResume = func(m *mp3Stream) error {
		if err := m.ensureIndex(); err != nil {
			return err
		}
		frame := off / frameBytes
		if frame*int64(m.SampleRate())/sampleRate < m.dec.Length()/frameBytes {
			return nil
		}
		// The newly indexed decoder is still at the beginning. A manual
		// seek or replacement during the download owns its own clock.
		p.progressMu.Lock()
		defer p.progressMu.Unlock()
		if p.cur.Load() == s && s.seekTo.CompareAndSwap(off, -1) {
			p.played.Store(0)
			s.savedMS = 0
		}
		return nil
	}
}

// SaveProgress flushes the current position when a host saves its session.
func (p *Player) SaveProgress() {
	p.progressMu.Lock()
	defer p.progressMu.Unlock()
	if s := p.cur.Load(); s != nil && s.progress != nil && s.audible.Load() {
		if save := s.progress.Checkpoint(p.PositionMS()); save != nil {
			if err := save(); err != nil {
				odlog.Warn("audio: save progress: %v", err)
			}
		}
	}
}

func (p *Player) checkpoint(s *source, force bool) {
	p.progressMu.Lock()
	defer p.progressMu.Unlock()
	if p.cur.Load() != s || !s.audible.Load() {
		return
	}
	pos := p.PositionMS()
	delta := pos - s.savedMS
	if delta == 0 || (!force && delta < 15000 && delta > -15000) {
		return
	}
	p.saveCheckpoint(s, pos)
}

// saveCheckpoint is called under progressMu, including explicit backward seeks.
func (p *Player) saveCheckpoint(s *source, pos int64) {
	s.savedMS = pos
	if save := s.progress.Checkpoint(pos); save != nil {
		go func() {
			if err := save(); err != nil {
				odlog.Warn("audio: checkpoint: %v", err)
			}
		}()
	}
}

func (p *Player) endProgress(s *source, clean bool) {
	pos := int64(0)
	if s.audible.Load() {
		pos = p.PositionMS()
	}
	if err := s.progress.End(pos, clean && s.audible.Load()); err != nil {
		odlog.Warn("audio: end progress: %v", err)
	}
}

// Serialize a drained episode with Stop and replacement. Finish the outgoing
// write before a replay can read its position, even for end-of-track sleep.
func (p *Player) advance(cur, next *source, end Finish) bool {
	if cur.progress != nil {
		p.progressMu.Lock()
		defer p.progressMu.Unlock()
		if p.cur.Load() != cur || cur.seekTo.Load() >= 0 || !cur.eof.Load() || cur.ring.buffered() != 0 {
			return false
		}
		p.endProgress(cur, end.Err == "")
	}
	return p.cur.CompareAndSwap(cur, next)
}
