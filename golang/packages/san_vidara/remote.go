package san_vidara

import (
	"context"

	vidarav1 "github.com/wargasipil/san_remote/gen/san/remote/vidara/v1"
)

// The browser part: thin typed results over San Remote's VidaraService
// (the user, 2026-11-29: "if San vidara need browser it's okay use San
// remote as dependency"). Each call goes to the san_remote api given with
// WithRemote, in the browser that client names (san_remote.WithBrowser);
// its errors are San Remote's (errors.Is with san_remote.ErrRefused,
// ErrNotThere, ...). Without WithRemote each returns ErrNoRemote.

// Video is one video of the account, as Vidara's My videos lists it.
type Video struct {
	// Code is the video's filecode: https://vidara.to/v/<code>.
	Code, Title, URL string
	// Size, Views and Uploaded as Vidara writes them: "11.67 MB", "0",
	// "2026-10-23".
	Size, Views, Uploaded string
	// Status is Active, Processing, Error, Blocked or Inactivity.
	Status string
}

// Status is the browser's Vidara session.
type Status struct {
	SignedIn bool
	Username string
	// Storage as the sidebar writes it: "0.01 GB used".
	Storage string
}

// Downloaded is a video Download saved.
type Downloaded struct {
	// Path is the file written: an .mp4 when ffmpeg is on San Remote's
	// PATH, else a .ts.
	Path, Title, Code string
	// Stream is the stream saved: "1280x720, 3.0 Mbps".
	Stream string
	Bytes  int64
}

// Status says whether the browser is signed in to Vidara, as whom, and how
// much storage it uses.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	if c.remote == nil {
		return nil, ErrNoRemote
	}
	res, err := c.remote.Vidara().GetStatus(ctx, &vidarav1.GetStatusRequest{})
	if err != nil {
		return nil, err
	}
	s := res.GetStatus()
	return &Status{SignedIn: s.GetSignedIn(), Username: s.GetUsername(), Storage: s.GetStorage()}, nil
}

// Upload uploads file, a video file on San Remote's computer (10 MB to
// 10 GB: mp4, mkv, mov, webm, ...), on Vidara's Upload page in a tab
// brought to the front. title "" is the file's name without its
// extension; folder is the account's folder by name or path
// ("Promo/2026"), "" for the root (a missing top-level folder is made).
func (c *Client) Upload(ctx context.Context, file, title, folder string) (*Video, error) {
	if c.remote == nil {
		return nil, ErrNoRemote
	}
	res, err := c.remote.Vidara().UploadVideo(ctx, &vidarav1.UploadVideoRequest{File: file, Title: title, Folder: folder})
	if err != nil {
		return nil, err
	}
	v := videoOf(res.GetVideo())
	return &v, nil
}

// List lists the account's videos, newest first: those whose title
// contains search ("" for all), at most limit (0: San Remote's default),
// and how many match in all.
func (c *Client) List(ctx context.Context, search string, limit int) (videos []Video, total int, err error) {
	if c.remote == nil {
		return nil, 0, ErrNoRemote
	}
	res, err := c.remote.Vidara().ListVideos(ctx, &vidarav1.ListVideosRequest{Search: search, Limit: uint32(max(limit, 0))})
	if err != nil {
		return nil, 0, err
	}
	for _, v := range res.GetVideos() {
		videos = append(videos, videoOf(v))
	}
	return videos, int(res.GetTotal()), nil
}

// Download saves the video link names (its link, embed link or code)
// through Vidara's own player in a background tab: Vidara's own encoding
// of it, not the uploaded file. out is an absolute path on San Remote's
// computer: a folder, where the file is named after the video's title, or
// a file; an existing file is not overwritten.
func (c *Client) Download(ctx context.Context, link, out string) (*Downloaded, error) {
	if c.remote == nil {
		return nil, ErrNoRemote
	}
	res, err := c.remote.Vidara().DownloadVideo(ctx, &vidarav1.DownloadVideoRequest{Link: link, Out: out})
	if err != nil {
		return nil, err
	}
	return &Downloaded{Path: res.GetPath(), Title: res.GetTitle(), Code: res.GetCode(), Stream: res.GetStream(), Bytes: res.GetBytes()}, nil
}

func videoOf(v *vidarav1.Video) Video {
	return Video{Code: v.GetCode(), Title: v.GetTitle(), URL: v.GetUrl(), Size: v.GetSize(), Views: v.GetViews(), Uploaded: v.GetUploaded(), Status: v.GetStatus()}
}
