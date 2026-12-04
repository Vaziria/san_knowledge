package san_vidara

import (
	"context"
	"errors"

	vidarav1 "github.com/wargasipil/san_remote_apps/gen/san/remote/vidara/v1"
)

// The browser part: thin typed results over San Remote's VidaraService
// (the user, 2026-11-29: "if San vidara need browser it's okay use San
// remote as dependency"). Each call goes to the san_remote_apps api given with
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

// UploadProgress is one value of UploadWithProgress: how far the upload
// is, or, last, how it ended.
type UploadProgress struct {
	// Percent is how far the upload is, 0 to 100, rising: putting the file
	// in Vidara's page is the first 5, the page's bar (sending the file to
	// Vidara) 5 to 95, and the steps after the bytes are sent (the Export
	// page, then the video's row in My videos) the rest, so 100 comes only
	// with IsCompleted.
	Percent float64
	// Speed and Left are the page's own speed and time-left text while its
	// bar moves, as Vidara writes them ("Upload speed: 2.1 Mb/s"); "" before
	// and after the bar.
	Speed, Left string
	// IsCompleted is set on the final value of an upload that worked, with
	// Percent 100 and Video.
	IsCompleted bool
	// Err is set on the final value of an upload that failed.
	Err error
	// Video is the video uploaded, on the IsCompleted value.
	Video *Video
}

// UploadWithProgress is Upload, telling on the channel it returns how far
// it is (the user, 2026-11-29: "in vidara upload vidara.Upload(ctx,
// res.LocalPath, res.Title, ""), can we make new version
// UploadWithProgress ?"). The progress comes from San Remote, which drives
// the Upload page, over its VidaraService.UploadVideoProgress stream.
//
// The channel works as DownloadWithProgress's: progress values (Percent,
// Speed and Left set, Percent rising) while the upload runs, then exactly
// one final value, then it is closed. The final value is {IsCompleted:
// true, Percent: 100, Video: ...} or {Err: ...}: ErrNoRemote without
// WithRemote, ctx's error once ctx is done, or San Remote's error as Upload
// gives it. Each value is a new one. A receiver that falls behind misses
// some progress values, never the final one, so the upload never waits for
// the receiver: cancel ctx to stop it. Range over the channel until it is
// closed:
//
//	for p := range vd.UploadWithProgress(ctx, file, title, "") {
//		switch {
//		case p.Err != nil: // failed
//		case p.IsCompleted: // p.Video.URL
//		default: // p.Percent, p.Speed, p.Left
//		}
//	}
func (c *Client) UploadWithProgress(ctx context.Context, file, title, folder string) <-chan *UploadProgress {
	return progressChan(func(push func(*UploadProgress)) *UploadProgress {
		last := -1.0
		return c.uploadProgress(ctx, file, title, folder, func(p *vidarav1.UploadVideoProgressEvent) {
			if pct := p.GetPercent(); pct > last && pct < 100 {
				last = pct
				push(&UploadProgress{Percent: pct, Speed: p.GetSpeed(), Left: p.GetLeft()})
			}
		})
	})
}

