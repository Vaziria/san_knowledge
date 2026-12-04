package vidara

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wargasipil/san_remote/pagetest"
)

type step struct {
	done, total int
	bytes       int64
}

func segments(n, size int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = bytes.Repeat([]byte{byte('a' + i)}, size+i)
	}
	return out
}

// progressOf runs a download on b and gives the steps progress was told.
func progressOf(t *testing.T, b *pagetest.HLS, out string) ([]step, *Downloaded, error) {
	t.Helper()
	var steps []step
	s := &Service{B: b}
	d, err := s.DownloadProgress(context.Background(), "", "https://vidara.to/v/abcdef123", out, func(done, total int, n int64) {
		steps = append(steps, step{done, total, n})
	})
	return steps, d, err
}

// A fragmented-MP4 stream: the init segment and each media segment are a
// step, told in order with the bytes so far; the last step comes with the
// file in place.
func TestDownloadProgress(t *testing.T) {
	b := &pagetest.HLS{Title: "Clip", Init: []byte("init!"), Segments: segments(3, 1000)}
	dir := t.TempDir()
	steps, d, err := progressOf(t, b, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []step{{0, 4, 0}, {1, 4, 5}, {2, 4, 1005}, {3, 4, 2006}, {4, 4, 3008}}
	if len(steps) != len(want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Errorf("step %d = %v, want %v", i, steps[i], want[i])
		}
	}
	if d.Bytes != 3008 || d.Stream != "1280x720, 3.0 Mbps" || filepath.Ext(d.Path) != ".mp4" {
		t.Errorf("downloaded = %+v", d)
	}
	got, err := os.ReadFile(d.Path)
	if err != nil {
		t.Fatal(err)
	}
	if wantFile := append(append([]byte("init!"), b.Segments[0]...), append(b.Segments[1], b.Segments[2]...)...); !bytes.Equal(got, wantFile) {
		t.Errorf("the file has %d bytes, not the stream's %d", len(got), len(wantFile))
	}
}

// An MPEG-TS stream saved as a .ts has no init and no remux: one step per
// segment. The old Download (no progress) saves the same.
func TestDownloadProgressTS(t *testing.T) {
	b := &pagetest.HLS{Title: "Clip", Segments: segments(2, 10)}
	out := filepath.Join(t.TempDir(), "clip.ts")
	steps, d, err := progressOf(t, b, out)
	if err != nil {
		t.Fatal(err)
	}
	if want := []step{{0, 2, 0}, {1, 2, 10}, {2, 2, 21}}; len(steps) != 3 || steps[0] != want[0] || steps[1] != want[1] || steps[2] != want[2] {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if d.Path != out {
		t.Errorf("path = %s, want %s", d.Path, out)
	}
	d2, err := (&Service{B: &pagetest.HLS{Title: "Clip", Segments: segments(2, 10)}}).Download(context.Background(), "", "abcdef123", filepath.Join(t.TempDir(), "two.ts"))
	if err != nil || d2.Bytes != 21 {
		t.Errorf("Download = %+v, %v", d2, err)
	}
}

// A segment that fails stops the progress there, and no file is left.
func TestDownloadProgressFails(t *testing.T) {
	boom := errors.New("boom")
	b := &pagetest.HLS{Title: "Clip", Segments: segments(3, 10), Fail: 2, FailErr: boom}
	dir := t.TempDir()
	steps, d, err := progressOf(t, b, dir)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "segment 2 of 3") || d != nil {
		t.Fatalf("download = %v, %v", d, err)
	}
	total := 3 // the remux into an .mp4 is a step when ffmpeg is on PATH
	if remuxes(filepath.Join(dir, "x.mp4"), false) {
		total++
	}
	if last := steps[len(steps)-1]; last != (step{1, total, 10}) {
		t.Errorf("last step = %v, want {1 %d 10}", last, total)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("left %d files", len(es))
	}
}

// Only an MPEG-TS stream going into an .mp4 is remuxed, when ffmpeg is there.
func TestRemuxes(t *testing.T) {
	if remuxes("a.mp4", true) || remuxes("a.ts", false) || remuxes("a.TS", false) {
		t.Error("remuxes a fragmented-MP4 stream or a .ts")
	}
}
