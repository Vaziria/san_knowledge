package vidara

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wargasipil/san_remote/hls"
)

// Downloaded is a video Download saved.
type Downloaded struct {
	Path  string
	Title string
	Code  string
	// Stream is the stream that was saved: "1280x720, 3.0 Mbps".
	Stream string
	Bytes  int64
}

// Download saves the video that link names, through Vidara's own player. It
// opens the video's page, then the player that page embeds (on another
// host), and fetches the player's HLS stream in that tab, segment by
// segment, the best stream when there are several. Vidara streams its own
// encoding of the video (720p for a 720p upload), not the uploaded file.
//
// out is the file to write, or a folder, or "" for the current folder; in a
// folder the file is named after the video's title. An existing file is not
// overwritten. MPEG-TS segments are put in an .mp4 with ffmpeg when it is on
// PATH, and kept as .ts otherwise. It reads in a background tab.
func (s *Service) Download(ctx context.Context, browser, link, out string) (*Downloaded, error) {
	return s.DownloadProgress(ctx, browser, link, out, nil)
}

// Progress is told how far a download is: done of total steps, and the
// bytes saved so far. The steps are the stream's init segment (when it has
// one), each media segment, and the ffmpeg remux into an .mp4 (when there is
// one), so done == total comes only once the file is in place. It is called
// in the download's own goroutine, first with done 0 once the stream's
// segments are known, then after each step; a slow one slows the download.
type Progress func(done, total int, bytes int64)

// DownloadProgress is Download, telling progress (which may be nil) how far
// it is.
func (s *Service) DownloadProgress(ctx context.Context, browser, link, out string, progress Progress) (*Downloaded, error) {
	code, err := Code(link)
	if err != nil {
		return nil, err
	}
	done, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	t, err := s.open(ctx, browser, "/v/"+code, false)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	d, err := t.download(ctx, code, out, progress)
	return d, t.Fail(err)
}

func (t *session) download(ctx context.Context, code, out string, progress Progress) (*Downloaded, error) {
	t.Log("opening the video's page")
	var pl *struct {
		Src   string `json:"src"`
		Title string `json:"title"`
	}
	if err := t.Until(ctx, "the video's player", 30*time.Second, func() (bool, error) {
		if err := t.Call(ctx, &pl, "player", code); err != nil || pl != nil {
			return pl != nil, err
		}
		var gone bool
		if err := t.Call(ctx, &gone, "gone"); err != nil {
			return false, err
		}
		if gone {
			return false, fmt.Errorf("%w: the page of %s says the video is not there", ErrNoMatch, code)
		}
		return false, nil
	}); err != nil {
		return nil, err
	}
	d := &Downloaded{Title: pl.Title, Code: code}
	path, err := outPath(out, d.Title, code)
	if err != nil {
		return nil, err
	}
	if err := t.Look(ctx, 2*time.Second); err != nil {
		return nil, err
	}

	t.Log("opening its player")
	if err := t.Navigate(ctx, pl.Src); err != nil {
		return nil, err
	}
	var master string
	if err := t.Until(ctx, "the player's stream", 30*time.Second, func() (bool, error) {
		err := t.Call(ctx, &master, "stream")
		return master != "", err
	}); err != nil {
		return nil, err
	}
	var text string
	if err := t.Call(ctx, &text, "playlist", master); err != nil {
		return nil, err
	}
	media, streams := master, parseMaster(master, text)
	if len(streams) > 0 {
		best := streams[0]
		media, d.Stream = best.URI, best.String()
		if err := t.Call(ctx, &text, "playlist", media); err != nil {
			return nil, err
		}
	}
	segs, err := parseMedia(media, text)
	if err != nil {
		return nil, err
	}
	if len(segs.Segments) == 0 {
		return nil, fmt.Errorf("%w: the stream %s has no segments", ErrPage, media)
	}

	t.Log(fmt.Sprintf("saving %d segments of %s", len(segs.Segments), d.Stream))
	part := path + ".part"
	f, err := os.Create(part)
	if err != nil {
		return nil, err
	}
	defer os.Remove(part)
	total, done := len(segs.Segments), 0
	if segs.Init != "" {
		total++
	}
	remux := remuxes(path, segs.Init != "")
	if remux {
		total++
	}
	step := func() {
		if progress != nil {
			progress(done, total, d.Bytes)
		}
	}
	step()
	if segs.Init != "" {
		n, err := t.segment(ctx, f, "init", segs.Init)
		if err != nil {
			f.Close()
			return nil, err
		}
		d.Bytes += n
		done++
		step()
	}
	logged := 0
	for i, u := range segs.Segments {
		n, err := t.segment(ctx, f, strconv.Itoa(i), u)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("segment %d of %d: %w", i+1, len(segs.Segments), err)
		}
		d.Bytes += n
		done++
		step()
		if pct := (i + 1) * 100 / len(segs.Segments); pct >= logged+10 && i+1 < len(segs.Segments) {
			logged = pct / 10 * 10
			t.Log(fmt.Sprintf("saved %d%% (%s)", pct, size(d.Bytes)))
		}
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if d.Path, err = finish(ctx, part, path, segs.Init != ""); err != nil {
		return nil, err
	}
	if remux {
		done++
		step()
	}
	return d, nil
}

