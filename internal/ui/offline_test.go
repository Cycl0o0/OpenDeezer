package ui

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

func uiCache(t *testing.T) *mediacache.Cache {
	t.Helper()
	mc, err := mediacache.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return mc
}

// cacheTrack stores a complete body and its stream metadata: what the player
// and the commit hook leave behind once a track is complete.
func cacheTrack(t *testing.T, mc *mediacache.Cache, id, title, artist string, size int) {
	t.Helper()
	key := id + ".MP3_128"
	if err := mc.Fill(key, strings.NewReader(strings.Repeat("x", size))); err != nil {
		t.Fatal(err)
	}
	meta := mediacache.StreamMeta{Format: "MP3_128", Encrypted: true, Title: title, Artist: artist, DurationMS: 180000}
	if err := mc.PutMeta(key, meta); err != nil {
		t.Fatal(err)
	}
}

// deadClient is a client that never reaches Deezer and counts the attempts.
func deadClient(requests *int) *deezer.Client {
	c := deezer.New("arl")
	c.SetTransport(uiRTFunc(func(*http.Request) (*http.Response, error) {
		if requests != nil {
			*requests++
		}
		return nil, fmt.Errorf("dial tcp: no route to host")
	}))
	return c
}

func offlineModel(t *testing.T, s screen) (*Model, *mediacache.Cache) {
	t.Helper()
	i18n.SetLocale("en")
	m := interactionModel(s)
	m.client = deadClient(nil)
	mc := uiCache(t)
	m.SetMediaCache(mc)
	return m, mc
}

var errNoNet = fmt.Errorf("login: %w", deezer.ErrNoNetwork)

func pressKey(m *Model, k tea.KeyType) tea.Cmd {
	_, cmd := m.handleKey(tea.KeyMsg{Type: k})
	return cmd
}

func menuActions(m *Model) []menuAction {
	var out []menuAction
	for _, it := range m.list.Items() {
		if r, ok := it.(row); ok && r.kind == rowMenu {
			out = append(out, r.action)
		}
	}
	return out
}

// The launch login finds no network. With cached tracks on disk the app starts
// on them; with none it keeps the No-Internet screen it always had.
func TestLoginWithoutNetworkStartsOnCachedTracks(t *testing.T) {
	m, mc := offlineModel(t, screenLoading)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 2048)

	_, cmd := m.Update(loginDoneMsg{err: errNoNet})
	if cmd != nil {
		t.Fatal("an offline start should not queue any request")
	}
	if !m.offline || m.screen != screenMenu {
		t.Fatalf("offline=%v screen=%v, want the offline home", m.offline, m.screen)
	}
	got := menuActions(m)
	if len(got) != 3 || got[0] != actCached || got[1] != actReconnect || got[2] != actLanguage {
		t.Fatalf("offline home rows = %v, want cached tracks, reconnect, language", got)
	}
	if !strings.Contains(m.status, "only cached tracks can play") {
		t.Fatalf("status %q should say what offline means", m.status)
	}
}

func TestLoginWithoutNetworkAndNothingCachedShowsNoInternet(t *testing.T) {
	m, _ := offlineModel(t, screenLoading)
	_, _ = m.Update(loginDoneMsg{err: errNoNet})
	if m.offline || m.screen != screenNoInternet {
		t.Fatalf("offline=%v screen=%v, want the No-Internet screen", m.offline, m.screen)
	}
	if strings.Contains(m.noInternetView(), "Cached tracks") {
		t.Fatal("the No-Internet screen offers cached tracks when there are none")
	}

	// Without a cache at all (mediaCacheMB = 0) the result is the same.
	m.SetMediaCache(nil)
	m.screen = screenLoading
	_, _ = m.Update(loginDoneMsg{err: errNoNet})
	if m.offline || m.screen != screenNoInternet {
		t.Fatalf("no cache: offline=%v screen=%v", m.offline, m.screen)
	}
}

