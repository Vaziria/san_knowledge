package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/san_avtub"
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
) AppRunHandler {
	return func(ctx context.Context, c *cli.Command) error {
		var err error

		// publish posts an uploaded res on MovieMov once Vidara has its thumbnail, and saves
		// res either way: one still processing is saved as it is, and the next run checks it
		// again (the found branch below).
		publish := func(res *san_avtub.Resource) error {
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

					return err
				}

				slog.Info("uploading to vidara", "link", res.Link)
				err = uploader(ctx, res)
				if err != nil {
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
}
