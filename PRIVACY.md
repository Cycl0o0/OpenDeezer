# OpenDeezer Privacy Policy

Effective date: December 30, 2026

This policy applies to OpenDeezer applications and command-line tools published
from the official OpenDeezer repository. OpenDeezer is an independent,
open-source project and is not affiliated with or endorsed by Deezer.

## Summary

OpenDeezer does not operate an account service or analytics backend. The project
maintainers do not receive your Deezer credential, library, listening history,
searches, downloads, or playback activity through OpenDeezer. The application
processes this information on your device and communicates directly with the
services and devices described below.

OpenDeezer contains no advertising SDK, behavioral analytics, or automatic
crash-reporting SDK, and the project maintainers do not sell personal data.

## Information handled by the application

### Deezer session and account data

OpenDeezer uses your Deezer `arl` session cookie as a credential. Depending on
the client, you provide it directly or OpenDeezer captures it after you sign in
through an embedded Deezer web page. So that you remain signed in, the credential
is kept in the Keychain on macOS and iOS, in the Credential Manager on Windows and in
the keyring on Linux; on Android it is encrypted with a key from the Android Keystore.
Where a computer has no such store, it is kept in a file in the application's
configuration directory that only your user account can read. It is
sent to Deezer when needed to authenticate requests; it is not sent to the
OpenDeezer maintainers.

To provide its features, OpenDeezer requests and processes Deezer account,
library, search, playlist, playback, entitlement, and media information. Actions
such as editing a playlist, liking a track, or reporting playback are sent
directly to Deezer. Deezer's own terms and privacy policy apply to information
processed by Deezer and to the embedded sign-in page.

### Information stored locally

OpenDeezer may store the following on your device:

- your Deezer session credential;
- application preferences and optional remote-control credentials;
- listening history, kept separately for each Deezer account or Family profile;
- shows you follow in the terminal, episode positions and played markers in
  a local file per Family profile. Opening Latest episodes requests recent
  episodes for each followed show from Deezer. Unfollowing keeps your progress.
  Quit and remove the matching `podcasts-*.json` file to erase this library;
- the queue you left (songs and position), also kept per profile;
- your last 20 searches, also kept per profile. You can clear them on the search
  page;
- logs, artwork, and an encrypted media cache with a list of its song titles,
  which everyone using the same computer account shares;
- sessions paired with other OpenDeezer devices;
- if you enable ListenBrainz, your user token and up to 1,000
  pending listens with a token fingerprint to separate accounts;
- if you turn on Last.fm scrobbling, your Last.fm API key and shared secret,
  the session key and account name, and scrobbles waiting to be sent;
- tracks or episodes that you explicitly download, and the exports and backups of your
  library or listening history that you save to a file; and
- local device-discovery and connection settings.

These files remain on your device unless you place them in a synchronized
folder, back them up, or share them yourself. Desktop and terminal clients store
configuration under the platform's application-data or configuration directory,
commonly `~/.config/opendeezer` on Unix-like systems and
`%APPDATA%\opendeezer` on Windows.

### Update checks

OpenDeezer checks the public GitHub Releases API for new versions. This request
does not include your Deezer credential or library data. GitHub receives the
ordinary connection information associated with an HTTPS request, such as your
IP address and user agent, under GitHub's privacy policy.

### Optional integrations and local-network features

- If you configure Discord Rich Presence, OpenDeezer sends now-playing details
  such as track title, artist, playback state, and timestamps to the Discord
  client running on your device. Discord then processes that information under
  its own privacy policy.
- ListenBrainz is off by default. When you enable it, the
  player sends your token in the HTTPS authorization header and shares the
  artist, title and album for now playing. After half a song or four minutes,
  whichever comes first, it also sends the start time for your listening
  history. Your profile can make these details public. Songs lasting 30 seconds
  or less, previews and podcast episodes are excluded. Pending listens stay
  on disk for retry. The terminal flag `--private-listening` pauses both
  scrobblers, their queue retries and Discord presence for that run.
