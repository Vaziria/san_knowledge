package san_byse

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// apiVideo is Byse's GET /api/videos/<code> answer, the fields read (as
// on 2026-11-30).
type apiVideo struct {
	ID              int64       `json:"id"`
	Code            string      `json:"code"`
	Title           string      `json:"title"`
	Description     string      `json:"description"`
	DurationSeconds float64     `json:"duration_seconds"`
	CreatedAt       string      `json:"created_at"`
	OwnerLogin      string      `json:"owner_login"`
	PosterURL       string      `json:"poster_url"`
	PremiumOnly     bool        `json:"premium_only"`
	DownloadAllowed bool        `json:"download_allowed"`
	Processing      *processing `json:"processing"`
	Playback        *playback   `json:"playback"`
	// Error is the text of an error answer ({"error":"..."}).
	Error string `json:"error"`
}

// processing is the API's processing object while a video is encoded or
// moved: locked while there is nothing to play.
type processing struct {
	Locked   bool   `json:"locked"`
	Encoding *stage `json:"encoding"`
	Transfer *stage `json:"transfer"`
}

// stage is one processing step.
type stage struct {
	Stage         string  `json:"stage"`
	State         string  `json:"state"`
	Message       string  `json:"message"`
	Progress      float64 `json:"progress"`
	QueuePosition int     `json:"queue_position"`
	ETASeconds    float64 `json:"eta_seconds"`
	ErrorMessage  string  `json:"error_message"`
}

// String is the step as one line: "encoding running 42%: <message>".
func (s *stage) String() string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(s.Stage + " " + s.State))
	fmt.Fprintf(&b, " %.0f%%", s.Progress)
	if s.QueuePosition > 0 {
		fmt.Fprintf(&b, ", queue position %d", s.QueuePosition)
	}
	if s.ETASeconds > 0 {
		fmt.Fprintf(&b, ", about %s left", (time.Duration(s.ETASeconds) * time.Second).String())
	}
	if m := strings.TrimSpace(s.Message); m != "" {
		b.WriteString(": " + m)
	}
	if m := strings.TrimSpace(s.ErrorMessage); m != "" {
		b.WriteString(" (" + m + ")")
	}
	return b.String()
}

// playback is the API's encrypted playback object.
type playback struct {
	Algorithm string   `json:"algorithm"`
	IV        string   `json:"iv"`
	Payload   string   `json:"payload"`
	KeyParts  []string `json:"key_parts"`
	// Version picks the two key parts (see keyParts). The player reads it
	// only as a string, so another JSON type picks none, as there.
	Version   json.RawMessage `json:"version"`
	ExpiresAt string          `json:"expires_at"`
}

// played is the decrypted playback payload.
type played struct {
	Sources     []source `json:"sources"`
	PosterURL   string   `json:"poster_url"`
	GeneratedAt string   `json:"generated_at"`
	ExpiresAt   string   `json:"expires_at"`
}

// source is one stream of the payload.
type source struct {
	Quality     string `json:"quality"`
	Label       string `json:"label"`
	MimeType    string `json:"mime_type"`
	URL         string `json:"url"`
	BitrateKbps int    `json:"bitrate_kbps"`
	Height      int    `json:"height"`
	SizeBytes   int64  `json:"size_bytes"`
}

