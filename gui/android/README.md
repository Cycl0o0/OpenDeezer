# OpenDeezer (Android)

Native **Kotlin / Jetpack Compose / Material 3** front-end for OpenDeezer — *an
open source reimplementation of Deezer*. The whole engine (login, browse,
Blowfish decrypt, decode, playback, OpenDeezer Connect) is the Go core bound to
an Android library (`app/libs/odmobile.aar`) via **gomobile** and called
in-process through the `odmobile.Odmobile` static API; this layer is UI only.

## File downloads on mobile and TV

On a paid plan, choose **Download** on a song, album or playlist. Review the
folder, requested MP3 or FLAC quality, file names, extra tags and lyrics.
These options apply to this download. Playback quality stays independent.
Choose the destination in Settings on a phone or tablet. TV uses its Music
folder. The app creates new copies and keeps existing files.

Open **Library → Downloads** for the queue. Select a job to see each track and
its progress. Cancel stops unfinished transfers. Retry uses a fresh network
decision and keeps completed files. A blocked or metered connection follows
the same rules as a single download. A network change can stop a job.

Android saves each track privately first, then copies it into the folder you
approved. If the device cannot save the file, check free space or regrant
access to that same folder. Retry saving reuses the staged audio. Dismiss
clears the job and its private staging files, including unsaved copies. Files
already saved to the chosen folder stay there. Switching profiles retires the
queue, even if the switch fails. The queue lives in the app process, so wait
for saving to finish before ending the app. **Download for offline** uses the
playback cache and has separate controls.

## Look

- **Material 3, light and dark:** follows the system setting, with neutral
  surfaces and purple as the accent only (`ui/theme/Theme.kt`; Material You is an
  option on Android 12+). A `NavHost` shell, lazy track lists, album/artist art
  carousels and a persistent bottom now-playing bar that expands into a full
  player. The Android TV app is always dark: TVs have no light mode to follow.
- **Compose-only:** every screen is a composable; the only XML is the manifest,
  the launcher icon, a thin host theme and the home-screen widget (launchers
  draw widgets from XML layouts, not Compose).

## Features

- **Login** via an in-app `WebView` (`deezer.com/login`) that reads the `arl`
  cookie with `CookieManager` and calls `Odmobile.init(arl)`, plus a manual
  "paste ARL" fallback. The ARL is persisted for auto-login, encrypted with a key from
  the Android Keystore (app-private `SharedPreferences`).
- **Free accounts** play the full library at 128 kbps. Downloads need a paid plan.
- **Home:** Liked Songs · My Playlists · Flow · Charts · Explore · Podcasts · Search · Queue,
  and the sections Deezer puts together for the listener (phone only).
- **Library:** On Home, tap See all beside Library, or tap Albums · Artists · Playlists
  in the Library tab, to open liked tracks, saved albums, followed artists and
  playlists. On TV, use Library in the navigation rail.
  The action below a search result saves an album or follows an artist or playlist.
  Open the item itself to browse it. A missing shelf can be retried.
- **Browse:** tracks (tap to play), albums/artists/playlists carousels, artist
  top tracks, playlist & album tracks, podcast shows → episodes. Album lines and song
  details on the phone only.
- **Player:** bottom bar + full now-playing screen (large art, seek, volume,
  like, lyrics, format), driven by a ~500 ms poll of the engine that auto-advances
  the in-app queue on `finishedCount`.
- **Synced lyrics** (current line highlighted by position), **Queue** view,
  **Search**, **Settings** (quality Normal/High/HiFi, ReplayGain, gapless,
  crossfade, plus the remote toggles below and an update check).
- **OpenDeezer Connect:** a cast button opens a device picker from
  `discoverDevices(700)` (name · type · version, plus a "This device" entry);
  `connectDevice` / `disconnectDevice` route playback to another OpenDeezer.
- **Remote settings** (in Settings): *Make this device reachable* advertises the
  phone as an OpenDeezer Connect host (`connectHostSetEnabled`), and *Phone
  Remote* serves the browser remote page (QR + code). Both persist in
  `SharedPreferences` and are re-applied after login (`OpenDeezerApplication.applySettings`).

## Home-screen widget

A 4x1 **now playing** widget (phone/tablet flavor only): track title, artist,
play/pause and next. Light or dark with the system, with the purple accent.

- `widget/NowPlayingWidgetProvider` is a plain `AppWidgetProvider` + `RemoteViews`
  (no extra dependency). Its buttons call the app's one `PlayerController`
  (`togglePause()` / `next()`), the same calls the in-app player bar makes, so
  they also follow playback routed to an OpenDeezer Connect device.
- The widget is redrawn only when what it shows changes (track, play state,
  whether there is a next track), not on every position poll.
- With nothing loaded it shows the app name and opens the app when tapped. The
  title/artist area always opens the app.
- `updatePeriodMillis` is 0 and nothing is collected while no widget is placed.

## Quick Settings tile

`widget/PlaybackTileService` (phone/tablet flavor only) names the song, and a tap
pauses or resumes it. It shows the same state as the widget, and only while the
panel is open. With nothing loaded a tap opens the app; it never starts music by
itself.

