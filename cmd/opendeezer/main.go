// Command opendeezer is a terminal Deezer client: log in with your ARL, browse
// liked songs / playlists / search, and stream — decrypt + decode + play all
// locally. Your ARL never leaves your machine except in requests to Deezer.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/ui"
	version_ "github.com/Cycl0o0/OpenDeezer/v4/internal/version"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

// version defaults to the release number in internal/version and can be
// overridden at build time via -ldflags "-X main.version=...".
var version = version_.Number

func main() {
	saveARL := flag.String("save-arl", "", "save this ARL for the next launches and exit")
	showVer := flag.Bool("version", false, "print version and exit")
	exportPl := flag.String("export-playlist", "", "export the playlist with this id and exit (see -format, -o)")
	format := flag.String("format", "csv", "export format for -export-playlist and -export-likes: csv, m3u or json")
	outPath := flag.String("o", "", "output file for -export-playlist and -export-likes (default: stdout)")
	importPl := flag.String("import-playlist", "", "import this playlist file (CSV, M3U, JSON, or plain text) and exit")
	plTitle := flag.String("playlist-title", "", "title for the playlist created by -import-playlist (default: the file name)")
	privateListening := flag.Bool("private-listening", false, "pause ListenBrainz, Last.fm and Discord for this player session")
	lastfmCmd := flag.String("lastfm", "", "optional Last.fm scrobbling: login, logout or status, then exit")
	config.TailnetFlags(flag.CommandLine)
	exportLikes := flag.Bool("export-likes", false, "export liked songs and exit (see -format, -o)")
	backupPath := flag.String("backup", "", "write liked songs and playlists to this file and exit")
	restorePath := flag.String("restore", "", "restore a library file written by -backup and exit")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, mediaUsage+"Terminal options:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	switch flag.Arg(0) {
	case "download", "search", "play":
		if flag.NFlag() != 0 {
			fmt.Fprintln(os.Stderr, "put the command first, followed by its options")
			os.Exit(2)
		}
		os.Exit(mediaMain(flag.Args(), os.Stdout, os.Stderr))
	}

	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "usage: opendeezer [link]")
		os.Exit(2)
	}

	if *showVer {
		fmt.Println("opendeezer", version)
		return
	}

	config.TightenPermissions()

	if *saveARL != "" {
		if err := config.SaveARL(*saveARL); err != nil {
			fmt.Fprintln(os.Stderr, "save-arl:", err)
			os.Exit(1)
		}
		fmt.Println("ARL saved.")
		return
	}

	if *lastfmCmd != "" {
		if err := runLastfm(*lastfmCmd, os.Stdin, os.Stdout, nil); err != nil {
			fmt.Fprintln(os.Stderr, "lastfm:", err)
			os.Exit(1)
		}
		return
	}

	if countImpexActions(*exportPl, *importPl, *backupPath, *restorePath, *exportLikes) > 1 {
		fmt.Fprintln(os.Stderr, "usage: opendeezer [link]")
		os.Exit(2)
	}

	if *exportPl != "" {
		if err := runExportPlaylist(*exportPl, *format, *outPath); err != nil {
			fmt.Fprintln(os.Stderr, "export-playlist:", err)
			os.Exit(1)
		}
		return
	}

	if *importPl != "" {
		if err := runImportPlaylist(*importPl, *plTitle); err != nil {
			fmt.Fprintln(os.Stderr, "import-playlist:", err)
			os.Exit(1)
		}
		return
	}

	if *exportLikes {
		if err := runExportLikes(*format, *outPath); err != nil {
			fmt.Fprintln(os.Stderr, "export-likes:", err)
			os.Exit(1)
		}
		return
	}

	if *backupPath != "" {
		if err := runBackup(*backupPath); err != nil {
			fmt.Fprintln(os.Stderr, "backup:", err)
			os.Exit(1)
		}
		return
	}

	if *restorePath != "" {
		if err := runRestore(*restorePath); err != nil {
			fmt.Fprintln(os.Stderr, "restore:", err)
			os.Exit(1)
		}
		return
	}

	// File logging (level via $OPENDEEZER_LOG); never writes to stdout, so the
	// TUI is unaffected. Best-effort: discards on failure. The log file is held
	// open for the process lifetime and released by the OS on exit (some paths
	// below call os.Exit, which would skip a deferred Close anyway).
	if dir, err := config.Dir(); err == nil {
		_, _ = odlog.OpenFile(dir)
	}
	odlog.Info("opendeezer %s starting", version)

	arl, refused := config.FindARL()
	if arl == "" && !term.IsTerminal(os.Stdin.Fd()) { // nobody can type one
		fmt.Fprintln(os.Stderr, "No ARL found. Set $DEEZER_ARL or run:")
		fmt.Fprintln(os.Stderr, "  opendeezer -save-arl <your-arl>")
		fmt.Fprintln(os.Stderr, "\nYour ARL is the 'arl' cookie from an authenticated deezer.com session.")
		fmt.Fprintln(os.Stderr, "\nIf you have logged in before, the system's keychain or keyring may be locked, as it")
		fmt.Fprintln(os.Stderr, "can be over SSH. Unlock it (on macOS: security unlock-keychain) and start again.")
		os.Exit(1)
	}

	player, err := audio.NewPlayer()
	if err != nil {
		fmt.Fprintln(os.Stderr, "audio:", err)
		os.Exit(1)
	}

	// Optional on-disk raw-stream cache (media.json: mediaCacheMB > 0 enables).
	// Best-effort: a cache that fails to open just means uncached streaming.
	// EnsureMedia writes a default media.json on first launch so it's editable.
	var cache *mediacache.Cache
	if mb := config.EnsureMedia().MediaCacheMB; mb > 0 {
		if dir, derr := config.Dir(); derr == nil {
			if c, cerr := mediacache.New(filepath.Join(dir, "mediacache"), int64(mb)<<20); cerr == nil {
				player.SetStreamCache(c)
				cache = c
			} else {
				odlog.Warn("mediacache: %v (continuing without cache)", cerr)
			}
		} else {
			odlog.Warn("mediacache: no config dir: %v (continuing without cache)", derr)
		}
	}

	// Set the UI language before building the model (some strings, e.g. the
	// search placeholder, are captured at construction). The persisted language
	// wins; an empty setting means auto-detect from the locale environment.
	if lang := config.LoadLanguage(); lang != "" {
		i18n.SetLocale(lang)
	} else {
		i18n.SetLocale(i18n.DetectLocale())
	}

	ui.Version = version
	client := deezer.New(arl)
	if err := client.SetProfileID(config.LoadProfileID()); err != nil {
		odlog.Warn("profile: %v", err)
	}
	client.SetQuality(ui.LoadQuality()) // apply persisted quality preference
	tc, err := config.LoadTailnet(flag.CommandLine)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Tailscale:", err)
		os.Exit(2)
	}
	model := ui.NewWithPrivacy(client, player, *privateListening)
	if flag.NArg() == 1 {
		model.SetOpenLink(flag.Arg(0))
	}
	if arl == "" {
		why := ""
		if refused {
			why = i18n.T("Your saved login could not be read: the system's keychain or keyring may be locked.")
		}
		model.AskLogin(why)
	}
	// The same cache the player streams through: tracks that are complete in it
	// play with no network, including when the login below finds none.
	model.SetMediaCache(cache)

	// Mouse cell-motion: wheel scrolling, click-to-select/activate and
	// progress-bar seeking (see internal/ui/mouse.go).
	p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	model.StartMedia(p.Send) // OS media controls (MPRIS on Linux)
	if err := model.StartControl(p.Send); err != nil {
		odlog.Warn("control api: %v", err) // non-fatal: TUI still runs
	}
	if err := model.ConfigureTailnet(tc); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

