package san_avtub

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/wargasipil/san_vidara"
)

type VideoUploader func(ctx context.Context, res *Resource) error

// UploadSizeErr marks a video Vidara refuses for its size: San Remote's check says "Vidara
// takes 10 MB to 10 GB". The crawler skips that video.
var UploadSizeErr = errors.New("video size not taken by Vidara")

// vidaraSizeText is how San Remote's refusal of a file's size reads.
const vidaraSizeText = "Vidara takes 10 MB to 10 GB"

// uploadTitle is a video's title on Vidara: the MD5 of its real title, as 32 hex digits.
// The real title goes only to MovieMov.
func uploadTitle(title string) string {
	sum := md5.Sum([]byte(title))
	return hex.EncodeToString(sum[:])
}

// NewVidaraUploader uploads res.LocalPath to the Vidara account signed in in San Remote's
// browser (its Upload page, in a tab brought to the front), titled uploadTitle(res.Title),
// in the account's root folder, telling progress how far it is. Once Vidara has it,
// res.VidaraUploadedLink is its link and the local file is deleted. A res already uploaded
// is left alone.
func NewVidaraUploader(
	vidara *san_vidara.Client,
	progress ProgressHandler,
) VideoUploader {
	return func(ctx context.Context, res *Resource) error {
		if res.VidaraUploadedLink != "" {
			return nil
		}

		if res.LocalPath == "" {
			return errors.New("vidara upload: nothing downloaded to upload")
		}

		// Progress values, then exactly one final value (IsCompleted or Err), then closed.
		var final *san_vidara.UploadProgress
		percent := 0.0
		for p := range vidara.UploadWithProgress(ctx, res.LocalPath, res.Title, "") {
			if p.Err != nil || p.IsCompleted {
				final = p
				continue
			}

			percent = p.Percent
			progress(res, StageUpload, percent, false)
		}

		if final != nil && final.IsCompleted {
			percent = final.Percent
		}
		progress(res, StageUpload, percent, true)

		switch {
		case final == nil:
			return fmt.Errorf("vidara upload %s: ended without a result", res.LocalPath)
		case final.Err != nil:
			if strings.Contains(final.Err.Error(), vidaraSizeText) {
				return fmt.Errorf("vidara upload %s: %w: %w", res.LocalPath, UploadSizeErr, final.Err)
			}
			return fmt.Errorf("vidara upload %s: %w", res.LocalPath, final.Err)
		}

		video := final.Video
		res.VidaraUploadedLink = video.URL

		// Only once the upload worked: a failed one keeps the file to try again.
		err := os.Remove(res.LocalPath)
		if err != nil {
			return fmt.Errorf("delete %s after its upload to %s: %w", res.LocalPath, video.URL, err)
		}

		res.LocalPath = ""

		return nil
	}
}
