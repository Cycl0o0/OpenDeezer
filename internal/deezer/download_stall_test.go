package deezer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// brokenWriter accepts a prefix of its first write, answers it with err, and works
// from then on, like a disk that was full for a moment.
type brokenWriter struct {
	bytes.Buffer
	prefix int
	err    error
	broken bool
}

func (w *brokenWriter) Write(b []byte) (int, error) {
	if !w.broken {
		w.broken = true
		n, _ := w.Buffer.Write(b[:min(w.prefix, len(b))])
		return n, w.err
	}
	return w.Buffer.Write(b)
}

// TestDownloadStopsWhenTheWriterFails: sending the same bytes again after a failed
// write would duplicate what the writer had already taken. The download must fail,
// whatever error the writer chose, and not ask Deezer for anything more.
func TestDownloadStopsWhenTheWriterFails(t *testing.T) {
	full := bytes.Repeat([]byte("0123456789"), 1000)
	diskFull := errors.New("disk full")
	for _, tc := range []struct {
		name      string
		err, want error
	}{
		{"error", diskFull, diskFull},
		{"short write", nil, io.ErrShortWrite},
		{"an EOF of its own", io.EOF, io.EOF}, // must not pass for the end of the stream
	} {
		for _, encrypted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, encrypted=%v", tc.name, encrypted), func(t *testing.T) {
				var gets atomic.Int32
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gets.Add(1)
					_, _ = w.Write(full)
				}))
				defer ts.Close()

				w := &brokenWriter{prefix: 100, err: tc.err}
				err := DownloadTrack(&StreamPlan{CDNURL: ts.URL, TrackID: "1", Format: "MP3_128", Encrypted: encrypted}, w)
				if !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				if w.Len() != 100 || gets.Load() != 1 {
					t.Fatalf("wrote %d bytes in %d requests, want the 100 of the failed write and 1", w.Len(), gets.Load())
				}
			})
		}
	}
}

func setIdleTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := downloadIdleTimeout
	downloadIdleTimeout = d
	t.Cleanup(func() { downloadIdleTimeout = old })
}

// stall sends what was written so far and then nothing, until the client gives up.
func stall(w http.ResponseWriter, r *http.Request) {
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// TestDownloadResumesAfterAStall: the connection stays open but nothing arrives.
func TestDownloadResumesAfterAStall(t *testing.T) {
	setIdleTimeout(t, 100*time.Millisecond)
	full := strings.Repeat("0123456789", 100)
	var gets atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gets.Add(1) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(full)))
			_, _ = io.WriteString(w, full[:300])
			stall(w, r)
			return
		}
		if got := r.Header.Get("Range"); got != "bytes=300-" {
			t.Errorf("Range = %q, want bytes=300-", got)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 300-%d/%d", len(full)-1, len(full)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, full[300:])
	}))
	defer ts.Close()

	var buf bytes.Buffer
	if err := DownloadTrack(&StreamPlan{CDNURL: ts.URL, Format: "MP3_128"}, &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != full {
		t.Fatalf("got %d bytes, want the %d of the file, once", buf.Len(), len(full))
	}
}

// TestDownloadGivesUpOnAStalledServer: a server that never sends anything more must
// not hold up the batch the track belongs to.
func TestDownloadGivesUpOnAStalledServer(t *testing.T) {
	setIdleTimeout(t, 30*time.Millisecond)
	ts := httptest.NewServer(http.HandlerFunc(stall))
	defer ts.Close()

	done := make(chan error, 1)
	go func() { done <- DownloadTrack(&StreamPlan{CDNURL: ts.URL, Format: "MP3_128"}, io.Discard) }()
	select {
	case err := <-done:
		if !errors.Is(err, errDownloadStalled) {
			t.Fatalf("err = %v, want errDownloadStalled", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still waiting for a server that sends nothing")
	}
}

// TestSlowDownloadIsNotAStall: the timeout is for silence, not for the whole
// transfer, and the time the writer takes doesn't count.
func TestSlowDownloadIsNotAStall(t *testing.T) {
	setIdleTimeout(t, 250*time.Millisecond)
	var gets atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		for range 8 {
			_, _ = io.WriteString(w, "0123456789")
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer ts.Close()

	var buf bytes.Buffer
	slow := writerFunc(func(b []byte) (int, error) {
		if buf.Len() == 0 {
			time.Sleep(400 * time.Millisecond)
		}
		return buf.Write(b)
	})
	if err := DownloadTrack(&StreamPlan{CDNURL: ts.URL, Format: "MP3_128"}, slow); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 80 || gets.Load() != 1 {
		t.Fatalf("got %d bytes in %d requests, want 80 in 1", buf.Len(), gets.Load())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// TestCancelledDownloadIsNotAStall: the caller's own cancellation is reported as such
// and ends a silent transfer at once.
func TestCancelledDownloadIsNotAStall(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(stall))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := DownloadTrackContext(ctx, &StreamPlan{CDNURL: ts.URL, Format: "MP3_128"}, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}

func TestStalledArtworkIsGivenUp(t *testing.T) {
	old := artworkTimeout
	artworkTimeout = 50 * time.Millisecond
	defer func() { artworkTimeout = old }()
	ts := httptest.NewServer(http.HandlerFunc(stall))
	defer ts.Close()

	done := make(chan error, 1)
	go func() { _, err := defaultArtworkFetcher(context.Background(), ts.URL); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("no error for artwork that never arrived")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for the artwork")
	}
}
