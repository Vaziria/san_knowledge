package san_streamtape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// errStalled is a download connection that gave no bytes for the stall
// timeout.
var errStalled = errors.New("no bytes came")

// retryable is a failure that a new try (a fresh link, resumed) may get
// past: a dropped or stalled connection, a passing server error.
type retryable struct{ err error }

func (e *retryable) Error() string { return e.err.Error() }
func (e *retryable) Unwrap() error { return e.err }

// saving is a download's .part and where it is.
type saving struct {
	f         *os.File
	have      int64
	total     int64 // -1 until Streamtape says
	restarted bool
	// connected is a connection to the video server having opened in
	// this call: only then is one that cannot open tried again.
	connected bool
	report    func(float64)
	every     time.Duration
	last      time.Time
	reported  bool
}

// fetch saves the video into part, resuming what part holds, trying again
// (a fresh page and get_video link, resumed: the video's link is bound to
// the IP address and expires) after a failure that may pass, up to the
// client's retries in a row without new bytes. A video server that no
// connection opens to before any did is ErrUnreachable at once (a
// network that blocks it would only make every try wait for the connect
// timeout). It gives the file's size and how many bytes of it the
// earlier .part had.
func (c *Client) fetch(ctx context.Context, code, origin string, p *player, part string, report func(float64)) (size, resumed int64, err error) {
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, 0, fmt.Errorf("san_streamtape: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, 0, fmt.Errorf("san_streamtape: %w", err)
	}
	s := &saving{f: f, have: fi.Size(), total: -1, report: report, every: c.every}
	resumed = s.have
	fails, wait := 0, c.wait
	for {
		before := s.have
		var done bool
		if p == nil {
			p, err = c.player(ctx, code, origin)
		}
		if err == nil {
			done, err = c.try(ctx, p, s)
		}
		if done {
			break
		}
		p = nil
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		if errors.Is(err, ErrWrongSize) {
			f.Close()
			os.Remove(part)
			return 0, 0, err
		}
		var down *unreachableServer
		if errors.As(err, &down) && !s.connected {
			return 0, 0, err
		}
		var r *retryable
		if !errors.As(err, &r) && !errors.As(err, &down) && !errors.Is(err, ErrUnreachable) {
			return 0, 0, err
		}
		if s.have > before {
			fails, wait = 0, c.wait
		}
		if fails++; fails > c.retries {
			return 0, 0, fmt.Errorf("san_streamtape: gave up after %d tries in a row without new bytes (%d bytes are in %s): %w", fails, s.have, part, err)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return 0, 0, ctx.Err()
		case <-t.C:
		}
		wait = min(wait*2, time.Minute)
	}
	if s.total >= 0 && s.have != s.total {
		f.Close()
		os.Remove(part)
		return 0, 0, &kindError{msg: fmt.Sprintf("san_streamtape: saved %d bytes of a video of %d", s.have, s.total), kind: ErrWrongSize}
	}
	if s.restarted {
		resumed = 0
	}
	if err := f.Close(); err != nil {
		return 0, 0, fmt.Errorf("san_streamtape: %w", err)
	}
	return s.have, resumed, nil
}

