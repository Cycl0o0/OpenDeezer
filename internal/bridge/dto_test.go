package bridge

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestGoldenWireCompatibility(t *testing.T) {
	artist := deezer.Artist{ID: "artist-1", Name: "First Artist"}

	tests := []struct {
		name     string
		value    any
		wantJSON string
		wantKeys []string
	}{
		{
			name: "track",
			value: FromTrack(deezer.Track{
				ID: "track-1", Name: "Wire Song", DurationMS: 123456,
				Artists:   []deezer.Artist{artist, {ID: "artist-2", Name: "Guest Artist"}},
				AlbumName: "Wire Album", ArtworkURL: "https://img.example/track.jpg", Explicit: true,
			}),
			wantJSON: `{"id":"track-1","name":"Wire Song","durationMs":123456,"artists":[{"id":"artist-1","name":"First Artist"},{"id":"artist-2","name":"Guest Artist"}],"artistLine":"First Artist, Guest Artist","artistId":"artist-1","albumName":"Wire Album","artworkUrl":"https://img.example/track.jpg","explicit":true}`,
			wantKeys: []string{"albumName", "artistId", "artistLine", "artists", "artworkUrl", "durationMs", "explicit", "id", "name"},
		},
		{
			name: "album",
			value: FromAlbum(deezer.Album{
				ID: "album-1", Name: "Wire Album", Artists: []deezer.Artist{artist},
				ArtworkURL: "https://img.example/album.jpg",
			}),
			wantJSON: `{"id":"album-1","name":"Wire Album","artists":[{"id":"artist-1","name":"First Artist"}],"artworkUrl":"https://img.example/album.jpg"}`,
			wantKeys: []string{"artists", "artworkUrl", "id", "name"},
		},
		{
			name: "playlist",
			value: FromPlaylist(deezer.Playlist{
				ID: "playlist-1", Name: "Wire Mix", Owner: "Listener", TrackCount: 42,
				ArtworkURL: "https://img.example/playlist.jpg",
			}),
			wantJSON: `{"id":"playlist-1","name":"Wire Mix","owner":"Listener","trackCount":42,"artworkUrl":"https://img.example/playlist.jpg"}`,
			wantKeys: []string{"artworkUrl", "id", "name", "owner", "trackCount"},
		},
		{
			name: "collaborative playlist",
			value: FromPlaylistFor(deezer.Playlist{
				ID: "playlist-2", Name: "Shared Mix", Owner: "Friend", OwnerID: "7", TrackCount: 9,
				ArtworkURL: "https://img.example/shared.jpg", Collaborative: true,
			}, "42"),
			wantJSON: `{"id":"playlist-2","name":"Shared Mix","owner":"Friend","trackCount":9,"artworkUrl":"https://img.example/shared.jpg","ownerId":"7","collaborative":true,"canEdit":true}`,
			wantKeys: []string{"artworkUrl", "canEdit", "collaborative", "id", "name", "owner", "ownerId", "trackCount"},
		},
		{
			name:     "artist info",
			value:    FromArtistInfo(deezer.ArtistInfo{ID: "artist-1", Name: "First Artist", ArtworkURL: "https://img.example/artist.jpg", NbFans: 99}),
			wantJSON: `{"id":"artist-1","name":"First Artist","artworkUrl":"https://img.example/artist.jpg","nbFans":99}`,
			wantKeys: []string{"artworkUrl", "id", "name", "nbFans"},
		},
		{
			name:     "podcast",
			value:    FromPodcast(deezer.Podcast{ID: "podcast-1", Name: "Wire Cast", Description: "A show", ArtworkURL: "https://img.example/podcast.jpg", EpisodeCount: 7}),
			wantJSON: `{"id":"podcast-1","name":"Wire Cast","description":"A show","artworkUrl":"https://img.example/podcast.jpg","episodeCount":7}`,
			wantKeys: []string{"artworkUrl", "description", "episodeCount", "id", "name"},
		},
		{
			name: "episode",
			value: FromEpisode(deezer.Episode{
				ID: "episode-1", Title: "The Episode", Description: "An episode",
				ArtworkURL: "https://img.example/episode.jpg", DurationMS: 654321,
				ReleaseDate: "2026-07-11", PodcastName: "Wire Cast",
			}),
			wantJSON: `{"id":"episode-1","title":"The Episode","description":"An episode","artworkUrl":"https://img.example/episode.jpg","durationMs":654321,"releaseDate":"2026-07-11","podcastName":"Wire Cast"}`,
			wantKeys: []string{"artworkUrl", "description", "durationMs", "id", "podcastName", "releaseDate", "title"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tt.wantJSON {
				t.Fatalf("wire JSON changed\n got: %s\nwant: %s", got, tt.wantJSON)
			}
			assertJSONKeys(t, got, tt.wantKeys)
		})
	}
}

