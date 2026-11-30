package san_mixdrop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Metadata is what Metadata found of a video; a zero number or "" is not
// known.
type Metadata struct {
	// Code is the video's code ("7kk6jnjvfd4dkzm"); EmbedURL and FileURL
	// its player's and its page's links on Home.
	Code, EmbedURL, FileURL string
	// Player is the player's page read, where Home sent it
	// (https://mxdrop.click/e/<code>).
	Player string
	// Title is the video's page's title without "MixDrop - Watch ", else
	// FileName.
	Title string
	// ThumbnailURL is the player's poster (MDCore.poster).
	ThumbnailURL string
	// VideoURL is the MP4's own link (MDCore.wurl), good until Expires
	// (its e= value, a few hours ahead): read a fresh one to download
	// later. Download reads its own.
	VideoURL string
	Expires  time.Time
	// FileName is MixDrop's name of the stored file (MDCore.vfile,
	// "<hash>.mp4").
	FileName string
	// Size (bytes) and ContentType are the MP4's, from a one-byte Range
	// request's answer.
	Size        int64
	ContentType string
	// Subtitles are the player's subtitle links (MDCore.remotesub), when it
	// has any.
	Subtitles []string
	// Notes say what could not be read (the page's title, the size), in
	// order: the rest of the result is still good.
	Notes []string
}

// Metadata reads a video's details over plain HTTP, the way MixDrop's
// player does:
//
//  1. Home's /e/<code>, which redirects to the mirror of the day: its
//     packed script (Unpack) sets MDCore.wurl (the MP4's link), poster,
//     vfile and remotesub;
//  2. that mirror's /f/<code>: the title (og:title, "MixDrop - Watch
//     <title>");
//  3. a Range: bytes=0-0 request for the MP4: its size (Content-Range) and
//     type.
//
// A video MixDrop does not have is ErrNotFound; a page that does not load
// ErrUnreachable; a player page without the video's link ErrNoVideo. A
// failure in steps 2 and 3 is a Note, not an error.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, err := ParseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Code: code, EmbedURL: EmbedURL(code), FileURL: FileURL(code), Player: p.page.String(),
		ThumbnailURL: p.poster, VideoURL: p.video, Expires: p.expires, FileName: p.vars["vfile"], Subtitles: p.subtitles}
	title, err := c.title(ctx, p.page, code)
	if err != nil {
		m.Notes = append(m.Notes, "no title: "+err.Error())
	}
	m.Title = cmp.Or(title, m.FileName)
	size, typ, err := c.size(ctx, p.video)
	if err != nil {
		m.Notes = append(m.Notes, "no size: "+err.Error())
	}
	m.Size, m.ContentType = size, typ
	return m, nil
}

// player is what the player's page said.
type player struct {
	// page is the /e/ page after redirects.
	page          *url.URL
	vars          map[string]string
	video, poster string
	expires       time.Time
	subtitles     []string
}

// notFoundRe is how MixDrop's pages say a video is not there ("WE ARE
// SORRY", "We can't find the file you are looking for", "File not
// found", deleted or removed).
var notFoundRe = regexp.MustCompile(`(?i)we are sorry|can(?:'|&#0?39;|&apos;|’|no)t find the (?:file|video)|file (?:was |has been )?(?:not found|deleted|removed)|(?:was|has been) (?:deleted|removed)`)

