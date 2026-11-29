package san_vidara

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // the size of a JPEG thumbnail
	_ "image/png"
	"io"
	"net/http"
	"net/url"
)

// Picture is a downloaded thumbnail.
type Picture struct {
	Data []byte
	// Width and Height are its size when it is a JPEG or PNG, else 0.
	Width, Height int
}

// Thumbnail downloads the picture at link (Metadata's ThumbnailURL), with
// referer as its Referer (Metadata's ThumbnailReferer; "" for none). A
// picture that is not there is ErrNotFound ("Vidara names the thumbnail
// <link>, which is not there (404)"); one over the client's limit
// ErrTooLarge. What kind of picture it is (JPEG, PNG, WebP) is the
// caller's to check.
func (c *Client) Thumbnail(ctx context.Context, link, referer string) (*Picture, error) {
	data, status, _, err := c.get(ctx, link, "image/avif,image/webp,image/apng,image/*,*/*;q=0.8", referer, c.thumbMax)
	switch {
	case errors.Is(err, ErrTooLarge):
		return nil, &kindError{fmt.Sprintf("the thumbnail %s is over %d bytes", link, c.thumbMax), ErrTooLarge}
	case err != nil:
		return nil, fmt.Errorf("could not load the thumbnail: %w", err)
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{fmt.Sprintf("Vidara names the thumbnail %s, which is not there (%d)", link, status), ErrNotFound}
	case status != http.StatusOK:
		return nil, fmt.Errorf("the thumbnail %s: Vidara's image server answered %d %s", link, status, http.StatusText(status))
	}
	p := &Picture{Data: data}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		p.Width, p.Height = cfg.Width, cfg.Height
	}
	return p, nil
}

// get GETs raw as a browser would, with accept and the referer (when
// given).
func (c *Client) get(ctx context.Context, raw, accept, referer string, max int64) (body []byte, status int, final *url.URL, err error) {
	hdr := map[string]string{"Accept": accept}
	if referer != "" {
		hdr["Referer"] = referer
	}
	return c.do(ctx, http.MethodGet, raw, nil, hdr, max)
}

// do sends a request as a browser would, with the headers in hdr and body
// (when given), and reads up to max bytes of a 200 answer (more is
// ErrTooLarge). Another status is given back with no body; final is the
// link the answer came from, after redirects.
func (c *Client) do(ctx context.Context, method, raw string, body []byte, hdr map[string]string, max int64) (data []byte, status int, final *url.URL, err error) {
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, in)
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,id;q=0.8")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	defer res.Body.Close()
	final = req.URL
	if res.Request != nil {
		final = res.Request.URL
	}
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return nil, res.StatusCode, final, nil
	}
	if res.ContentLength > max {
		return nil, res.StatusCode, final, ErrTooLarge
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, res.StatusCode, final, fmt.Errorf("%s %s: %w", method, raw, err)
	}
	if int64(len(data)) > max {
		return nil, res.StatusCode, final, ErrTooLarge
	}
	return data, res.StatusCode, final, nil
}
