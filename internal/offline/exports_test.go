package offline

import (
	"errors"
	"strconv"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestFileExportSnapshot(t *testing.T) {
	job := deezer.DownloadJob{ID: 9007199254740993, State: "failed", Err: errors.New("https://media.invalid/?token=private")}
	for i := range 102 {
		job.Rows = append(job.Rows, deezer.DownloadRow{TrackID: "1", Title: "Duplicate", State: "completed", Bytes: int64(i), Total: 0})
	}
	job.Rows[100].State = "failed"
	job.Rows[100].Err = deezer.ErrPreviewOnly
	id := strconv.FormatUint(job.ID, 10)
	list := exportSnapshot(ExportResult{Status: "ok"}, []deezer.DownloadJob{job}, exportCommand{Action: "list"})
	if len(list.Rows) != 0 || len(list.Jobs) != 1 || list.Jobs[0].Completed != 101 || list.Jobs[0].Failed != 1 || list.Jobs[0].Code != "failed" || list.Jobs[0].Job != id {
		t.Fatal(list)
	}
	cmd := exportCommand{Action: "rows", Job: id}
	first := exportSnapshot(ExportResult{Status: "ok"}, []deezer.DownloadJob{job}, cmd)
	if len(first.Rows) != 100 || first.Rows[0].Index != 1 {
		t.Fatal(len(first.Rows))
	}
	cmd.Offset = 100
	last := exportSnapshot(ExportResult{Status: "ok"}, []deezer.DownloadJob{job}, cmd)
	if len(last.Rows) != 2 || last.Rows[0].Code != "preview" || last.Rows[0].Index != 101 || last.Rows[1].Bytes != 101 {
		t.Fatal(last)
	}
	cmd.Offset = -1
	if exportSnapshot(ExportResult{}, []deezer.DownloadJob{job}, cmd).Status != "invalid" {
		t.Fatal("negative offset")
	}
}
