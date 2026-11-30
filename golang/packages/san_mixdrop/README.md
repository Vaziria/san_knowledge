# san_mixdrop

Go package for MixDrop (mixdrop.top and its mirrors) videos:
`github.com/wargasipil/san_mixdrop`. Plain HTTP only, no browser and no San
Remote; standard library only.

- **Metadata**: title, thumbnail, file name, size and type, and the MP4's own
  link with when it expires.
- **Download** and **DownloadWithProgress**: save the MP4 to a folder or a
  file through `<file>.part`, resuming a cut-off download with a Range
  request.

## Metadata

```go
import "github.com/wargasipil/san_mixdrop"

m := san_mixdrop.New() // or san_mixdrop.New(san_mixdrop.WithHTTPClient(hc))
md, err := m.Metadata(ctx, "https://mixdrop.top/e/7kk6jnjvfd4dkzm")
switch {
case errors.Is(err, san_mixdrop.ErrNotMixDrop): // another site's link: nothing was asked
case errors.Is(err, san_mixdrop.ErrNotFound): // MixDrop has no such video (404, or "WE ARE SORRY")
case errors.Is(err, san_mixdrop.ErrUnreachable): // MixDrop's page did not answer
case errors.Is(err, san_mixdrop.ErrNoVideo): // the player page names no MP4
case err != nil: // ErrBadLink: text that is no link, <iframe> code or code
}
fmt.Println(md.Title)       // vidssave.com _눈, 코, 입_ - 태양 (cover) 360P
fmt.Println(md.Size)        // 3331794 (bytes)
fmt.Println(md.ContentType) // video/mp4
fmt.Println(md.FileName)    // 760304305e7eacdb1f034ab0fa5d23ca.mp4
fmt.Println(md.ThumbnailURL, md.VideoURL, md.Expires)
```

The link may be the player's `/e/<code>` or the file's `/f/<code>` on any
of MixDrop's sites (`HostFamilies`: mixdrop.*, mixdrp.*, m1xdrop.*,
mxdrop.*), the player's `<iframe>` code, or the bare code
(`san_mixdrop.ParseLink`).

What it reads, in order:

1. `https://mixdrop.top/e/<code>`, which redirects to the mirror of the day
   (mxdrop.click on 2026-11-30). The page holds a packed script
   (`eval(function(p,a,c,k,e,d){...})`, see `san_mixdrop.Unpack`) that sets
   the player's `MDCore.wurl` (the MP4), `poster`, `vfile` and `remotesub`;
2. the mirror's `/f/<code>`: the title (`og:title`, "MixDrop - Watch
   <title>"; without it the title is `FileName`);
3. `Range: bytes=0-0` on the MP4: its size (`Content-Range`) and type.

A failure in steps 2 and 3 is a `Note`, not an error. `VideoURL` expires
after a few hours (`Expires`): `Download` reads a fresh one itself.

## Download

```go
d, err := m.Download(ctx, "https://mixdrop.top/e/7kk6jnjvfd4dkzm", `D:\videos`)
// d.Path  = D:\videos\vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4
// d.Bytes = 3331794, d.Resumed = 0
if errors.Is(err, san_mixdrop.ErrExists) { /* the file is there: never overwritten */ }
```

`out` is an absolute path: an existing folder (or one ending in a slash,
made when missing), where the file is named after the title
(`san_mixdrop.SafeName`: Windows' forbidden characters and device names
handled, + `.mp4`), or a file path.

### With progress

```go
for p := range m.DownloadWithProgress(ctx, link, `D:\videos`) {
	switch {
	case p.Err != nil: // failed (ctx's error when cancelled)
	case p.IsCompleted: // p.Downloaded.Path, p.Percent == 100
	default: // p.Percent, by bytes, rising, at most ~4 a second
	}
}
```

The channel gets rising progress values, then exactly one final value
(`IsCompleted` with `Percent` 100 and `Downloaded`, or `Err`), then it is
closed. A receiver that falls behind misses older progress values, never
the final one, and the download never waits for it; cancel `ctx` to stop.

### Resume

The bytes go to `<file>.part`, renamed to `<file>` only when they add up to
the video's size (`Content-Range`, else `Content-Length`; otherwise
`ErrWrongSize`).

- **A cut-off or cancelled download** leaves the `.part`. The next
  `Download` with the same `out` reads a fresh MP4 link and asks
  `Range: bytes=<.part size>-`:
  - `206`: the rest is added to the `.part`;
  - `200`: the server ignored the Range, so it starts over;
  - `416`: the `.part` is complete when its size is the video's, else it
    starts over.
- **A dropped or stalled connection** (no bytes for `WithStallTimeout`,
  default 60 s) is resumed the same way, with a fresh link, up to
  `WithRetries` times (default 5, waiting 1 s, 2 s, 4 s ...). When they
  are used up, the error says so and the `.part` stays for a later call.
- **Cancelling ctx** stops at once and keeps the `.part`.

Seen on the test video (2026-11-30): cancelled at 51.62% (1720032 bytes in
the `.part`), then a second call went on from 51.62% to the whole 3331794
bytes (`Resumed: 1720032`); ffprobe read it as h264 568x320 + aac, 101.1 s.

## Options

| Option | Default |
| --- | --- |
| `WithHTTPClient(hc)` | a transport waiting `DefaultTimeout` (30 s) for an answer to start, with no limit on reading a body |
| `WithUserAgent(ua)` | `UserAgent` (Chrome's) |
| `WithRetries(n, wait)` | `DefaultRetries` (5), `DefaultRetryWait` (1 s), doubled up to a minute |
| `WithStallTimeout(d)` | `DefaultStallTimeout` (60 s) |
