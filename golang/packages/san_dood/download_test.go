package san_dood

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

// check says whether path holds the fake's whole video and no .part is
// left.
func (f *fake) check(t *testing.T, path string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, f.video) {
		t.Errorf("%s holds %d bytes, not the video's %d", path, len(got), len(f.video))
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Errorf("%s.part is left: %v", path, err)
	}
}

func TestDownloadToFolder(t *testing.T) {
	f := newFake(t, 500_000)
	dir := t.TempDir()
	d, err := f.client().Download(context.Background(), "https://dood.la/e/"+goodCode, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "Test clip 360P.mp4")
	if d.Path != want || d.Title != fakeTitle || d.Code != goodCode || d.Bytes != 500_000 || d.Resumed != 0 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, want)
	if _, ranges, bad := f.state(); !slices.Equal(ranges, []string{""}) || bad != 0 {
		t.Errorf("ranges %q, bad referers %d", ranges, bad)
	}
}

// A folder that ends in a slash is made; a file path is used as it is,
// its folder made.
func TestDownloadTargets(t *testing.T) {
	f := newFake(t, 10_000)
	c := f.client()
	dir := t.TempDir()
	d, err := c.Download(context.Background(), goodCode, filepath.Join(dir, "new")+string(filepath.Separator))
	if err != nil || d.Path != filepath.Join(dir, "new", "Test clip 360P.mp4") {
		t.Fatalf("%+v, %v", d, err)
	}
	f.check(t, d.Path)
	file := filepath.Join(dir, "sub", "mine.mp4")
	d, err = c.Download(context.Background(), goodCode, file)
	if err != nil || d.Path != file {
		t.Fatalf("%+v, %v", d, err)
	}
	f.check(t, file)
}

// An existing file is never overwritten; out must be absolute; errors of
// the page come back before any file is made.
func TestDownloadRefused(t *testing.T) {
	f := newFake(t, 10_000)
	c := f.client()
	dir := t.TempDir()
	path := filepath.Join(dir, "Test clip 360P.mp4")
	os.WriteFile(path, []byte("mine"), 0o644)
	if _, err := c.Download(context.Background(), goodCode, dir); !errors.Is(err, ErrExists) {
		t.Errorf("existing: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "mine" {
		t.Errorf("the file was changed: %q", b)
	}
	if _, err := c.Download(context.Background(), goodCode, "videos"); !errors.Is(err, ErrBadPath) {
		t.Errorf("relative: %v", err)
	}
	if _, err := c.Download(context.Background(), missingCode, dir); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := c.Download(context.Background(), "https://vidara.to/e/abcdefghij", dir); !errors.Is(err, ErrNotDood) {
		t.Errorf("not dood: %v", err)
	}
	if _, ranges, _ := f.state(); len(ranges) != 0 {
		t.Errorf("the video was asked: %q", ranges)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("files left: %v", entries)
	}
}

// A .part left by a cut-off download is resumed with Range on a fresh
// link: 206 adds to it.
func TestDownloadResume206(t *testing.T) {
	f := newFake(t, 200_000)
	file := filepath.Join(t.TempDir(), "v.mp4")
	os.WriteFile(file+".part", f.video[:123_456], 0o644)
	d, err := f.client().Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.Bytes != 200_000 || d.Resumed != 123_456 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, file)
	if _, ranges, _ := f.state(); !slices.Equal(ranges, []string{"bytes=123456-"}) {
		t.Errorf("ranges = %q", ranges)
	}
}

// A server that ignores the Range (200) starts the .part over.
func TestDownloadResume200(t *testing.T) {
	f := newFake(t, 200_000)
	f.ignoreRange = true
	file := filepath.Join(t.TempDir(), "v.mp4")
	os.WriteFile(file+".part", bytes.Repeat([]byte("x"), 50_000), 0o644)
	d, err := f.client().Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.Bytes != 200_000 || d.Resumed != 0 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, file)
}

// 416 to a .part of the video's size: it is complete.
func TestDownloadResume416(t *testing.T) {
	f := newFake(t, 200_000)
	file := filepath.Join(t.TempDir(), "v.mp4")
	os.WriteFile(file+".part", f.video, 0o644)
	d, err := f.client().Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.Bytes != 200_000 || d.Resumed != 200_000 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, file)
	if _, ranges, _ := f.state(); !slices.Equal(ranges, []string{"bytes=200000-"}) {
		t.Errorf("ranges = %q", ranges)
	}
}

