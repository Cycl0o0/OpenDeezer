package ui

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type savedPage int

const (
	savedShelf savedPage = iota
	savedSongs
	savedJob
	savedRemoval
)

// Commands capture this instance. Never recycle it on a same-user login:
// even an unstarted command must lose its authority.
type savedMusic struct {
	engine                offline.Controller
	owner                 string
	seq                   uint64
	page                  savedPage
	source                offline.Source
	job                   string
	items                 []mediacache.Collection
	playable              []deezer.Track
	rows                  []mediacache.CollectionTrack
	playIndex             int
	queueVersion, playSeq uint64
	result                offline.Result
	busy                  bool
	under                 *page // what it was opened from, nil for the home menu
}

type savedReply struct {
	state  *savedMusic
	seq    uint64
	action string
	result offline.Result
}
type savedTick struct {
	state *savedMusic
	seq   uint64
}

func (m *Model) closeSaved() {
	if m.saved != nil {
		m.saved.engine.Bind(nil, "")
	}
	m.saved = nil
	if m.screen == screenSaved {
		m.returnToMenu()
		m.list.SetItems(nil)
		m.status = ""
	}
}

// leaveSaved shows again what the saved lists were opened from.
func (m *Model) leaveSaved() {
	if m.screen != screenSaved {
		return
	}
	if s := m.saved; s != nil && s.under != nil {
		m.showPage(*s.under)
	} else {
		m.returnToMenu()
	}
	m.status = ""
}

func (m *Model) bindSaved() {
	m.closeSaved()
	if m.client == nil || m.cache == nil {
		return
	}
	s := &savedMusic{}
	s.engine.SetCache(m.cache)
	s.engine.Bind(m.client, offline.LastOwner(m.client))
	s.owner = s.engine.Listener()
	if s.owner != "" {
		m.saved = s
	}
}

func savedMenuItem() row {
	return row{kind: rowMenu, action: actSaved, title: i18n.T("Offline collections"), desc: i18n.T("Albums, playlists and Liked Songs")}
}

func (s *savedMusic) request(action string, src offline.Source) tea.Cmd {
	s.seq++
	seq := s.seq
	s.busy = true
	req := map[string]string{"action": action}
	switch action {
	case "play":
		req["action"] = "list"
	case "shelf":
		req["action"] = "status"
	case "start", "cancel", "status":
		req["job"] = s.job
	case "forget", "prepare":
		req["kind"], req["id"] = src.Kind, src.ID
		if action == "prepare" {
			req["title"], req["cover"] = src.Title, src.Cover
		}
	}
	raw, _ := json.Marshal(req)
	owner := s.owner
	return func() tea.Msg {
		result := s.engine.Call(owner, string(raw))
		result = s.releaseOversize(result)
		return savedReply{s, seq, action, result}
	}
}

func (s *savedMusic) releaseOversize(result offline.Result) offline.Result {
	// Release a rejected quote before returning to the UI, even if the
	// listener has already navigated away. Never cancel a replacement job.
	if result.Status == "ready" && result.Job != "" && result.Estimate != nil && result.Estimate.Required > result.Estimate.Available {
		cancel, _ := json.Marshal(map[string]string{"action": "cancel", "job": result.Job})
		if reply := s.engine.Call(s.owner, string(cancel)); reply.Status == "cancelled" {
			result.Status = "full"
		} else {
			result = reply
		}
	}
	return result
}

func (m *Model) savedItems(title string, items []list.Item) {
	m.screen = screenSaved
	m.list.ResetFilter()
	m.loading = false
	m.list.Title = title
	m.list.SetItems(items)
	m.list.ResetSelected()
	m.status = ""
}

