# OpenDeezer

**An open-source reimplementation of Deezer.** Log in once. The GUIs sign you in
with an embedded Deezer web view, so there's no ARL to go hunting for. Then
browse your liked songs, playlists, charts, artists, and search. Every track
plays **locally**: it's streamed in, Blowfish-decrypted, decoded, and played
from memory (MP3, or FLAC on HiFi). Your ARL stays on your machine and only goes
to Deezer in the requests OpenDeezer makes for you.

One Go engine handles the whole streaming path (login, decrypt, decode,
playback). Eight native front-ends sit on top of it. By **Cycl0o0**.

## Clients

| Client | Stack | Builds |
|--------|-------|--------|
| **Terminal (TUI)** | Go · Bubble Tea | linux · macOS · windows (amd64/arm64) |
| **macOS** | SwiftUI · Liquid Glass (macOS 26) | universal (Apple Silicon + Intel) `gui/macos` |
| **Linux (unified)** | auto-picks GTK4 or Qt6 by desktop | x86_64 · aarch64 `gui/linux` |
| **GNOME** | GTK4 · libadwaita | x86_64 · aarch64 `gui/gnome` |
| **KDE** | Qt6 Widgets · Breeze | x86_64 · aarch64 `gui/kde` |
| **Windows** | WinUI 3 · C# / .NET 8 · Fluent | x64 `gui/windows` |
| **Android** | Kotlin · Jetpack Compose (phone + **Android TV** D-pad flavor) | arm64/arm/x86_64 (gomobile AAR) `gui/android` |
| **iOS** | SwiftUI · Liquid Glass (iOS 26) | iPhone · iPad (gomobile xcframework) `gui/ios` |

The **unified Linux** client is a single `opendeezer` command that picks the
native toolkit for your desktop (Qt/Breeze on KDE-family, GTK4/libadwaita
elsewhere), the way LibreOffice does. If you'd rather have one toolkit, the
standalone `gui/gnome` and `gui/kde` binaries are there too.

Prebuilt binaries for everything are on the [Releases](../../releases) page.

## Features

**Browse & discover**
- Liked songs, saved albums, followed artists, your playlists, and full **search** — tracks,
  artists, albums, playlists and podcasts.
- **Charts** — global top tracks, albums, artists and playlists.
- **Explore** — genres, radios and albums picked by Deezer.
- **Artist pages** — top tracks, discography by type and related artists.
- **Album and song details** — date, length, label, track number and credits.
- **Deezer links** — paste one into search to open it, or copy the link of what you selected.
- **Synced lyrics** — karaoke-style, line-by-line, kept in step with the audio
  (the reported position is compensated for your output device's buffered
  latency, so lines no longer lead the sound); plain-text fallback.
- **Deezer Flow** — your personalized, endless track stream, and the named mixes Deezer
  makes for you. Block a song you never want to hear there.
- **My podcasts** in the terminal keeps followed shows and listening positions
  on this device for each Family profile. Choose **Search podcasts**, then
  press **F** on a show to follow or unfollow it. **Latest episodes** fetches
  the recent page of each followed show and puts unplayed episodes first.
  Open a show for the full episode list. Press **Enter** to resume, **P** to
  change a played marker, **←** to go back 15 seconds or **→** to skip 30.
  Unfollowing keeps your episode progress. A completed episode starts over
  when you play it again.
  A long episode streams through a bounded, disk-backed buffer instead of holding the whole
  thing in RAM, and your listening history keeps podcasts out of the music
  top-tracks/artists stats.

Android TV has no Explore, no lyrics and no podcasts in search.

**Library editing**
- **Like / unlike** tracks; **save** albums and **follow** artists and playlists; **add
  to / remove from playlist**, a track, a whole album or the queue at once.
- **Create, edit and delete** playlists, with a description, and private, public or
  collaborative.
- **Export** liked songs, **back up** the library to a file and restore it (not on Android TV).
- **Accurate likes everywhere** — every client seeds your liked-track ids from
  the engine, so the heart on each track shows the real state instead of resetting.

