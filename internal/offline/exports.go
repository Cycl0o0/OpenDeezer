package offline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type exportCommand struct {
	Action, Scope, Job, Kind, ID, Directory, Pattern string
	Quality                                          *int
	Metadata, Lyrics, Replace                        bool
	Revision                                         int64
	Offset                                           int
}

type ExportResult struct {
	Status string          `json:"status"`
	Scope  string          `json:"scope,omitempty"`
	Job    string          `json:"job,omitempty"`
	Jobs   []exportSummary `json:"jobs,omitempty"`
	Rows   []exportRow     `json:"rows,omitempty"`
}

type exportSummary struct {
	Job       string `json:"job"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Quality   int    `json:"quality"`
	State     string `json:"state"`
	Code      string `json:"code,omitempty"`
	Count     int    `json:"count"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
}

type exportRow struct {
	Index int    `json:"index"`
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	Bytes int64  `json:"bytes"`
	Total int64  `json:"total"`
	Path  string `json:"path,omitempty"`
	Code  string `json:"code,omitempty"`
}

// Never send raw transport errors (including signed media URLs) to native views.
func exportCode(err error) string {
	switch {
	case err == nil:
		return ""
	case deezer.IsPremiumRequired(err):
		return "premium"
	case deezer.IsPreviewOnly(err):
		return "preview"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, fs.ErrPermission):
		return "permission"
	default:
		return "failed"
	}
}

// FileExports shares the approval lock with offline pins. Only enqueue and
// retry start network work. A denied route still permits inspection and cleanup.
func (d *Controller) FileExports(listener, raw string, mobile bool) ExportResult {
	var cmd exportCommand
	if len(raw) > 16384 || json.Unmarshal([]byte(raw), &cmd) != nil || strings.ContainsRune(cmd.Directory, 0) || strings.ContainsRune(cmd.Pattern, 0) {
		return ExportResult{Status: "invalid"}
	}
	if cmd.Action == "enqueue" {
		if cmd.Directory == "" {
			cmd.Directory = config.LoadDownloadDir()
		}
		if !filepath.IsAbs(cmd.Directory) {
			return ExportResult{Status: "invalid"}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.suspended != 0 || listener == "" || d.listener != listener || d.client == nil || !d.client.LoggedIn() {
		return ExportResult{Status: "listener"}
	}
	q := d.client.Downloads()
	if session.OwnerOf(d.client).Key() != listener {
		return ExportResult{Status: "listener"}
	}
	if d.exports != q || d.exportScope == "" {
		d.exports = q
		token := make([]byte, 16)
		rand.Read(token)
		d.exportScope = hex.EncodeToString(token)
	}
	if cmd.Scope != d.exportScope && (cmd.Action != "list" || cmd.Scope != "") {
		return ExportResult{Status: "listener"}
	}
	result := ExportResult{Status: "ok", Scope: d.exportScope}
	ctx := context.Background()
	if cmd.Action == "enqueue" || cmd.Action == "retry" {
		if mobile && (cmd.Revision == 0 || cmd.Revision != d.networkRevision || d.blocked) {
			return ExportResult{Status: "network_policy"}
		}
		// A cache clear stops pins but leaves ordinary files alone.
		if d.exportContext == nil {
			d.exportContext, d.stopExports = context.WithCancel(context.Background())
		}
		ctx = d.exportContext
	}
	switch cmd.Action {
	case "enqueue":
		opts := deezer.DownloadOptions{
			Quality: cmd.Quality, Pattern: cmd.Pattern, FetchMetadata: cmd.Metadata,
			IncludeLyrics: cmd.Lyrics, SkipExisting: !cmd.Replace,
		}
		id, err := q.Enqueue(ctx, cmd.Kind, cmd.ID, cmd.Directory, opts)
		if err != nil {
			if deezer.IsPremiumRequired(err) {
				return ExportResult{Status: "premium"}
			}
			if jobs, _ := q.Snapshot(); len(jobs) >= 64 {
				return ExportResult{Status: "full"}
			}
			return ExportResult{Status: "rejected"}
		}
		result.Job = strconv.FormatUint(id, 10)
	case "list", "rows":
		jobs, change := q.Snapshot()
		if change == nil {
			return ExportResult{Status: "listener"}
		}
		return exportSnapshot(result, jobs, cmd)
	case "retry", "cancel", "remove":
		id, err := strconv.ParseUint(cmd.Job, 10, 64)
		if err != nil || id == 0 {
			return ExportResult{Status: "invalid"}
		}
		switch cmd.Action {
		case "retry":
			if err := q.Retry(ctx, id); err != nil {
				return ExportResult{Status: "changed"}
			}
		case "cancel":
			if !q.Cancel(id) {
				return ExportResult{Status: "changed"}
			}
		case "remove":
			if !q.Remove(id) {
				return ExportResult{Status: "changed"}
			}
		}
		result.Job = cmd.Job
	default:
		return ExportResult{Status: "invalid"}
	}
	return result
}

func exportSnapshot(result ExportResult, jobs []deezer.DownloadJob, cmd exportCommand) ExportResult {
	for _, j := range jobs {
		id := strconv.FormatUint(j.ID, 10)
		if cmd.Action == "rows" && id != cmd.Job {
			continue
		}
		job := exportSummary{Job: id, Kind: j.Kind, ID: j.SourceID, Directory: j.Directory, Quality: j.Quality, State: j.State, Code: exportCode(j.Err), Count: len(j.Rows)}
		for _, r := range j.Rows {
			switch r.State {
			case "completed":
				job.Completed++
			case "failed":
				job.Failed++
			}
		}
		result.Jobs = append(result.Jobs, job)
		if cmd.Action == "rows" {
			if cmd.Offset < 0 || cmd.Offset > len(j.Rows) {
				return ExportResult{Status: "invalid"}
			}
			for i := cmd.Offset; i < min(cmd.Offset+100, len(j.Rows)); i++ {
				r := j.Rows[i]
				result.Rows = append(result.Rows, exportRow{Index: i + 1, ID: r.TrackID, Title: r.Title, State: r.State, Bytes: r.Bytes, Total: r.Total, Path: r.Path, Code: exportCode(r.Err)})
			}
			return result
		}
	}
	if cmd.Action == "rows" {
		return ExportResult{Status: "changed"}
	}
	return result
}
