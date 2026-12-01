package san_vidhide

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Hosts are VidHide's sites, whole: its own domains (vidhide.com,
// vidhidepro.com, vidhidevip.com, vidhideplus.com), the earnvids.com
// player domain and the white-label vstream.id (the user's test video's).
// A host whose name before the top-level domain starts with "vidhide"
// (vidhide<something>.<tld>, VidHide's pattern for new domains) is
// VidHide's too. A www. or other subdomain is taken off first.
var Hosts = []string{"vstream.id", "vidhide.com", "vidhidepro.com", "vidhidevip.com", "vidhideplus.com", "earnvids.com"}

// hostPrefix is how the names of VidHide's own domains start.
const hostPrefix = "vidhide"

// codeRe is what VidHide's video codes look like ("dwaulnr37425": 12
// lower-case letters and digits; 8 to 16 are taken).
var codeRe = regexp.MustCompile(`^[a-z0-9]{8,16}$`)

// pagePaths are the paths a video's code follows: the player (/embed/,
// /e/, /v/), the file page (/f/, /file/) and the download pages (/d/,
// /download/).
var pagePaths = []string{"embed", "e", "v", "f", "file", "d", "download"}

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a VidHide video code: 8 to 16
// lower-case letters and digits.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, with or without a port) is one
// of VidHide's sites: see Hosts.
func IsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		h = strings.TrimSuffix(h[:i], ".")
	}
	labels := strings.Split(h, ".")
	for i := 0; i+1 < len(labels); i++ {
		if slices.Contains(Hosts, strings.Join(labels[i:], ".")) {
			return true
		}
	}
	return len(labels) >= 2 && strings.HasPrefix(labels[len(labels)-2], hostPrefix) && labels[len(labels)-1] != ""
}

// EmbedURL is the player's link of a video on Home:
// https://vstream.id/embed/<code>.
func EmbedURL(code string) string { return embedURL(Home, code) }

// FileURL is the video's file page on Home: https://vstream.id/f/<code>.
func FileURL(code string) string { return fileURL(Home, code) }

func embedURL(site, code string) string { return site + "/embed/" + url.PathEscape(code) }
func fileURL(site, code string) string  { return site + "/f/" + url.PathEscape(code) }

// ParseLink reads a video's code from link: its player's link
// (/embed/<code>, /e/<code>, /v/<code>), its file page (/f/<code>,
// /file/<code>) or its download page (/d/<code>, /download/<code>, where
// a quality suffix _h, _n, _l, _o or _x is taken off), with or without a
// file name after it, on any of VidHide's hosts; the src of its <iframe>
// code; or its bare code. Another site's link is ErrNotVidHide ("Link
// <link> is not a VidHide video's link ..."); text that is no link
// ErrBadLink.
func ParseLink(link string) (code string, err error) {
	code, _, err = parseLink(link)
	return code, err
}

// parseLink is ParseLink, also giving the site the video is read through:
// https://<the link's host>, or Home for a bare code.
func parseLink(link string) (code, site string, err error) {
	s := strings.TrimSpace(link)
	if codeRe.MatchString(s) {
		return s, Home, nil
	}
	raw := s
	if strings.Contains(strings.ToLower(s), "<iframe") {
		m := iframeSrc.FindStringSubmatch(s)
		if m == nil {
			return "", "", &kindError{msg: "Link: the <iframe> code has no src link", kind: ErrBadLink}
		}
		raw = html.UnescapeString(strings.TrimSpace(m[1] + m[2] + m[3]))
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", &kindError{msg: fmt.Sprintf("Link %q: give a VidHide video's link (https://vstream.id/embed/dwaulnr37425), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if IsHost(u.Host) {
		if c := videoPath(u.Path); c != "" {
			return c, "https://" + strings.ToLower(strings.TrimSuffix(u.Host, ".")), nil
		}
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotVidHide)
}

// videoPath reads the code of a /<page>/<code>[/<name>] path (see
// pagePaths); the code may end in .html, and on a download page in a
// quality suffix (_h, _n, _l, _o, _x). "" for another path.
func videoPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || !slices.Contains(pagePaths, strings.ToLower(parts[0])) {
		return ""
	}
	c := strings.TrimSuffix(strings.TrimSuffix(parts[1], ".html"), ".htm")
	if p := strings.ToLower(parts[0]); p == "d" || p == "download" {
		for _, q := range []string{"_h", "_n", "_l", "_o", "_x"} {
			if b, ok := strings.CutSuffix(c, q); ok && codeRe.MatchString(b) {
				c = b
				break
			}
		}
	}
	if !codeRe.MatchString(c) {
		return ""
	}
	return c
}
