package san_vidara

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote_apps"
	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
)

// UploadVideoProgress of the fake, by title: "refused" is refused before
// anything; "midway" fails after two progress events; "slow" sends one and
// then waits until the call is cancelled; "many" sends ten; any other three
// (the last with the page's speed), then done.
func (f *remoteFake) UploadVideoProgress(ctx context.Context, r *connect.Request[vidarav1.UploadVideoRequest], st *connect.ServerStream[vidarav1.UploadVideoEvent]) error {
	f.mu.Lock()
	f.browsers = append(f.browsers, r.Msg.Browser)
	f.upload = r.Msg
	f.mu.Unlock()
	send := func(pct float64, speed, left string) error {
		ev := &vidarav1.UploadVideoProgressEvent{Percent: pct, Speed: speed, Left: left}
		return st.Send(&vidarav1.UploadVideoEvent{Event: &vidarav1.UploadVideoEvent_Progress{Progress: ev}})
	}
	pcts := []float64{0, 5, 50}
	switch r.Msg.Title {
	case "refused":
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("vidara: the browser is not signed in to Vidara"))
	case "midway":
		send(10, "", "")
		send(20, "", "")
		return connect.NewError(connect.CodeAborted, errors.New("Vidara refused the upload"))
	case "slow":
		send(10, "", "")
		<-ctx.Done()
		return ctx.Err()
	case "many":
		pcts = []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}
	}
	for i, p := range pcts {
		speed, left := "", ""
		if i == len(pcts)-1 {
			speed, left = "Upload speed: 2.1 Mb/s", "10 sec left"
		}
		if err := send(p, speed, left); err != nil {
			return err
		}
	}
	return st.Send(&vidarav1.UploadVideoEvent{Event: &vidarav1.UploadVideoEvent_Done{Done: &vidarav1.UploadVideoResponse{Video: &vidarav1.Video{Code: sampleCode, Title: r.Msg.Title, Url: "https://vidara.to/v/" + sampleCode, Status: "Processing"}}}})
}

// allUp reads ch until it is closed, failing after 10 s.
func allUp(t *testing.T, ch <-chan *UploadProgress) (progress []*UploadProgress, final *UploadProgress) {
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
				if p.Video != nil {
					t.Errorf("a progress value with Video: %+v", p)
				}
				progress = append(progress, p)
			}
		case <-timeout:
			t.Fatal("the channel was not closed in 10s")
		}
	}
}

func percents(ps []*UploadProgress) []float64 {
	out := make([]float64, len(ps))
	for i, p := range ps {
		out[i] = p.Percent
	}
	return out
}

// Without San Remote, the one value is ErrNoRemote, then the channel closes.
func TestUploadWithProgressNoRemote(t *testing.T) {
	progress, final := allUp(t, New().UploadWithProgress(context.Background(), "D:/videos/a.mp4", "", ""))
	if len(progress) != 0 || !errors.Is(final.Err, ErrNoRemote) || final.IsCompleted {
		t.Errorf("progress %v, final %+v", progress, final)
	}
}

// Progress values from San Remote's stream (with the page's speed text),
// then IsCompleted with the video, in the client's browser.
func TestUploadWithProgress(t *testing.T) {
	f, c := newRemote(t)
	progress, final := allUp(t, c.UploadWithProgress(context.Background(), "D:/videos/night.mp4", "Night Train", "Promo/2026"))
	pcts := percents(progress)
	if len(pcts) != 3 || pcts[0] != 0 {
		t.Errorf("progress = %v, want the stream's 3", pcts)
	}
	rising(t, pcts)
	if p := progress[len(progress)-1]; p.Speed != "Upload speed: 2.1 Mb/s" || p.Left != "10 sec left" {
		t.Errorf("last progress = %+v, want the page's speed and time left", p)
	}
	if !final.IsCompleted || final.Err != nil || final.Percent != 100 || final.Video == nil {
		t.Fatalf("final = %+v", final)
	}
	if v := final.Video; v.Code != sampleCode || v.Title != "Night Train" || v.Status != "Processing" {
		t.Errorf("video = %+v", v)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.browsers) != 1 || f.browsers[0] != "Chrome" {
		t.Errorf("browsers = %v", f.browsers)
	}
	if u := f.upload; u.File != "D:/videos/night.mp4" || u.Title != "Night Train" || u.Folder != "Promo/2026" {
		t.Errorf("sent %v", u)
	}
}

// A receiver that falls behind misses the older progress values, never the
// newest one or the final one.
func TestUploadWithProgressSlowReceiver(t *testing.T) {
	_, c := newRemote(t)
	ch := c.UploadWithProgress(context.Background(), "D:/videos/a.mp4", "many", "")
	waitGone(t)
	progress, final := allUp(t, ch)
	pcts := percents(progress)
	if len(pcts) > progressBuffer-1 || len(pcts) == 0 || pcts[len(pcts)-1] != 90 {
		t.Errorf("progress = %v, want at most %d ending with 90", pcts, progressBuffer-1)
	}
	rising(t, pcts)
	if !final.IsCompleted {
		t.Errorf("final = %+v", final)
	}
}

// San Remote's errors end the channel with Err, mapped as Upload maps them:
// before anything, and mid-way after some progress.
func TestUploadWithProgressErrors(t *testing.T) {
	_, c := newRemote(t)
	progress, final := allUp(t, c.UploadWithProgress(context.Background(), "D:/videos/a.mp4", "refused", ""))
	if len(progress) != 0 || !errors.Is(final.Err, san_remote_apps.ErrRefused) || !errors.Is(final.Err, san_remote_apps.ErrNotSignedIn) {
		t.Errorf("refused: progress %v, final %+v", progress, final)
	}
	progress, final = allUp(t, c.UploadWithProgress(context.Background(), "D:/videos/a.mp4", "midway", ""))
	if len(progress) != 2 || !errors.Is(final.Err, san_remote_apps.ErrAborted) || final.IsCompleted || final.Video != nil {
		t.Errorf("midway: progress %v, final %+v", percents(progress), final)
	}
}

// Cancelling ctx stops the upload: the final value is ctx's error and the
// channel closes; a receiver that stops reading does not keep the
// goroutine.
func TestUploadWithProgressCancel(t *testing.T) {
	_, c := newRemote(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.UploadWithProgress(ctx, "D:/videos/a.mp4", "slow", "")
	if p := <-ch; p.Percent != 10 {
		t.Fatalf("first value = %+v", p)
	}
	cancel()
	progress, final := allUp(t, ch)
	if len(progress) != 0 || !errors.Is(final.Err, context.Canceled) {
		t.Errorf("progress %v, final %+v", percents(progress), final)
	}

	ctx, cancel = context.WithCancel(context.Background())
	ch = c.UploadWithProgress(ctx, "D:/videos/a.mp4", "slow", "")
	<-ch
	cancel()
	waitGone(t)
}
