package san_vidara

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/wargasipil/san_remote/hls"
)

// Metadata is what Metadata found of a video; a zero number or "" is not
// known.
type Metadata struct {
	// Code is the video's code ("8SdwOuKAAk92t"), EmbedURL its player's
	// link (https://vidara.to/e/<code>).
	Code, EmbedURL string
	// Link is the video's page read first: the link's own /v/, /e/ or /d/
	// page without its query, or https://vidara.to/v/<code> for a code.
	Link string
	// Title is the API's title, else the page's.
	Title string
	// ThumbnailURL is the picture's link: the page's og:image, else the
	// API's thumbnail; "" with ThumbnailWhy saying why. ThumbnailReferer is
	// the page to send as its Referer (Thumbnail does, given it).
	ThumbnailURL, ThumbnailReferer, ThumbnailWhy string
	// Player is the player's host whose /api/stream gave the stream.
	Player string
	// Duration is the best stream's length in seconds, to the millisecond
	// (224.84): the sum of its playlist's #EXTINF.
	Duration float64
	// Width, Height, FrameRate, Bitrate and AverageBitrate (bits a second)
	// and Codecs are the best stream's (the most pixels, then the most bits
	// a second): Vidara's own encoding of the video.
	Width, Height           int
	FrameRate               float64
	Bitrate, AverageBitrate int
	Codecs                  string
	// Subtitles are the video's subtitles as the API gives them;
	// DefaultSubtitle is the API's default language when there are any.
	Subtitles       []Subtitle
	DefaultSubtitle string
	// StreamErr is set when no player's /api/stream gave a stream: then
	// none of the stream's fields are known. PlaylistErr is set when the
	// stream's playlists failed: Duration is not known, and the stream's
	// size and the rest are when only its own playlist failed. Either
	// leaves the rest of the result good: a warning, not a failure.
	StreamErr, PlaylistErr error
	// Notes say what was read instead of what was first asked ("read
	// https://vidara.to/v/<code> instead: ..."), in order.
	Notes []string
}

// Subtitle is one of a video's subtitles.
type Subtitle struct {
	// Label ("Indonesian") and File (its .vtt link) are the entry's
	// "label" and "file", when it has them.
	Label, File string
	// Raw is the API's entry as it came, every key (decoded JSON: a
	// map[string]any for an object).
	Raw any
}

// Metadata reads a video's details over plain HTTP, the way Vidara's
// player does (the tower's Vidara Metadata node, the user, 2026-11-08:
// "Can we have vidara metadata node video, it contain thumbnail and
// duration"):
//
//  1. the video's page, /v/<code> or the player's /e/<code>, then
//     vidara.to's /v/<code> when that one lacks something: og:image, the
//     title, and the player's own host, which Vidara rotates
//     (as9u7bgh9.com for the sample): the /v/ page's <iframe>, the /e/
//     page's MIRROR;
//  2. POST <player host>/api/stream {"filecode", "device", "codecs"}: the
//     title, thumbnail, subtitles and streaming_url, an HLS master
//     playlist. Its token is bound to the IP that asked: vidara.to's own
//     /api/stream answers too, but from behind Vidara's front proxy, so its
//     token is the proxy's and its playlist answers 404. Hence the player's
//     hosts first, and vidara.to only as the last resort;
//  3. the master playlist: the best stream (the most pixels, then the most
//     bits a second), its size, frame rate, bitrate and codecs;
//  4. that stream's playlist: Duration is the sum of its #EXTINF.
//
// What comes after the page only adds to it: a failed stream is
// StreamErr, failed playlists PlaylistErr, with the rest given. The error
// is ErrBadLink or ErrNotVidara for the link (nothing asked),
// ErrUnreachable when no page answered, ErrNotFound when Vidara has no such
// video (its pages 404, or neither a thumbnail nor a stream; the text says
// why). The Metadata is never nil: with ErrUnreachable it holds the code,
// with ErrNotFound also the title when a page gave one.
func (c *Client) Metadata(ctx context.Context, link string) (*Metadata, error) {
	m := &Metadata{}
	code, page, err := ParseLink(link)
	if err != nil {
		return m, err
	}
	m.Code, m.EmbedURL, m.Link = code, EmbedURL(code), cmp.Or(page, Home+"/v/"+code)
	pg, err := c.pages(ctx, m, code, page)
	if err != nil {
		return m, err
	}
	m.Title = pg.title
	if pg.gone {
		return m, &kindError{pg.why, ErrNotFound}
	}

	st, streamErr := c.stream(ctx, m, code, pg.players)
	if streamErr != nil {
		m.StreamErr = streamErr
	} else {
		m.Title, m.Player = cmp.Or(st.Title, m.Title), st.player
		if raw, _ := st.Subtitles.([]any); len(raw) > 0 {
			for _, r := range raw {
				s := Subtitle{Raw: r}
				if o, ok := r.(map[string]any); ok {
					s.Label, _ = o["label"].(string)
					s.File, _ = o["file"].(string)
				}
				m.Subtitles = append(m.Subtitles, s)
			}
			m.DefaultSubtitle = st.DefaultSubLang
		}
		m.PlaylistErr = c.playlists(ctx, m, st.StreamingURL, st.player)
	}
	pic, why := pg.image, pg.why
	if pic == "" && st.Thumbnail != "" {
		if u, err := url.Parse(st.Thumbnail); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			pic, why = u.String(), ""
		}
	}
	if pic == "" && streamErr != nil {
		return m, &kindError{fmt.Sprintf("no thumbnail (%s) and no stream (%v)", why, streamErr), ErrNotFound}
	}
	m.ThumbnailURL = pic
	if pic == "" {
		m.ThumbnailWhy = why
	} else {
		m.ThumbnailReferer = pg.page
		if m.ThumbnailReferer == "" && st.player != "" {
			m.ThumbnailReferer = st.player + "/" // the API's picture, as its player shows it
		}
	}
	return m, nil
}

