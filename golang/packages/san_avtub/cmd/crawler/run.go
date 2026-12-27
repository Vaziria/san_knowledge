package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/san_avtub"
	"github.com/wargasipil/san_awake"
	"github.com/wargasipil/san_btree"
)

type AppRunHandler cli.ActionFunc

func NewAppRunHandler(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.Resource],
	defaultDownloader san_avtub.EmbedVideoDowloader,
	serviceHandler ServiceHandler,
	uploader san_avtub.VideoUploader,
	thumbnail san_avtub.ThumbnailHandler,
	poster san_avtub.PostHandler,
	xs *XStep,
) AppRunHandler {
	c := newCrawler(cfg, db, defaultDownloader, serviceHandler, uploader, thumbnail, poster, xs, cfg.PendingEvery)

	return func(ctx context.Context, _ *cli.Command) error {
		// Keep the PC from idle sleep for as long as the crawler loops, waits included:
		// a sleep in the middle of a download or upload breaks it, and one between runs
		// stops the crawling. The hold ends with the process, even on a crash. If it
		// fails, the crawler runs anyway and the PC may sleep as usual.
		release, err := san_awake.Hold("san_avtub crawler: downloading and uploading videos")
		if err != nil {
			slog.Warn("cannot keep the computer awake; running anyway", "err", err)
		}
		defer release()

		for {
			err = c.pass(ctx)
			if err != nil {
				fmt.Printf("%+v\n", err)
				time.Sleep(time.Minute * 2)
			}

			time.Sleep(time.Minute)
		}

	}
}

// crawler is the crawl, in two parts that run at the same time:
//
//   - pass: one walk over the sitemap for new videos (download, X clip, Vidara upload, X
//     post, MovieMov post), again and again;
//   - the pending check (checkPending), in its own goroutine every `every` (the user,
//     2026-12-27: "make it check every 3 minute by spawn own goroutine"): the X posts and
//     MovieMov posts left over, such as a video whose Vidara thumbnail was not ready yet.
//     A pass can take hours; this way such a video waits minutes.
//
// Both post, so every post (X, Vidara's thumbnail check, MovieMov) and the index write after
// it go through mu, one at a time, each reading the video afresh from the index first: a
// video is never posted twice, and XStep (whose per-run tries are a plain map) is only used
// under mu.
type crawler struct {
	cfg       *CrawlerConfig
	db        *san_btree.Index[string, *san_avtub.Resource]
	download  san_avtub.EmbedVideoDowloader
	service   ServiceHandler
	upload    san_avtub.VideoUploader
	thumbnail san_avtub.ThumbnailHandler
	poster    san_avtub.PostHandler
	xs        *XStep

	// every is how often the pending check runs; 0 = the pass does not start it (tests
	// run it themselves).
	every time.Duration
	watch sync.Once

	mu sync.Mutex
}

func newCrawler(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.Resource],
	download san_avtub.EmbedVideoDowloader,
	service ServiceHandler,
	upload san_avtub.VideoUploader,
	thumbnail san_avtub.ThumbnailHandler,
	poster san_avtub.PostHandler,
	xs *XStep,
	every time.Duration,
) *crawler {
	return &crawler{
		cfg:       cfg,
		db:        db,
		download:  download,
		service:   service,
		upload:    upload,
		thumbnail: thumbnail,
		poster:    poster,
		xs:        xs,
		every:     every,
	}
}

// publish posts the uploaded video id: its ASCII clip on X (the user, 2026-12-03: "3 before
// movie mov post"; a failure there is recorded and does not hold up MovieMov), then on
// MovieMov once Vidara has its thumbnail. It saves the video either way: one whose thumbnail
// is not ready is saved as it is, and the pending check tries it again.
//
// It holds mu and reads the video from the index first, so a video the pass and the pending
// check both reach is posted once: the second finds it posted.
func (c *crawler) publish(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	res, found, err := c.db.Get(id)
	if err != nil {
		return err
	}

	if !found || res.VidaraUploadedLink == "" || res.MovieMovLink != "" {
		return nil // not uploaded, or posted already
	}

	err = c.xs.Post(ctx, res)
	if err != nil {
		return err
	}

	ready, err := c.thumbnail(ctx, res)
	if err != nil {
		return err
	}

	if !ready {
		slog.Info("thumbnail not ready, checking it again later", "link", res.Link, "every", c.every)
		return c.db.Put(res.ID, res)
	}

	slog.Info("post to moviemov", "link", res.Link)
	err = c.poster(ctx, res)
	if err != nil {
		return err
	}

	slog.Info("record to db", "link", res.Link)
	return c.db.Put(res.ID, res)
}

