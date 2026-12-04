package api

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote/pagetest"
	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1/vidarav1connect"
	"github.com/wargasipil/san_remote_apps/sites/vidara"
)

// uploadOn serves an api whose Vidara works in b, on loopback.
func uploadOn(t *testing.T, b *pagetest.Uploader) vidarav1connect.VidaraServiceClient {
	t.Helper()
	ts := httptest.NewServer((&API{Vidara: &vidara.Service{B: b}}).Handler())
	t.Cleanup(ts.Close)
	return vidarav1connect.NewVidaraServiceClient(ts.Client(), ts.URL)
}

// clipFile is a video file of Vidara's least size.
func clipFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip.mp4")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(vidara.MinSize); err != nil {
		t.Fatal(err)
	}
	return path
}

var uploadBars = []pagetest.Bar{
	{Percent: 0, Speed: "Upload speed: 0 Kb/s"},
	{Percent: 50, Speed: "Upload speed: 2.1 Mb/s", Left: "10 sec left"},
	{Percent: 100, Speed: "Upload complete!"},
}

// UploadVideoProgress sends progress events (the first at 0, rising, below
// 100, about four a second at most, with the page's speed text), then done
// with the video.
func TestUploadVideoProgress(t *testing.T) {
	t.Parallel()
	vd := uploadOn(t, &pagetest.Uploader{Bars: uploadBars})
	st, err := vd.UploadVideoProgress(context.Background(), connect.NewRequest(&vidarav1.UploadVideoRequest{File: clipFile(t)}))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var progress []*vidarav1.UploadVideoProgressEvent
	var done *vidarav1.UploadVideoResponse
	var at []time.Time
	for st.Receive() {
		if done != nil {
			t.Fatal("an event after done")
		}
		switch ev := st.Msg().Event.(type) {
		case *vidarav1.UploadVideoEvent_Progress:
			progress = append(progress, ev.Progress)
			at = append(at, time.Now())
		case *vidarav1.UploadVideoEvent_Done:
			done = ev.Done
		}
	}
	if err := st.Err(); err != nil {
		t.Fatal(err)
	}
	if done.GetVideo().GetCode() != pagetest.UploadedCode {
		t.Fatalf("done = %v", done)
	}
	if len(progress) < 3 || progress[0].Percent != 0 {
		t.Fatalf("progress = %v", progress)
	}
	last, speed := -1.0, false
	for i, p := range progress {
		if p.Percent < last || p.Percent >= 100 {
			t.Errorf("progress %d = %v after %v", i, p, last)
		}
		last = p.Percent
		if i > 0 && at[i].Sub(at[i-1]) < 200*time.Millisecond {
			t.Errorf("progress %d came %s after the one before", i, at[i].Sub(at[i-1]))
		}
		speed = speed || (p.Percent == 50 && p.Speed == "Upload speed: 2.1 Mb/s" && p.Left == "10 sec left")
	}
	if !speed {
		t.Errorf("no progress at 50 with the page's speed: %v", progress)
	}
}

// A failure ends the stream with the unary's code: a bad file before any
// tab opens, Vidara's refusal mid-way after some progress.
func TestUploadVideoProgressFails(t *testing.T) {
	t.Parallel()
	b := &pagetest.Uploader{Bars: uploadBars[:2], Fail: "File is too big"}
	vd := uploadOn(t, b)
	recv := func(file string) (n int, err error) {
		st, err := vd.UploadVideoProgress(context.Background(), connect.NewRequest(&vidarav1.UploadVideoRequest{File: file}))
		if err != nil {
			return 0, err
		}
		defer st.Close()
		for st.Receive() {
			if st.Msg().GetDone() != nil {
				t.Error("done on a failed upload")
			}
			n++
		}
		return n, st.Err()
	}
	if n, err := recv(filepath.Join(t.TempDir(), "no.mp4")); connect.CodeOf(err) != connect.CodeInvalidArgument || n != 0 || b.Polls() != 0 {
		t.Errorf("bad file: %d events, %v, %d polls", n, err, b.Polls())
	}
	_, unary := vd.UploadVideo(context.Background(), connect.NewRequest(&vidarav1.UploadVideoRequest{File: clipFile(t)}))
	b2 := &pagetest.Uploader{Bars: uploadBars[:2], Fail: "File is too big"}
	vd = uploadOn(t, b2)
	if n, err := recv(clipFile(t)); unary == nil || connect.CodeOf(err) != connect.CodeOf(unary) || n < 1 {
		t.Errorf("refused: %d events, %v; the unary gave %v", n, err, unary)
	}
}

// A client that goes away cancels the upload: the page is no longer read.
func TestUploadVideoProgressClientGone(t *testing.T) {
	t.Parallel()
	b := &pagetest.Uploader{Bars: uploadBars[:2], Hold: true}
	vd := uploadOn(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := vd.UploadVideoProgress(ctx, connect.NewRequest(&vidarav1.UploadVideoRequest{File: clipFile(t)}))
	if err != nil {
		t.Fatal(err)
	}
	for st.Receive() && st.Msg().GetProgress().GetPercent() < 50 {
	}
	cancel()
	st.Close()
	time.Sleep(1500 * time.Millisecond)
	n := b.Polls()
	time.Sleep(2500 * time.Millisecond)
	if b.Polls() != n {
		t.Errorf("the page is still read after the client went: %d polls, then %d", n, b.Polls())
	}
}
