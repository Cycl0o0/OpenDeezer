# OpenDeezer (GNOME)

Native GNOME front-end for OpenDeezer — a GTK4 + libadwaita desktop client with a
Deezer-purple accent. The whole engine (login, browse, Blowfish decrypt, MP3
decode, ALSA playback) is the Go core compiled to a C static archive
(`lib/libdeezercore.a`) and linked in-process; this directory is UI only.

## File downloads

Choose **Download** on a song, album or playlist. The folder and quality apply
to this job. Use artist and album folders for numbered songs, fetch extra tags
or embed available lyrics. Existing files keep their quality and tags unless
you turn on replacement. Keeping existing files needs hard-link support.

Open **Downloads** from the main menu. Select a job to see individual transfers
or show finished files in Files. Closing the window keeps the queue going.
Cancel leaves completed files in place. Retry uses the original order and
settings and skips completed rows. Removing a job clears its history only.
File downloads stay separate from the offline cache.

## Playlist settings

Use **New Playlist** in the sidebar or the Add to Playlist picker. New playlists
start private. Open the actions menu on a playlist you own in Library or the
sidebar and choose **Edit Playlist…** to change its name, description or
visibility. **Reload** replaces your draft with the latest settings.

In an editable playlist, open a song’s **⋮** menu and choose **Move song…**.
Select its new position in the numbered preview, then choose **Save**.
This changes the playlist and leaves Up Next alone. The preview requires
2–40 distinct songs. With repeats, the service may move the wrong copy.
Reopen the playlist to check its order if the save is uncertain.

In **Up Next**, choose **Save queue…** to copy the music queue in its current
order, including earlier tracks. On an album page, choose **Add album to
playlist…** to add the entire release. Albums and individual tracks can go to
a new playlist or one you can edit.

**Keep repeats** preserves every occurrence in order. Cancel to leave the
playlist alone. If creation succeeds but the tracks are unconfirmed, check
the new playlist before adding them again.

## Look & layout

- **AdwNavigationSplitView:** a `navigation-sidebar` listing **Liked Songs** and
  your **playlists**, beside a `GtkColumnView` track table (Title · Artist ·
  Album · Time).
- **Now-playing bar** pinned to the bottom: cover art, title/artist,
  prev/play-pause/next, a seek scrubber, position/duration, and a volume slider.
- **Adaptive:** as the window narrows, the now-playing bar stacks into two, then
  three rows and the sidebar folds into its own page (back button in the
  header), so the window shrinks to 360 × 294 — see `setup_adaptive_layout`.
- **Pages:** albums, playlists, artists, radios and podcast shows open on top of the
  sidebar's section (`AdwNavigationView`), each with its title and Back in the header
  bar; Alt+Left, Escape, the mouse's Back button and a swipe work too. A list keeps its
  own rows, and only becomes the play queue when a track is started from it.
- **Search** (Ctrl+F, or the button in the header) is a page as well, so the results are
  still there when you come back.
- **Resume:** Home offers the queue and position you left off at. It is saved per
  account and Family profile, and never starts by itself.
- **Family profiles:** *Switch profile…* in the menu lists the plan's members.
- **Cached tracks:** Settings → Downloads lists, removes and clears what plays offline.
- **Saved lists:** *Save offline…* in the header of an album, a playlist or Liked Songs
  asks before it downloads. *Offline collections* in the menu plays, refreshes and
  removes them.
- **Theme:** follows the system's light, dark and high-contrast settings. The
  accent is Deezer purple, in one tone per scheme so that text keeps a contrast
  of 4.5:1, set through a `GtkCssProvider` (libadwaita 1.6 accent variables with
  a pre-1.6 named-color fallback).
- **About** (menu button, top-left) credits **Cycl0o0**, AGPL-3.0.

All blocking engine calls (login, browse, play, cover fetch) run on `GTask`
worker threads; cheap player state is polled from a 300 ms `g_timeout` that also
drives the scrubber and auto-advances when a track ends.

## Keyboard

| Keys | |
|---|---|
| Space | play / pause |
| Ctrl+Left, Ctrl+Right | previous, next |
| Shift+Left, Shift+Right | 10 seconds back, forward |
| Ctrl+Up, Ctrl+Down, Ctrl+M | volume, mute |
| Ctrl+Shift+L, Ctrl+L | like, lyrics |
| Alt+Left, Escape | back |
| Ctrl+F, Ctrl+comma, F10 | search, settings, menu |
| Ctrl+?, Ctrl+W, Ctrl+Q | list of the keys, close, quit |
| Alt+Up, Alt+Down, Delete, Return | move, remove or play the chosen song in Up Next |

A text field or a focused button keeps the keys it needs, Space first of all.
In the sidebar the arrows open the sections and Tab goes on to the page. Flow is a
dialog, not a page, so it waits for Return. The keys are one table in `src/main.c` (`KEYS`),
which the shortcuts window is built from.

## Build & run

```sh
cd gui/gnome
chmod +x build.sh        # first time only
./build.sh               # builds the Go archive, then meson + ninja
./opendeezer-gnome
```

`build.sh` always rebuilds `lib/libdeezercore.a` from `../../corelib` first, so
the app and the engine never drift.

### Dependencies (Debian/Ubuntu)

```sh
sudo apt install \
  golang gcc pkg-config meson ninja-build \
  libgtk-4-dev libadwaita-1-dev libjson-glib-dev libasound2-dev \
  libwebkitgtk-6.0-dev
```

`libasound2-dev` is required at build/link time (the engine's `oto/v3` audio
backend hard-links ALSA via `#cgo pkg-config: alsa`); at runtime the host needs
`libasound.so.2`. The Go core uses pure-Go crypto/HTTP, so **no** libssl/libcurl
is needed.

`libwebkitgtk-6.0-dev` provides the GTK4 WebKit port (`webkitgtk-6.0`) used by the
embedded **Log in with Deezer** webview; it also pulls in `libsoup-3.0-dev`,
whose `SoupCookie` API reads the `arl` cookie back out of the WebView.

### ARL / login

On first launch (no stored ARL) the app opens a **Log in to Deezer** window with
a **Log in with Deezer** button that embeds the real Deezer web login
(WebKitGTK). After you sign in, the `arl` cookie is captured automatically, used
to start the session, and saved in the keyring (Secret Service) so the next
launch auto-logs-in — no manual ARL needed. A manual-ARL paste box stays on the
same screen as a fallback. The ARL is still read from `$DEEZER_ARL` first at startup.
Without a keyring it is saved in `~/.config/opendeezer/arl.txt`; a login in that file
moves into the keyring at the next start.

The login page runs inside WebKitGTK's bubblewrap sandbox when the system allows
it. Where unprivileged user namespaces are restricted (Ubuntu 24.04+ through
AppArmor, some containers), bwrap can't start and WebKit would abort the app, so
the client checks for this at startup and then shows the login page without the
sandbox, logging a one-line `WebKit sandbox unavailable` message. Setting
`WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS` yourself skips that check.

## Files

```
src/main.c   the whole app (DzTrack model, sidebar, column view, player bar,
             async browse/play/cover, polling, About, theme)
meson.build  links lib/libdeezercore.a + -lasound -lpthread -ldl -lm
build.sh     builds the Go archive, then configures + compiles with meson
data/        .desktop entry
lib/         generated libdeezercore.{a,h} (git-ignored, produced by build.sh)
```

The C API is defined in `../../corelib/deezercore.go`
(`go build -buildmode=c-archive`).
