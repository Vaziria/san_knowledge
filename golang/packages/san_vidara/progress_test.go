package san_vidara

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote_apps"
	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
)

// DownloadVideoProgress of the fake, by link: "refused" is refused before
// anything; "midway" fails after two progress events; "slow" sends one and
// then waits until the call is cancelled; "many" sends ten; any other three,
// then done.
func (f *remoteFake) DownloadVideoProgress(ctx context.Context, r *connect.Request[vidarav1.DownloadVideoRequest], st *connect.ServerStream[vidarav1.DownloadVideoEvent]) error {
	f.mu.Lock()
	f.browsers = append(f.browsers, r.Msg.Browser)
	f.mu.Unlock()
	send := func(pct float64) error {
		ev := &vidarav1.DownloadVideoProgressEvent{SegmentsDone: uint32(pct / 10), SegmentsTotal: 10, Percent: pct}
		return st.Send(&vidarav1.DownloadVideoEvent{Event: &vidarav1.DownloadVideoEvent_Progress{Progress: ev}})
	}
	pcts := []float64{0, 100.0 / 3, 200.0 / 3}
	switch r.Msg.Link {
	case "refused":
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("vidara: the browser is not signed in to Vidara"))
	case "midway":
		send(10)
		send(20)
		return connect.NewError(connect.CodeAborted, errors.New("the page's fetch failed"))
	case "slow":
		send(10)
		<-ctx.Done()
		return ctx.Err()
	case "many":
		pcts = []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}
	}
	for _, p := range pcts {
		if err := send(p); err != nil {
			return err
		}
	}
	return st.Send(&vidarav1.DownloadVideoEvent{Event: &vidarav1.DownloadVideoEvent_Done{Done: &vidarav1.DownloadVideoResponse{Path: r.Msg.Out + "/test.mp4", Title: "test", Code: sampleCode, Stream: "1280x720, 3.0 Mbps", Bytes: 42}}})
}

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

// Without San Remote, the one value is ErrNoRemote, then the channel closes.
func TestDownloadWithProgressNoRemote(t *testing.T) {
	progress, final := all(t, New().DownloadWithProgress(context.Background(), sampleCode, "D:/videos"))
	if len(progress) != 0 || !errors.Is(final.Err, ErrNoRemote) || final.IsCompleted {
		t.Errorf("progress %v, final %+v", progress, final)
	}
}

// Progress values from San Remote's stream, then IsCompleted with what was
// saved, in the client's browser.
func TestDownloadWithProgress(t *testing.T) {
	f, c := newRemote(t)
	progress, final := all(t, c.DownloadWithProgress(context.Background(), sampleCode, "D:/videos"))
	if len(progress) != 3 || progress[0] != 0 {
		t.Errorf("progress = %v, want the stream's 3", progress)
	}
	rising(t, progress)
	if !final.IsCompleted || final.Err != nil || final.Percent != 100 || final.Downloaded == nil {
		t.Fatalf("final = %+v", final)
	}
	if d := final.Downloaded; d.Path != "D:/videos/test.mp4" || d.Bytes != 42 || d.Code != sampleCode || d.Stream != "1280x720, 3.0 Mbps" {
		t.Errorf("downloaded = %+v", d)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.browsers) != 1 || f.browsers[0] != "Chrome" {
		t.Errorf("browsers = %v", f.browsers)
	}
}

// A receiver that falls behind misses the older progress values, never the
// newest one or the final one.
func TestDownloadWithProgressSlowReceiver(t *testing.T) {
	_, c := newRemote(t)
	ch := c.DownloadWithProgress(context.Background(), "many", "D:/videos")
	waitGone(t)
	progress, final := all(t, ch)
	if len(progress) > progressBuffer-1 || len(progress) == 0 || progress[len(progress)-1] != 90 {
		t.Errorf("progress = %v, want at most %d ending with 90", progress, progressBuffer-1)
	}
	rising(t, progress)
	if !final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
}

// San Remote's errors end the channel with Err, mapped as Download maps
// them: before anything, and mid-way after some progress.
func TestDownloadWithProgressErrors(t *testing.T) {
	_, c := newRemote(t)
	progress, final := all(t, c.DownloadWithProgress(context.Background(), "refused", "D:/videos"))
	if len(progress) != 0 || !errors.Is(final.Err, san_remote_apps.ErrRefused) || !errors.Is(final.Err, san_remote_apps.ErrNotSignedIn) {
		t.Errorf("refused: progress %v, final %+v", progress, final)
	}
	progress, final = all(t, c.DownloadWithProgress(context.Background(), "midway", "D:/videos"))
	if len(progress) != 2 || !errors.Is(final.Err, san_remote_apps.ErrAborted) || final.IsCompleted || final.Downloaded != nil {
		t.Errorf("midway: progress %v, final %+v", progress, final)
	}
}

// Cancelling ctx stops the download: the final value is ctx's error and
// the channel closes; a receiver that stops reading does not keep the
// goroutine.
func TestDownloadWithProgressCancel(t *testing.T) {
	_, c := newRemote(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.DownloadWithProgress(ctx, "slow", "D:/videos")
	if p := <-ch; p.Percent != 10 {
		t.Fatalf("first value = %+v", p)
	}
	cancel()
	progress, final := all(t, ch)
	if len(progress) != 0 || !errors.Is(final.Err, context.Canceled) {
		t.Errorf("progress %v, final %+v", progress, final)
	}

	// Nobody reads after the cancel.
	ctx, cancel = context.WithCancel(context.Background())
	ch = c.DownloadWithProgress(ctx, "slow", "D:/videos")
	<-ch
	cancel()
	waitGone(t)
}

// waitGone waits until no DownloadWithProgress or UploadWithProgress
// goroutine (progressChan's) is left.
func waitGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "san_vidara.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
