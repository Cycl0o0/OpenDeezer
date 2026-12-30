# File downloads from native clients

Desktop calls `DZFileExportsJSON(listener, request)` and frees the result with
`DZFree`. Mobile calls `FileExportsJSON(listener, request)`. Use the listener
from `DZListenerKey()` or `LibraryListener()` captured when the view opened.
These jobs write ordinary audio files. Offline collections use a separate API.

Call off the UI thread. Start with `{"action":"list"}` and keep the returned
`scope` with that view, including every open draft. Send it back on polls and
all other actions. On listener change, discard old views and late responses.
Reopening starts with a new list. Poll at most twice a second while visible.
Missing jobs or rows arrays mean empty. IDs are strings.

Example enqueue after an explicit confirmation:

```json
{"action":"enqueue","scope":"<scope>","kind":"album","id":"7","quality":1,"pattern":"{artist}/{album}/{number} {title}","metadata":true,"lyrics":true,"replace":false,"revision":12}
```

- Kind is track, album or playlist. Directory defaults to the configured download
  folder. Supply an absolute writable local directory in `directory` when needed.
  Keep any sandbox grant open through completion. Content URIs require staging.
- Quality 0, 1 and 2 request MP3 128, MP3 320 and FLAC. Omission inherits
  playback when queued. Pattern defaults to the current flat naming convention.
  Metadata and lyrics are opt-in. Existing files are kept unless the listener
  explicitly chooses replacement. Keeping files requires hard-link support.
- On mobile capture the revision from UpdateDownloadNetwork **before** showing
  the approval prompt for each enqueue or retry. Apply the same restrictions
  and metered warnings as individual downloads. Pass the original revision.
  A network change can cancel running and waiting jobs. Never retry automatically.
- Success returns status ok, scope and job. After losing an enqueue response,
  read the queue before offering another submission.
- List returns jobs with job, kind, id, directory, quality, state, count, completed,
  failed and optional code. States are queued, running, completed, failed and
  canceled. Count is zero until listing succeeds. Completed includes skipped files.
- `{"action":"rows","scope":"<scope>","job":"1","offset":0}` returns that
  job and up to 100 rows starting at a zero-based offset. Each has one-based
  index, id, title, state, bytes, total (zero when unknown), optional path and
  code. Key rows by job and index. Retry keeps positions even for repeats.
- Send action cancel, retry or remove with scope and job. Retry needs a fresh
  mobile approval. Cancel can take time to settle. Remove dismisses a settled
  entry and leaves files in place. History is in memory only.
- Status listener clears stale UI. network_policy needs a fresh mobile decision.
  changed means reread the job list. Other statuses are invalid, premium, full
  and rejected. Failure codes are premium, preview, permission, canceled and
  failed. Translate codes locally. No transport error text crosses this boundary.
