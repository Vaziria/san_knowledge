// Package hls reads HLS playlists: a master playlist's streams and a media
// playlist's segments, duration and encryption. Pure Go, standard library
// only, and nothing is fetched here: callers read the playlist text
// themselves (San Remote Apps' Vidara download in the browser's tab,
// san_vidara and the other video hosts' packages over plain HTTP).
//
// It is the one parser all of them use (the user, 2026-11-29: "1b"). It
// lived in san_remote until San Remote was split into the browser bridge
// and its site apps (2026-12-04): a playlist parser is neither, so it is a
// module of its own, which san_byse, san_filemoon, san_lulustream,
// san_vidhide and san_vidara import without San Remote.
package hls

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Stream is one stream (#EXT-X-STREAM-INF) of a master playlist.
type Stream struct {
	// URI is the stream's playlist, resolved against the master's link.
	URI string
	// Bandwidth and AverageBandwidth are its BANDWIDTH and
	// AVERAGE-BANDWIDTH, in bits a second (0 when not given).
	Bandwidth, AverageBandwidth int
	// Resolution is RESOLUTION as written ("1920x792"); Width and Height
	// are its numbers (0 when not given or not numbers).
	Resolution    string
	Width, Height int
	// FrameRate is FRAME-RATE (30, 23.976), 0 when not given.
	FrameRate float64
	// Codecs is CODECS: "avc1.640028,mp4a.40.2".
	Codecs string
	// Unresolved is set when URI is the line as written: the line is no
	// link, or the master's link is none.
	Unresolved bool
}

// Pixels is Width x Height.
func (s Stream) Pixels() int { return s.Width * s.Height }

// String is the stream as a person says it: "1280x720, 3.0 Mbps".
func (s Stream) String() string {
	out := s.Resolution
	if s.Bandwidth > 0 {
		if out != "" {
			out += ", "
		}
		out += fmt.Sprintf("%.1f Mbps", float64(s.Bandwidth)/1e6)
	}
	return out
}

// Option changes how ParseMaster resolves the streams' links.
type Option func(*options)

type options struct{ keepQuery bool }

// KeepQuery gives a stream's link that is on the master's host and has no
// query of its own the master's query: Vidara's token, which its playlists
// need on every link while the master names them bare.
func KeepQuery() Option { return func(o *options) { o.keepQuery = true } }

// ParseMaster reads the streams of a master playlist, in the playlist's
// order (sort them with SortBest or SortByBandwidth). Each stream's link is
// resolved against base, the master's own link. A media playlist has none.
func ParseMaster(base, text string, opts ...Option) []Stream {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	b, baseErr := url.Parse(base)
	var out []Stream
	var next *Stream
	for _, l := range Lines(text) {
		switch {
		case strings.HasPrefix(l, "#EXT-X-STREAM-INF:"):
			a := Attrs(strings.TrimPrefix(l, "#EXT-X-STREAM-INF:"))
			s := Stream{Resolution: a["RESOLUTION"], Codecs: a["CODECS"]}
			s.Bandwidth, _ = strconv.Atoi(a["BANDWIDTH"])
			s.AverageBandwidth, _ = strconv.Atoi(a["AVERAGE-BANDWIDTH"])
			if w, h, ok := strings.Cut(strings.ToLower(s.Resolution), "x"); ok {
				s.Width, _ = strconv.Atoi(w)
				s.Height, _ = strconv.Atoi(h)
			}
			s.FrameRate, _ = strconv.ParseFloat(a["FRAME-RATE"], 64)
			next = &s
		case strings.HasPrefix(l, "#"):
		case next != nil:
			r, err := url.Parse(l)
			if baseErr != nil || err != nil {
				next.URI, next.Unresolved = l, true
			} else {
				u := b.ResolveReference(r)
				if o.keepQuery && u.RawQuery == "" && u.Host == b.Host {
					u.RawQuery = b.RawQuery
				}
				next.URI = u.String()
			}
			out = append(out, *next)
			next = nil
		}
	}
	return out
}

// SortBest puts the best stream first: the most pixels, then the most bits
// a second; streams alike keep their order.
func SortBest(s []Stream) {
	slices.SortStableFunc(s, func(a, b Stream) int {
		return cmp.Or(cmp.Compare(b.Pixels(), a.Pixels()), cmp.Compare(b.Bandwidth, a.Bandwidth))
	})
}

// SortByBandwidth puts the stream with the most bits a second first;
// streams alike keep their order.
func SortByBandwidth(s []Stream) {
	slices.SortStableFunc(s, func(a, b Stream) int { return cmp.Compare(b.Bandwidth, a.Bandwidth) })
}

// Media is a media playlist.
type Media struct {
	// Segments are the segments' links, resolved against the playlist's.
	Segments []string
	// Init is the init segment of a fragmented-MP4 stream (#EXT-X-MAP).
	Init string
	// Duration is the sum of the segments' #EXTINF, in seconds (lengths
	// that are no number, or not above 0, are left out).
	Duration float64
	// Ended is whether the playlist ends (#EXT-X-ENDLIST), as a video's
	// does, unlike a live one.
	Ended bool
	// Encryption is the first #EXT-X-KEY METHOD other than NONE
	// ("AES-128"), "" for a stream that is not encrypted.
	Encryption string
}

// ParseMedia reads a media playlist; base is its own link.
func ParseMedia(base, text string) Media {
	var m Media
	for _, l := range Lines(text) {
		switch {
		case strings.HasPrefix(l, "#EXTINF:"):
			d, _, _ := strings.Cut(strings.TrimPrefix(l, "#EXTINF:"), ",")
			if f, err := strconv.ParseFloat(strings.TrimSpace(d), 64); err == nil && f > 0 {
				m.Duration += f
			}
		case l == "#EXT-X-ENDLIST":
			m.Ended = true
		case strings.HasPrefix(l, "#EXT-X-KEY:"):
			if k := Attrs(strings.TrimPrefix(l, "#EXT-X-KEY:"))["METHOD"]; k != "" && k != "NONE" && m.Encryption == "" {
				m.Encryption = k
			}
		case strings.HasPrefix(l, "#EXT-X-MAP:"):
			m.Init = Resolve(base, Attrs(strings.TrimPrefix(l, "#EXT-X-MAP:"))["URI"])
		case strings.HasPrefix(l, "#"):
		default:
			m.Segments = append(m.Segments, Resolve(base, l))
		}
	}
	return m
}

// IsPlaylist says whether body is an HLS playlist: it starts with #EXTM3U
// (after a byte-order mark and spaces).
func IsPlaylist(body []byte) bool {
	return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff")), "#EXTM3U")
}

// Lines are a playlist's lines, trimmed, without the empty ones; CRLF and
// LF both end a line.
func Lines(text string) []string {
	var out []string
	for l := range strings.SplitSeq(strings.ReplaceAll(text, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Attrs reads an HLS attribute list, names upper-cased:
// BANDWIDTH=3000000,CODECS="avc1.640028,mp4a.40.2".
func Attrs(s string) map[string]string {
	m := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var v string
		if strings.HasPrefix(rest, `"`) {
			v, rest, _ = strings.Cut(rest[1:], `"`)
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			v, rest, _ = strings.Cut(rest, ",")
		}
		m[strings.ToUpper(strings.TrimSpace(k))] = v
		s = rest
	}
	return m
}

// Resolve resolves ref against base; ref as written when either is no
// link.
func Resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}
