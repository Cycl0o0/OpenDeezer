package deezer

import (
	"fmt"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestRecommendationPages(t *testing.T) {
	for _, tc := range []struct {
		tab                     RecommendationTab
		op, section, kind, node string
	}{
		{IncludedArtists, "RecommendationsIncludedArtistsTab", "customizeRecommendations", "artist", `"name":"A","isBannedFromRecommendation":false`},
		{ExcludedArtists, "ArtistExclusionsTab", "bannedFromRecommendation", "artist", `"name":"A","isBannedFromRecommendation":true`},
		{ExcludedTracks, "TrackExclusionsTab", "bannedFromRecommendation", "track", `"title":"Song","contributors":{"edges":[{"node":{"name":"A"}}]},"isBannedFromRecommendation":true`},
	} {
		t.Run(tc.op, func(t *testing.T) {
			calls := 0
			c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
				calls++
				if op.OperationName != tc.op || op.Variables[tc.kind+"First"] != float64(50) || (calls == 1 && op.Variables[tc.kind+"Cursor"] != nil) || (calls == 2 && op.Variables[tc.kind+"Cursor"] != "opaque") {
					t.Fatal(op)
				}
				return fmt.Sprintf(`{"data":{"me":{"id":"2","%s":{"%ss":{"pageInfo":{"hasNextPage":true,"endCursor":"opaque"},"edges":[null,{"node":{"id":"7",%s},"metadata":{"favoritedAt":"date"}}]}}}}}`, tc.section, tc.kind, tc.node)
			})
			source := c.NewFlowSession()
			page, err := source.Recommendations(t.Context(), tc.tab, "")
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != "7" || page.Items[0].Banned == nil || *page.Items[0].Banned != (tc.tab != IncludedArtists) || page.Next != "opaque" {
				t.Fatal(page, err)
			}
			if tc.tab == IncludedArtists && page.Items[0].FavoritedAt != "date" || tc.tab == ExcludedTracks && page.Items[0].Artist != "A" {
				t.Fatal(page)
			}
			if _, err = source.Recommendations(t.Context(), tc.tab, page.Next); err == nil {
				t.Fatal("cursor loop")
			}
		})
	}
}

func TestRecommendationInvalidPage(t *testing.T) {
	for _, reply := range []string{`{}`, `{"me":{"id":"3","customizeRecommendations":{"artists":{"edges":[],"pageInfo":{"hasNextPage":false}}}}}`, `{"me":{"id":"2","customizeRecommendations":{"artists":{"edges":[],"pageInfo":{"hasNextPage":true}}}}}`} {
		c, _ := fakePlaylistEditor(t, func(pipe.Request) string { return `{"data":` + reply + "}" })
		if _, err := c.NewFlowSession().Recommendations(t.Context(), IncludedArtists, ""); err == nil {
			t.Fatal(reply)
		}
	}
}

func TestRecommendationArtistApproval(t *testing.T) {
	for _, ban := range []bool{false, true} {
		name, field := "BanArtistFromRecommendation", "banArtistFromRecommendation"
		if !ban {
			name, field = "UnbanArtistFromRecommendation", "unbanArtistFromRecommendation"
		}
		for _, flag := range []any{ban, !ban, nil} {
			calls := 0
			c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
				calls++
				if op.OperationName != name || op.Variables["artistId"] != "7" {
					t.Fatal(op)
				}
				if flag == nil {
					return `{"data":{}}`
				}
				return fmt.Sprintf(`{"data":{"%s":{"artist":{"id":"7","isBannedFromRecommendation":%t}}}}`, field, flag)
			})
			source := c.NewFlowSession()
			if err := source.SetArtistBanned(t.Context(), "7", ban); (err == nil) != (flag == ban) || calls != 1 {
				t.Fatal(err, calls)
			}
			source.profile = "3"
			if source.SetArtistBanned(t.Context(), "7", ban) == nil || calls != 1 {
				t.Fatal("stale write")
			}
		}
	}
}

func TestRecommendationUnknownFlag(t *testing.T) {
	c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
		return `{"data":{"me":{"id":"2","customizeRecommendations":{"estimatedArtistsCount":28,"artists":{"edges":[{"node":{"id":"8","name":"Example","unknown":"extra"}}],"pageInfo":{"hasNextPage":false,"endCursor":"last"}}}}}}`
	})
	source := c.NewFlowSession()
	page, err := source.Recommendations(t.Context(), IncludedArtists, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].Banned != nil || page.EstimatedCount == nil || *page.EstimatedCount != 28 || page.Next != "" {
		t.Fatal(page, err)
	}
}

func TestRecommendationWrongArtist(t *testing.T) {
	c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
		return `{"data":{"banArtistFromRecommendation":{"artist":{"id":"99","isBannedFromRecommendation":true}}}}`
	})
	if err := c.NewFlowSession().SetArtistBanned(t.Context(), "7", true); err != ErrFlowUnconfirmed {
		t.Fatal(err)
	}
}
