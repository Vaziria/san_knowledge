package san_mixdrop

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

// Progress by bytes, rising from 0, then IsCompleted with what was saved.
func TestDownloadWithProgress(t *testing.T) {
	f, c := newFake(t)
	f.edit(func(v *video) { v.delay = time.Millisecond })
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir()))
	if len(progress) < 5 || progress[0] != 0 {
		t.Errorf("progress = %v, want many from 0", progress)
	}
	rising(t, progress)
	if !final.IsCompleted || final.Err != nil || final.Percent != 100 || final.Downloaded == nil {
		t.Fatalf("final = %+v", final)
	}
	if d := final.Downloaded; d.Bytes != 200<<10 || d.Code != sampleCode || filepath.Base(d.Path) != sampleFile {
		t.Errorf("downloaded = %+v", d)
	}
}

// At most about four values a second.
func TestDownloadWithProgressThrottled(t *testing.T) {
	f, c := newFake(t)
	c.every = 250 * time.Millisecond
	f.edit(func(v *video) { v.delay = 12 * time.Millisecond }) // 50 chunks: some 600 ms
	start := time.Now()
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir()))
	took := time.Since(start)
	if most := int(took/c.every) + 2; len(progress) < 2 || len(progress) > most {
		t.Errorf("progress = %v in %s, want 2 to %d", progress, took, most)
	}
	rising(t, progress)
	if !final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
}

// A resumed .part starts the progress where it ends.
func TestDownloadWithProgressResumed(t *testing.T) {
	f, c := newFake(t)
	path := partFile(t, f.videos[sampleCode].data[:51200])
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, path))
	if len(progress) == 0 || progress[0] != 25 {
		t.Errorf("progress = %v, want from 25", progress)
	}
	rising(t, progress)
	if !final.IsCompleted || final.Downloaded.Resumed != 51200 {
		t.Errorf("final = %+v", final)
	}
}

// A receiver that falls behind misses the older progress values, never the
// final one.
func TestDownloadWithProgressSlowReceiver(t *testing.T) {
	_, c := newFake(t)
	ch := c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir())
	waitGone(t)
	progress, final := all(t, ch)
	if len(progress) > progressBuffer-1 || len(progress) == 0 || progress[len(progress)-1] < 90 {
		t.Errorf("progress = %v, want at most %d, the last of them late", progress, progressBuffer-1)
	}
	rising(t, progress)
	if !final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
}

// Errors end the channel with Err: before anything, and mid-way after
// some progress.
func TestDownloadWithProgressErrors(t *testing.T) {
	f, c := newFake(t)
	progress, final := all(t, c.DownloadWithProgress(context.Background(), "sorrysorry", t.TempDir()))
	if len(progress) != 0 || !errors.Is(final.Err, ErrNotFound) || final.IsCompleted {
		t.Errorf("not found: progress %v, final %+v", progress, final)
	}
	c.retries = 0
	f.edit(func(v *video) { v.cuts = []int64{100000} })
	progress, final = all(t, c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir()))
	if len(progress) == 0 || progress[len(progress)-1] >= 50 || final.Err == nil || !strings.Contains(final.Err.Error(), "broke off at 100000 bytes") || final.IsCompleted || final.Downloaded != nil {
		t.Errorf("midway: progress %v, final %+v", progress, final)
	}
	rising(t, progress)
}

// Cancelling ctx stops the download: the final value is ctx's error, the
// channel closes and the .part is kept for the next call, which resumes
// it; a receiver that stops reading does not keep the goroutine.
func TestDownloadWithProgressCancel(t *testing.T) {
	f, c := newFake(t)
	f.edit(func(v *video) { v.hold = true })
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.DownloadWithProgress(ctx, sampleCode, dir)
	for p := range ch {
		if p.Err != nil || p.IsCompleted {
			t.Fatalf("ended before the cancel: %+v", p)
		}
		if p.Percent >= 49 {
			break
		}
	}
	cancel()
	_, final := all(t, ch)
	if !errors.Is(final.Err, context.Canceled) || !strings.Contains(final.Err.Error(), "kept in") {
		t.Errorf("final %+v", final)
	}
	part := filepath.Join(dir, sampleFile+".part")
	if fi, err := os.Stat(part); err != nil || fi.Size() != 102400 {
		t.Fatalf(".part: %v %v", fi, err)
	}
	d, err := c.Download(context.Background(), sampleCode, dir)
	if err != nil || d.Resumed != 102400 {
		t.Fatalf("resume: %+v %v", d, err)
	}
	check(t, d.Path, f.videos[sampleCode].data)

	// Nobody reads after the cancel.
	f.edit(func(v *video) { v.hold = true })
	ctx, cancel = context.WithCancel(context.Background())
	ch = c.DownloadWithProgress(ctx, sampleCode, t.TempDir())
	<-ch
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
		if !strings.Contains(stacks, "san_mixdrop.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
