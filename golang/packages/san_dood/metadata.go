package san_dood

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Metadata is what DoodStream says about a video.
type Metadata struct {
	// Code is the video's code; EmbedURL its player link on Home.
	Code, EmbedURL string
	// Host is the host the player page was served from, after redirects
	// (playmogo.com): /pass_md5/ is asked there and the video wants it as
	// its Referer.
	Host string
	// Title is the page's title without " - DoodStream"; ThumbnailURL its
	// og:image ("" when none).
	Title, ThumbnailURL string
	// VideoURL is the MP4's own link, made the way the player's makePlay
	// does. It holds a token that expires: read a new one (Metadata again)
	// for a later download. It answers only with Referer set (without it
	// DoodStream answers 302).
	VideoURL string
	// Referer is the Referer VideoURL wants: https://<Host>/.
	Referer string
	// Size is the MP4's size in bytes and ContentType its type
	// ("video/mp4"), from a request for its first byte.
	Size        int64
	ContentType string
}

var (
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTag  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagAttr  = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	// passMD5 is the player's call for the link's base:
	// $.get('/pass_md5/<a>-<b>-<c>-<unix>-<md5>/<token>', ...).
	passMD5 = regexp.MustCompile(`['"](/pass_md5/[A-Za-z0-9._~-]+/([A-Za-z0-9]+))['"]`)
	// playToken is makePlay's token: return a + "?token=<token>&expiry=" + Date.now().
	playToken = regexp.MustCompile(`\?token=([A-Za-z0-9]+)&expiry=`)
	// notFoundTitle is the title of DoodStream's page for a video it does
	// not have: "Video not found | DoodStream". A page that has the video
	// carries a hidden "Not Found" block too, so only the title counts.
	notFoundTitle = regexp.MustCompile(`(?i)^\s*(video|file)\s+(not\s+found|was\s+deleted)`)
)

// player is what the /e/ page said: the page after redirects and its
// parts.
type player struct {
	page              *url.URL
	title, image      string
	passPath, token   string
	videoURL, referer string
	size              int64
	contentType       string
	sizeKnown         bool
}

// Metadata reads the video link names (its link, <iframe> code or code;
// see ParseLink): its player page, /pass_md5/ for the MP4's link, and the
// MP4's first byte for its size and type. A video DoodStream does not
// have is ErrNotFound; a page that did not load ErrUnreachable; one
// without the video's link ErrNoVideo.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, origin, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code, origin)
	if err != nil {
		return nil, err
	}
	if err := c.probe(ctx, p); err != nil {
		return nil, err
	}
	return &Metadata{
		Code: code, EmbedURL: EmbedURL(code), Host: p.page.Host,
		Title: p.title, ThumbnailURL: p.image,
		VideoURL: p.videoURL, Referer: p.referer,
		Size: p.size, ContentType: p.contentType,
	}, nil
}

