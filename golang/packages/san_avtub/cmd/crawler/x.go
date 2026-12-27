package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"time"

	"github.com/wargasipil/san_avtub"
	"github.com/wargasipil/san_btree"
	"github.com/wargasipil/san_remote_apps"
)

// XStep posts an ASCII clip of each new video on X, before its MovieMov post (the user,
// 2026-12-03: "after download, crop to 20 second, convert it to ASCII and post in X too",
// "3 before movie mov post and save state on DB too"):
//
//   - Clip, right after the download (the Vidara upload deletes the file): a random part of
//     cfg.X.ClipSeconds in a random style, saved as <clip_dir>/<id>.mp4.
//   - Post, after the Vidara upload and before the MovieMov post: the caption template
//     filled, the clip attached, through San Remote's X service.
//
// Its state (XPost) is kept in its own index, cfg.X.IndexDir. A failure is logged and
// recorded there, and never holds up the MovieMov post; the next run tries the post again
// until MaxAttempts. Off (every method a no-op, no clip made, no index opened) while x.enabled
// is false or x.caption is empty (the user, 2026-12-03: "4 I'll set later in config").
//
// Post and NewRun share tried, a plain map: the crawler calls them only under crawler.mu.
type XStep struct {
	db          *san_btree.Index[string, *san_avtub.XPost] // nil when off
	clip        san_avtub.XClipHandler
	post        san_avtub.XPostHandler
	maxAttempts int
	now         func() time.Time

	tried map[string]bool // posts tried in this run: one try per run each
}

// NewXIndex opens (or creates) the X state's index at cfg.X.IndexDir, next to the main one:
// a separate index, so the main index's Resource type and San's files stay as they are. It
// returns nil, and creates nothing, while the X step is off.
func NewXIndex(cfg *CrawlerConfig) (*san_btree.Index[string, *san_avtub.XPost], func(), error) {
	if !cfg.X.On() {
		return nil, func() {}, nil
	}

	db, err := san_btree.NewIndex[string, *san_avtub.XPost](cfg.X.IndexDir)
	if err != nil {
		return nil, nil, fmt.Errorf("open x index %s: %w", cfg.X.IndexDir, err)
	}

	cleanup := func() {
		err := db.Close()
		if err != nil {
			slog.Error("close x index", "err", err)
		}
	}

	return db, cleanup, nil
}

// NewXConverter is the real clip maker: ffprobe and ffmpeg through san_ascii.
func NewXConverter() san_avtub.XConverter {
	return san_avtub.ASCIIConverter{}
}

// NewXStep is the X step of cfg.X, posting through remote; off when db is nil.
func NewXStep(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.XPost],
	remote *san_remote_apps.Client,
	conv san_avtub.XConverter,
) *XStep {
	rnd := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(os.Getpid())))
	return newXStep(cfg, db, remote, conv, rnd, time.Now)
}

// newXStep is NewXStep with the randomness and the clock given (tests).
func newXStep(
	cfg *CrawlerConfig,
	db *san_btree.Index[string, *san_avtub.XPost],
	remote *san_remote_apps.Client,
	conv san_avtub.XConverter,
	rnd *rand.Rand,
	now func() time.Time,
) *XStep {
	xc := cfg.X

	return &XStep{
		db: db,
		clip: san_avtub.NewXClipHandler(san_avtub.XClipOptions{
			Dir:     xc.ClipDir,
			Seconds: xc.ClipSeconds,
			Styles:  xc.Styles,
			MaxSide: xc.MaxSide,
			CRF:     xc.CRF,
			Preset:  xc.Preset,
			FPS:     xc.FPS,
		}, conv, rnd),
		post:        san_avtub.NewXPostHandler(remote, xc.Caption, xc.Lead, now),
		maxAttempts: xc.MaxAttempts,
		now:         now,
		tried:       map[string]bool{},
	}
}

// On says whether the X step runs.
func (s *XStep) On() bool { return s != nil && s.db != nil }

// NewRun starts a run: each pending post gets one try in it.
func (s *XStep) NewRun() {
	if s.On() {
		s.tried = map[string]bool{}
	}
}

