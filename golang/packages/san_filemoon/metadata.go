package san_filemoon

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/wargasipil/san_remote/hls"
)

// Metadata is what Metadata found of a video; a zero number or "" is not
// known.
type Metadata struct {
	// Code is the video's code ("b5OzdoZW3B8L"); EmbedURL its player's
	// link on Home.
	Code, EmbedURL string
	// Player is the embed page read, where its link redirected
	// (https://filemoon.org/en/<code>/embed).
	Player string
	// FileName is the uploaded file's name, the embed page's <title>
	// ("vidssave.com _, , _ - cover 360P.mp4"); Title is it without a video
	// extension (".mp4", ".mkv" ...).
	FileName, Title string
	// PlaylistURL is the stream's HLS playlist (the page's data-hls-url,
	// https://filemoon.org/en/<code>/stream?hls=1). StreamURL is the media
	// playlist read for the segments: PlaylistURL itself, or the best
	// stream of it when it is a master playlist.
	PlaylistURL, StreamURL string
	// Duration is the stream's length in seconds, to the millisecond (the
	// sum of its #EXTINF);
	// Segments how many segments it has.
	Duration float64
	Segments int
	// Resolution ("1280x720"), Width, Height, Bitrate (bits a second) and
	// Codecs are the best stream's, when the playlist is a master playlist
	// that gives them.
	Resolution    string
	Width, Height int
	Bitrate       int
	Codecs        string
	// PreviewVTTURL is the player's preview thumbnails' VTT
	// (data-preview-vtt-url); ThumbnailURL its poster (poster, else
	// og:image).
	PreviewVTTURL, ThumbnailURL string
}

// Metadata reads a video's details over plain HTTP, the way Filemoon's
// player does:
//
//  1. Home's /<code>/embed (it redirects to /en/<code>/embed): the file's
//     name (<title>), the playlist (data-hls-url), the preview VTT and the
//     poster. An older embed's page (a link on another of Filemoon's hosts,
//     read there when Home has no such video) gives the playlist in a
//     packed script's sources:[{file:"...m3u8"}].
//  2. the playlist: a media playlist's segments and length, or a master
//     playlist's best stream (the most pixels, then bits a second) and
//     that stream's playlist.
//
// A video Filemoon does not have is ErrNotFound; a page or playlist that
// does not load ErrUnreachable; a page without a playlist, or a playlist
// Download could not save (no segments, encrypted), ErrNoVideo. The
// session, heartbeat, view and ads links the page also names are never
// called.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, origin, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code, origin)
	if err != nil {
		return nil, err
	}
	s, err := c.stream(ctx, p)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Code: code, EmbedURL: EmbedURL(code), Player: p.page.String(), FileName: p.fileName,
		Title: cmp.Or(trimExt(p.fileName), code), PlaylistURL: p.playlist, StreamURL: s.url,
		Duration: s.media.Duration, Segments: len(s.media.Segments), PreviewVTTURL: p.vtt, ThumbnailURL: p.thumb}
	if b := s.best; b != nil {
		m.Resolution, m.Width, m.Height, m.Bitrate, m.Codecs = b.Resolution, b.Width, b.Height, b.Bandwidth, b.Codecs
	}
	return m, nil
}

// player is what the embed page said.
type player struct {
	// page is the embed page after redirects.
	page                           *url.URL
	fileName, playlist, vtt, thumb string
}

var (
	titleTag  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTag   = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagAttr   = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	posterRe  = regexp.MustCompile(`(?is)<video\b[^>]*?\sposter\s*=\s*"([^"]*)"|\bposter\s*=\s*"(https?://[^"]*)"`)
	sourcesRe = regexp.MustCompile(`(?is)sources\s*:\s*\[\s*\{\s*file\s*:\s*["']([^"']+)["']`)
	// notFoundRe is how a page says a video is not there: Filemoon's 404
	// page is titled "Not Found"; older ones said "File was deleted" or
	// "File not found".
	notFoundRe = regexp.MustCompile(`(?i)<title>\s*(?:404\s*)?not found\s*</title>|file (?:was |has been )?(?:not found|deleted|removed)|video (?:not found|was deleted|has been (?:deleted|removed))`)
)

// dataAttr reads the first data-<name>="..." of page, entities decoded.
func dataAttr(page []byte, name string) string {
	re := regexp.MustCompile(`(?i)\bdata-` + regexp.QuoteMeta(name) + `\s*=\s*"([^"]*)"`)
	if m := re.FindSubmatch(page); m != nil {
		return strings.TrimSpace(html.UnescapeString(string(m[1])))
	}
	return ""
}

// player reads Home's /<code>/embed, or origin (an older embed's own
// player link) when Home has no such video.
func (c *Client) player(ctx context.Context, code, origin string) (*player, error) {
	p, err := c.embed(ctx, code, EmbedURL(code))
	if err != nil && origin != "" && isNotFound(err) {
		if op, oerr := c.embed(ctx, code, origin); oerr == nil || !isNotFound(oerr) {
			return op, oerr
		}
	}
	return p, err
}

func isNotFound(err error) bool {
	k, ok := err.(*kindError)
	return ok && k.kind == ErrNotFound
}

