package san_lulustream

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wargasipil/san_remote/hls"
)

// Metadata is what Metadata found of a video; a zero number or "" is not
// known.
type Metadata struct {
	// Code is the video's code ("z7luhgdsweq7"); EmbedURL and FileURL its
	// player's and its page's links on Home.
	Code, EmbedURL, FileURL string
	// Player is the player's page read, where Home sent it
	// (https://lplaygo.com/e/<code>).
	Player string
	// Title is the video's page's title (its <h1>, spaces folded), else
	// the code.
	Title string
	// ThumbnailURL is the player's poster (image:"...").
	ThumbnailURL string
	// PlaylistURL is the stream's HLS master playlist (the player's
	// sources:[{file:...}]); StreamURL the media playlist read for the
	// segments: the best stream of it, or PlaylistURL itself when that is a
	// media playlist. Both carry a token good until Expires (its s= time
	// plus e= seconds, 8 hours on 2026-11-30): Download reads its own.
	PlaylistURL, StreamURL string
	Expires                time.Time
	// Duration is the stream's length in seconds (the sum of its #EXTINF,
	// else the player's duration); Segments how many segments it has.
	Duration float64
	Segments int
	// Resolution ("568x320"), Width, Height, FrameRate, Bitrate (bits a
	// second) and Codecs are the best stream's, from the master playlist.
	Resolution    string
	Width, Height int
	FrameRate     float64
	Bitrate       int
	Codecs        string
	// Encrypted says the segments are encrypted (#EXT-X-KEY), Encryption
	// how ("AES-128"): Download decrypts them.
	Encrypted  bool
	Encryption string
	// Subtitles are the player's subtitle links, without LuluStream's
	// empty placeholder.
	Subtitles []string
	// Notes say what could not be read (the page's title), in order: the
	// rest of the result is still good.
	Notes []string
}

// Metadata reads a video's details over plain HTTP, the way LuluStream's
// player does:
//
//  1. Home's /e/<code>, which redirects to the player's host of the day:
//     its packed script (Unpack, PlayerSetup) sets up JW Player with the
//     HLS master playlist (sources:[{file:...}]), the poster and tracks;
//  2. Home's /<code>, the file's page: the title (its <h1>);
//  3. the master playlist: the best stream (the most pixels, then bits a
//     second), and that stream's media playlist: segments, length, key.
//
// A video LuluStream does not have is ErrNotFound; a page or playlist that
// does not load ErrUnreachable; a page without the stream, or a stream
// Download could not save, ErrNoVideo. A failure in step 2 is a Note, not
// an error. The view-counting and caption-upload links the page also names
// are never called.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, err := ParseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code)
	if err != nil {
		return nil, err
	}
	s, err := c.stream(ctx, p)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Code: code, EmbedURL: EmbedURL(code), FileURL: FileURL(code), Player: p.page.String(),
		ThumbnailURL: p.thumb, PlaylistURL: p.playlist, StreamURL: s.url, Expires: expiry(p.playlist),
		Duration: cmp.Or(s.media.duration, p.duration), Segments: len(s.media.segments),
		Encrypted: s.media.encryption != "", Encryption: s.media.encryption, Subtitles: p.subtitles}
	if b := s.best; b != nil {
		m.Resolution, m.Width, m.Height, m.FrameRate, m.Bitrate, m.Codecs = b.Resolution, b.Width, b.Height, b.FrameRate, b.Bandwidth, b.Codecs
	}
	title, err := c.title(ctx, code)
	if err != nil {
		m.Notes = append(m.Notes, "no title: "+err.Error())
	}
	m.Title = cmp.Or(title, code)
	return m, nil
}

// expiry is when a playlist link's token ends: its s= (when it was made,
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

// player is what the player's page said.
type player struct {
	// page is the /e/ page after redirects.
	page            *url.URL
	playlist, thumb string
	duration        float64
	subtitles       []string
}

