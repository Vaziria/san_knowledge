package san_avtub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wargasipil/san_byse"
	"github.com/wargasipil/san_dood"
	"github.com/wargasipil/san_vidhide"
)

// UnavailableVideoErr marks a video its host cannot give now: gone, still processing, premium
// only, or its stream servers down or blocked. The crawler skips it without saving it, so a
// later pass tries it again (a dead CDN may be back by then).
var UnavailableVideoErr = errors.New("video not available from its host now")

// hostProgress is one value of a host package's DownloadWithProgress (san_byse, san_vidhide),
// in one shape: Percent rising, then exactly one final value (done with path, or err).
type hostProgress struct {
	percent float64
	done    bool
	err     error
	path    string
}

// hostDownload starts a host package's DownloadWithProgress of link into out.
type hostDownload func(ctx context.Context, link, out string) <-chan hostProgress

// NewByseHandler saves an embedded Byse video (ystream.id) at savePath over plain HTTP,
// telling progress how far it is, and sets res.LocalPath to the file written.
func NewByseHandler(byse *san_byse.Client, progress ProgressHandler) EmbedVideoDowloader {
	download := func(ctx context.Context, link, out string) <-chan hostProgress {
		ch := make(chan hostProgress)
		go func() {
			defer close(ch)
			for p := range byse.DownloadWithProgress(ctx, link, out) {
				hp := hostProgress{percent: p.Percent, done: p.IsCompleted, err: p.Err}
				if p.Downloaded != nil {
					hp.path = p.Downloaded.Path
				}
				ch <- hp
			}
		}()
		return ch
	}

	unavailable := []error{
		san_byse.ErrNotFound, san_byse.ErrProcessing, san_byse.ErrPremium,
		san_byse.ErrUnreachable, san_byse.ErrNoVideo,
	}

	return newHostHandler("byse", download, unavailable, progress)
}

// NewVidHideHandler saves an embedded VidHide video (vstream.id) at savePath over plain
// HTTP, telling progress how far it is, and sets res.LocalPath to the file written.
func NewVidHideHandler(vidhide *san_vidhide.Client, progress ProgressHandler) EmbedVideoDowloader {
	download := func(ctx context.Context, link, out string) <-chan hostProgress {
		ch := make(chan hostProgress)
		go func() {
			defer close(ch)
			for p := range vidhide.DownloadWithProgress(ctx, link, out) {
				hp := hostProgress{percent: p.Percent, done: p.IsCompleted, err: p.Err}
				if p.Downloaded != nil {
					hp.path = p.Downloaded.Path
				}
				ch <- hp
			}
		}()
		return ch
	}

	unavailable := []error{
		san_vidhide.ErrNotFound, san_vidhide.ErrUnreachable, san_vidhide.ErrNoVideo,
	}

	return newHostHandler("vidhide", download, unavailable, progress)
}

// NewDoodHandler saves an embedded DoodStream video (doodstream.com) at savePath over plain
// HTTP (an MP4), telling progress how far it is, and sets res.LocalPath to the file written.
func NewDoodHandler(dood *san_dood.Client, progress ProgressHandler) EmbedVideoDowloader {
	download := func(ctx context.Context, link, out string) <-chan hostProgress {
		ch := make(chan hostProgress)
		go func() {
			defer close(ch)
			for p := range dood.DownloadWithProgress(ctx, link, out) {
				hp := hostProgress{percent: p.Percent, done: p.IsCompleted, err: p.Err}
				if p.Downloaded != nil {
					hp.path = p.Downloaded.Path
				}
				ch <- hp
			}
		}()
		return ch
	}

	unavailable := []error{
		san_dood.ErrNotFound, san_dood.ErrUnreachable, san_dood.ErrNoVideo,
	}

	return newHostHandler("dood", download, unavailable, progress)
}

// newHostHandler is the handler of a plain-HTTP host package: a file an earlier run saved
// (the .mp4, or the .ts kept when ffmpeg was missing) counts as done; the host's errors in
// unavailable become UnavailableVideoErr, so the crawler skips that video.
func newHostHandler(
	name string,
	download hostDownload,
	unavailable []error,
	progress ProgressHandler,
) EmbedVideoDowloader {
	return func(ctx context.Context, res *Resource, savePath string) error {
		out, err := filepath.Abs(savePath)
		if err != nil {
			return err
		}

		// The packages never overwrite: a file there already is this video, done.
		for _, done := range []string{out, strings.TrimSuffix(out, filepath.Ext(out)) + ".ts"} {
			if _, err := os.Stat(done); err == nil {
				res.LocalPath = done
				return nil
			}
		}

		var final *hostProgress
		percent := 0.0
		for p := range download(ctx, res.EmbedLink.String(), out) {
			if p.err != nil || p.done {
				final = &p
				continue
			}

			percent = p.percent
			progress(res, StageDownload, percent, false)
		}

		if final != nil && final.done {
			percent = final.percent
		}
		progress(res, StageDownload, percent, true)

		switch {
		case final == nil:
			return fmt.Errorf("%s download %s: ended without a result", name, res.EmbedLink)
		case final.err != nil:
			for _, e := range unavailable {
				if errors.Is(final.err, e) {
					return fmt.Errorf("%s download %s: %w: %w", name, res.EmbedLink, UnavailableVideoErr, final.err)
				}
			}
			return fmt.Errorf("%s download %s: %w", name, res.EmbedLink, final.err)
		}

		res.LocalPath = final.path

		return nil
	}
}
