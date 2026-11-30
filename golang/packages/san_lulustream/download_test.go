package san_lulustream

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// noPart fails when a .part or its sidecar is left in dir.
func noPart(t *testing.T, dir string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".part") {
			t.Errorf("%s left in %s", e.Name(), dir)
		}
	}
}

func checkFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: %d bytes, not the stream's %d decrypted", path, len(got), len(want))
	}
}

// Without ffmpeg the decrypted segments are the .ts, in a folder named by
// the title; the key is asked once.
func TestDownloadNoFFmpeg(t *testing.T) {
	f, c := newFake(t, 5, 3000)
	dir := t.TempDir()
	d, err := c.Download(context.Background(), "https://lplaygo.com/e/z7luhgdsweq7", dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, sampleTitle+".ts")
	if d.Path != want || d.Title != sampleTitle || d.Code != sampleCode || d.Bytes != 15000 || d.Duration != 44.5 || d.Resumed != 0 {
		t.Errorf("Downloaded = %+v", d)
	}
	checkFile(t, want, f.whole())
	noPart(t, dir)
	if got := f.requests(); !slices.Equal(got, []string{"0", "1", "2", "3", "4"}) {
		t.Errorf("segment requests = %v", got)
	}
	if f.keys != 1 || f.others() != 0 {
		t.Errorf("%d key requests, %d other links asked", f.keys, f.others())
	}
	// The same again is refused, nothing asked of the segments.
	f.reset()
	if _, err := c.Download(context.Background(), sampleCode, dir); !errors.Is(err, ErrExists) {
		t.Errorf("again: err = %v", err)
	}
	if len(f.requests()) != 0 {
		t.Errorf("again asked %v", f.requests())
	}
}

// A key change mid-playlist, an explicit IV, METHOD=NONE and a media
// sequence that does not start at 1 all decrypt to the plain segments.
func TestDownloadKeys(t *testing.T) {
	f, c := newFake(t, 6, 2500)
	f.seq = 40
	f.lay = []layout{{key: 0}, {key: 0}, {key: 1, iv: seqIV(0xabcdef)}, {key: 1, iv: seqIV(0xabcdef)}, {key: -1}, {key: 0}}
	d, err := c.Download(context.Background(), "multikey0001", filepath.Join(t.TempDir(), "k.ts"))
	if err != nil {
		t.Fatal(err)
	}
	checkFile(t, d.Path, f.whole())
	if f.keys != 2 {
		t.Errorf("%d key requests, want 2 (one per key)", f.keys)
	}
}