// Clip makes res's ASCII clip from its download and saves the X state. A failure is
// recorded and logged, not returned: it never stops the crawl. The error is ctx's when the
// run is stopping, or the index's.
func (s *XStep) Clip(ctx context.Context, res *san_avtub.Resource) error {
	if !s.On() {
		return nil
	}

	st, found, err := s.db.Get(res.ID)
	if err != nil {
		return err
	}

	if found {
		if st.Posted() {
			return nil
		}

		// Made by an earlier run that stopped before the upload: still there.
		if st.ClipPath != "" {
			if _, err := os.Stat(st.ClipPath); err == nil {
				return nil
			}
		}
	} else {
		st = &san_avtub.XPost{ID: res.ID}
	}

	slog.Info("x: making the ascii clip", "link", res.Link)

	err = s.clip(ctx, res, st)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		slog.Error("x: clip failed, no x post for it", "link", res.Link, "err", err)
		st.ClipPath = ""
		st.LastError = err.Error()

		return s.db.Put(res.ID, st)
	}

	slog.Info("x: clip made", "link", res.Link, "path", st.ClipPath, "start", st.ClipStart, "seconds", st.ClipSeconds, "style", st.Style)
	st.LastError = ""

	return s.db.Put(res.ID, st)
}

// Post posts res's clip on X once res is on Vidara, if it is waiting to be posted and has
// tries left, at most once per run. Its result is saved in the X state; the clip is deleted
// once X took it, and kept for the next try otherwise. A failure is recorded and logged,
// not returned: the MovieMov post goes on. The error is ctx's when the run is stopping, or
// the index's.
func (s *XStep) Post(ctx context.Context, res *san_avtub.Resource) error {
	if !s.On() || s.tried[res.ID] || res.VidaraUploadedLink == "" {
		return nil
	}

	st, found, err := s.db.Get(res.ID)
	if err != nil {
		return err
	}

	if !found || !s.waiting(st) {
		return nil
	}

	s.tried[res.ID] = true

	if _, err := os.Stat(st.ClipPath); err != nil {
		slog.Error("x: the clip is gone, no x post for it", "link", res.Link, "path", st.ClipPath, "err", err)
		st.ClipPath = ""
		st.LastError = fmt.Sprintf("clip gone: %v", err)

		return s.db.Put(res.ID, st)
	}

	slog.Info("post to x", "link", res.Link, "try", st.Attempts+1)

	st.Attempts++
	st.LastTryAt = s.now().Unix()

	err = s.post(ctx, res, st)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		st.LastError = err.Error()
		slog.Error("x: post failed", "link", res.Link, "try", st.Attempts, "of", s.maxAttempts, "err", err)

		return s.db.Put(res.ID, st)
	}

	st.LastError = ""

	// Only once X took it: a failed post keeps the clip for the next try.
	clip := st.ClipPath
	st.ClipPath = ""

	err = s.db.Put(res.ID, st)
	if err != nil {
		return err
	}

	slog.Info("x: posted", "link", res.Link, "at", time.Unix(st.ScheduledAt, 0), "shown", st.Shown)

	err = os.Remove(clip)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("x: delete the posted clip", "path", clip, "err", err)
	}

	return nil
}

// waiting says whether st is a clip waiting to be posted, with tries left.
func (s *XStep) waiting(st *san_avtub.XPost) bool {
	return st != nil && !st.Posted() && st.ClipPath != "" && st.Attempts < s.maxAttempts
}

// Pending lists the IDs of the clips waiting to be posted, with tries left.
func (s *XStep) Pending() []string {
	if !s.On() {
		return nil
	}

	var ids []string
	for id, st := range s.db.All() {
		if s.waiting(st) {
			ids = append(ids, id)
		}
	}

	return ids
}

// Discard drops res's clip and X state: res is skipped for good (Vidara does not take it).
func (s *XStep) Discard(res *san_avtub.Resource) error {
	if !s.On() {
		return nil
	}

	st, found, err := s.db.Get(res.ID)
	if err != nil || !found || st.Posted() {
		return err
	}

	if st.ClipPath != "" {
		_ = os.Remove(st.ClipPath)
	}

	_, err = s.db.Delete(res.ID)

	return err
}

// Compact compacts the X index's data files.
func (s *XStep) Compact() error {
	if !s.On() {
		return nil
	}

	return s.db.Compact()
}
