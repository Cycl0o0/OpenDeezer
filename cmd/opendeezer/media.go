package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/ui"
)

const mediaUsage = `Usage:
  opendeezer [flags] [link]
  opendeezer search <words...>
  opendeezer play <link>
  opendeezer download [options] <link>

Links can name a track, album or playlist. Run opendeezer download -h for file options.
`

type mediaCommand struct {
	name, query, folder string
	link                deezer.Link
	options             deezer.DownloadOptions
	nullPaths           bool
}

func parseMedia(ctx context.Context, args []string, help io.Writer) (mediaCommand, error) {
	cmd := mediaCommand{name: args[0]}
	fs := flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // Never echo a pasted URL, token or invalid flag.
	var quality string
	var replace bool
	if cmd.name == "download" {
		fs.StringVar(&quality, "quality", "saved", "saved, 128, 320 or flac")
		fs.StringVar(&cmd.folder, "folder", config.LoadDownloadDir(), "destination directory")
		fs.StringVar(&cmd.options.Pattern, "pattern", "", "relative layout using {artist}, {album}, {number} and {title}")
		fs.BoolVar(&cmd.options.FetchMetadata, "metadata", false, "fetch extra recording details")
		fs.BoolVar(&cmd.options.IncludeLyrics, "lyrics", false, "embed available lyrics")
		fs.BoolVar(&cmd.nullPaths, "0", false, "write exact file paths separated by NUL for scripts")
		fs.BoolVar(&replace, "replace", false, "replace existing files")
	}
	args = args[1:]
	// A pasted link can precede the download options.
	if cmd.name == "download" && len(args) > 1 && !strings.HasPrefix(args[0], "-") {
		args = append(append([]string{}, args[1:]...), args[0])
	}
	if err := fs.Parse(args); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			return cmd, errors.New("invalid option. Run opendeezer " + cmd.name + " -h")
		}
		fmt.Fprint(help, mediaUsage)
		fs.SetOutput(help)
		fs.PrintDefaults()
		return cmd, flag.ErrHelp
	}
	if cmd.name == "search" {
		cmd.query = strings.TrimSpace(strings.Join(fs.Args(), " "))
		if cmd.query == "" {
			return cmd, errors.New("enter search words")
		}
		return cmd, nil
	}
	if fs.NArg() != 1 {
		return cmd, errors.New("supply one Deezer track, album or playlist link")
	}
	if cmd.name == "download" {
		cmd.options.SkipExisting = !replace
		var ok bool
		cmd.folder, ok = config.ResolveDownloadDir(cmd.folder)
		if !ok {
			return cmd, errors.New("choose a local folder")
		}
		if quality != "saved" {
			q, found := map[string]int{"128": deezer.QualityNormal, "320": deezer.QualityHigh, "flac": deezer.QualityLossless}[strings.ToLower(quality)]
			if !found {
				return cmd, errors.New("quality must be saved, 128, 320 or flac")
			}
			cmd.options.Quality = &q
		}
	}
	link, err := deezer.ResolveLink(ctx, fs.Arg(0))
	if err != nil || (link.Kind != "track" && link.Kind != "album" && link.Kind != "playlist") {
		return cmd, errors.New("use a Deezer track, album or playlist link")
	}
	cmd.link = link
	return cmd, nil
}

func mediaMain(args []string, out, diag io.Writer) int {
	// Before we own an audio device or partial files, leave Ctrl-C at its
	// normal disposition. Login and short-link resolution can block on I/O.
	ctx := context.Background()
	cmd, err := parseMedia(ctx, args, diag)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(diag, cmd.name+":", err)
		return 2
	}
	config.TightenPermissions()
	c, err := impexLogin() // reads the login once: the system may ask for a password
	switch {
	case errors.Is(err, errLoginUnread):
	case errors.Is(err, deezer.ErrProfileUnavailable):
		err = errors.New("selected Family profile is unavailable")
	case errors.Is(err, errNoLogin), errors.Is(err, deezer.ErrARLExpired):
		err = errors.New("sign in with opendeezer -save-arl first")
	case err != nil:
		err = errors.New("could not sign in with the saved account and profile")
	default:
		if cmd.name != "search" {
			var stop context.CancelFunc
			ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
			defer stop()
			context.AfterFunc(ctx, stop) // A second interrupt can force exit during cleanup.
		}
		c.SetQuality(ui.LoadQuality())
		err = cmd.run(ctx, c, out, diag)
	}
	if ctx.Err() != nil {
		return 130
	}
	if err != nil {
		fmt.Fprintln(diag, cmd.name+":", err)
		return 1
	}
	return 0
}

