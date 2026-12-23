package thumbs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "golang.org/x/image/webp"

	"kallisti.chat/server/internal/mediasize"
)

func TestArgs(t *testing.T) {
	video := Args(WebP, Job{Src: "/up/k", Type: "video/mp4", Max: 480, Seek: true}, "/tmp/o")
	want := "-nostdin -hide_banner -loglevel error -protocol_whitelist file -threads 1 -ss 1 -max_pixels 67108864 -f mov -i file:/up/k -frames:v 1 -an -sn -dn " +
		"-vf scale=w='min(480,iw)':h='min(480,ih)':force_original_aspect_ratio=decrease -c:v libwebp -threads 1 -pix_fmt yuv420p -f webp -y file:/tmp/o"
	if got := strings.Join(video, " "); got != want {
		t.Errorf("video:\n%s\nwant\n%s", got, want)
	}
	for _, c := range []struct {
		name   string
		format Format
		job    Job
		has    []string
		hasNot []string
	}{
		{"first frame", WebP, Job{Type: "video/webm", Max: 480}, []string{"-f matroska"}, []string{"-ss", "-noautorotate"}},
		{"png keeps alpha", WebP, Job{Type: "image/png", Max: 1000}, []string{"-noautorotate -max_pixels 67108864 -f png_pipe", "-pix_fmt yuva420p", "min(1000,iw)"}, nil},
		{"jpeg turned by exif", JPEG, Job{Type: "image/jpeg", Max: 1000, Orientation: 6}, []string{"-f jpeg_pipe", "-vf transpose=1,scale=", "-c:v mjpeg -threads 1 -pix_fmt yuvj420p -q:v 4 -f mjpeg"}, nil},
		{"jpeg mirrored", JPEG, Job{Type: "image/jpeg", Max: 1000, Orientation: 2}, []string{"-vf hflip,scale="}, nil},
		{"webp", WebP, Job{Type: "image/webp", Max: 1000}, []string{"-f webp_pipe"}, nil},
		{"mp3's cover", WebP, Job{Type: "audio/mpeg", Max: 480}, []string{"-f mp3 -i", "-frames:v 1 -an", "-pix_fmt yuv420p"}, []string{"-noautorotate"}},
		{"fewer pixels", WebP, Job{Type: "image/webp", Max: 1000, MaxPixels: 100}, []string{"-max_pixels 100 -f webp_pipe"}, nil},
		// A GIF's video: all frames, even sides (H.264), no sound, playable
		// while it loads.
		{"gif as a video", WebP, Job{Type: "image/gif", Max: 640, Video: true},
			[]string{"-f gif -i", "min(640,iw)", "force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2", "-an -sn -dn", "-c:v libx264 -threads 1 -enc_time_base 1/100 -bf 0 -fs 8388608 -pix_fmt yuv420p -crf 26 -preset slow -movflags +faststart -f mp4 -y"},
			[]string{"-frames:v", "libwebp"}},
	} {
		got := strings.Join(Args(c.format, c.job, "/tmp/o"), " ")
		for _, s := range c.has {
			if !strings.Contains(got, s) {
				t.Errorf("%s: %q lacks %q", c.name, got, s)
			}
		}
		for _, s := range c.hasNot {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q has %q", c.name, got, s)
			}
		}
	}
}

func TestFormatOf(t *testing.T) {
	for _, c := range []struct {
		encoders string
		want     Format
		ok       bool
	}{
		{" V....D libwebp_anim  libwebp WebP image\n V....D libwebp  libwebp WebP image\n VFS..D mjpeg  MJPEG\n", WebP, true},
		{" VFS..D mjpeg                MJPEG (Motion JPEG)\n", JPEG, true},
		{" V....D png  PNG\n", Format{}, false},
	} {
		if got, ok := formatOf(c.encoders); got.Type != c.want.Type || ok != c.ok {
			t.Errorf("%q: %v %v", c.encoders, got, ok)
		}
	}
}

