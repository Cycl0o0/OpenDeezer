# OpenDeezer (macOS)

Native SwiftUI front-end for OpenDeezer — an Apple-Music-style interface that
follows the system's light or dark appearance. The whole engine (login, browse,
Blowfish decrypt, MP3 decode, playback) is the Go core compiled to a C static
archive (`Clib/libdeezercore.a`) and linked in-process; the Swift layer is UI only.

## Saving music

Choose **Download** on a song, **Download album** or **Download playlist**
with a paid plan. Confirm the destination shown in the sheet. Change the
folder in Settings. Each job has its own requested quality, naming layout,
extra metadata and lyrics options. To update matching files, turn on
**Replace existing files**. Keeping the originals requires a volume with
hard-link support.

Open **Downloads** in the sidebar for progress and per-song results. Cancel
keeps finished files. Retry runs only unfinished rows. **Remove from List**
removes the entry and keeps the files. The list lasts for the current session.
Use **Show in Finder** to locate a completed file.

Choose **Save queue…** in Up Next to copy the music queue in its current order.
Playback can continue while you name the playlist. Control-click an album or
open its page and choose **Add album to playlist…** to add the full album.
The picker lists playlists you can edit and lets you create a new one.
Choose **Keep repeats** to include every occurrence, or cancel to leave
the destination alone.

## Playlist settings

Choose **Playlists → New Playlist** to create a private, public or collaborative
playlist. New playlists start private. To change the title, description or
visibility of a playlist you own, Control-click its cover in Playlists and
choose **Edit Playlist…**. Reload replaces the draft with the latest settings.
If Deezer does not confirm a save, check the refreshed list before trying again.

## Look

- **Liquid Glass (macOS 26):** only on what floats: the player bar, its tinted play
  button, banners, and buttons (`.buttonStyle(.glass)`). Cards and rows use plain
  system fills.
- **Theme:** system colors in light, dark and increased contrast. Deezer purple is an
  accent only, in tones checked for contrast on both appearances (`Palette.swift`).
- **Accessibility:** every control has a VoiceOver name; toggles and sliders also give
  their value. Rows are buttons, so the keyboard reaches them.
- **Layout:** source-list sidebar (Search / Library) with a pinned account row,
  hero headers on playlists & liked songs (artwork + Play/Shuffle), numbered
  track rows with hover-to-play and a now-playing tint, an album-art library
  grid, and a floating Apple-Music-style player bar (transport · now-playing
  scrubber · volume) that takes two rows in a narrow window.

## Build & run

```sh
cd gui/macos
make run          # builds the Go archive + app bundle, then opens OpenDeezer.app
```

Targets: `make corelib` (Go → `Clib/libdeezercore.a`), `make build`
(`swift build -c release`), `make app` (assemble `OpenDeezer.app`), `make run`.

Needs **macOS 26 (Tahoe)** + Xcode 26 (Swift 6.2) for the Liquid Glass APIs, and
Go 1.26+. ARL is read from `$DEEZER_ARL` or the Keychain (item `opendeezer`, same as
the TUI).

## Architecture

```
Sources/OpenDeezer/
  App.swift        sidebar, detail routing, hero header, track table, grid, search
  PlayerBar.swift  floating transport bar
  AppState.swift   @MainActor store; polls the engine; queue + shuffle/repeat
  Bridge.swift     thin Swift wrapper over the C API (DZ* functions)
  Models.swift     Codable wire models (match corelib JSON)
  Palette.swift    Deezer brand colors
Clib/              module map + the generated libdeezercore.{a,h}
```

The C API is defined in `../../corelib/deezercore.go`
(`go build -buildmode=c-archive`).
