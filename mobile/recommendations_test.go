package odmobile

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativeflow"
)

func (f *flowFixture) review(t *testing.T, raw, want string) nativeflow.ReviewResult {
	t.Helper()
	var result nativeflow.ReviewResult
	if err := json.Unmarshal([]byte(RecommendationsJSON(f.listener, raw)), &result); err != nil || result.Status != want {
		t.Fatalf("%s: got %+v (%v), want %s", raw, result, err, want)
	}
	return result
}

func TestRecommendationReviewPagingAndApproval(t *testing.T) {
	f := mobileMix(t)
	var calls int
	f.radio = func(string) string { return firstMix }
	mix := f.expect(t, `{"action":"start"}`, "ok")
	f.graph = func(op string, v map[string]any) string {
		calls++
		switch op {
		case "RecommendationsIncludedArtistsTab":
			if calls == 1 && v["artistCursor"] == nil {
				return `{"data":{"me":{"id":"42","customizeRecommendations":{"estimatedArtistsCount":28,"artists":{"edges":[{"node":{"id":"7","name":"First","isBannedFromRecommendation":false}},{"node":{"id":"8","name":"Unknown"}}],"pageInfo":{"hasNextPage":true,"endCursor":"opaque"}}}}}}`
			}
			if calls == 2 && v["artistCursor"] == "opaque" {
				return `{"data":{"me":{"id":"42","customizeRecommendations":{"artists":{"edges":[{"node":{"id":"9","name":"Second","isBannedFromRecommendation":false}}],"pageInfo":{"hasNextPage":false}}}}}}`
			}
		case "BanArtistFromRecommendation":
			if calls == 3 && v["artistId"] == "9" {
				return `{"data":{"banArtistFromRecommendation":{"artist":{"id":"9","isBannedFromRecommendation":true}}}}`
			}
		}
		t.Fatalf("unexpected request %d %s %v", calls, op, v)
		return ""
	}
	open := `{"action":"open","tab":"includedArtists"}`
	page := f.review(t, open, "ok")
	if page.Handle == "" || !page.More || len(page.Items) != 2 || page.Items[0].Action != "ban" || page.Items[1].Action != "" || page.EstimatedCount == nil || *page.EstimatedCount != 28 {
		t.Fatal(page)
	}
	write := func(handle, id, action string, confirmed bool) string {
		return fmt.Sprintf(`{"tab":"includedArtists","action":%q,"handle":%q,"id":%q,"confirmed":%t}`, action, handle, id, confirmed)
	}
	f.review(t, write(page.Handle, "8", "ban", true), "invalid")
	f.review(t, write(page.Handle, "7", "allow", true), "invalid")
	f.review(t, write(page.Handle, "7", "ban", false), "invalid")
	f.review(t, write(page.Handle, "9", "ban", true), "invalid")
	f.review(t, open+`{}`, "invalid")
	f.review(t, `{"action":"open","tab":"includedArtists","cursor":"invented"}`, "invalid")
	next := fmt.Sprintf(`{"action":"next","tab":"includedArtists","handle":%q}`, page.Handle)
	second := f.review(t, next, "ok")
	if second.More || second.Handle == page.Handle || len(second.Items) != 1 || second.Items[0].ID != "9" {
		t.Fatal(second)
	}
	f.review(t, next, "stale")
	f.review(t, write(page.Handle, "7", "ban", true), "stale")
	approval := write(second.Handle, "9", "ban", true)
	f.review(t, approval, "ok")
	f.review(t, approval, "stale")
	if calls != 3 {
		t.Fatal(calls)
	}
	f.expect(t, fmt.Sprintf(`{"action":"close","handle":%q}`, mix.Handle), "ok")
}

func TestRecommendationReviewRestoresOnlyExplicitExclusions(t *testing.T) {
	for _, tab := range []string{"excludedArtists", "excludedTracks"} {
		t.Run(tab, func(t *testing.T) {
			f := mobileMix(t)
			var writes int
			f.graph = func(op string, v map[string]any) string {
				switch op {
				case "ArtistExclusionsTab":
					return `{"data":{"me":{"id":"42","bannedFromRecommendation":{"artists":{"edges":[{"node":{"id":"7","name":"A","isBannedFromRecommendation":true}}],"pageInfo":{"hasNextPage":false}}}}}}`
				case "TrackExclusionsTab":
					return `{"data":{"me":{"id":"42","bannedFromRecommendation":{"tracks":{"edges":[{"node":{"id":"7","title":"A","isBannedFromRecommendation":true}},{"node":{"id":"9","title":"Other","isBannedFromRecommendation":false}}],"pageInfo":{"hasNextPage":false}}}}}}`
				case "UnbanArtistFromRecommendation", "UnbanTrackFromRecommendation":
					if (op == "UnbanTrackFromRecommendation") != (tab == "excludedTracks") {
						t.Fatal(op)
					}
					writes++
					return `{"data":{}}`
				default:
					t.Fatalf("unexpected account change: %s", op)
					return ""
				}
			}
			open := fmt.Sprintf(`{"action":"open","tab":%q}`, tab)
			page := f.review(t, open, "ok")
			if len(page.Items) == 0 || page.Items[0].Action != "allow" {
				t.Fatal(page)
			}
			req := fmt.Sprintf(`{"action":"allow","tab":%q,"handle":%q,"id":"7","confirmed":true}`, tab, page.Handle)
			if tab == "excludedTracks" {
				if len(page.Items) != 2 || page.Items[1].Action != "" {
					t.Fatal(page)
				}
				f.review(t, strings.Replace(req, `"id":"7"`, `"id":"9"`, 1), "invalid")
			}
			f.review(t, req, "unconfirmed")
			f.review(t, req, "stale")
			if writes != 1 {
				t.Fatal(writes)
			}
		})
	}
}

