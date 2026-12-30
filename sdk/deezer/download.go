package deezer

import (
	"context"
	"io"

	internaldeezer "github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// ---- download errors ----

// ErrPremiumRequired is returned by [Client.SaveTrack] when the account is not
// entitled to full-track streaming (Deezer Free). Use errors.Is to detect it.
var ErrPremiumRequired = internaldeezer.ErrPremiumRequired

// ErrPreviewOnly is returned by [Client.SaveTrack] when the only source Deezer
// offers is the 30-second preview. Use errors.Is to detect it.
var ErrPreviewOnly = internaldeezer.ErrPreviewOnly

// DownloadTrack fetches and decrypts a Deezer stream to w. plan must come from
// [Client.PrepareStream] (tracks) or [Client.PodcastEpisodeStream] (episodes,
// which are unencrypted). The bytes written form a valid MP3 or FLAC file and
// can be piped directly to a decoder or saved to disk.
//
//	plan, err := client.PrepareStream("3135556")
//	if err != nil { log.Fatal(err) }
//	f, _ := os.Create("track." + strings.ToLower(plan.Format))
//	defer f.Close()
//	if err := deezer.DownloadTrack(plan, f); err != nil { log.Fatal(err) }
//
// DownloadTrack cannot be cancelled once started; use [DownloadTrackContext] to
// abort a download or bound its total duration.
func DownloadTrack(plan *StreamPlan, w io.Writer) error {
	return internaldeezer.DownloadTrack(plan, w)
}

// DownloadTrackContext is [DownloadTrack] with cancellation. Cancelling ctx
// aborts the in-flight CDN read and unblocks the copy, so callers can implement
// a "cancel download" action or a per-download deadline.
func DownloadTrackContext(ctx context.Context, plan *StreamPlan, w io.Writer) error {
	return internaldeezer.DownloadTrackContext(ctx, plan, w)
}

// SaveTrack downloads trackID into dir, choosing a filename from the track's
// title/artist and the resolved format's extension, and returns the written
// path. Downloads are premium-only ([ErrPremiumRequired]); a track available
// only as a 30-second preview is refused ([ErrPreviewOnly]). If dir is empty the
// working directory is used.
func (cl *Client) SaveTrack(ctx context.Context, trackID, dir string) (string, error) {
	return cl.c.SaveTrack(ctx, trackID, dir)
}

// DownloadOptions controls file exports. Set Quality to a pointer to a quality
// constant's value to override playback. Pattern accepts {artist}, {album},
// {number} and {title} in slash-separated folders and a filename. The engine
// adds the track ID and actual file extension. Progress may run concurrently.
// FetchMetadata requests extra recording details. IncludeLyrics embeds text
// when available. Both lookups are opt-in and best effort on newly saved files.
type DownloadOptions = internaldeezer.DownloadOptions

// DownloadProgress reports one completed, skipped or failed track.
type DownloadProgress = internaldeezer.DownloadProgress

// ErrPartialDownload accompanies the successful paths when some tracks failed.
var ErrPartialDownload = internaldeezer.ErrPartialDownload

// SaveTrackWithOptions exports one track with the requested naming and quality.
func (cl *Client) SaveTrackWithOptions(ctx context.Context, id, dir string, opts DownloadOptions) (string, error) {
	return cl.c.SaveTrackWithOptions(ctx, id, dir, opts)
}

// SaveAlbum exports all tracks in an album.
func (cl *Client) SaveAlbum(ctx context.Context, id, dir string, opts DownloadOptions) ([]string, error) {
	return cl.c.SaveAlbum(ctx, id, dir, opts)
}

// SavePlaylist exports all tracks in a playlist.
func (cl *Client) SavePlaylist(ctx context.Context, id, dir string, opts DownloadOptions) ([]string, error) {
	return cl.c.SavePlaylist(ctx, id, dir, opts)
}

// DownloadQueue serializes file exports with bounded parallelism within a job.
// See [Client.Downloads]. Use Snapshot to observe changes, Cancel to interrupt
// a transfer, Retry to retry unfinished rows and Remove to dismiss history.
type DownloadQueue = internaldeezer.DownloadQueue

// DownloadJob includes the original request and per-song results.
type DownloadJob = internaldeezer.DownloadJob

// DownloadRow describes the transfer at one position in the original listing.
type DownloadRow = internaldeezer.DownloadRow

// Downloads shares one in-memory queue per listener session. Login and profile
// switches cancel outstanding work and retire old handles. Keep the context
// passed to Enqueue or Retry alive until the job finishes. Close on sign-out.
func (cl *Client) Downloads() *DownloadQueue { return cl.c.Downloads() }
