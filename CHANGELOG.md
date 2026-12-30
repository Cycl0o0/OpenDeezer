# Changelog

All notable changes to OpenDeezer are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project aims to
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **Playback speed for podcast episodes, from 0.5× to 2×.** The voice keeps its pitch, a
  new speed is heard at once and the app remembers it. Music always plays at its own speed.
  While an episode plays, the button takes the place of the heart, or of shuffle on iPhone.
  On macOS and KDE it is also in the Playback menu. In the terminal client press `S`, or
  use Settings. The times shown, the place you stopped at and the progress bar stay those
  of the episode. The speed is set where the episode plays: it can't be changed from
  another device yet, but `/status` of the control API names it (`speed`, left out at 1×).
- **Album and song details on Android TV.** An album shows its type, year, length, date,
  genres and label. An artist's page shows every release: albums, EPs, singles and
  compilations. The new button on a song and on the player bar shows its album, artists,
  date, track number and credits. In the queue, choose the song itself. Back returns from
  an album to the artist you came from.
- **"Go to artist", "Go to album" and "Song details" where they were missing:** in Up Next
  on macOS, Windows, GNOME and KDE, on the player bar and an artist's top songs on GNOME,
  on the player bar on Windows and KDE, in the Playback menu on macOS and KDE, and in the
  song menus on iPhone and Android.

### Changed
- On Android TV, "Download", "Add to playlist" and "Remove from playlist" on a song are
  icons, so that its title has room.
- **Move a song in a playlist of any length.** It stopped at 40 songs. For a place far
  away, type its number on macOS, iPhone, GNOME and KDE, pick it from the list on Windows,
  use the slider and the arrows on Android and Android TV, or Page Up, Page Down, Home and
  End in the terminal client. After a move the app reads the whole playlist again. If
  Deezer then has another order than the one you chose, the app shows that order and says
  so. A playlist that holds a song twice still can't be changed this way.

### Fixed
- **On Android TV the remote reaches the buttons on a song.** In 4.1.1, nothing you pressed
  got to "Download", "Add to playlist", "Move song" or "Remove from playlist" in the list
  of an album or a playlist. In "Move song", Left and Right now move the slider, faster
  when you hold them.
- **On Android TV the side menu shows where you are at once.** In 4.1.1, Left went to the
  menu, but no entry was marked until you had pressed OK.
- **On Android TV the remote no longer gets lost behind an open album, artist or playlist,**
  on songs and covers of the page below that nobody could see.

### Know before you update
- **The playback speed has not been tested with a real account.** Its sound was measured
  on recorded voices, next to the tempo filter of ffmpeg, but has not been judged by ear
  on real episodes.
- **Moving a song in a long playlist has not been tested with a real account.** It sends
  what Deezer's own web player sends, and that was only recorded with lists of up to 160
  songs.
- **The new pages of Android TV have not been tested on a television** or with a real
  account, only in an emulator with a made-up library.

## [4.1.1]

### Fixed
- **The filter for AI-generated content, Tune my recommendations, the Flow settings, a
  playlist's visibility and the lists of saved albums, followed artists and playlists
  load again.** In 4.1.0 they failed: the app asked Deezer for their access in a way
  Deezer refuses.
- **After a long pause the app works on.** Deezer has two ways to say that a login has to
  be renewed, and the app knew only one. With the other, requests failed with "Invalid API
  token" until the next start. A change to your library or a playlist is also no longer
  sent twice because an error happens to mention a token.
- **On the desktop, a song being saved offline stops** when you switch profile, sign in to
  another account or sign out. It went on downloading.
- **On the desktop, a device you pick keeps its repeat setting** when you switch profile
  before it has answered. Repeat was turned off there, although nothing was connected.
- **Last.fm on Windows:** songs that were already sent could be sent again after a crash,
  if another program had the list of waiting songs open. The app now tries again to clear
  that list.

### Know before you update
- **Not tested before this release,** as with 4.1.0:
  - Nobody has run the Windows app of this version. It has only been compiled.
  - Android Auto has not been tested on a phone or in a car.
  - Remote control through Tailscale has not been tested between two networks.
  - File downloads and moving a song in a playlist have not been tested with a real
    account.

### Security
- **A paired phone stays with the listener who let it in.** When you switched account or
  Family profile at the same moment, it could still get one answer about what the next
  listener plays, searched for or heard. A song or a queue it had just sent could land in
  their Up Next.
- When a search fails, the error message and the log no longer contain what you searched
  for.

## [4.1.0]

### Added
- **Home made for you, and Explore.** Home shows the sections Deezer puts together for
  you, and a song under "Mixes inspired by…" starts its mix. Explore has genres, radios
  and picked albums. In the terminal client they are two pages. Android TV has neither.
- **Flow mixes.** Look at a named mix before you play it, while the current music goes on.
  Once started, Flow adds songs to Up Next as it runs low, without repeats. You can review
  or reset what a mix is made of.
- **Tune my recommendations.** Block an artist or a song, see what is blocked and allow it
  again. A switch in Settings turns Deezer's filter for AI-generated content on or off for
  your account.
- **Your whole library.** Saved albums, followed artists and playlists have their own
  lists in every app. Save or follow from the search results too, and undo it the same
  way.
- **Create and edit playlists** with a title, a description and private, public or
  collaborative visibility. New playlists start private, and only the owner can rename or
  delete one. If somebody changed the playlist meanwhile, the app says so before it saves.
- **Add more than one song at a time:** save Up Next as a playlist, or add a whole album
  to one. Songs that are already there are shown first, and you decide.
- **Move a song in a playlist.** Choose the new place, look at the result, then save. It
  works in playlists you can edit with up to 40 different songs.
- **Follow podcasts.** The latest episodes of your shows are in one list, the unplayed
  ones first. An episode goes on where you stopped, can be marked played or unplayed, and
  skips 15 seconds back or 30 forward. Follows are kept on this device for each profile.
- **Offline collections.** Save an album, a playlist or Liked Songs to play without a
  connection. The space it needs and the songs that can't be saved are shown first, and
  you can cancel, refresh or remove it later. Each profile has its own.
- **Songs on this device play without a connection at the start.** The app used to stop at
  the "No Internet" page. The page now lists what can be played, and the terminal client
  has a Cached tracks page that also removes them.
- **File downloads with choices and a list.** Pick the quality, folders, file names, tags
  and lyrics for a song, an album or a playlist. Downloads shows the progress of each
  song, and lets you cancel or try the failed ones again.
- **Wi-Fi and mobile data on phones and tablets.** Each has its own streaming quality, and
  downloads can wait for Wi-Fi. On mobile data the app shows the size of a collection and
  asks first.
- **Search finds podcasts,** shows everything of one type when you ask, and keeps your
  last 20 searches on this device until you clear them. On the desktop, results come while
  you type. Android TV keeps its simpler search.
- **Album and song details:** type, date, length and label of an album, every release of
  an artist by type, and the date, track number and credits of a song. Not on Android TV.
- **Deezer links.** Paste one into Search to open it, and copy one from the menu of a
  song, album, artist, playlist, show or episode. On Android, other apps can hand their
  links to OpenDeezer once you turn that on in Settings.
- **Export and back up.** Save Liked Songs, or Liked Songs and playlists, to a file.
  Importing or restoring shows what the file holds and writes only after you agree. Not on
  Android TV.
- **Listening history by period:** the last 7 days, 30 days or all time, saved as a CSV
  table or as JSON if you like. The terminal client saves CSV, and Android TV shows 30
  days.
- **Similar tracks when the queue ends.** You are asked once, and it stays off until you
  say yes.
- **Last.fm and ListenBrainz.** Send what you listen to, to one or both. Both are off by
  default. Last.fm needs your own API key: phones, tablets and Android TV connect in
  Settings under Listening privacy, computers with `opendeezer -lastfm login`.
  ListenBrainz needs your user token. **Private listening**, a switch in Settings or
  `opendeezer --private-listening`, pauses both and Discord. The README explains the
  setup.
- **Type a pairing code in every app.** They ask for the 6-digit code of a device that
  needs one. Before, only the terminal client could. Settings also has a Require pairing
  switch, which is off by default.
- **Control players in your Tailscale network.** Add a player's HTTPS address in Connect
  and type its pairing code. On Linux, the terminal client and the GNOME and KDE apps can
  be such a player. Paired devices control what is playing. Three switches, all off by
  default, let them change Up Next, choose from your library or see your history.
- **Android Auto:** Liked Songs, playlists, Flow, the last songs and the songs on the
  phone on the car's screen, and music by voice. If you did not install the app from the
  Play Store, turn on "Unknown sources" in Android Auto's developer settings first.