// The network drops mid-session: the No-Internet screen offers the cached
// tracks next to the retry.
func TestNoInternetScreenOpensCachedTracks(t *testing.T) {
	m, mc := offlineModel(t, screenNoInternet)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 2048)
	if !strings.Contains(m.noInternetView(), "o Cached tracks") {
		t.Fatalf("hint missing from the No-Internet screen:\n%s", m.noInternetView())
	}
	keyRunes(m, 'o')
	if m.screen != screenList || !m.onCachedList() {
		t.Fatalf("screen=%v, want the cached-tracks list", m.screen)
	}
}

func TestCachedListRows(t *testing.T) {
	m, mc := offlineModel(t, screenMenu)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 2048)
	// Cached by a 4.0 graphical client before titles were recorded.
	if err := mc.Fill("2.FLAC", strings.NewReader("yy")); err != nil {
		t.Fatal(err)
	}
	if err := mc.PutMeta("2.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	// A body alone (the track was skipped before its end) is not a cached track.
	if err := mc.Fill("3.MP3_128", strings.NewReader("zz")); err != nil {
		t.Fatal(err)
	}

	m.openCachedList(0)
	items := m.list.Items()
	if len(items) != 2 {
		t.Fatalf("%d rows, want 2", len(items))
	}
	byID := map[string]row{}
	for _, it := range items {
		r := it.(row)
		if r.kind != rowCached {
			t.Fatalf("row kind %v, want rowCached", r.kind)
		}
		byID[r.track.ID] = r
	}
	one := byID["1"]
	if one.title != "Song One" || !strings.HasPrefix(one.desc, "Artist One · 2 KB") {
		t.Fatalf("row 1 = %q / %q", one.title, one.desc)
	}
	if one.track.ArtistLine() != "Artist One" || one.track.DurationMS != 180000 {
		t.Fatalf("row 1 track = %+v", one.track)
	}
	if two := byID["2"]; two.title != "Track 2" || !strings.HasPrefix(two.desc, "2 B") {
		t.Fatalf("untitled row = %q / %q", two.title, two.desc)
	}
	if len(m.browse) != 2 {
		t.Fatalf("browse holds %d tracks, want 2", len(m.browse))
	}
	if !strings.Contains(m.status, "stored") || !strings.Contains(m.status, "X remove") {
		t.Fatalf("status %q should give the size and the keys", m.status)
	}
}

func TestCachedListEmptyAndCacheOff(t *testing.T) {
	m, _ := offlineModel(t, screenMenu)
	m.openCachedList(0)
	if m.screen != screenList || m.status != "Nothing is cached." {
		t.Fatalf("empty cache: screen=%v status=%q", m.screen, m.status)
	}
	// Nothing to act on: X and C leave an empty list alone.
	keyRunes(m, 'C')
	if m.cacheConfirm {
		t.Fatal("C asked to clear an empty list")
	}

	m = interactionModel(screenMenu)
	m.openCachedList(0)
	if m.screen != screenMenu || !strings.Contains(m.status, "in Settings") {
		t.Fatalf("cache off: screen=%v status=%q", m.screen, m.status)
	}
}

