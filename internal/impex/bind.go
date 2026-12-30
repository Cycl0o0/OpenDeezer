package impex

import (
	"io"
	"os"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// OpenImport reads a playlist file. It does not start a preview. Any read or
// parse failure is bad_file, including a library backup handed to this path.
func OpenImport(path string) (string, []Row, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, &Error{Code: "bad_file"}
	}
	defer func() { _ = f.Close() }()
	name, rows, err := ParsePlaylist(f)
	if err != nil {
		return "", nil, &Error{Code: "bad_file"}
	}
	return name, rows, nil
}

// OpenRestore reads a library file and plans the write. It does not start a
// preview and it does not search. A file that is not a backup is bad_file.
func OpenRestore(path string) (RestorePlan, error) {
	f, err := os.Open(path)
	if err != nil {
		return RestorePlan{}, &Error{Code: "bad_file"}
	}
	defer func() { _ = f.Close() }()
	b, err := ReadBackup(f)
	if err != nil {
		return RestorePlan{}, &Error{Code: "bad_file"}
	}
	return PlanRestore(b), nil
}

// StartImport parses path and, only then, replaces this preview. A bad file
// or an empty token leaves the previous preview in place.
func (j *Job) StartImport(path, token string, r Resolver) (int64, error) {
	name, rows, err := OpenImport(path)
	if err != nil {
		return 0, err
	}
	if token == "" || r == nil {
		return 0, &Error{Code: "not_ready"}
	}
	return j.BeginImport(rows, name, token, r), nil
}

// StartRestore parses path and, only then, replaces this preview. A bad file
// or an empty token leaves the previous preview in place.
func (j *Job) StartRestore(path, token string) (int64, error) {
	plan, err := OpenRestore(path)
	if err != nil {
		return 0, err
	}
	if token == "" {
		return 0, &Error{Code: "not_ready"}
	}
	return j.BeginRestore(plan, token), nil
}

func likedTitle(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Liked Songs"
	}
	return name
}

func loadLikes(token string, load func() ([]deezer.Track, error), current func() string) ([]deezer.Track, error) {
	if token == "" || load == nil {
		return nil, &Error{Code: "not_ready"}
	}
	tracks, err := load()
	if err != nil {
		return nil, &Error{Code: CodeOf(err)}
	}
	if current != nil && current() != token {
		return nil, &Error{Code: "profile"}
	}
	return tracks, nil
}

// PublishLikes checks format before it reads the account, then replaces path
// only after a complete write. current is read again immediately before the
// bytes are written. A different account does not replace the file.
func PublishLikes(path, format, name, token string, load func() ([]deezer.Track, error), current func() string) (int, error) {
	exp, err := Exporter(format)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(path) == "" {
		return 0, &Error{Code: "bad_file"}
	}
	tracks, err := loadLikes(token, load, current)
	if err != nil {
		return 0, err
	}
	name = likedTitle(name)
	err = WriteAtomic(path, func(w io.Writer) error {
		if current != nil && current() != token {
			return &Error{Code: "profile"}
		}
		return exp(w, name, tracks)
	})
	if err != nil {
		return 0, err
	}
	return len(tracks), nil
}

// WriteLikes is PublishLikes for a writer that is already open, such as the
// terminal's standard output. Format is still checked before the account is read.
func WriteLikes(w io.Writer, format, name, token string, load func() ([]deezer.Track, error), current func() string) (int, error) {
	exp, err := Exporter(format)
	if err != nil {
		return 0, err
	}
	tracks, err := loadLikes(token, load, current)
	if err != nil {
		return 0, err
	}
	if current != nil && current() != token {
		return 0, &Error{Code: "profile"}
	}
	if err := exp(w, likedTitle(name), tracks); err != nil {
		return 0, &Error{Code: CodeOf(err)}
	}
	return len(tracks), nil
}

// PublishBackup reads the account, then replaces path only after a complete
// write. A failed page returns an error and leaves an existing file alone.
// current is read again immediately before the bytes are written.
func PublishBackup(path, token string, load func() (Backup, error), current func() string) (Backup, error) {
	if strings.TrimSpace(path) == "" {
		return Backup{}, &Error{Code: "bad_file"}
	}
	if token == "" || load == nil {
		return Backup{}, &Error{Code: "not_ready"}
	}
	b, err := load()
	if err != nil {
		return Backup{}, &Error{Code: CodeOf(err)}
	}
	if current != nil && current() != token {
		return Backup{}, &Error{Code: "profile"}
	}
	err = WriteAtomic(path, func(w io.Writer) error {
		if current != nil && current() != token {
			return &Error{Code: "profile"}
		}
		return WriteBackup(w, b)
	})
	if err != nil {
		return Backup{}, err
	}
	return b, nil
}

