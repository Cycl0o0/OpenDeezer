package nativeflow

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// A settings page has no relationship to either the preview or playing mix.
// Access serializes its handle, cursor and pending operation, never network I/O.
type reviewPage struct {
	source  *deezer.FlowSession
	client  *deezer.Client
	tab     deezer.RecommendationTab
	handle  string
	page    deezer.RecommendationPage
	ctx     context.Context
	cancel  context.CancelFunc
	writing bool
}

type reviewCommand struct {
	Action    string `json:"action"`
	Tab       string `json:"tab"`
	Handle    string `json:"handle"`
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
}

type reviewRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	FavoritedAt string `json:"favoritedAt,omitempty"`
	BannedAt    string `json:"bannedAt,omitempty"`
	Banned      *bool  `json:"banned"`
	Action      string `json:"action,omitempty"`
}

type ReviewResult struct {
	Status         string      `json:"status"`
	Handle         string      `json:"handle,omitempty"`
	Items          []reviewRow `json:"items"`
	EstimatedCount *int        `json:"estimatedCount,omitempty"`
	More           bool        `json:"more,omitempty"`
}

var reviewTabs = map[string]deezer.RecommendationTab{
	"includedArtists": deezer.IncludedArtists,
	"excludedArtists": deezer.ExcludedArtists,
	"excludedTracks":  deezer.ExcludedTracks,
}

func (s *Store) closeReview() {
	if s.review != nil {
		s.review.cancel()
		s.review = nil
	}
}

func (p *reviewPage) current(c *deezer.Client, owner string) bool {
	return p.client == c && p.source.Current() && session.FromIdentity(p.source.Identity()).Key() == owner
}

func (p *reviewPage) action(id string) string {
	ban, ok := p.page.ChangeFor(p.tab, id)
	if !ok {
		return ""
	}
	if ban {
		return "ban"
	}
	return "allow"
}

// Recommendations accepts one page at a time. Approvals name the exact
// displayed page and action. Never forward a client-supplied cursor or toggle.
func (s *Store) Recommendations(access Access, owner, raw string) ReviewResult {
	var cmd reviewCommand
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 4096 || dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF {
		return ReviewResult{Status: "invalid"}
	}
	var p *reviewPage
	var result ReviewResult
	access(false, func(c *deezer.Client, _ *queue.Queue) {
		result.Status = "listener"
		if c == nil || owner == "" || session.OwnerOf(c).Key() != owner {
			return
		}
		result.Status = "invalid"
		tab, ok := reviewTabs[cmd.Tab]
		if !ok {
			return
		}
		if cmd.Action == "open" && cmd == (reviewCommand{Action: "open", Tab: cmd.Tab}) {
			if s.review != nil && s.review.writing {
				result.Status = "busy"
				return
			}
			s.closeReview()
			ctx, cancel := context.WithCancel(context.Background())
			p = &reviewPage{source: c.NewFlowSession(), client: c, tab: tab, ctx: ctx, cancel: cancel}
			s.review = p
			return
		}
		r := s.review
		if r == nil || cmd.Handle == "" || r.handle != cmd.Handle || r.tab != tab || !r.current(c, owner) {
			result.Status = "stale"
			return
		}
		switch cmd.Action {
		case "close", "next":
			if cmd.ID != "" || cmd.Confirmed {
				return
			}
			if cmd.Action == "close" {
				s.closeReview()
				result.Status = "ok"
				return
			}
			if r.page.Next == "" {
				return
			}
		case "ban", "allow":
			if !cmd.Confirmed || r.action(cmd.ID) != cmd.Action {
				return
			}
			r.writing = true
		default:
			return
		}
		r.handle = "" // consume before releasing the lock, even on a lost reply
		p = r
	})
	if p == nil {
		return result
	}
	ctx, cancel := context.WithTimeout(p.ctx, 25*time.Second)
	defer cancel()
	var page deezer.RecommendationPage
	var err error
	switch {
	case !p.writing:
		page, err = p.source.Recommendations(ctx, p.tab, p.page.Next)
	case p.tab == deezer.ExcludedTracks:
		err = p.source.SetTrackBanned(ctx, cmd.ID, false)
	default:
		err = p.source.SetArtistBanned(ctx, cmd.ID, cmd.Action == "ban")
	}
	access(false, func(c *deezer.Client, _ *queue.Queue) {
		current := p.current(c, owner)
		if p.writing || !current || s.review != p || err != nil {
			result.Status = "ok"
			switch {
			case p.writing && (err != nil || !current || s.review != p):
				result.Status = "unconfirmed"
			case !current:
				result.Status = "listener"
			case s.review != p:
				result.Status = "stale"
			case err != nil:
				result.Status = "failed"
			}
			if s.review == p {
				s.closeReview()
			}
			return
		}
		p.page = page
		p.handle = rand.Text()
		result = ReviewResult{Status: "ok", Handle: p.handle, Items: make([]reviewRow, 0, len(page.Items)), More: page.Next != "", EstimatedCount: page.EstimatedCount}
		for _, item := range page.Items {
			result.Items = append(result.Items, reviewRow{
				ID: item.ID, Name: item.Name, Artist: item.Artist, Album: item.Album,
				FavoritedAt: item.FavoritedAt, BannedAt: item.BannedAt,
				Banned: item.Banned, Action: p.action(item.ID),
			})
		}
	})
	return result
}
