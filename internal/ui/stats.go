package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// statsPeriods are the periods of the totals and the top lists, in days (0 =
// all history). Enter on the period row goes to the next one.
var statsPeriods = []int{30, 0, 7}

func statsPeriodName(days int) string {
	switch days {
	case 0:
		return i18n.T("All time")
	case 7:
		return i18n.T("Last 7 days")
	}
	return i18n.T("Last 30 days")
}

// statsMsg carries the local listening stats for the stats screen.
type statsMsg struct {
	period   int // index in statsPeriods
	recent   []history.Entry
	top      []history.TrackStat
	artists  []history.ArtistStat
	totalSec int64
}

// statsCmd loads the listening history off the update loop. The store is
// internally locked, so reading it from a tea.Cmd goroutine is safe alongside
// the recording writes.
func (m *Model) statsCmd() tea.Cmd {
	store, period := m.hist, m.statsPeriod
	return m.forListener(func() tea.Msg {
		if store == nil {
			return statsMsg{period: period}
		}
		since := history.SinceDays(statsPeriods[period])
		recent, err := store.Recent(30)
		if err != nil {
			return errMsg{err}
		}
		top, err := store.TopTracks(since, 10)
		if err != nil {
			return errMsg{err}
		}
		artists, err := store.TopArtists(since, 10)
		if err != nil {
			return errMsg{err}
		}
		total, err := store.TotalListenedSec(since)
		if err != nil {
			return errMsg{err}
		}
		return statsMsg{period: period, recent: recent, top: top, artists: artists, totalSec: total}
	})
}

// statsItems renders the stats snapshot as a sectioned list (same pattern as
// the artist page). Recent/top track rows are playable (rowHistory carries the
// Deezer track id); artist rows and the totals line are informational.
func statsItems(s statsMsg) []list.Item {
	if len(s.recent) == 0 && len(s.top) == 0 && len(s.artists) == 0 {
		return []list.Item{row{
			kind:  rowInfo,
			title: i18n.T("No listening history yet."),
			desc:  i18n.T("Play something and check back."),
		}}
	}
	items := []list.Item{row{
		kind:  rowInfo,
		title: i18n.Tf("Listening time: %s", fmtListened(s.totalSec)),
		desc:  i18n.T("local history — never leaves this machine"),
	}, row{
		kind: rowMenu, action: actStatsPeriod,
		title: i18n.Tf("Period: %s", statsPeriodName(statsPeriods[s.period])),
		desc:  i18n.T("7 days, 30 days or all time"),
	}, row{
		kind: rowMenu, action: actStatsExport,
		title: i18n.T("Export as CSV"),
		desc:  i18n.T("the songs of this period, in your download folder"),
	}}
	if len(s.recent) > 0 {
		items = append(items, sectionRow(i18n.T("Recently played")))
		for _, e := range s.recent {
			r := row{
				kind: rowHistory, title: e.Title,
				desc: e.Artist + " · " + time.Unix(e.StartedAt, 0).Format("2006-01-02 15:04"),
			}
			if e.Kind == history.KindEpisode {
				r.episode = deezer.Episode{ID: e.TrackID, Title: e.Title, PodcastName: e.Artist}
			} else {
				r.histID = e.TrackID
			}
			items = append(items, r)
		}
	}
	if len(s.top) > 0 {
		items = append(items, sectionRow(i18n.T("Top tracks")))
		for i, st := range s.top {
			items = append(items, row{
				kind: rowHistory, histID: st.TrackID,
				title: fmt.Sprintf("%d. %s", i+1, st.Title),
				desc: st.Artist + " · " + i18n.Tn("%d play", "%d plays", st.Plays) +
					" · " + fmtListened(st.TotalSec),
			})
		}
	}
	if len(s.artists) > 0 {
		items = append(items, sectionRow(i18n.T("Top artists")))
		for i, st := range s.artists {
			items = append(items, row{
				kind:  rowInfo,
				title: fmt.Sprintf("%d. %s", i+1, st.Artist),
				desc: i18n.Tn("%d play", "%d plays", st.Plays) +
					" · " + fmtListened(st.TotalSec),
			})
		}
	}
	return items
}

// statsExportedMsg reports where the listening history was written.
type statsExportedMsg struct {
	path string
	err  error
}

func (m *Model) statsExportCmd() tea.Cmd {
	store, days := m.hist, statsPeriods[m.statsPeriod]
	return m.forListener(func() tea.Msg {
		dir := config.LoadDownloadDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return statsExportedMsg{err: err}
		}
		name := "opendeezer-history-" + time.Now().Format("2006-01-02")
		path := filepath.Join(dir, name+".csv")
		for i := 2; ; i++ { // an earlier export stays
			if _, err := os.Lstat(path); err != nil {
				break
			}
			path = filepath.Join(dir, fmt.Sprintf("%s-%d.csv", name, i))
		}
		return statsExportedMsg{path: path, err: store.ExportFile(path, history.SinceDays(days))}
	})
}

// fmtListened renders seconds listened as "3 h 12 min" (or "45 min" under an
// hour).
func fmtListened(sec int64) string {
	h := sec / 3600
	min := (sec % 3600) / 60
	if h > 0 {
		return i18n.Tf("%d h %d min", h, min)
	}
	return i18n.Tf("%d min", min)
}