// Binder is how a screen reaches one import slot and one restore slot.
// Client is called again for each operation and is not held across the
// network by Binder. Token is the listener key, so a profile switch is seen
// even when the client pointer stays the same. A restore does not cancel an
// import the listener is still confirming.
type Binder struct {
	Import  *Job
	Restore *Job
	Client  func() *deezer.Client
	Token   func(*deezer.Client) string
}

func (b Binder) client() *deezer.Client {
	if b.Client == nil {
		return nil
	}
	return b.Client()
}

func (b Binder) tokenNow() string {
	if b.Token == nil {
		return ""
	}
	return b.Token(b.client())
}

func (b Binder) likes() ([]deezer.Track, error) {
	c := b.client()
	if c == nil {
		return nil, &Error{Code: "not_ready"}
	}
	return c.FavoritesStrict()
}

// ExportLikes writes liked songs. format is checked before the account is read.
func (b Binder) ExportLikes(path, format, name string) string {
	return b.ExportLikesFor(b.tokenNow(), path, format, name)
}

// ExportLikesFor is ExportLikes for the listener who asked. When somebody else is
// logged in by now the answer is the code profile, and the file stays as it is.
func (b Binder) ExportLikesFor(token, path, format, name string) string {
	if token != b.tokenNow() {
		return ErrorJSON("profile")
	}
	n, err := PublishLikes(path, format, name, token, b.likes, b.tokenNow)
	if err != nil {
		return ErrorJSON(CodeOf(err))
	}
	return OkCountJSON(n)
}

// ExportBackup writes likes and playlists. A failed page writes nothing.
func (b Binder) ExportBackup(path string) string { return b.ExportBackupFor(b.tokenNow(), path) }

// ExportBackupFor is ExportBackup for the listener who asked, like ExportLikesFor.
func (b Binder) ExportBackupFor(token, path string) string {
	if token != b.tokenNow() {
		return ErrorJSON("profile")
	}
	_, err := PublishBackup(path, token, func() (Backup, error) {
		c := b.client()
		if c == nil {
			return Backup{}, &Error{Code: "not_ready"}
		}
		return CollectBackup(c)
	}, b.tokenNow)
	if err != nil {
		return ErrorJSON(CodeOf(err))
	}
	return `{"ok":true}`
}

// ImportPreview starts a resolve. A file that does not parse leaves the
// current preview alone. An empty token does not start one either.
func (b Binder) ImportPreview(path string) string {
	if b.Import == nil {
		return ErrorJSON("not_ready")
	}
	c := b.client()
	var r Resolver
	if c != nil {
		r = NewClientResolver(c)
	}
	gen, err := b.Import.StartImport(path, b.tokenNow(), r)
	if err != nil {
		return ErrorJSON(CodeOf(err))
	}
	return GenJSON(gen)
}

// ImportStatus is the polled import preview.
func (b Binder) ImportStatus() string {
	if b.Import == nil {
		return ErrorJSON("not_ready")
	}
	return b.Import.Status().JSON()
}

// ImportCommit writes the playlist for gen. A missing client does not change
// the preview. The status after a real commit is that preview, including a
// failed write, so the rows stay on screen.
func (b Binder) ImportCommit(title string, gen int64) string {
	c := b.client()
	if b.Import == nil || c == nil {
		return ErrorJSON("not_ready")
	}
	w := c.LibraryWriter() // before the token: a switch in between is refused
	token := ""
	if b.Token != nil {
		token = b.Token(c)
	}
	st, err := b.Import.CommitImport(title, token, gen, w)
	return CommitJSON(st, err)
}

// RestorePreview plans a library file. It does not search, and a bad file
// does not replace the current preview.
func (b Binder) RestorePreview(path string) string {
	if b.Restore == nil {
		return ErrorJSON("not_ready")
	}
	gen, err := b.Restore.StartRestore(path, b.tokenNow())
	if err != nil {
		return ErrorJSON(CodeOf(err))
	}
	return GenJSON(gen)
}

// RestoreStatus is the polled restore preview.
func (b Binder) RestoreStatus() string {
	if b.Restore == nil {
		return ErrorJSON("not_ready")
	}
	return b.Restore.Status().JSON()
}

// RestoreCommit writes the plan for gen. A missing client does not change
// the preview. A failed write leaves the rows and the cursor.
func (b Binder) RestoreCommit(gen int64) string {
	c := b.client()
	if b.Restore == nil || c == nil {
		return ErrorJSON("not_ready")
	}
	w := c.LibraryWriter() // before the token: a switch in between is refused
	token := ""
	if b.Token != nil {
		token = b.Token(c)
	}
	st, err := b.Restore.CommitRestore(token, gen, w)
	return CommitJSON(st, err)
}
