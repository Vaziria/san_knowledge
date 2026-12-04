package san_remote_apps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1/vidarav1connect"
	"github.com/wargasipil/san_remote_apps/sites/vidara"
)

// streamVidara answers DownloadVideoProgress with two progress events, then
// done, or fail after the first one.
type streamVidara struct {
	vidarav1connect.UnimplementedVidaraServiceHandler
	browser chan string
	fail    error
}

func (f streamVidara) DownloadVideoProgress(ctx context.Context, req *connect.Request[vidarav1.DownloadVideoRequest], st *connect.ServerStream[vidarav1.DownloadVideoEvent]) error {
	f.browser <- req.Msg.Browser
	for i, pct := range []float64{0, 50} {
		if i == 1 && f.fail != nil {
			return f.fail
		}
		ev := &vidarav1.DownloadVideoProgressEvent{SegmentsDone: uint32(i), SegmentsTotal: 2, Percent: pct}
		if err := st.Send(&vidarav1.DownloadVideoEvent{Event: &vidarav1.DownloadVideoEvent_Progress{Progress: ev}}); err != nil {
			return err
		}
	}
	return st.Send(&vidarav1.DownloadVideoEvent{Event: &vidarav1.DownloadVideoEvent_Done{Done: &vidarav1.DownloadVideoResponse{Path: "D:/v/Clip.mp4", Bytes: 9}}})
}

func streamClient(t *testing.T, f streamVidara) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(vidarav1connect.NewVidaraServiceHandler(f))
	srv := httptest.NewServer(mux) // 127.0.0.1 only
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, WithBrowser("Chrome"))
}

// The wrapper of a server-streaming RPC fills the browser and gives each
// message, then a nil Err.
func TestServerStream(t *testing.T) {
	f := streamVidara{browser: make(chan string, 1)}
	st, err := streamClient(t, f).Vidara().DownloadVideoProgress(context.Background(), &vidarav1.DownloadVideoRequest{Link: "abcdef123"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var got []string
	for st.Receive() {
		if p := st.Msg().GetProgress(); p != nil {
			got = append(got, "progress")
		} else if d := st.Msg().GetDone(); d != nil && d.Path == "D:/v/Clip.mp4" {
			got = append(got, "done")
		}
	}
	if err := st.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2] != "done" {
		t.Errorf("messages = %v", got)
	}
	if b := <-f.browser; b != "Chrome" {
		t.Errorf("browser = %q, want Chrome", b)
	}
}

// A stream's error is mapped as a call's.
func TestServerStreamError(t *testing.T) {
	f := streamVidara{browser: make(chan string, 1), fail: connect.NewError(connect.CodeFailedPrecondition, vidara.ErrNotSignedIn)}
	st, err := streamClient(t, f).Vidara().DownloadVideoProgress(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n := 0
	for st.Receive() {
		n++
	}
	err = st.Err()
	var e *Error
	if n != 1 || !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotSignedIn) || !errors.As(err, &e) || e.Code != connect.CodeFailedPrecondition {
		t.Errorf("%d messages, err = %v", n, err)
	}
}
