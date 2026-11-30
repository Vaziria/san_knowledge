# san_streamtape

Go package for Streamtape (streamtape.com and its mirrors) videos:
`github.com/wargasipil/san_streamtape`. Plain HTTP only, no browser and no
San Remote; standard library only. Same API as `san_mixdrop` and `san_dood`.

- **Metadata**: title and file name, thumbnail, the page's `get_video`
  link and the MP4's own link on Streamtape's video server, size and type.
- **Download** and **DownloadWithProgress**: save the MP4 to a folder or a
  file through `<file>.part`, resuming a cut-off download with a Range
  request.

## Metadata

```go
import "github.com/wargasipil/san_streamtape"

s := san_streamtape.New() // or san_streamtape.New(san_streamtape.WithHTTPClient(hc))
md, err := s.Metadata(ctx, "https://streamtape.com/e/PkwaejoAp6U028M/")
switch {
case errors.Is(err, san_streamtape.ErrNotStreamtape): // another site's link: nothing was asked
case errors.Is(err, san_streamtape.ErrNotFound): // no such video (404, "Video not found!")
case errors.Is(err, san_streamtape.ErrUnreachable): // Streamtape's page or get_video did not answer
case errors.Is(err, san_streamtape.ErrNoVideo): // the page builds no get_video link, or it sends nowhere
case err != nil: // ErrBadLink: text that is no link, <iframe> code or code
}
fmt.Println(md.Title)        // vidssave.com _눈, 코, 입_ - 태양 (cover) 360P
fmt.Println(md.FileName)     // vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4
fmt.Println(md.ThumbnailURL) // https://thumb.tapecontent.net/thumb/PkwaejoAp6U028M/<x>.jpg
fmt.Println(md.GetVideoURL)  // https://streamtape.com/get_video?id=...&expires=...&ip=...&token=...&stream=1
fmt.Println(md.VideoURL)     // https://<n>.tapecontent.net/radosgw/PkwaejoAp6U028M/.../<file>.mp4?stream=1
fmt.Println(md.Expires, md.Size, md.ContentType, md.Notes)
```

The link may be the player's `/e/<code>/` or the page `/v/<code>/<name>`
on any of Streamtape's domains (`san_streamtape.Hosts`: streamtape.com,
.net, .to, .xyz, .cc, .site, strtape.cloud/.tech, streamta.pe,
strcloud.link, shavetape.cash, the ad-block mirrors, and any
streamtape.<tld> / strtape.<tld>), a tapecontent.net `/radosgw/<code>/` or
`/thumb/<code>/` link, the player's `<iframe>` code, or the bare code
(`san_streamtape.ParseLink`).

What it reads, in order:

1. `/e/<code>/` on the link's domain (streamtape.com for a bare code, and
   again when the mirror does not answer): `og:title` (the file's name),
   `og:image`, and the `get_video` link. The page writes that link three
   times in hidden `<div>`s with a **decoy token**, then its scripts
   rebuild it with the real one:

   ```js
   document.getElementById('robotlink').innerHTML = '//streamtape.com'+ ('xcd/get_video?id=...&token=<real>').substring(2).substring(1);
   ```

   `san_streamtape.GetVideoLink` works these out with a small evaluator
   (`san_streamtape.Eval`: quoted strings, `+`, parentheses,
   `.substring` / `.slice` / `.substr`), takes the last assignment to
   `robotlink` (else `norobotlink`, `botlink`, `ideoolink`, then any id),
   skips values that are no whole get_video link (the `ideoolink` scripts
   build broken ones on purpose), and adds `https:` and `&stream=1`. The
   `<div>` text is never read.
2. That `get_video` link, without following redirects: a `302` to the MP4
   on `<n>.tapecontent.net` is `VideoURL`. A wrong token gets a 302 with
   no `Location`: `ErrNoVideo`.
3. `Range: bytes=0-0` on the MP4: its size (`Content-Range`) and type.

A failure in step 3 is a `Note`, not an error. `GetVideoURL` is bound to
the IP address that read the page (`ip=`) and expires (`Expires`, about
a day): `Download` reads a fresh page and link before each try.

## A network that blocks the video server

On San's network (2026-11-30) streamtape.com answers but no connection to
`*.tapecontent.net` opens (IPv4 and IPv6, 443 and 80 time out). Then:

- `Metadata` still gives everything but the size: `Size` 0, `ContentType`
  "", and a Note:
  `no size: Streamtape's video server 908510015.tapecontent.net could not be reached (dial tcp [2001:41d0:602:1a3f::]:443: i/o timeout): this network may block it (some ISPs block *.tapecontent.net); try a proxy or VPN, ...`.
  It takes about `DefaultConnectTimeout` (20 s) to find that out.
- `Download` fails with `ErrUnreachable` and the same text after one
  connect timeout, without retries (a connection that worked earlier in
  the same download and then stops opening is retried as usual).

The default client's dialer waits at most `DefaultConnectTimeout` for a
connection. Through a proxy (HTTP or SOCKS5) it works:

```go
proxy, _ := url.Parse("socks5://127.0.0.1:1080") // or "http://127.0.0.1:8080"
tr := http.DefaultTransport.(*http.Transport).Clone()
tr.Proxy = http.ProxyURL(proxy)
tr.DialContext = (&net.Dialer{Timeout: san_streamtape.DefaultConnectTimeout}).DialContext
tr.ResponseHeaderTimeout = san_streamtape.DefaultTimeout
s := san_streamtape.New(san_streamtape.WithHTTPClient(&http.Client{Transport: tr}))
```

The default client also honours `HTTPS_PROXY` / `HTTP_PROXY` from the
environment. Use the same proxy for the page and the video: `get_video`
links are bound to the IP address that read the page.

## Download

```go
d, err := s.Download(ctx, "https://streamtape.com/e/PkwaejoAp6U028M/", `D:\videos`)
// d.Path  = D:\videos\vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4
// d.Bytes, d.Resumed (bytes an earlier .part had)
if errors.Is(err, san_streamtape.ErrExists) { /* the file is there: never overwritten */ }
if errors.Is(err, san_streamtape.ErrUnreachable) { /* err names the host: use a proxy or VPN */ }
```

`out` is an absolute path: an existing folder (or one ending in a slash,
made when missing), where the file is named after the title
(`san_streamtape.SafeName`: Windows' forbidden characters and device names
handled, + `.mp4`), or a file path.

### With progress

```go
for p := range s.DownloadWithProgress(ctx, link, `D:\videos`) {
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
  `Download` with the same `out` reads a fresh page and `get_video` link
  and asks `Range: bytes=<.part size>-`:
  - `206`: the rest is added to the `.part`;
  - `200`: the server ignored the Range, so it starts over;
  - `416`: the `.part` is complete when its size is the video's, else it
    starts over.
- **A dropped or stalled connection** (no bytes for `WithStallTimeout`,
  default 60 s) is resumed the same way, with a fresh link, up to
  `WithRetries` times in a row (default 5, waiting 1 s, 2 s, 4 s ...).
  When they are used up, the error says so and the `.part` stays for a
  later call.
- **Cancelling ctx** stops at once and keeps the `.part`. A `.part` with
  no bytes (the video server never answered) is removed.

## Options

| Option | Default |
| --- | --- |
| `WithHTTPClient(hc)` | a transport waiting `DefaultConnectTimeout` (20 s) for a connection and `DefaultTimeout` (30 s) for an answer to start, with no limit on reading a body; proxy from the environment |
| `WithUserAgent(ua)` | `UserAgent` (Chrome's) |
| `WithRetries(n, wait)` | `DefaultRetries` (5), `DefaultRetryWait` (1 s), doubled up to a minute |
| `WithStallTimeout(d)` | `DefaultStallTimeout` (60 s) |

## Seen on the test video (2026-11-30, from San's PC)

`Metadata` gave the title, file name, thumbnail, `GetVideoURL` (real
token) and the 302's `VideoURL` on `908510015.tapecontent.net`, with Size
0 and the "could not be reached" Note (21 s). `Download` with a 60 s ctx
ended after 20.6 s with `ErrUnreachable` naming that host. A full download
there needs a proxy or VPN; it is tested against a fake server only.
