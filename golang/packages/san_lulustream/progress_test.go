package san_lulustream

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Values come at most every c.every: with a long one, only the first
// value and the one after the last segment are sent, then the final.
func TestDownloadProgressThrottled(t *testing.T) {
	_, c := newFake(t, 6, 1000)
	c.every = time.Hour
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir()))
	if !slices.Equal(progress, []float64{0}) || !final.IsCompleted || final.Percent != 100 {
		t.Errorf("progress %v, final %+v", progress, final)
	}
}

// Every segment's end is a progress value, rising by segments.
func TestDownloadProgressSteps(t *testing.T) {
	_, c := newFake(t, 4, 1000)
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir()))
	if !final.IsCompleted || final.Percent != 100 || final.Downloaded == nil || final.Err != nil {
		t.Fatalf("final = %+v", final)
	}
	rising(t, progress)
	for _, want := range []float64{0, 25, 50, 75} {
		if !slices.Contains(progress, want) {
			t.Errorf("progress %v lacks %v", progress, want)
		}
	}
}

// A receiver that falls behind misses older progress values, never the
// newest or the final one.
func TestDownloadProgressSlowReceiver(t *testing.T) {
	_, c := newFake(t, 10, 1000)
	ch := c.DownloadWithProgress(context.Background(), sampleCode, t.TempDir())
	waitGone(t) // the download ends without anybody reading
	progress, final := all(t, ch)
	if len(progress) == 0 || len(progress) > progressBuffer-1 || progress[len(progress)-1] < 89 {
		t.Errorf("progress = %v, want at most %d ending at 90", progress, progressBuffer-1)
	}
	rising(t, progress)
	if !final.IsCompleted || final.Downloaded == nil {
		t.Errorf("final = %+v", final)
	}
}

// Errors before anything end the channel with one Err value.
func TestDownloadWithProgressErrors(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	for link, want := range map[string]error{goneCode: ErrNotFound, deletedCode: ErrNotFound, "nope nope": ErrBadLink, emptyCode: ErrNoVideo} {
		progress, final := all(t, c.DownloadWithProgress(context.Background(), link, t.TempDir()))
		if len(progress) != 0 || !errors.Is(final.Err, want) || final.IsCompleted || final.Downloaded != nil {
			t.Errorf("%s: progress %v, final %+v", link, progress, final)
		}
	}
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, "relative/dir"))
	if len(progress) != 0 || !errors.Is(final.Err, ErrBadPath) {
		t.Errorf("relative: %v %+v", progress, final)
	}
	// A ctx cancelled before the start: ctx's error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, final = all(t, c.DownloadWithProgress(ctx, sampleCode, t.TempDir()))
	if !errors.Is(final.Err, context.Canceled) {
		t.Errorf("cancelled: %+v", final)
	}
	waitGone(t)
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		sampleTitle:            sampleTitle,
		`a<b>c:"d"/e\f|g?h*`:   "a b c d e f g h",
		"  clip.mp4 ":          "clip",
		"con":                  "con_",
		"...":                  "video",
		"x\x00y\ty":            "x y y",
		"vidssave com  눈 360P": "vidssave com 눈 360P",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}