// A wrong key once is asked again with the segment; a wrong key always is
// ErrDecrypt after the retries, keeping the segments before.
func TestDownloadBadKey(t *testing.T) {
	f, c := newFake(t, 3, 2000)
	f.badKey = 1
	d, err := c.Download(context.Background(), sampleCode, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkFile(t, d.Path, f.whole())
	if got := f.requests(); !slices.Equal(got, []string{"0", "0", "1", "2"}) || f.keys != 2 {
		t.Errorf("requests %v, %d keys", got, f.keys)
	}

	f2, c2 := newFake(t, 3, 2000)
	f2.badKey = 1000
	_, err = c2.Download(context.Background(), sampleCode, t.TempDir())
	if !errors.Is(err, ErrDecrypt) || !strings.Contains(err.Error(), "segment 1 of 3") || !strings.Contains(err.Error(), "4 tries") {
		t.Errorf("err = %v", err)
	}
	// An unencrypted segment that is no MPEG-TS (an error page) too.
	f3, c3 := newFake(t, 2, 2000)
	f3.lay = []layout{{key: -1}, {key: -1}}
	f3.segs[1][0] = '<'
	if _, err := c3.Download(context.Background(), sampleCode, t.TempDir()); !errors.Is(err, ErrDecrypt) || !strings.Contains(err.Error(), "is no MPEG-TS") {
		t.Errorf("not TS: %v", err)
	}
}

// A file out: with ffmpeg its .mp4 is ffmpeg's remux of the .ts.part, the
// last progress step; a .ts out is never remuxed.
func TestDownloadRemux(t *testing.T) {
	f, c := newFake(t, 3, 2000)
	var mu sync.Mutex
	var calls [][3]string
	c.lookPath = func(string) (string, error) { return "C:/ffmpeg/ffmpeg.exe", nil }
	c.remux = func(_ context.Context, ffmpeg, in, out string) error {
		mu.Lock()
		calls = append(calls, [3]string{ffmpeg, in, out})
		mu.Unlock()
		b, err := os.ReadFile(in)
		if err != nil {
			return err
		}
		return os.WriteFile(out, append([]byte("MP4:"), b...), 0o644)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "sub", "clip.mp4")
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, out))
	if final.Err != nil {
		t.Fatal(final.Err)
	}
	rising(t, progress)
	// 3 segments + the remux: the last progress is 75 (segments done).
	if len(progress) == 0 || progress[0] != 0 || progress[len(progress)-1] != 75 {
		t.Errorf("progress = %v", progress)
	}
	if d := final.Downloaded; d.Path != out || d.Bytes != 6004 {
		t.Errorf("Downloaded = %+v", d)
	}
	checkFile(t, out, append([]byte("MP4:"), f.whole()...))
	if len(calls) != 1 || calls[0] != [3]string{"C:/ffmpeg/ffmpeg.exe", filepath.Join(dir, "sub", "clip.ts.part"), out} {
		t.Errorf("remux calls = %v", calls)
	}
	noPart(t, filepath.Join(dir, "sub"))

	ts := filepath.Join(dir, "x.ts")
	if d, err := c.Download(context.Background(), sampleCode, ts); err != nil || d.Path != ts {
		t.Fatalf("ts: %+v, %v", d, err)
	}
	checkFile(t, ts, f.whole())
	if len(calls) != 1 {
		t.Errorf("a .ts out was remuxed: %v", calls)
	}
}

// A failed remux keeps the .part and its sidecar; the next call only
// remuxes, asking for no segment.
func TestDownloadRemuxFails(t *testing.T) {
	f, c := newFake(t, 2, 1000)
	c.lookPath = func(string) (string, error) { return "ffmpeg", nil }
	fail := true
	c.remux = func(_ context.Context, _, in, out string) error {
		if fail {
			os.WriteFile(out, []byte("half"), 0o644)
			return errors.New("exit status 1: bad input")
		}
		b, _ := os.ReadFile(in)
		return os.WriteFile(out, b, 0o644)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "v.mp4")
	if _, err := c.Download(context.Background(), sampleCode, out); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the half .mp4 was left")
	}
	f.reset()
	fail = false
	d, err := c.Download(context.Background(), sampleCode, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.requests()) != 0 || d.Resumed != 2000 {
		t.Errorf("requests %v, Downloaded %+v", f.requests(), d)
	}
	checkFile(t, out, f.whole())
	noPart(t, dir)
}

// A real ffmpeg (when on PATH) remuxes real MPEG-TS, encrypted and
// decrypted, into an MP4 that decodes.
func TestDownloadRealFFmpeg(t *testing.T) {
	c0 := New()
	ff, err := c0.lookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not on PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.ts")
	if err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10:duration=2",
		"-c:v", "mpeg2video", "-f", "mpegts", src).Run(); err != nil {
		t.Skipf("ffmpeg cannot make a test stream: %v", err)
	}
	ts, _ := os.ReadFile(src)
	f, c := newFake(t, 0, 0)
	n := len(ts) / 188
	f.segs = [][]byte{ts[:n/3*188], ts[n/3*188 : 2*n/3*188], ts[2*n/3*188:]}
	f.lay = []layout{{key: 0}, {key: 1, iv: seqIV(99)}, {key: 0}}
	c.lookPath = c0.lookPath
	d, err := c.Download(context.Background(), sampleCode, filepath.Join(dir, "out")+string(filepath.Separator))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(d.Path)
	if filepath.Ext(d.Path) != ".mp4" || len(b) < 12 || string(b[4:8]) != "ftyp" {
		t.Errorf("%s is no MP4 (%d bytes)", d.Path, len(b))
	}
	if out, err := exec.Command(ff, "-v", "error", "-i", d.Path, "-f", "null", "-").CombinedOutput(); err != nil || len(bytes.TrimSpace(out)) > 0 {
		t.Errorf("decoding %s: %v %s", d.Path, err, out)
	}
	noPart(t, filepath.Dir(d.Path))
}

