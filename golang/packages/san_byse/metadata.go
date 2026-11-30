package san_byse

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/wargasipil/san_remote/hls"
)

// The kinds of source a video has (Metadata.SourceKind).
const (
	KindHLS = "hls"
	KindMP4 = "mp4"
)

// Metadata is what Metadata found of a video; a zero number, time or ""
// is not known.
type Metadata struct {
	// Code is the video's code ("pi7r7r29w7e2"); EmbedURL its player's
	// link on Home; API the API link read.
	Code, EmbedURL, API string
	// Title is the video's title (spaces folded, a video extension taken
	// off), else the code; Description its description.
	Title, Description string
	// ThumbnailURL is its poster (https://img-place.com/<code>.jpg).
	ThumbnailURL string
	// Owner is the uploader's login; Uploaded when it was uploaded.
	Owner    string
	Uploaded time.Time
	// DownloadAllowed is the owner's setting for Byse's download page;
	// PremiumOnly says only premium viewers may play it. San_byse saves
	// the player's stream either way.
	DownloadAllowed, PremiumOnly bool
	// SourceURL is the stream picked from the decrypted playback (the
	// tallest), SourceKind KindHLS (an HLS master playlist) or KindMP4,
	// Quality Byse's label of it ("1080p", which on 2026-11-30 was not the
	// stream's real size: see Resolution) and MimeType its type. Its token
	// is good until Expires (the link's s= time plus e= seconds, 3 hours on
	// 2026-11-30; else the playback's expires_at): Download reads its own.
	SourceURL, SourceKind, Quality, MimeType string
	Expires                                  time.Time
	// StreamURL is the HLS media playlist read for the segments: the best
	// stream of SourceURL, or SourceURL itself when that is a media
	// playlist or an MP4.
	StreamURL string
	// Duration is the length in seconds (the sum of the playlist's
	// #EXTINF, to the millisecond, else the API's duration_seconds);
	// Segments how many segments the HLS stream has.
	Duration float64
	Segments int
	// Resolution ("568x320"), Width, Height, FrameRate, Bitrate (bits a
	// second) and Codecs are the best stream's, from the master playlist;
	// without one, Height and Bitrate are the source's.
	Resolution    string
	Width, Height int
	FrameRate     float64
	Bitrate       int
	Codecs        string
	// Size is the video's size in bytes: an MP4's from a one-byte Range
	// request, else the source's size_bytes (for HLS, the video Byse
	// stores; the saved file differs a little). ContentType is an MP4's.
	Size        int64
	ContentType string
	// Notes say what could not be read (an MP4's size), in order: the rest
	// of the result is still good.
	Notes []string
}

// Metadata reads a video's details over plain HTTP, the way Byse's player
// does:
//
//  1. Home's API, GET /api/videos/<code> (no cookie, token or Referer
//     needed): the title, poster, length, owner and settings, and the
//     playback object, which is decrypted (AES-256-GCM, its key two of
//     its key_parts) into the sources;
//  2. the tallest source: an HLS master playlist's best stream (the most
//     pixels, then bits a second) and that stream's media playlist, or an
//     MP4's size and type by a one-byte Range request.
//
// A video Byse does not have is ErrNotFound; one still encoding
// ErrProcessing; premium-only ErrPremium; an API or playlist that does not
// answer ErrUnreachable; a playback that does not decrypt ErrDecrypt; an
// answer without a stream Download can save ErrNoVideo. The view, stats,
// heartbeat, ads and report links the player also calls are never called.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, origin, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	v, err := c.video(ctx, code, origin)
	if err != nil {
		return nil, err
	}
	in := v.info
	m := &Metadata{Code: code, EmbedURL: EmbedURL(code), API: v.api, Title: title(in.Title, code),
		Description: strings.TrimSpace(in.Description), ThumbnailURL: cmp.Or(in.PosterURL, v.pb.PosterURL),
		Owner: in.OwnerLogin, Uploaded: parseTime(in.CreatedAt), DownloadAllowed: in.DownloadAllowed, PremiumOnly: in.PremiumOnly,
		SourceURL: v.src.URL, Quality: v.src.Label, MimeType: v.src.MimeType,
		Expires:  cmp.Or(expiry(v.src.URL), parseTime(v.pb.ExpiresAt)),
		Duration: in.DurationSeconds, Height: v.src.Height, Bitrate: v.src.BitrateKbps * 1000, Size: v.src.SizeBytes}
	if !v.src.hls() {
		m.SourceKind, m.StreamURL = KindMP4, v.src.URL
		size, typ, err := c.probe(ctx, v.src.URL)
		if err != nil {
			m.Notes = append(m.Notes, "no size: "+err.Error())
		} else {
			m.Size, m.ContentType = cmp.Or(size, m.Size), typ
		}
		return m, nil
	}
	s, err := c.stream(ctx, v.src.URL)
	if err != nil {
		return nil, err
	}
	m.SourceKind, m.StreamURL, m.Segments = KindHLS, s.url, len(s.media.Segments)
	m.Duration = cmp.Or(s.media.Duration, m.Duration)
	if b := s.best; b != nil {
		m.Resolution, m.Width, m.Height, m.FrameRate, m.Codecs = b.Resolution, b.Width, cmp.Or(b.Height, m.Height), b.FrameRate, b.Codecs
		m.Bitrate = cmp.Or(b.Bandwidth, m.Bitrate)
	}
	return m, nil
}

