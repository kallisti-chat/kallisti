package files

import (
	"bytes"
	"errors"
	"io"
	"log"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// diskHandler's uploads go to a pretended volume of 10000 bytes, so 1000 are
// kept free, with room for spare bytes more. As on a real disk, the files in
// Dir take from the free space. The quota is out of the way.
func diskHandler(t *testing.T, spare int64) *Handler {
	t.Helper()
	h := quotaHandler(t)
	h.MaxBytes, h.QuotaBytes = 5000, 1<<40
	h.FreeSpace = func(dir string) (int64, int64, error) {
		free := 1000 + spare
		// A file may go away while it is listed: it takes no room then.
		paths, err := filepath.Glob(filepath.Join(dir, "*"))
		for _, p := range paths {
			if st, err := os.Stat(p); err == nil {
				free -= st.Size()
			}
		}
		return free, 10000, err
	}
	return h
}

// postZeros uploads n bytes and returns the status.
func postZeros(h *Handler, n int) int {
	return serveUpload(h, bytes.NewReader(make([]byte, n)), int64(n))
}

// heldUpload starts an upload of size bytes that gets its body from write,
// and is answered at finish.
func heldUpload(t *testing.T, h *Handler, size int64) (write func(n int), finish func() int) {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.Close() })
	done := make(chan int, 1)
	go func() {
		code := serveUpload(h, pr, size)
		pr.Close() // an early answer fails the next write instead of hanging it
		done <- code
	}()
	write = func(n int) {
		t.Helper()
		if _, err := pw.Write(make([]byte, n)); err != nil {
			t.Fatalf("the held upload stopped reading: %v", err)
		}
	}
	return write, func() int {
		pw.Close()
		return <-done
	}
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// captureLog collects what is logged during the test.
func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	old, out, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(old)
		// SetDefault also redirects package log, and does not undo that.
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	l := &logBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	return l
}