func TestTrackKindRoundTrip(t *testing.T) {
	song := FromTrack(deezer.Track{ID: "s", Name: "Song"})
	raw, err := json.Marshal(song)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "kind") {
		t.Fatalf("empty kind must stay off the wire, got %s", raw)
	}
	ep := FromTrack(deezer.Episode{ID: "e", Title: "Ep", PodcastName: "Show"}.AsTrack())
	raw, err = json.Marshal(ep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind":"episode"`) {
		t.Fatalf("episode kind missing: %s", raw)
	}
	back := ToTrack(ep)
	if back.Kind != "episode" || back.ID != "e" || back.Name != "Ep" {
		t.Fatalf("ToTrack = %+v", back)
	}
}

func TestTrackWireCompatibilityWithoutArtists(t *testing.T) {
	got, err := json.Marshal(FromTrack(deezer.Track{ID: "track-empty"}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `{"id":"track-empty","name":"","durationMs":0,"artists":[],"artistLine":"","albumName":"","artworkUrl":"","explicit":false}`
	if string(got) != want {
		t.Fatalf("empty track wire JSON changed\n got: %s\nwant: %s", got, want)
	}
	assertJSONKeys(t, got, []string{"albumName", "artistLine", "artists", "artworkUrl", "durationMs", "explicit", "id", "name"})
}

func TestCollectionConvertersPreserveEmptyArrays(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{"artists", FromArtists(nil)},
		{"tracks", FromTracks(nil)},
		{"albums", FromAlbums(nil)},
		{"playlists", FromPlaylists(nil)},
		{"artist infos", FromArtistInfos(nil)},
		{"podcasts", FromPodcasts(nil)},
		{"episodes", FromEpisodes(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != "[]" {
				t.Fatalf("nil input marshaled as %s, want []", got)
			}
		})
	}
}

func TestPlaylistsForMarksEditable(t *testing.T) {
	playlists := []deezer.Playlist{
		{ID: "own", OwnerID: "42"},
		{ID: "shared", OwnerID: "7", Collaborative: true},
		{ID: "followed", OwnerID: "7"},
		{ID: "unknown"},
	}
	want := map[string]bool{"own": true, "shared": true, "followed": false, "unknown": false}

	got := FromPlaylistsFor(playlists, "42")
	if len(got) != len(playlists) {
		t.Fatalf("got %d playlists, want %d", len(got), len(playlists))
	}
	for i, p := range got {
		if p.ID != playlists[i].ID || p.OwnerID != playlists[i].OwnerID || p.Collaborative != playlists[i].Collaborative {
			t.Errorf("playlist %d = %+v, want the fields of %+v", i, p, playlists[i])
		}
		if p.CanEdit != want[p.ID] {
			t.Errorf("%s: CanEdit = %v, want %v", p.ID, p.CanEdit, want[p.ID])
		}
	}

	// Not signed in: nothing is editable, and the plain converter never says so.
	for _, p := range FromPlaylistsFor(playlists, "") {
		if p.CanEdit {
			t.Errorf("%s: CanEdit with no user", p.ID)
		}
	}
	for _, p := range FromPlaylists(playlists) {
		if p.CanEdit {
			t.Errorf("%s: FromPlaylists set CanEdit", p.ID)
		}
	}
	if got, err := json.Marshal(FromPlaylistsFor(nil, "42")); err != nil || string(got) != "[]" {
		t.Errorf("nil input marshaled as %s (err %v), want []", got, err)
	}
}

func assertJSONKeys(t *testing.T, data []byte, want []string) {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatalf("unmarshal object: %v", err)
	}
	got := make([]string, 0, len(object))
	for key := range object {
		got = append(got, key)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("wire keys changed: got %v, want %v", got, want)
	}
}
