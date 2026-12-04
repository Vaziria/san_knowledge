package api

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote/pagetest"
	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1/vidarav1connect"
	"github.com/wargasipil/san_remote_apps/sites/vidara"
)

// vidaraOn serves an api whose Vidara works in b, on loopback.
func vidaraOn(t *testing.T, b *pagetest.HLS) vidarav1connect.VidaraServiceClient {
	t.Helper()
	ts := httptest.NewServer((&API{Vidara: &vidara.Service{B: b}}).Handler())
	t.Cleanup(ts.Close)
	return vidarav1connect.NewVidaraServiceClient(ts.Client(), ts.URL)
}

func hlsClip(n int) *pagetest.HLS {
	b := &pagetest.HLS{Title: "Clip", Init: []byte("init!"), Delay: 300 * time.Millisecond}
	for range n {
		b.Segments = append(b.Segments, bytes.Repeat([]byte{'a'}, 100))
	}
	return b
}

// DownloadVideoProgress sends progress events (rising, below 100, at most
// one per step and about four a second), then done with the file.
func TestDownloadVideoProgress(t *testing.T) {
	vd := vidaraOn(t, hlsClip(5))
	st, err := vd.DownloadVideoProgress(context.Background(), connect.NewRequest(&vidarav1.DownloadVideoRequest{Link: "https://vidara.to/v/abcdef123", Out: t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var progress []*vidarav1.DownloadVideoProgressEvent
	var done *vidarav1.DownloadVideoResponse
	var at []time.Time
	for st.Receive() {
		if done != nil {
			t.Fatal("an event after done")
		}
		switch ev := st.Msg().Event.(type) {
		case *vidarav1.DownloadVideoEvent_Progress:
			progress = append(progress, ev.Progress)
			at = append(at, time.Now())
		case *vidarav1.DownloadVideoEvent_Done:
			done = ev.Done
		}
	}
	if err := st.Err(); err != nil {
		t.Fatal(err)
	}
	if done == nil || done.Bytes != 505 || done.Code != "abcdef123" || done.Title != "Clip" {
		t.Fatalf("done = %v", done)
	}
	if len(progress) < 2 || len(progress) > 6 {
		t.Fatalf("%d progress events, want 2 to 6", len(progress))
	}
	last := -1.0
	for i, p := range progress {
		if p.SegmentsTotal != 6 || p.Percent <= last || p.Percent >= 100 || p.Percent != float64(p.SegmentsDone)*100/6 {
			t.Errorf("progress %d = %v", i, p)
		}
		last = p.Percent
		if i > 0 && at[i].Sub(at[i-1]) < 200*time.Millisecond {
			t.Errorf("progress %d came %s after the one before", i, at[i].Sub(at[i-1]))
		}
	}
	if progress[0].SegmentsDone != 0 || progress[0].Bytes != 0 {
		t.Errorf("first progress = %v, want 0 done", progress[0])
	}
}

// A failure ends the stream with the unary's code: a bad link before any tab
// opens, a page's failure mid-way after some progress.
func TestDownloadVideoProgressFails(t *testing.T) {
	b := hlsClip(4)
	b.Fail, b.FailErr = 3, connect.NewError(connect.CodeAborted, errors.New("the page's fetch failed"))
	vd := vidaraOn(t, b)
	recv := func(link string) (n int, err error) {
		st, err := vd.DownloadVideoProgress(context.Background(), connect.NewRequest(&vidarav1.DownloadVideoRequest{Link: link, Out: t.TempDir()}))
		if err != nil {
			return 0, err
		}
		defer st.Close()
		for st.Receive() {
			if st.Msg().GetDone() != nil {
				t.Error("done on a failed download")
			}
			n++
		}
		return n, st.Err()
	}
	if n, err := recv("not a link"); connect.CodeOf(err) != connect.CodeInvalidArgument || n != 0 || b.Loads() != 0 {
		t.Errorf("bad link: %d events, %v, %d loads", n, err, b.Loads())
	}
	if n, err := recv("abcdef123"); connect.CodeOf(err) != connect.CodeAborted || n < 1 {
		t.Errorf("failed segment: %d events, %v", n, err)
	}
}
