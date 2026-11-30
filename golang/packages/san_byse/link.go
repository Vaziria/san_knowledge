package san_byse

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Hosts are Byse's sites, whole: the player's domains (bysekoze.com, the
// one the user's test video is on, and bysejikuar.com), Byse's own site
// byse.sx (its API answers 403 "access blocked on this domain"), the
// Filemoon domains Byse took over (filemoon.sx, filemoon.to: their /e/
// pages are Byse's player, while filemoon.org is another platform, see
// san_filemoon) and the white-label ystream.id. A host whose name before
// the top-level domain starts with "byse" (byse<something>.<tld>, Byse's
// pattern for new player domains) is Byse's too. A www. or other
// subdomain is taken off first.
var Hosts = []string{"bysekoze.com", "bysejikuar.com", "byse.sx", "filemoon.sx", "filemoon.to", "ystream.id"}

// hostPrefix is how the names of Byse's player domains start.
const hostPrefix = "byse"

// codeRe is what Byse's video codes look like ("pi7r7r29w7e2").
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a Byse video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, with or without a port) is one
// of Byse's sites: see Hosts.
func IsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	labels := strings.Split(h, ".")
	for i := 0; i+1 < len(labels); i++ {
		if slices.Contains(Hosts, strings.Join(labels[i:], ".")) {
			return true
		}
	}
	return len(labels) >= 2 && strings.HasPrefix(labels[len(labels)-2], hostPrefix) && labels[len(labels)-1] != ""
}

// EmbedURL is the player's link of a video: https://bysekoze.com/e/<code>.
func EmbedURL(code string) string { return Home + "/e/" + code }

// ParseLink reads a video's code from link: its player's link /e/<code>
// (with or without the title after it, /e/<code>/<title>), its download
// page /dwn/<code>/<title>, /d/<code> (and /download/<code>, /v/<code>)
// on any of Byse's hosts, the src of its <iframe> code, or its bare code.
// Another site's link is ErrNotByse ("Link <link> is not a Byse video's
// link ..."); text that is no link ErrBadLink.
func ParseLink(link string) (code string, err error) {
	code, _, err = parseLink(link)
	return code, err
}

// parseLink is ParseLink, also giving the link's own site
// (https://<host>) for a link on another host than Home's, "" otherwise:
// its API is asked when Home's does not answer.
func parseLink(link string) (code, origin string, err error) {
	s := strings.TrimSpace(link)
	if codeRe.MatchString(s) {
		return s, "", nil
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
		return "", "", &kindError{msg: fmt.Sprintf("Link %q: give a Byse video's link (https://bysekoze.com/e/pi7r7r29w7e2), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if IsHost(u.Host) {
		if c := videoPath(u.Path); c != "" {
			home, _ := url.Parse(Home)
			if strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), home.Hostname()) {
				return c, "", nil
			}
			return c, "https://" + u.Host, nil
		}
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotByse)
}

// videoPath reads the code of a /e/<code>[/<title>],
// /dwn/<code>[/<title>] or /d/<code>[/<title>] path ("/v/" and
// "/download/" are taken like "/d/"), "" for another path.
func videoPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && len(parts) <= 3 && slices.Contains([]string{"e", "d", "dwn", "v", "download"}, parts[0]) && codeRe.MatchString(parts[1]) {
		return parts[1]
	}
	return ""
}