var (
	errLoginUnread = errors.New("your saved login could not be read: the system's keychain or keyring may be locked. Unlock it or set $DEEZER_ARL")
	errNoLogin     = errors.New("not logged in — set $DEEZER_ARL or run: opendeezer -save-arl <your-arl>")
)

// impexLogin logs in with the saved ARL and Family profile, with clear errors when
// there is no (working) ARL. A profile that can't be entered is
// deezer.ErrProfileUnavailable; the client is then logged in as the account's
// default profile, which will do for reading but not for changing a library.
func impexLogin() (*deezer.Client, error) {
	arl, refused := config.FindARL()
	if refused {
		return nil, errLoginUnread
	}
	if arl == "" {
		return nil, errNoLogin
	}
	client := deezer.New(arl)
	if err := client.SetProfileID(config.LoadProfileID()); err != nil {
		return nil, errors.New("invalid saved Family profile")
	}
	if err := client.Login(); err != nil {
		if errors.Is(err, deezer.ErrProfileUnavailable) {
			return client, err
		}
		if errors.Is(err, deezer.ErrARLExpired) {
			return nil, fmt.Errorf("%w. Run opendeezer -save-arl to sign in again", deezer.ErrARLExpired)
		}
		return nil, fmt.Errorf("login: %w", err)
	}
	return client, nil
}

