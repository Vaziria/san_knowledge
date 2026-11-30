# san_lulustream

Go package for LuluStream (lulustream.com, luluvdo.com, lulu.st,
lplaygo.com ...) videos: `github.com/wargasipil/san_lulustream`. Plain HTTP
only, no browser and no San Remote. Its one dependency is the shared HLS
parser `github.com/wargasipil/san_remote/hls`.

- **Metadata**: title, thumbnail, the HLS playlist's link (and when its
  token expires), size, frame rate, bit rate, codecs, length, segments, and
  whether the stream is encrypted.
- **Download** and **DownloadWithProgress**: save the stream's segments,
  decrypted (LuluStream encrypts them with AES-128), to `<name>.ts.part`,
  then remux to `.mp4` with ffmpeg when it is on PATH (else keep the `.ts`).
  A cut-off download resumes at the next segment.

```
require github.com/wargasipil/san_lulustream v0.0.0-00010101000000-000000000000
require github.com/wargasipil/san_remote v0.0.0-00010101000000-000000000000

replace github.com/wargasipil/san_lulustream => ../san_lulustream
replace github.com/wargasipil/san_remote => ../san_remote
```

## Metadata

```go
import "github.com/wargasipil/san_lulustream"

l := san_lulustream.New() // or san_lulustream.New(san_lulustream.WithHTTPClient(hc))
md, err := l.Metadata(ctx, "https://lplaygo.com/e/z7luhgdsweq7")
switch {
case errors.Is(err, san_lulustream.ErrNotLulustream): // another site's link: nothing was asked
case errors.Is(err, san_lulustream.ErrNotFound): // no such video (404, or "File is no longer available ...")
case errors.Is(err, san_lulustream.ErrUnreachable): // LuluStream's page or playlist did not answer
case errors.Is(err, san_lulustream.ErrNoVideo): // no stream it can save (no player script, SAMPLE-AES ...)
case err != nil: // ErrBadLink: text that is no link, <iframe> code or code
}
fmt.Println(md.Title)                // vidssave com 눈, 코, 입 - 태양 (cover) 360P
fmt.Println(md.Width, md.Height)     // 568 320
fmt.Println(md.FrameRate, md.Bitrate) // 30 259263
fmt.Println(md.Codecs)               // avc1.4d401e,mp4a.40.2
fmt.Println(md.Duration, md.Segments) // 101.1 10
fmt.Println(md.Encrypted, md.Encryption) // true AES-128
fmt.Println(md.ThumbnailURL)         // https://img.lulustream.co/z7luhgdsweq7_xt.jpg
fmt.Println(md.PlaylistURL, md.Expires) // https://<sub>.tnmr.org/hls2/.../master.m3u8?t=...  (8 hours on)
```

The link may be the player's `/e/<code>`, the download page's `/d/<code>`
or the file's page `/<code>` on any of LuluStream's sites (`HostFamilies`:
lulustream.*, luluvdo.*, luluvid.*, lplaygo.*; `Hosts`: lulu.st), the
player's `<iframe>` code, or the bare code (12 lower-case letters and
digits; `san_lulustream.ParseLink`, `IsCode`, `IsHost`, `EmbedURL`,
`FileURL`).

What it reads, in order:

1. `https://lulustream.com/e/<code>`, which redirects to the player's host of
   the day (lplaygo.com on 2026-11-30). The page holds a packed script
   (`eval(function(p,a,c,k,e,d){...})`, see `san_lulustream.Unpack`) that
   sets up JW Player (`san_lulustream.PlayerSetup`): `sources:[{file:...}]`
   (the master playlist), `image`, `duration`, `tracks`;