- **Android phones and tablets:** a widget and a Quick Settings tile with the current song
  and its controls, a bar with Home, Search and Library, and a visible More button on
  every song.
- **iPhone and iPad:** the volume in Now Playing is the one of the device's own buttons,
  and an AirPlay button sends the sound elsewhere. The iPad has a sidebar and a Now
  Playing with the lyrics or Up Next beside it. A keyboard controls playback on both.
- **Keys on the desktop** for playback, volume, like and lyrics, and an Up Next you can
  play, move and clean up without the mouse. macOS and KDE list them in the Playback menu,
  GNOME under Ctrl+?, Windows in the tooltips.
- **Song lists show what is playing and what you like** on Windows, GNOME, KDE and
  Android. On Windows, KDE and Android, a line of the lyrics plays from there. In every
  app, Home can dismiss the offer to resume a saved queue.
- **Terminal client:** a page for settings and the equalizer (`,`), and commands for the
  shell: `opendeezer search`, `play` and `download`, `-export-likes`, `-backup` and
  `-restore`.
- **Web remote and MCP server** can list your saved albums, followed artists and liked
  songs. The MCP server can control an HTTPS player that you listed and paired.
- **Go SDK:** library, playlists, song moves, file downloads with tags, and control of a
  device over HTTPS only (`connect.NewSecureClient`). A host can say why a track did not
  play (`Commands.StartTrack`) and stay out of the network search
  (`HostConfig.NoAdvertise`).

### Changed
- **The apps follow the system's light or dark theme** and its high contrast. The terminal
  client's themes adapt to a light or dark terminal, and it no longer relies on color or
  emoji. Android TV stays dark.
- **Your login is kept in the Keychain** on macOS, the Credential Manager on Windows and
  the keyring on Linux, no longer in a file. An existing login moves there by itself.
  Without a keyring it stays in a file that only you can read.
- **One login for the Mac app and the terminal client.** Signing out on the Mac signs both
  out. The terminal client now asks for a login when there is none or it has expired.
- **Settings on the desktop** are split into pages, and every change applies at once. The
  equalizer shows its values and has a Reset button. On iOS each band has a slider of full
  width.
- **Back goes to the page you came from** on the desktop and in the terminal client.
  Albums, playlists, artists and podcasts open as pages.
- **Desktop windows:** in a narrow one, the player bar on macOS, Windows and KDE
  rearranges itself instead of cutting off its buttons or titles. On macOS, Up Next and
  the lyrics open beside the page instead of over it, and the app needs less of the
  processor while a song plays.
- **Podcast episodes don't start while you cast.** They played on this device next to the
  music of the other one. Disconnect first.
- **A song that breaks off within its first second** stops the queue, unless the next one
  is ready. It used to be skipped without a word.
- **Control API:** a player carries out 32 commands at once and answers 503 to more.

### Fixed
- **The last thing you ask for is what happens.** A song or a radio that was slow to load
  could replace what you picked after it, start again after Stop, or play on after you
  switched profile.
- **After a change to Up Next, the right song follows.** A song that is queued twice keeps
  its place, a list that can't be read no longer empties the queue, and moving a song
  while paused no longer restarts the current one on Android. On GNOME, looking at another
  list no longer replaces the queue.
- **Another account or Family profile starts clean.** The previous listener's pages,
  searches, likes and queue leave the screen, and the system's media controls forget their
  song. Likes and playlist changes no longer end up in the main profile when the login has
  run out, and a device you cast to is let go. The stream cache stays shared: see "Know
  before you update".
- **Signing out** on Android and iOS keeps the place where you left off, and no longer
  waits for downloads or is undone by a login still running. On macOS, Switch account no
  longer signs back into the same account.
- **Casting and remote control:** a song started by a remote control plays on the device
  you cast to, moving to another device stops the first, and two devices that pick each
  other no longer block each other. Up Next shows and changes the songs of the device that
  plays. A remote control is told when a song could not be played.
- **Long podcast episodes keep all their audio.** The download could overwrite a part that
  had not been played yet.
- **Long podcast episodes no longer pile up on the disk.** An episode that was open when
  the app closed left a file in the temporary folder. The app now removes old ones when it
  starts.
- **Songs kept on the device:** two apps open at once no longer delete each other's, a
  song whose audio is missing plays from the network, and Android says why one can't be
  kept.
- **File downloads** that stall go on after 30 seconds, a full disk is reported, and FLAC
  files get FLAC tags. On Windows, a song whose tags can't be written no longer stays a
  `.part` file.
- **The listening history counts what you heard.** A song that broke off, or a 30-second
  preview, could be recorded in full.
- **Playlist exports** stop with an error when songs are missing, and a wrong `-format` no
  longer empties the file. An error page from Deezer is no longer taken for a saved
  change.
- **No internet or an expired login** is named as what it is, and Retry works again. A new
  login typed without a connection is kept for the next try.
- **Screen readers can name the controls** in every app, with the value of a slider and
  whether Like, Shuffle and Repeat are on. The keyboard reaches more of the desktop apps.
- **Languages:** texts that stayed in English are translated, and in Arabic the playback
  controls keep their direction.
- **Windows:** closing the window hides it only when the tray icon is there to bring it
  back.

### Know before you update
- **The stream cache is shared by everyone who uses this computer or device.** Its list of
  songs, with titles and artists, is visible to every account and Family profile, also
  without a connection. Removing a song there removes it for all. The cache is off until
  you give it a size.
- **Clear cache also deletes the offline collections of every profile.** Otherwise a
  collection is seen only by the profile that saved it. Every app now asks first and says
  so. macOS and Windows used to clear without a question.
- **Offline, nobody is signed in.** Resume, search, the library and the lyrics wait for
  the connection, and nothing is added to the listening history.
- **A pairing lasts 12 hours** and ends when the player restarts. The code works once and
  expires after 5 minutes.
- **Not tested before this release:**
  - Nobody has run the Windows app of this version before its release. It has only been
    compiled.
  - Android Auto is new and has not been tested on a phone or in a car.
  - Remote control through Tailscale has not been tested between two networks.
  - File downloads and moving a song in a playlist have not been tested with a real
    account.

### Security
- A paired phone stops receiving what you play as soon as you unpair it, its session runs
  out or another listener takes over. It kept the connection it had.
- Error messages sent to a remote control no longer contain the access token of your
  Deezer session.

## [4.0.0]

### Added
- **Pick up where you left off, on every client.** The apps now save the whole
  queue, the song and the position. A **Resume** entry on Home brings them back
  when you ask; nothing starts by itself. Each account and Family profile has
  its own saved queue.
- **Deezer Family profiles on every client.** The "Who's listening?" picker that
  3.2.0 brought to Windows is now in the terminal client and on macOS, GNOME,
  KDE, Android, Android TV and iOS. Kids profiles are labelled.
- **Remove a song from a playlist** on GNOME, Windows, macOS, Android, Android TV
  and in the terminal client (`X` or Delete), as KDE and iOS already could.
- **See and manage what is kept offline.** In the graphical apps,
  Settings lists the cached songs with their size; remove one or clear them all.
  The terminal client has no such list yet. The offline badge now survives a
  restart, because the engine records which songs are complete on disk.
- **Pairing between OpenDeezer apps.** A device can require pairing: turn it on
  with `p` on the terminal client's phone remote screen, with
  `OPENDEEZER_CONTROL_REQUIRE_PAIRING=1`, or by writing `1` to
  `control-require-pairing.txt`. Another machine then needs the 6-digit code or
  the token. It is **off by default**; see "Know before you update".
- **SDK:** `Pair`, `SetSession` and `NeedsPairing` on `control.Client` and
  `connect.RemoteClient`, and `Config.RequirePairing` on the server.

### Know before you update
- **Casting on your network is still home-network grade by default.** Any device
  that knows your Deezer user id can control playback on a player you opened to
  the LAN, and that id appears in profile links. This keeps 3.2.1 devices casting
  to 4.0. On a network you share with people you don't trust, require pairing or
  set a token.
- **Only the terminal client can type a pairing code.** The other apps tell you
  that the device requires pairing. A pairing lasts 12 hours and ends when the
  player restarts.
- **Your listening history and stats start empty.** They are now kept per
  listener, and older entries don't say who was listening. They stay in
  `history.jsonl`, not shown. The position saved by 3.2.1 is not offered either.
- **Switching Family profile stops playback and clears the queue.**
- **The offline list is shared by everyone who uses the computer account.** Titles
  are visible to every profile, and removing a song removes it for all. The
  history file's 50,000-entry limit is shared too.
