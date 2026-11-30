package san_streamtape

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Hosts are Streamtape's domains a link may be on: its own, the mirrors
// that serve the same pages, and its video server's tapecontent.net. A
// subdomain of one (www.) counts too, and so does any domain named
// streamtape.<tld> or strtape.<tld>: Streamtape keeps adding mirrors. Keep
// this the one list of them.
var Hosts = []string{
	"streamtape.com", "streamtape.net", "streamtape.to", "streamtape.xyz", "streamtape.cc",
	"streamtape.site", "streamtape.ca", "streamtape.org",
	"strtape.cloud", "strtape.tech", "strtpe.link", "strcloud.link", "strcloud.in",
	"streamta.pe", "streamta.site", "stape.fun", "scloud.online", "shavetape.cash",
	"tapecontent.net",
	"streamadblocker.xyz", "streamadblockplus.com", "streamtapeadblock.art", "strtapeadblock.club",
	"strtapeadblocker.xyz", "adblockeronstape.me", "adblockstreamtape.art", "adblockstrtape.link",
	"adblockstrtech.link", "antiadtape.com", "tapeblocker.com", "tapewithadblock.org",
	"watchadsontape.com", "gettapeads.com", "tapeadsenjoyer.com", "tapeadvertisement.com",
	"tapelovesads.org", "advertisertape.com", "noblocktape.com",
}

// contentHost is the video server's domain: its links name the code too,
// but its pages are not Streamtape's player, so Home is read for them.
const contentHost = "tapecontent.net"

// tapeName is a domain named after Streamtape: streamtape.<tld>,
// strtape.<tld>.
var tapeName = regexp.MustCompile(`(?i)(^|\.)(streamtape|strtape)\.[a-z]{2,}$`)

// codeRe is what Streamtape's video codes look like ("PkwaejoAp6U028M").
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a Streamtape video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, a port allowed) is one of
// Streamtape's domains: in Hosts, a subdomain of one, or named after
// Streamtape.
func IsHost(host string) bool {
	h := bareHost(host)
	if h == "" {
		return false
	}
	if slices.ContainsFunc(Hosts, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) }) {
		return true
	}
	return tapeName.MatchString(h)
}

// bareHost is host lower-cased, without a port or a trailing dot.
func bareHost(host string) string {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return strings.TrimSuffix(h, ".")
}

// EmbedURL is the player's link of a video: https://streamtape.com/e/<code>/.
func EmbedURL(code string) string { return Home + "/e/" + code + "/" }

// ParseLink reads a video's code from link: its player link (/e/<code>/)
// or its page (/v/<code>/<name>) on any of Streamtape's domains (IsHost),
// a link of its video server (tapecontent.net/radosgw/<code>/...,
// /thumb/<code>/...), the src of its <iframe> code, or its bare code.
// Another site's link is ErrNotStreamtape; text that is no link
// ErrBadLink.
func ParseLink(link string) (code string, err error) {
	code, _, err = parseLink(link)
	return code, err
}

// parseLink is ParseLink, also giving the origin (https://<host>) the
// link is on: "" for a bare code and the video server's links.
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
		return "", "", &kindError{msg: fmt.Sprintf("Link %q: give a Streamtape video's link (https://streamtape.com/e/PkwaejoAp6U028M/), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if !IsHost(u.Host) {
		return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotStreamtape)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	h := bareHost(u.Host)
	content := h == contentHost || strings.HasSuffix(h, "."+contentHost)
	if len(parts) >= 2 && codeRe.MatchString(parts[1]) {
		switch {
		case !content && (parts[0] == "e" || parts[0] == "v"):
			return parts[1], u.Scheme + "://" + u.Host, nil
		case content && (parts[0] == "radosgw" || parts[0] == "thumb"):
			return parts[1], "", nil
		}
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotStreamtape)
}