// runExportPlaylist implements -export-playlist: fetch the playlist and write
// it as CSV (Exportify style), extended M3U or JSON to -o (default stdout).
func runExportPlaylist(id, format, outPath string) error {
	var export func(io.Writer, string, []deezer.Track) error
	switch format {
	case "csv":
		export = impex.ExportCSV
	case "m3u":
		export = impex.ExportM3U
	case "json":
		export = impex.ExportJSON
	default:
		return fmt.Errorf("unknown -format %q (want csv, m3u or json)", format)
	}

	client, err := impexLogin()
	if err != nil && !errors.Is(err, deezer.ErrProfileUnavailable) {
		return err
	}
	tracks, err := client.PlaylistTracksStrict(id)
	if err != nil {
		return fmt.Errorf("fetch playlist %s: %w", id, err)
	}
	// The tracks endpoint doesn't return the title; look it up in the user's
	// own playlists (the common case) and fall back to a generic name.
	name := "Playlist " + id
	if ps, perr := client.Playlists(); perr == nil {
		for _, p := range ps {
			if p.ID == id {
				name = p.Name
				break
			}
		}
	}

	if outPath == "" {
		return export(os.Stdout, name, tracks)
	}

	if err := writeFileAtomic(outPath, func(w io.Writer) error { return export(w, name, tracks) }); err != nil {
		return err
	}
	fmt.Printf("Exported %d tracks of %q to %s\n", len(tracks), name, outPath)
	return nil
}

