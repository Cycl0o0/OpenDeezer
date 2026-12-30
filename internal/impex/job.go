package impex

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// Status is the polled state of one import or restore. Error is a code, or
// empty. Rows and misses are filled when the phase is ready, done, or error.
// During resolve, Matched and Unmatched are the counts and the slices are empty.
type Status struct {
	Gen        int64            `json:"gen"`
	Kind       string           `json:"kind"`
	Phase      string           `json:"phase"`
	Name       string           `json:"name,omitempty"`
	Done       int              `json:"done"`
	Total      int              `json:"total"`
	Matched    int              `json:"matched"`
	Unmatched  int              `json:"unmatched"`
	Rows       []Line           `json:"rows"`
	Misses     []Line           `json:"misses"`
	Playlists  []BackupPlaylist `json:"playlists"`
	Error      string           `json:"error"`
	PlaylistID string           `json:"playlistId,omitempty"`
}

// JSON encodes a status. A marshal failure is the failed code.
func (s Status) JSON() string {
	s.Rows = nonNilLines(s.Rows)
	s.Misses = nonNilLines(s.Misses)
	if s.Playlists == nil {
		s.Playlists = []BackupPlaylist{}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return ErrorJSON("failed")
	}
	return string(b)
}

// CommitJSON is the status after a commit, or {"error":code} when the commit
// did not change the job. A stale generation is the latter, so it cannot mark
// the preview that replaced it.
func CommitJSON(st Status, err error) string {
	if err != nil && st.Gen == 0 {
		return ErrorJSON(CodeOf(err))
	}
	if err != nil && st.Phase != "error" && st.Phase != "done" {
		return ErrorJSON(CodeOf(err))
	}
	return st.JSON()
}

func nonNilLines(in []Line) []Line {
	if in == nil {
		return []Line{}
	}
	return in
}

// Job is one preview. A new preview replaces it. Commit writes only when the
// generation and the account token still match, and only after the phase is
// ready. A failed write leaves the rows in the status.
type Job struct {
	op sync.Mutex
	mu sync.Mutex

	gen    int64
	token  string
	cancel context.CancelFunc

	kind       string
	phase      string
	name       string
	done       int
	total      int
	matched    int
	unmatched  int
	rows       []Line
	misses     []Line
	playlists  []BackupPlaylist
	errCode    string
	playlistID string

	likes  []BackupTrack
	likeAt int
	plAt   int
}

// NewJob is an idle preview.
func NewJob() *Job {
	return &Job{phase: "idle"}
}

// BeginImport starts resolving rows on another goroutine. token is the
// account that previewed. The returned generation is the only one Commit
// will write.
func (j *Job) BeginImport(rows []Row, name, token string, r Resolver) int64 {
	j.op.Lock()
	rows = append([]Row(nil), rows...)
	j.mu.Lock()
	ctx, gen := j.bump("import", token)
	j.name = strings.TrimSpace(name)
	j.total = len(rows)
	j.phase = "resolve"
	j.mu.Unlock()
	j.op.Unlock()
	go j.resolve(ctx, gen, rows, r)
	return gen
}

// BeginRestore stores a plan. There is no lookup. The phase is ready.
func (j *Job) BeginRestore(plan RestorePlan, token string) int64 {
	j.op.Lock()
	defer j.op.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	_, gen := j.bump("restore", token)
	j.phase = "ready"
	j.likes = append([]BackupTrack(nil), plan.Likes...)
	j.playlists = append([]BackupPlaylist(nil), plan.Playlists...)
	j.rows = backupLines(plan.Likes)
	j.misses = append([]Line(nil), plan.Unmatched...)
	j.matched = len(plan.Likes) + playlistTrackCount(plan.Playlists)
	j.unmatched = len(plan.Unmatched)
	j.total = j.matched + j.unmatched
	j.done = j.total
	return gen
}

// bump replaces the preview. The caller holds mu.
func (j *Job) bump(kind, token string) (context.Context, int64) {
	if j.cancel != nil {
		j.cancel()
		j.cancel = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel = cancel
	j.gen++
	j.token = token
	j.kind = kind
	j.phase = "idle"
	j.name = ""
	j.done = 0
	j.total = 0
	j.matched = 0
	j.unmatched = 0
	j.rows = nil
	j.misses = nil
	j.playlists = nil
	j.errCode = ""
	j.playlistID = ""
	j.likes = nil
	j.likeAt = 0
	j.plAt = 0
	return ctx, j.gen
}

func (j *Job) resolve(ctx context.Context, gen int64, rows []Row, r Resolver) {
	prev, err := ResolveRows(ctx, r, rows, func(i, total int, ok bool) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.gen != gen {
			return
		}
		j.done = i
		j.total = total
		if ok {
			j.matched++
		} else {
			j.unmatched++
		}
	})
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.gen != gen {
		return
	}
	if err != nil {
		j.phase = "error"
		j.errCode = CodeOf(err)
		j.rows = linesFromTracks(prev.Matched)
		j.misses = linesFromRows(prev.Unmatched)
		j.matched = len(j.rows)
		j.unmatched = len(j.misses)
		return
	}
	j.phase = "ready"
	j.done = j.total
	j.rows = linesFromTracks(prev.Matched)
	j.misses = linesFromRows(prev.Unmatched)
	j.matched = len(j.rows)
	j.unmatched = len(j.misses)
}