// try asks the video from where the .part ends and saves what comes; done
// is the .part being the whole video.
func (c *Client) try(ctx context.Context, p *player, s *saving) (done bool, err error) {
	rctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	res, err := c.video(rctx, p, s.have, false)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		var down *unreachableServer
		if err := serverError(p.video, err); errors.As(err, &down) {
			return false, err
		}
		return false, &retryable{serverError(p.video, err)}
	}
	defer res.Body.Close()
	s.connected = true
	status := res.StatusCode
	switch {
	case status == http.StatusPartialContent:
		start, tot, ok := contentRange(res.Header.Get("Content-Range"))
		if !ok || start < 0 {
			return false, &kindError{msg: fmt.Sprintf("Streamtape's video answered 206 with Content-Range %q", res.Header.Get("Content-Range")), kind: ErrNoVideo}
		}
		if start != s.have {
			if start != 0 {
				return false, fmt.Errorf("san_streamtape: asked the video from byte %d, Streamtape sent it from %d", s.have, start)
			}
			if err := s.truncate(); err != nil {
				return false, err
			}
		}
		if err := s.setTotal(tot); err != nil {
			return false, err
		}
	case status == http.StatusOK:
		if s.have > 0 {
			if err := s.truncate(); err != nil {
				return false, err
			}
		}
		if err := s.setTotal(res.ContentLength); err != nil {
			return false, err
		}
	case status == http.StatusRequestedRangeNotSatisfiable:
		_, tot, ok := contentRange(res.Header.Get("Content-Range"))
		switch {
		case ok && tot == s.have:
			return true, s.setTotal(tot)
		case ok && tot >= 0 && tot < s.have:
			if err := s.truncate(); err != nil {
				return false, err
			}
			return false, &retryable{fmt.Errorf("the .part was bigger than the video (%d bytes): starting over", tot)}
		}
		return false, &kindError{msg: fmt.Sprintf("Streamtape's video has no bytes from %d on (416, Content-Range %q)", s.have, res.Header.Get("Content-Range")), kind: ErrWrongSize}
	case status == http.StatusNotFound || status == http.StatusGone:
		return false, &kindError{msg: fmt.Sprintf("Streamtape's video link is not there (%d)", status), kind: ErrNotFound}
	case status >= 300 && status < 400, status == http.StatusUnauthorized, status == http.StatusForbidden,
		status == http.StatusRequestTimeout, status == http.StatusTooManyRequests, status >= 500:
		return false, &retryable{fmt.Errorf("Streamtape's video answered %d %s", status, http.StatusText(status))}
	default:
		return false, &kindError{msg: fmt.Sprintf("Streamtape's video answered %d %s", status, http.StatusText(status)), kind: ErrNoVideo}
	}
	if _, err := s.f.Seek(s.have, io.SeekStart); err != nil {
		return false, fmt.Errorf("san_streamtape: %w", err)
	}
	s.progress(true)

	var stall *time.Timer
	if c.stall > 0 {
		stall = time.AfterFunc(c.stall, func() { cancel(errStalled) })
		defer stall.Stop()
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if stall != nil {
				stall.Reset(c.stall)
			}
			if s.total >= 0 && s.have+int64(n) > s.total {
				return false, &kindError{msg: fmt.Sprintf("san_streamtape: Streamtape sent more than the video's %d bytes", s.total), kind: ErrWrongSize}
			}
			if _, err := s.f.Write(buf[:n]); err != nil {
				return false, fmt.Errorf("san_streamtape: %w", err)
			}
			s.have += int64(n)
			s.progress(false)
		}
		switch {
		case rerr == io.EOF:
			if s.total >= 0 && s.have < s.total {
				return false, &retryable{fmt.Errorf("the connection ended at byte %d of %d", s.have, s.total)}
			}
			return true, nil
		case rerr != nil:
			if ctx.Err() == nil && errors.Is(context.Cause(rctx), errStalled) {
				return false, &retryable{fmt.Errorf("the connection gave no bytes for %s at byte %d", c.stall, s.have)}
			}
			return false, &retryable{fmt.Errorf("the connection dropped at byte %d: %w", s.have, rerr)}
		}
	}
}

// setTotal takes the video's size Streamtape gave (-1: none); a size other
// than an earlier try's is ErrWrongSize.
func (s *saving) setTotal(tot int64) error {
	if tot < 0 {
		return nil
	}
	if s.total >= 0 && tot != s.total {
		return &kindError{msg: fmt.Sprintf("san_streamtape: the video's size changed from %d to %d bytes between two tries", s.total, tot), kind: ErrWrongSize}
	}
	s.total = tot
	return nil
}

// truncate empties the .part to start over.
func (s *saving) truncate() error {
	if err := s.f.Truncate(0); err != nil {
		return fmt.Errorf("san_streamtape: %w", err)
	}
	s.have, s.restarted = 0, true
	return nil
}

// progress reports the percent saved: the first time always, then at most
// once per every.
func (s *saving) progress(first bool) {
	if s.report == nil || s.total <= 0 {
		return
	}
	now := time.Now()
	if s.reported && !first && now.Sub(s.last) < s.every {
		return
	}
	s.reported, s.last = true, now
	s.report(float64(s.have) * 100 / float64(s.total))
}
