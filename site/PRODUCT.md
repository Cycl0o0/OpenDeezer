# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Stack

Astro, static output, in `site/` of the Cycl0o0/OpenDeezer repository, built and
published by a GitHub Actions workflow to GitHub Pages
(`https://cycl0o0.github.io/OpenDeezer/`, so pages live under the `/OpenDeezer/`
base path). Chosen by the user. The former site at opendeezer.org (hand-edited
HTML on a VPS, never in git) is offline: the domain is on registrar `clientHold`
and the server does not answer. Pointing opendeezer.org at GitHub Pages is an
open decision for after the hold is lifted.

## Users

Two audiences, weighted equally:

- **Listeners.** People who use Deezer (free or paid) and want an open-source
  client for the device in front of them: a terminal, a Mac, a Linux desktop
  (GNOME or KDE), Windows, an Android phone or TV, an iPhone. Their job: find out
  what OpenDeezer does and whether it fits their account, then get it installed
  for their platform, from a direct download or a package manager.
- **Developers and tinkerers.** People who want to build on the engine: the
  public Go SDK, the local HTTP control API, the MCP server for AI agents, the
  Discord presence, OpenDeezer Connect between devices. Their job: judge what
  the engine exposes and find the docs and source.

## Product Purpose

OpenDeezer is an open-source client for Deezer by Cycl0o0 ("an open-source
reimplementation of Deezer"). You sign in with your own Deezer account; every
track is streamed in, decrypted, decoded and played locally. One Go engine does
the whole streaming path (login, decrypt, decode, playback), and a native
front-end sits on top of it on each platform. Success for the site: a listener
leaves with the right build installed for their device, and a developer leaves
knowing what the SDK and control API can do and where the source is.

## Positioning

Native everywhere, and free in both senses:

- **Native on every platform from one engine.** Eight real native clients share
  one Go engine: Terminal (Go, Bubble Tea), macOS (SwiftUI), Linux unified
  (picks GTK4 or Qt6 by desktop), GNOME (GTK4, libadwaita), KDE (Qt6, Breeze),
  Windows (WinUI 3, .NET 8), Android phone + Android TV (Kotlin, Compose), iOS
  (SwiftUI). OpenDeezer Connect hands playback between them on a LAN.
- **Free and respectful.** AGPL-3.0, the ARL never leaves the user's machine
  except in requests to Deezer, no telemetry of its own, the Android login page
  blocks the ad and tracking services Deezer's page loads, and the Android build
  is reproducible for F-Droid.

## Operating Context

- Requires a Deezer account. A free account streams the full library at 128
  kbps (ad-supported, like Deezer's web player); a paid plan unlocks MP3 320,
  FLAC (HiFi) and downloads. A track with no full-length source for the account
  falls back to Deezer's 30-second preview, marked as such.
- Sign-in: the GUIs embed Deezer's login page and capture the ARL (session
  cookie) automatically; pasting an ARL by hand also works. The TUI uses an ARL.
- Distribution (v3.2.1, December 2026): GitHub Releases assets for every client
  (TUI binaries for linux/darwin amd64+arm64 and windows amd64; macOS universal
  zip, notarized; GNOME, KDE and unified Linux for x86_64 + aarch64; Windows x64
  zip; Android phone + TV APKs, universal and per-ABI; unsigned iOS IPA), plus
  Homebrew tap (`Cycl0o0/tap/opendeezer`), AUR (`opendeezer`), Scoop bucket
  (Cycl0o0/scoop-bucket), WinGet (`Cycl0o0.OpenDeezer`). F-Droid inclusion and
  the Snap Store are pending. Package managers ship the TUI.
- Legal reality the site must keep: it reaches Deezer the unofficial way, which
  almost certainly breaks Deezer's terms for third-party apps; personal and
  educational use, own account, own risk; not affiliated with Deezer.

## Capabilities and Constraints

- Browse: liked songs, playlists, search (tracks, artists, albums, playlists),
  charts, artist pages, synced lyrics, Deezer Flow, podcasts, home screen.
- Library editing: like/unlike, add to playlist, create/rename/delete
  playlists; Deezer Family profile switching (engine, Windows picker).
- Playback: Normal/High/HiFi (FLAC), downloads (paid plans), offline cache,
  Up Next queue editor, gapless, crossfade, ReplayGain, sleep timer, output
  device choice, OS media controls (MPRIS, Now Playing, SMTC, Android/iOS lock
  screen), skips tracks Deezer can no longer play.
- Connect and automation: OpenDeezer Connect (cast between devices on a LAN),
  phone web remote, local HTTP control API, MCP server, Discord Rich Presence,
  Go SDK (`sdk/`: deezer, connect, control, player).
- Seven languages in every client: English, 简体中文, हिन्दी, Español, Français,
  العربية (right-to-left), Русский.
- Open decision: the site's own language(s). English first; localizing the site
  is undecided.
- Download links must use `releases/latest/download/<asset>` so a release never
  needs a site edit, with the asset names listed above.

## Brand Commitments

- Name **OpenDeezer**, author **Cycl0o0**. It is the author's own project:
  never call it a port, and never mention DiizerU, Wii U or "cyclolysis".
- Every surface states plainly that OpenDeezer is not affiliated with Deezer.
- Existing assets: the app icon `assets/icon.png` (and `assets/OpenDeezer.icns`);
  the native apps use Deezer's violet `#A238FF` as their single accent.
- Voice, from the README: plain, direct, candid about limits and the legal grey
  zone; no hype.

## Evidence on Hand

- Real: eight clients and their stacks, seven languages, the feature list
  above, release assets and checksums, Android phone screenshots in
  `fastlane/metadata/android/en-US/images/phoneScreenshots/` (home, search, now
  playing), the AGPL-3.0 license, the privacy policy (`PRIVACY.md`), an F-Droid
  volunteer review that independently verified the reproducible Android build.
- Absent, never to be invented: user or download counts, star counts,
  testimonials, press, ratings, benchmarks, desktop screenshots (none exist in
  the repo yet).

## Product Principles

1. Truth over persuasion: say what it does, what it needs (a Deezer account),
   and where it stands legally, in the README's plain voice.
2. Every platform is first-class: no client is presented as the "real" one.
3. The user's account and data stay theirs; say so concretely, not with slogans.
4. Getting it installed is the main job: the right build for your device should
   be one step away, with checksums and package managers for those who want them.
5. The engine is open: developers get a straight path to the SDK, the control
   API and the source.

## Accessibility & Inclusion

The apps ship in seven languages including right-to-left Arabic; whatever the
site does, it must not block a reader of any of them from finding their
download.
