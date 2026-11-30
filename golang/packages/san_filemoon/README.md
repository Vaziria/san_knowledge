# san_filemoon

Reads and downloads Filemoon videos (filemoon.org, and the older
filemoon.sx/.to/.in/.nl/.wf/.art/.link and kerapoxy.cc embeds) from Go code
over plain HTTP, without a browser. Its only dependency is the shared HLS
parser `github.com/wargasipil/san_remote/hls`.

```
require github.com/wargasipil/san_filemoon v0.0.0-00010101000000-000000000000

replace github.com/wargasipil/san_filemoon => ../san_filemoon
replace github.com/wargasipil/san_remote => ../san_remote
```

(`san_remote` must be pinned at `v0.0.0-00010101000000-000000000000`, as
the tower and san_vidara pin it.)

## How Filemoon serves a video (2026-11-30)

1. `https://filemoon.org/<code>/embed` redirects to `/en/<code>/embed`.
   Its `<title>` is the uploaded file's name, and its player carries
   `data-hls-url="https://filemoon.org/en/<code>/stream?hls=1"`,
   `data-preview-vtt-url` and a `poster`. A missing video is a 404 page
   titled "Not Found". `/e/<code>` and `/d/<code>` on filemoon.org send a
   browser to the home page instead.
2. The playlist (no cookies or Referer needed) is a VOD media playlist of
   MPEG-TS segments on `stream2.filemoon.org`, with no encryption and no
   `#EXT-X-MAP`. A master playlist is also handled: its best stream (the
   most pixels, then bits a second) is read.
3. Older embeds (`https://filemoon.sx/e/<code>` ...) have a packed script
   (Dean Edwards' packer) whose `sources:[{file:"...m3u8"}]` names the
   playlist. Such a link's own `/e/` page is read only when filemoon.org has
   no video with that code.

The page's session, heartbeat, view, watch, paid and ads links are never
called.

## Links

`ParseLink` takes `/<code>/embed`, `/<lang>/<code>/embed`, `/e/<code>`,
`/d/<code>[/<name>]` on any of Filemoon's hosts (`HostFamilies`, `Hosts`),
`<iframe>` code, or the bare code. Another site's link is
`ErrNotFilemoon`; text that is no link `ErrBadLink`.

```go
code, err := san_filemoon.ParseLink(`<iframe src="https://filemoon.org/b5OzdoZW3B8L/embed"></iframe>`)
// code == "b5OzdoZW3B8L"
fmt.Println(san_filemoon.EmbedURL(code)) // https://filemoon.org/b5OzdoZW3B8L/embed
```

## Metadata

```go
f := san_filemoon.New()
md, err := f.Metadata(ctx, "https://filemoon.org/b5OzdoZW3B8L/embed")
switch {
case errors.Is(err, san_filemoon.ErrNotFilemoon), errors.Is(err, san_filemoon.ErrNotFound):
	// no such Filemoon video
case errors.Is(err, san_filemoon.ErrUnreachable):
	// try again later
case err != nil:
	return err // ErrNoVideo: no playlist, no segments, or encrypted
}
fmt.Println(md.Title, md.Duration, md.Segments, md.PlaylistURL)
```

For the test video this gave:

```
FileName      vidssave.com _, , _ - cover 360P.mp4
Title         vidssave.com _, , _ - cover 360P
PlaylistURL   https://filemoon.org/en/b5OzdoZW3B8L/stream?hls=1
Duration      101.1   Segments 17
PreviewVTTURL https://filemoon.org/en/b5OzdoZW3B8L/stream?preview=vtt
ThumbnailURL  https://filemoon.org/en/b5OzdoZW3B8L/stream?preview=poster
```

`Resolution`, `Width`, `Height`, `Bitrate` and `Codecs` are set only when
the playlist is a master playlist that gives them.

## Download

```go
d, err := f.Download(ctx, link, `D:\videos`) // a folder: named after the title
d, err = f.Download(ctx, link, `D:\videos\clip.mp4`) // or a file
fmt.Println(d.Path, d.Bytes, d.Duration, d.Resumed)
```

- `out` must be an absolute path (`ErrBadPath`). In a folder (an existing
  one, or a path ending in a slash), the file is `SafeName(title) + ".mp4"`.
  A file there already is `ErrExists`: never overwritten.
- The segments are appended to `<name>.ts.part`. When ffmpeg is on PATH they
  are then put in the `.mp4` (`ffmpeg -f mpegts -i <part> -c copy -movflags
  +faststart`, no re-encoding); without ffmpeg, or for an out ending in `.ts`,
  the file is `<name>.ts`. A fragmented-MP4 stream would be saved as the
  `.mp4` itself through `<name>.mp4.part`.
- **Resume**: `<part>.json` keeps the playlist's identity (a hash of its
  segment links without the query), the segments done and their bytes. The
  next call reads a fresh playlist: same segments, and the `.part` is cut to
  the last whole segment and the download goes on from the next one;
  otherwise it starts over. `Downloaded.Resumed` is the bytes kept.
- A dropped or stalled connection (`WithStallTimeout`, default 60 s)
  mid-segment is asked again from where it broke off (Range; a server that
  ignores it sends the segment whole), up to `WithRetries` times in a row
  (default 5, waiting 1 s, doubling to at most a minute). 5xx, 403, 408 and
  429 are tried again, 404 is `ErrNotFound`.
- Cancelling `ctx` stops it and keeps the `.part` and its sidecar. A failed
  ffmpeg run keeps them too, so the next call only remuxes.

### With progress

```go
for p := range f.DownloadWithProgress(ctx, link, `D:\videos`) {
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
waits on the receiver. Percent counts the segments (the one coming in by its
bytes) and, when ffmpeg remuxes, that last step: 100 comes only with the
final value. A resumed download starts at the segments it kept (50% for
9 of 17 segments + the remux).

## Options

- `WithHTTPClient(*http.Client)`: default waits `DefaultTimeout` (30 s) for
  an answer to start and never cuts a body.
- `WithUserAgent(string)`: default `UserAgent`, a desktop Chrome.
- `WithRetries(n, wait)`, `WithStallTimeout(d)`.

## Tests

`go test -race ./...` runs against a fake Filemoon on 127.0.0.1 (embed
redirect, media and master playlists, an older packed embed, 404 and
"File was deleted" pages, encrypted stream, segments with Range, cuts,
blocks and statuses). `TestDownloadRealFFmpeg` remuxes a stream made by
ffmpeg, and skips when ffmpeg is not on PATH. Nothing reaches the internet.
