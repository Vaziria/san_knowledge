package san_lulustream

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// HostFamilies are the names LuluStream's sites go by, on any top-level
// domain (lulustream.com, .live; luluvdo.com; lplaygo.com ...): a link's
// host is LuluStream's when its name before the top-level domain is one of
// these, with or without a www. or other subdomain.
var HostFamilies = []string{"lulustream", "luluvdo", "luluvid", "lplaygo"}

// Hosts are LuluStream's other hosts, whole: its short link's.
var Hosts = []string{"lulu.st"}

// codeRe is what LuluStream's video codes look like ("z7luhgdsweq7").
var codeRe = regexp.MustCompile(`^[a-z0-9]{12}$`)

// pathCodeRe is a code in a link's path, where an upper-case letter means
// another page.
var pathCodeRe = regexp.MustCompile(`^([a-z0-9]{12})(?:\.html?)?$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a LuluStream video code: 12 lower-case
// letters and digits.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, with or without a port) is one
// of LuluStream's sites: see HostFamilies and Hosts.
func IsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	h = strings.TrimPrefix(h, "www.")
	if slices.Contains(Hosts, h) {
		return true
	}
	labels := strings.Split(h, ".")
	return len(labels) >= 2 && slices.Contains(HostFamilies, labels[len(labels)-2])
}

// EmbedURL is the player's link of a video: https://lulustream.com/e/<code>.
func EmbedURL(code string) string { return Home + "/e/" + code }

// FileURL is the video's own page: https://lulustream.com/<code>.
func FileURL(code string) string { return Home + "/" + code }

// ParseLink reads a video's code from link: its player's link /e/<code>,
// its download page /d/<code> or its page /<code> (with or without the
// file's name after it) on any of LuluStream's sites, the src of its
// <iframe> code, or its bare code. Another site's link is ErrNotLulustream
// ("Link <link> is not a LuluStream video's link ..."); text that is no
// link ErrBadLink.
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
		return "", &kindError{msg: fmt.Sprintf("Link %q: give a LuluStream video's link (https://lulustream.com/e/z7luhgdsweq7), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if IsHost(u.Host) {
		if c := videoPath(u.Path); c != "" {
			return c, nil
		}
	}
	return "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotLulustream)
}

// videoPath reads the code of a /e/<code>, /d/<code>[/<name>] or
// /<code>[/<name>] path ("/v/" is taken like "/d/"), "" for another path.
func videoPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "e" || parts[0] == "d" || parts[0] == "v") {
		if m := pathCodeRe.FindStringSubmatch(parts[1]); m != nil && (parts[0] != "e" || len(parts) == 2) {
			return m[1]
		}
		return ""
	}
	if len(parts) <= 2 {
		if m := pathCodeRe.FindStringSubmatch(parts[0]); m != nil {
			return m[1]
		}
	}
	return ""
}
