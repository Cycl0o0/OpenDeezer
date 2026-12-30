package deezer

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

// Keep export-only data out of playback queues, remote snapshots and logs.
type fileTags struct {
	Track
	albumArtist, genre, isrc, lyrics string
	disc                             int
}

type textTag struct{ id, key, value string }

func (t fileTags) fields() []textTag {
	fields := []textTag{
		{"TPE2", "ALBUMARTIST", t.albumArtist},
		{"TCON", "GENRE", t.genre},
		{"TSRC", "ISRC", t.isrc},
	}
	if t.disc > 0 {
		fields = append(fields, textTag{"TPOS", "DISCNUMBER", strconv.Itoa(t.disc)})
	}
	return fields
}

// Optional lookups run after transfer, before publishing the temporary file.
// Missing metadata, unavailable lyrics and a rejected token leave the audio
// usable. Never retry a lyrics request under a replacement listener.
func (c *Client) exportTags(ctx context.Context, t Track, opts DownloadOptions) fileTags {
	tags := fileTags{Track: t}
	if ctx.Err() != nil || t.ID == "" || (!opts.FetchMetadata && !opts.IncludeLyrics) {
		return tags
	}
	listener := c.current()
	if opts.FetchMetadata {
		b, err := c.restGetContext(ctx, "/track/"+url.PathEscape(t.ID))
		if err == nil {
			tags.mergeDetails(b)
		}
	}
	if opts.IncludeLyrics && ctx.Err() == nil {
		b, detail, err := c.gwRawContext(ctx, listener, "song.getLyrics", `{"sng_id":`+jsonEsc(t.ID)+`}`)
		if err == nil && detail == "" {
			if lyrics, err := decodeLyrics(b); err == nil {
				tags.lyrics = lyrics.Plain
				if strings.TrimSpace(tags.lyrics) == "" {
					lines := make([]string, 0, len(lyrics.Synced))
					for _, line := range lyrics.Synced {
						lines = append(lines, line.Text)
					}
					tags.lyrics = strings.TrimSpace(strings.Join(lines, "\n"))
				}
			}
		}
	}
	return tags
}

func (t *fileTags) mergeDetails(body []byte) {
	var d struct {
		ID     json.Number `json:"id"`
		ISRC   string      `json:"isrc"`
		Disc   json.Number `json:"disk_number"`
		Number json.Number `json:"track_position"`
		Date   string      `json:"release_date"`
		Genre  string      `json:"genre"`
		Album  struct {
			Cover  string     `json:"cover_medium"`
			Title  string     `json:"title"`
			Artist restArtist `json:"artist"`
			Genres struct {
				Data []struct {
					Name string `json:"name"`
				} `json:"data"`
			} `json:"genres"`
		} `json:"album"`
	}
	if json.Unmarshal(body, &d) != nil || d.ID.String() != t.ID {
		return
	}
	if t.ArtworkURL == "" {
		t.ArtworkURL = d.Album.Cover
	}
	t.albumArtist = d.Album.Artist.Name
	t.genre = d.Genre
	if t.genre == "" && len(d.Album.Genres.Data) > 0 {
		t.genre = d.Album.Genres.Data[0].Name
	}
	t.isrc = d.ISRC
	t.disc, _ = strconv.Atoi(d.Disc.String())
	if t.TrackNumber == 0 {
		t.TrackNumber, _ = strconv.Atoi(d.Number.String())
	}
	if t.Year == "" {
		t.Year = yearFromDate(d.Date)
	}
	if t.AlbumName == "" {
		t.AlbumName = d.Album.Title
	}
}
