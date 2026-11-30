package san_mixdrop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// errStalled cancels a video request that got no bytes for the stall
// timeout.
var errStalled = errors.New("no bytes came")

// fetch saves the video p names into part, resuming what part holds, and
// trying again (with a fresh link) after a dropped connection: the file's
// size and how many of its bytes were there before.
func (c *Client) fetch(ctx context.Context, code string, p *player, part string, report func(float64)) (size, resumed int64, err error) {
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, 0, fmt.Errorf("san_mixdrop: opening %s: %w", part, err)
	}
	defer f.Close()
	if resumed, err = f.Seek(0, io.SeekEnd); err != nil {
		return 0, 0, fmt.Errorf("san_mixdrop: reading %s: %w", part, err)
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
		return fmt.Errorf("san_mixdrop: the download of %s stopped with %d bytes kept in %s for a later call: %w", code, have, part, context.Cause(ctx))
	}
	wait := c.wait
	var lastErr error
	for try := 0; ; try++ {
		if try > 0 {
			if try > c.retries {
				return 0, 0, fmt.Errorf("san_mixdrop: the download of %s failed after %d tries (what came is kept in %s): %w", code, try, part, lastErr)
			}
			select {
			case <-ctx.Done():
				return 0, 0, stopped()
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			// A fresh link: the old one may have expired.
			np, err := c.player(ctx, code)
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
			p = np
		}
		start, again, err := c.transfer(ctx, p.video, f, tick)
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

// transfer asks the video for what f lacks (Range: bytes=<f's size>-) and
// writes it to f: start is the offset its answer began at (-1 when none
// came), again whether trying again may help.
func (c *Client) transfer(ctx context.Context, video string, f *os.File, tick func(done, total int64)) (start int64, again bool, err error) {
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
	res, err := c.get(actx, video, videoAccept, rng)
	if err != nil {
		return -1, true, err
	}
	defer res.Body.Close()
	cr := res.Header.Get("Content-Range")
	total := int64(-1)
	switch st := res.StatusCode; {
	case st == http.StatusPartialContent:
		s, _, t, ok := parseContentRange(cr)
		if !ok || s < 0 || s > have {
			return -1, true, fmt.Errorf("the video answered %s with Content-Range %q", rng, cr)
		}
		start, total = s, t
	case st == http.StatusOK:
		// No Range asked, or the server ignored it: the whole file.
		start, total = 0, res.ContentLength
	case st == http.StatusRequestedRangeNotSatisfiable:
		if _, _, t, ok := parseContentRange(cr); ok && t == have && have > 0 {
			tick(have, have)
			return have, false, nil // complete already
		}
		// What part holds is not this video's beginning: start over.
		if err := f.Truncate(0); err != nil {
			return -1, false, err
		}
		return 0, true, fmt.Errorf("the video answered %d to %s (Content-Range %q): starting over", st, rng, cr)
	case st == http.StatusNotFound || st == http.StatusGone:
		return -1, false, &kindError{msg: fmt.Sprintf("the video's file %s is not there (%d)", res.Request.URL.Redacted(), st), kind: ErrNotFound}
	default:
		again := st >= 500 || st == http.StatusForbidden || st == http.StatusTooManyRequests || st == http.StatusRequestTimeout
		return -1, again, fmt.Errorf("the video answered %d %s", st, http.StatusText(st))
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
				return start, false, &kindError{msg: fmt.Sprintf("the video sent more than its %d bytes", total), kind: ErrWrongSize}
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return start, false, fmt.Errorf("san_mixdrop: writing %s: %w", f.Name(), err)
			}
			done += int64(n)
			tick(done, total)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(context.Cause(actx), errStalled) {
				return start, true, fmt.Errorf("the video sent no bytes for %s at %d bytes", c.stall, done)
			}
			return start, true, fmt.Errorf("the video's answer broke off at %d bytes: %w", done, rerr)
		}
	}
	if total >= 0 && done < total {
		return start, true, &kindError{msg: fmt.Sprintf("the video's answer ended at %d of its %d bytes", done, total), kind: ErrWrongSize}
	}
	return start, false, nil
}