// embed reads one embed page.
func (c *Client) embed(ctx context.Context, code, link string) (*player, error) {
	body, status, final, err := c.page(ctx, link, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "")
	switch {
	case err != nil:
		return nil, &kindError{msg: fmt.Sprintf("Filemoon's embed page %s did not load: %v", link, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("Filemoon has no video %s: %s is not there (%d)", code, final.Redacted(), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("Filemoon's embed page %s answered %d %s", final.Redacted(), status, http.StatusText(status)), kind: ErrUnreachable}
	}
	return parseEmbed(code, final, body)
}

// parseEmbed reads an embed page that answered 200.
func parseEmbed(code string, final *url.URL, body []byte) (*player, error) {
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
	p := &player{page: final, fileName: pageTitle(body)}
	p.playlist = abs(dataAttr(body, "hls-url"))
	if p.playlist == "" && HasPacked(body) {
		script, err := Unpack(body)
		if err != nil {
			return nil, &kindError{msg: fmt.Sprintf("Filemoon's embed page %s: %v", final.Redacted(), err), kind: ErrNoVideo}
		}
		if m := sourcesRe.FindStringSubmatch(script); m != nil {
			p.playlist = abs(jsUnquote(m[1]))
		}
		if p.playlist == "" {
			return nil, &kindError{msg: fmt.Sprintf("Filemoon's embed page %s: its packed script names no sources:[{file:...}]", final.Redacted()), kind: ErrNoVideo}
		}
	}
	if p.playlist == "" {
		if said := notFoundRe.Find(body); said != nil {
			return nil, &kindError{msg: fmt.Sprintf("Filemoon has no video %s: %s says %q", code, final.Redacted(), html.UnescapeString(stripTags(string(said)))), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("Filemoon's embed page %s names no HLS playlist (data-hls-url) and has no packed player script", final.Redacted()), kind: ErrNoVideo}
	}
	p.vtt = abs(dataAttr(body, "preview-vtt-url"))
	if m := posterRe.FindSubmatch(body); m != nil {
		p.thumb = abs(html.UnescapeString(string(m[1]) + string(m[2])))
	}
	if p.thumb == "" {
		p.thumb = abs(metaContent(body, "og:image"))
	}
	return p, nil
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

func stripTags(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, "")) }

// metaContent is the content of the page's <meta property|name=key>.
func metaContent(body []byte, key string) string {
	for _, tag := range metaTag.FindAll(body, -1) {
		attrs := map[string]string{}
		for _, m := range tagAttr.FindAllSubmatch(tag, -1) {
			attrs[strings.ToLower(string(m[1]))] = string(m[2]) + string(m[3]) + string(m[4])
		}
		if strings.EqualFold(cmp.Or(attrs["property"], attrs["name"]), key) {
			return strings.TrimSpace(html.UnescapeString(attrs["content"]))
		}
	}
	return ""
}

// pageTitle is the embed page's <title> (the file's name), else og:title,
// entities decoded and spaces folded; "" for Filemoon's own name.
func pageTitle(body []byte) string {
	title := ""
	if m := titleTag.FindSubmatch(body); m != nil {
		title = html.UnescapeString(string(m[1]))
	}
	if strings.TrimSpace(title) == "" {
		title = metaContent(body, "og:title")
	}
	title = strings.Join(strings.Fields(title), " ")
	if l := strings.ToLower(title); l == "filemoon" || strings.HasPrefix(l, "filemoon —") || strings.HasPrefix(l, "filemoon -") {
		return ""
	}
	return title
}

// videoExts are the extensions trimExt takes off a file's name.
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

// stream reads p's playlist: a media playlist, or a master playlist's
// best stream's.
func (c *Client) stream(ctx context.Context, p *player) (*stream, error) {
	text, err := c.playlist(ctx, p.playlist, p.page.String())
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
			t, err := c.playlist(ctx, streams[i].URI, p.page.String())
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
			return nil, cmp.Or(lastErr, error(&kindError{msg: fmt.Sprintf("Filemoon's master playlist %s names no stream it can read", p.playlist), kind: ErrNoVideo}))
		}
	}
	s.media = hls.ParseMedia(s.url, text)
	// To the millisecond: the sum of #EXTINF's six decimals is no closer.
	s.media.Duration = math.Round(s.media.Duration*1000) / 1000
	switch {
	case len(s.media.Segments) == 0:
		return nil, &kindError{msg: fmt.Sprintf("Filemoon's playlist %s has no segments", s.url), kind: ErrNoVideo}
	case s.media.Encryption != "":
		return nil, &kindError{msg: fmt.Sprintf("Filemoon's stream %s is encrypted (%s), which san_filemoon does not save", s.url, s.media.Encryption), kind: ErrNoVideo}
	}
	return s, nil
}

// playlist GETs an HLS playlist's text.
func (c *Client) playlist(ctx context.Context, link, referer string) (string, error) {
	body, status, final, err := c.page(ctx, link, "*/*", referer)
	switch {
	case err != nil:
		return "", &kindError{msg: fmt.Sprintf("Filemoon's playlist %s did not load: %v", link, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return "", &kindError{msg: fmt.Sprintf("Filemoon's playlist %s is not there (%d)", final.Redacted(), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return "", &kindError{msg: fmt.Sprintf("Filemoon's playlist %s answered %d %s", final.Redacted(), status, http.StatusText(status)), kind: ErrUnreachable}
	case !hls.IsPlaylist(body):
		return "", &kindError{msg: fmt.Sprintf("Filemoon's playlist %s is no HLS playlist (no #EXTM3U)", final.Redacted()), kind: ErrNoVideo}
	}
	return string(body), nil
}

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
		return nil, res.StatusCode, final, fmt.Errorf("GET %s: %w", final.Redacted(), err)
	}
	if len(body) > PageMax {
		return nil, res.StatusCode, final, fmt.Errorf("GET %s: the page is over %d bytes", final.Redacted(), PageMax)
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
