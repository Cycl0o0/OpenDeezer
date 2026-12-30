package offline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// Controller is shared by the desktop and mobile bindings. One job (including
// the time spent waiting for approval) owns the cache at a time. Clients poll
// snapshots rather than installing callbacks across the language boundary.
type Controller struct {
	exports          *deezer.DownloadQueue
	exportScope      string
	networkRevision  int64
	blocked, metered bool
	downloads        context.Context
	stopDownloads    context.CancelCauseFunc
	viewChanges      atomic.Int64
	mu               sync.Mutex
	transfer         sync.Mutex
	client           *deezer.Client
	cache            *mediacache.Cache
	listener         string
	suspended        int
	cacheSuspended   int
	exportContext    context.Context
	stopExports      context.CancelFunc
	job              *job
}

type job struct {
	ctx    context.Context
	cancel context.CancelFunc
	result Result
	plan   *Plan
}

type command struct {
	Action string `json:"action"`
	Job    string `json:"job"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	Cover  string `json:"cover"`
}

type Result struct {
	Metered     bool                     `json:"metered,omitempty"`
	Status      string                   `json:"status"`
	Job         string                   `json:"job,omitempty"`
	Source      *Source                  `json:"source,omitempty"`
	Estimate    *Estimate                `json:"estimate,omitempty"`
	Progress    *Progress                `json:"progress,omitempty"`
	Collections *[]mediacache.Collection `json:"collections,omitempty"`
}

func (d *Controller) resetLocked() {
	if d.job != nil {
		d.job.cancel()
		d.job = nil
	}
}

// ErrNetwork is the cause of a download context that the network policy ended. One
// that a sign-out or a change of listener ended has context.Canceled as its cause.
var ErrNetwork = errors.New("download stopped by network policy")

// DownloadContext is shared by individual saves until a
// network change revokes permission. A later approval gets a new context.
// While the listener changes it is a finished one: nothing starts for the old one.
// Playback and local cache reads do not use it.
func (d *Controller) DownloadContext() context.Context {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.downloadContextLocked()
}

// ApprovedDownload captures the client and cancellation signal in the same
// critical section as network updates. A stale approval cannot borrow the
// next route's context, even if the original route has already returned. Without
// a client the approval is refused; a context then says that a switch is under way.
func (d *Controller) ApprovedDownload(listener string, revision int64) (*deezer.Client, context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.suspended != 0 {
		return nil, d.downloadContextLocked()
	}
	if revision == 0 || revision != d.networkRevision || d.cacheSuspended != 0 ||
		listener == "" || listener != d.listener || d.client == nil ||
		(d.client.LoggedIn() && session.OwnerOf(d.client).Key() != listener) {
		return nil, nil
	}
	return d.client, d.downloadContextLocked()
}

func (d *Controller) revokeDownloadsLocked(cause error) {
	if d.stopExports != nil {
		d.stopExports()
		d.exportContext, d.stopExports = nil, nil
	}
	d.revokeSavesLocked(cause)
}

func (d *Controller) revokeSavesLocked(cause error) {
	d.networkRevision++
	if d.stopDownloads != nil {
		d.stopDownloads(cause)
		d.downloads, d.stopDownloads = nil, nil
	}
}

func (d *Controller) downloadContextLocked() context.Context {
	if d.suspended != 0 {
		ctx, stop := context.WithCancel(context.Background())
		stop()
		return ctx
	}
	if d.downloads == nil {
		d.downloads, d.stopDownloads = context.WithCancelCause(context.Background())
		if d.blocked {
			d.stopDownloads(ErrNetwork)
		}
	}
	return d.downloads
}

// SetCollectionNetwork applies the app's current network policy across logins.
// A newly metered route needs fresh approval even when downloads are allowed.
// Cancellation keeps completed tracks and never resumes on a network callback.
func (d *Controller) SetCollectionNetwork(allowed, metered bool) {
	d.UpdateDownloadNetwork(allowed, metered, false)
}

// UpdateDownloadNetwork returns the revision to capture before asking for
// approval. Pass routeChanged on a new default network of the same cost.
func (d *Controller) UpdateDownloadNetwork(allowed, metered, routeChanged bool) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.networkRevision == 0 || routeChanged || d.blocked != !allowed || metered != d.metered {
		d.revokeDownloadsLocked(ErrNetwork)
	}
	d.applyNetworkLocked(allowed, metered, routeChanged)
	return d.networkRevision
}

func (d *Controller) applyNetworkLocked(allowed, metered, routeChanged bool) {
	needsApproval := metered && (!d.metered || routeChanged)
	d.blocked, d.metered = !allowed, metered
	j := d.job
	if j == nil || (!j.running() && j.plan == nil) || (allowed && !needsApproval) {
		return
	}
	j.cancel()
	j.plan = nil
	j.result.Status = "offline"
	if allowed {
		j.result.Status = "changed"
	}
}

// Bind invalidates pending work even on a same-listener login. A verified
// offline owner may only read or remove existing snapshots.
func (d *Controller) Bind(c *deezer.Client, offlineKey string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.exports != nil {
		d.exports.Close()
		d.exports = nil
		d.exportScope = ""
	}
	d.resetLocked()
	d.viewChanges.Add(1)
	d.revokeDownloadsLocked(context.Canceled)
	d.client = c
	d.listener = session.OwnerOf(c).Key()
	if c != nil && !c.LoggedIn() {
		d.listener = offlineKey
	}
}

func (d *Controller) SetCache(cache *mediacache.Cache) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resetLocked()
	d.cache = cache
}

// SuspendCache stops collection work while the media cache is resized or
// cleared. Ordinary file exports do not use that cache or change listeners.
func (d *Controller) SuspendCache() func() {
	d.mu.Lock()
	d.revokeSavesLocked(ErrNetwork) // the app asks again, as after a new network
	d.cacheSuspended++
	d.viewChanges.Add(1)
	d.resetLocked()
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.cacheSuspended--
		d.viewChanges.Add(1)
	}
}

// Suspend fences admission before a listener change.
// Overlapping switches must all finish before a new job can start.
func (d *Controller) Suspend() func() {
	d.mu.Lock()
	d.revokeDownloadsLocked(context.Canceled)
	d.exportScope = ""
	d.suspended++
	d.viewChanges.Add(1)
	d.resetLocked()
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.suspended--
		d.viewChanges.Add(1)
		if d.client != nil && d.client.LoggedIn() {
			d.listener = session.OwnerOf(d.client).Key()
		}
	}
}

// CacheVersion also invalidates cached rows when their visibility changes
// without writing audio, including while a profile switch is in progress.
func (d *Controller) CacheVersion() int64 {
	return mediacache.Changes() + d.viewChanges.Load()
}

func (d *Controller) Listener() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.suspended != 0 {
		return ""
	}
	return d.listener
}

func (d *Controller) Call(listener, request string) Result {
	var cmd command
	if len(request) > 16384 || json.Unmarshal([]byte(request), &cmd) != nil {
		return Result{Status: "invalid"}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.suspended != 0 || d.cacheSuspended != 0 || listener == "" || listener != d.listener || d.client == nil {
		return Result{Status: "listener"}
	}
	if d.client.LoggedIn() && session.OwnerOf(d.client).Key() != listener {
		return Result{Status: "listener"}
	}
	if d.cache == nil {
		return Result{Status: "disabled"}
	}
	return d.dispatch(cmd)
}

func (d *Controller) dispatch(cmd command) Result {
	j := d.job
	switch cmd.Action {
	case "list":
		// Probing large libraries must not block cancellation or a profile
		// switch. Discard the result if ownership changed during disk I/O.
		cache, listener, generation := d.cache, d.listener, d.viewChanges.Load()
		d.mu.Unlock()
		lists := cache.Collections(listener)
		d.mu.Lock()
		if generation != d.viewChanges.Load() {
			return Result{Status: "listener"}
		}
		if cache != d.cache {
			return Result{Status: "disabled"}
		}
		return Result{Status: "ok", Collections: &lists}
	case "forget":
		if !validSource(cmd.Kind, cmd.ID) || cmd.ID == "" {
			return Result{Status: "invalid"}
		}
		if j != nil && j.running() {
			return Result{Status: "busy"}
		}
		if err := d.cache.ForgetCollection(d.listener, cmd.Kind, cmd.ID); err != nil {
			return Result{Status: code(err)}
		}
		d.resetLocked()
		return Result{Status: "ok"}
	case "prepare":
		if !validSource(cmd.Kind, cmd.ID) {
			return Result{Status: "invalid"}
		}
		if j != nil && (j.running() || j.plan != nil) {
			return Result{Status: "busy"}
		}
		if d.blocked || !d.client.LoggedIn() {
			return Result{Status: "offline"}
		}
		d.resetLocked()
		ctx, cancel := context.WithCancel(context.Background())
		// Never take the controller lock inside New or the worker's ownership
		// predicate. Rebinding cancels this exact context, even on same-user login.
		worker, err := New(d.client, d.cache, d.listener, func() bool { return ctx.Err() == nil })
		if err != nil {
			cancel()
			return Result{Status: code(err)}
		}
		src := Source{Kind: cmd.Kind, ID: cmd.ID, Title: cmd.Title, Cover: cmd.Cover}
		if src.Kind == "liked" {
			src.ID = worker.profile
		}
		return d.begin(ctx, cancel, worker, src)
	case "status":
		if j == nil && cmd.Job == "" {
			return Result{Status: "idle"}
		}
		if j != nil && (cmd.Job == "" || cmd.Job == j.result.Job) {
			return j.result
		}
	case "cancel", "start":
		if j == nil || cmd.Job != j.result.Job {
			return Result{Status: "stale"}
		}
		if cmd.Action == "cancel" {
			if j.running() || j.plan != nil {
				j.cancel()
				j.result.Status = "cancelled"
				j.plan = nil
			}
			return j.result
		}
		if j.plan == nil {
			return Result{Status: "stale"}
		}
		if j.plan.estimate.Required > j.plan.estimate.Available {
			j.cancel()
			j.plan = nil
			j.result.Status = "full"
			return j.result
		}
		plan := j.plan
		j.plan = nil
		j.result.Status = "download"
		j.result.Progress = nil
		go d.run(j, plan)
		return j.result
	default:
		return Result{Status: "invalid"}
	}
	return Result{Status: "stale"}
}

func validSource(kind, id string) bool {
	if kind == "liked" && id == "" {
		return true
	}
	if kind != "album" && kind != "playlist" && kind != "liked" {
		return false
	}
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

func (j *job) running() bool { return j.result.Status == "estimate" || j.result.Status == "download" }

func (d *Controller) begin(ctx context.Context, cancel context.CancelFunc, w *Worker, src Source) Result {
	token := make([]byte, 16)
	rand.Read(token)
	j := &job{ctx: ctx, cancel: cancel, result: Result{Status: "estimate", Metered: d.metered, Job: hex.EncodeToString(token), Source: &src}}
	d.job = j
	go func() {
		plan, err := w.Prepare(ctx, src, d.reporter(j))
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.job != j || ctx.Err() != nil {
			return
		}
		if err != nil {
			j.result.Status = code(err)
			cancel()
			return
		}
		e := plan.Estimate()
		j.result.Estimate = &e
		j.result.Status = "ready"
		j.plan = plan
	}()
	return j.result
}

func (d *Controller) reporter(j *job) func(Progress) {
	return func(progress Progress) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.job == j && j.ctx.Err() == nil {
			j.result.Progress = &progress
		}
	}
}

func (d *Controller) run(j *job, plan *Plan) {
	// Cancellation fences publication immediately, but the previous writer can
	// still be unwinding its temporary file. Wait without holding the UI lock.
	d.transfer.Lock()
	err := plan.Run(j.ctx, d.reporter(j))
	d.transfer.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.job != j || j.ctx.Err() != nil {
		return
	}
	j.result.Status = code(err)
	j.cancel()
}

// Do not pass transport errors (which may contain signed URLs) to the UI.
func code(err error) string {
	switch {
	case err == nil:
		return "complete"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, ErrChanged), errors.Is(err, mediacache.ErrCollectionChanged):
		return "changed"
	case errors.Is(err, ErrSize):
		return "size"
	case errors.Is(err, ErrTransfer):
		return "transfer"
	case errors.Is(err, mediacache.ErrFull), errors.Is(err, mediacache.ErrTooLarge):
		return "full"
	case errors.Is(err, mediacache.ErrBusy):
		return "busy"
	case errors.Is(err, deezer.ErrNotCacheable), deezer.IsUnavailable(err):
		return "unavailable"
	case deezer.IsNoNetwork(err):
		return "network"
	default:
		return "failed"
	}
}
