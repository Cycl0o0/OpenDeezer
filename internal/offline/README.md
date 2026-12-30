# Offline collections in native clients

Capture `DZOfflineListenerKey()` or `OfflineListenerKey()` with the screen. A blank key means
there is no verified owner. Use this key only for offline collections.
Pass the captured value to `DZOfflineCollectionsJSON(listener, request)` or
`OfflineCollectionsJSON(listener, request)`. Release both returned C strings with
`DZFree`. Run commands off the UI thread, including local list and removal.
Discard replies after navigation, login or profile change. A job survives
screen changes. Reattach with status and verify its source before approval.

1. `{"action":"list"}` returns `status: ok` and `collections` in saved order.
   Each collection has kind, id, title, optional cover and ordered tracks.
   Keep repeated songs. Only play rows with positive bytes. Missing or zero
   bytes means pending. The title, artist, durationMs and optional cover
   are local metadata. A cover reference may need the image cache.
2. `{"action":"prepare","kind":"playlist","id":"51","title":"Road","cover":""}`
   starts an estimate and returns an opaque job. Use album or playlist with
   a decimal ID, or liked with the ID omitted. Repeat prepare to refresh a
   saved list or recover after restart. Keep one job per engine.
3. Poll `{"action":"status","job":"…"}` while status is estimate or download.
   Omit job on reopening to discover the current job or idle. At ready,
   present estimate.required and estimate.available in bytes, counts
   (rows, cached, missing) and skipped track IDs before asking permission.
   When required exceeds available, disable Start and cancel the quote.
4. Only on approval send `{"action":"start","job":"…"}`. Poll progress.phase,
   trackId, total, completed, skipped, estimated, downloaded and inFlight.
   Track counts are distinct within the phase. downloaded excludes inFlight.
   At complete, reload the saved rows. Skipped and interrupted songs may
   still need repair. Never automatically repeat a failed command.
5. `{"action":"cancel","job":"…"}` cancels a quote or a transfer. After
   publication, completed songs remain playable. To release collection
   ownership, send `{"action":"forget","kind":"playlist","id":"51"}` using
   the saved ID. Shared pins and separate downloads survive.

Handle invalid, listener, disabled, busy, stale and offline locally. Worker
terminal codes are complete, cancelled, changed, size, transfer, full, busy, unavailable, network, failed. No error contains a media URL.
A verified cold offline launch permits list and forget only. Logout, Family
switches, cache replacement and clearing revoke pending confirmation tokens.

### Mobile collection network policy

Report `SetCollectionNetwork(allowed, metered)` before enabling Save and
serialize subsequent preference and active-route updates. The default allows
transfers for existing callers. Resolve the Wi-Fi-only preference in the app.
A blocked route returns `offline` for prepare and interrupts running work.
Local list and forget still work. Moving onto a permitted metered route ends
any pending or active unmetered job with `changed`. An old start token becomes
stale. Re-estimate on explicit retry. The ready reply carries `metered: true`
when priced on a metered network. Use it with estimate.required to warn
before approval. Repeated identical callbacks leave a valid job alone.
The same callback gates DownloadForOffline, DownloadTrack and album and
playlist file exports. Interrupted single saves report code `network_policy`.
Batch replies retain completed paths and report interruption in `error`.
Already cached tracks can still be pinned locally. The app must warn before
starting a large metered export and recheck the route after confirmation.
A callback never retries cancelled work. Playback quality uses SetQuality
separately. Completed audio is kept even if optional artwork or title lookup is interrupted.

For a prompt followed by asynchronous file staging, use
`UpdateDownloadNetwork(allowed, metered, routeChanged)` instead of the void
setter. Capture its returned revision and `LibraryListener()` **before** the
prompt. Pass those original values to
`DownloadApproved(kind, id, dir, listener, revision)` with kind `pin`, `track`,
`album` or `playlist`. Signal a replacement default route even at equal cost.
Duplicate callbacks for the same path use routeChanged=false. Never refresh
a pending prompt's revision or fall back to the legacy exports on rejection.
The admission check and capture of the cancellation context share the policy
lock. Neither the native monitor nor that lock is held during the transfer.