func TestRecommendationReviewReloginDuringRead(t *testing.T) {
	f := mobileMix(t)
	started, finish := make(chan struct{}), make(chan struct{})
	f.graph = func(string, map[string]any) string {
		close(started)
		<-finish
		return `{"data":{"me":{"id":"42","customizeRecommendations":{"artists":{"edges":[{"node":{"id":"7","name":"Earlier"}}],"pageInfo":{"hasNextPage":false}}}}}}`
	}
	reply := make(chan string, 1)
	go func() {
		reply <- RecommendationsJSON(f.listener, `{"action":"open","tab":"includedArtists"}`)
	}()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		close(finish)
		t.Fatal("request did not start")
	}
	// The same listener key after a fresh login cannot revive the old view.
	setClient(fakeMobileClient(t, "42"))
	close(finish)
	var result nativeflow.ReviewResult
	if err := json.Unmarshal([]byte(<-reply), &result); err != nil || result.Status != "listener" || len(result.Items) != 0 || result.Handle != "" {
		t.Fatal(result, err)
	}
}

func TestRecommendationReviewConcurrentConfirmation(t *testing.T) {
	f := mobileMix(t)
	started, finish := make(chan struct{}), make(chan struct{})
	f.graph = func(op string, v map[string]any) string {
		if op == "ArtistExclusionsTab" {
			return `{"data":{"me":{"id":"42","bannedFromRecommendation":{"artists":{"edges":[{"node":{"id":"7","name":"A","isBannedFromRecommendation":true}}],"pageInfo":{"hasNextPage":false}}}}}}`
		}
		if op != "UnbanArtistFromRecommendation" || v["artistId"] != "7" {
			return `{"data":{}}`
		}
		close(started)
		<-finish
		return `{"data":{"unbanArtistFromRecommendation":{"artist":{"id":"7","isBannedFromRecommendation":false}}}}`
	}
	open := `{"action":"open","tab":"excludedArtists"}`
	page := f.review(t, open, "ok")
	raw := fmt.Sprintf(`{"tab":"excludedArtists","action":"allow","handle":%q,"id":"7","confirmed":true}`, page.Handle)
	reply := make(chan string, 1)
	go func() { reply <- RecommendationsJSON(f.listener, raw) }()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		close(finish)
		t.Fatal("approval did not start")
	}
	f.review(t, raw, "stale")
	f.review(t, open, "busy")
	close(finish)
	var result nativeflow.ReviewResult
	if err := json.Unmarshal([]byte(<-reply), &result); err != nil || result.Status != "ok" {
		t.Fatal(result, err)
	}
	f.review(t, raw, "stale")
}

func TestRecommendationReviewConflictingOccurrences(t *testing.T) {
	f := mobileMix(t)
	reads := 0
	f.graph = func(op string, _ map[string]any) string {
		if op != "RecommendationsIncludedArtistsTab" {
			t.Fatalf("unexpected mutation %s", op)
		}
		reads++
		return `{"data":{"me":{"id":"42","customizeRecommendations":{"artists":{"edges":[
			{"node":{"id":"7","name":"First","isBannedFromRecommendation":false}},
			{"node":{"id":"7","name":"Second","isBannedFromRecommendation":true}},
			{"node":{"id":"8","name":"Known","isBannedFromRecommendation":false}},
			{"node":{"id":"8","name":"Unknown"}},
			{"node":{"id":"6","name":"Visible","isBannedFromRecommendation":false}},
			{"node":{"id":"6","name":"  ","isBannedFromRecommendation":true}},
			{"node":{"id":"9","name":"Original","isBannedFromRecommendation":false}},
			{"node":{"id":"9","name":"Repeat","isBannedFromRecommendation":false}}
		],"pageInfo":{"hasNextPage":false}}}}}}`
	}
	page := f.review(t, `{"action":"open","tab":"includedArtists"}`, "ok")
	if len(page.Items) != 7 {
		t.Fatal(page)
	}
	for i, row := range page.Items {
		if i < 5 && row.Action != "" {
			t.Errorf("conflicting occurrence %d offered %q", i, row.Action)
		}
		if i >= 5 && row.Action != "ban" {
			t.Errorf("agreeing occurrence %d lost approval", i)
		}
	}
	for _, action := range []string{"ban", "allow"} {
		f.review(t, fmt.Sprintf(`{"action":%q,"tab":"includedArtists","handle":%q,"id":"7","confirmed":true}`, action, page.Handle), "invalid")
	}
	f.review(t, fmt.Sprintf(`{"action":"close","tab":"includedArtists","handle":%q}`, page.Handle), "ok")
	if reads != 1 {
		t.Fatal(reads)
	}
}
