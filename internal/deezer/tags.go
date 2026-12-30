package deezer

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bogem/id3v2/v2"
	"github.com/go-flac/flacpicture"
	"github.com/go-flac/flacvorbis"
	flac "github.com/go-flac/go-flac"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

// ArtworkFetcher fetches bytes for a Deezer artwork URL (or upgraded size).
// Supply a no-op or fake for tests so no network calls are made.
type ArtworkFetcher func(ctx context.Context, artworkURL string) ([]byte, error)

// upgradeArtworkURL follows existing patterns (gwCover uses 250x250; API
// responses use cover_medium / picture_medium). We request a reasonably large
// 500x500 variant suitable for embedded covers.
func upgradeArtworkURL(u string) string {
	if u == "" {
		return ""
	}
	for _, old := range []string{"250x250-000000-80-0-0.jpg", "250x250", "120x120", "56x56", "80x80"} {
		if strings.Contains(u, old) {
			rep := "500x500"
			if strings.Contains(old, "000000") {
				rep = "500x500-000000-80-0-0.jpg"
			}
			return strings.Replace(u, old, rep, 1)
		}
	}
	return u
}

// artworkTimeout bounds the download of one cover. The track is saved without it
// rather than held up. A variable for the tests.
var artworkTimeout = 30 * time.Second

func defaultArtworkFetcher(ctx context.Context, url string) ([]byte, error) {
	if url == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, artworkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", downloadUserAgent)
	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil, classifyNet(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artwork CDN returned %s", resp.Status)
	}
	return fetch.ReadAll(resp.Body, fetch.MaxImage)
}

// tagFile attaches metadata (and optional cover) to a freshly written audio
// file. On any error the audio bytes are left untouched (no partial tag
// overwrite that would corrupt playback) and the error is returned for the
// caller to log as non-fatal.
func tagFile(ctx context.Context, path string, t fileTags, artworkURL string, fetch ArtworkFetcher) error {
	if fetch == nil {
		fetch = defaultArtworkFetcher
	}
	var art []byte
	if artworkURL != "" {
		if b, err := fetch(ctx, artworkURL); err == nil && len(b) > 0 {
			art = b
		} else if err != nil {
			odlog.Debug("tag: artwork fetch for %s: %v (continuing without art)", path, err)
		}
	}

	// saveTrack tags the in-progress "<name>.<ext>.part" temp file before
	// renaming it over the final name, so dispatch on the real extension
	// underneath the .part suffix.
	lower := strings.ToLower(strings.TrimSuffix(path, ".part"))
	if strings.HasSuffix(lower, ".flac") {
		return tagFLAC(path, t, art)
	}
	return tagMP3(path, t, art)
}

func tagMP3(path string, t fileTags, art []byte) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("id3v2 open: %w", err)
	}
	tag, err := id3v2.ParseReader(f, id3v2.Options{Parse: false})
	if err != nil {
		// The library keeps the file when it cannot read the header. Windows neither
		// renames nor removes a file that is open, so the download would stay a .part.
		_ = f.Close()
		return fmt.Errorf("id3v2 open: %w", err)
	}
	// Close closes the underlying file, flushing the write done by Save. If Save
	// succeeded, surface a Close/flush error instead of silently dropping it; if
	// Save already failed, keep that error (it's the more informative one).
	defer func() {
		if cerr := tag.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("id3v2 close: %w", cerr)
		}
	}()

	tag.SetDefaultEncoding(id3v2.EncodingUTF8)
	tag.SetTitle(t.Name)
	tag.SetArtist(t.ArtistLine())
	tag.SetAlbum(t.AlbumName)
	for _, field := range t.fields() {
		if field.value == "" {
			continue
		}
		tag.AddTextFrame(field.id, id3v2.EncodingUTF8, field.value)
	}
	if t.lyrics != "" {
		tag.AddUnsynchronisedLyricsFrame(id3v2.UnsynchronisedLyricsFrame{Encoding: id3v2.EncodingUTF8, Language: "und", Lyrics: t.lyrics})
	}
	if t.Year != "" {
		tag.SetYear(t.Year)
	}
	if t.TrackNumber > 0 {
		id := tag.CommonID("Track number/Position in set")
		tag.AddTextFrame(id, id3v2.EncodingUTF8, fmt.Sprintf("%d", t.TrackNumber))
	}
	if len(art) > 0 {
		pic := id3v2.PictureFrame{
			Encoding:    id3v2.EncodingUTF8,
			MimeType:    "image/jpeg",
			PictureType: id3v2.PTFrontCover,
			Description: "Front cover",
			Picture:     art,
		}
		tag.AddAttachedPicture(pic)
	}
	if err := tag.Save(); err != nil {
		return fmt.Errorf("id3v2 save: %w", err)
	}
	return nil
}

func tagFLAC(path string, t fileTags, art []byte) error {
	f, err := flac.ParseFile(path)
	if err != nil {
		return fmt.Errorf("flac parse: %w", err)
	}

	// Preserve StreamInfo (must be first). Drop prior comment/picture blocks
	// so we control the final set.
	newMeta := make([]*flac.MetaDataBlock, 0, len(f.Meta)+2)
	if len(f.Meta) > 0 {
		newMeta = append(newMeta, f.Meta[0])
	}
	for _, m := range f.Meta[1:] {
		if m.Type != flac.VorbisComment && m.Type != flac.Picture {
			newMeta = append(newMeta, m)
		}
	}

	cmts := flacvorbis.New()
	// flacvorbis.Add only rejects malformed field names, and ours are library
	// constants, so this never fails in practice — but aggregate the errors
	// rather than silently dropping a comment on the floor.
	var addErr error
	add := func(field, val string) {
		if addErr == nil {
			addErr = cmts.Add(field, val)
		}
	}
	add(flacvorbis.FIELD_TITLE, t.Name)
	add(flacvorbis.FIELD_ARTIST, t.ArtistLine())
	add(flacvorbis.FIELD_ALBUM, t.AlbumName)
	for _, field := range t.fields() {
		if field.value == "" {
			continue
		}
		add(field.key, field.value)
	}
	if t.lyrics != "" {
		add("LYRICS", t.lyrics)
	}
	if t.TrackNumber > 0 {
		add(flacvorbis.FIELD_TRACKNUMBER, fmt.Sprintf("%d", t.TrackNumber))
	}
	if t.Year != "" {
		add(flacvorbis.FIELD_DATE, t.Year)
	}
	if addErr != nil {
		return fmt.Errorf("flac vorbis comment: %w", addErr)
	}
	cm := cmts.Marshal()
	newMeta = append(newMeta, &cm)

	if len(art) > 0 {
		p, perr := flacpicture.NewFromImageData(flacpicture.PictureTypeFrontCover, "Front cover", art, "image/jpeg")
		if perr == nil {
			pm := p.Marshal()
			newMeta = append(newMeta, &pm)
		}
	}

	f.Meta = newMeta

	// go-flac's Save is an in-place O_TRUNC rewrite of path: a short write
	// (ENOSPC, crash) would destroy the just-downloaded audio while tagging
	// errors are treated as non-fatal by callers. Write the tagged copy next
	// to the original and atomically rename it over path only on full
	// success; on any error the original bytes are never touched.
	mode := os.FileMode(0o644)
	if fi, serr := os.Stat(path); serr == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tag-*")
	if err != nil {
		return fmt.Errorf("flac tag temp: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(f.Marshal()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("flac tag write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("flac tag close: %w", err)
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("flac tag rename: %w", err)
	}
	return nil
}