func TestUploadKeepsTheDiskSpare(t *testing.T) {
	h := diskHandler(t, 100)
	req := httptest.NewRequest("POST", "/api/upload", bytes.NewReader(make([]byte, 101)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	const msg = `{"error":"the server's disk is nearly full, please tell an admin"}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusInsufficientStorage || got != msg {
		t.Errorf("one byte too many: %d %s, want 507 %s", rec.Code, got, msg)
	}
	assertNoUpload(t, h)
	if code := postZeros(h, 100); code != http.StatusOK {
		t.Errorf("exactly the spare room: %d, want 200", code)
	}
}

func TestParallelUploadsShareTheDiskRoom(t *testing.T) {
	h := diskHandler(t, 100)
	write, finish := heldUpload(t, h, 60)
	write(30) // the first upload has its room, and nothing in the file yet
	if code := postZeros(h, 41); code != http.StatusInsufficientStorage {
		t.Errorf("second upload: %d, want 507", code)
	}
	if _, err := h.Save("bob", "a.png", "image/png", make([]byte, 41)); !errors.Is(err, errDiskFull) {
		t.Errorf("Save during an upload: %v, want errDiskFull", err)
	}
	write(30)
	if code := finish(); code != http.StatusOK {
		t.Fatalf("first upload: %d, want 200", code)
	}
	if _, err := h.Save("bob", "a.png", "image/png", make([]byte, 40)); err != nil {
		t.Errorf("Save of what is left: %v", err)
	}
	if n := h.held; n != 0 {
		t.Errorf("disk room still held: %d bytes", n)
	}
}

// Some volumes (NFS) report written bytes late: an upload holds all of its
// room until it ends.
func TestWrittenBytesStayHeld(t *testing.T) {
	h := diskHandler(t, 0)
	h.FreeSpace = func(string) (int64, int64, error) { return 3000, 10000, nil } // as before the upload
	write, finish := heldUpload(t, h, 1000)
	write(900)
	// A pipe write returns once it is read, and the upload reads on only after
	// it has written what it had: now the 900 are surely in the file.
	write(1)
	if code := postZeros(h, 1001); code != http.StatusInsufficientStorage {
		t.Errorf("more than is left: %d, want 507", code)
	}
	if code := postZeros(h, 1000); code != http.StatusOK {
		t.Errorf("what is left: %d, want 200", code)
	}
	write(99)
	if code := finish(); code != http.StatusOK {
		t.Errorf("held upload: %d, want 200", code)
	}
}

func TestManyUploadsNeverTakeTheSpare(t *testing.T) {
	h := diskHandler(t, 2000) // room for 20 of 100 bytes
	codes := make([]int, 100)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = postZeros(h, 100) })
	}
	wg.Wait()
	stored := 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			stored++
		case http.StatusInsufficientStorage:
		default:
			t.Errorf("status %d, want 200 or 507", code)
		}
	}
	// Fewer than 20 can get in: a write under way counts twice for a moment.
	if stored < 1 || stored > 20 {
		t.Errorf("stored %d uploads, want 1 to 20", stored)
	}
	if free, _, err := h.FreeSpace(h.Dir); err != nil || free < 1000 {
		t.Errorf("free space %d (%v), want at least 1000", free, err)
	}
	if n := h.held; n != 0 {
		t.Errorf("disk room still held: %d bytes", n)
	}
	// One at a time, the rest of the 20 fits: nothing was lost.
	for stored < 20 && postZeros(h, 100) == http.StatusOK {
		stored++
	}
	if code := postZeros(h, 100); stored != 20 || code != http.StatusInsufficientStorage {
		t.Errorf("stored %d uploads, then %d; want 20, then 507", stored, code)
	}
}

// Without a Content-Length the file may be as large as allowed; a length
// claimed above that needs no more room than that.
func TestDiskRoomByUploadLength(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spare  int64
		body   int
		length int64
		want   int
	}{
		{"no length, no room for the largest file", 4999, 10, -1, http.StatusInsufficientStorage},
		{"no length, room for the largest file", 5000, 10, -1, http.StatusOK},
		{"claimed length above the largest file", 5000, 6000, 1 << 29, http.StatusRequestEntityTooLarge},
	} {
		h := diskHandler(t, tc.spare)
		if code := serveUpload(h, bytes.NewReader(make([]byte, tc.body)), tc.length); code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, code, tc.want)
		}
	}
}

// Over both, the answer is the one the uploader can do something about.
func TestQuotaIsCheckedBeforeTheDisk(t *testing.T) {
	h := diskHandler(t, 0)
	h.QuotaBytes = 10
	if code := postZeros(h, 11); code != http.StatusTooManyRequests {
		t.Errorf("over quota and disk: %d, want 429", code)
	}
}

// Volumes that cannot be asked must not stop uploads, nor flood the log.
func TestUnknownFreeSpaceAllowsUploads(t *testing.T) {
	for name, lookup := range map[string]func(string) (int64, int64, error){
		"lookup fails": func(string) (int64, int64, error) { return 0, 0, errors.New("no statfs") },
		"no size":      func(string) (int64, int64, error) { return 0, 0, nil },
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLog(t)
			h := diskHandler(t, 0)
			h.FreeSpace = lookup
			for range 3 {
				if code := postZeros(h, 5); code != http.StatusOK {
					t.Errorf("upload: %d, want 200", code)
				}
			}
			if n := logged.count("free disk space unknown"); n != 1 {
				t.Errorf("unknown free space logged %d times, want 1", n)
			}
		})
	}
}

func TestDiskFullIsLoggedOnceAnHour(t *testing.T) {
	logged := captureLog(t)
	h := diskHandler(t, 0)
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	refuse := func(want int) {
		t.Helper()
		if code := postZeros(h, 1); code != http.StatusInsufficientStorage {
			t.Errorf("upload: %d, want 507", code)
		}
		if n := logged.count("disk nearly full"); n != want {
			t.Errorf("at %s: refusal logged %d times, want %d", now.Format(time.TimeOnly), n, want)
		}
	}
	for range 5 {
		refuse(1)
	}
	now = now.Add(time.Hour - time.Second)
	refuse(1)
	now = now.Add(time.Second)
	refuse(2)
}

// Room held for an upload that was not stored is free again.
func TestFailedUploadsFreeTheirDiskRoom(t *testing.T) {
	for _, tc := range []struct {
		name     string
		maxBytes int64
		body     io.Reader
		length   int64
		want     int
	}{
		{"disk full", 5000, bytes.NewReader(make([]byte, 1001)), 1001, http.StatusInsufficientStorage},
		{"read error", 5000, &terminalErrorReader{data: make([]byte, 700), err: errors.New("read failed")}, 1000, http.StatusInternalServerError},
		{"short body", 5000, bytes.NewReader(make([]byte, 700)), 1000, http.StatusBadRequest},
		{"too large", 800, bytes.NewReader(make([]byte, 801)), -1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := diskHandler(t, 1000)
			h.MaxBytes = tc.maxBytes
			if code := serveUpload(h, tc.body, tc.length); code != tc.want {
				t.Errorf("status %d, want %d", code, tc.want)
			}
			assertNoUpload(t, h)
			h.MaxBytes = 5000
			if code := postZeros(h, 1000); code != http.StatusOK {
				t.Errorf("then all the spare room: %d, want 200", code)
			}
		})
	}
}

func TestSpareRoom(t *testing.T) {
	const gb = 1_000_000_000
	for total, want := range map[int64]int64{
		1 * gb:    100_000_000,
		5 * gb:    500_000_000,
		20 * gb:   1 << 30,
		100 * gb:  1 << 30,
		1000 * gb: 1 << 30,
	} {
		if got := spareRoom(total); got != want {
			t.Errorf("spareRoom(%d) = %d, want %d", total, got, want)
		}
	}
}

func TestFreeSpaceOfARealVolume(t *testing.T) {
	free, total, err := FreeSpace(t.TempDir())
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil || total <= 0 || free < 0 || free > total {
		t.Errorf("FreeSpace: free %d, total %d, error %v", free, total, err)
	}
}

func TestBlockBytes(t *testing.T) {
	for _, tc := range []struct {
		blocks, size uint64
		want         int64
	}{
		{1000, 4096, 4_096_000},
		{1000, 0, 0},
		{math.MaxUint64, 4096, math.MaxInt64},
	} {
		if got := blockBytes(tc.blocks, tc.size); got != tc.want {
			t.Errorf("blockBytes(%d, %d) = %d, want %d", tc.blocks, tc.size, got, tc.want)
		}
	}
}
