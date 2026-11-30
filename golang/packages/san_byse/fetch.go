package san_byse

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// errStalled cancels a segment request that got no bytes for the stall
// timeout.
var errStalled = errors.New("no bytes came")

// segmentAccept is the Accept of the segments' requests, hls.js's.
const segmentAccept = "*/*"

// segmentsOf is what a download saves of s, in order: the init segment
// (fragmented MP4), then every media segment.
func segmentsOf(s *stream) []string {
	if s.media.Init != "" {
		return append([]string{s.media.Init}, s.media.Segments...)
	}
	return s.media.Segments
}

// identity names a stream's segments: a hash of their links without the
// query (a token may change between reads; the files do not).
func identity(segs []string) string {
	h := sha256.New()
	for _, s := range segs {
		if u, err := url.Parse(s); err == nil {
			u.RawQuery, u.Fragment = "", ""
			s = u.String()
		}
		io.WriteString(h, s+"\n")
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// sidecar is <part>.json: what the .part holds, for a later call to resume
// at the next segment.
type sidecar struct {
	// Playlist is the media playlist's link, for a person reading it;
	// Identity the hash of its segments' links (see identity).
	Playlist string `json:"playlist"`
	Identity string `json:"identity"`
	// Segments is how many the stream has; Done how many of the first ones
	// are whole in the .part, in its first Bytes bytes.
	Segments int   `json:"segments"`
	Done     int   `json:"done"`
	Bytes    int64 `json:"bytes"`
}

func sidecarPath(part string) string { return part + ".json" }

// readSidecar reads part's sidecar; nil when there is none or it is not
// readable.
func readSidecar(part string) *sidecar {
	b, err := os.ReadFile(sidecarPath(part))
	if err != nil {
		return nil
	}
	var sc sidecar
	if json.Unmarshal(b, &sc) != nil {
		return nil
	}
	return &sc
}

// write saves sc next to part, through a temporary file renamed over it,
// so a cut never leaves half a sidecar.
func (sc *sidecar) write(part string) error {
	b, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	tmp := sidecarPath(part) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("san_byse: writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, sidecarPath(part)); err != nil {
		return fmt.Errorf("san_byse: writing %s: %w", sidecarPath(part), err)
	}
	return nil
}

// fetch saves s's segments into part, resuming at the next segment when
// part's sidecar says it holds the first ones of these same segments:
// the bytes kept from before. steps is the download's whole count of
// steps (the segments, and the remux after them when there is one).
func (c *Client) fetch(ctx context.Context, code string, s *stream, part string, steps int, report func(float64)) (resumed int64, err error) {
	segs := segmentsOf(s)
	referer := Home + "/"
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, fmt.Errorf("san_byse: opening %s: %w", part, err)
	}
	defer f.Close()
	sc := &sidecar{Playlist: redact(s.url), Identity: identity(segs), Segments: len(segs)}
	if old := readSidecar(part); old != nil && old.Identity == sc.Identity && old.Segments == sc.Segments &&
		old.Done >= 0 && old.Done <= len(segs) && old.Bytes >= 0 {
		if fi, err := f.Stat(); err == nil && fi.Size() >= old.Bytes {
			sc.Done, sc.Bytes = old.Done, old.Bytes
		}
	}
	// Cut to the last whole segment: a segment cut mid-way is asked again.
	if err := f.Truncate(sc.Bytes); err != nil {
		return 0, fmt.Errorf("san_byse: cutting %s: %w", part, err)
	}
	if err := sc.write(part); err != nil {
		return 0, err
	}
	resumed = sc.Bytes
	var last time.Time
	tick := func(done float64, force bool) {
		if report == nil || steps <= 0 {
			return
		}
		if now := time.Now(); force || last.IsZero() || now.Sub(last) >= c.every {
			last = now
			report(done * 100 / float64(steps))
		}
	}
	tick(float64(sc.Done), true)
	ts := s.media.Init == ""
	for i := sc.Done; i < len(segs); i++ {
		n, err := c.segment(ctx, segs[i], referer, f, sc.Bytes, ts && i == 0, func(got, size int64) {
			if size > 0 {
				tick(float64(i)+min(float64(got)/float64(size), 0.999), false)
			}
		})
		if err != nil {
			if ctx.Err() != nil {
				return 0, fmt.Errorf("san_byse: the download of %s stopped after %d of %d segments, kept in %s for a later call: %w", code, sc.Done, len(segs), part, context.Cause(ctx))
			}
			return 0, fmt.Errorf("san_byse: the download of %s failed at segment %d of %d (the %d before it are kept in %s): %w", code, i+1, len(segs), sc.Done, part, err)
		}
		sc.Done, sc.Bytes = i+1, sc.Bytes+n
		if err := sc.write(part); err != nil {
			return 0, err
		}
		tick(float64(sc.Done), sc.Done == len(segs))
	}
	return resumed, nil
}

// segment saves one segment at offset at of f, asking again from where it
// broke (Range) after a dropped or stalled connection, up to c.retries
// times in a row without new bytes: the segment's size. sync says to check
// that it starts as MPEG-TS does (0x47), which an error page does not.
func (c *Client) segment(ctx context.Context, link, referer string, f *os.File, at int64, sync bool, tick func(got, size int64)) (int64, error) {
	var got int64
	wait := c.wait
	fails := 0
	for {
		before := got
		n, _, again, err := c.segmentTry(ctx, link, referer, f, at, got, sync, tick)
		got = n
		if err == nil {
			return got, nil
		}
		if ctx.Err() != nil || !again {
			return 0, err
		}
		if got > before {
			fails, wait = 0, c.wait
		}
		fails++
		if fails > c.retries {
			return 0, fmt.Errorf("segment %s failed %d times in a row: %w", redact(link), fails, err)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(max(wait*2, time.Millisecond), time.Minute)
	}
}

// segmentTry asks for what of the segment is not saved yet (got bytes are,
// at offset at of f) and writes it: how many of its bytes are saved now,
// its size when known (-1 else), and whether asking again may help.
func (c *Client) segmentTry(ctx context.Context, link, referer string, f *os.File, at, got int64, sync bool, tick func(got, size int64)) (saved, size int64, again bool, err error) {
	actx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	rng := ""
	if got > 0 {
		rng = fmt.Sprintf("bytes=%d-", got)
	}
	res, err := c.get(actx, link, segmentAccept, rng, referer)
	if err != nil {
		return got, -1, true, err
	}
	defer res.Body.Close()
	size = -1
	switch st := res.StatusCode; {
	case st == http.StatusPartialContent && got > 0:
		start, total, ok := contentRange(res.Header.Get("Content-Range"))
		if !ok || start != got {
			// Not where it broke off: ask for the whole segment again.
			return 0, -1, true, fmt.Errorf("segment %s answered %s with Content-Range %q", redact(link), rng, res.Header.Get("Content-Range"))
		}
		size = total
	case st == http.StatusOK, st == http.StatusPartialContent:
		// The whole segment (the server ignored the Range).
		got, size = 0, res.ContentLength
	case st == http.StatusRequestedRangeNotSatisfiable && got > 0:
		if _, total, ok := contentRange(res.Header.Get("Content-Range")); ok && total == got {
			return got, got, false, nil
		}
		return 0, -1, true, fmt.Errorf("segment %s answered 416 to %s", redact(link), rng)
	case st == http.StatusNotFound || st == http.StatusGone:
		return got, -1, false, &kindError{msg: fmt.Sprintf("segment %s is not there (%d)", redact(res.Request.URL.String()), st), kind: ErrNotFound}
	default:
		again := st >= 500 || st == http.StatusForbidden || st == http.StatusTooManyRequests || st == http.StatusRequestTimeout
		return got, -1, again, fmt.Errorf("segment %s answered %d %s", redact(res.Request.URL.String()), st, http.StatusText(st))
	}
	if err := f.Truncate(at + got); err != nil {
		return got, size, false, err
	}
	if _, err := f.Seek(at+got, io.SeekStart); err != nil {
		return got, size, false, err
	}
	stall := time.AfterFunc(c.stall, func() { cancel(errStalled) })
	defer stall.Stop()
	buf := make([]byte, 64<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			stall.Reset(c.stall)
			if sync && got == 0 && buf[0] != 0x47 {
				return 0, size, true, fmt.Errorf("segment %s is no MPEG-TS (it starts %q)", redact(link), bytes.TrimSpace(buf[:min(n, 16)]))
			}
			if size >= 0 && got+int64(n) > size {
				return 0, size, true, fmt.Errorf("segment %s sent more than its %d bytes", redact(link), size)
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return got, size, false, fmt.Errorf("san_byse: writing %s: %w", f.Name(), err)
			}
			got += int64(n)
			tick(got, size)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(context.Cause(actx), errStalled) {
				return got, size, true, fmt.Errorf("segment %s sent no bytes for %s at %d bytes", redact(link), c.stall, got)
			}
			return got, size, true, fmt.Errorf("segment %s broke off at %d bytes: %w", redact(link), got, rerr)
		}
	}
	if size >= 0 && got < size {
		return got, size, true, fmt.Errorf("segment %s ended at %d of its %d bytes", redact(link), got, size)
	}
	if got == 0 {
		return 0, size, true, fmt.Errorf("segment %s came empty", redact(link))
	}
	return got, size, false, nil
}

// contentRange reads "bytes <start>-<end>/<total>" (total -1 for "*") or
// "bytes */<total>" (start -1).
func contentRange(s string) (start, total int64, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(s), "bytes ")
	if !found {
		return 0, 0, false
	}
	rng, tot, found := strings.Cut(strings.TrimSpace(rest), "/")
	if !found {
		return 0, 0, false
	}
	total = -1
	if tot != "*" {
		var err error
		if total, err = strconv.ParseInt(tot, 10, 64); err != nil || total < 0 {
			return 0, 0, false
		}
	}
	if rng == "*" {
		return -1, total, true
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, false
	}
	start, err1 := strconv.ParseInt(a, 10, 64)
	end, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil || start < 0 || end < start || (total >= 0 && end >= total) {
		return 0, 0, false
	}
	return start, total, true
}