// player reads the video's /e/ page on origin's host (Home's for a bare
// code, and Home's again when origin's does not answer), then its
// /pass_md5/ there, and makes the MP4's link.
func (c *Client) player(ctx context.Context, code, origin string) (*player, error) {
	origins := []string{cmp.Or(origin, Home)}
	if origins[0] != Home {
		origins = append(origins, Home)
	}
	var said []string
	for _, o := range origins {
		p, err := c.page(ctx, o+"/e/"+code)
		if errors.Is(err, ErrUnreachable) {
			said = append(said, err.Error())
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := c.pass(ctx, p); err != nil {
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
		return nil, &kindError{msg: fmt.Sprintf("DoodStream's page %s did not load: %v", raw, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("DoodStream has no video %s (%d)", raw, status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("DoodStream's page %s answered %d %s", raw, status, http.StatusText(status)), kind: ErrUnreachable}
	}
	p := &player{page: final}
	p.image, p.title = pageMeta(body)
	if m := passMD5.FindSubmatch(body); m != nil {
		p.passPath, p.token = string(m[1]), string(m[2])
	}
	if m := playToken.FindSubmatch(body); m != nil {
		p.token = string(m[1])
	}
	if p.passPath == "" {
		if notFoundTitle.MatchString(p.title) {
			return nil, &kindError{msg: fmt.Sprintf("DoodStream has no video %s: its page says %q", raw, p.title), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("DoodStream's page %s has no /pass_md5/ call", final.Redacted()), kind: ErrNoVideo}
	}
	p.title = cleanTitle(p.title)
	if p.image != "" {
		if u, err := final.Parse(p.image); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			p.image = u.String()
		} else {
			p.image = ""
		}
	}
	return p, nil
}

// pass asks the page's /pass_md5/ for the MP4 link's base, with the page
// as Referer, and makes the link as makePlay does: base, ten random
// letters and digits, "?token=<token>&expiry=<now in ms>".
func (c *Client) pass(ctx context.Context, p *player) error {
	raw := p.page.Scheme + "://" + p.page.Host + p.passPath
	body, status, _, err := c.get(ctx, raw, "*/*", p.page.String())
	switch {
	case err != nil:
		return &kindError{msg: fmt.Sprintf("DoodStream's %s did not load: %v", p.passPath, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return &kindError{msg: fmt.Sprintf("DoodStream's %s is not there (%d)", p.passPath, status), kind: ErrNotFound}
	case status != http.StatusOK:
		return &kindError{msg: fmt.Sprintf("DoodStream's %s answered %d %s", p.passPath, status, http.StatusText(status)), kind: ErrNoVideo}
	}
	base := strings.TrimSpace(string(body))
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return &kindError{msg: fmt.Sprintf("DoodStream's %s answered %q, not a link", p.passPath, clip(base, 80)), kind: ErrNoVideo}
	}
	p.videoURL = base + randomChars(10) + "?token=" + url.QueryEscape(p.token) + "&expiry=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	p.referer = p.page.Scheme + "://" + p.page.Host + "/"
	return nil
}

// probe asks the MP4's first byte for its size and type.
func (c *Client) probe(ctx context.Context, p *player) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.video(ctx, p, 0, true)
	if err != nil {
		return &kindError{msg: fmt.Sprintf("DoodStream's video did not answer: %v", err), kind: ErrUnreachable, err: err}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusPartialContent:
		_, total, ok := contentRange(res.Header.Get("Content-Range"))
		p.size, p.sizeKnown = total, ok && total >= 0
	case http.StatusOK:
		p.size, p.sizeKnown = res.ContentLength, res.ContentLength >= 0
	case http.StatusNotFound, http.StatusGone:
		return &kindError{msg: fmt.Sprintf("DoodStream's video link is not there (%d)", res.StatusCode), kind: ErrNotFound}
	default:
		return &kindError{msg: fmt.Sprintf("DoodStream's video link answered %d %s", res.StatusCode, http.StatusText(res.StatusCode)), kind: ErrNoVideo}
	}
	if !p.sizeKnown {
		p.size = 0
	}
	p.contentType = res.Header.Get("Content-Type")
	return nil
}

// video GETs the MP4 from byte from on (first: only that byte), with the
// Referer DoodStream wants. Redirects are not followed: without the right
// Referer DoodStream answers 302, given back as it is.
func (c *Client) video(ctx context.Context, p *player, from int64, first bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.videoURL, nil)
	if err != nil {
		return nil, err
	}
	c.headers(req, "video/webm,video/ogg,video/*;q=0.9,application/ogg;q=0.7,audio/*;q=0.6,*/*;q=0.5", p.referer)
	switch {
	case first:
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from))
	case from > 0:
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return hc.Do(req)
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

// pageMeta reads a page's og:image and title (og:title, else <title>),
// entities decoded.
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
	title = meta["og:title"]
	if m := titleTag.FindSubmatch(body); title == "" && m != nil {
		title = html.UnescapeString(string(m[1]))
	}
	return image, strings.Join(strings.Fields(title), " ")
}

// cleanTitle takes DoodStream's " - DoodStream" (or " | DoodStream") off
// a title.
func cleanTitle(t string) string {
	for _, suf := range []string{" - DoodStream", " | DoodStream", "- DoodStream", "| DoodStream"} {
		if len(t) >= len(suf) && strings.EqualFold(t[len(t)-len(suf):], suf) {
			return strings.TrimSpace(t[:len(t)-len(suf)])
		}
	}
	return strings.TrimSpace(t)
}

const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// randomChars is makePlay's n random letters and digits.
func randomChars(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
