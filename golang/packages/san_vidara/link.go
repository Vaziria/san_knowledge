package san_vidara

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// codeRe is what Vidara's video codes look like ("8SdwOuKAAk92t"), as San
// Remote's vidara.Code reads them.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{6,24}$`)

var (
	iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	metaTag   = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagAttr   = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	titleTag  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	// mirrorVar is the player's link in the /e/ page's script, where a
	// browser is sent when it can reach it: var MIRROR = 'https://<host>/e/<code>'.
	mirrorVar = regexp.MustCompile(`\bMIRROR(?:_ORIGIN)?\s*=\s*['"]([^'"]+)['"]`)
)

// IsCode says whether s looks like a Vidara video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// EmbedURL is the player's link of a video: https://vidara.to/e/<code>.
func EmbedURL(code string) string { return EmbedPrefix + code }

// ParseLink reads a video from link: its link on any of Vidara's domains
// (/v/<code>, /e/<code>, /d/<code>), the src of its <iframe> code, or its
// bare code. page is the link's own page to read first, without its query
// ("" for a bare code). Another site's link is ErrNotVidara ("Link <link>
// is not a Vidara video's link ..."); text that is no link ErrBadLink.
func ParseLink(link string) (code, page string, err error) {
	s := strings.TrimSpace(link)
	if codeRe.MatchString(s) {
		return s, "", nil
	}
	raw := s
	if strings.Contains(strings.ToLower(s), "<iframe") {
		m := iframeSrc.FindStringSubmatch(s)
		if m == nil {
			return "", "", &kindError{"Link: the <iframe> code has no src link", ErrBadLink}
		}
		raw = html.UnescapeString(strings.TrimSpace(m[1] + m[2] + m[3]))
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", &kindError{fmt.Sprintf("Link %q: give a Vidara video's link (https://vidara.to/v/8SdwOuKAAk92t), its <iframe> code or its code", s), ErrBadLink}
	}
	if typ, c := videoPath(u); c != "" {
		return c, (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/" + typ + "/" + c}).String(), nil
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotVidara)
}

// videoPath reads a video's /v/, /e/ or /d/ link: the kind of page (v, e
// or d) and the code, "" for another link.
func videoPath(u *url.URL) (typ, code string) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 2 && (parts[0] == "v" || parts[0] == "e" || parts[0] == "d") && codeRe.MatchString(parts[1]) {
		return parts[0], parts[1]
	}
	return "", ""
}

// pageInfo is what the video's pages said: the thumbnail (og:image, ""
// when none had one) and the page that named it, the title, the player
// hosts to ask for the stream (vidara.to's last), gone when no page has
// the video (404), and why, what each page lacked.
type pageInfo struct {
	image, page, title, why string
	players                 []string
	gone                    bool
}

// pages reads the video's page, the link's own first, then Vidara's main
// site's /v/<code>, until one gives both a thumbnail and the player's host.
// The error (ErrUnreachable) is when no page answered at all (each failed
// to load, or answered another error than 404).
func (c *Client) pages(ctx context.Context, m *Metadata, code, page string) (pageInfo, error) {
	var pg pageInfo
	pages := []string{}
	if page != "" {
		pages = append(pages, page)
	}
	if home := Home + "/v/" + code; page != home {
		pages = append(pages, home)
	}
	var said, players []string
	answered, found := false, false
	for i, p := range pages {
		body, status, final, err := c.get(ctx, p, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "", PageMax)
		switch {
		case errors.Is(err, ErrTooLarge):
			said = append(said, p+" is over 2 MB, more than a video's page")
			continue
		case err != nil:
			said = append(said, err.Error())
			continue
		case status == http.StatusNotFound || status == http.StatusGone:
			answered = true
			said = append(said, fmt.Sprintf("%s is not there (%d)", p, status))
			continue
		case status != http.StatusOK:
			said = append(said, fmt.Sprintf("%s answered %d %s", p, status, http.StatusText(status)))
			continue
		}
		answered, found = true, true
		image, title := PageMeta(body)
		if strings.HasPrefix(final.Path, "/v/") {
			title = strings.TrimPrefix(title, "Watch ") // the /v/ page's <title> is "Watch <title>"
		}
		pg.title = cmp.Or(pg.title, title)
		players = append(players, PagePlayers(body, final, code)...)
		if image != "" && pg.image == "" {
			if u, err := final.Parse(image); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				said = append(said, fmt.Sprintf("%s names a thumbnail %q that is not an http link", p, image))
			} else {
				pg.image, pg.page = u.String(), final.String()
				if i > 0 {
					m.Notes = append(m.Notes, fmt.Sprintf("read %s instead: %s", p, strings.Join(said, "; ")))
				}
			}
		} else if pg.image == "" {
			said = append(said, p+" has no og:image")
		}
		if pg.image != "" && slices.ContainsFunc(players, func(s string) bool { return !homeHost(s) }) {
			break
		}
	}
	if !answered {
		return pg, &kindError{fmt.Sprintf("Vidara's page of %s did not load: %s", code, strings.Join(said, "; ")), ErrUnreachable}
	}
	pg.gone = !found
	if pg.image == "" {
		pg.why = strings.Join(said, "; ")
	}
	// The player's hosts, vidara.to's last as its token is its proxy's.
	var away []string
	for _, p := range players {
		if !homeHost(p) && !slices.Contains(away, p) {
			away = append(away, p)
		}
	}
	pg.players = append(away, Home)
	return pg, nil
}

// homeHost says whether a player's origin is Vidara's main site.
func homeHost(origin string) bool { return origin == Home || origin == "http://vidara.to" }

// PagePlayers are the hosts (https://<host>) of the video's player that a
// page at page names: the /v/ page's <iframe> of /e/<code>, the /e/ page's
// MIRROR, and the page's own host when it is the player itself (its script
// asks /api/stream).
func PagePlayers(body []byte, page *url.URL, code string) []string {
	var out []string
	add := func(raw string, needCode bool) {
		raw = html.UnescapeString(strings.TrimSpace(raw))
		if strings.HasPrefix(raw, "//") {
			raw = page.Scheme + ":" + raw
		}
		u, err := page.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return
		}
		if typ, c := videoPath(u); needCode && (typ != "e" || c != code) {
			return
		}
		if o := u.Scheme + "://" + u.Host; !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	for _, m := range iframeSrc.FindAllSubmatch(body, -1) {
		add(string(m[1])+string(m[2])+string(m[3]), true)
	}
	for _, m := range mirrorVar.FindAllSubmatch(body, -1) {
		add(string(m[1]), false)
	}
	if bytes.Contains(body, []byte("/api/stream")) {
		add("/", false)
	}
	return out
}

// PageMeta reads a page's thumbnail (og:image, else Twitter's) and title
// (og:title, else Twitter's, else <title>), entities decoded.
func PageMeta(body []byte) (image, title string) {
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
	image = cmp.Or(meta["og:image"], meta["og:image:secure_url"], meta["og:image:url"], meta["twitter:image"], meta["twitter:image:src"])
	title = cmp.Or(meta["og:title"], meta["twitter:title"])
	if title == "" {
		if m := titleTag.FindSubmatch(body); m != nil {
			title = html.UnescapeString(string(m[1]))
		}
	}
	return image, strings.Join(strings.Fields(title), " ")
}