// title is the API's title, spaces folded and a video extension taken
// off, else code.
func title(t, code string) string {
	return cmp.Or(trimExt(strings.Join(strings.Fields(t), " ")), code)
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

// expiry is when a source link's token ends: its s= (when it was made,
// Unix seconds) plus e= (how long it holds, seconds); zero when not given.
func expiry(link string) time.Time {
	u, err := url.Parse(link)
	if err != nil {
		return time.Time{}
	}
	s, err1 := strconv.ParseInt(u.Query().Get("s"), 10, 64)
	e, err2 := strconv.ParseInt(u.Query().Get("e"), 10, 64)
	if err1 != nil || err2 != nil || s <= 0 || e <= 0 {
		return time.Time{}
	}
	return time.Unix(s+e, 0)
}

// videoExts are the extensions trimExt takes off a title.
var videoExts = []string{".mp4", ".mkv", ".avi", ".mov", ".webm", ".m4v", ".flv", ".wmv", ".ts", ".mpg", ".mpeg", ".3gp"}

// trimExt is name without a video extension.
func trimExt(name string) string {
	ext := strings.ToLower(path.Ext(name))
	for _, e := range videoExts {
		if ext == e {
			return strings.TrimSpace(name[:len(name)-len(ext)])
		}
	}
	return name
}

// stream is the media playlist a download saves.
type stream struct {
	// url is the media playlist's link; best the master's stream it is
	// (nil for a media playlist given directly).
	url   string
	best  *hls.Stream
	media hls.Media
}

// stream reads an HLS source: a media playlist, or a master playlist's
// best stream's.
func (c *Client) stream(ctx context.Context, link string) (*stream, error) {
	text, err := c.playlist(ctx, link)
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
			t, err := c.playlist(ctx, streams[i].URI)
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
			return nil, cmp.Or(lastErr, error(&kindError{msg: fmt.Sprintf("Byse's master playlist %s names no stream it can read", redact(link)), kind: ErrNoVideo}))
		}
	}
	s.media = hls.ParseMedia(s.url, text)
	// To the millisecond: the sum of #EXTINF's decimals is no closer.
	s.media.Duration = math.Round(s.media.Duration*1000) / 1000
	switch {
	case len(s.media.Segments) == 0:
		return nil, &kindError{msg: fmt.Sprintf("Byse's playlist %s has no segments", redact(s.url)), kind: ErrNoVideo}
	case s.media.Encryption != "":
		return nil, &kindError{msg: fmt.Sprintf("Byse's stream %s is encrypted (%s), which san_byse does not save", redact(s.url), s.media.Encryption), kind: ErrNoVideo}
	}
	return s, nil
}

// redact is link without its query (the token).
func redact(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	u.RawQuery = ""
	return u.Redacted()
}

// playlist GETs an HLS playlist's text. Byse's CDN needs no Referer; the
// player's page is sent as one anyway, as hls.js does.
func (c *Client) playlist(ctx context.Context, link string) (string, error) {
	body, status, final, err := c.page(ctx, link, "*/*", Home+"/")
	switch {
	case err != nil:
		return "", &kindError{msg: fmt.Sprintf("Byse's playlist %s did not load: %v", redact(link), err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return "", &kindError{msg: fmt.Sprintf("Byse's playlist %s is not there (%d)", redact(final.String()), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return "", &kindError{msg: fmt.Sprintf("Byse's playlist %s answered %d %s", redact(final.String()), status, http.StatusText(status)), kind: ErrUnreachable}
	case !hls.IsPlaylist(body):
		return "", &kindError{msg: fmt.Sprintf("Byse's playlist %s is no HLS playlist (no #EXTM3U)", redact(final.String())), kind: ErrNoVideo}
	}
	return string(body), nil
}

// probe asks an MP4 for its first byte: its size (Content-Range's total,
// else Content-Length of a 200) and type.
func (c *Client) probe(ctx context.Context, link string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.get(ctx, link, videoAccept, "bytes=0-0", Home+"/")
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	typ := res.Header.Get("Content-Type")
	switch res.StatusCode {
	case http.StatusPartialContent:
		if _, total, ok := contentRange(res.Header.Get("Content-Range")); ok && total > 0 {
			return total, typ, nil
		}
		return 0, typ, fmt.Errorf("the MP4 answered with Content-Range %q", res.Header.Get("Content-Range"))
	case http.StatusOK:
		if res.ContentLength > 0 {
			return res.ContentLength, typ, nil
		}
		return 0, typ, fmt.Errorf("the MP4 gave no length")
	}
	return 0, typ, fmt.Errorf("the MP4 answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))
}

// page GETs a link as a browser would and reads up to PageMax of it; the
// status and the link it came from (after redirects) come back with it.
func (c *Client) page(ctx context.Context, link, accept, referer string) (body []byte, status int, final *url.URL, err error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.get(ctx, link, accept, "", referer)
	if err != nil {
		return nil, 0, nil, err
	}
	defer res.Body.Close()
	final = res.Request.URL
	body, err = io.ReadAll(io.LimitReader(res.Body, PageMax+1))
	if err != nil {
		return nil, res.StatusCode, final, fmt.Errorf("GET %s: %w", redact(final.String()), err)
	}
	if len(body) > PageMax {
		return nil, res.StatusCode, final, fmt.Errorf("GET %s: the answer is over %d bytes", redact(final.String()), PageMax)
	}
	return body, res.StatusCode, final, nil
}

// get sends a browser's GET, with rng as its Range and referer as its
// Referer when given.
func (c *Client) get(ctx context.Context, link, accept, rng, referer string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,id;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if rng != "" {
		req.Header.Set("Range", rng)
		// The bytes as stored, so Range offsets are the file's.
		req.Header.Set("Accept-Encoding", "identity")
	}
	return c.http.Do(req)
}
