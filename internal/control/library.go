package control

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
)

var libraryPaths = [...]string{"/library/tracks", "/library/albums", "/library/artists", "/library/playlists"}

func libraryPath(path string) bool {
	return path == "/playlists" || slices.Contains(libraryPaths[:], path)
}

// Every shelf is read separately. A phone opening one tab must not cause
// the host to fetch the rest of the listener's library.
func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if s.client == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "not available")
		return
	}
	reader := s.client.LibraryReader()
	profile := reader.Profile()
	owner := s.grantOwner()
	if !reader.Current() {
		writeJSONError(w, http.StatusServiceUnavailable, "not signed in")
		return
	}

	// Recheck the grant after taking the identity snapshot and again after
	// paging. A profile switch or a revoked peer invalidates an in-flight read.
	allowed := func() bool {
		if r.Context().Err() != nil || s.grantOwner() != owner {
			return false
		}
		if s.secure != nil {
			principal, ok := r.Context().Value(callerKey{}).(caller)
			if !ok {
				return false
			}
			peer, err := s.secure.Admit(r.Context(), r.RemoteAddr)
			if err != nil || peer != principal.peer {
				return false
			}
		}
		return s.refusal(r) == "" && reader.Current() && s.grantOwner() == owner && r.Context().Err() == nil
	}
	if !allowed() {
		writeJSONError(w, http.StatusUnauthorized, "library access expired")
		return
	}
	var data any
	var err error
	switch r.URL.Path {
	case "/library/albums":
		items, e := reader.Albums()
		err = e
		data = map[string]any{"albums": bridge.FromAlbums(items)}
	case "/library/artists":
		items, e := reader.Artists()
		err = e
		data = map[string]any{"artists": bridge.FromArtistInfos(items)}
	case "/library/tracks":
		items, e := reader.Tracks()
		err = e
		data = map[string]any{"tracks": bridge.FromTracks(items)}
	case "/playlists", "/library/playlists":
		items, e := reader.Playlists()
		err = e
		if r.URL.Path == "/playlists" {
			// Preserve the original capitalized API for existing controllers.
			data = map[string]any{"playlists": items}
		} else {
			data = map[string]any{"playlists": bridge.FromPlaylistsFor(items, profile)}
		}
	default:
		http.NotFound(w, r)
		return
	}
	// Check again after encoding: shelf responses can be several MiB.
	body, marshalErr := json.Marshal(data)
	if !allowed() {
		writeJSONError(w, http.StatusUnauthorized, "library access expired")
		return
	}
	if err != nil || marshalErr != nil || len(body) > maxControlResponseBytes {
		writeJSONError(w, http.StatusBadGateway, "library unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