- **Offline songs still need a connection to start the app.** Previews, songs
  Deezer replaced with another release, and streams Deezer sends unencrypted
  can't be kept offline.
- **Podcast episodes are not part of the saved queue.** On GNOME, if you open
  another list while a song plays, only that song is saved.
- **Your Deezer credential is still a plain file on desktop**, readable by your
  user account only. It does not use the system keychain.
- **Not in this release:** syncing between devices, CarPlay, Last.fm, home-screen
  widgets, collaborative playlists and a redesigned Home.

### Changed
- **The Go module path is now `/v4`**
  (`go get github.com/Cycl0o0/OpenDeezer/v4`).
- The MCP server's `select_device` only accepts devices it discovered, devices
  you listed as peers, and the player it was started with.
- Release builds use GitHub Actions pinned to exact commits, and only the jobs
  that publish files can write to the repository.

### Fixed
- **An interrupted offline download is no longer kept as if it were complete.**
- Android and iOS: turning on or resizing the stream cache now also reaches
  offline downloads.
- Android and iOS: "play playlist" sent by a remote now works.
- Artwork shows while controlling another device through Connect.
- The terminal client no longer says it is connected to a device that refused it.
- GNOME and KDE: the queue sent by the engine is read correctly (fixing Up Next
  and Add to queue on GNOME).

### Security
- Your account id and token are no longer sent when only asking a device who it
  is, and never follow a redirect to another address.
- The control server limits event listeners, rejects invalid equalizer values,
  refuses pairing requests from other web sites, and sends a strict content
  policy with the phone remote.
- Artwork and media downloads have size limits. Redirects to local addresses
  are refused; a host name that resolves to a local address is not detected.
- Credential, history and session files are restricted to your user account,
  including files left by earlier versions.
- Credentials are removed from log lines, and exported CSV files can't run formulas
  in a spreadsheet.
- The update notice only opens this project's own release pages.

## [3.2.1]

### Fixed
- **Android: the login page no longer contacts ad and tracking services.**
  Deezer's login page, shown in the app to sign in, loads Google advertising
  and analytics, the Meta pixel and an A/B-testing service as soon as it opens,
  then an analytics pipeline and a survey widget once its cookies are accepted.
  The app now blocks those hosts and no longer accepts third-party cookies there;
  signing in only needs Deezer's own cookie. Email and password, Google and
  Apple sign-in work as before. "Continue with Facebook" is no longer available
  on that page, since it depends on the same Facebook script as the tracking
  pixel; accounts linked to Facebook can still sign in with "Paste ARL manually".

## [3.2.0]

### Added
- **Deezer Family profiles.** On a Family plan, the playback engine can log in as
  any member of the plan instead of always the owner's profile, so each member
  gets their own liked songs, playlists and Flow. On Windows, the Account entry
  opens a "Who's listening?" picker with each member's avatar. The choice is
  remembered across launches, and if that profile can no longer be entered the
  app falls back to the default profile instead of failing to log in. Thanks to
  PierreEbele for this contribution.
- **Terminal client: liked tracks show a ❤.** Track lists, the queue, the
  now-playing view and the player bar mark the tracks in Liked Songs, and the
  heart follows `f` as you like or unlike.

### Changed
- **Built with Go 1.26.12, with updated dependencies.** Go 1.25 is out of
  support, and the move picks up the standard library's security fixes
  (`crypto/x509`, `net/http`, …) along with the latest `golang.org/x/crypto`,
  `net` and `sys`. Building from source now needs Go 1.26 or newer.

### Fixed
- **GNOME: the window fits narrow and portrait screens.** The main window used
  to need about 1240 px of width. As it narrows, the now-playing bar now stacks
  into rows and the sidebar folds into its own page (reached with the back
  button), so the window can shrink to 360 × 294 — portrait monitors, tiled
  halves and small screens included.
- **The volume level is remembered.** The playback engine saves the volume and
  restores it on the next launch instead of starting every session at full
  volume. Like the equalizer, the level is shared by the OpenDeezer apps on the
  same machine.
- **`media.json` is created on first launch.** The engine writes it with the
  defaults (stream cache off), so the cache size can be edited by hand without
  creating the file first. The GNOME app also sets it from Settings → Audio →
  Stream cache (MB).
- **GNOME: "Log in with Deezer" no longer crashes on Ubuntu 24.04** and other
  systems that restrict unprivileged user namespaces. When WebKit's bubblewrap
  sandbox can't start there, the login page now opens without it instead of the
  app aborting with "Failed to fully launch dbus-proxy".
- GNOME: no more "Theme parser error: Unknown name of pseudo-class" warning at
  startup on GTK 4.14 and older.
- **Old favourites that Deezer re-released play again.** When Deezer no longer
  serves a track's original copy ("Track token has no sufficient rights on
  requested media", code 2002) but names a replacement for it, playback and
  downloads now use that replacement, like the web player. Your library is not
  touched: the liked song, playlist entry and listening history keep the
  original track.
- **An unavailable track no longer stops the queue.** When playback reaches a
  track Deezer can't play at all (pulled from the catalogue, no replacement, no
  preview), the queue moves on to the next track instead of stopping. This
  applies to the terminal client, the desktop apps and Android. Network and
  login errors still stop playback, since every following track would fail too.
- **Android: downloads work again, and you can find them.** The engine wrote
  downloads straight to shared storage, which Android blocks for apps, and a
  folder picked in Settings was saved in a form it couldn't open, so every
  download failed. Tracks now go to Music/OpenDeezer, or to the folder you
  picked, and the message after a download says where the file is. Settings
  shows the folder by name and can switch back to the default.
- **The download folder setting is more forgiving.** `~` and paths relative to
  your home folder (`Music/Deezer`) now work, a value that isn't a folder path is
  refused instead of saved, and a failed download names the folder it couldn't
  write to.

## [3.1.4]

### Added
- **Store-ready distribution packaging.** OpenDeezer now includes source-build
  metadata for F-Droid, phone and TV configurations for Obtainium, a strictly
  confined Snap recipe, and a Scoop manifest. Homebrew, WinGet and AUR metadata
  now carry verified release checksums, with one release helper keeping every
  provider in sync.
- **Smaller Android downloads.** Tagged releases publish signed APKs for each
  supported ABI alongside the universal phone and TV packages.

### Changed
- Android and iOS bindings use the exact `golang.org/x/mobile` revision pinned in
  `go.mod`, eliminating mutable `@latest` tools from local and CI builds.
- Tagged Android releases fail closed when signing credentials are missing and
  verify every APK's v2/v3 signature and certificate before publication.

### Fixed
- **Android session credentials are protected at rest.** Existing plaintext ARL
  credentials migrate into an AES-GCM value backed by Android Keystore; secret
  preferences and WebView state are excluded from device and cloud backups.
- Login, logout and secure-storage failures now clear WebView cookies and state
  consistently instead of retaining a previous account session.
- Package-release automation validates versions, checksums and monotonically
  increasing Android/F-Droid version codes before changing any manifest.

## [3.1.3]

### Fixed
- **Android: the stream cache survives reboots** and shows its saved size when you
  return to Settings. The engine's on-disk cache and its setting were being
  written to a location that didn't persist on Android; they now live in the
  app's private storage, so the cache and the Settings value stick across
  relaunches.
- **Android: synced lyrics highlight the correct line.** Deezer's timed blank /
  separator entries are now skipped, so the current line is always a real lyric
  instead of landing on an empty one.

### Added
- **Android: Material You (opt-in).** A Settings switch on Android 12+ tints the
  app with your system colors. It's off by default, so the app keeps its own
  Deezer-purple look unless you turn it on.

## [3.1.0]

### Added
- **The 3.x features are fully translated.** Up Next / queue editing, offline
  downloads, listening history and radio are now localized in every supported
  language — Arabic, Spanish, French, Hindi, Russian and Chinese — across the
  macOS, Android, GNOME and KDE apps, instead of falling back to English. The
  KDE and GNOME catalogs, which had drifted behind the code, are back in sync.

### Changed
- **Android release APKs are signed for Google's sideload developer-verification
  policy.** The release build signs with the registered developer key using APK
  Signature Scheme v2/v3, and the release pipeline verifies each APK's signing
  certificate before publishing. Note: this changes the Android signing key, so
  updating from an earlier build requires uninstalling first and reinstalling.

### Fixed
- **A configured control token is honored on the LAN control server.** A token
  set via `OPENDEEZER_CONTROL_TOKEN` (or `control-token.txt`) is now applied by
  the phone remote / Connect host even when the control API was not separately
  enabled, instead of silently falling back to same-account authentication.