// A .part bigger than the video gets 416 with the smaller size: it starts
// over.
func TestDownloadResume416Bigger(t *testing.T) {
	f := newFake(t, 100_000)
	file := filepath.Join(t.TempDir(), "v.mp4")
	os.WriteFile(file+".part", make([]byte, 150_000), 0o644)
	d, err := f.client().Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 0 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, file)
	if _, ranges, _ := f.state(); !slices.Equal(ranges, []string{"bytes=150000-", ""}) {
		t.Errorf("ranges = %q", ranges)
	}
}

// Dropped connections are resumed from where they stopped, each on a
// fresh link (a new /pass_md5/).
func TestDownloadCutRetried(t *testing.T) {
	f := newFake(t, 300_000)
	f.cuts, f.cutAfter = 2, 100_000
	file := filepath.Join(t.TempDir(), "v.mp4")
	d, err := f.client().Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	f.check(t, file)
	passes, ranges, _ := f.state()
	if !slices.Equal(ranges, []string{"", "bytes=100000-", "bytes=200000-"}) || passes != 3 || d.Resumed != 0 {
		t.Errorf("ranges %q, passes %d, %+v", ranges, passes, d)
	}
}

// More drops in a row than the retries is an error, and the .part keeps
// what came.
func TestDownloadCutGivesUp(t *testing.T) {
	f := newFake(t, 300_000)
	f.cuts, f.cutAfter = 100, 0
	file := filepath.Join(t.TempDir(), "v.mp4")
	_, err := f.client(WithRetries(2, time.Millisecond)).Download(context.Background(), goodCode, file)
	if err == nil || !strings.Contains(err.Error(), "gave up after 3 tries") {
		t.Fatalf("err = %v", err)
	}
	if _, ranges, _ := f.state(); len(ranges) != 3 {
		t.Errorf("ranges = %q", ranges)
	}
	if _, err := os.Stat(file + ".part"); err != nil {
		t.Errorf(".part: %v", err)
	}
}

// A stalled connection is given up after the stall timeout and resumed.
func TestDownloadStallRetried(t *testing.T) {
	f := newFake(t, 200_000)
	f.hangs, f.cutAfter = 1, 80_000
	file := filepath.Join(t.TempDir(), "v.mp4")
	if _, err := f.client(WithStallTimeout(200*time.Millisecond)).Download(context.Background(), goodCode, file); err != nil {
		t.Fatal(err)
	}
	f.check(t, file)
	if _, ranges, _ := f.state(); !slices.Equal(ranges, []string{"", "bytes=80000-"}) {
		t.Errorf("ranges = %q", ranges)
	}
}

// A size that changes between tries, or more bytes than the size, is
// ErrWrongSize, and the mixed .part is removed.
func TestDownloadWrongSize(t *testing.T) {
	f := newFake(t, 200_000)
	f.cuts, f.cutAfter, f.lieTotal = 1, 50_000, 250_000
	file := filepath.Join(t.TempDir(), "v.mp4")
	c := f.client()
	if _, err := c.Download(context.Background(), goodCode, file); !errors.Is(err, ErrWrongSize) || !strings.Contains(err.Error(), "changed") {
		t.Errorf("size changed: %v", err)
	}
	if _, err := os.Stat(file + ".part"); !os.IsNotExist(err) {
		t.Errorf(".part left: %v", err)
	}

	g := newFake(t, 200_000)
	g.overflow = true
	if _, err := g.client().Download(context.Background(), goodCode, file); !errors.Is(err, ErrWrongSize) || !strings.Contains(err.Error(), "more than") {
		t.Errorf("overflow: %v", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("file made: %v", err)
	}
}

// Cancelling stops the download with ctx's error and keeps the .part,
// which the next call resumes.
func TestDownloadCancelKeepsPart(t *testing.T) {
	f := newFake(t, 300_000)
	f.hangs, f.cutAfter = 1, 120_000
	file := filepath.Join(t.TempDir(), "v.mp4")
	c := f.client()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// Cancel once the hanging answer's bytes are all in the .part.
		<-f.hung
		for {
			if fi, err := os.Stat(file + ".part"); err == nil && fi.Size() >= 120_000 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := c.Download(ctx, goodCode, file); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if fi, err := os.Stat(file + ".part"); err != nil || fi.Size() != 120_000 {
		t.Fatalf(".part: %v, %v", fi, err)
	}
	d, err := c.Download(context.Background(), goodCode, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != 120_000 {
		t.Errorf("downloaded = %+v", d)
	}
	f.check(t, file)
}
