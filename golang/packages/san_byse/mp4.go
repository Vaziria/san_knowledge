package san_byse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// videoAccept is the Accept of an MP4's requests, a browser's for a
// <video>.
const videoAccept = "video/webm,video/ogg,video/*;q=0.9,application/ogg;q=0.7,audio/*;q=0.6,*/*;q=0.5"

// fetchMP4 saves v's MP4 source into part, resuming what part holds, and
// trying again (with a fresh link from the API) after a dropped
// connection: the file's size and how many of its bytes were there before.
func (c *Client) fetchMP4(ctx context.Context, v *video, origin, part string, report func(float64)) (size, resumed int64, err error) {
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, 0, fmt.Errorf("san_byse: opening %s: %w", part, err)
	}
	defer f.Close()
	if resumed, err = f.Seek(0, io.SeekEnd); err != nil {
		return 0, 0, fmt.Errorf("san_byse: reading %s: %w", part, err)
	}
	var last time.Time
	tick := func(done, total int64) {
		if report == nil || total <= 0 {
			return
		}
		if now := time.Now(); last.IsZero() || now.Sub(last) >= c.every {
			last = now
			report(float64(done) * 100 / float64(total))
		}
	}
	stopped := func() error {
		have, _ := f.Seek(0, io.SeekEnd)
		return fmt.Errorf("san_byse: the download of %s stopped with %d bytes kept in %s for a later call: %w", v.code, have, part, context.Cause(ctx))
	}
	link := v.src.URL
	wait := c.wait
	var lastErr error
	for try := 0; ; try++ {
		if try > 0 {
			if try > c.retries {
				return 0, 0, fmt.Errorf("san_byse: the download of %s failed after %d tries (what came is kept in %s): %w", v.code, try, part, lastErr)
			}
			select {
			case <-ctx.Done():
				return 0, 0, stopped()
			case <-time.After(wait):
			}
			wait = min(max(wait*2, time.Millisecond), time.Minute)
			// A fresh link: the old one may have expired.
			nv, err := c.video(ctx, v.code, origin)
			if ctx.Err() != nil {
				return 0, 0, stopped()
			}
			if errors.Is(err, ErrNotFound) {
				return 0, 0, err
			}
			if err != nil {
				lastErr = err
				continue
			}
			if !nv.src.hls() {
				link = nv.src.URL
			}
		}
		start, again, err := c.transfer(ctx, link, f, tick)
		if start >= 0 {
			resumed = min(resumed, start)
		}
		if err == nil {
			size, _ := f.Seek(0, io.SeekEnd)
			return size, resumed, nil
		}
		if ctx.Err() != nil {
			return 0, 0, stopped()
		}
		if !again {
			if errors.Is(err, ErrWrongSize) {
				f.Close()
				os.Remove(part)
			}
			return 0, 0, err
		}
		lastErr = err
	}
}

// transfer asks the MP4 for what f lacks (Range: bytes=<f's size>-) and
// writes it to f: start is the offset its answer began at (-1 when none
// came), again whether trying again may help.
func (c *Client) transfer(ctx context.Context, link string, f *os.File, tick func(done, total int64)) (start int64, again bool, err error) {
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return -1, false, err
	}
	actx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	rng := ""
	if have > 0 {
		rng = fmt.Sprintf("bytes=%d-", have)
	}
	res, err := c.get(actx, link, videoAccept, rng, Home+"/")
	if err != nil {
		return -1, true, err
	}
	defer res.Body.Close()
	cr := res.Header.Get("Content-Range")
	total := int64(-1)
	switch st := res.StatusCode; {
	case st == http.StatusPartialContent:
		s, t, ok := contentRange(cr)
		if !ok || s < 0 || s > have {
			return -1, true, fmt.Errorf("the MP4 answered %s with Content-Range %q", rng, cr)
		}
		start, total = s, t
	case st == http.StatusOK:
		// No Range asked, or the server ignored it: the whole file.
		start, total = 0, res.ContentLength
	case st == http.StatusRequestedRangeNotSatisfiable:
		if _, t, ok := contentRange(cr); ok && t == have && have > 0 {
			tick(have, have)
			return have, false, nil // complete already
		}
		// What part holds is not this video's beginning: start over.
		if err := f.Truncate(0); err != nil {
			return -1, false, err
		}
		return 0, true, fmt.Errorf("the MP4 answered %d to %s (Content-Range %q): starting over", st, rng, cr)
	case st == http.StatusNotFound || st == http.StatusGone:
		return -1, false, &kindError{msg: fmt.Sprintf("the MP4 %s is not there (%d)", redact(res.Request.URL.String()), st), kind: ErrNotFound}
	default:
		again := st >= 500 || st == http.StatusForbidden || st == http.StatusTooManyRequests || st == http.StatusRequestTimeout
		return -1, again, fmt.Errorf("the MP4 answered %d %s", st, http.StatusText(st))
	}
	if err := f.Truncate(start); err != nil {
		return -1, false, err
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return -1, false, err
	}
	done := start
	tick(done, total)
	stall := time.AfterFunc(c.stall, func() { cancel(errStalled) })
	defer stall.Stop()
	buf := make([]byte, 64<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			stall.Reset(c.stall)
			if total >= 0 && done+int64(n) > total {
				return start, false, &kindError{msg: fmt.Sprintf("the MP4 sent more than its %d bytes", total), kind: ErrWrongSize}
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return start, false, fmt.Errorf("san_byse: writing %s: %w", f.Name(), err)
			}
			done += int64(n)
			tick(done, total)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(context.Cause(actx), errStalled) {
				return start, true, fmt.Errorf("the MP4 sent no bytes for %s at %d bytes", c.stall, done)
			}
			return start, true, fmt.Errorf("the MP4's answer broke off at %d bytes: %w", done, rerr)
		}
	}
	if total >= 0 && done < total {
		return start, true, &kindError{msg: fmt.Sprintf("the MP4's answer ended at %d of its %d bytes", done, total), kind: ErrWrongSize}
	}
	return start, false, nil
}