// streamInfo is the player's /api/stream answer; player is the host that
// gave it.
type streamInfo struct {
	Title          string `json:"title"`
	Thumbnail      string `json:"thumbnail"`
	StreamingURL   string `json:"streaming_url"`
	Subtitles      any    `json:"subtitles"`
	DefaultSubLang string `json:"default_sub_lang"`
	Error          string `json:"error"`
	player         string
}

// stream asks each player host's /api/stream in turn, as the player does
// (a web browser that decodes neither AV1 nor H.265, so the stream is
// H.264), until one gives the stream's link.
func (c *Client) stream(ctx context.Context, m *Metadata, code string, players []string) (streamInfo, error) {
	req, _ := json.Marshal(map[string]any{"filecode": code, "device": "web", "codecs": []string{}})
	var said []string
	for _, p := range players {
		api := p + "/api/stream"
		body, status, _, err := c.do(ctx, http.MethodPost, api, req, map[string]string{
			"Accept": "*/*", "Content-Type": "application/json", "Origin": p, "Referer": p + "/e/" + code}, PageMax)
		var st streamInfo
		switch {
		case errors.Is(err, ErrTooLarge):
			said = append(said, api+" answered over 2 MB")
			continue
		case err != nil:
			said = append(said, err.Error())
			continue
		case status != http.StatusOK:
			said = append(said, fmt.Sprintf("%s answered %d %s", api, status, http.StatusText(status)))
			continue
		case json.Unmarshal(body, &st) != nil:
			said = append(said, api+" answered no JSON")
			continue
		}
		u, err := url.Parse(st.StreamingURL)
		if st.StreamingURL == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			why := api + " gave no stream link"
			if st.Error != "" {
				why += " (" + st.Error + ")"
			}
			said = append(said, why)
			continue
		}
		st.player = p
		if len(said) > 0 {
			m.Notes = append(m.Notes, fmt.Sprintf("asked %s instead: %s", api, strings.Join(said, "; ")))
		}
		return st, nil
	}
	return streamInfo{}, errors.New(strings.Join(said, "; "))
}

// playlists reads the master playlist at master, as the player on host
// player would, then its best stream's playlist, into m: the stream's
// details first, so they stay when its playlist fails. The links shown in
// errors have no query (it holds the stream's token).
func (c *Client) playlists(ctx context.Context, m *Metadata, master, player string) error {
	hdr := map[string]string{"Accept": "*/*", "Origin": player, "Referer": player + "/"}
	text, final, err := c.playlist(ctx, master, hdr)
	if err != nil {
		return err
	}
	media := final
	// Each stream's link gets the master's token (hls.KeepQuery); a line
	// that is no link is no stream.
	streams := slices.DeleteFunc(hls.ParseMaster(final.String(), text, hls.KeepQuery()), func(s hls.Stream) bool { return s.Unresolved })
	hls.SortBest(streams)
	if len(streams) > 0 {
		best := streams[0]
		m.Width, m.Height, m.FrameRate = best.Width, best.Height, best.FrameRate
		m.Bitrate, m.AverageBitrate, m.Codecs = best.Bandwidth, best.AverageBandwidth, best.Codecs
		u, err := url.Parse(best.URI)
		if err != nil {
			return fmt.Errorf("the stream's playlist %q is not a link", best.URI)
		}
		if text, media, err = c.playlist(ctx, u.String(), hdr); err != nil {
			return err
		}
	}
	pl := hls.ParseMedia(media.String(), text)
	switch {
	case pl.Duration <= 0:
		return fmt.Errorf("the stream's playlist %s has no segments", noQuery(media))
	case !pl.Ended:
		return fmt.Errorf("the stream's playlist %s is not a whole video (no #EXT-X-ENDLIST)", noQuery(media))
	}
	m.Duration = math.Round(pl.Duration*1000) / 1000
	return nil
}

// playlist reads an HLS playlist; final is its link after redirects.
func (c *Client) playlist(ctx context.Context, raw string, hdr map[string]string) (string, *url.URL, error) {
	body, status, final, err := c.do(ctx, http.MethodGet, raw, nil, hdr, PageMax)
	shown := raw
	if u, e := url.Parse(raw); e == nil {
		shown = noQuery(u)
	}
	switch {
	case errors.Is(err, ErrTooLarge):
		return "", nil, fmt.Errorf("the stream's playlist %s is over 2 MB", shown)
	case err != nil:
		return "", nil, fmt.Errorf("the stream's playlist %s did not load: %s", shown, strings.ReplaceAll(err.Error(), raw, shown))
	case status == http.StatusNotFound || status == http.StatusGone:
		return "", nil, fmt.Errorf("the stream's playlist %s is not there (%d)", shown, status)
	case status != http.StatusOK:
		return "", nil, fmt.Errorf("the stream's playlist %s answered %d %s", shown, status, http.StatusText(status))
	case !hls.IsPlaylist(body):
		return "", nil, fmt.Errorf("the stream's playlist %s is not an HLS playlist", shown)
	}
	return string(body), final, nil
}

// noQuery is a link without its query, which holds the stream's token.
func noQuery(u *url.URL) string {
	v := *u
	v.RawQuery, v.Fragment = "", ""
	return v.String()
}
