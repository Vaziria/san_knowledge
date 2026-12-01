package san_vidhide

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// parsePlayer reads a player page that answered 200: its packed script's
// links and setup (or the page's own script when it is not packed), its
// description, poster and file id.
func parsePlayer(code string, final *url.URL, body []byte) (*player, error) {
	var pl Player
	if HasPacked(body) {
		script, err := Unpack(body)
		if err != nil {
			return nil, &kindError{msg: fmt.Sprintf("VidHide's player page %s: %v", final.Redacted(), err), kind: ErrNoVideo}
		}
		pl = PlayerScript(script)
	}
	if len(pl.Links) == 0 && pl.File == "" {
		// A page that sets the player up without packing it.
		pl = PlayerScript(string(body))
	}
	abs := func(raw string) string {
		if raw == "" {
			return ""
		}
		u, err := final.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return ""
		}
		return u.String()
	}
	p := &player{page: final}
	add := func(name, raw string) {
		u := abs(raw)
		if u == "" || slices.ContainsFunc(p.sources, func(s Source) bool { return s.URL == u }) {
			return
		}
		p.sources = append(p.sources, Source{Name: name, URL: u})
	}
	for _, name := range sourceOrder {
		add(name, pl.Links[name])
	}
	var rest []string
	for name := range pl.Links {
		if !slices.Contains(sourceOrder, name) {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	for _, name := range rest {
		add(name, pl.Links[name])
	}
	add("file", pl.File)
	if len(p.sources) == 0 {
		if said := notFoundRe.Find(body); said != nil {
			return nil, &kindError{msg: fmt.Sprintf("VidHide has no video %s: %s says %q", code, final.Redacted(), strings.TrimSpace(html.UnescapeString(string(said)))), kind: ErrNotFound}
		}
		return nil, &kindError{msg: fmt.Sprintf("VidHide's player page %s has no player script naming the stream (var links={...} or sources:[{file:...}])", final.Redacted()), kind: ErrNoVideo}
	}
	if m := descriptionRe.FindSubmatch(body); m != nil {
		p.description = strings.Join(strings.Fields(html.UnescapeString(string(m[1])+string(m[2]))), " ")
	}
	p.thumb = abs(pl.Image)
	if p.thumb == "" {
		if m := posterRe.FindSubmatch(body); m != nil {
			p.thumb = abs(html.UnescapeString(string(m[1])))
		}
	}
	if m := fileIDRe.FindSubmatch(body); m != nil {
		p.fileID = string(m[1])
	} else {
		for _, s := range p.sources {
			if u, err := url.Parse(s.URL); err == nil && u.Query().Get("f") != "" {
				p.fileID = u.Query().Get("f")
				break
			}
		}
	}
	if d, err := strconv.ParseFloat(pl.Duration, 64); err == nil && d > 0 {
		p.duration = d
	}
	return p, nil
}

// filePage is what the file page said.
type filePage struct {
	title, sizeText string
	size            int64
}

// filePage reads site's /f/<code>: its title (without "Watch ") and the
// size of its biggest download option.
func (c *Client) filePage(ctx context.Context, site, code string) (filePage, error) {
	link := fileURL(site, code)
	body, status, final, err := c.page(ctx, link, htmlAccept, "")
	switch {
	case err != nil:
		return filePage{}, err
	case status != http.StatusOK:
		return filePage{}, fmt.Errorf("%s answered %d %s", final.Redacted(), status, http.StatusText(status))
	}
	fp := filePage{title: PageTitle(body)}
	for _, m := range sizeRe.FindAllSubmatch(body, -1) {
		if n := sizeBytes(string(m[1]), string(m[2])); n > fp.size {
			fp.size, fp.sizeText = n, string(m[1])+" "+strings.ToUpper(string(m[2]))
		}
	}
	if fp.title == "" {
		if notFoundRe.Match(body) {
			return fp, fmt.Errorf("%s says the file is not there", final.Redacted())
		}
		return fp, fmt.Errorf("%s has no title", final.Redacted())
	}
	return fp, nil
}

// sizeBytes is "355.3", "MB" in bytes, 1 KB being 1024 bytes.
func sizeBytes(num, unit string) int64 {
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f < 0 {
		return 0
	}
	shift := strings.Index("BKMGT", strings.ToUpper(unit[:1]))
	if shift < 0 {
		return 0
	}
	return int64(f * float64(int64(1)<<(10*shift)))
}

// PageTitle reads a VidHide file page's title: its <title> without the
// "Watch " in front (entities decoded, spaces folded). "" when there is
// none, or it is a page's own name ("Embed", "VidHide", "File Not Found").
func PageTitle(body []byte) string {
	m := titleTag.FindSubmatch(body)
	if m == nil {
		return ""
	}
	t := strings.Join(strings.Fields(html.UnescapeString(stripTags(string(m[1])))), " ")
	if len(t) > 6 && strings.EqualFold(t[:6], "watch ") {
		t = strings.TrimSpace(t[6:])
	}
	switch strings.ToLower(t) {
	case "", "embed", "vidhide", "file not found", "no such file", "loading...", "loading":
		return ""
	}
	return t
}

// page GETs a page as a browser would and reads up to PageMax of it,
// waiting at most DefaultTimeout; the status and the link it came from
// (after redirects) come back with it.
func (c *Client) page(parent context.Context, link, accept, referer string) (body []byte, status int, final *url.URL, err error) {
	ctx, cancel := context.WithTimeout(parent, DefaultTimeout)
	defer cancel()
	res, err := c.get(ctx, link, accept, "", referer)
	if err != nil {
		if parent.Err() == nil && ctx.Err() != nil {
			return nil, 0, nil, fmt.Errorf("no answer in %s: %w", DefaultTimeout, bare(err))
		}
		return nil, 0, nil, bare(err)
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

// get sends a browser's GET, with rng as its Range when given. A request
// the player's page makes (a playlist, key or segment) has referer, the
// page, as its Referer and the page's scheme://host as its Origin, as
// hls.js's requests do.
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
		if u, err := url.Parse(referer); err == nil && u.Host != "" {
			req.Header.Set("Origin", u.Scheme+"://"+u.Host)
		}
	}
	if rng != "" {
		req.Header.Set("Range", rng)
		// The bytes as stored, so Range offsets are the segment's.
		req.Header.Set("Accept-Encoding", "identity")
	}
	return c.http.Do(req)
}

// bare is a request's error without the *url.Error around it, whose text
// repeats the link with its token: the callers name the link themselves,
// without its query.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

// redact is a link without its query (the token).
func redact(link string) string {
	if u, err := url.Parse(link); err == nil {
		u.RawQuery, u.Fragment = "", ""
		return u.Redacted()
	}
	return link
}