func TestFind(t *testing.T) {
	encoders := func(out string) func([]string) ([]byte, error) {
		return func([]string) ([]byte, error) { return []byte(out), nil }
	}
	none := func(string) (string, error) { return "", exec.ErrNotFound }
	if _, err := find("", none, encoders(" V mjpeg x\n")); err == nil {
		t.Error("no ffmpeg on PATH: found")
	}
	var asked []string
	look := func(name string) (string, error) {
		asked = append(asked, name)
		return "/bin/" + filepath.Base(name), nil
	}
	tool, err := find("/opt/ff/ffmpeg", look, encoders(" V libwebp x\n"))
	if err != nil || tool.Format.Type != "image/webp" || !slices.Equal(tool.Command, []string{"/bin/nice", "-n", "10", "/bin/ffmpeg"}) {
		t.Errorf("found %+v %v", tool, err)
	}
	if asked[0] != "/opt/ff/ffmpeg" {
		t.Errorf("looked for %v", asked)
	}
	onlyFFmpeg := func(name string) (string, error) {
		if name == "nice" {
			return "", exec.ErrNotFound
		}
		return "/bin/ffmpeg", nil
	}
	if tool, _ := find("", onlyFFmpeg, encoders(" V mjpeg x\n")); !slices.Equal(tool.Command, []string{"/bin/ffmpeg"}) || tool.Format.Type != "image/jpeg" {
		t.Errorf("without nice: %+v", tool)
	}
	if _, err := find("", onlyFFmpeg, encoders(" V png x\n")); err == nil {
		t.Error("no usable encoder: found")
	}
	// Videos (of GIFs) only with H.264.
	if tool, _ := find("", onlyFFmpeg, encoders(" V libwebp x\n V libx264 y\n")); !tool.Video {
		t.Errorf("with libx264: %+v", tool)
	}
	if tool, _ := find("", onlyFFmpeg, encoders(" V libwebp x\n")); tool.Video {
		t.Errorf("without libx264: %+v", tool)
	}
}

// fakeFFmpeg writes a shell script that acts as ffmpeg; out is the output
// file (the last argument, without "file:").
func fakeFFmpeg(t *testing.T, body string) Tool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nfor a; do out=$a; done; out=${out#file:}\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return Tool{Command: []string{path}, Format: WebP}
}

// setup gives an upload directory with a source file, and an empty
// temporary directory (TMPDIR) to check for leftovers.
func setup(t *testing.T) (dir, tmp string, job Job) {
	dir, tmp = t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	os.WriteFile(filepath.Join(dir, "key"), []byte("video"), 0o600)
	return dir, tmp, Job{Src: filepath.Join(dir, "key"), Dst: filepath.Join(dir, "key.preview"), Type: "video/mp4", Max: 480}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestMakeStoresFile(t *testing.T) {
	dir, tmp, job := setup(t)
	m := New(t.Context(), fakeFFmpeg(t, `printf thumb > "$out"`), 2, 4)
	ctype, err := m.Make(t.Context(), job)
	if err != nil || ctype != "image/webp" {
		t.Fatalf("make: %q %v", ctype, err)
	}
	if b, _ := os.ReadFile(job.Dst); string(b) != "thumb" {
		t.Fatalf("stored %q", b)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"key", "key.preview"}) {
		t.Errorf("upload directory: %v", got)
	}
	if got := names(t, tmp); len(got) != 0 {
		t.Errorf("left in the temporary directory: %v", got)
	}
}

func TestMakeVideo(t *testing.T) {
	_, _, job := setup(t)
	job.Type, job.Video = "image/gif", true
	m := New(t.Context(), fakeFFmpeg(t, `printf mp4 > "$out"`), 2, 4)
	if ctype, err := m.Make(t.Context(), job); err != nil || ctype != "video/mp4" {
		t.Fatalf("make: %q %v", ctype, err)
	}
	if !Supported("image/gif") {
		t.Error("gif not read")
	}
}

