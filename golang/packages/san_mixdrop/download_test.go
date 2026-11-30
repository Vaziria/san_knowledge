package san_mixdrop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sampleFile is the file name a folder download gives the test video.
const sampleFile = "vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4"

// check says the file at path holds data and no .part is left.
func check(t *testing.T, path string, data []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("%s: %d bytes, not the video's %d", path, len(got), len(data))
	}
	if _, err := os.Stat(path + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s.part is left: %v", path, err)
	}
}

// Into a folder, the file is named after the title; into a file, as
// given (folders made); a file there already is refused.
func TestDownload(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	dir := t.TempDir()
	d, err := c.Download(context.Background(), "https://mixdrop.top/e/"+sampleCode, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, sampleFile)
	if d.Path != want || d.Title != sampleTitle || d.Code != sampleCode || d.Bytes != int64(len(data)) || d.Resumed != 0 {
		t.Errorf("downloaded = %+v", d)
	}
	check(t, want, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{""}) {
		t.Errorf("ranges = %q", r)
	}

	_, err = c.Download(context.Background(), sampleCode, dir)
	if !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), want+" is there already") {
		t.Errorf("again: %v", err)
	}
	if r := f.mp4Ranges(); len(r) != 1 {
		t.Errorf("the refused download asked the video: %q", r)
	}

	file := filepath.Join(dir, "sub", "deeper", "night.mp4")
	if d, err = c.Download(context.Background(), sampleCode, file); err != nil || d.Path != file {
		t.Fatalf("to a file: %+v %v", d, err)
	}
	check(t, file, data)

	slash := filepath.Join(dir, "new") + string(filepath.Separator)
	if d, err = c.Download(context.Background(), sampleCode, slash); err != nil || d.Path != filepath.Join(dir, "new", sampleFile) {
		t.Fatalf("to a new folder: %+v %v", d, err)
	}
}

func TestDownloadRefused(t *testing.T) {
	f, c := newFake(t)
	for _, tc := range []struct {
		link, out string
		kind      error
	}{
		{sampleCode, "videos", ErrBadPath},
		{"https://vidara.to/e/" + sampleCode, t.TempDir(), ErrNotMixDrop},
		{"sorrysorry", t.TempDir(), ErrNotFound},
		{"nopacked1", t.TempDir(), ErrNoVideo},
	} {
		if _, err := c.Download(context.Background(), tc.link, tc.out); !errors.Is(err, tc.kind) {
			t.Errorf("%s -> %s: %v, want %v", tc.link, tc.out, err, tc.kind)
		}
	}
	if r := f.mp4Ranges(); len(r) != 0 {
		t.Errorf("ranges = %q", r)
	}
	// The MP4 gone is ErrNotFound, at once.
	f.set(sampleCode, &video{title: sampleTitle, status: 404})
	if _, err := c.Download(context.Background(), sampleCode, t.TempDir()); !errors.Is(err, ErrNotFound) || len(f.mp4Ranges()) != 1 {
		t.Errorf("404: %v, ranges %q", err, f.mp4Ranges())
	}
}

