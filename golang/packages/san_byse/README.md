# san_byse

Reads and downloads Byse videos (bysekoze.com, bysejikuar.com, byse.sx,
the old filemoon.sx/.to, ystream.id and any `byse*.<tld>` player domain)
from Go code over plain HTTP, without a browser. Its only dependency is the
shared HLS parser `github.com/wargasipil/san_remote/hls`.

```
require github.com/wargasipil/san_byse v0.0.0-00010101000000-000000000000

replace github.com/wargasipil/san_byse => ../san_byse
replace github.com/wargasipil/san_remote => ../san_remote
```

(`san_remote` must be pinned at `v0.0.0-00010101000000-000000000000`, as
the tower and san_vidara pin it.)

## How Byse serves a video (2026-11-30)

1. `https://bysekoze.com/e/<code>` is a React app ("Byse Frontend"); the
   page itself holds nothing about the video. Its player bundle
   (`assets/videoPagesBundle-*.js`) reads the API.
2. `GET /api/videos/<code>` (no cookie, token, Referer or Origin needed)
   answers JSON: `id, code, title, description, duration_seconds,
   created_at, owner_login, poster_url, premium_only, download_allowed,
   tracks` and `playback`:

   ```json
   {"algorithm": "AES-256-GCM", "iv": "<base64url, 12 bytes>",
    "payload": "<base64url>", "key_parts": ["<base64url>", ... 30 of them],
    "version": "9", "expires_at": "<15 minutes on>"}
   ```

   A missing code is `404 {"error":"video record missing: video not
   found"}`. A video still encoding has `processing: {locked, encoding:
   {stage, state, message, progress, queue_position, eta_seconds}, transfer:
   {...}}` and no `playback` (`ErrProcessing`, with that text).