- Made the LAN discovery rebind and the mobile control-server token check
  environment-independent so the test suite is reliable everywhere.

## [3.0.1]

### Fixed
- **Windows build.** The new queue controls referenced a color type without its
  full namespace, which broke the WinUI compile; fixed.
- Made two environment-sensitive tests (LAN discovery rebind, the mobile
  control-server token check) robust so CI is reliable, and cleaned up a lint
  check on a test file.

## [3.0.0]

### Added
- **OpenDeezer Connect, done right.** Repeat and shuffle now work in both
  directions between any host and controller (the command was silently dropped
  before, depending on which client you used), and every client shows the host's
  real modes while casting. A controller can push its whole queue to the host,
  and hosts emit an explicit "finished" event over Server-Sent Events so remote
  controllers advance instantly instead of polling. A "Playing on &lt;device&gt;"
  chip with one-click "Play here" appears on every client.
- **Up Next — a real queue editor on all seven clients.** See the play queue,
  jump to a track, remove, drag/move to reorder, Play-next / Add-to-queue from
  any track, and Clear — as sheets (macOS/iOS), a dock (KDE, Ctrl+U), a sidebar
  view (GNOME), a flyout (Windows), and phone/TV screens (Android) with
  drag-reorder and swipe-to-remove.
- **Offline playback.** "Download for offline" fetches a track into the encrypted
  on-disk cache; cached tracks then play with zero network — no token or media
  round-trip — and a genuine offline miss fails cleanly instead of hanging.
  Available on every client with a downloaded badge.
- **Truthful likes everywhere.** Every client seeds liked-track ids from the
  engine and shows the accurate heart on each track, instead of resetting it.
- **Robust downloads.** Album/playlist downloads run with bounded concurrency and
  resume mid-file over HTTP Range, refresh expired URLs, and verify the byte
  count before finishing. Podcast episodes and long playlists now paginate fully.
- **System media surface.** Android and iOS lock-screen / MediaSession controls
  gain shuffle, repeat and skip; iOS shows a buffering state; Android gets
  lock-screen artwork.

### Changed
- **Playback trust.** Premium playback no longer silently downgrades to a
  30-second preview on a transient CDN hiccup (only genuine entitlement errors
  fall back). A failed track is no longer counted as a full listen or silently
  skipped. Synced lyrics no longer lead the audio — the reported position is
  compensated for the output device's buffered latency.
- **Podcasts** use a windowed, disk-backed buffer, so a multi-hour episode uses a
  bounded amount of memory instead of holding the whole stream in RAM; listening
  history distinguishes episodes from songs and keeps podcasts out of the music
  top-tracks/artists stats.
- **Android reliability:** manual next/previous honor shuffle and repeat; the app
  adopts the engine queue when it changes; swipe-from-recents no longer leaves
  zombie playback; audio resumes after a transient focus loss.
- **The Go module path is now `/v3`** (`go get github.com/Cycl0o0/OpenDeezer/v3`)
  and `make` also builds `opendeezer-mcp`.

### Fixed
- **Connect security &amp; lifecycle:** a token-protected LAN control server can no
  longer silently become open access on re-login or LAN rebind; connecting is
  gated on an authenticated check before local audio is stopped; switching
  devices stops the old one; logging out drops the previous account's remote
  route; the discovery responder no longer leaks or advertises a dead port.
- Repeat-All is no longer forwarded to a routed host in a way that trapped
  playback on a single track. The control API rejects malformed volume/seek/
  repeat/shuffle/sleep values and accepts negative user-upload track ids.
- **Engine:** concurrent downloads no longer share one temp file; short-EOF is
  treated as a resumable tear; several playback races (sleep end-of-track,
  gapless swap, device re-init after loss) are closed; the anti-click fade
  actually renders; the MCP server survives oversized/garbled input; LAN
  discovery retries a failed rebind and Discord shutdown is bounded.

## [2.2.3]

### Fixed
- **iOS build restored.** The gomobile iOS binding failed to compile because a
  couple of Go doc comments contained route globs ending in `/*` (e.g.
  `/play/mix/*`), which gomobile embeds into the generated Objective-C header
  and clang rejects under `-Werror` as a nested comment. Reworded the comments
  (`/play/mix/{track,artist}`, `/queue/{add,jump,remove,move}`); verified a clean
  `gomobile bind -target=ios` with no toolchain patching.
- **Release no longer fails on the optional manifest PR.** The packaging-manifest
  auto-PR step is best-effort now: when the repo disallows Actions from opening
  PRs, the release still succeeds (the manifests are updated in-job; open the PR
  manually or enable the setting).

## [2.2.2]

### Fixed
- **Lint-clean release.** Two `golangci-lint` findings in cgo packages (a
  `log.Fatal`-after-`defer` in the `examples/player` sample and a tagged-switch
  suggestion in the terminal queue view) are resolved. No behavior change — this
  is v2.2.1 with a fully green CI.

## [2.2.1]

### Added
- **Every native client now exposes the v2.2.0 features.** The macOS, Windows,
  GNOME, KDE, Android (phone + TV) and iOS apps gained, natively: **Start radio**
  from any track or artist, a **Recently played + listening stats** view,
  **download a whole album or playlist**, a **stream-cache size** setting, and
  **queue sync** so a remote controller and the engine's gapless hand-off see the
  app's real play queue. Previously these shipped only in the engine, the terminal
  client and the control API; now they're wired through the C-ABI / gomobile
  bindings into each GUI.
- New binding entry points backing the above: `DZTrackMixJSON`/`DZArtistMixJSON`,
  `DZHistoryRecentJSON`/`DZHistoryStatsJSON`, `DZDownloadAlbum`/`DZDownloadPlaylist`
  (and the gomobile equivalents), so third-party embedders can reach them too.

### Fixed
- **Windows stream cache.** The optional on-disk cache no longer fails when a
  track is replaced or evicted while it is being read (Windows refuses to rename
  over or delete an open file). Entries now use unique per-write filenames, so a
  replacement never touches the file a reader holds open; the superseded file is
  removed best-effort and any leftover reclaimed on the next start. Fixes crashes
  and cache-size drift on Windows.
- **Cross-platform CI is green again.** The test suite now passes on the
  Windows runner (the cache tests above, plus a tag-writing test that assumed
  Unix read-only-directory semantics), and the linter passes on the new code.
- **Downloaded files carry track number and year.** Album downloads now write the
  ID3 track number / year and FLAC `TRACKNUMBER`/`DATE` tags (populated from the
  album track listing), not just title/artist/album/cover.
- **Playlist export writes are flushed safely.** A failure while closing the
  `-export-playlist` output file is now reported instead of being silently
  dropped.

## [2.2.0]

### Added
- **Downloads are now a real library.** Saved tracks are tagged after download —
  ID3v2 for MP3, Vorbis comments for FLAC — including title, artist, album, track
  number and embedded cover art, so files land in any other player already
  labelled. New whole-album and whole-playlist batch downloads run sequentially
  with per-track progress, skip-if-already-saved, and continue-on-error, and each
  file is written atomically so an interrupted download never truncates a good one.
- **Start a radio from any song or artist.** A track or artist seed opens an
  endless personalized mix (alongside the existing Flow), reachable from the TUI
  (`m`), the control API (`/play/mix/track`, `/play/mix/artist`) and the MCP server.
- **Local listening history and a Stats screen.** Plays are recorded to a local
  log (never leaves the machine) with a Recently-played rail plus top tracks, top
  artists and total listening time over the last 30 days. Exposed over the control
  API (`/history/recent`) and MCP.
- **Playlist import & export.** Export any playlist to CSV, M3U or JSON; import a
  CSV (Exportify/Spotify style) or a plain "Artist - Title" list, resolved
  ISRC-first with a fuzzy fallback. Available as `-export-playlist` /
  `-import-playlist` on the TUI binary.
- **Optional on-disk stream cache.** When enabled (off by default, size-capped
  LRU), recently streamed tracks replay instantly and survive brief network drops.
  Content stays Blowfish-encrypted at rest. Configurable per client.
- **Push state updates over the control API.** A new Server-Sent Events endpoint
  (`GET /events`) streams player state to the bundled web remote and any control
  client the instant it changes, replacing one-second polling (with automatic
  fallback). `Client.Events(ctx)` is exposed in the SDK.
- **Remote queue management.** The control API and web remote can now add / play
  next, jump to, remove and reorder queue entries, and play an album directly
  (`/queue/*`, `/play/album`). The web remote renders a tappable queue.
