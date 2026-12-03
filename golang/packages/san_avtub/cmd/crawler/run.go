package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	runner := newCrawlRun(cfg, db, defaultDownloader, serviceHandler, uploader, thumbnail, poster, xs)

	return func(ctx context.Context, c *cli.Command) error {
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
			err = runner(ctx, c)
			if err != nil {
				fmt.Printf("%+v\n", err)
				time.Sleep(time.Minute * 2)
			}

			time.Sleep(time.Minute)
		}

	}
}

// newCrawlRun is one pass of the crawl: the X and MovieMov posts left from earlier runs,
// then the sitemap's new videos (download, X clip, Vidara upload, X post, MovieMov post).
func newCrawlRun(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.Resource],
	defaultDownloader san_avtub.EmbedVideoDowloader,
	serviceHandler ServiceHandler,
	uploader san_avtub.VideoUploader,
	thumbnail san_avtub.ThumbnailHandler,
	poster san_avtub.PostHandler,
	xs *XStep,
) cli.ActionFunc {
	runner := func(ctx context.Context, _ *cli.Command) error {
		var err error

		// publish posts an uploaded res on MovieMov once Vidara has its thumbnail, and saves
		// res either way: one still processing is saved as it is, and the next run checks it
		// again (the found branch below).
		//
		// Before that, its ASCII clip goes to X, once it is on Vidara (the user, 2026-12-03:
		// "3 before movie mov post"): a failure there is recorded and does not hold up the
		// MovieMov post.
		publish := func(res *san_avtub.Resource) error {
			err := xs.Post(ctx, res)
			if err != nil {
				return err
			}

			ready, err := thumbnail(ctx, res)
			if err != nil {
				return err
			}

			if !ready {
				slog.Info("thumbnail not ready, checking it next run", "link", res.Link)
				return db.Put(res.ID, res)
			}

			if res.MovieMovLink == "" {
				slog.Info("post to moviemov", "link", res.Link)
				err = poster(ctx, res)
				if err != nil {
					return err
				}
			}

			slog.Info("record to db", "link", res.Link)
			return db.Put(res.ID, res)
		}

		slog.Info("Initiating Service")
		// Returns once San Remote runs and a browser is attached, so the first download
		// does not race it.
		err = serviceHandler(ctx)
		if err != nil {
			return err
		}

		// Clips not posted to X yet (the post failed, or the run stopped before it): try
		// them again first, as their MovieMov post may be done already.
		xs.NewRun()
		xPending := xs.Pending()
		if len(xPending) > 0 {
			slog.Info("x: posting clips not posted yet", "count", len(xPending))
		}
		for _, id := range xPending {
			res, found, err := db.Get(id)
			if err != nil {
				return err
			}

			if !found {
				continue // not uploaded yet: posted after its upload
			}

			err = xs.Post(ctx, res)
			if err != nil {
				return err
			}
		}

		// Uploaded before but not posted yet (Vidara's thumbnail was not ready, or the post
		// failed): check them first and post the ones that are ready now. Read them all
		// before posting, as publish writes the index.
		var pending []*san_avtub.Resource
		for _, res := range db.All() {
			if res != nil && res.VidaraUploadedLink != "" && res.MovieMovLink == "" {
				pending = append(pending, res)
			}
		}

		slog.Info("checking uploaded, not posted", "count", len(pending))
		checked := make(map[string]bool, len(pending))
		for _, res := range pending {
			checked[res.ID] = true
			err = publish(res)
			if err != nil {
				if ctx.Err() != nil {
					return err
				}

				// One that fails does not hold up the others or the sitemap below.
				slog.Error("post uploaded video", "link", res.Link, "err", err)
			}
		}

		slog.Info("Iterating sitemap")
		err = GetSitemapPosts(ctx, cfg.SiteEnpoint,
			func(post SitemapPost) error {
				var err error

				saved, found, err := db.Get(san_avtub.ResourceID(post.Link))
				if err != nil {
					return err
				}

				if found {
					if saved.MovieMovLink != "" {
						return nil // posted already: done
					}

					if checked[saved.ID] {
						return nil // checked above in this run
					}

					// Uploaded, then waited for its thumbnail: check it again, post it once
					// it is there.
					slog.Info("have uploaded", "link", post.Link)
					return publish(saved)
				}

				res, err := san_avtub.GetResource(ctx, post.Link)
				slog.Info("resource", "res", res)

				if err != nil {
					return err
				}

				savePath := res.SavePath(cfg.BaseVideos)
				slog.Info("downloading",
					"link", res.Link,
					"path", savePath,
				)

				err = defaultDownloader(ctx, res, savePath)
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

				// The ASCII clip for X, now: the upload deletes the download.
				err = xs.Clip(ctx, res)
				if err != nil {
					return err
				}

				slog.Info("uploading to vidara", "link", res.Link)
				err = uploader(ctx, res)
				if err != nil {
					// Under 10 MB or over 10 GB: Vidara never takes it, skip it.
					if errors.Is(err, san_avtub.UploadSizeErr) {
						slog.Warn("skip: Vidara does not take its size", "link", res.Link, "err", err)
						return xs.Discard(res)
					}

					return err
				}

				// Saved now: if the thumbnail check or the post fails, the next run finds it
				// uploaded and does not download and upload it again.
				err = db.Put(res.ID, res)
				if err != nil {
					return err
				}

				return publish(res)
			},
		)

		if err != nil {
			return err
		}

		return nil
	}

	return runner
}