// A cut-off download resumes at the next whole segment of its sidecar:
// the half segment after it is cut off and asked again.
func TestDownloadResume(t *testing.T) {
	f, c := newFake(t, 5, 3000)
	dir := t.TempDir()
	segs := f.whole()
	part := filepath.Join(dir, sampleTitle+".ts.part")
	os.WriteFile(part, segs[:2*3000+1234], 0o644)
	sc := &sidecar{Playlist: "x", Identity: identity(mediaOf(f).all()), Segments: 5, Done: 2, Bytes: 6000}
	if err := sc.write(part); err != nil {
		t.Fatal(err)
	}
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, dir))
	if final.Err != nil {
		t.Fatal(final.Err)
	}
	if len(progress) == 0 || progress[0] != 40 {
		t.Errorf("progress = %v, want it to start at 40", progress)
	}
	rising(t, progress)
	if final.Downloaded.Resumed != 6000 {
		t.Errorf("Downloaded = %+v", final.Downloaded)
	}
	if got := f.requests(); !slices.Equal(got, []string{"2", "3", "4"}) {
		t.Errorf("segment requests = %v", got)
	}
	checkFile(t, final.Downloaded.Path, segs)
	noPart(t, dir)
}

// mediaOf is the fake's media playlist for the sample, parsed.
func mediaOf(f *fake) media {
	base := "https://" + sampleCDN + "/hls2/02/04835/" + sampleCode + "_h/index-v1-a1.m3u8?" + sampleToken
	return parseMedia(base, f.media(sampleCode))
}

// A sidecar of another playlist (or none) starts over.
func TestDownloadPlaylistChanged(t *testing.T) {
	f, c := newFake(t, 3, 2000)
	dir := t.TempDir()
	part := filepath.Join(dir, sampleTitle+".ts.part")
	os.WriteFile(part, bytes.Repeat([]byte{1}, 4000), 0o644)
	sc := &sidecar{Identity: identity(mediaOf(f).all()), Segments: 3, Done: 2, Bytes: 4000}
	sc.write(part)
	f.mu.Lock()
	f.gen = 7 // the stream's links changed
	f.mu.Unlock()
	d, err := c.Download(context.Background(), sampleCode, dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 0 || !slices.Equal(f.requests(), []string{"0", "1", "2"}) {
		t.Errorf("Downloaded %+v, requests %v", d, f.requests())
	}
	checkFile(t, d.Path, f.whole())

	// A new key (or IV) is a changed playlist too.
	f.reset()
	os.WriteFile(filepath.Join(dir, "k.ts.part"), bytes.Repeat([]byte{1}, 4000), 0o644)
	(&sidecar{Identity: identity(mediaOf(f).all()), Segments: 3, Done: 2, Bytes: 4000}).write(filepath.Join(dir, "k.ts.part"))
	f.mu.Lock()
	f.lay[2] = layout{key: 1}
	f.mu.Unlock()
	d, err = c.Download(context.Background(), sampleCode, filepath.Join(dir, "k.ts"))
	if err != nil || d.Resumed != 0 || len(f.requests()) != 3 {
		t.Fatalf("new key: %+v, %v, %v", d, err, f.requests())
	}
	checkFile(t, d.Path, f.whole())

	// A .part without a sidecar starts over too.
	f.reset()
	os.WriteFile(filepath.Join(dir, "b.ts.part"), bytes.Repeat([]byte{1}, 4000), 0o644)
	d, err = c.Download(context.Background(), sampleCode, filepath.Join(dir, "b.ts"))
	if err != nil || d.Resumed != 0 || len(f.requests()) != 3 {
		t.Fatalf("no sidecar: %+v, %v, %v", d, err, f.requests())
	}
	checkFile(t, d.Path, f.whole())
}

// A segment cut mid-way is asked again from where it broke off (Range);
// a server that ignores the Range sends it whole, which is kept once.
func TestDownloadCutSegment(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		f, c := newFake(t, 4, 5000)
		f.cut[2] = 1700
		f.ignoreRange = ignore
		d, err := c.Download(context.Background(), sampleCode, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"0", "1", "2", "2@bytes=1700-", "3"}
		if got := f.requests(); !slices.Equal(got, want) {
			t.Errorf("ignore %v: requests = %v, want %v", ignore, got, want)
		}
		checkFile(t, d.Path, f.whole())
	}
}

