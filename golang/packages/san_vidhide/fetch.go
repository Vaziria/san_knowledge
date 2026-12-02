package san_vidhide

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// errStalled cancels a segment request that got no bytes for the stall
// timeout.
var errStalled = errors.New("no bytes came")

// segmentAccept is the Accept of the segments' and key's requests,
// hls.js's.
const segmentAccept = "*/*"

// sidecar is <part>.json: what the .part holds, for a later call to resume
// at the next segment.
type sidecar struct {
	// Playlist is the media playlist's link without its token, for a
	// person reading it; Identity the hash of its segments (see identity).
	Playlist string `json:"playlist"`
	Identity string `json:"identity"`
	// Segments is how many the stream has; Done how many of the first ones
	// are whole (decrypted) in the .part, in its first Bytes bytes.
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
		return fmt.Errorf("san_vidhide: writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, sidecarPath(part)); err != nil {
		return fmt.Errorf("san_vidhide: writing %s: %w", sidecarPath(part), err)
	}
	return nil
}

// fetch saves s's segments, decrypted, into part, resuming at the next
// segment when part's sidecar says it holds the first ones of these same
// segments: the bytes kept from before. steps is the download's whole
// count of steps (the segments, and the remux after them when there is
// one).
func (c *Client) fetch(ctx context.Context, code, referer string, s *stream, part string, steps int, report func(float64)) (resumed int64, err error) {
	segs := s.media.all()
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, fmt.Errorf("san_vidhide: opening %s: %w", part, err)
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
		return 0, fmt.Errorf("san_vidhide: cutting %s: %w", part, err)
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
	keys := map[string][]byte{}
	ts := s.media.init == nil
	for i := sc.Done; i < len(segs); i++ {
		data, err := c.save(ctx, segs[i], referer, keys, ts, func(got, size int64) {
			if size > 0 {
				tick(float64(i)+min(float64(got)/float64(size), 0.999), false)
			}
		})
		if err == nil {
			if _, err = f.WriteAt(data, sc.Bytes); err != nil {
				err = fmt.Errorf("san_vidhide: writing %s: %w", part, err)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return 0, fmt.Errorf("san_vidhide: the download of %s stopped after %d of %d segments, kept in %s for a later call: %w", code, sc.Done, len(segs), part, context.Cause(ctx))
			}
			return 0, fmt.Errorf("san_vidhide: the download of %s failed at segment %d of %d (the %d before it are kept in %s): %w", code, i+1, len(segs), sc.Done, part, err)
		}
		sc.Done, sc.Bytes = i+1, sc.Bytes+int64(len(data))
		if err := sc.write(part); err != nil {
			return 0, err
		}
		tick(float64(sc.Done), sc.Done == len(segs))
	}
	return resumed, nil
}

// save fetches one segment and decrypts it with its key (fetched once per
// download into keys): its plain bytes. A segment that does not decrypt,
// or is no MPEG-TS when ts says the stream is, is asked again (and its key
// too) up to c.retries times.
func (c *Client) save(ctx context.Context, seg segment, referer string, keys map[string][]byte, ts bool, tick func(got, size int64)) ([]byte, error) {
	wait := c.wait
	for fails := 0; ; fails++ {
		if fails > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			wait = min(max(wait*2, time.Millisecond), time.Minute)
		}
		data, err := c.segment(ctx, seg.uri, referer, tick)
		if err != nil {
			return nil, err
		}
		plain := data
		if seg.key != nil {
			k, ok := keys[seg.key.uri]
			if !ok {
				if k, err = c.key(ctx, seg.key.uri, referer); err != nil {
					return nil, err
				}
				keys[seg.key.uri] = k
			}
			if plain, err = decrypt(data, k, ivOf(seg)); err != nil {
				err = &kindError{msg: fmt.Sprintf("segment %s did not decrypt with its key %s: %v", redact(seg.uri), redact(seg.key.uri), err), kind: ErrDecrypt}
			}
		}
		if err == nil && ts && seg.seq >= 0 {
			// hls4's segments come disguised as PNG images: take the
			// MPEG-TS out of them (unwrapTS).
			if ps := unwrapTS(plain); ps != nil {
				plain = ps
			}
		}
		if err == nil && ts && seg.seq >= 0 && (len(plain) == 0 || plain[0] != 0x47) {
			how := "is no MPEG-TS"
			if seg.key != nil {
				how = "decrypted to no MPEG-TS (a wrong key or IV)"
			}
			err = &kindError{msg: fmt.Sprintf("segment %s %s: it starts %q", redact(seg.uri), how, bytes.TrimSpace(plain[:min(len(plain), 16)])), kind: ErrDecrypt}
		}
		if err == nil {
			return plain, nil
		}
		if fails >= c.retries {
			return nil, fmt.Errorf("%w (%d tries)", err, fails+1)
		}
		if seg.key != nil {
			delete(keys, seg.key.uri) // the key may have changed: ask it again
		}
	}
}

// key GETs an AES-128 key: 16 bytes. A key that does not load is asked
// again up to c.retries times in a row; 404 is ErrNotFound.
func (c *Client) key(ctx context.Context, link, referer string) ([]byte, error) {
	wait := c.wait
	var lastErr error
	for fails := 0; fails <= c.retries; fails++ {
		if fails > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			wait = min(max(wait*2, time.Millisecond), time.Minute)
		}
		body, status, _, err := c.page(ctx, link, segmentAccept, referer)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			lastErr = &kindError{msg: fmt.Sprintf("the key %s did not load: %v", redact(link), err), kind: ErrUnreachable, err: err}
			continue
		case status == http.StatusNotFound || status == http.StatusGone:
			return nil, &kindError{msg: fmt.Sprintf("the key %s is not there (%d)", redact(link), status), kind: ErrNotFound}
		case status != http.StatusOK:
			lastErr = &kindError{msg: fmt.Sprintf("the key %s answered %d %s", redact(link), status, http.StatusText(status)), kind: ErrUnreachable}
			continue
		case len(body) != 16:
			lastErr = &kindError{msg: fmt.Sprintf("the key %s is %d bytes, not 16", redact(link), len(body)), kind: ErrWrongSize}
			continue
		}
		return body, nil
	}
	return nil, fmt.Errorf("%w (%d tries)", lastErr, c.retries+1)
}

