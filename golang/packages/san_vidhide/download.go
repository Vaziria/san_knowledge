package san_vidhide

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Downloaded is a video Download saved.
type Downloaded struct {
	// Path is the file written (an .mp4, or a .ts without ffmpeg); Title
	// the video's title (its file's name in a folder); Code its code;
	// Source the player's name of the stream source saved ("hls2").
	Path, Title, Code, Source string
	// Bytes is the file's size.
	Bytes int64
	// Duration is the stream's length in seconds (the sum of its #EXTINF).
	Duration float64
	// Resumed is how many bytes of whole (decrypted) segments an earlier,
	// cut-off download had left in the .part and this one kept (0 for a
	// fresh one).
	Resumed int64
}

// DownloadProgress is one value of DownloadWithProgress: how far the
// download is, or, last, how it ended.
type DownloadProgress struct {
	// Percent is how much of the download is done, 0 to 100, rising: the
	// stream's segments saved (a resumed .part's included; the one coming
	// in counts by its bytes) and, when ffmpeg puts them in an .mp4, that
	// last step, so 100 comes only with IsCompleted.
	Percent float64
	// IsCompleted is set on the final value of a download that worked, with
	// Percent 100 and Downloaded.
	IsCompleted bool
	// Err is set on the final value of a download that failed.
	Err error
	// Downloaded is the video saved, on the IsCompleted value.
	Downloaded *Downloaded
}

// progressBuffer is how many values a WithProgress channel holds: progress
// values take all but one place, kept free for the final value.
const progressBuffer = 4

// progressChan runs work in a goroutine of its own and gives the channel of
// DownloadWithProgress: what work pushes, then what it returns (the final
// value), then closed. A push never waits: with one place left, the oldest
// waiting progress value gives way to the newest.
func progressChan[P any](work func(push func(*P)) *P) <-chan *P {
	ch := make(chan *P, progressBuffer)
	go func() {
		defer close(ch)
		push := func(p *P) {
			// Only this goroutine sends, so a place seen free stays free.
			if len(ch) >= progressBuffer-1 {
				select {
				case <-ch:
				default:
				}
			}
			ch <- p
		}
		ch <- work(push)
	}()
	return ch
}

// Download saves the video link names (its /embed/, /v/, /f/ or /download/
// link on any of VidHide's hosts, its <iframe> code or its code) over plain
// HTTP: the HLS stream of the first source that answers (hls4, hls3, hls2,
// as the player tries them; see Metadata), the best stream of its master
// playlist, segment after segment. out is an absolute path: an existing
// folder (or one ending in a slash, made when missing), where the file is
// named after the video's title (SafeName + ".mp4"), or a file. A file
// there already is ErrExists: it is never overwritten.
//
// When no source answers (each one gets at most WithSourceTimeout; the
// default client gives up a connection that does not open in
// DefaultConnectTimeout and an answer that does not start in
// DefaultTimeout), it is ErrUnreachable, its text giving each source's
// reason, and nothing is written.
//
// The MPEG-TS segments are appended to <name>.ts.part (decrypted, when the
// playlist has an AES-128 #EXT-X-KEY: the IV from the tag, else the
// segment's media sequence number), then put in the .mp4 with ffmpeg (-c
// copy, no re-encoding) when it is on PATH; without ffmpeg, or for an out
// ending in .ts, the file is <name>.ts. A fragmented-MP4 stream
// (#EXT-X-MAP) is saved as the .mp4 itself, through <name>.mp4.part.
//
// A cut-off download resumes (the same picks as the other hosts: resume a
// cut-off download): next to the .part, <part>.json keeps the playlist's
// identity, the segments done and their bytes. The next call reads a fresh
// player page and playlist (their token expires); when its segments are
// the same, the .part is cut to the last whole segment and the download
// goes on from the next one, else it starts over (a stream read from
// another source than before has other segment links, so it starts over).
// A connection that drops or stalls (WithStallTimeout) mid-segment is asked
// again from where it broke (Range), up to WithRetries times in a row with
// a growing wait. Cancelling ctx stops the download and keeps the .part for
// a later call.
func (c *Client) Download(ctx context.Context, link, out string) (*Downloaded, error) {
	return c.download(ctx, link, out, nil)
}