// finish turns the saved part into the final file: ffmpeg's remux when
// pl.ffmpeg is set, else a rename. A failed remux keeps the .part and its
// sidecar, so the next call only remuxes.
func (c *Client) finish(ctx context.Context, pl plan) error {
	if pl.ffmpeg == "" {
		if err := os.Rename(pl.part, pl.final); err != nil {
			return fmt.Errorf("san_byse: the video is in %s, but naming it %s failed: %w", pl.part, pl.final, err)
		}
		return nil
	}
	if err := c.remux(ctx, pl.ffmpeg, pl.part, pl.final); err != nil {
		os.Remove(pl.final)
		if ctx.Err() != nil {
			return fmt.Errorf("san_byse: putting the stream in %s stopped (the segments are kept in %s): %w", pl.final, pl.part, context.Cause(ctx))
		}
		return fmt.Errorf("san_byse: ffmpeg could not put the stream in %s (the segments are kept in %s): %w", pl.final, pl.part, err)
	}
	os.Remove(pl.part)
	return nil
}

// runFFmpeg puts the MPEG-TS in into out without re-encoding, as
// san_remote's Vidara download does.
func runFFmpeg(ctx context.Context, ffmpeg, in, out string) error {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-f", "mpegts", "-i", in, "-c", "copy", "-movflags", "+faststart", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, bytes.TrimSpace(b))
	}
	return nil
}
