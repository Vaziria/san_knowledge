package san_byse

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// An MP4 source is saved as it is, named after the title, through .part.
func TestDownloadMP4(t *testing.T) {
	f, c := newFake(t, 0, 0)
	dir := t.TempDir()
	progress, final := all(t, c.DownloadWithProgress(context.Background(), "https://bysekoze.com/e/"+mp4Code, dir))
	if final.Err != nil {
		t.Fatal(final.Err)
	}
	rising(t, progress)
	d := final.Downloaded
	if d.Path != filepath.Join(dir, foldedTitle+".mp4") || d.Kind != KindMP4 || d.Bytes != 50000 || d.Resumed != 0 || d.Duration != 101 || d.Code != mp4Code {
		t.Errorf("Downloaded = %+v", d)
	}
	checkFile(t, d.Path, f.mp4)
	noPart(t, dir)
	if got := f.requests(); !slices.Equal(got, []string{"mp4"}) {
		t.Errorf("requests = %v", got)
	}
	if _, err := c.Download(context.Background(), mp4Code, dir); !errors.Is(err, ErrExists) {
		t.Errorf("again: %v", err)
	}
}

// A .part left before is asked for from where it ends; a server that
// ignores the Range starts it over; a complete .part (416) is only
// renamed.
func TestDownloadMP4Resume(t *testing.T) {
	for _, tc := range []struct {
		name    string
		have    int
		ignore  bool
		reqs    []string
		resumed int64
	}{
		{"range", 20000, false, []string{"mp4@bytes=20000-"}, 20000},
		{"ignored", 20000, true, []string{"mp4@bytes=20000-"}, 0},
		{"complete", 50000, false, []string{"mp4@bytes=50000-"}, 50000},
	} {
		f, c := newFake(t, 0, 0)
		f.ignoreRange = tc.ignore
		dir := t.TempDir()
		out := filepath.Join(dir, "v.mp4")
		os.WriteFile(out+".part", f.mp4[:tc.have], 0o644)
		progress, final := all(t, c.DownloadWithProgress(context.Background(), mp4Code, out))
		if final.Err != nil {
			t.Fatalf("%s: %v", tc.name, final.Err)
		}
		rising(t, progress)
		if tc.name == "range" && (len(progress) == 0 || progress[0] != 40) {
			t.Errorf("%s: progress %v, want it to start at 40", tc.name, progress)
		}
		if final.Downloaded.Resumed != tc.resumed || !slices.Equal(f.requests(), tc.reqs) {
			t.Errorf("%s: %+v, requests %v", tc.name, final.Downloaded, f.requests())
		}
		checkFile(t, out, f.mp4)
		noPart(t, dir)
	}
}

// A connection cut mid-way is resumed with a fresh link from the API.
func TestDownloadMP4Cut(t *testing.T) {
	f, c := newFake(t, 0, 0)
	f.cut[-1] = 17000
	d, err := c.Download(context.Background(), mp4Code, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := f.requests(); !slices.Equal(got, []string{"mp4", "mp4@bytes=17000-"}) {
		t.Errorf("requests = %v", got)
	}
	if got := f.apiCalls(); len(got) != 2 {
		t.Errorf("API calls = %v, want a fresh read for the retry", got)
	}
	checkFile(t, d.Path, f.mp4)
	// 503 every time: the tries run out, keeping the .part; 404 is final.
	f2, c2 := newFake(t, 0, 0)
	f2.status[-1] = 503
	dir := t.TempDir()
	if _, err := c2.Download(context.Background(), mp4Code, dir); err == nil || !strings.Contains(err.Error(), "failed after 4 tries") {
		t.Errorf("503: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, foldedTitle+".mp4.part")); err != nil {
		t.Errorf("the .part is gone: %v", err)
	}
	f3, c3 := newFake(t, 0, 0)
	f3.status[-1] = 404
	if _, err := c3.Download(context.Background(), mp4Code, t.TempDir()); !errors.Is(err, ErrNotFound) || len(f3.requests()) != 1 {
		t.Errorf("404: %v, %v", err, f3.requests())
	}
}

// Cancelling an MP4 download keeps the .part and leaves no goroutine; the
// next call goes on from it.
func TestDownloadMP4Cancel(t *testing.T) {
	f, c := newFake(t, 0, 0)
	f.block = -1
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.DownloadWithProgress(ctx, mp4Code, dir)
	select {
	case <-f.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the MP4 was not asked")
	}
	part := filepath.Join(dir, foldedTitle+".mp4.part")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if fi, err := os.Stat(part); err == nil && fi.Size() == 25000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first half did not reach the .part")
		}
	}
	cancel()
	_, final := all(t, ch)
	if !errors.Is(final.Err, context.Canceled) {
		t.Errorf("final = %+v", final)
	}
	waitGone(t)
	fi, err := os.Stat(part)
	if err != nil {
		t.Fatalf("the .part is gone: %v", err)
	}
	f.mu.Lock()
	f.block, f.reqs = -2, nil
	f.mu.Unlock()
	d, err := c.Download(context.Background(), mp4Code, dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Resumed != fi.Size() || fi.Size() == 0 || !slices.Equal(f.requests(), []string{"mp4@bytes=25000-"}) {
		t.Errorf("resume: %+v (part %d), requests %v", d, fi.Size(), f.requests())
	}
	checkFile(t, d.Path, f.mp4)
}