// Status is a copy of the current preview.
func (j *Job) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.snapshot()
}

func (j *Job) snapshot() Status {
	return Status{
		Gen:        j.gen,
		Kind:       j.kind,
		Phase:      j.phase,
		Name:       j.name,
		Done:       j.done,
		Total:      j.total,
		Matched:    j.matched,
		Unmatched:  j.unmatched,
		Rows:       append([]Line{}, j.rows...),
		Misses:     append([]Line{}, j.misses...),
		Playlists:  append([]BackupPlaylist{}, j.playlists...),
		Error:      j.errCode,
		PlaylistID: j.playlistID,
	}
}

// CommitImport creates the playlist for this generation and token. A stale
// generation does not write and does not change the job. Zero matches do not
// write. A failed create leaves the rows and sets error to failed.
func (j *Job) CommitImport(title, token string, gen int64, pc PlaylistCreator) (Status, error) {
	j.op.Lock()
	defer j.op.Unlock()
	j.mu.Lock()
	if j.gen != gen {
		j.mu.Unlock()
		return Status{}, &Error{Code: "not_ready"}
	}
	if token == "" || token != j.token {
		j.mu.Unlock()
		return Status{}, &Error{Code: "profile"}
	}
	if j.kind != "import" || (j.phase != "ready" && (j.phase != "error" || j.errCode != "failed")) {
		st := j.snapshot()
		j.mu.Unlock()
		return st, &Error{Code: "not_ready"}
	}
	if j.playlistID != "" || j.phase == "done" {
		st := j.snapshot()
		j.mu.Unlock()
		return st, &Error{Code: "not_ready"}
	}
	ids := make([]string, len(j.rows))
	for i, row := range j.rows {
		ids[i] = row.ID
	}
	if strings.TrimSpace(title) == "" {
		title = j.name
	}
	j.phase = "commit"
	j.errCode = ""
	j.mu.Unlock()

	id, err := CommitPlaylist(pc, title, ids)

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.gen != gen {
		return Status{}, &Error{Code: "not_ready"}
	}
	if err != nil {
		j.phase = "error"
		j.errCode = CodeOf(err)
		return j.snapshot(), err
	}
	j.phase = "done"
	j.errCode = ""
	j.playlistID = id
	return j.snapshot(), nil
}

// CommitRestore writes the stored plan for this generation and token. A
// failure leaves the rows. The next commit of the same generation continues
// after the last item that was written.
func (j *Job) CommitRestore(token string, gen int64, w LibraryWriter) (Status, error) {
	j.op.Lock()
	defer j.op.Unlock()
	j.mu.Lock()
	if j.gen != gen {
		j.mu.Unlock()
		return Status{}, &Error{Code: "not_ready"}
	}
	if token == "" || token != j.token {
		j.mu.Unlock()
		return Status{}, &Error{Code: "profile"}
	}
	if j.kind != "restore" || (j.phase != "ready" && (j.phase != "error" || j.errCode != "failed")) {
		st := j.snapshot()
		j.mu.Unlock()
		return st, &Error{Code: "not_ready"}
	}
	if j.phase == "done" {
		st := j.snapshot()
		j.mu.Unlock()
		return st, &Error{Code: "not_ready"}
	}
	plan := RestorePlan{Likes: j.likes, Playlists: j.playlists}
	likeAt, plAt := j.likeAt, j.plAt
	j.phase = "commit"
	j.errCode = ""
	j.mu.Unlock()

	likeAt, plAt, err := CommitRestore(w, plan, likeAt, plAt)

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.gen != gen {
		return Status{}, &Error{Code: "not_ready"}
	}
	j.likeAt = likeAt
	j.plAt = plAt
	if err != nil {
		j.phase = "error"
		j.errCode = CodeOf(err)
		return j.snapshot(), err
	}
	j.phase = "done"
	j.errCode = ""
	return j.snapshot(), nil
}

func linesFromTracks(ts []deezer.Track) []Line {
	out := make([]Line, 0, len(ts))
	for _, t := range ts {
		out = append(out, Line{ID: t.ID, Title: t.Name, Artist: t.ArtistLine(), Album: t.AlbumName})
	}
	return out
}

func linesFromRows(rows []Row) []Line {
	out := make([]Line, 0, len(rows))
	for _, row := range rows {
		out = append(out, Line{Title: row.Title, Artist: row.Artist, Album: row.Album})
	}
	return out
}

func backupLines(ts []BackupTrack) []Line {
	out := make([]Line, 0, len(ts))
	for _, t := range ts {
		out = append(out, lineFromTrack(t))
	}
	return out
}

func playlistTrackCount(ps []BackupPlaylist) int {
	n := 0
	for _, p := range ps {
		n += len(p.Tracks)
	}
	return n
}
