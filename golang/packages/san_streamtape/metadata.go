package san_streamtape

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Metadata is what Metadata found of a video; a zero number or "" is not
// known.
type Metadata struct {
	// Code is the video's code ("PkwaejoAp6U028M"); EmbedURL its player
	// link on Home.
	Code, EmbedURL string
	// Title is FileName without its extension (".mp4").
	Title string
	// FileName is the uploaded file's name, the page's og:title
	// ("<name> 360P.mp4").
	FileName string
	// ThumbnailURL is the page's og:image (on thumb.tapecontent.net).
	ThumbnailURL string
	// GetVideoURL is the get_video link the page's scripts build (see
	// GetVideoLink), good until Expires (its expires= value, about a day
	// ahead) and only from the same IP address (its ip= value): Download
	// reads its own.
	GetVideoURL string
	// VideoURL is where GetVideoURL sends (a 302): the MP4 on Streamtape's
	// video server, https://<n>.tapecontent.net/radosgw/<code>/.../<file>.
	VideoURL string
	Expires  time.Time
	// Size (bytes) and ContentType are the MP4's, from a one-byte Range
	// request to VideoURL; 0 and "" with a Note when the video server did
	// not answer (some networks block it).
	Size        int64
	ContentType string
	// Notes say what could not be read (the title, the size and why), in
	// order: the rest of the result is still good.
	Notes []string
}

var (
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTag  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagAttr  = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	// notFoundRe is how Streamtape's page says a video is not there:
	// "Video not found!", "Maybe it got deleted by the creator!".
	notFoundRe = regexp.MustCompile(`(?i)(?:video|file) (?:was )?not found|got deleted|(?:has been|was) (?:deleted|removed)`)
)

// videoExt are the extensions Title drops from FileName.
var videoExt = map[string]bool{".mp4": true, ".m4v": true, ".mkv": true, ".webm": true, ".avi": true, ".mov": true, ".flv": true, ".wmv": true, ".ts": true}

// player is what the player's page said, and where its get_video link
// sends.
type player struct {
	// page is the /e/ page after redirects.
	page            *url.URL
	fileName, title string
	image           string
	getVideo, video string
	expires         time.Time
}

// Metadata reads a video's details over plain HTTP, the way Streamtape's
// player does:
//
//  1. the link's /e/<code>/ (Home's for a bare code, and Home's again
//     when the link's mirror does not answer): its og:title (the file's
//     name), og:image, and the get_video link its scripts build
//     (GetVideoLink);
//  2. that get_video link, which answers 302 to the MP4 on Streamtape's
//     video server: VideoURL (the redirect is not followed);
//  3. a Range: bytes=0-0 request for the MP4: its size (Content-Range)
//     and type.
//
// A video Streamtape does not have is ErrNotFound; a page that does not
// load ErrUnreachable; a page without the video's link, or a get_video
// link that sends nowhere, ErrNoVideo. A failure in step 3 is a Note, not
// an error: on a network that blocks the video server, the Note names
// the host and Size is 0.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, origin, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code, origin)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Code: code, EmbedURL: EmbedURL(code), Title: p.title, FileName: p.fileName, ThumbnailURL: p.image,
		GetVideoURL: p.getVideo, VideoURL: p.video, Expires: p.expires}
	if p.fileName == "" {
		m.Notes = append(m.Notes, "no title: the page "+p.page.String()+" has no og:title")
	}
	size, typ, err := c.size(ctx, p)
	if err != nil {
		m.Notes = append(m.Notes, "no size: "+err.Error())
	}
	m.Size, m.ContentType = size, typ
	return m, nil
}