func TestCachedListRemoveAndClear(t *testing.T) {
	m, mc := offlineModel(t, screenMenu)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	cacheTrack(t, mc, "2", "Song Two", "Artist Two", 100)
	cacheTrack(t, mc, "3", "Song Three", "Artist Three", 100)
	for _, listener := range []string{"parent", "kid"} {
		if err := mc.SaveCollection(mediacache.Collection{Listener: listener, Kind: "playlist", ID: "9", Tracks: []mediacache.CollectionTrack{}}); err != nil {
			t.Fatal(err)
		}
	}
	saved := func(listener string) int { return len(mc.Collections(listener)) }
	m.openCachedList(0)

	sel := m.list.SelectedItem().(row)
	keyRunes(m, 'X')
	if n := len(mc.Tracks()); n != 2 {
		t.Fatalf("%d tracks left after X, want 2", n)
	}
	if _, ok := mc.Playable(sel.track.ID); ok {
		t.Fatalf("track %s is still playable after X", sel.track.ID)
	}
	if !strings.Contains(m.status, sel.title) || len(m.list.Items()) != 2 {
		t.Fatalf("after X: status=%q rows=%d", m.status, len(m.list.Items()))
	}

	// C asks first; any key but y keeps the cache.
	keyRunes(m, 'C')
	if !m.cacheConfirm || !strings.Contains(m.status, "(y/n)") {
		t.Fatalf("C: confirm=%v status=%q", m.cacheConfirm, m.status)
	}
	// It takes the lists of the other profiles too, so the question names them.
	if !strings.Contains(m.status, "offline collections") || !strings.Contains(m.status, "every profile") {
		t.Fatalf("C: the question hides what is lost: %q", m.status)
	}
	keyRunes(m, 'n')
	if m.cacheConfirm || len(mc.Tracks()) != 2 {
		t.Fatalf("n: confirm=%v tracks=%d, want the cache untouched", m.cacheConfirm, len(mc.Tracks()))
	}
	if a, b := saved("parent"), saved("kid"); a != 1 || b != 1 {
		t.Fatalf("n: %d and %d saved lists left, want both", a, b)
	}
	keyRunes(m, 'C')
	keyRunes(m, 'y')
	if n, b := mc.Stats(); n != 0 || b != 0 {
		t.Fatalf("after C y the cache holds %d entries, %d bytes", n, b)
	}
	if a, b := saved("parent"), saved("kid"); a != 0 || b != 0 {
		t.Fatalf("after C y %d and %d saved lists are left", a, b)
	}
	if m.status != "Cache cleared" || len(m.list.Items()) != 0 {
		t.Fatalf("after C y: status=%q rows=%d", m.status, len(m.list.Items()))
	}
}

// C means nothing outside the cached-tracks list.
func TestClearKeyOnlyOnCachedList(t *testing.T) {
	m, mc := offlineModel(t, screenList)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	setTrackList(m, testTracks(2))
	keyRunes(m, 'C')
	keyRunes(m, 'y')
	keyRunes(m, 'X')
	if m.cacheConfirm || len(mc.Tracks()) != 1 {
		t.Fatalf("confirm=%v tracks=%d: a normal track list touched the cache", m.cacheConfirm, len(mc.Tracks()))
	}
}

// Enter on a cached row plays it from the disk: no login, no request.
func TestCachedRowPlaysWithoutNetwork(t *testing.T) {
	m, mc := offlineModel(t, screenMenu)
	requests := 0
	m.client = deadClient(&requests)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	cacheTrack(t, mc, "2", "Song Two", "Artist Two", 100)
	_, _ = m.Update(loginDoneMsg{err: errNoNet})

	if cmd := pressKey(m, tea.KeyEnter); cmd != nil || !m.onCachedList() {
		t.Fatalf("enter on the offline home: cmd=%v cachedList=%v", cmd, m.onCachedList())
	}
	sel := m.list.SelectedItem().(row)
	cmd := pressKey(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("enter on a cached row should resolve it")
	}
	if cur, _ := m.q.Current(); cur.ID != sel.track.ID || m.q.Len() != 2 {
		t.Fatalf("queue on %q with %d tracks, want %q of 2", cur.ID, m.q.Len(), sel.track.ID)
	}
	ready, ok := cmd().(streamReadyMsg)
	if !ok {
		t.Fatalf("resolving a cached track gave %T", cmd())
	}
	if ready.plan.CDNURL != "" || !ready.plan.Encrypted || ready.plan.Format != "MP3_128" {
		t.Fatalf("plan = %+v, want a cache-only plan", ready.plan)
	}
	if requests != 0 {
		t.Fatalf("%d requests went out for a cached track", requests)
	}

	// A track that is not on disk can't be fetched without a session, and says so.
	failed, ok := m.streamCmd(deezer.Track{ID: "9", Name: "Elsewhere"}, 0)().(streamFailedMsg)
	if !ok || !deezer.IsNotOffline(failed.err) {
		t.Fatalf("uncached track: %#v", failed)
	}
	if requests != 0 {
		t.Fatalf("%d requests went out with nobody logged in", requests)
	}
}

