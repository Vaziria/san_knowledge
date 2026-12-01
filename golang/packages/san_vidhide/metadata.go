package san_vidhide

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Source is one of the player's stream links.
type Source struct {
	// Name is the player's name for it ("hls4", "hls3", "hls2"); URL its
	// link, resolved against the player page (hls4 is a path on the page's
	// own host).
	Name, URL string
	// Err is why it gave no stream when it was tried; nil for the one
	// read and for those after it, which were not tried.
	Err error
}

// Metadata is what Metadata found of a video; a zero number, time or ""
// is not known.
type Metadata struct {
	// Code is the video's code ("dwaulnr37425"); EmbedURL and FileURL its
	// player's and its file page's links on the site read (the link's own
	// host, Home for a bare code).
	Code, EmbedURL, FileURL string
	// Page is the player page read, after redirects.
	Page string
	// Title is the file page's title without its "Watch " ("Emma Suka Kaya
	// GiniHOT51"), else Description, else the code; spaces folded, a
	// video extension taken off. Description is the pages' description
	// (the file's name, "EmmaSukaKayaGiniHOT51").
	Title, Description string
	// ThumbnailURL is the player's poster (image:"...").
	ThumbnailURL string
	// FileID is VidHide's number of the file ("44093149").
	FileID string
	// Sources are the player's stream links in the order they are tried:
	// hls4, hls3, hls2 (the player's links.hls4||links.hls3||links.hls2),
	// then any other.
	Sources []Source
	// Source is the name of the source whose playlist was read ("hls2");
	// PlaylistURL its link (an HLS master playlist); StreamURL the media
	// playlist read for the segments: the best stream of it, or
	// PlaylistURL itself when that is a media playlist. Their token is
	// good until Expires (the link's s= time plus e= seconds, when it has
	// them): Download reads its own.
	Source, PlaylistURL, StreamURL string
	Expires                        time.Time
	// Duration is the length in seconds (the sum of the media playlist's
	// #EXTINF, to the millisecond, else the player's duration:"...");
	// Segments how many segments the stream has.
	Duration float64
	Segments int
	// Resolution ("1920x1080"), Width, Height, FrameRate, Bitrate (bits a
	// second) and Codecs are the best stream's, from the master playlist.
	Resolution    string
	Width, Height int
	FrameRate     float64
	Bitrate       int
	Codecs        string
	// Encrypted says the segments are encrypted (#EXT-X-KEY), Encryption
	// how ("AES-128"): Download decrypts them.
	Encrypted  bool
	Encryption string
	// SizeText is the file page's size of its best download ("355.3 MB",
	// as written) and Size that in bytes, taking 1 MB as 1024 KB, so it is
	// near, not exact (the saved stream differs a little anyway).
	SizeText string
	Size     int64
	// StreamErr is set when no source gave a stream (each Source's Err says
	// why; errors.Is gives ErrUnreachable, ErrNotFound or ErrNoVideo): then
	// none of the stream's fields above are known, the rest of the result
	// is still good. A warning, not a failure: Download fails with it.
	StreamErr error
	// Notes say what else could not be read (the file page), in order.
	Notes []string
}

// Metadata reads a video's details over plain HTTP, the way VidHide's
// player does, through the link's own host (Home for a bare code):
//
//  1. /embed/<code>: its packed script (Unpack, PlayerScript) names the
//     stream sources (var links={hls4, hls3, hls2}), the poster and the
//     length; the page's description is the file's name;
//  2. the sources in the player's order, hls4, then hls3, then hls2, each
//     given at most WithSourceTimeout for its playlists: the master
//     playlist's best stream (the most pixels, then bits a second) and
//     that stream's media playlist (segments, length, key). The first
//     that answers is read; when none does, StreamErr says why;
//  3. /f/<code>, the file page, read meanwhile: the title and the size.
//
// A video VidHide does not have is ErrNotFound; a player page that does
// not load ErrUnreachable; a page without stream links ErrNoVideo. A
// stream that does not load is StreamErr and a file page that does not a
// Note, not an error. The ads, view counter (/dl?op=view), thumbnails
// (/dl?op=get_slides) and logs links the page names are never called.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	code, site, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	p, err := c.player(ctx, code, site)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Code: code, EmbedURL: embedURL(site, code), FileURL: fileURL(site, code), Page: p.page.String(),
		Description: p.description, ThumbnailURL: p.thumb, FileID: p.fileID, Duration: p.duration}
	// The file page is read while the sources are tried: either may take
	// its whole timeout.
	type fileRead struct {
		fp  filePage
		err error
	}
	fileCh := make(chan fileRead, 1)
	go func() {
		fp, err := c.filePage(ctx, site, code)
		fileCh <- fileRead{fp, err}
	}()
	s, err := c.stream(ctx, code, p)
	fr := <-fileCh
	if ctx.Err() != nil {
		return nil, fmt.Errorf("san_vidhide: reading %s stopped: %w", code, context.Cause(ctx))
	}
	m.Sources = slices.Clone(p.sources)
	if err != nil {
		m.StreamErr = err
	} else {
		m.Source, m.PlaylistURL, m.StreamURL, m.Expires = s.source, s.playlist, s.url, expiry(s.playlist)
		m.Duration, m.Segments = cmp.Or(s.media.duration, m.Duration), len(s.media.segments)
		m.Encrypted, m.Encryption = s.media.encryption != "", s.media.encryption
		if b := s.best; b != nil {
			m.Resolution, m.Width, m.Height, m.FrameRate, m.Bitrate, m.Codecs = b.Resolution, b.Width, b.Height, b.FrameRate, b.Bandwidth, b.Codecs
		}
	}
	if fr.err != nil {
		m.Notes = append(m.Notes, "no file page: "+fr.err.Error())
	}
	m.Title = title(fr.fp.title, p.description, code)
	m.SizeText, m.Size = fr.fp.sizeText, fr.fp.size
	return m, nil
}