func (m *Model) openSaved(src offline.Source) tea.Cmd {
	s := m.saved
	if m.cache == nil {
		m.status = i18n.T("The stream cache is off. Set its size in Settings (press ,) and restart.")
		return nil
	}
	if s == nil {
		m.status = i18n.T("Sign in to access saved lists")
		return nil
	}
	if m.screen != screenSaved {
		m.restoreList()
		s.under = nil
		if !m.atHome() {
			p := m.currentPage()
			s.under = &p
		}
	}
	s.page = savedShelf
	s.source = src
	s.job = ""
	s.result = offline.Result{}
	s.playable = nil
	s.items = nil
	s.rows = nil
	m.savedItems(i18n.T("Offline collections"), nil)
	m.status = i18n.T("Loading…")
	if src.Kind == "" {
		// Read status first. A terminal job stops polling, so its rows must
		// be read after publication even if it finishes as the shelf opens.
		return s.request("shelf", src)
	}
	s.page = savedJob
	return s.request("prepare", src)
}

func (m *Model) selectedSave() offline.Source {
	it, ok := m.list.SelectedItem().(row)
	if !ok {
		return offline.Source{}
	}
	switch it.kind {
	case rowAlbum:
		return offline.Source{Kind: "album", ID: it.album.ID, Title: it.album.Name, Cover: it.album.ArtworkURL}
	case rowPlaylist:
		return offline.Source{Kind: "playlist", ID: it.playlist.ID, Title: it.playlist.Name, Cover: it.playlist.ArtworkURL}
	case rowMenu:
		if it.action == actLiked {
			return offline.Source{Kind: "liked", Title: i18n.T("Liked Songs")}
		}
	}
	return offline.Source{}
}

func savedName(src offline.Source) string {
	if src.Kind == "liked" {
		return i18n.T("Liked Songs")
	}
	if src.Title != "" {
		return src.Title
	}
	return src.ID
}

func (m *Model) savedResponse(msg savedReply) tea.Cmd {
	s := m.saved
	if s == nil || msg.state != s || s.seq != msg.seq || m.screen != screenSaved {
		return nil
	}
	s.busy = false
	r := msg.result
	if !m.validSaved() || r.Status == "listener" {
		m.closeSaved()
		m.list.SetItems(m.menuRows())
		return nil
	}
	if msg.action == "play" {
		if r.Status != "ok" || r.Collections == nil {
			m.status = savedStatus(r.Status)
			return nil
		}
		s.items = *r.Collections
		for _, c := range s.items {
			if c.Kind != s.source.Kind || c.ID != s.source.ID {
				continue
			}
			if m.q.Version() != s.queueVersion || m.playSeq != s.playSeq {
				return nil
			}
			// A completed download may shift the playable offset of a
			// duplicate. Keep the original row only if the order still matches.
			if !slices.Equal(c.Tracks, s.rows) {
				if !slices.EqualFunc(c.Tracks, s.rows, func(a, b mediacache.CollectionTrack) bool {
					a.Bytes, b.Bytes = 0, 0
					return a == b
				}) {
					return m.openSaved(offline.Source{})
				}
				m.showSavedSongs(c)
				m.list.Select(s.playIndex)
			}
			if s.playIndex < 0 || s.playIndex >= len(m.list.Items()) {
				return nil
			}
			selected, ok := m.list.Items()[s.playIndex].(row)
			if !ok || selected.savedIndex < 0 || selected.savedIndex >= len(s.playable) {
				m.status = i18n.T("Pending")
				return nil
			}
			m.flow = nil
			m.episodeMode = false
			m.q.Set(slices.Clone(s.playable), selected.savedIndex)
			return m.playCurrent()
		}
		return m.openSaved(offline.Source{})
	}
	if msg.action == "list" && r.Status == "ok" && r.Collections != nil {
		s.items = *r.Collections
		r = s.result
	} else if msg.action == "shelf" && (r.Status == "idle" || r.Job != "") {
		s.result = r
		return s.request("list", offline.Source{})
	}
	if msg.action == "forget" && r.Status == "ok" {
		return m.openSaved(offline.Source{})
	}
	if r.Status == "busy" && (msg.action == "prepare" || msg.action == "forget") {
		return m.openSaved(offline.Source{})
	}
	if s.job != "" && r.Job != "" && s.job != r.Job {
		r = offline.Result{Status: "stale"}
	}
	if s.page == savedShelf && s.result.Status == "download" && r.Status != "download" && r.Job != "" {
		return m.openSaved(offline.Source{})
	}
	s.result = r
	if s.page == savedShelf && (r.Status == "idle" || r.Job != "") {
		m.showSavedShelf()
		if s.running() {
			return s.poll()
		}
		return nil
	}
	s.page = savedJob
	if r.Source != nil {
		if s.source.Kind != "" && (r.Source.Kind != s.source.Kind || s.source.Kind != "liked" && r.Source.ID != s.source.ID) {
			s.result = offline.Result{Status: "stale"}
			r = s.result
		} else {
			s.source = *r.Source
		}
	}
	s.job = r.Job
	m.showSavedJob()
	if s.running() {
		return s.poll()
	}
	return nil
}