// player reads Home's /e/<code> for the video's link.
func (c *Client) player(ctx context.Context, code string) (*player, error) {
	link := EmbedURL(code)
	body, status, final, err := c.page(ctx, link)
	switch {
	case err != nil:
		return nil, &kindError{msg: fmt.Sprintf("MixDrop's player page %s did not load: %v", link, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("MixDrop has no video %s: %s is not there (%d)", code, final, status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("MixDrop's player page %s answered %d %s", final, status, http.StatusText(status)), kind: ErrUnreachable}
	}
	if !HasPacked(body) {
		if said := notFoundRe.Find(body); said != nil {
			return nil, &kindError{msg: fmt.Sprintf("MixDrop has no video %s: %s says %q", code, final, html.UnescapeString(string(said))), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("MixDrop's player page %s has no packed script with the video's link", final), kind: ErrNoVideo}
	}
	script, err := Unpack(body)
	if err != nil {
		return nil, &kindError{msg: fmt.Sprintf("MixDrop's player page %s: %v", final, err), kind: ErrNoVideo}
	}
	p := &player{page: final, vars: PlayerVars(script)}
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
	if p.video = abs(p.vars["wurl"]); p.video == "" {
		return nil, &kindError{msg: fmt.Sprintf("MixDrop's player page %s sets no video link (MDCore.wurl)", final), kind: ErrNoVideo}
	}
	p.poster = abs(p.vars["poster"])
	if u, _ := url.Parse(p.video); u != nil {
		if e, err := strconv.ParseInt(u.Query().Get("e"), 10, 64); err == nil && e > 0 {
			p.expires = time.Unix(e, 0)
		}
	}
	for _, s := range strings.Split(p.vars["remotesub"], ",") {
		if s = abs(strings.TrimSpace(s)); s != "" {
			p.subtitles = append(p.subtitles, s)
		}
	}
	return p, nil
}

var (
	metaTag  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagAttr  = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// title reads the video's title from its /f/ page on the player page's
// own mirror.
func (c *Client) title(ctx context.Context, player *url.URL, code string) (string, error) {
	link := (&url.URL{Scheme: player.Scheme, Host: player.Host, Path: "/f/" + code}).String()
	body, status, _, err := c.page(ctx, link)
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
		return "", fmt.Errorf("%s says the file is not there", link)
	}
	return "", fmt.Errorf("%s has no title", link)
}

// PageTitle reads a MixDrop page's title: og:title, else <title>, without
// "MixDrop - Watch " (or "MixDrop - "), entities decoded; "" for MixDrop's
// own name alone.
func PageTitle(body []byte) string {
	title := ""
	for _, tag := range metaTag.FindAll(body, -1) {
		attrs := map[string]string{}
		for _, m := range tagAttr.FindAllSubmatch(tag, -1) {
			attrs[strings.ToLower(string(m[1]))] = string(m[2]) + string(m[3]) + string(m[4])
		}
		if strings.EqualFold(cmp.Or(attrs["property"], attrs["name"]), "og:title") {
			title = html.UnescapeString(attrs["content"])
			break
		}
	}
	if strings.TrimSpace(title) == "" {
		if m := titleTag.FindSubmatch(body); m != nil {
			title = html.UnescapeString(string(m[1]))
		}
	}
	title = strings.Join(strings.Fields(title), " ")
	for _, prefix := range []string{"MixDrop - Watch ", "MixDrop - "} {
		if len(title) >= len(prefix) && strings.EqualFold(title[:len(prefix)], prefix) {
			title = strings.TrimSpace(title[len(prefix):])
			break
		}
	}
	if strings.EqualFold(title, "MixDrop") {
		return ""
	}
	return title
}

// size asks the video for one byte: its whole size and type.
func (c *Client) size(ctx context.Context, video string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.get(ctx, video, videoAccept, "bytes=0-0")
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	typ := res.Header.Get("Content-Type")
	switch res.StatusCode {
	case http.StatusPartialContent:
		if _, _, total, ok := parseContentRange(res.Header.Get("Content-Range")); ok && total >= 0 {
			return total, typ, nil
		}
		return 0, "", fmt.Errorf("the video answered 206 with Content-Range %q", res.Header.Get("Content-Range"))
	case http.StatusOK:
		if res.ContentLength >= 0 {
			return res.ContentLength, typ, nil
		}
		return 0, "", errors.New("the video answered 200 without a Content-Length")
	}
	return 0, "", fmt.Errorf("the video answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))
}

// parseContentRange reads "bytes <start>-<end>/<total>" or "bytes
// */<total>" (start and end -1); total is -1 for "*".
func parseContentRange(s string) (start, end, total int64, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(s), "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rng, tot, found := strings.Cut(strings.TrimSpace(rest), "/")
	if !found {
		return 0, 0, 0, false
	}
	total = -1
	if tot != "*" {
		var err error
		if total, err = strconv.ParseInt(tot, 10, 64); err != nil || total < 0 {
			return 0, 0, 0, false
		}
	}
	if rng == "*" {
		return -1, -1, total, true
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, 0, false
	}
	var err1, err2 error
	start, err1 = strconv.ParseInt(a, 10, 64)
	end, err2 = strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil || start < 0 || end < start || (total >= 0 && end >= total) {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

// page GETs a page as a browser would and reads up to PageMax of it; the
// status and the link it came from (after redirects) come back with it.
func (c *Client) page(ctx context.Context, link string) (body []byte, status int, final *url.URL, err error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	res, err := c.get(ctx, link, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "")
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

// get sends a browser's GET, with rng as its Range when given.
func (c *Client) get(ctx context.Context, link, accept, rng string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,id;q=0.8")
	if accept == videoAccept {
		// The bytes as stored, so sizes and Range offsets are the file's.
		req.Header.Set("Accept-Encoding", "identity")
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	return c.http.Do(req)
}
