package offline

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// Reuse the resolved encrypted media URL. A range probe is preferable to a
// full-body read even on servers that don't implement HEAD. Never surface the
// signed query string in a progress event, status reply, or transport error.
func (w *Worker) open(ctx context.Context, url string, probe bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, ErrTransfer
	}
	req.Header.Set("Accept-Encoding", "identity")
	if probe {
		req.Header.Set("Range", "bytes=0-0")
	}
	res, err := w.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTransfer
	}
	if res.Header.Get("Content-Encoding") != "" && res.Header.Get("Content-Encoding") != "identity" {
		res.Body.Close()
		return nil, ErrTransfer
	}
	return res, nil
}

func (w *Worker) price(ctx context.Context, url string) (int64, error) {
	resp, err := w.open(ctx, url, true)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && resp.Header.Get("Content-Range") == "" && resp.ContentLength > 0 {
		return resp.ContentLength, nil
	}
	if resp.StatusCode == http.StatusPartialContent {
		if total, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-0/"); ok {
			if size, err := strconv.ParseInt(total, 10, 64); err == nil && size > 0 {
				return size, nil
			}
		}
	}
	return 0, ErrSize
}

func (w *Worker) transfer(ctx context.Context, version uint64, row mediacache.CollectionTrack, plan *deezer.StreamPlan, size int64, report func(int64) error) error {
	resp, err := w.open(ctx, plan.CDNURL, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Range") != "" || resp.ContentLength > 0 && resp.ContentLength != size {
		return ErrTransfer
	}
	// A CDN may omit Content-Length or disconnect without a transport error.
	// Reject short and long bodies before the cache can publish a partial file.
	meta, ok := deezer.PlanMeta(row.ID, plan)
	if !ok {
		return deezer.ErrNotCacheable
	}
	meta.Title, meta.Artist, meta.DurationMS = row.Title, row.Artist, row.DurationMS
	r := &countedBody{source: resp.Body, expected: size, report: report}
	return w.cache.FillCollection(ctx, version, row.ID, meta, r)
}

type countedBody struct {
	source         io.Reader
	expected, read int64
	report         func(int64) error
}

func (b *countedBody) Read(buf []byte) (int, error) {
	n, err := b.source.Read(buf)
	if int64(n) > b.expected-b.read {
		return 0, ErrTransfer
	}
	b.read += int64(n)
	if err == io.EOF {
		if b.read != b.expected {
			return 0, ErrTransfer
		}
	} else if err != nil {
		return 0, ErrTransfer
	}
	// Some transports deliver EOF in a separate read long after the final
	// bytes. Revalidate ownership at EOF even when there is no new progress.
	if n > 0 || err == io.EOF {
		if stop := b.report(b.read); stop != nil {
			return 0, stop
		}
	}
	return n, err
}