// With nobody logged in, a queue track that is not on disk is skipped like an
// unavailable one, instead of stopping the queue.
func TestStreamFailedSkipsTrackNotOffline(t *testing.T) {
	m, _ := offlineModel(t, screenList)
	ts := testTracks(2)
	m.q.Set(ts, 0)
	_, cmd := m.Update(streamFailedMsg{track: ts[0], err: fmt.Errorf("resolve: %w", deezer.ErrNotOffline)})
	if cur, _ := m.q.Current(); cur.ID != "b" || cmd == nil {
		t.Fatalf("queue on %q, cmd %v: want it to move on to b", cur.ID, cmd)
	}
	if m.status != "Not available offline: Track a" {
		t.Fatalf("status = %q", m.status)
	}
	_, cmd = m.Update(streamFailedMsg{seq: m.playSeq, track: ts[1], err: fmt.Errorf("resolve: %w", deezer.ErrNotOffline)})
	if cmd != nil || m.status != "Not available offline: Track b" || m.screen != screenList {
		t.Fatalf("end of queue: cmd=%v status=%q screen=%v", cmd, m.status, m.screen)
	}
}

// A full track is recorded with its title as soon as its whole body is cached,
// even if it was skipped before its end, so the next start can list and play it.
// Previews and plans served from the cache are not.
func TestCachedBodyIsRecorded(t *testing.T) {
	m, mc := offlineModel(t, screenList)
	ts := testTracks(3)
	ts[0].DurationMS = 200000

	m.noteCacheable(ts[0], &deezer.StreamPlan{CDNURL: "https://cdn.example/a", TrackID: "a", Format: "FLAC", GainDB: -7.5, Encrypted: true})
	m.noteCacheable(ts[1], &deezer.StreamPlan{CDNURL: "https://cdn.example/b", TrackID: "b", Format: "MP3_128", Encrypted: true, Preview: true})
	m.noteCacheable(ts[2], &deezer.StreamPlan{TrackID: "c", Format: "MP3_128", Encrypted: true})
	if n := m.pending.len(); n != 1 {
		t.Fatalf("%d plans pending, want only the full network plan", n)
	}
	if m.cachedCount() != 0 {
		t.Fatal("a track is listed before its audio is there")
	}

	// The download ends: the player's tee stored the whole body.
	if err := mc.Fill("a.FLAC", strings.NewReader("body")); err != nil {
		t.Fatal(err)
	}
	meta, ok := mc.Playable("a")
	if !ok {
		t.Fatal("the track is not playable from the cache")
	}
	if meta.Title != "Track a" || meta.Artist != "Artist a" || meta.DurationMS != 200000 ||
		meta.Format != "FLAC" || meta.GainDB != -7.5 || !meta.Encrypted {
		t.Fatalf("recorded meta = %+v", meta)
	}
	if n := m.pending.len(); n != 0 {
		t.Fatalf("%d plans still pending", n)
	}
	if m.cachedCount() != 1 {
		t.Fatalf("cachedCount = %d, want 1", m.cachedCount())
	}

	// Nothing was noted for the next track: its body stays unlisted.
	if err := mc.Fill("b.MP3_128", strings.NewReader("body")); err != nil {
		t.Fatal(err)
	}
	if _, ok := mc.Playable("b"); ok {
		t.Fatal("a preview was recorded as a cached track")
	}
}

// A preload can finish storing the body before the play that resolves the same
// plan. That play hits the cache and does not commit again, so the note itself
// has to record the metadata.
func TestAlreadyCachedBodyIsRecordedOnNote(t *testing.T) {
	m, mc := offlineModel(t, screenList)
	if err := mc.Fill("a.FLAC", strings.NewReader("body")); err != nil {
		t.Fatal(err)
	}
	track := testTracks(1)[0]
	track.DurationMS = 200000
	m.noteCacheable(track, &deezer.StreamPlan{CDNURL: "https://cdn.example/a", TrackID: "a", Format: "FLAC", Encrypted: true, GainDB: -1})
	meta, ok := mc.Playable("a")
	if !ok || meta.Title != "Track a" || meta.Artist != "Artist a" || meta.DurationMS != 200000 || meta.GainDB != -1 {
		t.Fatalf("meta = %+v, %v", meta, ok)
	}
	if n := m.pending.len(); n != 0 {
		t.Fatalf("%d plans still pending", n)
	}
}

