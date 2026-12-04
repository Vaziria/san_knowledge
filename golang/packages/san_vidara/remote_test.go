package san_vidara

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote_apps"
	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1/vidarav1connect"
)

// remoteFake is San Remote's VidaraService on 127.0.0.1: it records each
// request's browser and answers as a signed-in account would; a link
// "refused" is refused (FailedPrecondition).
type remoteFake struct {
	vidarav1connect.UnimplementedVidaraServiceHandler
	mu       sync.Mutex // browsers, for the stream's tests
	browsers []string
	upload   *vidarav1.UploadVideoRequest
	list     *vidarav1.ListVideosRequest
}

func (f *remoteFake) GetStatus(_ context.Context, r *connect.Request[vidarav1.GetStatusRequest]) (*connect.Response[vidarav1.GetStatusResponse], error) {
	f.browsers = append(f.browsers, r.Msg.Browser)
	return connect.NewResponse(&vidarav1.GetStatusResponse{Status: &vidarav1.Status{SignedIn: true, Username: "san", Storage: "0.01 GB used"}}), nil
}

func (f *remoteFake) UploadVideo(_ context.Context, r *connect.Request[vidarav1.UploadVideoRequest]) (*connect.Response[vidarav1.UploadVideoResponse], error) {
	f.browsers, f.upload = append(f.browsers, r.Msg.Browser), r.Msg
	return connect.NewResponse(&vidarav1.UploadVideoResponse{Video: &vidarav1.Video{Code: sampleCode, Title: r.Msg.Title, Url: "https://vidara.to/v/" + sampleCode, Status: "Processing"}}), nil
}

func (f *remoteFake) ListVideos(_ context.Context, r *connect.Request[vidarav1.ListVideosRequest]) (*connect.Response[vidarav1.ListVideosResponse], error) {
	f.browsers, f.list = append(f.browsers, r.Msg.Browser), r.Msg
	return connect.NewResponse(&vidarav1.ListVideosResponse{Videos: []*vidarav1.Video{{Code: "a1b2c3d4e5", Title: "Night Train", Size: "11.67 MB", Views: "3", Uploaded: "2026-10-23", Status: "Active"}}, Total: 7}), nil
}

func (f *remoteFake) DownloadVideo(_ context.Context, r *connect.Request[vidarav1.DownloadVideoRequest]) (*connect.Response[vidarav1.DownloadVideoResponse], error) {
	f.browsers = append(f.browsers, r.Msg.Browser)
	if r.Msg.Link == "refused" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("vidara: signed out"))
	}
	return connect.NewResponse(&vidarav1.DownloadVideoResponse{Path: r.Msg.Out + "/test.mp4", Title: "test", Code: sampleCode, Stream: "1280x720, 3.0 Mbps", Bytes: 42}), nil
}

func newRemote(t *testing.T) (*remoteFake, *Client) {
	t.Helper()
	f := &remoteFake{}
	_, h := vidarav1connect.NewVidaraServiceHandler(f)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(srv.Close)
	return f, New(WithRemote(san_remote_apps.NewClient(srv.URL, san_remote_apps.WithBrowser("Chrome"))))
}

// Each browser call goes to San Remote's VidaraService in the client's
// browser and comes back typed; its errors are San Remote's.
func TestRemote(t *testing.T) {
	f, v := newRemote(t)
	st, err := v.Status(ctx)
	if err != nil || *st != (Status{SignedIn: true, Username: "san", Storage: "0.01 GB used"}) {
		t.Errorf("Status %+v %v", st, err)
	}
	vid, err := v.Upload(ctx, "D:/videos/night.mp4", "Night Train", "Promo/2026")
	if err != nil || vid.Code != sampleCode || vid.Title != "Night Train" || vid.Status != "Processing" ||
		f.upload.File != "D:/videos/night.mp4" || f.upload.Folder != "Promo/2026" {
		t.Errorf("Upload %+v %v; sent %v", vid, err, f.upload)
	}
	vids, total, err := v.List(ctx, "night", 5)
	if err != nil || total != 7 || len(vids) != 1 || vids[0] != (Video{Code: "a1b2c3d4e5", Title: "Night Train", Size: "11.67 MB", Views: "3", Uploaded: "2026-10-23", Status: "Active"}) ||
		f.list.Search != "night" || f.list.Limit != 5 {
		t.Errorf("List %+v %d %v; sent %v", vids, total, err, f.list)
	}
	d, err := v.Download(ctx, "https://vidara.to/v/"+sampleCode, "D:/out")
	if err != nil || *d != (Downloaded{Path: "D:/out/test.mp4", Title: "test", Code: sampleCode, Stream: "1280x720, 3.0 Mbps", Bytes: 42}) {
		t.Errorf("Download %+v %v", d, err)
	}
	if _, err := v.Download(ctx, "refused", "D:/out"); !errors.Is(err, san_remote_apps.ErrRefused) {
		t.Errorf("refused: %v", err)
	}
	for _, b := range f.browsers {
		if b != "Chrome" {
			t.Errorf("browsers %q", f.browsers)
			break
		}
	}
	if len(f.browsers) != 5 {
		t.Errorf("calls %d", len(f.browsers))
	}
}

// Without San Remote every browser call is ErrNoRemote, nothing sent.
func TestNoRemote(t *testing.T) {
	v := New()
	_, e1 := v.Status(ctx)
	_, e2 := v.Upload(ctx, "a.mp4", "", "")
	_, _, e3 := v.List(ctx, "", 0)
	_, e4 := v.Download(ctx, sampleCode, "D:/out")
	for i, err := range []error{e1, e2, e3, e4} {
		if !errors.Is(err, ErrNoRemote) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if v.Remote() != nil {
		t.Errorf("Remote")
	}
}