2. `https://lulustream.com/<code>`: the title (its `<h1>`, spaces folded;
   the player page's own title is only "Loading..."). Without it the title
   is the code and `Notes` says why;
3. the master playlist's best stream (the most pixels, then bits a second)
   and its media playlist: segments, length and `#EXT-X-KEY`.

The view counter (`/dl?op=view`) and the caption upload the page also
names are never called.

## Download

```go
d, err := l.Download(ctx, "https://lplaygo.com/e/z7luhgdsweq7", `D:\videos`)
// d.Path     = D:\videos\vidssave com 눈, 코, 입 - 태양 (cover) 360P.mp4
// d.Bytes    = 3409372, d.Duration = 101.1, d.Resumed = 0
if errors.Is(err, san_lulustream.ErrExists) { /* the file is there: never overwritten */ }
```

`out` is an absolute path: an existing folder (or one ending in a slash,
made when missing), where the file is named after the title
(`san_lulustream.SafeName`: Windows' forbidden characters and device names
handled, + `.mp4`), or a file path. An out ending in `.ts` keeps the
MPEG-TS and is never remuxed.

Decryption: each segment is fetched whole and decrypted with AES-128 CBC
(PKCS#7 padding), its key fetched once per download (a new `#EXT-X-KEY`
mid-playlist is a new key; `METHOD=NONE` turns it off) and its IV from the
tag's `IV=0x...`, else the segment's media sequence number (RFC 8216). A
segment that does not decrypt to MPEG-TS is `ErrDecrypt` after the
retries.

### With progress

```go
for p := range l.DownloadWithProgress(ctx, link, `D:\videos`) {
	switch {
	case p.Err != nil: // failed (ctx's error when cancelled)
	case p.IsCompleted: // p.Downloaded.Path, p.Percent == 100
	default: // p.Percent, by segments, rising, at most ~4 a second
	}
}
```

The channel gets rising progress values, then exactly one final value
(`IsCompleted` with `Percent` 100 and `Downloaded`, or `Err`), then it is
closed. A receiver that falls behind misses older progress values, never
the final one; the download never waits for the receiver. With ffmpeg, the
remux is the last step: 10 segments + the remux make 11 steps, so the last
progress value before the final one is 90.9.

### Resume

Next to `<name>.ts.part`, `<name>.ts.part.json` keeps the playlist's
identity (a hash of the segments' paths, media sequence numbers and keys,
without the token or the server's name), how many segments are whole in
the `.part`, and their bytes:

```json
{
  "playlist": "https://<sub>.tnmr.org/hls2/02/04835/z7luhgdsweq7_h/index-v1-a1.m3u8",
  "identity": "f8678fb23e047250484485fb98aa6d85",
  "segments": 10,
  "done": 6,
  "bytes": 2062736
}
```

The next call reads a fresh player page and playlist (the token expires
after 8 hours), cuts the `.part` to the last whole segment and goes on from
the next one; a changed playlist starts over. Within one call, a segment
whose connection drops or stalls (`WithStallTimeout`) is asked again from
where it broke (`Range`), up to `WithRetries` times in a row. Cancelling
`ctx` keeps the `.part` and its sidecar. A failed remux keeps them too: the
next call only remuxes.

## Options

| Option | Default |
| --- | --- |
| `WithHTTPClient(hc)` | a transport waiting `DefaultTimeout` (30 s) for an answer to start |
| `WithUserAgent(ua)` | `UserAgent` (Chrome on Windows) |
| `WithRetries(n, wait)` | `DefaultRetries` (5), `DefaultRetryWait` (1 s), doubled up to a minute |
| `WithStallTimeout(d)` | `DefaultStallTimeout` (60 s) |

## Errors

`ErrNotLulustream`, `ErrBadLink`, `ErrNotFound`, `ErrUnreachable`,
`ErrNoVideo`, `ErrBadPath`, `ErrExists`, `ErrWrongSize` (a segment's bytes
are not its Content-Length, or a key is not 16 bytes), `ErrDecrypt`: match
them with `errors.Is`. Each error's text says what happened; links in it
carry no token.

## Tests

```
go vet ./... && go test -race ./...
```

A fake LuluStream on 127.0.0.1 (the real packed player script with its
token replaced, the file page, not-found pages, a master and an AES-128
media playlist, a key server and segments that can be cut, stalled or
fail) covers links, unpacking, metadata, decryption (sequence IVs, an
explicit IV, a key change, METHOD=NONE, a wrong key), download, resume,
a changed playlist, retries, cancel and the progress channel. With ffmpeg
on PATH, one test remuxes real encrypted MPEG-TS and decodes the result.
