package san_avtub

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// GetWithRetry's backoff: after a failed try it waits retryBase, then twice as long each
// time, at most retryCap, for up to retryMax more tries (1s 2s 4s 8s 16s: ~31s in all).
const (
	retryMax  = 5
	retryBase = time.Second
	retryCap  = 30 * time.Second
)

// GetWithRetry GETs link, trying again with backoff when the request fails (no answer) or
// the server answers 5xx or 429 Too Many Requests. Another status than 200 is an error at
// once: a 404 will not come right by waiting. The caller closes the answer's body.
func GetWithRetry(ctx context.Context, link string) (*http.Response, error) {
	wait := retryBase

	for try := 0; ; try++ {
		res, err := get(ctx, link)
		if err == nil {
			if res.StatusCode == http.StatusOK {
				return res, nil
			}

			// Read a little of the body so the connection can be reused, then drop it.
			io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()

			err = fmt.Errorf("GET %s: %s", link, res.Status)
			if !retryable(res.StatusCode) {
				return nil, err
			}
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		if try == retryMax {
			return nil, fmt.Errorf("%w (gave up after %d tries)", err, try+1)
		}

		slog.Warn("retrying", "link", link, "err", err, "wait", wait, "try", try+2)

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}

		wait = min(wait*2, retryCap)
	}
}

func get(ctx context.Context, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}

	return http.DefaultClient.Do(req)
}

// retryable says whether waiting may help: the server's own trouble (5xx), or it asking
// us to slow down (429).
func retryable(status int) bool {
	return status >= 500 || status == http.StatusTooManyRequests
}