## Browsing from a car

`player/PlaybackService` is also a media browser service (phone/tablet flavor
only), so that Android Auto can browse and play with no window of the app open.

- `player/MediaTree` is what it shows: Liked Songs, the playlists, Flow with its
  mixes, and what was played last. A car shows four lists at most, so the cached songs
  are the first entry of the playlists. A chosen song plays with its list.
- "Play …" by voice comes to `onPlayFromSearch`. `Asked` reads what the assistant
  understood; the listener's own playlists go before what Deezer finds. "Play music"
  goes on with the saved session, or else plays Flow, or else the cached songs.
- With no network the cached songs still play, also when the login could not be made.
- `OpenDeezerApplication.signIn()` logs in with the saved login when something is
  asked for. With no saved login the car says to open the app on the phone.
- `src/mobile/res/xml/automotive_app_desc.xml` makes the app visible in Android Auto. For
  an APK that is not from the Play Store, "Unknown sources" must be on in Android Auto's
  developer settings. The Desktop Head Unit shows the car's screen on a computer.
- Only the system, Android Auto and the Google app (both by their certificate) and
  apps that may control media get the tree: it names the listener's playlists.

## Android TV

A second Gradle flavor (`tv`) reuses the same engine, `AppViewModel` and
`PlayerController` behind a **D-pad-driven, 10-foot Compose UI** on the leanback
launcher:

- `src/tv/` holds `TvActivity` + a focusable browse UI (Flow / Made-for-you /
  Charts / Albums / Playlists shelves), search, album/playlist detail lists and
  a persistent now-playing bar with focusable transport buttons. Focus scales and
  outlines the selected card so it reads from across the room.
- No extra dependencies — plain Compose `foundation` + `material3` with
  `clickable`/`onFocusChanged` for D-pad focus (no `androidx.tv`).
- The `mobile` flavor keeps the touch app unchanged. Each flavor supplies its own
  launcher manifest (`src/mobile/`, `src/tv/`); shared code lives in `src/main/`.
- App id `fr.cyclooo.opendeezer.tv`, so it installs alongside the phone app.

## Build & run

```sh
gui/android/build.sh
# -> app/build/outputs/apk/mobile/debug/app-mobile-debug.apk  (phone/tablet)
# -> app/build/outputs/apk/tv/debug/app-tv-debug.apk          (Android TV)
```

`build.sh` (1) builds the gomobile/gobind versions pinned by `go.mod`, (2) binds the Go engine
(`gomobile bind -target=android -androidapi 24 -o gui/android/app/libs/odmobile.aar ./mobile`),
and (3) runs `./gradlew --no-daemon assembleMobileDebug assembleTvDebug`. CI
(`.github/workflows/android.yml`) does the same. Build a single flavor with
`assembleMobileDebug` or `assembleTvDebug`.

JVM unit tests (they need `app/libs/odmobile.aar` to compile, not a device):

```sh
cd gui/android && ./gradlew --no-daemon testMobileDebugUnitTest
```

### Prerequisites

- **Go 1.26+**, **JDK 17**, the **Android SDK** (compileSdk 34) and an **NDK**
  (gomobile needs it; CI uses `ndk;26.3.11579264`).
- Point Gradle at your SDK via `gui/android/local.properties`
  (`sdk.dir=/path/to/Android/sdk`) or the `ANDROID_SDK_ROOT` env var.
- First Gradle run downloads Gradle 8.7 through the committed wrapper.

## Toolchain

- Gradle **8.7** · Android Gradle Plugin **8.5.2** · Kotlin **2.0.20**
  (`org.jetbrains.kotlin.plugin.compose`) · Compose BOM **2024.09.03**.
- `compileSdk`/`targetSdk` **34**, `minSdk` **24**, JDK **17**.
- Coil (`io.coil-kt:coil-compose`) loads `artworkUrl`s directly;
  Navigation Compose drives routing.

## Architecture

```
app/src/main/java/fr/cyclooo/opendeezer/
  MainActivity.kt        Compose host
  OpenDeezerApp.kt       auth gate + NavHost + bottom player bar + connect dialog
  AppViewModel.kt        login/account state
  OpenDeezerApplication.kt  owns the PlayerController, logs in for a car, re-applies settings
  Routes.kt              navigation routes
  engine/Engine.kt       suspend facade over the gomobile Odmobile static API
  engine/Models.kt       data models + org.json parsers (match the wire shapes)
  player/PlayerController.kt  in-app queue, 500 ms poll, finishedCount auto-advance
  player/PlaybackService.kt   foreground service: media session, notification, what a car browses
  player/MediaTree.kt    the lists a car sees
  data/Prefs.kt          ARL + remote-host toggle persistence
  widget/                home-screen now-playing widget and Quick Settings tile
  ui/                    theme, components (Artwork/TrackRow/PlayerBar) and screens

app/src/mobile/          phone launcher manifest (.MainActivity)
app/src/tv/              Android TV: TvActivity + D-pad Compose UI, leanback manifest, banner
```

Package id `fr.cyclooo.opendeezer` (`.tv` suffix for the TV flavor). Author: Cycl0o0.
