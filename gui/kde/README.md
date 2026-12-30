# OpenDeezer (KDE)

Native KDE / Qt6 Widgets front-end for OpenDeezer — *an open source
reimplementation of Deezer*. The whole engine (login, browse, Blowfish decrypt,
MP3 decode, ALSA playback) is the Go core compiled to a C static archive
(`lib/libdeezercore.a`) and linked in-process; this layer is UI only.

## Library

Open Library to browse albums, artists and playlists. Liked Songs has its own
sidebar shortcut. Select a tile in Search, Charts or Library to save or remove
an album, follow or unfollow an artist or playlist. Activate the tile to open it.
Retry reads the shelf again if its membership is unavailable.

In Library, select a playlist you own and choose Edit Playlist to change its
name, description or visibility. New playlists start private. Reload replaces
your draft with the latest settings. Right-click a playlist you own to delete it.
The Add to Playlist picker also lists playlists where you can contribute tracks.

## Downloads

Use Download from a song menu or the album or playlist header. Choose a folder, quality and file layout. Tags, lyrics and replacing existing files are optional. Keeping an existing file also keeps its old quality and tags.

Open **View → Downloads** and click a job for song progress. Closing the window keeps the queue running. Retry skips finished songs. Dismiss removes the job from the list and keeps its files. **Download for offline** saves to the playback cache separately.

## Look

- **Breeze-native:** a plain `QMainWindow` with a `QListWidget` sidebar, a
  `QStackedWidget` of content pages and a `QTableWidget` track list. Qt6 Widgets
  follow the system Breeze `QStyle` on Plasma automatically.
- **Deezer purple as the accent:** selections, focus and links, in a tone chosen
  for the light or dark scheme (`src/theme.cpp`). Every other color comes from
  Plasma, and a high-contrast scheme is left untouched. No style sheets.
- **Transport bar:** cover thumbnail · now-playing · prev / play-pause / next ·
  position + seek + duration · shuffle / repeat · volume.

## Keyboard

| Keys | |
|---|---|
| Space | play / pause |
| Ctrl+Left, Ctrl+Right | previous, next |
| Shift+Left, Shift+Right | 10 seconds back, forward |
| Ctrl+Up, Ctrl+Down, Ctrl+M | volume, mute |
| Ctrl+Shift+L, Ctrl+L | like, lyrics |
| Alt+Left, F5 | back (also the mouse's Back button), refresh |
| Ctrl+F, Ctrl+U | search, show or hide Up Next |
| Alt+Up, Alt+Down, Delete | move or remove the chosen song in Up Next |

A text field or a focused button keeps the keys it needs, Space first of all. In the
sidebar the arrows open the sections. Flow shows a mix first; what is playing goes on
until you start one of its songs.

## Build & run

```sh
cd gui/kde
./build.sh          # builds the Go archive, then the Qt app
./opendeezer-kde
```

`build.sh` first runs `go build -buildmode=c-archive` from the repo root to emit
`lib/libdeezercore.{a,h}`, then configures and builds with CMake.

### Dependencies (Debian/Ubuntu/KDE Neon)

```sh
sudo apt install build-essential cmake pkg-config qt6-base-dev \
                 qt6-webengine-dev qt6-l10n-tools libasound2-dev
# plus Go 1.26+ (https://go.dev/dl) — `go` must be on PATH
```

`qt6-base-dev` provides Qt6 Widgets + Concurrent; `qt6-webengine-dev` provides
Qt6 WebEngineWidgets for the embedded Deezer login (`QWebEngineView`);
`qt6-l10n-tools` provides `lrelease` and the `LinguistTools` CMake module used to
compile the shipped `i18n/*.ts` catalogs into embedded `.qm` files;
`libasound2-dev` is needed at link time because the Go engine (via `oto/v3`)
links ALSA (`-lasound`). At runtime the host just needs `libasound.so.2` and the
Qt6 WebEngine runtime (`libqt6webenginewidgets6` / `qt6-qtwebengine`).

## Translations

The UI is localized via Qt Linguist. Catalogs live in `i18n/opendeezer_<lang>.ts`
(currently `zh_CN`, `hi`, `es`, `fr`, `ar`, `ru`); English is the source language
and needs no catalog. `qt_add_translations` in `CMakeLists.txt` compiles each
`.ts` to a `.qm` embedded under the Qt resource prefix `/i18n`, and `main.cpp`
installs a `QTranslator` for `QLocale::system()` at startup (Arabic also flips the
layout direction to RTL). See `docs/TRANSLATIONS.md` for how to add a new language.

## Login

On first launch a **Log in with Deezer** dialog opens an embedded webview at the
Deezer web login; once you sign in, the app captures the `arl` session cookie
automatically and saves it in the keyring (KWallet, over the Secret Service) so the
next launch auto-logs-in — no copy/paste needed. A manual ARL field is offered as a
fallback.

Login also still reads an existing ARL from `$DEEZER_ARL`, or
`~/.config/opendeezer/arl.txt` (legacy `~/.config/deezertui/arl.txt` is also
accepted) — same as the TUI. A login in a file moves into the keyring once the wallet
has been opened through the Secret Service; without a wallet it stays there. If a stored ARL is stale, the login dialog reopens.

## Architecture

```
gui/kde/
  src/main.cpp        QApplication entry point
  src/mainwindow.h    MainWindow + wire models (Track/Album/Playlist)
  src/mainwindow.cpp  sidebar, pages, transport, threading, polling, cover art
  src/playbackmenu.cpp  the Playback menu and its keys
  src/layout.cpp      what adapts to the width: player bar, song tables, saved window
  src/settingsdialog.cpp  the settings pages
  CMakeLists.txt      Qt6 Widgets+Concurrent, links lib/libdeezercore.a
  build.sh            builds the Go archive first, then the app
  lib/                generated libdeezercore.{a,h} (git-ignored)
```

The C API is defined in `../../corelib/deezercore.go`
(`go build -buildmode=c-archive`). Every blocking `DZ*` call runs on a worker via
`QtConcurrent::run`; results are marshalled back to the GUI thread with
`QMetaObject::invokeMethod(..., Qt::QueuedConnection)`. A single 300 ms `QTimer`
polls cheap player state (position, play/pause icon) and auto-advances when
`DZFinishedCount()` increments.

## License

AGPL-3.0. By Cycl0o0.