// postX tries the X post of the uploaded video id (XStep.Post: one try per pass), under mu.
func (c *crawler) postX(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	res, found, err := c.db.Get(id)
	if err != nil || !found {
		return err // not uploaded yet: posted after its upload
	}

	return c.xs.Post(ctx, res)
}

// checkPending posts what is left over: the clips not posted on X yet (the post failed, or
// a run stopped before it; their MovieMov post may be done already), then the videos on
// Vidara but not on MovieMov (the thumbnail was not ready, or the post failed). One that
// fails does not hold up the others. The error is ctx's, or the index's.
func (c *crawler) checkPending(ctx context.Context) error {
	xPending := c.xs.Pending()
	if len(xPending) > 0 {
		slog.Info("x: posting clips not posted yet", "count", len(xPending))
	}

	for _, id := range xPending {
		err := c.postX(ctx, id)
		if err != nil {
			return err
		}
	}

	// Read them all before posting, as publish writes the index.
	var pending []string
	for _, res := range c.db.All() {
		if res != nil && res.VidaraUploadedLink != "" && res.MovieMovLink == "" {
			pending = append(pending, res.ID)
		}
	}

	if len(pending) > 0 {
		slog.Info("checking uploaded, not posted", "count", len(pending))
	}

	for _, id := range pending {
		err := c.publish(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}

			slog.Error("post uploaded video", "id", id, "err", err)
		}
	}

	return nil
}

// watchPending runs checkPending now, then every `every`, until ctx ends. A check that
// takes longer than `every` delays the next one; checks never overlap.
func (c *crawler) watchPending(ctx context.Context, every time.Duration) {
	slog.Info("checking uploaded, not posted videos in the background", "every", every)

	ticker := time.NewTicker(every)
	defer ticker.Stop()

	for {
		err := c.checkPending(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("check uploaded, not posted", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// pass is one walk over the sitemap: each new video is downloaded, clipped for X, uploaded
// to Vidara, saved, and posted. Videos already in the index are left to the pending check.
func (c *crawler) pass(ctx context.Context) error {
	slog.Info("Initiating Service")
	// Returns once San Remote runs and a browser is attached, so the first download
	// does not race it.
	err := c.service(ctx)
	if err != nil {
		return err
	}

	// The pending check posts through San Remote too: start it once that is ready.
	if c.every > 0 {
		c.watch.Do(func() { go c.watchPending(ctx, c.every) })
	}

	// Each clip waiting for X gets one try in this pass.
	c.mu.Lock()
	c.xs.NewRun()
	c.mu.Unlock()

	slog.Info("Iterating sitemap")
	return GetSitemapPosts(ctx, c.cfg.SiteEnpoint,
		func(post SitemapPost) error {
			_, found, err := c.db.Get(san_avtub.ResourceID(post.Link))
			if err != nil {
				return err
			}

			if found {
				return nil // uploaded already: posted, or the pending check posts it
			}

			res, err := san_avtub.GetResource(ctx, post.Link)
			slog.Info("resource", "res", res)

			if err != nil {
				return err
			}

			savePath := res.SavePath(c.cfg.BaseVideos)
			slog.Info("downloading",
				"link", res.Link,
				"path", savePath,
			)

			err = c.download(ctx, res, savePath)
			if err != nil {
				if errors.Is(err, san_avtub.NotSupportedDownloaderErr) {
					return nil
				}

				// Gone, processing, or its host's stream servers down: skip it, unsaved,
				// so a later pass tries it again instead of this one stopping here.
				if errors.Is(err, san_avtub.UnavailableVideoErr) {
					slog.Warn("skip: video not available from its host", "link", res.Link, "err", err)
					return nil
				}

				return err
			}

			// The ASCII clip for X, now: the upload deletes the download. Not under mu:
			// the pending check never reaches a video before it is saved below.
			err = c.xs.Clip(ctx, res)
			if err != nil {
				return err
			}

			slog.Info("uploading to vidara", "link", res.Link)
			err = c.upload(ctx, res)
			if err != nil {
				// Under 10 MB or over 10 GB: Vidara never takes it, skip it.
				if errors.Is(err, san_avtub.UploadSizeErr) {
					slog.Warn("skip: Vidara does not take its size", "link", res.Link, "err", err)
					return c.xs.Discard(res)
				}

				return err
			}

			// Saved now: if the thumbnail check or the post fails, the pending check finds
			// it uploaded and does not download and upload it again.
			err = c.db.Put(res.ID, res)
			if err != nil {
				return err
			}

			return c.publish(ctx, res.ID)
		},
	)
}
