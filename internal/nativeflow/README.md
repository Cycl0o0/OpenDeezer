# Native Flow sessions

Call `DZFlowSessionJSON(listener, request)` in the desktop C archive or
`FlowSessionJSON(listener, request)` in the mobile binding on a worker thread.
Capture `DZListenerKey()` or `LibraryListener()` when opening the view. Keep the key
and the native login generation with the response. Release desktop replies
with `DZFree`. Handles are local to the current process. Discard replies for
a different listener, view generation or handle, even after a same-account login.

## Preview and playback

The second argument is a JSON object. Start with `{"action":"start"}`. An
`ok` reply includes `handle` and `tracks` in the same format as the ordinary
Flow call. One preview can coexist with one playing mix. Starting another
preview supersedes the earlier preview. Ignore late replies and close unused
handles. Browsing and discovering settings never starts playback.

Supply the handle from the relevant view for **every** subsequent command.
Use the listener captured with it. For example, on an explicit play gesture
read the local queue version and send the following command off the UI thread.

    {"action":"activate","handle":"…","version":17,"index":0}

Activation checks the expected version and installs the full preview at the
zero-based index in one step. On `ok`, retain the returned `version` and handle,
adopt the queue, then use the normal play path for that row. Skip the usual
full queue setter. A second set, including one with identical IDs, invalidates
continuation. Cursor synchronization is safe. Remote playback cannot be activated.

When at most three rows including the current song remain in linear mode,
send `{"action":"next","handle":"…","version":18}` once with the version
from the last activation or refill. The engine checks both before and after the
request and **already appends** the returned tracks. On `ok`, adopt the usual
queue snapshot with its current cursor. Never append a second time. Compare
the returned version with the snapshot before applying a delta. When a later
edit wins, adopt the newer snapshot and retire the handle. Refilling never
starts playback. A user stop or a new selection must win over a late reply.
Use the player's existing finish and preload logic.

- `paused` means shuffle, repeat or an earlier position. Retry at the next
  eligible transition. A page received during a pause is kept for that mix.
- `busy` means another request of this kind is running. Avoid polling in a loop.
- `empty` ends continuation after an empty or duplicate-only run. `unavailable`
  is a failed read. Preserve the playable queue and avoid automatic retries.
- `changed` or `listener` invalidates this operation. Drop the stale selection.
  `invalid` rejects a bad request. Ignore unsuccessful payloads.
- `{"action":"close","handle":"…"}` releases a session without stopping or
  clearing audio. Close a preview on dismissal and the active handle when
  leaving its queue. Closing either leaves the other alone.

## Choices and preferences

- `tuners` returns `tuners` with `id` and `title`. An absent list means no named
  choices. `partial` still includes usable choices. Display only returned titles.
- `tune` with `"tuner":"…"` starts a fresh preview using one discovered ID.
  Use its new handle for activation. A group ID is never a tuner.
- `settings` with `tuner` reads both sections without starting a mix.
  `settings` uses the Go snapshot's exact keys `Customizable`, `Considered` and `Excluded`.
  Groups contain `ID`, `Title`, `Enabled` and `Edited`. Treat absent arrays as empty.
  When the mix is editable and at least one group was edited, offer reset.
- `reset` requires the reviewed `tuner` and `"confirmed":true`. Each reset
  consumes the last settings review. Successful reset includes verification
  of both sections. Read settings again to refresh the screen.
- Select a song locally by string ID. Only IDs returned in this mix are eligible.
  After explicit confirmation send `ban` or `allow` with `track` and
  `"confirmed":true`. This affects recommendations, preserving likes and queue.
  For example, `{"action":"ban","handle":"…","track":"31","confirmed":true}`.

Keep confirmation separate from selection. Disable further submissions while
waiting. Only `ok` acknowledges a preference change. A missing reply,
`unconfirmed`, `changed` or `listener` after submission can hide an applied
write. Never replay it automatically. Redraw only for the original listener.

## Tune my recommendations

Use `DZRecommendationsJSON(listener, request)` on desktop (release with
`DZFree`) or `RecommendationsJSON(listener, request)` on mobile. Capture the
local library listener key as above. Call on a worker and ignore late replies
after dismissal, tab change, or login. This view does not require a Flow
preview and never replaces or edits playback.

- Open with `{"action":"open","tab":"includedArtists"}`. Other tabs are
  `excludedArtists` and `excludedTracks`. Opening replaces the prior review.
- An `ok` page has an opaque `handle`, ordered `items` (possibly empty), optional
  `estimatedCount`, and `more` (absent means false). Rows have string `id`,
  `name`, nullable `banned` and optional `artist`, `album`, `favoritedAt`, `bannedAt`.
  Only show a control when the row supplies `action` (`ban` or `allow`).
  Unknown or conflicting flags for the same ID on this page leave every
  occurrence read-only, even if an unnamed row was omitted. Keep repeated
  rows in order. Never infer the action from the tab. Display text as plain text.
- For another page send `{"action":"next","tab":"includedArtists","handle":"…"}`
  only when more is true. Replace the old page and its handle. Preserve the
  full title and the displayed occurrence when asking for confirmation.
- After explicit confirmation send the exact row action, ID, tab and handle,
  for example `{"action":"allow","tab":"excludedTracks","handle":"…","id":"7","confirmed":true}`.
  A write consumes the page before I/O. On `ok` reopen the tab. On `unconfirmed`
  ask the listener to check the list again. Never retry a write automatically.
  Track exclusion from a playing mix remains in FlowSessionJSON.
- On dismissal use `{"action":"close","tab":"includedArtists","handle":"…"}`.
  `stale` means the page was consumed or superseded. Discard `listener` replies.
  `invalid` indicates an unsupported command or unsafe selection. `failed`
  means the read failed. `busy` means a write is still being acknowledged.