func TestFailuresLeaveNoFile(t *testing.T) {
	for name, body := range map[string]string{
		"exit status": `printf partial > "$out"; exit 1`,
		"empty":       `: > "$out"`,
	} {
		dir, tmp, job := setup(t)
		m := New(t.Context(), fakeFFmpeg(t, body), 1, 1)
		if _, err := m.Make(t.Context(), job); !errors.Is(err, ErrFailed) {
			t.Errorf("%s: no error", name)
		}
		if got := names(t, dir); !slices.Equal(got, []string{"key"}) {
			t.Errorf("%s: upload directory: %v", name, got)
		}
		if got := names(t, tmp); len(got) != 0 {
			t.Errorf("%s: temporary directory: %v", name, got)
		}
	}
}

// A full disk or an ffmpeg that does not start is not the file's fault:
// not ErrFailed (the preview is tried again at the next start).
func TestPassingFailuresAreNotErrFailed(t *testing.T) {
	_, _, job := setup(t)
	for name, tool := range map[string]Tool{
		"disk full": fakeFFmpeg(t, `printf partial > "$out"; echo "[out#0/image2] Error writing trailer: No space left on device" >&2; exit 1`),
		"quota":     fakeFFmpeg(t, `echo "av_interleaved_write_frame(): Disk quota exceeded" >&2; exit 1`),
		"no start":  {Command: []string{filepath.Join(t.TempDir(), "gone")}, Format: WebP},
	} {
		m := New(t.Context(), tool, 1, 1)
		if _, err := m.Make(t.Context(), job); err == nil || errors.Is(err, ErrFailed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTimeoutKills(t *testing.T) {
	dir, tmp, job := setup(t)
	m := New(t.Context(), fakeFFmpeg(t, `printf partial > "$out"; exec sleep 30`), 1, 1)
	m.timeout = 200 * time.Millisecond
	start := time.Now()
	_, err := m.Make(t.Context(), job)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrFailed) || time.Since(start) > 5*time.Second {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"key"}) {
		t.Errorf("upload directory: %v", got)
	}
	if got := names(t, tmp); len(got) != 0 {
		t.Errorf("temporary directory: %v", got)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	dir, _, job := setup(t)
	m := New(t.Context(), Tool{Command: []string{"ffmpeg"}, Format: WebP}, 2, 10)
	var running, most atomic.Int32
	m.run = func(ctx context.Context, args []string) error {
		n := running.Add(1)
		for {
			old := most.Load()
			if n <= old || most.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		running.Add(-1)
		return os.WriteFile(strings.TrimPrefix(args[len(args)-1], "file:"), []byte("x"), 0o600)
	}
	var wg sync.WaitGroup
	for i := range 6 {
		j := job
		j.Dst = filepath.Join(dir, string(rune('a'+i)))
		wg.Add(1)
		if !m.Enqueue(j, func(_ string, err error) {
			if err != nil {
				t.Error(err)
			}
			wg.Done()
		}) {
			t.Fatal("queue full")
		}
	}
	// Made directly (old uploads) too: the same limit.
	if _, err := m.Make(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if most.Load() != 2 {
		t.Errorf("at most %d at once, want 2", most.Load())
	}
}

func TestQueueBounded(t *testing.T) {
	_, _, job := setup(t)
	m := New(t.Context(), Tool{Command: []string{"ffmpeg"}, Format: WebP}, 1, 1)
	started, release := make(chan struct{}), make(chan struct{})
	m.run = func(context.Context, []string) error {
		started <- struct{}{}
		<-release
		return errors.New("failed")
	}
	done := make(chan error, 2)
	report := func(_ string, err error) { done <- err }
	m.Enqueue(job, report)
	<-started
	if !m.Enqueue(job, report) {
		t.Fatal("second job refused")
	}
	if m.Enqueue(job, report) {
		t.Fatal("third job queued, the queue holds one")
	}
	close(release)
	<-started
	if err := <-done; err == nil {
		t.Error("failure not reported")
	}
	<-done
}

func TestShutdownReportsNothing(t *testing.T) {
	_, _, job := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	m := New(ctx, Tool{Command: []string{"ffmpeg"}, Format: WebP}, 1, 1)
	started := make(chan struct{})
	m.run = func(ctx context.Context, _ []string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	reported := make(chan error, 1)
	m.Enqueue(job, func(_ string, err error) { reported <- err })
	<-started
	cancel()
	select {
	case err := <-reported:
		t.Fatalf("reported %v: the job is not failed, it ran into the shutdown", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// With a real ffmpeg (skipped without one): a video thumbnail and a
// picture preview, in the format the build can write.
func TestRealFFmpeg(t *testing.T) {
	tool, err := Find("")
	if err != nil {
		t.Skip("no ffmpeg:", err)
	}
	dir := t.TempDir()
	var b bytes.Buffer
	png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 2000, 1000)))
	os.WriteFile(filepath.Join(dir, "png"), b.Bytes(), 0o600)
	// A JPEG with Exif orientation 6 (turned by 90 degrees): turned once.
	b.Reset()
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 40, 30)), nil)
	ifd := "MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"
	app1 := "\xff\xe1\x00" + string(rune(2+6+len(ifd))) + "Exif\x00\x00" + ifd
	os.WriteFile(filepath.Join(dir, "jpeg"), slices.Concat(b.Bytes()[:2], []byte(app1), b.Bytes()[2:]), 0o600)
	m := New(t.Context(), tool, 1, 1)
	// ffmpeg checks the frames' own size (a container's can lie).
	if _, err := m.Make(t.Context(), Job{Src: filepath.Join(dir, "png"), Dst: filepath.Join(dir, "out"), Type: "image/png", Max: 1000, MaxPixels: 1000 * 1000}); !errors.Is(err, ErrFailed) {
		t.Errorf("over MaxPixels: %v", err)
	}
	for _, c := range []struct {
		job  Job
		want mediasize.Info
	}{
		{Job{Src: "../mediasize/testdata/faststart.mp4", Type: "video/mp4", Max: 480}, mediasize.Info{Width: 64, Height: 48}},
		{Job{Src: "../mediasize/testdata/rotated.mp4", Type: "video/mp4", Max: 480}, mediasize.Info{Width: 48, Height: 64}},
		{Job{Src: "../mediasize/testdata/vp9.webm", Type: "video/webm", Max: 480}, mediasize.Info{Width: 64, Height: 48}},
		{Job{Src: filepath.Join(dir, "png"), Type: "image/png", Max: 1000}, mediasize.Info{Width: 1000, Height: 500}},
		{Job{Src: filepath.Join(dir, "jpeg"), Type: "image/jpeg", Max: 1000, Orientation: 6}, mediasize.Info{Width: 30, Height: 40}},
		{Job{Src: "../mediasize/testdata/cover.mp3", Type: "audio/mpeg", Max: 480}, mediasize.Info{Width: 64, Height: 48}},
	} {
		c.job.Dst = filepath.Join(dir, "out")
		ctype, err := m.Make(t.Context(), c.job)
		if err != nil {
			t.Errorf("%s: %v", c.job.Src, err)
			continue
		}
		f, _ := os.ReadFile(c.job.Dst)
		if got := mediasize.Probe(bytes.NewReader(f), int64(len(f)), ctype); got != c.want {
			t.Errorf("%s: %s %+v, want %+v", c.job.Src, ctype, got, c.want)
		}
		// WebP keeps the PNG's transparency.
		if c.job.Type == "image/png" && ctype == "image/webp" {
			if img, _, err := image.Decode(bytes.NewReader(f)); err != nil || alpha(img.At(0, 0)) != 0 {
				t.Errorf("transparency lost: %v", err)
			}
		}
	}
	// Audio without a cover: none.
	if _, err := m.Make(t.Context(), Job{Src: "../mediasize/testdata/audio.m4a", Dst: filepath.Join(dir, "out"), Type: "audio/mp4", Max: 480}); !errors.Is(err, ErrFailed) {
		t.Errorf("audio without a cover: %v", err)
	}
	// An animated GIF of odd sides: a video of even ones.
	if !tool.Video {
		t.Log("no libx264: no GIF videos")
		return
	}
	frames := &gif.GIF{}
	for i := range 3 {
		p := image.NewPaletted(image.Rect(0, 0, 1001, 501), color.Palette{color.Black, color.White})
		p.SetColorIndex(i, i, 1)
		frames.Image, frames.Delay = append(frames.Image, p), append(frames.Delay, 10)
	}
	b.Reset()
	gif.EncodeAll(&b, frames)
	os.WriteFile(filepath.Join(dir, "gif"), b.Bytes(), 0o600)
	job := Job{Src: filepath.Join(dir, "gif"), Dst: filepath.Join(dir, "out"), Type: "image/gif", Max: 640, Video: true}
	ctype, err := m.Make(t.Context(), job)
	f, _ := os.ReadFile(job.Dst)
	if got := mediasize.Probe(bytes.NewReader(f), int64(len(f)), ctype); err != nil || ctype != "video/mp4" || got.Width != 640 || got.Height != 320 {
		t.Errorf("gif: %s %+v %v", ctype, got, err)
	}
	// Frames of their own lengths (GIF delays are hundredths of a second):
	// all kept, the video as long as the GIF (2.57 s), not on a guessed
	// frame rate.
	frames.Delay = []int{2, 2, 200, 3, 50}
	frames.Image = append(frames.Image, frames.Image[0], frames.Image[1])
	b.Reset()
	gif.EncodeAll(&b, frames)
	os.WriteFile(filepath.Join(dir, "gif"), b.Bytes(), 0o600)
	_, err = m.Make(t.Context(), job)
	f, _ = os.ReadFile(job.Dst)
	if got := mediasize.Probe(bytes.NewReader(f), int64(len(f)), "video/mp4"); err != nil || got.Duration < 2540 || got.Duration > 2600 {
		t.Errorf("gif of mixed delays: %+v %v", got, err)
	}
	// Each GIF frame starts a sample, and the samples end with the GIF
	// (ffmpeg 6.1 also repeats frames between: more samples).
	starts := sampleStarts(t, f)
	for _, at := range []int{0, 2, 4, 204, 207, 257} {
		if !slices.Contains(starts, at) {
			t.Errorf("gif of mixed delays: no sample starts or ends at %d/100 s", at)
		}
	}
	if end := starts[len(starts)-1]; end != 257 {
		t.Errorf("gif of mixed delays: the samples end at %d/100 s", end)
	}
}

func alpha(c color.Color) uint32 { _, _, _, a := c.RGBA(); return a }

// sampleStarts are the times the samples of an MP4 of one track start, and
// the last one's end, in hundredths of a second (from stts: no B-frames).
func sampleStarts(t *testing.T, mp4 []byte) []int {
	t.Helper()
	mdhd, stts := bytes.Index(mp4, []byte("mdhd\x00")), bytes.Index(mp4, []byte("stts"))
	if mdhd < 0 || stts < 0 {
		t.Fatal("no mdhd (version 0) or stts box")
	}
	u32 := func(at int) int { return int(binary.BigEndian.Uint32(mp4[at:])) }
	scale, at, starts := u32(mdhd+16), 0, []int{0}
	for i := range u32(stts + 8) {
		for range u32(stts + 12 + 8*i) {
			at += u32(stts + 16 + 8*i)
			starts = append(starts, at*100/scale)
		}
	}
	return starts
}