- Native Private listening stops sharing and retries in the current player.
  Other clients sharing the directory read the setting on launch.
  `listening.json` stores this switch, provider choices and hashes of the
  Deezer profile and provider identity (Last.fm name or ListenBrainz token).
- On iPhone, iPad, Android and Android TV, requesting an approval link
  contacts Last.fm with your API key and a signature computed on the device. The
  system browser receives the API key and a temporary request token. Last.fm
  handles your password. Checking approval exchanges that token for a session.
  Android excludes provider credentials, pending listens and sharing choices
  from its standard cloud backup and device transfer. On iPhone and iPad,
  the app marks those files, temporary writes and the engine log for exclusion
  from iOS backups. Your browser may keep the approval link in its history.
  If saving fails after approval, app credentials or an inactive session can
  remain on disk. Retry finishes saving locally without contacting Last.fm
  again for approval. Sharing stays disabled until setup succeeds.
  Disconnecting Last.fm deletes the local API credentials, session and pending
  listens. Revoke the grant on Last.fm as well if you want to end access there.
- With Last.fm enabled, the player sends the artist, title, album and length
  when a song starts. After you hear half the song or four minutes, whichever
  comes first, the player submits a listen with its start time too. Only the
  listen is queued for offline retry. It is off by default and OpenDeezer includes no Last.fm key. Previews and
  podcast episodes are never sent. Last.fm then processes that information
  under its own privacy policy.
- If you enable OpenDeezer Connect, the web remote, or LAN control, playback
  state and commands can be exchanged with devices on your local network. The
  feature may use an account proof, pairing code, or locally configured access
  token. It is disabled or restricted to the local device unless you enable
  broader access.
- When you enable Tailscale hosting, HTTPS certificate issuance publishes the
  full machine DNS name in public certificate transparency logs. The player
  checks socket peers with the local daemon. It holds controller grants in
  memory and uses a secure browser cookie for paired phones. The QR contains
  the HTTPS remote URL. The player stores an installation ID locally, and
  saved settings can contain device origins and controller IDs. A paired device sees
  what is playing. It sees your queue, your library or your listening history only if
  you allow that.
- If you turn on the search for players in your tailnet, which is off by default,
  OpenDeezer asks your own Tailscale devices whether they are players. It sends them no
  credential.
- With Android Auto, the names of your playlists and songs appear on the car's screen.
  What you ask for by voice is heard by the assistant of your phone, under its own
  privacy policy; OpenDeezer receives the words it understood.
- Your operating system, app store, package manager, or distribution platform
  may independently collect download, installation, or crash information under
  its own settings and privacy policy. OpenDeezer does not automatically send
  that information to the project maintainers.

## Retention and deletion

The OpenDeezer maintainers do not retain the application data described above
because they do not receive it. Local data remains until you clear it in the
application, sign out where that option is available, delete the OpenDeezer
configuration/application-data directory, and separately remove any media you
downloaded outside that directory. You can revoke the stored session by signing
out of Deezer sessions or changing the relevant Deezer account credentials.

Uninstalling a package may not remove configuration, caches, or downloaded
media; remove those files manually if you want them deleted.

## Security

Treat the Deezer `arl` value and OpenDeezer remote-control tokens like
passwords. OpenDeezer restricts sensitive configuration files with local file
permissions where the platform supports it, but anyone who can access your user
account or its files may be able to read them. Do not post credentials in bug
reports, screenshots, or logs.

## Changes and contact

Material changes to this policy will be published in this file with a revised
effective date. For privacy or security reports involving credentials or other
sensitive information, email `security@cyclooo.fr`. GitHub issues are public, so
never include a session cookie, password, access token, or other private
information in an issue.

For non-security questions, email `contact@cyclooo.fr` or open a GitHub issue.