// partFile is a .part of the test video's first n bytes in a new folder:
// the file's path.
func partFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), sampleFile)
	if err := os.WriteFile(path+".part", data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A .part is resumed with a Range from its end (206: added to).
func TestDownloadResume(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	path := partFile(t, data[:70000])
	d, err := c.Download(context.Background(), sampleCode, filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 70000 || d.Bytes != int64(len(data)) {
		t.Errorf("downloaded = %+v", d)
	}
	check(t, path, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{"bytes=70000-"}) {
		t.Errorf("ranges = %q", r)
	}
}

// A server that ignores the Range (200) starts the file over.
func TestDownloadResumeIgnored(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	f.edit(func(v *video) { v.ignoreRange = 1 })
	path := partFile(t, []byte("not the video's bytes at all"))
	d, err := c.Download(context.Background(), sampleCode, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 0 {
		t.Errorf("downloaded = %+v", d)
	}
	check(t, path, data)
}

// 416 to a .part as big as the video: it is complete.
func TestDownloadResumeComplete(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	path := partFile(t, data)
	d, err := c.Download(context.Background(), sampleCode, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != int64(len(data)) || d.Bytes != int64(len(data)) {
		t.Errorf("downloaded = %+v", d)
	}
	check(t, path, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{"bytes=204800-"}) {
		t.Errorf("ranges = %q", r)
	}
}

// 416 to a .part bigger than the video: it is started over.
func TestDownloadResumeTooBig(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	path := partFile(t, append(slices.Clone(data), 1, 2, 3))
	if _, err := c.Download(context.Background(), sampleCode, path); err != nil {
		t.Fatal(err)
	}
	check(t, path, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{"bytes=204803-", ""}) {
		t.Errorf("ranges = %q", r)
	}
}

// A connection that drops mid-way is resumed from where the file ends,
// with a fresh link from the player's page each time.
func TestDownloadCut(t *testing.T) {
	f, c := newFake(t)
	data := f.videos[sampleCode].data
	f.edit(func(v *video) { v.cuts = []int64{50000, 120000} })
	d, err := c.Download(context.Background(), sampleCode, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	check(t, d.Path, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{"", "bytes=50000-", "bytes=120000-"}) {
		t.Errorf("ranges = %q", r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.embeds != 3 {
		t.Errorf("the player's page was read %d times, want 3 (a fresh link for each try)", f.embeds)
	}
}

// A connection that sends nothing more is given up after the stall
// timeout and resumed.
func TestDownloadStall(t *testing.T) {
	f, c := newFake(t)
	c.stall = 200 * time.Millisecond
	data := f.videos[sampleCode].data
	f.edit(func(v *video) { v.hold = true })
	d, err := c.Download(context.Background(), sampleCode, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	check(t, d.Path, data)
	if r := f.mp4Ranges(); !slices.Equal(r, []string{"", "bytes=102400-"}) {
		t.Errorf("ranges = %q", r)
	}
}

// Retries are bounded: what came is kept for a later call.
func TestDownloadRetriesUsedUp(t *testing.T) {
	f, c := newFake(t)
	f.edit(func(v *video) { v.cuts = []int64{10000, 20000, 30000, 40000, 50000} })
	dir := t.TempDir()
	_, err := c.Download(context.Background(), sampleCode, dir)
	if err == nil || !strings.Contains(err.Error(), "failed after 4 tries") || !strings.Contains(err.Error(), "broke off at 40000 bytes") {
		t.Fatalf("err = %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, sampleFile+".part")); err != nil || fi.Size() != 40000 {
		t.Errorf(".part: %v %v", fi, err)
	}
	// The next call goes on from there.
	d, err := c.Download(context.Background(), sampleCode, dir)
	if err != nil || d.Resumed != 40000 {
		t.Fatalf("%+v %v", d, err)
	}
	check(t, d.Path, f.videos[sampleCode].data)
}

// More bytes than the video's size is ErrWrongSize, and the .part goes.
func TestDownloadWrongSize(t *testing.T) {
	f, c := newFake(t)
	f.edit(func(v *video) { v.extra = 10 })
	path := partFile(t, f.videos[sampleCode].data[:1000])
	_, err := c.Download(context.Background(), sampleCode, path)
	if !errors.Is(err, ErrWrongSize) || !strings.Contains(err.Error(), "the video sent more than its 204800 bytes") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".part: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file: %v", err)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		sampleTitle:              "vidssave.com _눈, 코, 입_ - 태양 (cover) 360P",
		`a<b>c:d"e/f\g|h?i*j`:    "a b c d e f g h i j",
		"  dots. . ":             "dots",
		"tab\tnew\nline\x00":     "tab new line",
		"movie.MP4":              "movie",
		"CON":                    "CON_",
		"nul.txt":                "nul.txt_",
		"CONSOLE":                "CONSOLE",
		"":                       "video",
		"???":                    "video",
		strings.Repeat("눈", 100): strings.Repeat("눈", 60),
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%.40q) = %q, want %q", in, got, want)
		}
	}
}
