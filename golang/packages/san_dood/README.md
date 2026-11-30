# san_dood

Go package for DoodStream videos: `github.com/wargasipil/san_dood`.
Plain HTTP, no browser, standard library only. Metadata and download
(with progress and resume), the same API as `san_mixdrop`.

## Metadata

```go
import "github.com/wargasipil/san_dood"

d := san_dood.New() // or san_dood.New(san_dood.WithHTTPClient(hc), san_dood.WithUserAgent(ua))
m, err := d.Metadata(ctx, "https://playmogo.com/e/3t0o9cjemndd")
switch {
case errors.Is(err, san_dood.ErrNotDood): // another site's link: nothing was asked
case errors.Is(err, san_dood.ErrNotFound): // deleted or never there; err says why
case errors.Is(err, san_dood.ErrUnreachable): // DoodStream's page did not answer
case errors.Is(err, san_dood.ErrNoVideo): // a page without the player's video link
case err != nil: // ErrBadLink: text that is no link, <iframe> code or code
}
fmt.Println(m.Title, m.Size, m.ContentType) // vidssave com ... 360P 3386504 video/mp4
fmt.Println(m.ThumbnailURL)                 // https://imgds.net/splash/0nfcfjipcjmf1nn3.jpg
// m.VideoURL is the MP4's own link. Its token expires, and it only answers
// with Referer: m.Referer ("https://playmogo.com/"); without it, 302.
```

The link may be the player's `/e/<code>` or the file page's `/d/<code>`, on
playmogo.com or any of DoodStream's mirrors (`san_dood.Hosts`: dood.la,
dood.so, dood.to, doodstream.com, d0000d.com, ds2play.com, ... and any
domain named after Dood), the player's `<iframe>` code, or the bare code
(`san_dood.ParseLink`). `san_dood.EmbedURL(code)` is
`https://playmogo.com/e/<code>`.

What it reads, in order:

1. `https://<link's host>/e/<code>` (playmogo.com for a bare code, and
   again when the link's mirror does not answer), following the mirror's
   redirect: title (without " - DoodStream"), og:image, the player's
   `$.get('/pass_md5/...')` and `makePlay`'s token. DoodStream's
   "Video not found" page (a 200) and a 404 are `ErrNotFound`.
2. `/pass_md5/...` on the host the page came from, with the page as
   Referer: the MP4 link's base. The link is base + 10 random letters and
   digits + `?token=<token>&expiry=<now in ms>`, as `makePlay` does.
3. The MP4's first byte (`Range: bytes=0-0`) with that host as Referer:
   size (`Content-Range`) and type.

## Download

```go
dl, err := d.Download(ctx, "https://playmogo.com/e/3t0o9cjemndd", `D:\videos`)
// dl.Path = D:\videos\<title>.mp4, dl.Bytes, dl.Resumed
```

`out` is an absolute path: an existing folder (or one ending in a slash,
made when missing), where the file is named after the title
(`san_dood.SafeName` + `.mp4`, safe for Windows), or a file. A file there
already is `ErrExists` and is never overwritten; a relative path is
`ErrBadPath`.

- The bytes go to `<file>.part`, renamed once they add up to the video's
  size. A size that does not add up, or changes between tries, is
  `ErrWrongSize` (the mixed `.part` is removed).
- **Resume**: a `.part` left by a cut-off or cancelled download is
  continued. Every try reads a fresh link (page + `/pass_md5/`, since the
  token expires) and asks `Range: bytes=<.part size>-`: 206 is appended,
  200 starts the file over, 416 means it is complete when the size
  matches.
- A dropped or stalled connection (`WithStallTimeout`, default 60 s
  without bytes) is resumed the same way, up to `WithRetries(n, wait)`
  tries in a row without new bytes (default 5, from 1 s, doubling up to a
  minute), honouring ctx.
- Cancelling ctx stops it with ctx's error and keeps the `.part` for the
  next call.

### With progress

```go
for p := range d.DownloadWithProgress(ctx, link, `D:\videos`) {
	switch {
	case p.Err != nil: // failed (ctx's error once ctx is done)
	case p.IsCompleted: // p.Percent == 100, p.Downloaded.Path
	default: // p.Percent, by bytes, rising
	}
}
```

As san_vidara's and san_mixdrop's channel: progress values (only
`Percent`, rising, below 100, at most about four a second; a resumed
download starts at the `.part`'s share), then exactly one final value,
then closed. Each value is new. A slow receiver misses old progress
values, never the final one, and the download never waits for it: its
goroutine ends even if nobody reads, so cancel ctx to stop it.

## Tests

`go test -race ./...` runs against a fake DoodStream on 127.0.0.1 (TLS;
every host name is dialled to it): the /e/ page with `/pass_md5/` and
`makePlay`, a `/pass_md5/` and an MP4 server that check the Referer
(302 without), a mirror redirect, a dropping mirror, the not-found page,
Range, cut and stalled connections. Nothing in the tests reaches the
internet.