var (
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	h1Tag    = regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1>`)
	tagRe    = regexp.MustCompile(`<[^>]*>`)
	// notFoundRe is how LuluStream's pages say a video is not there: the
	// player's "File is no longer available as it expired or has been
	// deleted.", the file page's "File Not Found" ("The file expired",
	// "The file was deleted by its owner").
	notFoundRe = regexp.MustCompile(`(?i)file is no longer available[^<]*|file not found|no such file|(?:file|video) (?:was|has been) (?:deleted|removed)[^<]*`)
)

func stripTags(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, " ")) }

// player reads Home's /e/<code> for the stream's playlist.
func (c *Client) player(ctx context.Context, code string) (*player, error) {
	link := EmbedURL(code)
	body, status, final, err := c.page(ctx, link, htmlAccept, "")
	switch {
	case err != nil:
		return nil, &kindError{msg: fmt.Sprintf("LuluStream's player page %s did not load: %v", link, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("LuluStream has no video %s: %s is not there (%d)", code, final.Redacted(), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("LuluStream's player page %s answered %d %s", final.Redacted(), status, http.StatusText(status)), kind: ErrUnreachable}
	}
	return parsePlayer(code, final, body)
}

// parsePlayer reads a player page that answered 200.
func parsePlayer(code string, final *url.URL, body []byte) (*player, error) {
	var setup Setup
	if HasPacked(body) {
		script, err := Unpack(body)
		if err != nil {
			return nil, &kindError{msg: fmt.Sprintf("LuluStream's player page %s: %v", final.Redacted(), err), kind: ErrNoVideo}
		}
		setup = PlayerSetup(script)
	}
	if setup.File == "" {
		// A page that sets the player up without packing it.
		setup = PlayerSetup(string(body))
	}
	abs := func(raw string) string {
		if raw == "" {
			return ""
		}
		u, err := final.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		return u.String()
	}
	p := &player{page: final, playlist: abs(setup.File), thumb: abs(setup.Image)}
	if p.playlist == "" {
		if said := notFoundRe.Find(body); said != nil {
			return nil, &kindError{msg: fmt.Sprintf("LuluStream has no video %s: %s says %q", code, final.Redacted(), strings.TrimSpace(html.UnescapeString(string(said)))), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("LuluStream's player page %s has no player script naming the stream (sources:[{file:...}])", final.Redacted()), kind: ErrNoVideo}
	}
	p.duration, _ = strconv.ParseFloat(setup.Duration, 64)
	for _, t := range setup.Tracks {
		if t = abs(t); t != "" {
			p.subtitles = append(p.subtitles, t)
		}
	}
	return p, nil
}

// title reads the video's title from its page on Home.
func (c *Client) title(ctx context.Context, code string) (string, error) {
	link := FileURL(code)
	body, status, final, err := c.page(ctx, link, htmlAccept, "")
	switch {
	case err != nil:
		return "", err
	case status != http.StatusOK:
		return "", fmt.Errorf("%s answered %d %s", link, status, http.StatusText(status))
	}
	if t := PageTitle(body); t != "" {
		return t, nil
	}
	if notFoundRe.Match(body) {
		return "", fmt.Errorf("%s says the file is not there", final.Redacted())
	}
	return "", fmt.Errorf("%s has no title", final.Redacted())
}

// PageTitle reads a LuluStream file page's title: its first <h1> (tags
// taken out), else a <title> other than "Loading..." or LuluStream's own
// name; entities decoded and spaces folded. "" when there is none, or the
// page says the file is not there.
func PageTitle(body []byte) string {
	clean := func(s string) string {
		return strings.Join(strings.Fields(html.UnescapeString(stripTags(s))), " ")
	}
	title := ""
	if m := h1Tag.FindSubmatch(body); m != nil {
		title = clean(string(m[1]))
	}
	if title == "" {
		if m := titleTag.FindSubmatch(body); m != nil {
			title = clean(string(m[1]))
		}
	}
	l := strings.ToLower(title)
	if l == "loading..." || l == "loading" || l == "lulustream" || l == "file not found" || strings.HasPrefix(l, "lulustream -") {
		return ""
	}
	return title
}

// stream is the media playlist a download saves.
type stream struct {
	// url is the media playlist's link; best the master's stream it is
	// (nil for a media playlist given directly).
	url   string
	best  *hls.Stream
	media media
}

// stream reads p's playlist: a master playlist's best stream's, or a
// media playlist.
func (c *Client) stream(ctx context.Context, p *player) (*stream, error) {
	referer := p.page.String()
	text, err := c.playlist(ctx, p.playlist, referer)
	if err != nil {
		return nil, err
	}
	s := &stream{url: p.playlist}
	if streams := hls.ParseMaster(p.playlist, text); len(streams) > 0 {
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
			return nil, cmp.Or(lastErr, error(&kindError{msg: fmt.Sprintf("LuluStream's master playlist %s names no stream it can read", redact(p.playlist)), kind: ErrNoVideo}))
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
		return nil, &kindError{msg: fmt.Sprintf("LuluStream's playlist %s has no segments", redact(s.url)), kind: ErrNoVideo}
	case s.media.byteRange:
		return nil, &kindError{msg: fmt.Sprintf("LuluStream's playlist %s cuts its segments out of one file (#EXT-X-BYTERANGE), which san_lulustream does not read", redact(s.url)), kind: ErrNoVideo}
	}
	for _, seg := range s.media.all() {
		switch {
		case seg.key == nil:
		case seg.key.method != "AES-128":
			return nil, &kindError{msg: fmt.Sprintf("LuluStream's stream %s is encrypted with %s, which san_lulustream does not decrypt (only AES-128)", redact(s.url), seg.key.method), kind: ErrNoVideo}
		case seg.key.uri == "":
			return nil, &kindError{msg: fmt.Sprintf("LuluStream's stream %s names no key (#EXT-X-KEY without URI)", redact(s.url)), kind: ErrNoVideo}
		case seg.seq < 0 && seg.key.iv == nil:
			return nil, &kindError{msg: fmt.Sprintf("LuluStream's stream %s has an encrypted init segment without an IV", redact(s.url)), kind: ErrNoVideo}
		}
	}
	return s, nil
}

// redact is a link without its query (the token).
func redact(link string) string {
	if u, err := url.Parse(link); err == nil {
		u.RawQuery, u.Fragment = "", ""
		return u.String()
	}
	return link
}

// playlist GETs an HLS playlist's text.
func (c *Client) playlist(ctx context.Context, link, referer string) (string, error) {
	body, status, final, err := c.page(ctx, link, "*/*", referer)
	switch {
	case err != nil:
		return "", &kindError{msg: fmt.Sprintf("LuluStream's playlist %s did not load: %v", redact(link), err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return "", &kindError{msg: fmt.Sprintf("LuluStream's playlist %s is not there (%d)", redact(final.String()), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return "", &kindError{msg: fmt.Sprintf("LuluStream's playlist %s answered %d %s", redact(final.String()), status, http.StatusText(status)), kind: ErrUnreachable}
	case !hls.IsPlaylist(body):
		return "", &kindError{msg: fmt.Sprintf("LuluStream's playlist %s is no HLS playlist (no #EXTM3U)", redact(final.String())), kind: ErrNoVideo}
	}
	return string(body), nil
}

// htmlAccept is a browser's Accept for a page.
const htmlAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

// page GETs a page as a browser would and reads up to PageMax of it; the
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
		return nil, res.StatusCode, final, fmt.Errorf("GET %s: the page is over %d bytes", redact(final.String()), PageMax)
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
		// The bytes as stored, so Range offsets are the segment's.
		req.Header.Set("Accept-Encoding", "identity")
	}
	return c.http.Do(req)
}