// DownloadWithProgress is Download, telling on the channel it returns how
// far it is, by segments, at most about four times a second.
//
// The channel gets progress values (only Percent set, rising) while the
// download runs, then exactly one final value, then it is closed. The final
// value is {IsCompleted: true, Percent: 100, Downloaded: ...} or {Err: ...}:
// Download's error, or ctx's once ctx is done. Each value is a new one,
// never changed after it is sent.
//
// The channel holds a few values. A receiver that falls behind misses some
// progress values (the oldest waiting one gives way to the newest), never
// the final one, which always has a place, so the download never waits for
// the receiver and its goroutine ends even if nobody reads: cancel ctx to
// stop the download. Range over the channel until it is closed:
//
//	for p := range v.DownloadWithProgress(ctx, link, out) {
//		switch {
//		case p.Err != nil: // failed
//		case p.IsCompleted: // p.Downloaded.Path
//		default: // p.Percent
//		}
//	}
func (c *Client) DownloadWithProgress(ctx context.Context, link, out string) <-chan *DownloadProgress {
	return progressChan(func(push func(*DownloadProgress)) *DownloadProgress {
		last := -1.0
		d, err := c.download(ctx, link, out, func(pct float64) {
			if pct > last && pct < 100 {
				last = pct
				push(&DownloadProgress{Percent: pct})
			}
		})
		if err != nil {
			if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
				err = ctx.Err()
			}
			return &DownloadProgress{Err: err}
		}
		return &DownloadProgress{IsCompleted: true, Percent: 100, Downloaded: d}
	})
}

// download is Download, giving report (when not nil) the percent done.
func (c *Client) download(ctx context.Context, link, out string, report func(float64)) (*Downloaded, error) {
	code, site, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(out) {
		return nil, &kindError{msg: fmt.Sprintf("out %q must be an absolute path (a folder or a file)", out), kind: ErrBadPath}
	}
	p, err := c.player(ctx, code, site)
	if err != nil {
		return nil, err
	}
	s, err := c.stream(ctx, code, p)
	if err != nil {
		return nil, err
	}
	fp, _ := c.filePage(ctx, site, code)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("san_vidhide: the download of %s stopped: %w", code, context.Cause(ctx))
	}
	name := title(fp.title, p.description, code)
	path, err := target(out, name)
	if err != nil {
		return nil, err
	}
	pl := c.plan(path, s.media.init != nil)
	if _, err := os.Lstat(pl.final); err == nil {
		return nil, &kindError{msg: fmt.Sprintf("%s is there already: it is not overwritten", pl.final), kind: ErrExists}
	}
	steps := len(s.media.all())
	if pl.ffmpeg != "" {
		steps++
	}
	resumed, err := c.fetch(ctx, code, p.page.String(), s, pl.part, steps, report)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(pl.final); err == nil {
		return nil, &kindError{msg: fmt.Sprintf("%s appeared while downloading: it is not overwritten (the video is in %s)", pl.final, pl.part), kind: ErrExists}
	}
	if err := c.finish(ctx, pl); err != nil {
		return nil, err
	}
	os.Remove(sidecarPath(pl.part))
	fi, err := os.Stat(pl.final)
	if err != nil {
		return nil, fmt.Errorf("san_vidhide: reading %s: %w", pl.final, err)
	}
	return &Downloaded{Path: pl.final, Title: name, Code: code, Source: s.source, Bytes: fi.Size(), Duration: s.media.duration, Resumed: resumed}, nil
}

// plan is where a download writes: part, then final (with ffmpeg, the
// path of ffmpeg to remux part into final; "" to rename part).
type plan struct {
	part, final, ffmpeg string
}

// plan picks the files for path: a fragmented-MP4 stream (fmp4) is saved
// as it is, MPEG-TS remuxed into path when ffmpeg is there and path is no
// .ts, else kept as <path without its extension>.ts.
func (c *Client) plan(path string, fmp4 bool) plan {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	if fmp4 {
		return plan{part: stem + ".mp4.part", final: path}
	}
	pl := plan{part: stem + ".ts.part", final: stem + ".ts"}
	if strings.EqualFold(ext, ".ts") {
		return pl
	}
	if ff, err := c.lookPath("ffmpeg"); err == nil {
		pl.final, pl.ffmpeg = path, ff
	}
	return pl
}

// target is the file out names: in a folder (an existing one, or out ends
// in a slash), the title's SafeName + ".mp4"; else out itself. The folder
// is made when missing.
func target(out, title string) (string, error) {
	dir := strings.HasSuffix(out, "/") || strings.HasSuffix(out, `\`)
	if fi, err := os.Stat(out); err == nil && fi.IsDir() {
		dir = true
	}
	path := filepath.Clean(out)
	if dir {
		path = filepath.Join(path, SafeName(title)+".mp4")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("san_vidhide: making the folder of %s: %w", path, err)
	}
	return path, nil
}

// nameMax is the most bytes of a file's name SafeName gives, before
// ".mp4".
const nameMax = 180

// SafeName makes title a file name Windows takes: < > : " / \ | ? * and
// control characters become spaces, runs of spaces one, no leading or
// trailing dots and spaces, a trailing video extension (".mp4" ...)
// dropped, Windows' device names (CON, NUL, COM1 ...) followed by "_", at
// most nameMax bytes; "video" when nothing is left.
func SafeName(title string) string {
	s := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`<>:"/\|?*`, r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, title)
	s = trimExt(strings.Join(strings.Fields(s), " "))
	if len(s) > nameMax {
		cut := nameMax
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	s = strings.Trim(s, ". ")
	if s == "" {
		return "video"
	}
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch strings.TrimSpace(base) {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		s += "_"
	}
	return s
}