func (cmd mediaCommand) run(ctx context.Context, c *deezer.Client, out, diag io.Writer) error {
	switch cmd.name {
	case "search":
		results, err := c.Search(cmd.query)
		if err != nil {
			return errors.New("search failed")
		}
		return writeResults(out, results)
	case "download":
		q := c.Downloads()
		defer q.Close()
		id, err := q.Enqueue(ctx, cmd.link.Kind, cmd.link.ID, cmd.folder, cmd.options)
		if errors.Is(err, deezer.ErrPremiumRequired) {
			return deezer.ErrPremiumRequired
		}
		if err != nil {
			return errors.New("could not queue download. Check the folder and naming pattern")
		}
		return waitDownload(q, id, cmd.nullPaths, out, diag)
	case "play":
		tracks := []deezer.Track{{ID: cmd.link.ID}}
		if cmd.link.Kind != "track" {
			var err error
			tracks, err = c.LibraryReader().CollectionTracks(ctx, cmd.link.Kind, cmd.link.ID)
			if err != nil || len(tracks) == 0 {
				return errors.New("could not read a complete, nonempty track list")
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := audio.NewPlayer()
		if err != nil {
			return errors.New("could not open the audio device")
		}
		defer p.Close()
		reader := c.LibraryReader()
		return playTracks(ctx, tracks, func(id string) (*deezer.StreamPlan, error) {
			return reader.CollectionStream(ctx, id)
		}, p, diag)
	}
	return errors.New("unknown command")
}

// Keep catalog text on one line and escape terminal control sequences.
func cleanCell(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

func writeResults(out io.Writer, results *deezer.SearchResults) error {
	row := func(kind, id, title, credit string) error {
		uri := "deezer:" + kind + ":" + id
		if link, err := deezer.ParseLink(uri); err != nil || link.ID != id {
			return nil
		}
		_, err := fmt.Fprintf(out, "%s\t%s\t%s\n", uri, cleanCell(title), cleanCell(credit))
		return err
	}
	for _, t := range results.Tracks {
		if err := row("track", t.ID, t.Name, t.ArtistLine()); err != nil {
			return err
		}
	}
	for _, a := range results.Albums {
		if err := row("album", a.ID, a.Name, deezer.Track{Artists: a.Artists}.ArtistLine()); err != nil {
			return err
		}
	}
	for _, p := range results.Playlists {
		if err := row("playlist", p.ID, p.Name, p.Owner); err != nil {
			return err
		}
	}
	for _, a := range results.Artists {
		if err := row("artist", a.ID, a.Name, ""); err != nil {
			return err
		}
	}
	return nil
}

type downloadView interface {
	Snapshot() ([]deezer.DownloadJob, <-chan struct{})
}

// The queue owns cancellation and temporary file cleanup. Wait for its final
// state even on interrupt. A batch can leave usable files after a failure.
func waitDownload(q downloadView, id uint64, exact bool, out, diag io.Writer) error {
	last := 0
	for {
		jobs, changed := q.Snapshot()
		var j *deezer.DownloadJob
		for i := range jobs {
			if jobs[i].ID == id {
				j = &jobs[i]
				break
			}
		}
		if j == nil {
			return errors.New("download session ended")
		}
		finished := 0
		for _, r := range j.Rows {
			if r.State == "completed" || r.State == "failed" {
				finished++
			}
		}
		if finished != last {
			fmt.Fprintf(diag, "%d/%d\n", finished, len(j.Rows))
			last = finished
		}
		if j.State == "queued" || j.State == "running" {
			if changed == nil {
				return errors.New("download session ended")
			}
			<-changed
			continue
		}
		saved := 0
		for _, r := range j.Rows {
			if r.State == "completed" && r.Path != "" {
				path := cleanCell(r.Path) + "\n"
				if exact {
					path = r.Path + "\x00"
				}
				if _, err := io.WriteString(out, path); err != nil {
					return err
				}
				saved++
			}
		}
		if j.State == "completed" && j.Err == nil && saved > 0 && saved == len(j.Rows) {
			return nil
		}
		if saved == 0 && errors.Is(j.Err, deezer.ErrPremiumRequired) {
			return deezer.ErrPremiumRequired
		}
		if saved == 0 && errors.Is(j.Err, deezer.ErrPreviewOnly) {
			return deezer.ErrPreviewOnly
		}
		return fmt.Errorf("download incomplete (%d files available). Check the destination and track availability", saved)
	}
}

type foregroundPlayer interface {
	State() audio.State
	OutputLatency() time.Duration
	SetOnFinish(func(audio.Finish))
	Play(*deezer.StreamPlan, int64) error
}

func playTracks(ctx context.Context, tracks []deezer.Track, prepare func(string) (*deezer.StreamPlan, error), p foregroundPlayer, diag io.Writer) error {
	// Device loss can put the player in Errored without a finish callback.
	check := time.NewTicker(200 * time.Millisecond)
	defer check.Stop()
	var skipped, interrupted int
	played := false
	defer p.SetOnFinish(nil)
	for i, t := range tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		plan, err := prepare(t.ID)
		if err := ctx.Err(); err != nil {
			return err
		}
		if deezer.IsUnavailable(err) {
			skipped++
			fmt.Fprintf(diag, "Skipping unavailable track %d\n", i+1)
			if skipped > 20 {
				return errors.New("too many unavailable tracks in a row")
			}
			continue
		}
		if err != nil || plan == nil {
			return fmt.Errorf("cannot prepare track %d", i+1)
		}
		skipped = 0
		// A short track can finish before Play returns. A late callback must
		// never wake the next track or block the audio manager.
		done := make(chan audio.Finish, 1)
		p.SetOnFinish(func(f audio.Finish) {
			select {
			case done <- f:
			default:
			}
		})
		if plan.Preview {
			fmt.Fprintln(diag, "Preview only")
		}
		fmt.Fprintf(diag, "%d/%d %s\n", i+1, len(tracks), cleanCell("deezer:track:"+t.ID+" "+t.Name))
		if err := p.Play(plan, t.DurationMS); err != nil {
			return fmt.Errorf("could not start track %d", i+1)
		}
		f, err := waitFinish(ctx, p, done, check.C)
		if err != nil {
			return err
		}
		if f.Failed() {
			return fmt.Errorf("playback stopped during track %d", i+1)
		}
		played = true
		if f.Err != "" {
			interrupted++
			fmt.Fprintf(diag, "Track %d ended early\n", i+1)
		}
	}
	if !played {
		return errors.New("no playable tracks")
	}
	// Finish signals that the decoder's buffer drained. The device may
	// still have its last frames queued when Close tears it down.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(p.OutputLatency()):
	}
	if interrupted > 0 {
		return fmt.Errorf("tracks cut short: %d", interrupted)
	}
	return nil
}

func waitFinish(ctx context.Context, p foregroundPlayer, done <-chan audio.Finish, tick <-chan time.Time) (audio.Finish, error) {
	for {
		select {
		case <-ctx.Done():
			return audio.Finish{}, ctx.Err()
		case f := <-done:
			return f, nil
		case <-tick:
			if p.State() == audio.Errored {
				return audio.Finish{}, errors.New("audio output failed")
			}
		}
	}
}