**Playback**
- **Quality tiers** — Normal (MP3 128), High (MP3 320), **HiFi (FLAC lossless)**.
- **Free accounts welcome** — a Deezer Free login streams the **full library at
  128 kbps** (ad-supported, exactly like Deezer's own web player). A paid plan
  unlocks 320/FLAC and downloads. (If a specific track has no full-length source
  for your account, playback falls back to Deezer's 30-second preview, marked as
  such — but that's the exception, not the rule.)
- **Download tracks** — save the current or selected track to disk (decrypted
  MP3/FLAC), on every client. Downloads need a paid Deezer plan; the folder is
  configurable and shared across clients. Whole-album and playlist downloads run
  with bounded concurrency, **resume mid-file over HTTP Range** if a connection
  drops, refresh expired URLs, and verify the final byte count before finishing.
- **Offline playback** — **Download for offline** pulls a track into the
  encrypted on-disk cache; cached tracks then play with **zero network** — no
  token or media round-trip — and a genuine offline miss fails cleanly instead of
  hanging. A **downloaded badge** marks what's saved, on every client.
  Settings in the graphical apps, and **Cached tracks** in the terminal client,
  list cached tracks so you can remove one or clear them all. The streaming
  cache is shared on the computer. Saved lists belong to the selected profile, but
  clearing the cache deletes those of every profile. Each app asks first.
- **Offline collections in the terminal.** Highlight an album, a playlist or
  **Liked Songs** on the home screen and press `O`. Check the required space
  and unavailable songs, then press `y` to download or `n` to decline. Use `c` to
  cancel a transfer. Finished songs stay playable. Open **Offline collections**
  to check progress or play saved songs, including after an offline restart
  with the same account and profile. Press `O` on a saved list to get a new
  estimate and refresh its contents, or `X` to remove it after confirmation.
  Resume, history and the online library require a connection.
- **Up Next** — a real queue editor on every client: see what's queued, jump to a
  track, remove, drag to reorder, **Play next** / **Add to queue** from any track,
  and **Clear**. It surfaces as sheets on macOS/iOS, a dock on KDE, a sidebar on
  GNOME, a flyout on Windows, phone/TV screens on Android, and the TUI queue view.
- **Gapless** transitions, **crossfade**, **ReplayGain** loudness normalization.
- **Playback speed** for podcast episodes, from 0.5× to 2×. The voice keeps its pitch, and
  the app remembers the speed. Music always plays at its own speed.
- **Sleep timer** — pause after 15/30/45/60 min or at the end of the current
  track, with a smooth fade-out (on every client + the web remote).
- **Output-device selection** on Linux and Windows. On macOS, iOS and Android the
  sound follows the system's output.
- **Perceptual volume** taper + anti-click micro-fades on skip/seek for clean,
  natural playback.
- Shuffle, repeat (off/all/one), seek, volume; **Resume** the queue you left
  (songs and position), when you ask for it. Each account and
  Family profile has its own; podcast episodes are not saved.
- Shows the **actual output format** that's playing (e.g. "FLAC · lossless").
- **OS media controls + now-playing** — MPRIS on Linux (GNOME/KDE/TUI media keys
  + overlays), Now Playing + media keys on macOS, SMTC on Windows, and
  lock-screen / MediaSession controls on Android and iOS — now with shuffle,
  repeat and skip (plus lock-screen artwork on Android and a buffering state on
  iOS). Android also has a home-screen widget, a Quick Settings tile and Android Auto.
- **Playback keys** in the desktop apps, on iPad and on iPhone with a keyboard: Space, next
  and previous, 10 seconds back or forward, like and lyrics. The menus, tooltips or the
  shortcuts window of each app name them.

**Cast & remote (OpenDeezer Connect)**
- **Cast between your devices** — hand playback to another OpenDeezer device on
  your LAN and drive it from any client. **Repeat and shuffle work in both
  directions** now, each client mirrors the **host's real** playback modes while
  casting, and you can push your **whole queue** to the host in one go.
- A **"Playing on `<device>`"** chip (with one-click **Play here**) shows where the
  sound is coming from, and remote controllers advance the **instant** a track
  ends — the host emits an explicit "finished" event over SSE, so no polling lag.

**Accounts & UX**
- **One-click login** — sign in via the embedded Deezer web view; the ARL is
  captured automatically (manual ARL entry still available).
- Shows your **account tier** after login; a clear "ARL expired" re-login prompt.
- **Deezer Family profiles** — switch between the members of your plan on every
  client. Switching stops playback and clears the queue; listening history and
  the saved queue stay separate for each profile.
- **Background playback** / close-to-tray in the GUIs.
- **Home screen** — a discovery landing (greeting, quick picks, top tracks, your
  playlists) instead of opening straight to Liked Songs.
- **Update check** — each client checks GitHub on launch and shows a dismissible
  "update available" notice (opt-in "Check for updates" too); never auto-installs.
- **Remote control in Settings** — the control API / phone remote is now
  configurable in-app (enable, LAN, token), not only via env/config file.
- Album art (truecolor half-blocks in the TUI; native everywhere else).
- TUI extras: queue view, lyrics, help screen, themes, vim keys, resume.
- Settings persisted to `~/.config/opendeezer/`; ARL stays local.

## Languages

OpenDeezer is fully localized into seven languages, across every client — the
TUI, the phone web remote, and all the native GUIs:

**English** · **简体中文** (`zh`) · **हिन्दी** (`hi`) · **Español** (`es`) ·
**Français** (`fr`) · **العربية** (`ar`) · **Русский** (`ru`)

The UI follows your **system language** and falls back to English for anything a
language is missing. The GUIs each have a **Language** setting to override it per
app (Arabic switches them to a right-to-left layout). The TUI picks the language
from your `LANG` environment variable, or from its in-app 🌐 **Language** menu.

Adding a new language — or fixing an existing one — is documented in
[`docs/TRANSLATIONS.md`](docs/TRANSLATIONS.md).

## Install

Download a binary from [Releases](../../releases).

**GUIs** — launch one and click **Log in with Deezer**. An embedded web view
opens the Deezer login; once you're in, your session (ARL) is saved for next time in
the Keychain (macOS), the Credential Manager (Windows) or the keyring (Linux). No
token to paste.

**Terminal (TUI)** — build it, start it and paste your ARL when it asks:

```sh
make build          # -> ./opendeezer + ./opendeezer-mcp   (or: go build -o opendeezer ./cmd/opendeezer)
./opendeezer
```

`./opendeezer -save-arl <your-arl>` saves one without starting the app.

The login is kept where the GUIs keep it, so one does for all of them. Where the system
has no secret store, or it cannot be reached, it goes to `arl.txt` in the settings
folder, which only you can read, and moves into the store the next time an app can reach
it. Over SSH the store may be locked: unlock it first (on macOS with
`security unlock-keychain`), or set `DEEZER_ARL`.

Or pass it inline: `DEEZER_ARL=<your-arl> ./opendeezer`. For the GUIs, see each
`gui/<platform>/README.md` for build steps. A Homebrew formula is in
`packaging/homebrew/`. See the [distribution status](packaging/README.md) for
F-Droid, Obtainium, Snap, WinGet, AUR, Scoop, and other provider manifests.

Your ARL is the `arl` cookie from an authenticated `deezer.com` browser session
(the GUI web-login grabs it for you). Treat it like a password — it grants
access to your account.

### Terminal commands

With a saved account, run a command without opening the interactive player.

```sh
./opendeezer search quiet piano
./opendeezer play deezer:track:123
./opendeezer download --quality 320 --folder "$HOME/Music" deezer:album:456
```

Search prints tab-separated links, names and credits. Use the first field for a track, album or playlist with `play` or `download`. Both accept Deezer share links too. Quote URLs containing shell characters. Use `search --` for words starting with a dash.

Playback runs in the foreground, in list order, including repeated tracks. Ctrl+C stops playback or cancels pending downloads. A saved Family profile must be available. The commands open no remote listener.

Downloads use the saved quality and destination unless you override them. Choose `--quality 128`, `320` or `flac` within your plan. Use `--pattern '{artist}/{album}/{number} {title}'` to group files. The engine appends the track ID and extension. Extra metadata and lyrics are opt-in. Existing files keep their tags and quality unless you pass `--replace`. Keeping existing files requires a filesystem that supports hard links.

Progress goes to stderr. Completed and reused paths go to stdout in source order. Use `-0` for exact paths separated by NUL, including names with control characters. A partial batch keeps successful files and exits with an error. Run `opendeezer download -h` for all options.

## Requirements

- A Deezer account. **Free works** — full-library streaming at 128 kbps,
  ad-supported (same as Deezer's web player). A **paid plan** unlocks higher
  quality (Premium for MP3 320, HiFi for FLAC) and **downloads**.
- Building from source: **Go 1.26+**, a C compiler, and a working audio device.
  The audio backend is [malgo](https://github.com/gen2brain/malgo) (miniaudio),
  or [oto](https://github.com/ebitengine/oto) on macOS and iOS. malgo needs **cgo**,
  and so does the engine library inside every native app.
- **Linux**: ALSA dev headers (`libasound2-dev`); plus the toolkit dev packages
  for the GUIs — GTK4/libadwaita/json-glib **and `libwebkitgtk-6.0-dev`** (GNOME
  web-login), and/or Qt6 **and `qt6-webengine-dev`** (KDE web-login).
- **macOS GUI**: macOS 26 (Tahoe) + Xcode 26 for the Liquid Glass APIs (the login
  web view uses the system WebKit framework — no extra dependency).
- **Windows GUI**: Windows 10 1809+/11, the **.NET 8 SDK** + Windows App SDK
  workload, MinGW-w64 (Go cgo builds the engine DLL), and the Edge **WebView2**
  runtime (preinstalled on Windows 11) for the login web view.
- **Android**: Android 7.0+ (API 24). Building needs JDK 17, the Android SDK +
  NDK, and gomobile. Two flavors ship from one codebase — `assembleMobileDebug`
  for phones/tablets and `assembleTvDebug` for **Android TV** (a D-pad-driven,
  10-foot UI on the leanback launcher).
- **iOS**: iPhone or iPad on iOS 17+ (Liquid Glass on iOS 26). Building needs Xcode,
  gomobile and xcodegen (`gui/ios/build.sh`); Liquid Glass falls back to a
  material on iOS < 26. Releases ship an **unsigned** `.ipa` — sideload with
  AltStore/Sideloadly, or set your own Team in Xcode and run.
- TUI album art needs a 256-color or truecolor terminal.

## TUI controls

| Key | Action | | Key | Action |
|-----|--------|-|-----|--------|
| ↑/↓ or j/k | move | | z | toggle shuffle |
| g / G | top / bottom | | r | cycle repeat (off→all→one) |
| enter | open / play | | +/- | volume |
| esc / ⌫ | back | | ←/→ | seek ±10s |
| space | play / pause | | h | quality (Normal→High→HiFi) |
| n / p | next / prev | | R | toggle ReplayGain |
| f | like current track | | x | cycle crossfade |
| / | search | | ctrl+g | toggle gapless |
| l | lyrics (synced) | | d | output device (Linux, Windows) |
| u | queue view | | c | now-playing + art |
| s | stop | | t | cycle theme |
| T | sleep timer | | D | choose download options for a track, album or playlist (paid plans) |
| , | settings and equalizer | | X / del | remove track from your playlist |
| i | about | | S | speed of podcast episodes |
| ? | help | | q | quit |

Home screen entries: Liked Songs · My Playlists · Saved albums · Followed artists ·
Export liked songs · Back up the library · Import a playlist · Restore a backup · Flow ·
For you · Charts · Explore · My podcasts · Search · Stats · Cached tracks · Remote control ·
Web Remote · Switch profile · Settings · Language (and Resume when a saved queue exists).

Press **F** on an album, artist or playlist in search results to save or follow
it. Press **F** in Saved albums, Followed artists or My Playlists to remove a
saved album or stop following an artist or playlist. This leaves the playlist
and its tracks intact. Lowercase **f** still toggles a track like.

Press **a** on a track or album row to choose an editable playlist or make a
new one. In the music queue (**u**), **N** saves a copy of the queue in its
current order. Playback and the queue stay in place. If tracks repeat within
the selection or are already in the destination, **y** keeps every occurrence
and **n** cancels. Check the destination after an uncertain response.

Open an editable playlist from **My Playlists** and clear any local filter.
Press **J** or **K** on a song to preview a move down or up. Use **↑/↓**,
**PgUp/PgDn**, **Home** and **End** to choose its final position, **Enter** to
save or **Esc** to cancel. Playback keeps its current queue. A playlist that
holds the same song twice can't be reordered: the service takes a list of songs
and could drop one of the two. If the save is uncertain, reopen the playlist to
check its order before editing again.

In **My Playlists**, press **N** to create a private playlist or **R** to
edit a playlist you own. **Tab** and **Shift+Tab** move between the title,
description and visibility. Use **←/→** to choose private, public or
collaborative. **Enter** inserts a line break in the description and saves from
the other fields. **Ctrl+S** saves from any field. **Esc** cancels.

If the playlist changed while you were editing, **Ctrl+R** replaces the draft
with the latest settings. After an unconfirmed save, check **My Playlists**
before trying again. When you create a playlist from a track, the client adds
that track only after Deezer confirms creation.

## Use it as a Go library (SDK)

The engine is also a public Go SDK, so you can build your own tools on top of it —
the Deezer API, track decode/download, OpenDeezer Connect, and the remote control.

```sh
go get github.com/Cycl0o0/OpenDeezer/v4
```

```go
import dz "github.com/Cycl0o0/OpenDeezer/v4/sdk/deezer"

client := dz.New(os.Getenv("DEEZER_ARL"))
client.Login()
client.SetQuality(dz.QualityHigh)

plan, _ := client.PrepareStream("3135556")   // resolve + key the stream
f, _ := os.Create("track.mp3")
dz.DownloadTrack(plan, f)                     // fetch CDN, Blowfish-decrypt, write
```

Packages: `sdk/deezer` (API + decode/download), `sdk/connect` (LAN discovery +
drive or host a device — `RemoteClient` out, `Host` in), `sdk/control` (host/drive
the control API + phone web remote), `sdk/player` (in-process playback, cgo).
Runnable examples in [`examples/`](examples); full docs in
[`sdk/README.md`](sdk/README.md).

## Remote control & automation (Control API)

OpenDeezer can expose a small HTTP/JSON API so another OpenDeezer client (remote
control) or an AI agent (MCP) can drive playback. It is **off by default**.

This is engine-hosted, so it works in **every client** — the TUI *and* all native
GUIs (the same `OPENDEEZER_CONTROL` / Discord settings apply). `GET /whoami` lists
the commands a player supports.

Enable it with an env var or a config file:

```sh
export OPENDEEZER_CONTROL=1                 # localhost only (127.0.0.1:7654)
export OPENDEEZER_CONTROL=:7654             # bind all interfaces (LAN remote)
# or: echo 1 > ~/.config/opendeezer/control.txt
```

The main endpoints (reads are `GET`, mutations are `POST`). The
[developer notes](https://opendeezer.cyclooo.fr/developers/#control) list all of them,
with the queue, events, sleep timer, equalizer and pairing, and what each status code
means:

| Method | Path | Action |
|--------|------|--------|
| GET  | `/whoami` | account name + auth mode (unauthenticated) |
| GET  | `/status` | playback snapshot (state, track, position, volume, queue…) |
| GET  | `/playlists`, `/search?q=` | browse |
| GET  | `/library/tracks`, `/library/albums`, `/library/artists`, `/library/playlists` | Read one shelf for the active listener. Direct HTTPS requires the library scope, which the Tailscale player gives if you allow `library`. Each response has a lowercase array named after the shelf. |
| POST | `/playpause` `/next` `/prev` `/stop` `/restart` | transport |
| POST | `/repeat` `/shuffle` | cycle repeat / toggle shuffle |
| POST | `/seek?ms=` `/volume?v=` | position / volume (0..1) |
| POST | `/play/track?id=` `/play/playlist?id=` | play by id (a playlist/album plays through the whole list) |

**Auth.** Credentials are sent via request **headers only**:

- **Account-based (default on LAN).** When bound to a non-loopback address with no
  token, a controller must prove it is logged into the **same Deezer account** by
  sending its own user id in `X-OpenDeezer-Account`. Your own devices connect with
  no token to copy; other accounts are rejected. `/whoami` deliberately does *not*
  reveal the user id (it's the credential), only the account name. This is
  LAN-trust grade — a Deezer user id is only semi-private. Disable with
  `OPENDEEZER_CONTROL_SAMEACCOUNT=0`.
- **Pairing (optional, off by default).** With `OPENDEEZER_CONTROL_REQUIRE_PAIRING=1`
  (or `1` in `~/.config/opendeezer/control-require-pairing.txt`, or `p` on the
  TUI's phone remote screen), the account id alone is refused from other machines. A
  controller sends the 6-digit Connect code to `POST /pair` and
  gets a session, sent in `X-OpenDeezer-Session`. It lasts 12 hours and ends when
  the player restarts. Every app asks for the code when a device requires
  pairing, and the graphical apps have a **Require pairing** switch in Settings.
- **Token (strongest).** Set `OPENDEEZER_CONTROL_TOKEN` (or
  `~/.config/opendeezer/control-token.txt`); send it in `X-OpenDeezer-Token`.
- **None.** Localhost binds with no token are open (loopback only).

Mutations require `POST` and reject requests carrying a browser `Origin` header,
so a web page you happen to visit can't drive your playback. The server also caps
request/response sizes + sets timeouts (slowloris/DoS), and **refuses to start
unauthenticated on a non-loopback address** — a LAN bind always requires
same-account or token auth, failing closed on a misconfiguration.

> **Security note.** A Deezer user id is only *semi-private* (it appears in
> profile URLs), so same-account auth is LAN-trust grade — fine for a home
> network, and still the default. On an untrusted network, require pairing or set
> `OPENDEEZER_CONTROL_TOKEN` for a real secret. OpenDeezer Connect authenticates to *discovered* devices with the
> account id only (never the token), since a discovery reply is unauthenticated.

### Remote control (one client drives another)

Enable the Control API on the target (`OPENDEEZER_CONTROL=:7654`), then on
another OpenDeezer client open **📡 Remote control** from the menu, enter the
target's `host:port`, and connect. Transport keys (space/n/p/s, ←/→ seek, +/-
volume, r/z) drive the remote; the screen shows its live now-playing. Same
Deezer account auto-authenticates (or share a token). If the target requires
pairing on a TUI host, open Web Remote there and press `c` to generate a
Connect code. On desktop and mobile hosts with strict LAN pairing enabled,
open Phone Remote and use the code labeled Connect. Enter that code on the
controller. The phone QR uses its own listener and pairing code. Turning off
Phone Remote closes its port and browser sessions. A paired Connect controller
can keep playing until its own grant expires or is revoked.

### Tailscale HTTPS pilot (terminal)

Hosting is off by default. Choose a neutral machine name before requesting
HTTPS. **Certificate transparency logs publish the full DNS name.** Use a
dedicated name for the browser remote because cookies can reach other HTTPS
services on that name across ports. Reserve the name for at least 12 hours
after the last pairing. Restrict tailnet grants to the intended devices and
TCP player port.

On Linux, sign in to the system daemon, enable MagicDNS and HTTPS, and allow
the player to obtain certificates through the local daemon. The player needs
the kernel TUN interface and permission to bind to it. Disable LAN Connect
and the LAN phone remote first. Loopback control can stay on.

```sh
opendeezer --tailscale=system --tailscale-host=both
```

Open **Web Remote** on the player. Press **y** for a single-use code and
scan the QR with a phone on the same tailnet. Check the displayed HTTPS URL
and enter the code there. The QR contains only the URL ending in `/remote`.
If the terminal is too short or narrow for the entire QR, open the displayed
URL manually or enlarge the window. Press **v** to revoke all grants, **x** to
stop hosting or **g** to retry.
Stopping applies to this run. Remove the host flag or set the saved host
to `off` to prevent startup next time. Use `remote` for browser access only
or `connect` for native access only.

For a terminal controller, use the exact origin shown by the player and
select it in Connect. Press **y** on the player for a fresh pairing code.

```sh
opendeezer --tailscale=system --tailscale-peer=https://desk.example.ts.net:8443
```

The desktop apps are controllers too: under Settings → Remote control, set
**Find devices** to Tailscale and add the player's address. They share
`tailnet.json` with the terminal client. Unless the player allows more, they control
playback only and songs are chosen on the player.

On Android, Android TV and iOS, open Connect and add the player's address there. Saved
players stand next to the devices of the local network. The Tailscale app has to be
connected on the phone or TV, which only controls: it is never a player in the tailnet.

The GNOME and KDE apps can be the player too: there, **Controlled from** has the
same choices as `--tailscale-host`, and **Pair a device** shows the code and the QR.

Manual mode skips LAN scans. Repeat the peer flag for more players. The
controller uses system DNS and HTTPS trust. A controller needs network
access to the tailnet and can run without local daemon API access.

On Linux, `--tailscale-discovery=peers` (in the GNOME and KDE apps, **Search my
Tailscale devices**) also lists the players it finds among your own online devices. It is
off by default. It reads the device list of the system daemon and asks each
device on the configured port (8443), over HTTPS and without any credential,
whether it is a player: at most 32 devices and three seconds per search. Opening
the device list again goes on with the next ones. Shared devices, devices of
other users and subnet routes are never asked. To include tagged devices, name
their tag in `tailnet.json`, such as `"player_tag":"tag:player"`. A device in
the list still needs a pairing code. If the daemon cannot be read, your saved
players stay in the list.

Flags override environment variables, then `tailnet.json` in the configuration
directory. A controller example follows.

```json
{"version":1,"provider":"system","host":"off","discovery":"manual","port":8443,
 "peers":["https://desk.example.ts.net:8443"]}
```

Use `OPENDEEZER_TAILSCALE`, `OPENDEEZER_TAILSCALE_HOST`,
`OPENDEEZER_TAILSCALE_PORT`, `OPENDEEZER_TAILSCALE_DISCOVERY` or
`OPENDEEZER_TAILSCALE_PEERS` (comma-separated). By default only untagged
devices belonging to the player's Tailscale user may attempt pairing.
A nonempty `controllers` list replaces this default with exact stable node
and owner ID pairs, such as `["nABC/123"]`. Tagged players require this list.
Shared and tagged controllers are denied. When the player observes a controller
change owner or lose eligibility, that controller must pair again. Other
eligible controllers keep their grants. On daemon or interface failure,
check the Web Remote screen for the cause before retrying.

Paired devices control what is playing and see the current song, nothing else.
`--tailscale-allow` (`OPENDEEZER_TAILSCALE_ALLOW`, or `"allow":["queue"]` in the file)
gives all of them more:

- `queue`: see and change Up Next, and add songs to it.
- `library`: search, read your library and choose the songs. Another OpenDeezer then
  treats this player like one on your network: it plays its own queue there, in place of
  the player's.
- `history`: see what you played.

In the GNOME and KDE apps these are three switches under **Controlled from**. After a
change every device has to pair again.

### LAN discovery and legacy peers

**OpenDeezer Connect** (GUIs + TUI) auto-discovers devices on the same LAN via
UDP multicast/broadcast. That needs a network that carries multicast/broadcast —
**Tailscale/VPN meshes don't** (they're unicast-only), and some routers filter it
between Wi-Fi and Ethernet. For those, list peers explicitly so they always show
in the picker:

```sh
# one host[:port] per line (port defaults to 7654)
#   ~/.config/opendeezer/connect-peers.txt   (also read on macOS)
echo "100.78.213.67:7654" >> ~/.config/opendeezer/connect-peers.txt
# or: export OPENDEEZER_CONNECT_PEERS=100.78.213.67:7654,192.168.1.20
```

(You can always just type the address into "Enter address…" too.)

### MCP server (AI agent control)

`opendeezer-mcp` is a [Model Context Protocol](https://modelcontextprotocol.io)
server that lets an AI assistant control playback through the Control API. Build
it with `go build ./cmd/opendeezer-mcp` (or `make` builds it alongside the TUI),
enable the Control API (above), then register it with your MCP client:

```json
{
  "mcpServers": {
    "opendeezer": {
      "command": "/path/to/opendeezer-mcp",
      "env": {
        "OPENDEEZER_CONTROL_URL": "http://127.0.0.1:7654",
        "OPENDEEZER_CONTROL_TOKEN": "your-token-if-set"
      }
    }
  }
}
```

Tools: `get_status`, `play_pause`, `next`, `prev`, `stop`, `restart`,
`cycle_repeat`, `toggle_shuffle`, `set_repeat`, `set_shuffle`, `set_volume`,
`seek`, `play_track`, `play_playlist`, `play_album`, `play_mix_track`,
`play_mix_artist`, `queue_add`, `queue_jump`, `queue_remove`, `queue_move`,
`history_recent`, `search`, `list_albums`, `list_artists`, `list_liked_tracks`, `list_playlists`, `set_sleep_timer`,
`cancel_sleep_timer`, `whoami`, `list_devices`, `select_device`, `get_eq`,
`set_eq`. `select_device` only accepts devices that `list_devices` found, peers you
listed yourself, and the player it was started with.

To let an agent control a player over HTTPS, such as one in your tailnet, add its
address to the peers in `tailnet.json` and pair with it in a terminal. Open a pairing
window on the player first and type its code when asked:

```sh
opendeezer-mcp pair https://desk.example.ts.net:8443
```

The agent can select only the HTTPS players you listed, cannot pair with one, and never
sees the session. The session is kept in a private file on this computer. It ends after
12 hours, or when the player restarts. The Tailscale player allows playback, seek,
volume, repeat, shuffle, the sleep timer and the current song; search, queue and
library stay closed unless you allow them there. With `"provider":"system"`,
`list_devices` does not search the local network.

## Discord Rich Presence

Show what you're listening to on your Discord profile. **Off by default** — it
needs a Discord application id (create one at the [Discord Developer
Portal](https://discord.com/developers/applications); optionally upload an art
asset named `opendeezer`):

```sh
# Linux:   ~/.config/opendeezer/discord-app-id.txt
# macOS:   ~/Library/Application Support/opendeezer/discord-app-id.txt
# Windows: %AppData%\opendeezer\discord-app-id.txt
echo your-application-id > ~/.config/opendeezer/discord-app-id.txt
# (env var also works for the TUI: export OPENDEEZER_DISCORD_APP_ID=...)
```

With Discord running, your now-playing track appears as "Listening to …" with a
live progress bar. Works on macOS, Linux, and Windows. If Discord isn't running
it's silently skipped.

> **GUI users (esp. macOS):** apps launched from Finder/Activities do **not**
> inherit your shell environment, so set the id via the **file** above, not the
> env var. The config file is read from the platform config dir *and*
> `~/.config/opendeezer/` (so either path works). Check
> `~/Library/Application Support/opendeezer/opendeezer.log` (macOS) — it logs
> `rich presence enabled (app …)` / `connected` once it's working.

## ListenBrainz and private listening

To share local music playback, copy your [ListenBrainz user token](https://listenbrainz.org/settings/)
into `listenbrainz.json` in the OpenDeezer configuration directory. Keep this
file readable only by your account. On Unix, run `chmod 600 listenbrainz.json`
in that directory. Restart the player after changing the file.

```json
{"enabled":true,"token":"YOUR_USER_TOKEN"}
```

The terminal sends a temporary now-playing notice and counts each song longer
than 30 seconds after half the song or four minutes of listening, whichever
comes first. Pauses and seeks earn no extra time. Previews and podcasts are
excluded. Up to 1,000 unsent listens survive a restart under the same token.
Only one terminal player per configuration directory submits listens at a
time. Switching tokens clears the previous account's queue on the next enabled
start. Set `enabled` to `false` to disable submissions. Quit the player and remove
`listenbrainz-queue.json` to erase pending listens.

Start `opendeezer --private-listening` to pause ListenBrainz, Last.fm and
Discord for one terminal session, including retries of earlier listens. Local
playback history still works. Your next normal start uses the saved settings.

## Last.fm scrobbling

Record what you play on your own [Last.fm](https://www.last.fm) profile. **Off
by default**: nothing is sent to Last.fm until you set it up. It needs your own
Last.fm API key. OpenDeezer does not include one.

1. Create an API account at <https://www.last.fm/api/account/create> and note
   the API key and the shared secret.
2. Put both in `lastfm.json` in the config folder:

   ```sh
   # Linux:   ~/.config/opendeezer/lastfm.json
   # macOS:   ~/Library/Application Support/opendeezer/lastfm.json
   # Windows: %AppData%\opendeezer\lastfm.json
   {"apiKey": "your-api-key", "apiSecret": "your-shared-secret"}
   ```

3. Log in. This also turns scrobbling on:

   ```sh
   opendeezer -lastfm login
   ```

   It prints a Last.fm page to open in a browser. You allow access there, so
   your Last.fm password never passes through OpenDeezer. Restart OpenDeezer
   afterwards.

Once local playback starts and the artist and title are known, Last.fm receives
a now-playing update. This update is never queued for retry. A song is
scrobbled once you have listened to half of it or to four minutes of
it, whichever comes first. Only time actually heard counts: seeking ahead does
not. The 30-second previews Deezer serves when the full track is not available
to your account are never scrobbled, and neither are podcast episodes or songs
of 30 seconds or less. A scrobble that cannot be sent (no network, Last.fm
down) waits in `lastfm-queue.json` and is sent later, for up to two weeks.

Last.fm receives artist, title, album and length. Only the completed listen
includes the time playback began. The session key is kept in `lastfm-session.json`, readable
by your user account only.

```sh
opendeezer -lastfm status   # what is set up, and how many scrobbles are waiting
opendeezer -lastfm logout   # remove the session and waiting scrobbles, turn it off
```

To pause without logging out, set `"enabled": false` in `lastfm.json`
(`OPENDEEZER_LASTFM=0` does the same for one run).
`OPENDEEZER_LASTFM_API_KEY` and `OPENDEEZER_LASTFM_API_SECRET` can replace the
values in the file.

In native Settings, enable each configured provider separately. macOS, iOS and
Android phones also accept a ListenBrainz token directly. Other clients use
the configuration files above.

On iPhone, iPad, Android phones, foldables and Android TV, open
**Settings → Listening privacy** with private listening off. Choose
**Connect Last.fm**. You need a browser on the device and your own
[Last.fm API account](https://www.last.fm/api/account/create).
Enter its API key and shared secret. Request the approval link, open Last.fm,
check which Last.fm account is signed in, and allow access. Return to the app
and choose **Check approval**. This enables scrobbling for the current Deezer
profile. The request expires after an hour. Start again if you leave Settings,
change profiles or turn on private listening.

If the app reports that Last.fm approved access but the local save failed,
choose **Retry** to save again without another browser approval.

The Last.fm switch pauses or resumes sharing. **Disconnect Last.fm** removes
the credentials and pending Last.fm listens from the device and releases that
profile’s claim. To change the linked account, disconnect from the original
profile first. You can also revoke access on the Last.fm website. A terminal
login only reaches apps that use its configuration directory. Set up Last.fm
separately on each iPhone and iPad.

The first signed-in terminal profile using an enabled credential binds it to
that profile. Native opt-ins use the same binding. Switching Family profiles
stops reporting to the previous profile’s accounts. Private listening in
Settings pauses both providers, offline retries and desktop Discord presence
in that player immediately. It also applies on subsequent launches using the
same configuration directory. OpenDeezer is not affiliated with Last.fm.

## How it works

```
ARL ─login (gw-light)→ browse (gw + public REST): search, charts, artists,
                       lyrics, Flow, podcasts, library writes
                     → resolve track → encrypted CDN URL (MP3 128/320 or FLAC)
                     → streaming download → Blowfish BF_CBC_STRIPE decrypt
                       (plain stream for podcast episodes)
                     → MP3 (go-mp3) / FLAC (mewkiz) decode → PCM ring
                     → output device (malgo; oto on macOS/iOS) → speakers
```

- `internal/deezer` — login, browse (search/charts/artists/lyrics/Flow/podcasts),
  library writes, track→URL resolve, the stripe decryptor.
- `internal/audio` — streaming buffer → decode → PCM ring with seek, ReplayGain,
  gapless and crossfade. Output through malgo, with a choice of device, or through
  oto on macOS and iOS.
- `internal/queue` — the shared playback queue (shuffle/repeat/history).
- `internal/mpris` — Linux MPRIS media controls.
- `internal/log` — leveled file logging (`$OPENDEEZER_LOG`).
- `internal/ui` — the Bubble Tea TUI.
- `corelib` — the engine exposed as a C ABI (`-buildmode=c-archive` for
  macOS/Linux, `-buildmode=c-shared` DLL for Windows) so the native GUIs link it.
- `mobile` — the engine exposed for **gomobile** (`Odmobile` AAR) so the Android
  app drives it from Kotlin.

## Build from source

Clone the repo and build whichever client you want. They all use the same Go
engine (`corelib`) underneath; each `build.sh` / `build.ps1` compiles the engine
first, then the native app.

**Terminal (any OS)** — Go 1.26+ and a C compiler (the malgo audio backend needs
cgo on every platform; Linux also needs `libasound2-dev`, Windows needs
MinGW-w64):
```sh
CGO_ENABLED=1 go build -o opendeezer ./cmd/opendeezer      # or: make build (also builds opendeezer-mcp)
```

**macOS app** — macOS 26 (Tahoe) + Xcode 26, Go:
```sh
cd gui/macos && make app        # -> OpenDeezer.app (universal: Apple Silicon + Intel)
```

**Linux — unified** (auto-picks GTK/Qt) — `libgtk-4-dev libadwaita-1-dev
libjson-glib-dev libwebkitgtk-6.0-dev libsoup-3.0-dev qt6-base-dev
qt6-webengine-dev libasound2-dev meson ninja-build cmake` + gcc, Go:
```sh
cd gui/linux && ./build.sh && ./dist/opendeezer
```

**Linux — single toolkit:**
```sh
cd gui/gnome && ./build.sh && ./opendeezer-gnome     # GTK4 / libadwaita
cd gui/kde   && ./build.sh && ./opendeezer-kde       # Qt6 / Breeze
```

**Windows app** — Windows 10/11, .NET 8 SDK + Windows App SDK,
MinGW-w64 (Go cgo), Go:
```powershell
cd gui\windows; .\build.ps1     # MinGW builds the engine DLL, then `dotnet publish`
```

**Android app** — Go, JDK 17, Android SDK + NDK, and gomobile. `build.sh` binds
the engine to an `Odmobile` AAR, then Gradle assembles the APK:
```sh
cd gui/android && ./build.sh    # -> app/build/outputs/apk/{mobile,tv}/debug/*.apk
```

## FAQ

**How do I log in?**
In the GUIs, click **Log in with Deezer** — an embedded web view opens the real
Deezer login, and once you sign in, OpenDeezer reads the `arl` session cookie
automatically and saves it on your device. Manual ARL entry is still there as a
fallback. The TUI asks for the ARL, or takes it from `DEEZER_ARL`.

**Does it have Flow / podcasts / charts / lyrics?**
Yes — Deezer Flow (personalized stream), podcast search + episode playback,
global charts, artist pages, and synced lyrics are all built in.

**Can I edit my library?**
Yes — like/unlike tracks, add tracks to playlists, and create/rename/delete
playlists.

**Can I choose the output device or use gapless/crossfade?**
Gapless transitions, crossfade and ReplayGain: yes, in settings (or TUI keys
`ctrl+g` / `x` / `R`). The output device can be chosen on Linux and Windows (TUI key
`d`); on macOS, iOS and Android the sound follows the system's output.

**Is there a sleep timer?**
Yes. Pause after 15/30/45/60 minutes or at the end of the current track, with a
smooth fade-out. It's in each app's settings, on the phone web remote, and on the
TUI key `T` (cycles off → 15 → 30 → 45 → 60 min → end of track).

**What's an ARL?**
Your Deezer session token — the `arl` cookie from a logged-in `deezer.com`
browser session. It authenticates you the same way the official app does. Treat
it like a password; it only ever lives on your own machine.

**Why does it need my Deezer login (ARL) instead of an API key?**
Deezer's public API doesn't allow full-track streaming. The only way to play
your music is the same authenticated path the official client uses, which needs
your session (the ARL).

**Do I need Deezer Premium?**
No — a **free** Deezer account works. Deezer Free streams the full library at
128 kbps and is **ad-supported**: OpenDeezer plays full tracks (like Deezer's own
web player) and reports plays so the free tier's ads/artist play-counts work.
Free settings include an at-your-own-risk toggle to disable ads/play-reporting. A
**paid plan** unlocks higher quality (Premium for MP3 320, HiFi for FLAC) and
downloads. (A track with no full-length source for your account falls back to
Deezer's 30-second preview, marked as such — the exception, not the rule.)
OpenDeezer only plays what your own account can already reach.

**Can I download tracks?**
Yes, with a **paid plan** — the current or selected track saves to disk as a
decrypted MP3/FLAC (TUI key `D`, or the Download action in each GUI's track
menu), into a configurable folder shared across clients. Downloads are disabled
on free accounts (which have no full-length source to save — only the public
preview). Only content your own account is entitled to is ever fetched; keep
what you save for personal use.

**Does my ARL get uploaded anywhere?**
No. Login, decrypt and decode all run on your machine; the only requests that
leave are to Deezer itself. The in-browser config generator never uploads your
token either.

**Is this legal? Will my account get banned?**
Grey zone. It reaches Deezer the unofficial way and plays/decrypts your own
entitled content locally, which almost certainly breaks Deezer's terms for
third-party apps. Personal/educational use, your own account, your own risk. Not
affiliated with Deezer.

**Does it support HiFi / FLAC?**
Yes — if your account is HiFi-entitled. Pick HiFi in settings (or press `h` in
the TUI); it streams lossless FLAC.

**Why not just use the official app?**
Mostly because it's a reverse-engineering project and a learning exercise. You
also get lightweight native clients (including a terminal one) with no telemetry,
on platforms the official app doesn't always cover.

**Is it open source?**
Yes, AGPL-3.0. Read it, build it, audit exactly what it does.

## The fine print

Personal/educational use, your own account, your own risk. It reaches Deezer the
unofficial way and plays/decrypts your own entitled content locally, which almost
certainly breaks Deezer's terms for third-party apps. Not affiliated with Deezer.
AGPL-3.0. See the [privacy policy](PRIVACY.md) for what the clients store locally
and which third-party services they contact.