// player reads the video's /e/ page on origin's host (Home's for a bare
// code, and Home's again when origin's does not answer), then asks its
// get_video link where the MP4 is.
func (c *Client) player(ctx context.Context, code, origin string) (*player, error) {
	origins := []string{cmp.Or(origin, Home)}
	if origins[0] != Home {
		origins = append(origins, Home)
	}
	var said []string
	for _, o := range origins {
		p, err := c.page(ctx, o+"/e/"+code+"/")
		if errors.Is(err, ErrUnreachable) {
			said = append(said, err.Error())
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := c.resolve(ctx, p); err != nil {
			return nil, err
		}
		return p, nil
	}
	return nil, &kindError{msg: strings.Join(said, "; "), kind: ErrUnreachable}
}

// page reads a /e/ page.
func (c *Client) page(ctx context.Context, raw string) (*player, error) {
	body, status, final, err := c.get(ctx, raw, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "")
	switch {
	case err != nil:
		return nil, &kindError{msg: fmt.Sprintf("Streamtape's page %s did not load: %v", raw, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("Streamtape has no video %s (%d: \"Video not found!\")", raw, status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("Streamtape's page %s answered %d %s", raw, status, http.StatusText(status)), kind: ErrUnreachable}
	}
	p := &player{page: final}
	gv, err := GetVideoLink(string(body))
	if err != nil {
		if said := notFoundRe.Find(body); said != nil {
			return nil, &kindError{msg: fmt.Sprintf("Streamtape has no video %s: its page says %q", raw, html.UnescapeString(string(said))), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("Streamtape's page %s: %v", final.Redacted(), err), kind: ErrNoVideo}
	}
	p.getVideo = gv
	if u, err := url.Parse(gv); err == nil {
		if n, err := strconv.ParseInt(u.Query().Get("expires"), 10, 64); err == nil && n > 0 {
			p.expires = time.Unix(n, 0)
		}
	}
	var image string
	image, p.fileName = pageMeta(body)
	p.title = p.fileName
	if ext := strings.ToLower(path.Ext(p.title)); videoExt[ext] {
		p.title = strings.TrimSpace(p.title[:len(p.title)-len(ext)])
	}
	if image != "" {
		if u, err := final.Parse(image); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			p.image = u.String()
		}
	}
	return p, nil
}

// resolve asks the page's get_video link, with the page as Referer and
// without following redirects, for where the MP4 is: its 302's Location.
func (c *Client) resolve(ctx context.Context, p *player) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.getVideo, nil)
	if err != nil {
		return &kindError{msg: fmt.Sprintf("Streamtape's get_video link %q: %v", p.getVideo, err), kind: ErrNoVideo}
	}
	c.headers(req, "video/webm,video/ogg,video/*;q=0.9,application/ogg;q=0.7,audio/*;q=0.6,*/*;q=0.5", p.page.String())
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		return &kindError{msg: fmt.Sprintf("Streamtape's get_video link did not answer: %v", err), kind: ErrUnreachable, err: err}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	status := res.StatusCode
	switch {
	case status >= 300 && status < 400:
		loc := res.Header.Get("Location")
		if loc == "" {
			return &kindError{msg: fmt.Sprintf("Streamtape's get_video link answered %d with no Location: the token was refused", status), kind: ErrNoVideo}
		}
		u, err := req.URL.Parse(loc)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return &kindError{msg: fmt.Sprintf("Streamtape's get_video link sends to %q, not a link", clip(loc, 120)), kind: ErrNoVideo}
		}
		p.video = u.String()
		return nil
	case status == http.StatusNotFound || status == http.StatusGone:
		return &kindError{msg: fmt.Sprintf("Streamtape's get_video link is not there (%d)", status), kind: ErrNotFound}
	case status == http.StatusTooManyRequests || status >= 500:
		return &kindError{msg: fmt.Sprintf("Streamtape's get_video link answered %d %s", status, http.StatusText(status)), kind: ErrUnreachable}
	}
	return &kindError{msg: fmt.Sprintf("Streamtape's get_video link answered %d %s, not a redirect to the video: the token was refused", status, http.StatusText(status)), kind: ErrNoVideo}
}