3. **The key** (the bundle's `Qa`/`Ea`/`ws`/`ks`): version `"n"` (a string,
   1 to 20) picks parts `n` and `31-n`, counted from 1; their bytes one
   after another are the 32-byte AES-256 key (the two real parts are 16
   bytes each, the 28 decoys 24). A missing, non-string or out-of-range
   version, or a part that is not there, takes every part, as the player
   does. The IV is `iv`; the last 16 bytes of `payload` are GCM's tag
   (WebCrypto's layout).
4. **The plain text** is JSON: `sources: [{quality, label, mime_type, url,
   bitrate_kbps, height, size_bytes}], tracks, poster_url, generated_at,
   expires_at`. For the test video the one source was an HLS master
   playlist on a SprintCDN edge (`.../hls2/01/<n>/<code>_x/master.m3u8?t=
   <token>&s=<unix>&e=10800...`: good for 3 hours), labelled "1080p" while
   its only stream is 568x320. The media playlist has 10 plain MPEG-TS
   segments (no `#EXT-X-KEY`, no `#EXT-X-MAP`), Range gives 206, and no
   Referer is needed.
5. **Not used**:
   - `/api/videos/<code>/playback` (and `/embed/playback`) is POST-only
     with a device fingerprint (a signed challenge). When the video's
     settings say `captcha_required` (the test video's did), the player
     first runs a check: `POST /api/videos/<code>/captcha` gives
     `pow_nonce, pow_difficulty, pow_token`; the proof of work
     (`assets/pow-*.js`) finds the first counter `s` whose custom 128-bit
     256-bit hash (ChaCha quarter rounds over a 512-word table, not SHA) of
     `"<nonce>:<s>"` has `difficulty` leading zero bits; `POST
     .../captcha/verify {pow_token, solution}` gives a token for the
     `X-Captcha-Token` header, with an image captcha as fallback. The
     plain `GET /api/videos/<code>` gives the same playback without any
     of this, so san_byse does no proof of work. Should Byse stop putting
     playback there, the answer has neither playback nor processing and
     san_byse says `ErrNoVideo` ("the player's check ... may be needed").
   - The download page `/dwn/<code>/<title>` (`/api/videos/<code>/downloads`
     lists one option with its `size_bytes`) needs reCAPTCHA and a 30 s
     countdown before `downloads/authorize`: not usable without a browser.
   - `/api/videos/stream/<x>` (403 "invalid or expired token" without a
     token), timeslider, view, heartbeat, stats, ads and report links are
     never called.
6. byse.sx's own API answers `403 {"error":"access blocked on this
   domain"}`; bysejikuar.com and filemoon.sx answer like bysekoze.com.
   san_byse always asks Home's (bysekoze.com) API, and a link's own host
   only when Home does not answer.

## Links

`ParseLink` takes `/e/<code>`, `/e/<code>/<title>`, `/dwn/<code>/<title>`,
`/d/<code>` (and `/download/`, `/v/`) on any of Byse's hosts (`Hosts`, plus
any host whose name before the top-level domain starts with `byse`),
`<iframe>` code, or the bare code. Another site's link is `ErrNotByse`
(filemoon.org is another platform: see san_filemoon); text that is no link
`ErrBadLink`. `IsCode`, `IsHost`, `EmbedURL`.

```go
code, err := san_byse.ParseLink(`<iframe src="https://bysekoze.com/e/pi7r7r29w7e2"></iframe>`)
// code == "pi7r7r29w7e2"
fmt.Println(san_byse.EmbedURL(code)) // https://bysekoze.com/e/pi7r7r29w7e2
```

## Metadata

```go
b := san_byse.New()
md, err := b.Metadata(ctx, "https://bysekoze.com/e/pi7r7r29w7e2")
switch {
case errors.Is(err, san_byse.ErrNotByse), errors.Is(err, san_byse.ErrNotFound):
	// no such Byse video
case errors.Is(err, san_byse.ErrProcessing):
	// still encoding: ask again later
case errors.Is(err, san_byse.ErrUnreachable):
	// try again later
case err != nil:
	return err // ErrPremium, ErrDecrypt, ErrNoVideo
}
fmt.Println(md.Title, md.Duration, md.Segments, md.SourceURL)
```

For the test video this gave (2026-11-30):

```
Title         vidssave com 눈, 코, 입 - 태양 (cover) 360P
ThumbnailURL  https://img-place.com/pi7r7r29w7e2.jpg
Owner         seaseblues   Uploaded 2026-11-29T20:51:30Z   DownloadAllowed true
SourceKind    hls   Quality 1080p   Expires 3 hours on
SourceURL     https://edge2-waw-sprintcdn.r66nv9ed.com/hls2/01/12633/pi7r7r29w7e2_x/master.m3u8?t=...
StreamURL     .../pi7r7r29w7e2_x/index-v1-a1.m3u8?t=...
Duration      101.1   Segments 10
Resolution    568x320   FrameRate 30   Bitrate 259263   Codecs avc1.4d401e,mp4a.40.2
Size          3386452 (the API's size_bytes)
```

The tallest source is picked (then the most bits a second, HLS before MP4).
For an HLS source, `Resolution`, `Width`, `Height`, `FrameRate`, `Bitrate`
and `Codecs` come from the master playlist's best stream; an MP4 source
gets `Size` and `ContentType` from a one-byte Range request (a failure
there is a `Notes` entry, not an error).

## Download

```go
d, err := b.Download(ctx, link, `D:\videos`) // a folder: named after the title
d, err = b.Download(ctx, link, `D:\videos\clip.mp4`) // or a file
fmt.Println(d.Path, d.Kind, d.Bytes, d.Duration, d.Resumed)
```

- `out` must be an absolute path (`ErrBadPath`). In a folder (an existing
  one, or a path ending in a slash), the file is `SafeName(title) + ".mp4"`.
  A file there already is `ErrExists`: never overwritten.
- Each call reads a fresh playback from the API (the payload expires in 15
  minutes, the CDN token in 3 hours).
- **HLS** (Byse's usual source): the segments are appended to
  `<name>.ts.part`. When ffmpeg is on PATH they are then put in the `.mp4`
  (`ffmpeg -f mpegts -i <part> -c copy -movflags +faststart`, no
  re-encoding); without ffmpeg, or for an out ending in `.ts`, the file is
  `<name>.ts`. A fragmented-MP4 stream would be saved as the `.mp4` itself
  through `<name>.mp4.part`. An encrypted stream (`#EXT-X-KEY`) is
  `ErrNoVideo`: none was seen on Byse.
  **Resume**: `<part>.json` keeps the playlist's identity (a hash of its
  segment links without the query), the segments done and their bytes. The
  next call reads a fresh playlist: same segments, and the `.part` is cut to
  the last whole segment and the download goes on from the next one;
  otherwise it starts over.
- **MP4** (should a source be one): saved through `<file>.part`, asked for
  from where the `.part` ends (`Range: bytes=<size>-`): 206 is added, 200
  starts over, 416 with the video's size means complete. A retry reads a
  fresh link from the API. Bytes that do not add up to the size are
  `ErrWrongSize`.
- `Downloaded.Resumed` is the bytes kept from before.
- A dropped or stalled connection (`WithStallTimeout`, default 60 s) is
  asked again from where it broke off (Range), up to `WithRetries` times in
  a row (default 5, waiting 1 s, doubling to at most a minute). 5xx, 403,
  408 and 429 are tried again, 404 is `ErrNotFound`.
- Cancelling `ctx` stops it and keeps the `.part` (and its sidecar). A
  failed ffmpeg run keeps them too, so the next call only remuxes.

### With progress

```go
for p := range b.DownloadWithProgress(ctx, link, `D:\videos`) {
	switch {
	case p.Err != nil:
		return p.Err
	case p.IsCompleted:
		fmt.Println("saved", p.Downloaded.Path)
	default:
		fmt.Printf("%.0f%%\n", p.Percent)
	}
}
```

The same channel rules as san_vidara: progress values (only `Percent`,
rising, at most about four a second) while it runs, then exactly one final
value (`IsCompleted` with `Percent` 100 and `Downloaded`, or `Err`, which is
`ctx.Err()` once ctx is done), then the channel is closed. It holds 4 values
and progress takes at most 3, so a slow receiver misses older progress
values (the newest wins) but never the final one, and the goroutine never
waits on the receiver. For HLS, Percent counts the segments (the one coming
in by its bytes) and, when ffmpeg remuxes, that last step; for an MP4 its
bytes. 100 comes only with the final value. A resumed download starts at
what it kept (54.5% for 6 of 10 segments + the remux).

## Options

- `WithHTTPClient(*http.Client)`: default waits `DefaultTimeout` (30 s) for
  an answer to start and never cuts a body.
- `WithUserAgent(string)`: default `UserAgent`, a desktop Chrome.
- `WithRetries(n, wait)`, `WithStallTimeout(d)`.

## Tests

`go test -race ./...` runs against a fake Byse on 127.0.0.1: the API on
bysekoze.com and filemoon.sx (a playback encrypted with the same key
scheme, processing, premium-only, no playback, a swapped key, 404, Home
down), the CDN's master and media playlists, an encrypted playlist, and
segments and an MP4 with Range, cuts, blocks and statuses.
`testdata/video.json` is the real API answer's shape with every value
replaced, encrypted by Node's crypto, so decryption is checked against
another implementation. `TestDownloadRealFFmpeg` remuxes a stream made by
ffmpeg, and skips when ffmpeg is not on PATH. Nothing reaches the internet.

The real check on the test video (2026-11-30): Metadata as above, a full
download in 27 s (3411244 bytes, ffprobe h264 568x320 + aac, 101.133 s,
`ffmpeg -v error -i <mp4> -f null -` clean), and a download cancelled at
54.5% (6 of 10 segments kept, 2243216 bytes) then resumed from there, with
the same md5 as the full one.