// title is the first of the titles given (spaces folded, a video
// extension taken off) that is not empty, else code.
func title(titles ...string) string {
	for _, t := range titles {
		if t = trimExt(strings.Join(strings.Fields(t), " ")); t != "" {
			return t
		}
	}
	return ""
}

// expiry is when a playlist link's token ends: its s= (when it was made,
// Unix seconds) plus e= (how long it holds, seconds); zero when not given.
func expiry(link string) time.Time {
	u, err := url.Parse(link)
	if err != nil {
		return time.Time{}
	}
	s, err1 := strconv.ParseInt(u.Query().Get("s"), 10, 64)
	e, err2 := strconv.ParseInt(u.Query().Get("e"), 10, 64)
	if err1 != nil || err2 != nil || s <= 0 || e <= 0 {
		return time.Time{}
	}
	return time.Unix(s+e, 0)
}

// videoExts are the extensions trimExt takes off a title.
var videoExts = []string{".mp4", ".mkv", ".avi", ".mov", ".webm", ".m4v", ".flv", ".wmv", ".ts", ".mpg", ".mpeg", ".3gp"}

// trimExt is name without a video extension.
func trimExt(name string) string {
	ext := strings.ToLower(path.Ext(name))
	for _, e := range videoExts {
		if ext == e {
			return strings.TrimSpace(name[:len(name)-len(ext)])
		}
	}
	return name
}

// player is what the player page said.
type player struct {
	// page is the /embed/ page after redirects.
	page                       *url.URL
	description, thumb, fileID string
	duration                   float64
	sources                    []Source
}

// sourceOrder is the player's order: links.hls4||links.hls3||links.hls2.
var sourceOrder = []string{"hls4", "hls3", "hls2"}

var (
	descriptionRe = regexp.MustCompile(`(?is)<meta\s+name\s*=\s*["']description["']\s+content\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	posterRe      = regexp.MustCompile(`(?is)<div\b[^>]*\bid\s*=\s*["']vplayer["'][^>]*>\s*<img\b[^>]*?\ssrc\s*=\s*["']([^"']+)["']`)
	fileIDRe      = regexp.MustCompile(`\$\.cookie\(\s*['"]file_id['"]\s*,\s*['"](\d+)['"]`)
	titleTag      = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	tagRe         = regexp.MustCompile(`<[^>]*>`)
	// sizeRe is a download option on the file page: "608x1080, 355.3 MB".
	sizeRe = regexp.MustCompile(`(?i)\b\d+x\d+\s*,\s*([0-9]+(?:\.[0-9]+)?)\s*([KMGT]?B)\b`)
	// notFoundRe is how VidHide's pages say a video is not there: the
	// player's "File is no longer available as it expired or has been
	// deleted.", XFileSharing's "File Not Found" (also "No such file").
	notFoundRe = regexp.MustCompile(`(?i)file is no longer available[^<]*|file not found|no such file|(?:file|video) (?:was|has been) (?:deleted|removed)[^<]*`)
)

func stripTags(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, " ")) }

// htmlAccept is a browser's Accept for a page.
const htmlAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

// player reads site's /embed/<code>.
func (c *Client) player(ctx context.Context, code, site string) (*player, error) {
	link := embedURL(site, code)
	body, status, final, err := c.page(ctx, link, htmlAccept, "")
	switch {
	case err != nil:
		return nil, &kindError{msg: fmt.Sprintf("VidHide's player page %s did not load: %v", link, err), kind: ErrUnreachable, err: err}
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("VidHide has no video %s: %s is not there (%d)", code, final.Redacted(), status), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("VidHide's player page %s answered %d %s", final.Redacted(), status, http.StatusText(status)), kind: ErrUnreachable}
	}
	return parsePlayer(code, final, body)
}
