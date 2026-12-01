package san_vidhide

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/wargasipil/san_remote/hls"
)

// stream is the media playlist a download saves.
type stream struct {
	// source is the player's name of the source read ("hls2"), playlist
	// its link; url the media playlist's link; best the master's stream it
	// is (nil for a media playlist given directly).
	source, playlist, url string
	best                  *hls.Stream
	media                 media
}

// stream tries p's sources in the player's order and reads the first one
// that gives a stream. Each source gets at most c.source for its
// playlists, and its reason goes in its Err. When none gives one, the
// error names each source's reason: ErrUnreachable when any did not
// answer (it may come back), ErrNotFound when all were 404, else
// ErrNoVideo.
func (c *Client) stream(ctx context.Context, code string, p *player) (*stream, error) {
	referer := p.page.String()
	var why []string
	unreachable, notFound := false, 0
	for i := range p.sources {
		src := &p.sources[i]
		s, err := c.streamFrom(ctx, src.URL, referer)
		if err == nil {
			s.source = src.Name
			return s, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("san_vidhide: reading %s's stream stopped: %w", code, context.Cause(ctx))
		}
		src.Err = err
		why = append(why, src.Name+": "+err.Error())
		switch {
		case errors.Is(err, ErrNotFound):
			notFound++
		case errors.Is(err, ErrNoVideo):
		default:
			unreachable = true
		}
	}
	msg := fmt.Sprintf("VidHide's video %s: no stream source gave its playlist (%s)", code, strings.Join(why, "; "))
	switch {
	case unreachable:
		return nil, &kindError{msg: msg + ": its stream servers are down or blocked from this network; try again later, or through a proxy or VPN (WithHTTPClient)", kind: ErrUnreachable}
	case notFound == len(p.sources):
		return nil, &kindError{msg: msg, kind: ErrNotFound}
	}
	return nil, &kindError{msg: msg, kind: ErrNoVideo}
}

// streamFrom reads one source within c.source: an answer that does not
// come in that time is ErrUnreachable, and the next source is tried.
func (c *Client) streamFrom(ctx context.Context, link, referer string) (*stream, error) {
	sctx := ctx
	if c.source > 0 {
		var cancel context.CancelFunc
		sctx, cancel = context.WithTimeout(ctx, c.source)
		defer cancel()
	}
	s, err := c.readStream(sctx, link, referer)
	if err != nil && ctx.Err() == nil && sctx.Err() != nil {
		return nil, &kindError{msg: fmt.Sprintf("%s gave no playlist in %s", redact(link), c.source), kind: ErrUnreachable, err: err}
	}
	if err == nil {
		s.playlist = link
	}
	return s, err
}

// readStream reads an HLS source: a master playlist's best stream's media
// playlist (the next best when one does not load), or a media playlist.
func (c *Client) readStream(ctx context.Context, link, referer string) (*stream, error) {
	text, err := c.playlist(ctx, link, referer)
	if err != nil {
		return nil, err
	}
	s := &stream{url: link}
	if streams := hls.ParseMaster(link, text); len(streams) > 0 {
		hls.SortBest(streams)
		var lastErr error
		for i := range streams {
			if streams[i].Unresolved {
				continue
			}
			t, err := c.playlist(ctx, streams[i].URI, referer)
			if err != nil {
				lastErr = err
				if ctx.Err() != nil {
					return nil, err
				}
				continue
			}
			s.url, s.best, text = streams[i].URI, &streams[i], t
			break
		}
		if s.best == nil {
			return nil, cmp.Or(lastErr, error(&kindError{msg: fmt.Sprintf("VidHide's master playlist %s names no stream it can read", redact(link)), kind: ErrNoVideo}))
		}
	}
	s.media = parseMedia(s.url, text)
	return checkStream(s)
}

// checkStream refuses a stream Download could not save: no segments,
// byte ranges, or an encryption other than AES-128 with a key.
func checkStream(s *stream) (*stream, error) {
	switch {
	case len(s.media.segments) == 0:
		return nil, &kindError{msg: fmt.Sprintf("VidHide's playlist %s has no segments", redact(s.url)), kind: ErrNoVideo}
	case s.media.byteRange:
		return nil, &kindError{msg: fmt.Sprintf("VidHide's playlist %s cuts its segments out of one file (#EXT-X-BYTERANGE), which san_vidhide does not read", redact(s.url)), kind: ErrNoVideo}
	}
	for _, seg := range s.media.all() {
		switch {
		case seg.key == nil:
		case seg.key.method != "AES-128":
			return nil, &kindError{msg: fmt.Sprintf("VidHide's stream %s is encrypted with %s, which san_vidhide does not decrypt (only AES-128)", redact(s.url), seg.key.method), kind: ErrNoVideo}
		case seg.key.uri == "":
			return nil, &kindError{msg: fmt.Sprintf("VidHide's stream %s names no key (#EXT-X-KEY without URI)", redact(s.url)), kind: ErrNoVideo}
		case seg.seq < 0 && seg.key.iv == nil:
			return nil, &kindError{msg: fmt.Sprintf("VidHide's stream %s has an encrypted init segment without an IV", redact(s.url)), kind: ErrNoVideo}
		}
	}
	return s, nil
}

// playlist GETs an HLS playlist's text, with the player's page as its
// Referer.
func (c *Client) playlist(ctx context.Context, link, referer string) (string, error) {
	body, status, final, err := c.page(ctx, link, "*/*", referer)
	switch {
	case err != nil:
		return "", &kindError{msg: fmt.Sprintf("%s did not load: %v", redact(link), err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return "", &kindError{msg: fmt.Sprintf("%s is not there (%d)", redact(final.String()), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return "", &kindError{msg: fmt.Sprintf("%s answered %d %s", redact(final.String()), status, http.StatusText(status)), kind: ErrUnreachable}
	case !hls.IsPlaylist(body):
		return "", &kindError{msg: fmt.Sprintf("%s is no HLS playlist (no #EXTM3U)", redact(final.String())), kind: ErrNoVideo}
	}
	return string(body), nil
}
