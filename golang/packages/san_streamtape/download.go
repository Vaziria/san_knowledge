package san_streamtape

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
	// Path is the file written; Title the video's title (its file's name
	// in a folder); Code its code.
	Path, Title, Code string
	// Bytes is the file's size; Resumed how many of them an earlier,
	// cut-off download had left in <Path>.part (0 for a fresh one).
	Bytes, Resumed int64
}

// DownloadProgress is one value of DownloadWithProgress: how far the
// download is, or, last, how it ended.
type DownloadProgress struct {
	// Percent is how much of the file is saved, 0 to 100, rising: bytes in
	// the file (a resumed .part's included) of the video's size, so 100
	// comes only with IsCompleted.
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

// Download saves the video link names (its /e/ or /v/ link on any of
// Streamtape's domains, its <iframe> code or its code) as Streamtape
// stores it, an MP4, over plain HTTP. out is an absolute path: an
// existing folder (or one ending in a slash, made when missing), where
// the file is named after the video's title (SafeName + ".mp4"), or a
// file. A file there already is ErrExists: it is never overwritten.
//
// The bytes go to <file>.part, renamed to the file once they add up to
// the video's size (Content-Range, else Content-Length; else
// ErrWrongSize). A .part left by an earlier download that was cut off or
// cancelled is resumed (the user, 2026-11-30: "add it san_streamtape too",
// with san_mixdrop's picks, where he chose "3a": resume with a Range
// request): the video's link is read fresh from the player's page and its
// get_video link (it is bound to the IP address and expires), then asked
// from where the .part ends (Range: bytes=<size>-): 206 is added to it,
// 200 (the server ignored the Range) starts it over, and 416 means it is
// complete when its size is the video's. A connection that drops or
// stalls (WithStallTimeout) mid-way is resumed the same way, up to
// WithRetries times in a row with a growing wait. A video server that no
// connection opens to (a network that blocks *.tapecontent.net) is
// ErrUnreachable at once, its text naming the host: use a proxy or VPN
// (WithHTTPClient). Cancelling ctx stops the download and keeps the .part
// for a later call.
func (c *Client) Download(ctx context.Context, link, out string) (*Downloaded, error) {
	return c.download(ctx, link, out, nil)
}

// DownloadWithProgress is Download, telling on the channel it returns how
// far it is, by bytes, at most about four times a second.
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
//	for p := range d.DownloadWithProgress(ctx, link, out) {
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

// download is Download, giving report (when not nil) the percent saved.
func (c *Client) download(ctx context.Context, link, out string, report func(float64)) (*Downloaded, error) {
	code, origin, err := parseLink(link)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(out) {
		return nil, &kindError{msg: fmt.Sprintf("out %q must be an absolute path (a folder or a file)", out), kind: ErrBadPath}
	}
	p, err := c.player(ctx, code, origin)
	if err != nil {
		return nil, err
	}
	title := p.title
	if title == "" {
		title = code
	}
	path, err := target(out, title)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, &kindError{msg: fmt.Sprintf("%s is there already: it is not overwritten", path), kind: ErrExists}
	}
	part := path + ".part"
	size, resumed, err := c.fetch(ctx, code, origin, p, part, report)
	if err != nil {
		// A .part with no bytes (the video server never answered) has
		// nothing to resume: don't leave it behind.
		if fi, serr := os.Stat(part); serr == nil && fi.Size() == 0 {
			os.Remove(part)
		}
		return nil, err
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, &kindError{msg: fmt.Sprintf("%s appeared while downloading: it is not overwritten (the video is in %s)", path, part), kind: ErrExists}
	}
	if err := os.Rename(part, path); err != nil {
		return nil, fmt.Errorf("san_streamtape: the video is in %s, but naming it %s failed: %w", part, path, err)
	}
	return &Downloaded{Path: path, Title: title, Code: code, Bytes: size, Resumed: resumed}, nil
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
		return "", fmt.Errorf("san_streamtape: making the folder of %s: %w", path, err)
	}
	return path, nil
}

// nameMax is the most bytes of a file's name SafeName gives, before
// ".mp4".
const nameMax = 180

// SafeName makes title a file name Windows takes: < > : " / \ | ? * and
// control characters become spaces, runs of spaces one, no leading or
// trailing dots and spaces, a trailing ".mp4" dropped, Windows' device
// names (CON, NUL, COM1 ...) followed by "_", at most nameMax bytes; "video"
// when nothing is left.
func SafeName(title string) string {
	s := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`<>:"/\|?*`, r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, title)
	s = strings.Join(strings.Fields(s), " ")
	if strings.HasSuffix(strings.ToLower(s), ".mp4") {
		s = s[:len(s)-4]
	}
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
