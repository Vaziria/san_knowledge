package san_streamtape

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// all reads ch until it is closed, failing after 10 s.
func all(t *testing.T, ch <-chan *DownloadProgress) (progress []float64, final *DownloadProgress) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case p, ok := <-ch:
			if !ok {
				if final == nil {
					t.Fatal("closed without a final value")
				}
				return progress, final
			}
			if final != nil {
				t.Fatalf("a value after the final one: %+v", p)
			}
			if p.IsCompleted || p.Err != nil {
				final = p
			} else {
				if p.Downloaded != nil {
					t.Errorf("a progress value with Downloaded: %+v", p)
				}
				progress = append(progress, p.Percent)
			}
		case <-timeout:
			t.Fatal("the channel was not closed in 10s")
		}
	}
}

func rising(t *testing.T, progress []float64) {
	t.Helper()
	for i, p := range progress {
		if p < 0 || p >= 100 || (i > 0 && p <= progress[i-1]) {
			t.Errorf("progress %v is not rising below 100", progress)
			return
		}
	}
}

// Progress by bytes, rising from 0, then IsCompleted with 100 and what was
// saved, then closed.
func TestDownloadWithProgress(t *testing.T) {
	f := newFake(t, 400_000)
	f.chunk, f.pause = 50_000, 5*time.Millisecond
	dir := t.TempDir()
	progress, final := all(t, f.client().DownloadWithProgress(context.Background(), goodCode, dir))
	if len(progress) < 2 || progress[0] != 0 {
		t.Errorf("progress = %v", progress)
	}
	rising(t, progress)
	if !final.IsCompleted || final.Err != nil || final.Percent != 100 || final.Downloaded == nil {
		t.Fatalf("final = %+v", final)
	}
	f.check(t, final.Downloaded.Path)
}

// A resumed download starts its progress at the .part's share.
func TestDownloadWithProgressResumed(t *testing.T) {
	f := newFake(t, 400_000)
	f.cuts, f.cutAfter = 1, 200_000
	progress, final := all(t, f.client().DownloadWithProgress(context.Background(), goodCode, t.TempDir()))
	rising(t, progress)
	if !final.IsCompleted || final.Downloaded.Bytes != 400_000 {
		t.Fatalf("final = %+v", final)
	}
}

// With the default pace, at most about four values a second.
func TestDownloadWithProgressPace(t *testing.T) {
	f := newFake(t, 400_000)
	f.chunk, f.pause = 10_000, 25*time.Millisecond // 40 chunks, about 1 s
	c := f.client()
	c.every = 250 * time.Millisecond
	start := time.Now()
	progress, final := all(t, c.DownloadWithProgress(context.Background(), goodCode, t.TempDir()))
	secs := time.Since(start).Seconds()
	if !final.IsCompleted {
		t.Fatalf("final = %+v", final)
	}
	if limit := int(secs*4) + 2; len(progress) > limit {
		t.Errorf("%d progress values in %.2fs (at most %d)", len(progress), secs, limit)
	}
	rising(t, progress)
}

// A receiver that falls behind misses older progress values, never the
// final one, and the download does not wait for it.
func TestDownloadWithProgressSlowReceiver(t *testing.T) {
	f := newFake(t, 400_000)
	f.chunk = 4_000 // 100 progress values
	ch := f.client().DownloadWithProgress(context.Background(), goodCode, t.TempDir())
	waitGone(t)
	progress, final := all(t, ch)
	if len(progress) > progressBuffer-1 || len(progress) == 0 {
		t.Errorf("progress = %v, want 1 to %d", progress, progressBuffer-1)
	}
	rising(t, progress)
	if !final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
}

// Errors are the one final value: before anything, with no progress.
func TestDownloadWithProgressErrors(t *testing.T) {
	f := newFake(t, 1000)
	c := f.client()
	for link, want := range map[string]error{goneCode: ErrNotFound, "https://mixdrop.top/e/7kk6jnjvfd4dkzm": ErrNotStreamtape, noscriptCode: ErrNoVideo, decoyjsCode: ErrNoVideo} {
		progress, final := all(t, c.DownloadWithProgress(context.Background(), link, t.TempDir()))
		if len(progress) != 0 || !errors.Is(final.Err, want) || final.IsCompleted || final.Downloaded != nil {
			t.Errorf("%s: progress %v, final %+v", link, progress, final)
		}
	}
	progress, final := all(t, c.DownloadWithProgress(context.Background(), goodCode, "relative"))
	if len(progress) != 0 || !errors.Is(final.Err, ErrBadPath) {
		t.Errorf("relative: progress %v, final %+v", progress, final)
	}
}

// Cancelling ctx ends the channel with ctx's error and keeps the .part; a
// receiver that stops reading does not keep the goroutine.
func TestDownloadWithProgressCancel(t *testing.T) {
	f := newFake(t, 300_000)
	f.hangs, f.cutAfter = 2, 100_000
	dir := t.TempDir()
	c := f.client()
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.DownloadWithProgress(ctx, goodCode, dir)
	if p := <-ch; p.Err != nil || p.IsCompleted {
		t.Fatalf("first value = %+v", p)
	}
	<-f.hung
	cancel()
	_, final := all(t, ch)
	if !errors.Is(final.Err, context.Canceled) || final.IsCompleted {
		t.Errorf("final %+v", final)
	}
	part := filepath.Join(dir, fakeFile+".part")
	if _, err := os.Stat(part); err != nil {
		t.Errorf(".part: %v", err)
	}

	// Nobody reads after the cancel.
	ctx, cancel = context.WithCancel(context.Background())
	ch = c.DownloadWithProgress(ctx, goodCode, dir)
	<-ch
	<-f.hung
	cancel()
	waitGone(t)
}

// waitGone waits until no DownloadWithProgress goroutine (progressChan's)
// is left.
func waitGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "san_streamtape.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
