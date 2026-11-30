package san_mixdrop

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// HostFamilies are the names MixDrop's sites go by, each on many top-level
// domains (mixdrop.co, .to, .ag, .sx, .bz, .ch, .club, .top, .ps, .is;
// mixdrp.*, m1xdrop.*, mxdrop.click ...): a link's host is MixDrop's when
// its name before the top-level domain is one of these, with or without a
// www. or other subdomain. A page's redirects may end anywhere: where
// mixdrop.top sends a browser is MixDrop's by definition.
var HostFamilies = []string{"mixdrop", "mixdrp", "m1xdrop", "mxdrop"}

// codeRe is what MixDrop's video codes look like ("7kk6jnjvfd4dkzm").
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{6,32}$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a MixDrop video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, with or without a port) is one
// of MixDrop's sites: see HostFamilies.
func IsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	labels := strings.Split(h, ".")
	return len(labels) >= 2 && slices.Contains(HostFamilies, labels[len(labels)-2])
}

// EmbedURL is the player's link of a video: https://mixdrop.top/e/<code>.
func EmbedURL(code string) string { return Home + "/e/" + code }

// FileURL is the video's own page: https://mixdrop.top/f/<code>.
func FileURL(code string) string { return Home + "/f/" + code }

// ParseLink reads a video's code from link: its player's link /e/<code>
// or its page /f/<code> (with or without the file's name after it) on any
// of MixDrop's sites, the src of its <iframe> code, or its bare code.
// Another site's link is ErrNotMixDrop ("Link <link> is not a MixDrop
// video's link ..."); text that is no link ErrBadLink.
func ParseLink(link string) (code string, err error) {
	s := strings.TrimSpace(link)
	if codeRe.MatchString(s) {
		return s, nil
	}
	raw := s
	if strings.Contains(strings.ToLower(s), "<iframe") {
		m := iframeSrc.FindStringSubmatch(s)
		if m == nil {
			return "", &kindError{msg: "Link: the <iframe> code has no src link", kind: ErrBadLink}
		}
		raw = html.UnescapeString(strings.TrimSpace(m[1] + m[2] + m[3]))
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &kindError{msg: fmt.Sprintf("Link %q: give a MixDrop video's link (https://mixdrop.top/e/7kk6jnjvfd4dkzm), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if IsHost(u.Host) {
		if c := videoPath(u.Path); c != "" {
			return c, nil
		}
	}
	return "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotMixDrop)
}

// videoPath reads the code of a /e/<code> or /f/<code>[/<name>] path, ""
// for another path.
func videoPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "e" || parts[0] == "f") && codeRe.MatchString(parts[1]) && (parts[0] == "f" || len(parts) == 2) {
		return parts[1]
	}
	return ""
}