// segment GETs one segment whole, asking again from where it broke (Range)
// after a dropped or stalled connection, up to c.retries times in a row
// without new bytes.
func (c *Client) segment(ctx context.Context, link, referer string, tick func(got, size int64)) ([]byte, error) {
	var buf []byte
	wait := c.wait
	fails := 0
	for {
		before := len(buf)
		var again bool
		var err error
		buf, again, err = c.segmentTry(ctx, link, referer, buf, tick)
		if err == nil {
			return buf, nil
		}
		if ctx.Err() != nil || !again {
			return nil, err
		}
		if len(buf) > before {
			fails, wait = 0, c.wait
		}
		fails++
		if fails > c.retries {
			return nil, fmt.Errorf("segment %s failed %d times in a row: %w", redact(link), fails, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(max(wait*2, time.Millisecond), time.Minute)
	}
}

// segmentTry asks for what of the segment buf lacks and adds it: buf as it
// is now, and whether asking again may help.
func (c *Client) segmentTry(ctx context.Context, link, referer string, buf []byte, tick func(got, size int64)) ([]byte, bool, error) {
	actx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	got := int64(len(buf))
	rng := ""
	if got > 0 {
		rng = fmt.Sprintf("bytes=%d-", got)
	}
	res, err := c.get(actx, link, segmentAccept, rng, referer)
	if err != nil {
		return buf, true, bare(err)
	}
	defer res.Body.Close()
	size := int64(-1)
	switch st := res.StatusCode; {
	case st == http.StatusPartialContent && got > 0:
		start, total, ok := contentRange(res.Header.Get("Content-Range"))
		if !ok || start != got {
			// Not where it broke off: ask for the whole segment again.
			return buf[:0], true, fmt.Errorf("segment %s answered %s with Content-Range %q", redact(link), rng, res.Header.Get("Content-Range"))
		}
		size = total
	case st == http.StatusOK, st == http.StatusPartialContent:
		// The whole segment (the server ignored the Range).
		buf, size = buf[:0], res.ContentLength
		if st == http.StatusPartialContent {
			if _, total, ok := contentRange(res.Header.Get("Content-Range")); ok {
				size = total
			}
		}
	case st == http.StatusRequestedRangeNotSatisfiable && got > 0:
		if _, total, ok := contentRange(res.Header.Get("Content-Range")); ok && total == got {
			return buf, false, nil
		}
		return buf[:0], true, fmt.Errorf("segment %s answered 416 to %s", redact(link), rng)
	case st == http.StatusNotFound || st == http.StatusGone:
		return buf, false, &kindError{msg: fmt.Sprintf("segment %s is not there (%d)", redact(res.Request.URL.String()), st), kind: ErrNotFound}
	default:
		again := st >= 500 || st == http.StatusForbidden || st == http.StatusTooManyRequests || st == http.StatusRequestTimeout
		return buf, again, fmt.Errorf("segment %s answered %d %s", redact(res.Request.URL.String()), st, http.StatusText(st))
	}
	if size > SegmentMax {
		return buf[:0], false, fmt.Errorf("segment %s is %d bytes, over %d", redact(link), size, SegmentMax)
	}
	stall := time.AfterFunc(c.stall, func() { cancel(errStalled) })
	defer stall.Stop()
	chunk := make([]byte, 64<<10)
	for {
		n, rerr := res.Body.Read(chunk)
		if n > 0 {
			stall.Reset(c.stall)
			if (size >= 0 && int64(len(buf)+n) > size) || len(buf)+n > SegmentMax {
				return buf[:0], true, &kindError{msg: fmt.Sprintf("segment %s sent more than its %d bytes", redact(link), size), kind: ErrWrongSize}
			}
			buf = append(buf, chunk[:n]...)
			tick(int64(len(buf)), size)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(context.Cause(actx), errStalled) {
				return buf, true, fmt.Errorf("segment %s sent no bytes for %s at %d bytes", redact(link), c.stall, len(buf))
			}
			return buf, true, fmt.Errorf("segment %s broke off at %d bytes: %w", redact(link), len(buf), rerr)
		}
	}
	if size >= 0 && int64(len(buf)) < size {
		return buf, true, &kindError{msg: fmt.Sprintf("segment %s ended at %d of its %d bytes", redact(link), len(buf), size), kind: ErrWrongSize}
	}
	if len(buf) == 0 {
		return buf, true, fmt.Errorf("segment %s came empty", redact(link))
	}
	return buf, false, nil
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
			return fmt.Errorf("san_vidhide: the video is in %s, but naming it %s failed: %w", pl.part, pl.final, err)
		}
		return nil
	}
	if err := c.remux(ctx, pl.ffmpeg, pl.part, pl.final); err != nil {
		os.Remove(pl.final)
		if ctx.Err() != nil {
			return fmt.Errorf("san_vidhide: putting the stream in %s stopped (the segments are kept in %s): %w", pl.final, pl.part, context.Cause(ctx))
		}
		return fmt.Errorf("san_vidhide: ffmpeg could not put the stream in %s (the segments are kept in %s): %w", pl.final, pl.part, err)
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