// hls says whether the source is an HLS playlist (by its type, else its
// link's .m3u8).
func (s source) hls() bool {
	t := strings.ToLower(s.MimeType)
	if strings.Contains(t, "mpegurl") {
		return true
	}
	if strings.HasPrefix(t, "video/") {
		return false
	}
	u, err := url.Parse(s.URL)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

// keyParts picks the parts of the key as Byse's player does
// (videoPagesBundle, 2026-11-30): version "n" (1 to 20, a string) names
// parts n and 31-n, counted from 1; a missing or other version, or one
// naming a part that is not there, takes every part. The rest of the
// parts are decoys.
func keyParts(p *playback) []string {
	var v string
	if json.Unmarshal(p.Version, &v) == nil {
		v = strings.TrimSpace(v)
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 20 || strconv.Itoa(n) != v {
		return p.KeyParts
	}
	a, b := n, 31-n
	if a > len(p.KeyParts) || b > len(p.KeyParts) {
		return p.KeyParts
	}
	var picked []string
	for _, i := range []int{a, b} {
		if s := p.KeyParts[i-1]; s != "" {
			picked = append(picked, s)
		}
	}
	if len(picked) == 0 {
		return p.KeyParts
	}
	return picked
}

// unb64 decodes base64url with or without padding (standard base64's +/
// taken too), as the player's atob does.
func unb64(s string) ([]byte, error) {
	s = strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimRight(strings.TrimSpace(s), "="))
	return base64.RawURLEncoding.DecodeString(s)
}

// decrypt opens p: the key is the picked key parts' bytes one after
// another (32 for AES-256), the IV 12 bytes, and the payload's last 16
// bytes are GCM's tag, as WebCrypto's AES-GCM takes them.
func decrypt(p *playback) (*played, error) {
	bad := func(format string, a ...any) error {
		return &kindError{msg: "Byse's playback object did not decrypt: " + fmt.Sprintf(format, a...), kind: ErrDecrypt}
	}
	if len(p.KeyParts) == 0 {
		return nil, bad("it has no key_parts")
	}
	if alg := strings.ToUpper(strings.TrimSpace(p.Algorithm)); alg != "" && !strings.Contains(alg, "GCM") {
		return nil, bad("its algorithm %q is not AES-GCM", p.Algorithm)
	}
	var key []byte
	for _, part := range keyParts(p) {
		if part == "" {
			continue
		}
		b, err := unb64(part)
		if err != nil {
			return nil, bad("a key part is no base64url: %v", err)
		}
		key = append(key, b...)
	}
	iv, err := unb64(p.IV)
	if err != nil {
		return nil, bad("its iv is no base64url: %v", err)
	}
	data, err := unb64(p.Payload)
	if err != nil {
		return nil, bad("its payload is no base64url: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, bad("its key is %d bytes (%v)", len(key), err)
	}
	if len(iv) == 0 {
		return nil, bad("its iv is empty")
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, bad("%v", err)
	}
	plain, err := gcm.Open(nil, iv, data, nil)
	if err != nil {
		return nil, bad("AES-GCM: %v", err)
	}
	var out played
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, bad("its plain text is no JSON: %v (%q)", err, bytes.TrimSpace(plain[:min(len(plain), 60)]))
	}
	return &out, nil
}

// apiURL is Byse's API link of a video on site (Home or a link's own).
func apiURL(site, code string) string {
	return strings.TrimSuffix(site, "/") + "/api/videos/" + url.PathEscape(code)
}

// video is what the API said, and the source picked.
type video struct {
	code string
	// api is the API link read.
	api  string
	info *apiVideo
	pb   *played
	src  source
}

// video reads code's API on Home, or on origin (the link's own site) when
// Home does not answer or has no such video (a mirror such as ystream.id
// may hold videos Home's API says 404 to). When origin fails too, Home's
// error is kept unless origin's tells more (a video it has but cannot play).
func (c *Client) video(ctx context.Context, code, origin string) (*video, error) {
	v, err := c.videoAt(ctx, code, Home)
	if err != nil && origin != "" && (isKind(err, ErrUnreachable) || isKind(err, ErrNotFound)) && ctx.Err() == nil {
		ov, oerr := c.videoAt(ctx, code, origin)
		if oerr == nil || !(isKind(oerr, ErrUnreachable) || isKind(oerr, ErrNotFound)) {
			return ov, oerr
		}
	}
	return v, err
}

func isKind(err error, kind error) bool {
	k, ok := err.(*kindError)
	return ok && k.kind == kind
}

// videoAt reads one site's API answer and decrypts its playback.
func (c *Client) videoAt(ctx context.Context, code, site string) (*video, error) {
	link := apiURL(site, code)
	body, status, final, err := c.page(ctx, link, "application/json, text/plain, */*", strings.TrimSuffix(site, "/")+"/e/"+code)
	if err != nil {
		return nil, &kindError{msg: fmt.Sprintf("Byse's API %s did not answer: %v", link, err), kind: ErrUnreachable, err: err}
	}
	var info apiVideo
	jerr := json.Unmarshal(body, &info)
	said := ""
	if jerr == nil && info.Error != "" {
		said = fmt.Sprintf(" %q", info.Error)
	}
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return nil, &kindError{msg: fmt.Sprintf("Byse has no video %s: its API %s answered %d%s", code, final.Redacted(), status, said), kind: ErrNotFound}
	case status != http.StatusOK:
		return nil, &kindError{msg: fmt.Sprintf("Byse's API %s answered %d %s%s", final.Redacted(), status, http.StatusText(status), said), kind: ErrUnreachable}
	case jerr != nil:
		return nil, &kindError{msg: fmt.Sprintf("Byse's API %s answered no JSON: %v", final.Redacted(), jerr), kind: ErrUnreachable, err: jerr}
	}
	v := &video{code: code, api: final.String(), info: &info}
	if info.Playback == nil || len(info.Playback.KeyParts) == 0 {
		return nil, noPlayback(code, &info)
	}
	pb, err := decrypt(info.Playback)
	if err != nil {
		return nil, err
	}
	v.pb = pb
	src, ok := pick(pb.Sources)
	if !ok {
		return nil, &kindError{msg: fmt.Sprintf("Byse's playback of %s names no source", code), kind: ErrNoVideo}
	}
	v.src = src
	return v, nil
}

// noPlayback is the error for an API answer without a playback object:
// processing, premium-only, or no reason given.
func noPlayback(code string, info *apiVideo) error {
	if p := info.Processing; p != nil && (p.Locked || p.Encoding != nil || p.Transfer != nil) {
		var steps []string
		for _, s := range []*stage{p.Encoding, p.Transfer} {
			if s != nil {
				steps = append(steps, s.String())
			}
		}
		msg := fmt.Sprintf("Byse's video %s is still processing", code)
		if len(steps) > 0 {
			msg += ": " + strings.Join(steps, "; ")
		}
		return &kindError{msg: msg + " (no playback yet; try again later)", kind: ErrProcessing}
	}
	if info.PremiumOnly {
		return &kindError{msg: fmt.Sprintf("Byse's video %s is for premium viewers only: its API gives no playback", code), kind: ErrPremium}
	}
	return &kindError{msg: fmt.Sprintf("Byse's API gives no playback for %s (the player's check, a captcha or proof of work, may be needed, which san_byse does not do)", code), kind: ErrNoVideo}
}

// pick is the best source with a link: the tallest, then the most bits a
// second, HLS before MP4 on a tie.
func pick(srcs []source) (source, bool) {
	var best source
	found := false
	for _, s := range srcs {
		if u, err := url.Parse(strings.TrimSpace(s.URL)); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		s.URL = strings.TrimSpace(s.URL)
		better := !found || s.Height > best.Height ||
			(s.Height == best.Height && s.BitrateKbps > best.BitrateKbps) ||
			(s.Height == best.Height && s.BitrateKbps == best.BitrateKbps && s.hls() && !best.hls())
		if better {
			best, found = s, true
		}
	}
	return best, found
}
