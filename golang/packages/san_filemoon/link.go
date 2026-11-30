package san_filemoon

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// HostFamilies are the names Filemoon's sites go by, each on many top-level
// domains (filemoon.org, .sx, .to, .in, .nl, .wf, .art, .link, .eu ...): a
// link's host is Filemoon's when its name before the top-level domain is
// one of these, with or without a www. or other subdomain.
var HostFamilies = []string{"filemoon"}

// Hosts are Filemoon's other hosts, whole: its older embeds' mirrors.
var Hosts = []string{"kerapoxy.cc"}

// codeRe is what Filemoon's video codes look like ("b5OzdoZW3B8L").
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)

// langRe is the language of a /<lang>/<code>/embed link ("en").
var langRe = regexp.MustCompile(`^[a-z]{2}(?:-[A-Za-z]{2})?$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a Filemoon video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, with or without a port) is one
// of Filemoon's sites: see HostFamilies and Hosts.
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

// EmbedURL is the player's link of a video:
// https://filemoon.org/<code>/embed.
func EmbedURL(code string) string { return Home + "/" + code + "/embed" }

// ParseLink reads a video's code from link: its embed link /<code>/embed
// or /<lang>/<code>/embed, an older embed's /e/<code> or its page
// /d/<code> (with or without the file's name after it) on any of
// Filemoon's hosts, the src of its <iframe> code, or its bare code.
// Another site's link is ErrNotFilemoon ("Link <link> is not a Filemoon
// video's link ..."); text that is no link ErrBadLink.
func ParseLink(link string) (code string, err error) {
	code, _, err = parseLink(link)
	return code, err
}

// parseLink is ParseLink, also giving the older embed's own player link
// (https://<host>/e/<code>) for a link on another host than Home's, ""
// otherwise.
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
		return "", "", &kindError{msg: fmt.Sprintf("Link %q: give a Filemoon video's link (https://filemoon.org/b5OzdoZW3B8L/embed), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if IsHost(u.Host) {
		if c := videoPath(u.Path); c != "" {
			home, _ := url.Parse(Home)
			if strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), home.Hostname()) {
				return c, "", nil
			}
			return c, "https://" + u.Host + "/e/" + c, nil
		}
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotFilemoon)
}

// videoPath reads the code of a /<code>/embed, /<lang>/<code>/embed,
// /e/<code> or /d/<code>[/<name>] path ("/v/" and "/download/" are taken
// like "/d/"), "" for another path.
func videoPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && langRe.MatchString(parts[0]) && parts[2] == "embed" {
		parts = parts[1:]
	}
	switch {
	case len(parts) == 2 && parts[1] == "embed" && codeRe.MatchString(parts[0]):
		return parts[0]
	case len(parts) >= 2 && len(parts) <= 3 && slices.Contains([]string{"e", "d", "v", "download"}, parts[0]) && codeRe.MatchString(parts[1]):
		return parts[1]
	}
	return ""
}
