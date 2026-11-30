package san_dood

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Hosts are DoodStream's domains a link may be on (2026-11-30: each of
// them answers /e/<code> by sending a browser on to Home, playmogo.com).
// A subdomain of one (www.) counts too, and so does any domain named
// after Dood (dood.<tld>, doodstream.<tld>, ...): DoodStream keeps
// adding mirrors. Keep this the one list of them.
var Hosts = []string{
	"playmogo.com",
	"dood.la", "dood.so", "dood.to", "dood.ws", "dood.pm", "dood.wf", "dood.re",
	"dood.yt", "dood.li", "dood.sh", "dood.watch", "dood.cx", "dood.work",
	"dood.stream", "dood.video", "dood.one",
	"doodstream.com", "doodstream.co", "dooood.com", "doods.pro",
	"d0000d.com", "d000d.com", "d0o0d.com", "do0od.com",
	"ds2play.com", "ds2video.com",
	"myvidplay.com", "vide0.net", "vidply.com",
}

// doodName is a domain named after Dood: "dood", "doood", "d000d",
// "doodstream", "doods" before its last dot.
var doodName = regexp.MustCompile(`(?i)(^|\.)d[o0]{2,}ds?(stream)?\.[a-z]{2,}$`)

// codeRe is what DoodStream's video codes look like ("3t0o9cjemndd").
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{8,40}$`)

var iframeSrc = regexp.MustCompile(`(?is)<iframe\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// IsCode says whether s looks like a DoodStream video code.
func IsCode(s string) bool { return codeRe.MatchString(s) }

// IsHost says whether host (a URL's host, a port allowed) is one of
// DoodStream's domains: in Hosts, a subdomain of one, or named after
// Dood.
func IsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	if h == "" {
		return false
	}
	if slices.ContainsFunc(Hosts, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) }) {
		return true
	}
	return doodName.MatchString(h)
}

// EmbedURL is the player's link of a video: https://playmogo.com/e/<code>.
func EmbedURL(code string) string { return Home + "/e/" + code }

// ParseLink reads a video's code from link: its player link (/e/<code>)
// or file page (/d/<code>) on any of DoodStream's domains (IsHost), the
// src of its <iframe> code, or its bare code. Another site's link is
// ErrNotDood; text that is no link ErrBadLink.
func ParseLink(link string) (code string, err error) {
	code, _, err = parseLink(link)
	return code, err
}

// parseLink is ParseLink, also giving the origin (https://<host>) the
// link is on, "" for a bare code.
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
		return "", "", &kindError{msg: fmt.Sprintf("Link %q: give a DoodStream video's link (https://playmogo.com/e/3t0o9cjemndd), its <iframe> code or its code", s), kind: ErrBadLink}
	}
	if !IsHost(u.Host) {
		return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotDood)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "e" || parts[0] == "d") && codeRe.MatchString(parts[1]) {
		return parts[1], u.Scheme + "://" + u.Host, nil
	}
	return "", "", fmt.Errorf("Link %s %w", u.Redacted(), ErrNotDood)
}