- **Full artist pages and library actions in the TUI.** Artists open a sectioned
  page (top tracks, discography, related artists); `f` toggles like, `a` adds to a
  playlist, and playlists can be created, renamed and deleted. The queue view is
  interactive (jump, remove, reorder, play-next), local list filtering works
  (`ctrl+f`), and the terminal now supports the mouse (scroll, click-to-play,
  click-to-seek).
- **Gapless playback on Android and iOS.** The mobile apps now arm the next track
  through the engine's preload path instead of re-resolving on every advance.
  Android also gains a full artist-profile screen and a track download action.
- **SDK & MCP parity.** The public SDK re-exports the full control command set
  (EQ, sleep timer, repeat/shuffle, search, browse, queue, mixes, history, events)
  on both the local and Connect clients, and ships a runnable `examples/player`.
  The MCP server adds repeat/shuffle/sleep-timer, whoami, device discovery and
  targeting, and the queue/album/mix/history tools.

### Changed
- **Faster, more resilient streaming.** Playback starts as soon as enough audio is
  buffered instead of waiting for the whole file, so lossless tracks and long
  podcasts begin quickly; interrupted downloads resume mid-stream over HTTP Range
  (with entity-continuity checks) and re-resolve expired media URLs; large FLAC
  buffers are pre-sized to cut memory churn; and pause/stop/skip/seek now ramp out
  to avoid clicks.
- **Search runs concurrently.** The four search categories are fetched in parallel
  and tolerate a partial failure, so results arrive in one round-trip's time
  across every client.
- **Realtime audio DSP is vectorized.** Gain, fades, mixing and the equalizer
  process samples in bulk, lowering CPU on the audio path.
- **More robust LAN discovery.** Connect re-probes periodically, also probes
  configured peers over unicast (so multicast-filtered networks like VPNs work),
  and rebinds when network interfaces change.
- **Go module path is now `/v2`.** `go get github.com/Cycl0o0/OpenDeezer/v2`
  resolves the current release; the v2.x SDK is reachable to third-party
  developers again (v2 tags were previously invisible to `go get`). The SDK now
  documents an additive-only stability guarantee across minor versions.
- **Distribution.** CI runs the test suite on Linux, macOS and Windows with a
  coverage floor; release binaries are built reproducibly (`-trimpath`) with build
  provenance attestation; release notes are drawn from this changelog; packaging
  manifest checksums are updated automatically; and F-Droid/IzzyOnDroid metadata
  is provided for the Android app.

### Fixed
- **Control-API input validation.** Volume, seek, repeat, shuffle and sleep-timer
  values are strictly validated (rejecting NaN, out-of-range and malformed input
  with a `400`); pairing fails closed if the system RNG errors, and repeated bad
  pairing attempts are rate-limited per source rather than globally.
- **History and queue accuracy over the control API.** Stopping a track now
  records the listen, gapless track promotion updates now-playing correctly, and
  remote cursor alignment no longer corrupts the previous-track history.

## [2.1.2]

### Added
- **Foldable support on Android.** When the phone is half-open, the layout
  silently adapts around the hinge: in tabletop (flex) mode, Now Playing splits
  with artwork and synced lyrics on the upright half and the transport controls
  on the flat half; in book mode, Playlists and Liked Songs become a two-pane
  library — list on the left page, tracks on the right. Flat phones, cover
  screens and Android TV render exactly as before.

## [2.1.1]

### Added
- **Discord Rich Presence on Windows.** Now-playing status reaches Discord on
  Windows too, over the Discord IPC named pipe (previously Unix-only).

### Fixed
- **Remote playlist/album playback advances.** Starting a playlist or album from
  the control API or another device now plays through the whole list instead of
  stopping after the first track, via a shared engine-side playback queue.
- **Account switch no longer serves the old library.** Re-logging into a
  different account rebuilds the control server around the new session, so its
  browse endpoints stop returning the previous account's playlists/favorites.

### Changed
- **Hardened control-API pairing.** Pairing codes are now single-use and expire
  after 5 minutes, repeated failed attempts are locked out, and sessions are
  per-device revocable and dropped on an account switch.
- **Internal:** the FFI JSON DTOs are now shared between the desktop c-archive
  and the mobile binding (`internal/bridge`), locked by a golden wire-compat
  test; no client-visible format change.

## [2.1.0]

### Added
- **Fast, consistent search access across every client.** Android phone now has
  a first-viewport search bar, Android TV exposes complete track/album/artist/
  playlist results, the TUI preserves the screen that opened search, and the
  macOS, Windows, GNOME and KDE clients use the native `Cmd/Ctrl+F` shortcut to
  open and focus Search.

### Changed
- **Mobile UI states and accessibility.** iOS and Android now keep playback
  controls reachable on compact and landscape screens, provide clearer
  loading/empty/error/retry states, use larger labelled transport targets, and
  avoid redundant list spacing. New mobile copy remains localized across all
  seven supported languages.
- **Terminal layout responsiveness.** The TUI sizes content from the footer it
  actually renders, compacts shortcut hints and progress output on narrow
  terminals, clamps short viewports, and keeps Help usable when space is tight.

### Fixed
- **iOS state and mutation races.** Search, podcast search, artwork, seek,
  playback and volume updates no longer publish stale work; the web login no
  longer reuses the previous account cookie; playlist rename/delete/remove and
  add operations now confirm destructive actions and surface failures.
- **Android search routing and failures.** The existing phone search route is
  reachable, keyboard focus and clear/retry behavior work as expected, and
  engine/network failures are distinct from legitimate empty results on phone
  and TV.
- **Mobile binding builds.** `gobind` is now a pinned Go tool dependency, as
  required by current `gomobile`, so Android and iOS bindings can be regenerated
  reproducibly instead of relying on stale generated frameworks.

## [2.0.0]

### Added
- **Deezer Free accounts are now supported.** Logging in with a free (non-paid)
  Deezer account no longer blocks any client. A free account streams the **full
  library at 128 kbps, ad-supported** — exactly what Deezer's own web player does
  (`get_url` serves the full BF_CBC_STRIPE track at MP3_128 for free accounts).
  The engine requests only entitled formats (128/64/misc for free, adding
  320/FLAC for paid). Premium/HiFi are unaffected. The old "Premium required"
  block screen is gone from every client (TUI, macOS, GNOME, KDE, Windows,
  Android). If a specific track has no full-length source for the account,
  playback falls back to Deezer's 30-second preview (`StreamPlan.Preview`, marked
  in the UI) — the exception, not the rule.
