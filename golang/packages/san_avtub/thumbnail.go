package san_avtub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/wargasipil/san_vidara"
)

// ThumbnailHandler fills res.VidaraUploadedThumbnail and says whether it is there: a video
// just uploaded is still processing on Vidara and has none yet, so it is checked again later.
type ThumbnailHandler func(ctx context.Context, res *Resource) (ready bool, err error)

// NewVidaraThumbnailHandler reads the uploaded video's thumbnail from Vidara over plain HTTP
// (san_vidara's Metadata: its page's og:image, else its player API's), no browser.
func NewVidaraThumbnailHandler(
	vidara *san_vidara.Client,
) ThumbnailHandler {
	return func(ctx context.Context, res *Resource) (bool, error) {
		if res.VidaraUploadedThumbnail != "" {
			return true, nil
		}

		if res.VidaraUploadedLink == "" {
			return false, errors.New("vidara thumbnail: not uploaded yet")
		}

		m, err := vidara.Metadata(ctx, res.VidaraUploadedLink)
		switch {
		case errors.Is(err, san_vidara.ErrNotFound):
			// Neither a thumbnail nor a stream yet: still processing.
			return false, nil
		case errors.Is(err, san_vidara.ErrUnreachable):
			// Vidara's pages did not answer: try again later rather than stop the crawl.
			slog.Warn("vidara thumbnail: vidara did not answer", "link", res.VidaraUploadedLink, "err", err)
			return false, nil
		case err != nil:
			return false, fmt.Errorf("vidara thumbnail %s: %w", res.VidaraUploadedLink, err)
		case m.ThumbnailURL == "":
			return false, nil
		}

		res.VidaraUploadedThumbnail = m.ThumbnailURL

		return true, nil
	}
}