// A segment that keeps failing ends the download after the retries,
// keeping the segments before it.
func TestDownloadRetriesRunOut(t *testing.T) {
	f, c := newFake(t, 3, 1000)
	f.status[1] = 503
	dir := t.TempDir()
	_, err := c.Download(context.Background(), sampleCode, dir)
	if err == nil || !strings.Contains(err.Error(), "failed 4 times in a row") || !strings.Contains(err.Error(), "segment 2 of 3") {
		t.Fatalf("err = %v", err)
	}
	if got := f.requests(); !slices.Equal(got, []string{"0", "1", "1", "1", "1"}) {
		t.Errorf("requests = %v", got)
	}
	sc := readSidecar(filepath.Join(dir, sampleTitle+".ts.part"))
	if sc == nil || sc.Done != 1 || sc.Bytes != 1000 {
		t.Errorf("sidecar = %+v", sc)
	}
	// 404 is not tried again.
	f2, c2 := newFake(t, 3, 1000)
	f2.status[0] = 404
	if _, err := c2.Download(context.Background(), sampleCode, t.TempDir()); !errors.Is(err, ErrNotFound) || len(f2.requests()) != 1 {
		t.Errorf("404: err = %v, requests %v", err, f2.requests())
	}
}

// Cancelling stops the download, keeps the .part and its sidecar, ends
// the channel with ctx's error and leaves no goroutine; the next call
// resumes.
func TestDownloadCancel(t *testing.T) {
	f, c := newFake(t, 5, 4000)
	f.block = 3
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.DownloadWithProgress(ctx, sampleCode, dir)
	select {
	case <-f.started:
	case <-time.After(10 * time.Second):
		t.Fatal("segment 3 was not asked")
	}
	cancel()
	progress, final := all(t, ch)
	if !errors.Is(final.Err, context.Canceled) || final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
	rising(t, progress)
	waitGone(t)
	part := filepath.Join(dir, sampleTitle+".ts.part")
	if sc := readSidecar(part); sc == nil || sc.Done != 3 || sc.Bytes != 12000 {
		t.Errorf("sidecar = %+v", sc)
	}
	if fi, err := os.Stat(part); err != nil || fi.Size() != 12000 {
		t.Errorf("the .part: %v, %v", fi, err)
	}
	f.mu.Lock()
	f.block = -1
	f.reqs = nil
	f.mu.Unlock()
	d, err := c.Download(context.Background(), sampleCode, dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 12000 || !slices.Equal(f.requests(), []string{"3", "4"}) {
		t.Errorf("resume: %+v, requests %v", d, f.requests())
	}
	checkFile(t, d.Path, f.whole())
}