func TestEpisodeIsNotRecorded(t *testing.T) {
	m, mc := offlineModel(t, screenList)
	m.episodeMode = true
	m.noteCacheable(testTracks(1)[0], &deezer.StreamPlan{CDNURL: "https://cdn.example/a", TrackID: "a", Format: "MP3_128", Encrypted: true})
	_ = mc.Fill("a.MP3_128", strings.NewReader("body"))
	if _, ok := mc.Playable("a"); ok {
		t.Fatal("an episode was recorded as a cached track")
	}
}

// The keys that need Deezer answer at once instead of timing out.
func TestOfflineKeysThatNeedDeezer(t *testing.T) {
	m, mc := offlineModel(t, screenLoading)
	requests := 0
	m.client = deadClient(&requests)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	_, _ = m.Update(loginDoneMsg{err: errNoNet})

	for _, k := range "/famlDA" {
		m.status = ""
		_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{k}})
		if cmd != nil || m.screen != screenMenu || m.status != "No internet connection" {
			t.Fatalf("key %q offline: cmd=%v screen=%v status=%q", k, cmd, m.screen, m.status)
		}
	}
	if requests != 0 {
		t.Fatalf("%d requests went out", requests)
	}

	// Online, the same keys are not intercepted.
	on := interactionModel(screenMenu)
	if on.offlineBlocked("/") {
		t.Fatal("search was blocked while online")
	}
}

// Reconnect: still no network keeps the offline home; a login that works
// brings the full menu back.
func TestReconnectFromOfflineHome(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	m, mc := offlineModel(t, screenLoading)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	_, _ = m.Update(loginDoneMsg{err: errNoNet})

	m.list.Select(1) // Reconnect
	if cmd := pressKey(m, tea.KeyEnter); cmd == nil || !m.loading {
		t.Fatalf("Reconnect: cmd=%v loading=%v", cmd, m.loading)
	}
	_, _ = m.Update(loginDoneMsg{err: errNoNet})
	if !m.offline || m.screen != screenMenu || m.status != "No internet connection" || m.loading {
		t.Fatalf("failed reconnect: offline=%v screen=%v status=%q loading=%v", m.offline, m.screen, m.status, m.loading)
	}

	m.client = loggedInFakeClient(t, "100", nil)
	if err := m.client.Login(); err != nil {
		t.Fatal(err)
	}
	_, _ = m.Update(loginDoneMsg{})
	if m.offline {
		t.Fatal("still offline after a login that worked")
	}
	got := menuActions(m)
	if len(got) <= 3 {
		t.Fatalf("menu after reconnect = %v, want the full home", got)
	}
	var hasCached, hasReconnect bool
	for _, a := range got {
		hasCached = hasCached || a == actCached
		hasReconnect = hasReconnect || a == actReconnect
	}
	if !hasCached || hasReconnect {
		t.Fatalf("online home: cached=%v reconnect=%v, want cached tracks and no reconnect row", hasCached, hasReconnect)
	}
}

// A failed request while offline leaves the listener where the music is.
func TestOfflineNetworkErrorStaysPut(t *testing.T) {
	m, mc := offlineModel(t, screenLoading)
	cacheTrack(t, mc, "1", "Song One", "Artist One", 100)
	_, _ = m.Update(loginDoneMsg{err: errNoNet})
	m.openCachedList(0)
	_, _ = m.Update(errMsg{errNoNet})
	if m.screen != screenList || m.status != "No internet connection" {
		t.Fatalf("screen=%v status=%q, want to stay on the list", m.screen, m.status)
	}
}

func TestFmtBytes(t *testing.T) {
	for in, want := range map[int64]string{0: "0 B", 900: "900 B", 2048: "2 KB", 5 << 20: "5.0 MB", 3 << 30: "3.0 GB"} {
		if got := fmtBytes(in); got != want {
			t.Errorf("fmtBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
