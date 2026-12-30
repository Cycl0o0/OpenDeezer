package audio

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPreallocateSizesBackingArray verifies preallocate grows capacity up front
// without changing the visible contents, so a large download avoids the append
// reallocation ladder.
func TestPreallocateSizesBackingArray(t *testing.T) {
	sb := newStreamBuffer()
	sb.append([]byte("hello"))
	sb.preallocate(1 << 20) // 1MB
	if got := cap(sb.buf); got < 1<<20 {
		t.Fatalf("preallocate did not grow capacity: cap=%d", got)
	}
	if got := len(sb.buf); got != 5 {
		t.Fatalf("preallocate changed length: %d, want 5", got)
	}
	sb.finish(nil)
	if string(drainStreamBuffer(sb)) != "hello" {
		t.Fatal("preallocate corrupted buffered data")
	}
}

// TestSeekEndUsesContentLength verifies SeekEnd resolves against the known total
// length without blocking for the whole download.
func TestSeekEndUsesContentLength(t *testing.T) {
	sb := newStreamBuffer()
	sb.setContentLength(1000)
	sb.append(make([]byte, 1000)) // fully buffered, but NOT finished
	// SeekEnd(-100) should resolve to 900 immediately (total known), not block.
	done := make(chan int64, 1)
	go func() {
		off, _ := sb.Seek(-100, io.SeekEnd)
		done <- off
	}()
	select {
	case off := <-done:
		if off != 900 {
			t.Fatalf("SeekEnd(-100) with total 1000 = %d, want 900", off)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SeekEnd blocked despite a known content length")
	}
	if cap(sb.buf) < 1000 {
		t.Fatalf("setContentLength should have preallocated: cap=%d", cap(sb.buf))
	}
}

// TestSetContentLengthCapsPrealloc verifies that a server-controlled huge
// Content-Length/Content-Range total cannot force a giant speculative
// allocation (makeslice panic / OOM): the advertised total is still recorded in
// full, but the preallocation is capped at maxPrealloc and the buffer keeps
// working normally via append growth.
func TestSetContentLengthCapsPrealloc(t *testing.T) {
	sb := newStreamBuffer()
	sb.setContentLength(1 << 60) // must not panic or allocate ~an exabyte
	if got := cap(sb.buf); got > maxPrealloc {
		t.Fatalf("prealloc exceeded the cap: cap=%d > maxPrealloc=%d", got, maxPrealloc)
	}
	sb.mu.Lock()
	total := sb.total
	sb.mu.Unlock()
	if total != 1<<60 {
		t.Fatalf("total should record the advertised length in full, got %d", total)
	}
	// The buffer still behaves normally after a capped prealloc.
	sb.append([]byte("data"))
	sb.finish(nil)
	if string(drainStreamBuffer(sb)) != "data" {
		t.Fatal("buffered data corrupted after a capped prealloc")
	}
}

// TestWaitWatermarkUnblocksOnFinish verifies the watermark wait also returns when
// the stream finishes before the margin is reached (short tracks).
func TestWaitWatermarkUnblocksOnFinish(t *testing.T) {
	sb := newStreamBuffer()
	done := make(chan struct{})
	go func() {
		sb.waitWatermark(1 << 20) // 1MB margin, never reached
		close(done)
	}()
	sb.append(make([]byte, 100))
	sb.finish(nil)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitWatermark did not return when the stream finished below the margin")
	}
}

// TestDiskSpillInterleavedReadsAndAppends is a long podcast as it really plays:
// the download runs ahead of the decoder, so the decoder reads audio that has
// already left the in-memory window while new chunks keep arriving. Every byte
// must come back as it was appended.
func TestDiskSpillInterleavedReadsAndAppends(t *testing.T) {
	sb := newStreamBuffer()
	if err := sb.enableDiskSpill(); err != nil {
		t.Fatalf("enableDiskSpill: %v", err)
	}
	defer sb.close()

	const (
		total = 24 << 20 // past the 16 MiB in-memory window
		chunk = 1 << 20
		step  = 300_000 // what the decoder reads after each new chunk
	)
	want := make([]byte, total)
	for i := range want {
		want[i] = byte(i ^ i>>8 ^ i>>16) // no period a misplaced chunk could hide in
	}
	got := make([]byte, 0, total)
	rbuf := make([]byte, step)
	read := func(n int) {
		t.Helper()
		if _, err := io.ReadFull(sb, rbuf[:n]); err != nil {
			t.Fatalf("read at %d: %v", len(got), err)
		}
		got = append(got, rbuf[:n]...)
	}

	// Get ahead of the reader by more than the window, then alternate.
	off := 0
	for ; off < 18<<20; off += chunk {
		sb.append(want[off : off+chunk])
	}
	for ; off < total; off += chunk {
		read(step) // older than the window: comes from the spill file
		sb.append(want[off : off+chunk])
	}
	sb.finish(nil)
	for len(got) < total {
		read(min(step, total-len(got)))
	}
	if n, err := sb.Read(rbuf); n != 0 || err != io.EOF {
		t.Fatalf("read past the end = (%d, %v), want (0, EOF)", n, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("byte %d = %#x, want %#x: an append landed on unread audio", i, got[i], want[i])
		}
	}
}

// TestDiskSpillWriteFailureEndsStream checks that a chunk the spill file refused
// is not counted as buffered: the reader gets the bytes that were stored, then
// the write error, instead of audio with a hole in it.
func TestDiskSpillWriteFailureEndsStream(t *testing.T) {
	sb := newStreamBuffer()
	if err := sb.enableDiskSpill(); err != nil {
		t.Fatalf("enableDiskSpill: %v", err)
	}
	defer sb.close()

	sb.append([]byte("stored"))
	name := sb.file.Name()
	_ = sb.file.Close() // every later write fails
	defer func() { _ = os.Remove(name) }()
	sb.append([]byte("lost"))
	sb.append([]byte("also lost"))
	sb.finish(nil) // a clean end of download must not hide the failure

	if sb.writePos != int64(len("stored")) {
		t.Fatalf("writePos = %d, want %d (only bytes on disk count)", sb.writePos, len("stored"))
	}
	b, err := io.ReadAll(sb)
	if string(b) != "stored" || err == nil {
		t.Fatalf("ReadAll = (%q, %v), want (\"stored\", a write error)", b, err)
	}
}

// TestDiskSpillWithoutFileKeepsAudio: when the temporary file can't be created
// the buffer must not go on as if it had one. A reader further behind than the
// in-memory window still gets every byte.
func TestDiskSpillWithoutFileKeepsAudio(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, missing)
	}
	sb := newStreamBuffer()
	defer sb.close()
	if err := sb.enableDiskSpill(); err == nil {
		t.Skip("a temporary file could still be created here")
	}

	const total = 18 << 20 // past the 16 MiB window a spilling buffer keeps
	want := make([]byte, total)
	for i := range want {
		want[i] = byte(i ^ i>>8 ^ i>>16)
	}
	for off := 0; off < total; off += 1 << 20 {
		sb.append(want[off : off+1<<20])
	}
	sb.finish(nil)
	got, err := io.ReadAll(sb)
	if err != nil {
		t.Fatalf("read: %v after %d of %d bytes", err, len(got), total)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("read %d bytes that differ from the %d appended", len(got), total)
	}
}