func (s *savedMusic) poll() tea.Cmd {
	seq := s.seq
	return tea.Tick(450*time.Millisecond, func(time.Time) tea.Msg { return savedTick{s, seq} })
}

func (m *Model) showSavedShelf() {
	s := m.saved
	s.page = savedShelf
	var entries []list.Item
	if s.result.Job != "" && s.result.Source != nil {
		entries = append(entries, row{kind: rowInfo, title: savedName(*s.result.Source), desc: savedStatus(s.result.Status), savedIndex: -1})
	}
	for idx, c := range s.items {
		count := 0
		for _, song := range c.Tracks {
			if song.Bytes > 0 {
				count++
			}
		}
		title := savedName(offline.Source{Kind: c.Kind, ID: c.ID, Title: c.Title})
		desc := i18n.Tf("%d of %d playable", count, len(c.Tracks))
		if c.Kind == "album" {
			desc = i18n.T("Album") + " · " + desc
		}
		if c.Kind == "playlist" {
			desc = i18n.T("Playlist") + " · " + desc
		}
		entries = append(entries, row{kind: rowInfo, title: title, desc: desc, savedIndex: idx})
	}
	keep := m.list.Index()
	m.savedItems(i18n.T("Offline collections"), entries)
	if keep > 0 && len(entries) > 0 {
		m.list.Select(min(keep, len(entries)-1))
	}
	if len(entries) == 0 && m.offline {
		m.status = i18n.T("Nothing is cached.")
	}
	if len(entries) == 0 && !m.offline {
		m.status = i18n.T("Press O on an album, playlist or Liked Songs to save it.")
	}
}

func (m *Model) showSavedSongs(c mediacache.Collection) {
	s := m.saved
	s.seq++
	s.page = savedSongs
	s.rows = c.Tracks
	s.playable = nil
	s.source = offline.Source{Kind: c.Kind, ID: c.ID, Title: c.Title, Cover: c.Cover}
	var entries []list.Item
	for _, song := range c.Tracks {
		name := song.Title
		if name == "" {
			name = i18n.Tf("Track %s", song.ID)
		}
		entry := row{kind: rowInfo, title: name, desc: i18n.T("Pending"), savedIndex: -1}
		if song.Bytes > 0 {
			t := deezer.Track{ID: song.ID, Name: name, DurationMS: song.DurationMS, ArtworkURL: song.Cover}
			if song.Artist != "" {
				t.Artists = []deezer.Artist{{Name: song.Artist}}
			}
			entry.track = t
			entry.savedIndex = len(s.playable)
			s.playable = append(s.playable, t)
			entry.desc = fmtBytes(song.Bytes)
		}
		if song.Artist != "" {
			entry.desc = song.Artist + " · " + entry.desc
		}
		entries = append(entries, entry)
	}
	m.savedItems(savedName(s.source), entries)
	m.status = i18n.Tf("%d of %d playable", len(s.playable), len(c.Tracks))
}

