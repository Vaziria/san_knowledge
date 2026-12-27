package san_avtub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/wargasipil/san_byse"
	"github.com/wargasipil/san_dood"
	"github.com/wargasipil/san_vidara"
	"github.com/wargasipil/san_vidhide"
)

var NotSupportedDownloaderErr = errors.New("not supported downloader")

type EmbedVideoDowloader func(ctx context.Context, res *Resource, savePath string) error

// The stages a ProgressHandler is told about.
const (
	StageDownload = "download"
	StageUpload   = "upload"
)

// ProgressHandler is told how far a stage (StageDownload, StageUpload) of res is: percent
// (0 to 100) rising while it runs, then once more with done set when it has ended, whether
// it worked or not.
type ProgressHandler func(res *Resource, stage string, percent float64, done bool)

func NewDefaultEmbedVideoDowloader(
	vidara *san_vidara.Client,
	byse *san_byse.Client,
	vidhide *san_vidhide.Client,
	dood *san_dood.Client,
	progress ProgressHandler,
) EmbedVideoDowloader {

	vidaraHandler := NewVidaraHandler(vidara, progress)
	handlerMap := map[string]EmbedVideoDowloader{
		"vidara.to":      vidaraHandler,
		"vidara.so":      vidaraHandler,
		"ystream.id":     NewByseHandler(byse, progress),
		"vstream.id":     NewVidHideHandler(vidhide, progress),
		"doodstream.com": NewDoodHandler(dood, progress),
	}

	return func(ctx context.Context, res *Resource, savePath string) error {
		host := strings.TrimPrefix(strings.ToLower(res.EmbedLink.Hostname()), "www.")

		handler, ok := handlerMap[host]
		if !ok {
			slog.Error("handler not supported", "err", NotSupportedDownloaderErr, "host", host)
			return NotSupportedDownloaderErr
		}

		return handler(ctx, res, savePath)
	}
}

// NewVidaraHandler saves the embedded Vidara video at savePath through San Remote (a
// background tab in the browser vidara's client names; needs `san_remote_apps api` running),
// telling progress how far it is, and sets res.LocalPath to the file written.
func NewVidaraHandler(
	vidara *san_vidara.Client,
	progress ProgressHandler,
) EmbedVideoDowloader {
	return func(ctx context.Context, res *Resource, savePath string) error {
		// San Remote wants an absolute path on its computer.
		out, err := filepath.Abs(savePath)
		if err != nil {
			return err
		}

		// San Remote never overwrites, so a file an earlier run saved would be an error:
		// it is already done.
		if _, err := os.Stat(out); err == nil {
			res.LocalPath = out
			return nil
		}

		// Progress values, then exactly one final value (IsCompleted or Err), then closed.
		var final *san_vidara.DownloadProgress
		percent := 0.0
		for p := range vidara.DownloadWithProgress(ctx, res.EmbedLink.String(), out) {
			if p.Err != nil || p.IsCompleted {
				final = p
				continue
			}

			percent = p.Percent
			progress(res, StageDownload, percent, false)
		}

		if final != nil && final.IsCompleted {
			percent = final.Percent
		}
		progress(res, StageDownload, percent, true)

		switch {
		case final == nil:
			return fmt.Errorf("vidara download %s: ended without a result", res.EmbedLink)
		case final.Err != nil:
			return fmt.Errorf("vidara download %s: %w", res.EmbedLink, final.Err)
		}

		res.LocalPath = final.Downloaded.Path

		return nil
	}
}
