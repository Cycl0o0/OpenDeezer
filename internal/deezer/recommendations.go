package deezer

import (
	"context"
	"errors"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

type RecommendationTab int

const (
	IncludedArtists RecommendationTab = iota
	ExcludedArtists
	ExcludedTracks
)

// RecommendationItem carries eligibility for the ID on this page. Missing
// or conflicting flags mean unknown, including in an exclusion list.
type RecommendationItem struct {
	ID, Name, Artist, Album string
	FavoritedAt, BannedAt   string
	Banned                  *bool
}

type RecommendationPage struct {
	Items          []RecommendationItem
	EstimatedCount *int
	Next           string
}

// ChangeFor returns the proposed ban flag and whether it can be offered.
// An approval targets an ID, so every occurrence on this page must agree.
// Keep every displayed occurrence, including repeats with different credits.
func (p RecommendationPage) ChangeFor(tab RecommendationTab, id string) (ban, ok bool) {
	if !libraryID(id) || (tab != IncludedArtists && tab != ExcludedArtists && tab != ExcludedTracks) {
		return false, false
	}
	var flag *bool
	for _, item := range p.Items {
		if item.ID != id {
			continue
		}
		if item.Banned == nil || (flag != nil && *flag != *item.Banned) {
			return false, false
		}
		flag = item.Banned
	}
	if flag == nil || (tab != IncludedArtists && !*flag) {
		return false, false
	}
	return !*flag, true
}

type recommendationNode struct {
	ID, Name, Title            string
	IsBannedFromRecommendation *bool
	Album                      struct{ DisplayTitle string }
	Contributors               struct {
		Edges []struct{ Node struct{ Name string } }
	}
}

type recommendationConnection struct {
	PageInfo struct {
		HasNextPage *bool
		EndCursor   string
	}
	Edges []struct {
		Node     recommendationNode
		Metadata struct{ FavoritedAt string }
		BannedAt string
	}
}

var ErrRecommendationPage = errors.New("incomplete recommendation page")

// Recommendations reads one page for the original Family listener. Cursors
// are opaque and local to a tab. Counts are estimates, never paging limits.
func (f *FlowSession) Recommendations(ctx context.Context, tab RecommendationTab, cursor string) (RecommendationPage, error) {
	var page RecommendationPage
	s, err := f.listener()
	if err != nil {
		return page, err
	}
	var op pipe.Request
	kind := "artist"
	switch tab {
	case IncludedArtists:
		op.OperationName, op.Query = "RecommendationsIncludedArtistsTab", includedArtistsQuery
	case ExcludedArtists:
		op.OperationName, op.Query = "ArtistExclusionsTab", excludedArtistsQuery
	case ExcludedTracks:
		kind = "track"
		op.OperationName, op.Query = "TrackExclusionsTab", excludedTracksQuery
	default:
		return page, ErrRecommendationPage
	}
	op.Variables = map[string]any{kind + "First": 50, kind + "Cursor": nil}
	if cursor != "" {
		op.Variables[kind+"Cursor"] = cursor
	}
	var data struct {
		Me struct {
			ID                       string
			CustomizeRecommendations struct {
				Artists               recommendationConnection
				EstimatedArtistsCount *int
			}
			BannedFromRecommendation struct {
				Artists, Tracks                             recommendationConnection
				EstimatedArtistsCount, EstimatedTracksCount *int
			}
		}
	}
	if err := f.client.graphFor(ctx, s, op, &data); err != nil {
		return page, err
	}
	if !f.Current() || data.Me.ID != s.userID {
		return page, errListenerChanged
	}
	included, excluded := data.Me.CustomizeRecommendations, data.Me.BannedFromRecommendation
	conn, count := included.Artists, included.EstimatedArtistsCount
	switch tab {
	case ExcludedArtists:
		conn, count = excluded.Artists, excluded.EstimatedArtistsCount
	case ExcludedTracks:
		conn, count = excluded.Tracks, excluded.EstimatedTracksCount
	}
	info := conn.PageInfo
	if conn.Edges == nil || info.HasNextPage == nil {
		return page, ErrRecommendationPage
	}
	if *info.HasNextPage {
		if strings.TrimSpace(info.EndCursor) == "" || info.EndCursor == cursor {
			return page, ErrRecommendationPage
		}
		page.Next = info.EndCursor
	}
	if count != nil && *count >= 0 {
		page.EstimatedCount = count
	}
	// Check flags before skipping unnamed nodes. An invisible occurrence
	// can still contradict the row that the listener sees.
	flags := make(map[string]*bool, len(conn.Edges))
	for _, edge := range conn.Edges {
		n := edge.Node
		flag := n.IsBannedFromRecommendation
		if old, seen := flags[n.ID]; seen && (old == nil || flag == nil || *old != *flag) {
			flag = nil
		}
		flags[n.ID] = flag
	}
	for _, edge := range conn.Edges {
		n := edge.Node
		name := n.Name
		if tab == ExcludedTracks {
			name = n.Title
		}
		if !libraryID(n.ID) || strings.TrimSpace(name) == "" {
			continue
		}
		item := RecommendationItem{ID: n.ID, Name: name, Banned: flags[n.ID]}
		if tab == IncludedArtists {
			item.FavoritedAt = edge.Metadata.FavoritedAt
		}
		if tab == ExcludedTracks {
			item.Album, item.BannedAt = n.Album.DisplayTitle, edge.BannedAt
			for _, credit := range n.Contributors.Edges {
				if credit.Node.Name != "" {
					item.Artist = credit.Node.Name
					break
				}
			}
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}

// SetArtistBanned changes recommendation eligibility independently of favorites.
// A lost acknowledgement must never trigger an automatic second mutation.
func (f *FlowSession) SetArtistBanned(ctx context.Context, id string, banned bool) error {
	if !libraryID(id) {
		return errors.New("invalid artist ID")
	}
	s, err := f.listener()
	if err != nil {
		return err
	}
	op := pipe.Request{OperationName: "BanArtistFromRecommendation", Query: banArtistQuery, Variables: map[string]any{"artistId": id}}
	if !banned {
		op.OperationName, op.Query = "UnbanArtistFromRecommendation", unbanArtistQuery
	}
	type result struct{ Artist recommendationNode }
	var data struct{ BanArtistFromRecommendation, UnbanArtistFromRecommendation result }
	if err := f.client.graphAttempt(ctx, s, op, &data); err != nil {
		return err
	}
	if !f.Current() {
		return errListenerChanged
	}
	artist := data.BanArtistFromRecommendation.Artist
	if !banned {
		artist = data.UnbanArtistFromRecommendation.Artist
	}
	flag := artist.IsBannedFromRecommendation
	if artist.ID != id || flag == nil || *flag != banned {
		return ErrFlowUnconfirmed
	}
	return nil
}

const includedArtistsQuery = `query RecommendationsIncludedArtistsTab($artistFirst: Int, $artistCursor: String) {
 me { id customizeRecommendations {
  artists(first: $artistFirst, after: $artistCursor) {
   pageInfo { hasNextPage endCursor }
   edges { node { id name isBannedFromRecommendation } metadata { favoritedAt } }
  }
  estimatedArtistsCount
 } }
}`

const excludedArtistsQuery = `query ArtistExclusionsTab($artistFirst: Int, $artistCursor: String) {
 me { id bannedFromRecommendation {
  artists(first: $artistFirst, after: $artistCursor) {
   pageInfo { hasNextPage endCursor }
   edges { node { id name isBannedFromRecommendation } }
  }
  estimatedArtistsCount
 } }
}`

const excludedTracksQuery = `query TrackExclusionsTab($trackFirst: Int, $trackCursor: String) {
 me { id bannedFromRecommendation {
  tracks(first: $trackFirst, after: $trackCursor) {
   pageInfo { hasNextPage endCursor }
   edges {
    node {
     id title isBannedFromRecommendation
     album { displayTitle }
     contributors { edges { node { ... on Artist { id name } } } }
    }
    bannedAt
   }
  }
  estimatedTracksCount
 } }
}`

const banArtistQuery = `mutation BanArtistFromRecommendation($artistId: String!) {
 banArtistFromRecommendation(artistId: $artistId) { artist { id isBannedFromRecommendation __typename } __typename }
}`

const unbanArtistQuery = `mutation UnbanArtistFromRecommendation($artistId: String!) {
 unbanArtistFromRecommendation(artistId: $artistId) { artist { id isBannedFromRecommendation __typename } __typename }
}`