// writeFileAtomic writes path through a temporary file next to it and renames
// that over path only when write and Close both succeeded, so a failed export
// leaves the previous file alone. To whoever reads the file it behaves like
// writing in place: a symlink is followed and its target replaced, an existing
// file keeps its permissions, and a new one gets the usual ones (0666 less the
// umask), where os.CreateTemp would leave it readable by its owner only.
func writeFileAtomic(path string, write func(io.Writer) error) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	var f *os.File
	var err error
	for i := 0; i < 100; i++ {
		tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".opendeezer-%d-%d", os.Getpid(), time.Now().UnixNano()))
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if info, serr := os.Stat(path); serr == nil && info.Mode().IsRegular() {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = write(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// runImportPlaylist implements -import-playlist: parse the file, resolve every
// row against Deezer (ISRC first, then fuzzy artist+title) with per-row
// progress, create the playlist, and summarize what didn't match.
func runImportPlaylist(path, title string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	name, rows, err := impex.ParsePlaylist(f)
	_ = f.Close() // read-only file; a Close error here is not actionable
	if err != nil {
		return err
	}
	if title == "" {
		title = strings.TrimSpace(name)
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	client, err := impexLogin()
	if errors.Is(err, deezer.ErrProfileUnavailable) {
		return fmt.Errorf("nothing imported, the playlist would go to the account's default profile: %w", err)
	}
	if err != nil {
		return err
	}

	fmt.Printf("Importing %d rows into %q…\n", len(rows), title)
	progress := func(i, total int, matched bool) {
		mark := "✓"
		if !matched {
			mark = "✗"
		}
		r := rows[i-1]
		label := r.Title
		if r.Artist != "" {
			label = r.Artist + " - " + r.Title
		}
		fmt.Printf("  [%d/%d] %s %s\n", i, total, mark, label)
	}
	res, err := impex.ImportPlaylist(context.Background(), impex.NewClientResolver(client), client, title, rows, progress)

	// Summary (also on failure: the partial result names what went wrong).
	if res != nil {
		fmt.Printf("\nMatched %d/%d rows.\n", len(res.Matched), len(rows))
		if len(res.Unmatched) > 0 {
			fmt.Println("Unmatched:")
			for _, r := range res.Unmatched {
				label := r.Title
				if r.Artist != "" {
					label = r.Artist + " - " + r.Title
				}
				fmt.Println("  - " + label)
			}
		}
	}
	if err != nil {
		return err
	}
	fmt.Printf("Created playlist %q (id %s) with %d tracks.\n", title, res.PlaylistID, len(res.Matched))
	return nil
}

// countImpexActions reports how many library file actions were requested.
// More than one is a usage error: they do not run together.
func countImpexActions(exportPl, importPl, backup, restore string, likes bool) int {
	n := 0
	if exportPl != "" {
		n++
	}
	if importPl != "" {
		n++
	}
	if backup != "" {
		n++
	}
	if restore != "" {
		n++
	}
	if likes {
		n++
	}
	return n
}

// cliImpex turns a stable code into one sentence. A gateway message is not
// one of those codes, so it is not printed.
func cliImpex(err error) error {
	if err == nil {
		return nil
	}
	switch impex.CodeOf(err) {
	case "bad_file":
		return errors.New("That file could not be read.")
	case "bad_format":
		return errors.New("That format is not csv, m3u, or json.")
	case "no_match":
		return errors.New("Nothing matched.")
	case "not_ready":
		return errors.New("Not logged in.")
	case "profile":
		return errors.New("The account changed. Nothing more was written.")
	case "canceled":
		return errors.New("Canceled.")
	default:
		return errors.New("That could not be written.")
	}
}

func listenerKey(c *deezer.Client) string {
	return session.OwnerOf(c).Key()
}

// runExportLikes implements -export-likes. The format is checked before login
// and before the list is fetched. A file is replaced only after a complete write.
// With no -o the document is stdout, and the count goes to stderr so a redirect
// stays a csv, m3u, or json file.
func runExportLikes(format, outPath string) error {
	if _, err := impex.Exporter(format); err != nil {
		return cliImpex(err)
	}
	client, err := impexLogin()
	if err != nil {
		return err
	}
	token := listenerKey(client)
	load := client.FavoritesStrict
	current := func() string { return listenerKey(client) }
	if outPath == "" {
		n, err := impex.WriteLikes(os.Stdout, format, "", token, load, current)
		if err != nil {
			return cliImpex(err)
		}
		fmt.Fprintf(os.Stderr, "Exported %d liked songs.\n", n)
		return nil
	}
	n, err := impex.PublishLikes(outPath, format, "", token, load, current)
	if err != nil {
		return cliImpex(err)
	}
	fmt.Printf("Exported %d liked songs to %s\n", n, outPath)
	return nil
}

// runBackup implements -backup. A failed page does not replace the file.
func runBackup(path string) error {
	if strings.TrimSpace(path) == "" {
		return cliImpex(&impex.Error{Code: "bad_file"})
	}
	client, err := impexLogin()
	if err != nil {
		return err
	}
	b, err := impex.PublishBackup(path, listenerKey(client), func() (impex.Backup, error) {
		return impex.CollectBackup(client)
	}, func() string { return listenerKey(client) })
	if err != nil {
		return cliImpex(err)
	}
	fmt.Printf("Backed up %d liked songs and %d playlists to %s\n", len(b.Likes), len(b.Playlists), path)
	return nil
}

// runRestore implements -restore. The flag is the confirmation: it prints the
// plan, then writes. A later run starts over. It does not search.
func runRestore(path string) error {
	plan, err := impex.OpenRestore(path)
	if err != nil {
		return cliImpex(err)
	}
	fmt.Printf("Liked songs: %d. Playlists: %d. Lines with no track id: %d.\n", len(plan.Likes), len(plan.Playlists), len(plan.Unmatched))
	client, err := impexLogin()
	if err != nil {
		return err
	}
	token := listenerKey(client)
	if token == "" || listenerKey(client) != token {
		if token == "" {
			return cliImpex(&impex.Error{Code: "not_ready"})
		}
		return cliImpex(&impex.Error{Code: "profile"})
	}
	if _, _, err := impex.CommitRestore(client, plan, 0, 0); err != nil {
		return cliImpex(err)
	}
	fmt.Printf("Restored %d liked songs and %d playlists.\n", len(plan.Likes), len(plan.Playlists))
	return nil
}