- **Free-tier ads / play reporting, with an opt-out.** Like the official free
  tier, OpenDeezer reports each play (`log.listen`) and reads the audio-ad
  cadence (`deezer.adConfig`) so plays are counted (crediting artists) and ads
  are driven server-side. Free-account settings on every client expose an
  **at-your-own-risk "Disable ads" toggle** (stops play reporting — ad-free but
  denies artists their play count and breaks Deezer's terms), with a disclaimer.
  Persisted via `$OPENDEEZER_DISABLE_ADS` / `ads-disabled.txt`; engine API
  `Client.NowPlaying`/`SetAdsDisabled`; exports `DZSetAdsDisabled`/`DZAdsDisabled`
  (+ gomobile mirrors). (The audio ad itself is served by a third-party ad
  network and is not fetched/played; the schedule hook is in place for the
  future.)
- **Download tracks to disk, on every client.** Save the current or selected
  track as a decrypted MP3/FLAC — TUI key `D`, and a "Download" action in the
  track menu of the macOS, GNOME, KDE, Windows and Android GUIs. The download
  folder is configurable and shared across clients (`$OPENDEEZER_DOWNLOAD_DIR` /
  `~/.config/opendeezer/download-dir.txt`, default `~/Music/OpenDeezer`).
  Downloads require a paid plan (a free account has no full-length source to
  save) and are refused for preview-only tracks. New engine API
  `Client.SaveTrack`, `internal/deezer.DownloadTrack`; exports
  `DZDownloadTrack`/`DZDownloadDir`/`DZSetDownloadDir`/`DZIsPreview` (corelib) and
  `DownloadTrack`/`DownloadDir`/`SetDownloadDir`/`IsPreview` (gomobile); public
  SDK gains `Client.SaveTrack`.

## [1.8.3]

### Changed
- **Android releases are now signed with a stable release key.** CI builds
  release-signed APKs (phone + TV) from a dedicated PKCS12 release keystore, so
  installs are proper release builds and upgrades across versions always match
  signatures. Falls back to the previous debug build when the keystore secret is
  absent. See `docs/ANDROID_SIGNING.md`.
- **Windows signing scaffolding** added (Azure Trusted Signing, opt-in via repo
  secrets) so `OpenDeezer.exe` can be Authenticode-signed against SmartScreen once
  a certificate is configured; inert until the secrets are set. See
  `docs/WINDOWS_SIGNING.md`.

## [1.8.2]

### Changed
- **macOS releases are now Developer ID signed and notarized.** The release
  workflow signs the `.app` with a hardened runtime, submits it to Apple's notary
  service and staples the ticket, so Gatekeeper opens it with no "unidentified
  developer" / "damaged" prompt and no quarantine dance. Signing activates only
  when the signing secrets are present, so forks and secret-less builds still
  produce the same unsigned zip. See `docs/MACOS_SIGNING.md`.

### Fixed
- The Windows `app.manifest` assembly version had been frozen at 1.6.0.0 since the
  1.6.0 release (the version bump matched the literal current version and silently
  missed once the file drifted); it now tracks the release version, and the bump
  script rewrites it value-agnostically so it can't freeze again. The AUR
  `.SRCINFO` source URL had the same class of bug and is fixed too.

## [1.8.1]

### Added
- **"No Internet" screen** (all clients): when the engine can't reach Deezer at
  launch or while browsing — DNS failure, connection refused, host/network
  unreachable or a timeout — the TUI and every GUI (macOS, iOS, Android phone +
  TV, Windows, GNOME, KDE) now show a dedicated **No Internet** screen with a
  **Retry** action instead of dropping the user back to the login/ARL screen. The
  session is kept, so recovering connectivity and retrying resumes where you were
  rather than forcing a re-authentication. The new screen is localized in all
  seven languages.

### Changed
- The shared Go engine now **distinguishes a network outage from an expired
  ARL**. `internal/deezer` classifies transport-level failures as the new
  `ErrNoNetwork` (exported through the SDK) separately from `ErrARLExpired`, and
  the FFI bindings surface it to the native apps (`DZLoginErrorKind` in the
  c-archive, `LoginErrorKind` in the gomobile binding). Previously a launch with
  no connectivity was misreported as "invalid or expired ARL" and pushed the user
  toward re-authenticating; it now correctly reads as an outage you can retry.

## [1.8.0]

### Added
- **Full UI localization** (all clients): the whole product — the TUI, the phone
  web remote, and the macOS, iOS, Android (phone + TV), Windows, GNOME and KDE
  apps — is now translated into six new languages alongside English: 简体中文
  (`zh`), हिन्दी (`hi`), Español (`es`), Français (`fr`), العربية (`ar`) and
  Русский (`ru`). Each client follows the system language and falls back to
  English, with a per-app **Language** setting to override it (the TUI reads
  `LANG` or its 🌐 Language menu); Arabic switches the GUIs to a right-to-left
  layout. Strings are localized natively per platform — Go JSON catalogs
  (`internal/i18n`) for the TUI, an inline dictionary for the web remote,
  `.lproj`/String Catalogs on macOS/iOS, `.resw` on Windows, gettext `.po` on
  GNOME, Qt `.ts` on KDE, and `values-*` resources on Android — each with the
  plural rules the language needs and the shared brand/UI terms kept consistent
  across all of them.
- **Translation contributor guide** (`docs/TRANSLATIONS.md`): per-client steps for
  adding or fixing a language, the shared-term glossary rule, and how to build and
  verify each client.

## [1.7.0]

### Added
- **10-band graphic equalizer** (all clients): peaking-filter bands at the classic
  31 Hz – 16 kHz octave centers, ±12 dB each, with ten presets (flat, bass boost,
  bass reducer, treble boost, vocal, rock, pop, jazz, classical, electronic — any
  manual tweak becomes "custom") and a ±12 dB preamp. The DSP runs in the shared
  Go engine's realtime path (lock-free, allocation-free biquad cascade), and the
  state persists engine-side, so the TUI (`E` toggle, `ctrl+e` preset), the
  macOS/iOS/Android (phone + TV)/Windows/GNOME/KDE apps, the phone web remote and
  the control API (`GET`/`POST /eq`) all see one shared equalizer. Exposed in the
  SDK (`player.SetEQ*`) and as `get_eq`/`set_eq` MCP tools.
- **Mono downmix** (all clients): folds stereo to mono for single-speaker setups
  and accessibility; lives next to the equalizer everywhere, independent of it.
- **Podcast episodes now carry their show name** over every client wire
  (`podcastName`), so episode lists can show it consistently.
- **Engine-side logout** on Android/iOS: signing out now also logs the engine
  out and shuts down the Connect host/web-remote servers, so the old account's
  library and credentials are no longer reachable over the LAN after a switch.

### Fixed
An audited sweep (every finding independently verified before fixing) across the
core and all eight clients:

- **Audio engine**: seeking works again in the last ~4 s of a track (and in
  short fully-decoded tracks); seeks no longer play 200–400 ms of stale pre-seek
  audio; crossfade no longer double-counts the incoming track's opening
  (position drift + every-other-transition overlap) and applies each track's own
  ReplayGain inside the fade window; switching output devices can no longer run
  two realtime callbacks at once; unplugging the output device falls back to the
  system default (or surfaces an error) instead of wedging in "Playing"; podcasts
  encoded at rates other than 44.1 kHz are resampled instead of playing at the
  wrong speed/pitch; track downloads use a dedicated HTTP client with sane
  timeouts and are cancellable (a stalled CDN read no longer leaks a goroutine +
  full track buffer); two races around gapless advance and sleep-timer re-arm.
- **Deezer client**: expired license tokens are refreshed and real `get_url`
  errors surfaced (no more blanket "track unavailable"); share URLs with query
  strings resolve to the right track; gateway errors during login are no longer
  misreported as "ARL expired"; REST/search error envelopes are checked instead
  of decoding as empty success; IDs are JSON-escaped in gw request bodies.
- **TUI**: browsing a track list no longer clobbers the live play queue;
  enabling the Web Remote preserves the configured token (MCP/token clients kept
  working); repeated Web-Remote toggles no longer leak servers; slow track
  resolves can't override a newer selection; stale preloads after
  shuffle/repeat changes; the device picker esc-trap; footer state after an
  end-of-track sleep stop; remote-screen lyrics key and quit-cleanup.
- **Queue/config**: shuffle now plays a true permutation (no repeats-before-
  exhaustion, honors repeat-off, reshuffles on repeat-all) and records manual
  jumps in history; config writes are atomic (a crash can't truncate the control
  token and silently downgrade auth); IPv6 Connect peers work; `false`/`no`
  disable values parse correctly; log-level parsing is case-insensitive.
- **Control API**: Host-header validation blocks DNS-rebinding against the
  localhost no-auth mode.
- **MPRIS**: no longer crashes the app when the D-Bus connection drops; Pause()
  pauses instead of toggling; Seeked is emitted; per-track `mpris:trackid`;
  redundant PropertiesChanged storms stopped; Quit() works.
- **Discord**: connecting no longer blocks the player loop; the IPC socket is
  drained (no more buffer-full stalls); progress updates after seeks and on
  repeat-one; 1-character titles and empty-artist pause states render correctly.
- **macOS**: gapless/crossfade auto-advance no longer snaps the UI back to the
  previous track; Connect-routed transport controls moved off the main thread
  (no more 15 s beachballs); browsing Playlists/Search no longer wipes the play
  queue; opening Settings doesn't silently rewrite the control-API config;
  volume stays in sync with remote changes; stale gapless preloads are cleared
  on shuffle/repeat; web-login retry works after a failed ARL verify.
- **GNOME**: Play/Pause during a podcast episode pauses (instead of starting an
  unrelated queue track); Connect-routed transport + disconnect calls moved off
  the GTK main thread; now-playing metadata no longer blanks after a race;
  playlist names render literally (Pango markup injection); manual-ARL login
  re-enables after use; MPRIS Next honors shuffle/repeat; duplicate playlist
  rows from stale fetches; dead Play button after the queue finishes.
- **KDE**: two use-after-frees (podcast cover-art callbacks, login-helper crash
  path) and one at-quit crash; Connect-routed transport moved off the GUI
  thread; Settings OK no longer silently disables an active Phone Remote.
- **Windows**: media keys / SMTC overlay work on .NET 8 (interop used an
  interface type that throws on .NET 5+); Connect-routed transport moved off the
  UI thread; concurrent track starts serialized (no more wrong-track races with
  stale preloads); Settings apply-on-LostFocus no longer kills an active Phone
  Remote; stale search/navigation responses can't overwrite newer pages.
- **Android**: playback survives backgrounding (foreground media service +
  MediaSession + audio focus — pauses for calls, resumes after); Podcasts work
  (wire-contract mismatch made every list come back blank); Connect-routed
  controls no longer freeze the UI (ANR); sign-out isn't undone by a stale
  WebView cookie; double-advance race after manual track selection; TV error
  states show a Retry instead of a blank screen; queue empty-state layout.
- **iOS**: audio session handling reworked — playback recovers after phone
  calls/Siri/other apps (interruption + route-change handling), the session
  activates on play instead of at launch (no longer pauses other apps' music on
  open), and the engine's output is suspended when idle so the app can actually
  sleep in the background; repeat-one no longer halts at end of track; Connect
  discovery works on physical devices (multicast entitlement); podcast episodes
  show real durations; artwork fetches no longer block transport controls;
  manual track selection can't be skipped by a stale finish signal; image cache
  is bounded and responds to memory pressure.
- **MCP server**: JSON-RPC compliance (parse-error responses, notification
  handling, non-zero exit on stdin failure).
- **SDK**: `DownloadTrackContext` (cancellation + timeouts); Connect host
  startup no longer leaks a server on partial failure; same-account auth and
  device-label documentation/behavior fixes; example data races fixed.
- **Packaging/CI**: AUR/Homebrew/winget/Flatpak manifests track releases again
  (were pinned at 1.0.0); Android release APKs support a stable signing key via
  repo secrets (upgrades across releases); KDE flatpak launches from the app
  menu; unified-build icon names; release-checksum job no longer emits a stale
  self-reference on re-runs; `make cross` Windows target fixed for the cgo
  audio engine.
- **Version reporting**: the desktop GUIs' embedded engine and the MCP server
  reported 1.5.2 on 1.6.0 builds (perpetual false "update available" banner);
  all version constants now track the release.

## [1.6.0]

### Added
- **Sleep timer** (all clients): a core-owned countdown that pauses playback
  after a chosen interval — Off / 15 / 30 / 45 / 60 minutes, or **at the end of
  the current track**. It fades the audio out smoothly over the last few seconds
  before pausing. Because the timer runs on the audio engine's own clock in the
  shared Go core, every client shows the same behaviour: the TUI (`T` to cycle),
  the phone web remote (a Sleep button), and native controls in the macOS, iOS,
  Android (phone + TV), Windows, GNOME and KDE apps. Also reachable over the
  control API (`POST /sleep`) and the SDK.
- **Perceptual volume taper**: the volume control now follows a cubic (perceptual)
  curve instead of a linear one, so the slider feels natural across its whole
  range instead of jumping to near-full loudness in the bottom third. The public
  0–1 volume API is unchanged, so every client inherits the fix with no UI work.
- **Anti-click micro-fades**: a ~12 ms ramp is applied after a playback
  discontinuity (track start, resume, seek/scrub) to eliminate the click/pop that
  cutting into a fresh waveform used to produce. Pure core polish; all clients.

### Fixed
- **ReplayGain with gapless**: after a gapless track change the engine kept
  applying the *previous* track's ReplayGain, so every gaplessly-advanced track
  played at the wrong loudness. The per-track gain is now recomputed on the swap.
- **ReplayGain toggled mid-track**: enabling ReplayGain during playback now takes
  effect immediately instead of only on the next track.
- **Shuffle/repeat vs. gapless preload (TUI)**: toggling shuffle or repeat after
  the next track had already been preloaded could desync the queue pointer from
  the audio (footer/now-playing/lyrics/MPRIS showed a different track than was
  playing). The finish handler now advances deterministically to the preloaded
  track, and toggling shuffle/repeat invalidates and re-issues the preload.
- **Connect remote auto-advance (mobile)**: when playback was routed to another
  device, a track ending was only observed by the status poller, which never
  fired the auto-advance — so remote playback halted after each track. The poller
  now detects the track-end transition and advances, matching the desktop engine.
- **Crash/data race in device discovery (macOS/GNOME/KDE/Windows)**: the shared
  control-server pointer was read without its lock while the settings toggles
  could null it, a data race that could nil-dereference and crash the GUI across
  the cgo boundary. The read is now taken under the lock. Same unlocked read fixed
  in the mobile discovery path.
- **Empty device picker on discovery error**: a transient/partial LAN discovery
  error discarded the manually-configured (VPN/Tailscale) peers too, leaving the
  picker empty. Configured peers are now always returned.
- **Redirect cap**: the Deezer HTTP client had its 10-redirect safety limit
  disabled by a custom redirect policy; the cap is restored so a misbehaving host
  can't loop until the timeout.
- **Discord RP hang**: the IPC handshake read had no deadline while holding the
  presence lock, so a stale/foreign `discord-ipc` socket could block shutdown. A
  read deadline is now set on the handshake.
- **Pairing code no longer accepted via query string** (control API): the 6-digit
  pairing credential is read from the request body only (matching the module's
  header/body-only policy), so it can't leak into proxy logs, history or Referer.
- **Crossfade allocation**: the crossfade path allocated a buffer on every
  realtime audio callback; it now reuses a scratch buffer to avoid RT-thread
  churn.
- **macOS**: switching accounts no longer stacks duplicate 0.4s polling timers or
  duplicate media-key handlers (Next/Prev used to jump two tracks after a switch).
- **iOS**: the app version was stuck at 1.5.1 in the committed Xcode project; it
  now tracks the release.
- **Android**: the Now-Playing heart now reflects the track's real favourite
  state on entry (instead of always empty), and the login WebView (phone + TV) is
  destroyed when its screen leaves composition to stop leaking the renderer.
- **Windows**: switching accounts while on Home now refreshes Home for the new
  account, and the login WebView2 is closed so it doesn't leak browser processes.
- **GNOME**: shuffle and repeat-all now actually work for local playback (they
  used to only light up the buttons); the Settings/device combo models no longer
  leak; the About/meson version is corrected.
- **KDE**: fixed two use-after-free crashes where the Settings update-check and
  the login ARL-verify could touch a dialog that had already been dismissed.

## [1.5.2]

### Added
- **Android TV**: a second Gradle flavor (`tv`, app id `fr.cyclooo.opendeezer.tv`)
  ships a D-pad-driven, 10-foot Compose UI on the leanback launcher. A
  Netflix/YouTube-style **left navigation rail** (Home / Search / Library /
  Settings) that expands with labels on focus; a cinematic **featured hero**;
  focusable poster shelves (Flow / Made-for-you / Charts / Albums / Playlists);
  album & playlist **detail** pages; a full **Settings** screen; and a now-playing
  bar with a progress bar and Material transport controls. Reuses the same engine,
  `AppViewModel` and `PlayerController` as the phone app; no `androidx.tv`
  dependency. Built with `assembleTvDebug` (phone app is `assembleMobileDebug`).
- **WebView sign-in on Android TV**: log in with your real Deezer account and the
  ARL is captured automatically — no token to type on a remote (manual-paste
  fallback kept).
- **Android remote settings** (phone + TV): Settings now has an *OpenDeezer
  Connect — make this device reachable* toggle (advertise as a Connect host, with
  the LAN address shown) and a *phone remote* toggle with QR + pairing code, plus
  a *play on another device* picker (discover / connect / disconnect). All persist
  and are re-applied after login.

### Fixed
- **Android audio settings now persist**: quality, ReplayGain, gapless and
  crossfade are saved to preferences and re-applied after login, so they no longer
  reset on relaunch (same fix as iOS in 1.5.1). Applies to the phone and TV apps.

## [1.5.1]

### Added
- **iOS app** (8th client): a native SwiftUI iPhone app — Apple-Music-style, with
  **Liquid Glass** (iOS 26, material fallback below), lock-screen controls, Home,
  browse/search, Connect and the phone remote. Built via a gomobile xcframework.
- **Update check**: every client checks GitHub for a newer release on launch and
  shows a dismissible "update available" notice + a "Check for updates" action.
  It only notifies and links the download — never installs anything.
- **Remote control in Settings**: the control API / phone remote is now editable
  in each desktop client's Settings (enable, LAN, token), on top of the env vars
  / config files. New engine API `DZControlConfigJSON` / `DZSetControlConfig`.

### Changed
- Reworded UI copy across all clients to be terser and more native (fewer
  marketing-y strings), and removed the "HiFi falls back to MP3" note from the
  quality options.

### Fixed
- **Home** now loads after login on GNOME/KDE (was empty when the sidebar's first
  row was current before sign-in).
- **Repeat/shuffle over OpenDeezer Connect** now take effect: the controller
  auto-advances when the remote finishes a track and applies repeat/shuffle.

## [1.5.0]

### Added
- **Home screen**: the GUIs now open on a native Home page instead of going
  straight to Liked Songs — a time-based greeting, quick-pick cards (Liked ·
  Flow · Charts · Podcasts), a "Top Tracks" rail and a "Your Playlists" rail.
  Backed by a new engine aggregator (`DZHomeJSON` / gomobile `Home()`).

### Security
- **Continuous fuzzing**: native Go fuzz harnesses for the BF_CBC_STRIPE decrypt
  and FLAC decode paths, wired into CI via ClusterFuzzLite (OSS-Fuzz's engine).
  Added `SECURITY.md` (report to security@cyclooo.fr) + `docs/FUZZING.md`.

## [1.2.0]

### Changed
- **Native player bars**: the now-playing/transport bars now feel like real
  native audio players — native platform icons instead of text/emoji, with
  tooltips.
  - **KDE**: Breeze theme icons throughout (like → `emblem-favorite`, lyrics/
    artist/shuffle as icons, "Repeat: Off/All/One" text → a stateful repeat icon,
    📡 → `network-wireless`, "Vol" → a volume icon), and the explicit emoji → a
    small "E" badge.
  - **Windows**: a Groove-Music-style transport — cover + title/artist on the
    left, the controls centred with play/pause as a filled accent circle and the
    seek bar + times directly under it, and lyrics/artist/connect/volume on the
    right (Repeat/Lyrics/Artist now Segoe Fluent icons).
  - **GNOME**: already native; added the missing transport tooltips.

## [1.0.2]

### Added
- **Public Go SDK**: the engine is now a public library you can build on —
  `sdk/deezer` (Deezer API + track decode/download), `sdk/connect` (OpenDeezer
  Connect LAN discovery + drive/host a device), `sdk/control` (control server +
  client and phone web remote), and `sdk/player` (in-process playback, cgo).
  Symmetric in/out APIs, runnable `examples/`, and full docs in `sdk/README.md`.

## [1.0.1]

### Added
- **Phone web remote**: control playback from your phone's browser on the same
  Wi-Fi, paired with a QR + 6-digit code. Opt-in, LAN-only; transport +
  now-playing (play/pause, prev/next, seek, volume, repeat, shuffle). On every
  client (TUI + all GUIs).

### Fixed
- **OpenDeezer Connect — disconnect**: disconnecting a device now stops playback
  on it instead of leaving it playing unattended.
- **OpenDeezer Connect — Artist/Lyrics**: now resolve to the track actually
  playing on the connected device (previously showed the wrong track, or nothing).
- **OpenDeezer Connect — repeat/shuffle**: changes are now forwarded to the
  connected device.
- **Podcasts**: playing an episode after a song now shows the episode's
  now-playing info (title / show / artwork) instead of the previous track's.

## [0.6.0]

### Added
- **Premium-only enforcement**: Free accounts are now blocked behind a clear
  "account not supported — subscribe to Deezer Premium" message (TUI + all GUIs).
- **Explicit "E" badge** on tracks across every list (TUI + all GUIs), parsed
  from Deezer's explicit-content flag.
- **Re-login / switch account** on demand in all four GUIs.

### Changed
- **macOS GUI audio backend → oto**: malgo's CoreAudio callback was unreliable
  inside the c-archive GUI (choppy MP3/FLAC); the macOS GUI now uses oto (smooth).
  Output-device selection is malgo-only, so it's unavailable in the macOS GUI;
  the TUI and GNOME/KDE/Windows keep it.
- Playback now buffers the full track + prebuffers ~2s before starting, fixing
  the choppy intro / streaming glitches.

### Fixed
- **KDE login**: the Deezer web login runs in a separate `opendeezer-login`
  helper process (QtWebEngine out-of-process), so it works in the dlopen'd
  unified launcher and can't crash the app (manual ARL remains a fallback).

## [0.5.0]

### Fixed
- **macOS GUI choppy audio**: malgo's CoreAudio period defaulted to ~10ms, so Go
  GC pauses in the GUI process delayed the realtime audio callback and underran
  the device. Use a larger device period (~400ms) so playback coasts through GC
  pauses. (Confirmed fixed on macOS.)
- **KDE login web view**: clicking "Log in with Deezer" closed the window —
  QtWebEngine's GPU process crashes on Wayland/KDE. Force software GPU
  (`QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu`) so the login web view starts; the
  view also no longer collapses to 0px. Added a File → "Log in / Switch account…"
  action to reach login when already signed in. Manual ARL remains a fallback.

## [0.4.1]

### Fixed
- **Choppy audio** (reported on macOS): the PCM ring did a full-buffer memmove
  under its lock on every audio callback, starving the decoder and underrunning
  the buffer. Replaced with a true circular buffer + a lock-free (atomic) audio
  callback, with ~4s of buffer headroom.
- **KDE login window never appeared**: `startLogin()` ran inside the MainWindow
  constructor and exec'd the modal login dialog (a nested event loop) before the
  window was shown, blocking construction. It now runs after the event loop starts.

## [0.4.0]

### Added
- **One-click login**: each GUI embeds a Deezer web view (WKWebView / WebKitGTK /
  QtWebEngine / WebView2) that captures the `arl` cookie after sign-in — no more
  pasting an ARL by hand (manual entry kept as a fallback).
- **Library editing**: like/unlike tracks; add/remove playlist tracks; create,
  rename and delete playlists. (gw `favorite_song.*` / `playlist.*`.)
- **Deezer Flow** — personalized endless stream.
- **Podcasts** — search shows, list episodes, play (plain/unencrypted stream).
- **Artist pages** surfaced from search/charts; **charts** now show albums,
  artists and playlists (not just tracks); search returns artists.
- **New audio engine (malgo / miniaudio)**: streaming buffer (faster start),
  **output-device selection**, **gapless** transitions, **crossfade**
  (experimental), seek and ReplayGain. Replaces oto (now cgo on every platform).
- New C API: write ops, `DZFlowJSON`, podcast + audio-device + gapless/crossfade
  exports; `DZSearchJSON` now includes artists.

### Notes
- Output-device selection required the audio-backend swap to malgo; playback
  paths are runtime-tested by users (CI compiles all platforms incl. cgo).
- Packaging: AUR, Flatpak and winget manifests added (alongside Homebrew).

## [0.3.0]

### Added
- **Shared playback queue** (`internal/queue`): shuffle / repeat (off·all·one) /
  prev-history are now defined once and unit-tested, used by the TUI and exposed
  for frontends instead of being re-implemented per UI.
- **Account tier detection**: login now parses the plan name and HQ/HiFi
  entitlements. The TUI shows "Logged in as <name> · <offer>" and warns when the
  selected quality exceeds the plan. New C API: `DZAccountJSON`.
- **Expired-ARL handling**: `deezer.ErrARLExpired` distinguishes a dead cookie
  from a network error, with a clear re-login prompt in the TUI.
- **Charts**: global top tracks / albums / artists / playlists via REST `/chart`.
  TUI menu entry + `DZChartsJSON`.
- **Artist profiles**: top tracks, discography and related artists via REST
  `/artist/*`. Artist results in search; `DZArtistTopJSON` / `DZArtistProfileJSON`.
- **Lyrics** (synced when available) via `song.getLyrics`. TUI lyrics screen
  (key `l`) that auto-scrolls/highlights with playback; `DZLyricsJSON`.
- **ReplayGain** loudness normalization (attenuate-only) using the track GAIN
  field. Toggle `R` in the TUI; `DZSetReplayGain` / `DZReplayGain`.
- **Resume playback**: the last track + position is saved and offered as a
  "Resume" entry on the home screen.
- **Queue view** (key `u`) and **Help screen** (key `?`).
- **Vim keys**: `j`/`k` move, `g`/`G` jump to top/bottom.
- **Themes**: cycle color schemes with `t` (deezer · ocean · sunset · mono · matrix).
- **Podcast-ready playback**: the player can play plain (unencrypted) CDN streams.
- **Leveled file logging** (`internal/log`), level via `$OPENDEEZER_LOG`, written
  to `opendeezer.log` (never stdout, so the TUI is unaffected).
- **CI**: build · vet · `go test -race` + coverage · golangci-lint · govulncheck,
  plus Dependabot for Go modules and GitHub Actions.

### Notes
- Fuzzy search was already provided by the Bubbles list default filter (`/`).
- Native GUI wiring for the new C API functions (Swift/Qt/GTK/WinUI) is pending.

## [0.2.0]
- 6 clients (TUI + macOS/GNOME/KDE/unified-Linux/Windows GUIs), unified Linux
  launcher, HiFi/FLAC, OS media controls, settings, output info, seek/quality keys.