func (m *Model) savedEnter() tea.Cmd {
	s := m.saved
	it, ok := m.list.SelectedItem().(row)
	if s == nil || !ok || it.kind != rowInfo || s.busy || !m.validSaved() {
		return nil
	}
	idx := it.savedIndex
	switch s.page {
	case savedShelf:
		if idx < 0 {
			if s.result.Source == nil {
				return nil
			}
			s.page = savedJob
			s.source = *s.result.Source
			s.job = s.result.Job
			return s.request("status", offline.Source{})
		}
		if idx < len(s.items) {
			m.showSavedSongs(s.items[idx])
		}
	case savedSongs:
		if idx < 0 || idx >= len(s.playable) {
			m.status = i18n.T("Pending")
			return nil
		}
		s.playIndex = m.list.Index()
		s.queueVersion, s.playSeq = m.q.Version(), m.playSeq
		return s.request("play", offline.Source{})
	}
	return nil
}

func (m *Model) validSaved() bool {
	s := m.saved
	if s == nil || m.client == nil || s.owner == "" || s.engine.Listener() != s.owner {
		return false
	}
	return !m.client.LoggedIn() || session.OwnerOf(m.client).Key() == s.owner
}

func (m *Model) savedKeys(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	s := m.saved
	if k == "q" || k == "ctrl+c" {
		m.shutdown()
		return tea.Quit
	}
	if !m.validSaved() {
		m.closeSaved()
		m.list.SetItems(m.menuRows())
		return nil
	}
	if k == " " && s.page != savedRemoval {
		if m.player != nil {
			m.player.TogglePause()
		}
		return nil
	}
	// Do not let a shelf reload overtake a confirmed write. Read-only polls
	// can still be abandoned, including while a transfer runs in the background.
	if s.busy && s.page != savedShelf {
		return nil
	}
	if k == "esc" || k == "backspace" {
		if s.page == savedShelf {
			s.busy = false
			s.seq++
			m.leaveSaved()
			return nil
		}
		return m.openSaved(offline.Source{})
	}
	if s.busy {
		return nil
	}
	switch s.page {
	case savedRemoval:
		switch k {
		case "y", "Y":
			return s.request("forget", s.source)
		case "n", "N":
			return m.openSaved(offline.Source{})
		}
		return nil
	case savedJob:
		if k == "O" && !m.offline && !s.running() && s.result.Status != "ready" && s.source.Kind != "" {
			return m.openSaved(s.source)
		}
		if k == "y" || k == "Y" {
			if s.approvable() && m.quoteVisible() {
				return s.request("start", offline.Source{})
			}
			return nil
		}
		if (k == "c" || k == "n") && (s.result.Status == "ready" || s.result.Status == "download" || s.result.Status == "estimate") && s.job != "" {
			return s.request("cancel", offline.Source{})
		}
	case savedShelf, savedSongs:
		if k == "enter" {
			return m.savedEnter()
		}
		if k == "O" || k == "X" {
			src := s.source
			if s.page == savedShelf {
				it, ok := m.list.SelectedItem().(row)
				if !ok {
					return nil
				}
				if it.savedIndex < 0 {
					return m.savedEnter()
				}
				if it.savedIndex >= len(s.items) {
					return nil
				}
				c := s.items[it.savedIndex]
				src = offline.Source{Kind: c.Kind, ID: c.ID, Title: c.Title, Cover: c.Cover}
			}
			if k == "O" {
				if m.offline {
					m.status = i18n.T("No internet connection")
					return nil
				}
				return m.openSaved(src)
			}
			s.seq++
			s.page = savedRemoval
			s.source = src
			m.savedItems(i18n.T("Remove saved list?"), []list.Item{row{kind: rowInfo, title: savedName(src), desc: i18n.T("Shared tracks stay available.")}})
			return nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return cmd
}

func savedStatus(code string) string {
	switch code {
	case "estimate":
		return i18n.T("Checking download size…")
	case "ready":
		return i18n.T("Review download")
	case "download":
		return i18n.T("Downloading…")
	case "complete":
		return i18n.T("Download finished")
	case "cancelled":
		return i18n.T("Download cancelled")
	case "full":
		return i18n.T("Not enough cache space")
	case "offline", "network":
		return i18n.T("No internet connection")
	case "size":
		return i18n.T("Could not verify the download size.")
	case "disabled":
		return i18n.T("The stream cache is off. Set its size in Settings (press ,) and restart.")
	case "changed", "stale", "listener":
		return i18n.T("This estimate expired. Check again.")
	case "busy":
		return i18n.T("Another download is running.")
	default:
		return i18n.T("Download failed. Refresh to retry.")
	}
}

func (m *Model) showSavedJob() {
	s := m.saved
	r := s.result
	items := []list.Item{row{kind: rowInfo, title: savedName(s.source), desc: savedStatus(r.Status)}}
	if e := r.Estimate; e != nil {
		items = append(items, row{kind: rowInfo, title: i18n.Tf("%s needed · %s available", fmtBytes(e.Required), fmtBytes(e.Available)),
			desc: i18n.Tf("%d rows · %d cached · %d missing", e.Rows, e.Cached, e.Missing)})
		if e.Required > e.Available && r.Status != "full" {
			items = append(items, row{kind: rowInfo, title: i18n.T("Not enough cache space")})
		}
		for _, id := range e.Skipped {
			items = append(items, row{kind: rowInfo, title: i18n.Tf("Track %s", id), desc: i18n.T("Unavailable offline")})
		}
	}
	if p := r.Progress; p != nil && r.Status != "ready" && r.Status != "full" {
		n := p.Downloaded + p.InFlight
		if p.Phase == "estimate" {
			n = p.Estimated
		}
		items = append(items[:1], row{kind: rowInfo, title: i18n.Tf("%d of %d tracks · %s", p.Completed, p.Total, fmtBytes(n)), desc: i18n.Tf("Skipped: %d", p.Skipped)})
	}
	m.savedItems(i18n.T("Offline collections"), items)
	if s.result.Estimate != nil && s.result.Estimate.Required > s.result.Estimate.Available {
		m.status = i18n.T("Not enough cache space")
	}
}

func (s *savedMusic) running() bool {
	return s.result.Status == "estimate" || s.result.Status == "download"
}

func (s *savedMusic) approvable() bool {
	r := s.result
	return s.job != "" && s.job == r.Job && r.Source != nil && *r.Source == s.source && r.Status == "ready" && r.Estimate != nil && r.Estimate.Required <= r.Estimate.Available
}

// Keep the price in the footer while the skipped list scrolls. A clipped
// confirmation is never actionable on a tiny terminal.
func (m *Model) quoteVisible() bool {
	return m.width >= 48 && m.height >= 13
}

func (m *Model) savedHelp() string {
	s := m.saved
	if s == nil || s.busy {
		return i18n.T("Loading…")
	}
	switch s.page {
	case savedRemoval:
		return i18n.T("y remove · n keep")
	case savedJob:
		r := s.result
		if s.approvable() && m.quoteVisible() {
			return fmtBytes(r.Estimate.Required) + " / " + fmtBytes(r.Estimate.Available) + " · " + i18n.T("y download · n cancel")
		}
		if r.Status == "ready" && !m.quoteVisible() {
			return i18n.T("Widen the terminal to review the download.")
		}
		if s.running() || r.Status == "ready" {
			return i18n.T("c cancel · esc back")
		}
		if s.source.Kind != "" && !m.offline {
			return i18n.T("O refresh · esc back")
		}
		return i18n.T("esc back")
	case savedSongs:
		if m.offline {
			return i18n.T("enter play · X remove · esc back")
		}
		return i18n.T("enter play · O refresh · X remove · esc back")
	default:
		if it, ok := m.list.SelectedItem().(row); ok && it.savedIndex < 0 {
			return i18n.T("enter open · esc back")
		}
		if m.list.SelectedItem() == nil {
			return i18n.T("esc back")
		}
		if m.offline {
			return i18n.T("enter open · X remove · esc back")
		}
		return i18n.T("enter open · O refresh · X remove · esc back")
	}
}