// uploadProgress runs UploadWithProgress's upload, giving push each
// progress event, and gives the final value.
func (c *Client) uploadProgress(ctx context.Context, file, title, folder string, push func(*vidarav1.UploadVideoProgressEvent)) *UploadProgress {
	if c.remote == nil {
		return &UploadProgress{Err: ErrNoRemote}
	}
	fail := func(err error) *UploadProgress {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return &UploadProgress{Err: err}
	}
	st, err := c.remote.Vidara().UploadVideoProgress(ctx, &vidarav1.UploadVideoRequest{File: file, Title: title, Folder: folder})
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	var v *Video
	for st.Receive() {
		if p := st.Msg().GetProgress(); p != nil {
			push(p)
		} else if res := st.Msg().GetDone(); res != nil {
			vv := videoOf(res.GetVideo())
			v = &vv
		}
	}
	if err := st.Err(); err != nil {
		return fail(err)
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if v == nil {
		return &UploadProgress{Err: errors.New("san_vidara: San Remote ended the upload without saying which video it made")}
	}
	return &UploadProgress{IsCompleted: true, Percent: 100, Video: v}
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

// DownloadProgress is one value of DownloadWithProgress: how far the
// download is, or, last, how it ended.
type DownloadProgress struct {
	// Percent is how much is saved, 0 to 100, rising: San Remote's segments
	// saved of all of them (the ffmpeg remux at the end counted as the last
	// one), so 100 comes only with IsCompleted.
	Percent float64
	// IsCompleted is set on the final value of a download that worked, with
	// Percent 100 and Downloaded.
	IsCompleted bool
	// Err is set on the final value of a download that failed.
	Err error
	// Downloaded is the video saved, on the IsCompleted value.
	Downloaded *Downloaded
}

// progressBuffer is how many values a WithProgress channel holds: progress
// values take all but one place, kept free for the final value.
const progressBuffer = 4

// progressChan runs work in a goroutine of its own and gives the channel of
// DownloadWithProgress and UploadWithProgress: what work pushes, then what
// it returns (the final value), then closed. A push never waits: with one
// place left, the oldest waiting progress value gives way to the newest.
func progressChan[P any](work func(push func(*P)) *P) <-chan *P {
	ch := make(chan *P, progressBuffer)
	go func() {
		defer close(ch)
		push := func(p *P) {
			// Only this goroutine sends, so a place seen free stays free.
			if len(ch) >= progressBuffer-1 {
				select {
				case <-ch:
				default:
				}
			}
			ch <- p
		}
		ch <- work(push)
	}()
	return ch
}

// DownloadWithProgress is Download, telling on the channel it returns how
// far it is (the user, 2026-11-29: "what about type DownloadProgress struct
// {...} func (c *Client) DownloadWithProgress(ctx context.Context, link, out
// string) <-chan *DownloadProgress, i already writted, implement it"). The
// progress comes from San Remote, which saves the stream, over its
// VidaraService.DownloadVideoProgress stream.
//
// The channel gets progress values (only Percent set, rising) while the
// download runs, then exactly one final value, then it is closed. The final
// value is {IsCompleted: true, Percent: 100, Downloaded: ...} or {Err: ...}:
// ErrNoRemote without WithRemote, ctx's error once ctx is done, or San
// Remote's error as Download gives it (errors.Is with
// san_remote.ErrRefused, ...). Each value is a new one, never changed after
// it is sent.
//
// The channel holds a few values. A receiver that falls behind misses some
// progress values (the oldest waiting one gives way to the newest), never
// the final one, which always has a place, so the download never waits for
// the receiver and its goroutine ends even if nobody reads: cancel ctx to
// stop the download. Range over the channel until it is closed:
//
//	for p := range vd.DownloadWithProgress(ctx, link, out) {
//		switch {
//		case p.Err != nil: // failed
//		case p.IsCompleted: // p.Downloaded.Path
//		default: // p.Percent
//		}
//	}
func (c *Client) DownloadWithProgress(ctx context.Context, link, out string) <-chan *DownloadProgress {
	return progressChan(func(push func(*DownloadProgress)) *DownloadProgress {
		last := -1.0
		return c.downloadProgress(ctx, link, out, func(pct float64) {
			if pct > last && pct < 100 {
				last = pct
				push(&DownloadProgress{Percent: pct})
			}
		})
	})
}

// downloadProgress runs DownloadWithProgress's download, giving push each
// progress event's percent, and gives the final value.
func (c *Client) downloadProgress(ctx context.Context, link, out string, push func(float64)) *DownloadProgress {
	if c.remote == nil {
		return &DownloadProgress{Err: ErrNoRemote}
	}
	fail := func(err error) *DownloadProgress {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return &DownloadProgress{Err: err}
	}
	st, err := c.remote.Vidara().DownloadVideoProgress(ctx, &vidarav1.DownloadVideoRequest{Link: link, Out: out})
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	var d *Downloaded
	for st.Receive() {
		if p := st.Msg().GetProgress(); p != nil {
			push(p.GetPercent())
		} else if res := st.Msg().GetDone(); res != nil {
			d = downloadedOf(res)
		}
	}
	if err := st.Err(); err != nil {
		return fail(err)
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if d == nil {
		return &DownloadProgress{Err: errors.New("san_vidara: San Remote ended the download without saying what it saved")}
	}
	return &DownloadProgress{IsCompleted: true, Percent: 100, Downloaded: d}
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
	return downloadedOf(res), nil
}

func downloadedOf(res *vidarav1.DownloadVideoResponse) *Downloaded {
	return &Downloaded{Path: res.GetPath(), Title: res.GetTitle(), Code: res.GetCode(), Stream: res.GetStream(), Bytes: res.GetBytes()}
}

func videoOf(v *vidarav1.Video) Video {
	return Video{Code: v.GetCode(), Title: v.GetTitle(), URL: v.GetUrl(), Size: v.GetSize(), Views: v.GetViews(), Uploaded: v.GetUploaded(), Status: v.GetStatus()}
}
