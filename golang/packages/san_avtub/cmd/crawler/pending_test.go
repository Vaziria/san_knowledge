package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// waitFor waits up to 5 s for ok.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// watch runs h's pending check every `every` until the test ends, and waits for it to stop.
func (h *harness) watch(t *testing.T, every time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.c.watchPending(ctx, every)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the pending check did not stop with its ctx")
		}
	})
}

// A video whose thumbnail was not ready at the upload is posted by the pending check once
// it is, with no new pass over the sitemap (the user, 2026-12-27: "make it check every 3
// minute by spawn own goroutine").
func TestPendingCheckPostsOnceThumbnailIsReady(t *testing.T) {
	h := newHarness(t, nil, "Slow")
	h.thumbWait = 2 // the pass's check and the first pending check find no thumbnail

	if err := h.c.pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := h.ev.take(), []string{"download Slow", "upload Slow", "x Slow"}; !slices.Equal(got, want) {
		t.Fatalf("pass did %q, want %q", got, want)
	}

	h.watch(t, time.Millisecond)
	waitFor(t, "the MovieMov post", func() bool { return h.movieCount("Slow") == 1 })
	time.Sleep(20 * time.Millisecond) // more checks: none posts it again

	if got := h.ev.take(); !slices.Equal(got, []string{"moviemov Slow"}) {
		t.Fatalf("pending checks did %q", got)
	}
	if h.movieCount("Slow") != 1 || h.x.count() != 1 {
		t.Fatalf("MovieMov %d, X %d posts", h.movieCount("Slow"), h.x.count())
	}
	res, _, _ := h.db.Get(h.state(t, "Slow").ID)
	if res.MovieMovLink == "" || res.VidaraUploadedThumbnail == "" {
		t.Fatalf("saved %+v", res)
	}
}

// The pass starts the pending check itself, once the service is ready.
func TestPassStartsThePendingCheck(t *testing.T) {
	h := newHarness(t, nil, "Later")
	h.thumbWait = 1
	h.c.every = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for range 2 { // a second pass starts no second check
		if err := h.c.pass(ctx); err != nil {
			t.Fatal(err)
		}
	}

	waitFor(t, "the MovieMov post", func() bool { return h.movieCount("Later") == 1 })
	cancel()
	time.Sleep(10 * time.Millisecond)
	if n := h.movieCount("Later"); n != 1 {
		t.Fatalf("posted %d times", n)
	}
}

// The pass and the pending check run at the same time: each video is posted once on X and
// once on MovieMov, and never two posts at once.
func TestPassAndPendingCheckPostEachVideoOnce(t *testing.T) {
	titles := []string{"One", "Two", "Three", "Four", "Five", "Six"}
	h := newHarness(t, nil, titles...)
	h.movieDelay = 3 * time.Millisecond // a post the other side can run into

	h.watch(t, 100*time.Microsecond)
	if err := h.c.pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, title := range titles {
		waitFor(t, title+" on MovieMov", func() bool { return h.movieCount(title) >= 1 })
	}
	time.Sleep(20 * time.Millisecond) // more checks: none posts again

	x := map[string]int{}
	for _, ev := range h.ev.take() {
		if title, ok := strings.CutPrefix(ev, "x "); ok {
			x[title]++
		}
	}
	for _, title := range titles {
		if n := h.movieCount(title); n != 1 {
			t.Errorf("%s: %d MovieMov posts", title, n)
		}
		if x[title] != 1 {
			t.Errorf("%s: %d X posts", title, x[title])
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.maxBusy != 1 {
		t.Errorf("%d posts ran at once", h.maxBusy)
	}
}
