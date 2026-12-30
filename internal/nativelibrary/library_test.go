package nativelibrary

import (
	"encoding/json"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestNativeLibraryNoListener(t *testing.T) {
	for _, c := range []*deezer.Client{nil, deezer.New("")} {
		if _, err := ReadLibrary(c); err == nil {
			t.Fatal("unbound shelves")
		}
		if SetLibraryFavorite(c, "stale", "artist", "42", true) == nil {
			t.Fatal("unbound write")
		}
	}
}

func TestUnavailableShelfIsDistinctFromEmpty(t *testing.T) {
	b, err := json.Marshal(Library{Listener: "fixture", Albums: bridge.FromAlbums(nil), Artists: bridge.FromArtistInfos(nil)})
	if err != nil || string(b) != `{"listener":"fixture","albums":[],"artists":[],"playlists":null}` {
		t.Fatalf("%s: %v", b, err)
	}
}
