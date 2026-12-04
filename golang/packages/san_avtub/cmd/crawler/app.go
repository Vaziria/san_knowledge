package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/san_avtub"
	"github.com/wargasipil/san_btree"
	mm "github.com/wargasipil/san_moviemov"
	"github.com/wargasipil/san_remote_apps"
	"github.com/wargasipil/san_vidara"
)

type App *cli.Command

// NewRemoteClient calls the san_remote_apps api at cfg.RemoteURL, in cfg.RemoteBrowser.
func NewRemoteClient(cfg *CrawlerConfig) *san_remote_apps.Client {
	return san_remote_apps.NewClient(cfg.RemoteURL, san_remote_apps.WithBrowser(cfg.RemoteBrowser))
}

// NewVidaraClient downloads Vidara videos through San Remote.
func NewVidaraClient(remote *san_remote_apps.Client) *san_vidara.Client {
	return san_vidara.New(san_vidara.WithRemote(remote))
}

// movieMovDevice names the crawler's login on MovieMov (its token's device name).
const movieMovDevice = "san_avtub crawler"

// NewMovieMovClient logs in to MovieMov (cfg.MovieMov) at start, so a missing or wrong login
// stops the crawler before anything is downloaded and uploaded. Its cleanup logs out: each
// login makes a new token on the site, which would otherwise pile up run after run.
func NewMovieMovClient(
	ctx context.Context,
	cfg *CrawlerConfig,
) (*mm.Client, func(), error) {
	mc := cfg.MovieMov
	if mc.Email == "" || mc.Password == "" {
		return nil, nil, errors.New("no MovieMov login: set CRAWLER_MOVIEMOV_EMAIL and CRAWLER_MOVIEMOV_PASSWORD, or moviemov: email and password in crawler.yaml")
	}

	// An admin only; the site takes 5 tries a minute from one address.
	res, err := mm.Login(ctx, mc.Base, mc.Email, mc.Password, mm.WithDeviceName(movieMovDevice))
	if err != nil {
		return nil, nil, fmt.Errorf("moviemov login to %s as %s: %w", mc.Base, mc.Email, err)
	}

	client := mm.New(mc.Base, res.Token)

	cleanup := func() {
		// Not the run's ctx: it may be done by now, and the token should still go.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		err := client.Logout(ctx)
		if err != nil {
			slog.Error("moviemov logout", "err", err)
		}
	}

	return client, cleanup, nil
}

func NewApp(
	appAction AppRunHandler,
	compactAction IndexCompactHandler,
) App {
	return &cli.Command{
		Name:   "crawler",
		Action: cli.ActionFunc(appAction),
		Commands: []*cli.Command{
			{
				Name:   "compact",
				Action: cli.ActionFunc(compactAction),
			},
		},
	}
}

// NewIndex opens (or creates) the index at cfg.IndexDir. The returned cleanup closes it
// (wire calls it from InitializeApp's cleanup). Compaction is the `compact` command.
func NewIndex(
	cfg *CrawlerConfig,
) (*san_btree.Index[string, *san_avtub.Resource], func(), error) {
	db, err := san_btree.NewIndex[string, *san_avtub.Resource](cfg.IndexDir)
	if err != nil {
		return nil, nil, fmt.Errorf("open index %s: %w", cfg.IndexDir, err)
	}

	cleanup := func() {
		err := db.Close()
		if err != nil {
			slog.Error("close index", "err", err)
		}
	}

	return db, cleanup, nil
}

type IndexCompactHandler cli.ActionFunc

// NewIndexCompactHandler is the `compact` command: it compacts the index's data files, and
// the X index's when the X step is on.
func NewIndexCompactHandler(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.Resource],
	xs *XStep,
) IndexCompactHandler {
	return func(ctx context.Context, c *cli.Command) error {
		slog.Info("compacting index", "path", cfg.IndexDir)

		err := db.Compact()
		if err != nil {
			return fmt.Errorf("compact index %s: %w", cfg.IndexDir, err)
		}

		slog.Info("index compacted", "entries", db.Len())

		if xs.On() {
			slog.Info("compacting x index", "path", cfg.X.IndexDir)

			err = xs.Compact()
			if err != nil {
				return fmt.Errorf("compact x index %s: %w", cfg.X.IndexDir, err)
			}
		}

		return nil
	}
}