// size asks the MP4's first byte for its size and type.
func (c *Client) size(ctx context.Context, p *player) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.video(ctx, p, 0, true)
	if err != nil {
		return 0, "", serverError(p.video, err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	var size int64
	switch res.StatusCode {
	case http.StatusPartialContent:
		if _, total, ok := contentRange(res.Header.Get("Content-Range")); ok && total >= 0 {
			size = total
		}
	case http.StatusOK:
		size = max(res.ContentLength, 0)
	default:
		return 0, "", fmt.Errorf("the video answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	return size, res.Header.Get("Content-Type"), nil
}

// video GETs the MP4 from byte from on (first: only that byte), with the
// player's page as Referer.
func (c *Client) video(ctx context.Context, p *player, from int64, first bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.video, nil)
	if err != nil {
		return nil, err
	}
	c.headers(req, "video/webm,video/ogg,video/*;q=0.9,application/ogg;q=0.7,audio/*;q=0.6,*/*;q=0.5", p.page.Scheme+"://"+p.page.Host+"/")
	switch {
	case first:
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from))
	case from > 0:
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	return c.http.Do(req)
}

// unreachableServer is a video server no connection could be opened to:
// ErrUnreachable, which a download does not try again before any byte
// came.
type unreachableServer struct{ *kindError }

// serverError is err of a request to the video server at raw: an
// unreachableServer when no connection opened (dial or proxy connect
// failed), else err with the host named.
func serverError(raw string, err error) error {
	host := raw
	if u, perr := url.Parse(raw); perr == nil {
		host = u.Hostname()
	}
	var op *net.OpError
	if errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect") {
		return &unreachableServer{&kindError{msg: fmt.Sprintf("Streamtape's video server %s could not be reached (%v): this network may block it (some ISPs block *.tapecontent.net); try a proxy or VPN, e.g. san_streamtape.WithHTTPClient with a Transport whose Proxy is set", host, op), kind: ErrUnreachable, err: err}}
	}
	return fmt.Errorf("Streamtape's video server %s did not answer: %w", host, err)
}

// contentRange reads "bytes <start>-<end>/<total>" or "bytes */<total>";
// total is -1 when "*".
func contentRange(s string) (start, total int64, ok bool) {
	s, found := strings.CutPrefix(strings.TrimSpace(s), "bytes ")
	if !found {
		return 0, 0, false
	}
	rng, tot, found := strings.Cut(s, "/")
	if !found {
		return 0, 0, false
	}
	total = -1
	if tot != "*" {
		n, err := strconv.ParseInt(tot, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total = n
	}
	if rng == "*" {
		return -1, total, true
	}
	a, _, found := strings.Cut(rng, "-")
	n, err := strconv.ParseInt(a, 10, 64)
	if !found || err != nil {
		return 0, 0, false
	}
	return n, total, true
}

// get GETs raw as a browser would, with accept and the referer (when
// given), and reads up to PageMax of a 200 answer. Another status is given
// back with no body; final is the link the answer came from, after
// redirects.
func (c *Client) get(ctx context.Context, raw, accept, referer string) (body []byte, status int, final *url.URL, err error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, nil, err
	}
	c.headers(req, accept, referer)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	defer res.Body.Close()
	final = req.URL
	if res.Request != nil {
		final = res.Request.URL
	}
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return nil, res.StatusCode, final, nil
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, PageMax+1))
	if err != nil {
		return nil, res.StatusCode, final, err
	}
	if len(body) > PageMax {
		return nil, res.StatusCode, final, fmt.Errorf("%s is over %d bytes, more than a page", raw, PageMax)
	}
	return body, res.StatusCode, final, nil
}

func (c *Client) headers(req *http.Request, accept, referer string) {
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,id;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
}

// pageMeta reads a page's og:image and the file's name (og:title, else
// twitter:title, else a <title> that is not just Streamtape's), entities
// decoded.
func pageMeta(body []byte) (image, title string) {
	meta := map[string]string{}
	for _, tag := range metaTag.FindAll(body, -1) {
		attrs := map[string]string{}
		for _, m := range tagAttr.FindAllSubmatch(tag, -1) {
			attrs[strings.ToLower(string(m[1]))] = string(m[2]) + string(m[3]) + string(m[4])
		}
		key := strings.ToLower(cmp.Or(attrs["property"], attrs["name"]))
		content := strings.TrimSpace(html.UnescapeString(attrs["content"]))
		if _, seen := meta[key]; key != "" && content != "" && !seen {
			meta[key] = content
		}
	}
	image = cmp.Or(meta["og:image"], meta["twitter:image"])
	title = cmp.Or(meta["og:title"], meta["twitter:title"])
	if m := titleTag.FindSubmatch(body); title == "" && m != nil {
		t := strings.TrimSpace(html.UnescapeString(string(m[1])))
		for _, suf := range []string{" at Streamtape.com", " - Streamtape.com", " | Streamtape.com"} {
			t = strings.TrimSuffix(t, suf)
		}
		if !strings.EqualFold(t, "Streamtape.com") && !strings.EqualFold(t, "Streamtape") {
			title = t
		}
	}
	return image, strings.Join(strings.Fields(title), " ")
}