// segment fetches one segment in the page and writes it to w, whole or not
// at all. A failed fetch is tried twice more.
func (t *session) segment(ctx context.Context, w *os.File, id, u string) (int64, error) {
	var err error
	for try := range 3 {
		if try > 0 {
			t.Log(fmt.Sprintf("trying the segment again: %v", err))
		}
		var b []byte
		if b, err = t.fetch(ctx, id, u); err == nil {
			_, err = w.Write(b)
			return int64(len(b)), err
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
	}
	return 0, err
}

func (t *session) fetch(ctx context.Context, id, u string) ([]byte, error) {
	var n int
	if err := t.CallFor(ctx, 2*time.Minute, &n, "load", id, u); err != nil {
		return nil, err
	}
	defer t.Call(ctx, nil, "drop", id)
	var b bytes.Buffer
	for from := 0; from < n; from += piece {
		var b64 string
		if err := t.Call(ctx, &b64, "piece", id, from, min(from+piece, n)); err != nil {
			return nil, err
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, err
		}
		b.Write(raw)
	}
	if b.Len() != n {
		return nil, fmt.Errorf("vidara: got %d of the segment's %d bytes", b.Len(), n)
	}
	return b.Bytes(), nil
}

// outPath is where Download writes: out as a file, or, when out is a folder
// (one that is there, or a path ending in a separator) or "", the video's
// title in it. It must not exist yet. The folders it is in are made when
// they are missing.
func outPath(out, title, code string) (string, error) {
	name := FileName(title, code) + ".mp4"
	path := out
	fi, err := os.Stat(out)
	if out == "" || (err == nil && fi.IsDir()) || os.IsPathSeparator(out[len(out)-1]) {
		path = filepath.Join(out, name)
	}
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("vidara: %s exists already; give another out", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("vidara: cannot make the folder for %s: %w", path, err)
	}
	return path, nil
}

// remuxes says whether finish puts the stream into path with ffmpeg: an
// MPEG-TS stream, path not a .ts, and ffmpeg on PATH.
func remuxes(path string, mp4 bool) bool {
	_, err := exec.LookPath("ffmpeg")
	return !mp4 && !strings.EqualFold(filepath.Ext(path), ".ts") && err == nil
}

// finish moves the saved segments to path. Fragmented MP4 is an .mp4 as it
// is; MPEG-TS is remuxed into path with ffmpeg, without re-encoding, unless
// path is a .ts or ffmpeg is missing, when it is kept as a .ts.
func finish(ctx context.Context, part, path string, mp4 bool) (string, error) {
	ts := strings.EqualFold(filepath.Ext(path), ".ts")
	ffmpeg, lookErr := exec.LookPath("ffmpeg")
	if mp4 || ts || lookErr != nil {
		if !mp4 && !ts {
			path = strings.TrimSuffix(path, filepath.Ext(path)) + ".ts"
			if _, err := os.Stat(path); err == nil {
				return "", fmt.Errorf("vidara: %s exists already; give another out", path)
			}
		}
		return path, os.Rename(part, path)
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "mpegts", "-i", part, "-c", "copy", "-movflags", "+faststart", path)
	if b, err := cmd.CombinedOutput(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("vidara: ffmpeg could not put the stream in %s: %v: %s", path, err, bytes.TrimSpace(b))
	}
	return path, nil
}

// parseMaster reads the streams of an HLS master playlist (the shared
// parser, package hls), the best first: the most bits a second, as the
// download has always picked.
func parseMaster(base, text string) []hls.Stream {
	s := hls.ParseMaster(base, text)
	hls.SortByBandwidth(s)
	return s
}

// parseMedia reads an HLS media playlist. An encrypted stream is refused.
func parseMedia(base, text string) (hls.Media, error) {
	m := hls.ParseMedia(base, text)
	if m.Encryption != "" {
		return m, fmt.Errorf("vidara: the stream is encrypted (%s), which the tool does not save", m.Encryption)
	}
	return m, nil
}
