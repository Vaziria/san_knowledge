# san_vidhide

Reads and downloads VidHide videos (vidhide.com, vidhidepro.com,
vidhidevip.com, vidhideplus.com, earnvids.com, the white-label vstream.id
and any `vidhide*.<tld>` domain) from Go code over plain HTTP, without a
browser. Same API as san_byse and san_filemoon. Its only dependency is the
shared HLS parser `github.com/wargasipil/san_remote/hls`.

```
require github.com/wargasipil/san_vidhide v0.0.0-00010101000000-000000000000

replace github.com/wargasipil/san_vidhide => ../san_vidhide
replace github.com/wargasipil/san_remote => ../san_remote
```

(`san_remote` must be pinned at `v0.0.0-00010101000000-000000000000`, as
the tower and san_vidara pin it.)

## How VidHide serves a video (probe of 2026-12-02)

1. `https://vstream.id/embed/<code>` (and `/v/<code>`, the same page) is an
   XFileSharing Pro page with JW Player 8: `<title>Embed</title>`, the file's
   name as `<META NAME="description">` ("EmmaSukaKayaGiniHOT51"),
   `$.cookie('file_id','44093149')`, the poster in `div#vplayer`.
2. A packed script (`eval(function(p,a,c,k,e,d){while(c--)...}(...))`, Dean
   Edwards' packer, radix 36) unpacks to

   ```js
   var links={"hls4":"/stream/<token>/<x>/<unix>/<file id>/master.m3u8",
              "hls3":"https://<sub>.dynamicshopping.shop/<srv>/hls3/01/<n>/<code>_,l,n,h,.urlset/master.txt",
              "hls2":"https://<sub>.acek-cdn.com/hls2/01/<n>/<code>_,l,n,h,.urlset/master.m3u8?t=&s=&e=129600&f=&srv=&i=&sp=&p1=&p2=&asn="};
   jwplayer("vplayer").setup({sources:[{file:links.hls4||links.hls3||links.hls2,type:"hls"}],
     image:"https://pixibay.cc/<code>_xt.jpg",duration:"2208.78",...,
     'qualityLabels':{"1339":"1080p","624":"720p","331":"480p"},abouttext:"VidHide",...})
   ```

   The keys come in another order on each load. hls4 is a path on the
   page's own host. On an error the player switches hls4 -> hls3 -> hls2.
3. `/f/<code>` is the file page: `<title>Watch Emma Suka Kaya
   GiniHOT51</title>` (a nicer title than the description), the download
   options with their size ("608x1080, 355.3 MB") and the same packed
   script. Its `/download/<code>_h` pages are XFileSharing download forms
   and are not used.
4. A missing video: `/embed/<code>` answers 200 with "File is no longer
   available as it expired or has been deleted." (`ErrNotFound`).
5. **The outage of 2026-12-02**: no source answered. hls4
   (vstream.id/stream/...) gave Cloudflare's 504 after some 80 s; hls3's
   zone dynamicshopping.shop answered Cloudflare's 403 "Website Access
   Blocked ... Terms of Service violations"; hls2's CDN host (94.131.217.42)
   did not open a TCP connection on 80 or 443, from the user's PC or from
   check-host.net nodes in five countries (the server is down, not an ISP
   block). vidhide.com and earnvids.com answered Cloudflare 522;
   vidhidepro.com and vidhidevip.com did not finish TLS from the user's
   network. The code followed Byse's same-scheme
   `hls2/01/<n>/<code>_x/master.m3u8` stream and the urlset as an
   Akamai-style master of several qualities; a later video showed the real
   shape (6 below).
6. **A working video (2026-12-02, `https://vstream.id/embed/v9rq6pzy6391`)**:
   hls4 (vstream.id/stream/...) answered a master of three streams
   (272x480, 404x720, 608x1080, audio muxed in: `index-f<n>-v1-a1.m3u8`).
   Its media playlist names the segments on TikTok's ad image CDN
   (`p16-ad-site-sign-sg.tiktokcdn.com/ad-site-i18n-sg/...~tplv-...-origin.image`,
   `image/png`, no key): each is a 1x1 PNG of 70 bytes (signature, IHDR,
   IDAT, IEND) with the segment's MPEG-TS right after IEND. `unwrapTS`
   (disguise.go) cuts it off; it also finds MPEG-TS behind another
   disguise (a GIF ...) by its sync byte every 188 bytes.

## Links

`ParseLink` takes `/embed/<code>`, `/e/<code>`, `/v/<code>`, `/f/<code>`,
`/file/<code>`, `/d/<code>` and `/download/<code>` (a quality suffix `_h`,
`_n`, `_l`, `_o` or `_x` taken off), with or without a file name after it,
on any of VidHide's hosts (`Hosts`, plus any host whose name before the
top-level domain starts with `vidhide`), `<iframe>` code, or the bare code
(8 to 16 lower-case letters and digits). Another site's link is
`ErrNotVidHide` (filelions/streamwish are other platforms and are not
taken); text that is no link `ErrBadLink`. `IsCode`, `IsHost`, `EmbedURL`,
`FileURL`.

A link is read through its own host (the white-label domains are the ones
that load from the user's network); a bare code through `Home`,
vstream.id.

```go
code, err := san_vidhide.ParseLink(`<IFRAME SRC="https://vstream.id/embed/dwaulnr37425" FRAMEBORDER=0></IFRAME>`)
// code == "dwaulnr37425"
fmt.Println(san_vidhide.EmbedURL(code)) // https://vstream.id/embed/dwaulnr37425
```

## Metadata

```go
v := san_vidhide.New()
md, err := v.Metadata(ctx, "https://vstream.id/embed/dwaulnr37425")
switch {
case errors.Is(err, san_vidhide.ErrNotVidHide), errors.Is(err, san_vidhide.ErrNotFound):
	// no such VidHide video
case errors.Is(err, san_vidhide.ErrUnreachable):
	// the player page did not load: try again later
case err != nil:
	return err // ErrNoVideo, ErrBadLink
case md.StreamErr != nil:
	// the page's data is there; no stream source answered (each
	// md.Sources[i].Err says why)
}
fmt.Println(md.Title, md.Duration, md.Segments, md.Source)
```

- From the player page (always): `Code`, `EmbedURL`, `FileURL`, `Page`,
  `Description`, `ThumbnailURL`, `FileID`, `Duration` (the player's) and
  `Sources` (hls4, hls3, hls2, in the order tried).
- From the first source that answers: `Source`, `PlaylistURL`,
  `StreamURL`, `Expires` (s= + e=, when the link has them), `Duration`
  (the sum of `#EXTINF`), `Segments`, and the best stream's `Resolution`,
  `Width`, `Height`, `FrameRate`, `Bitrate`, `Codecs` (the most pixels,
  then bits a second), `Encrypted`/`Encryption`.
- From the file page: `Title` ("Watch " taken off; else the description,
  else the code) and `SizeText`/`Size` of the biggest download option
  ("355.3 MB", 1 MB taken as 1024 KB, so `Size` is near, not exact).
- **When no source answers, Metadata does not fail**: it returns the page's
  data with `StreamErr` (san_vidara's pattern; errors.Is gives
  `ErrUnreachable` when any source did not answer, `ErrNotFound` when all
  were 404, else `ErrNoVideo`), its text naming each source's reason, and
  each `Sources[i].Err`. A file page that does not load is a `Notes` entry.

## Sources and timeouts

The sources are tried one after another in the player's order, hls4, then
hls3, then hls2 (then any other key of `links`, and a setup's own
`sources:[{file:"..."}]` string last); the first whose playlists load is
used. Bounds, so a dead source never stalls the call:

- the default client gives a connection `DefaultConnectTimeout` (20 s) to
  open and an answer `DefaultTimeout` (30 s) to start (the 80 s 504 is cut
  at 30 s);
- each page or playlist request is bounded by `DefaultTimeout` too;
- each source gets at most `WithSourceTimeout` (default 45 s) for its
  master and media playlists, then the next one is tried.

With the outage above, the sources take at most about 30 s (hls4) + a
moment (hls3's 403) + 20 s (hls2's connect) before `ErrUnreachable`. On
2026-12-02 vstream.id's own pages also took some 20 s to answer (curl:
20.7 s to the first byte of `/embed/`), so Metadata took 71 s and Download
70.5 s in the real check below. Metadata reads the file page while the
sources are tried.

Playlist, key and segment requests carry the player page as `Referer` and
its `scheme://host` as `Origin`, as hls.js's do. The ads, popunders,
`/dl?op=view`, `/dl?op=get_slides`, logs.mosevura.com and analytics links
the page names are never called.

## Download

```go
d, err := v.Download(ctx, link, `D:\videos`)          // a folder: named after the title
d, err = v.Download(ctx, link, `D:\videos\clip.mp4`) // or a file
fmt.Println(d.Path, d.Source, d.Bytes, d.Duration, d.Resumed)
```

- `out` must be an absolute path (`ErrBadPath`). In a folder (an existing
  one, or a path ending in a slash), the file is `SafeName(title) + ".mp4"`.
  A file there already is `ErrExists`: never overwritten.
- Each call reads a fresh player page and playlist (tokens expire).
- No source answering is `ErrUnreachable` within the bounds above, naming
  each source's reason; nothing is written.
- The best stream's MPEG-TS segments are appended to `<name>.ts.part`
  (fetched whole into memory, at most `SegmentMax`). An AES-128
  `#EXT-X-KEY` is decrypted (key fetched once per download, IV from the tag
  or the media sequence number), as san_lulustream does; another method is
  `ErrNoVideo`. When ffmpeg is on PATH the `.part` is then put in the
  `.mp4` (`ffmpeg -f mpegts -i <part> -c copy -movflags +faststart`, no
  re-encoding); without ffmpeg, or for an out ending in `.ts`, the file is
  `<name>.ts`. A fragmented-MP4 stream (`#EXT-X-MAP`) is saved as the
  `.mp4` itself through `<name>.mp4.part`.
- **Resume**: `<part>.json` keeps the playlist's identity (a hash of its
  segment paths, sequence numbers and keys, without host or query), the
  segments done and their bytes. The next call reads a fresh playlist:
  same segments, and the `.part` is cut to the last whole segment and the
  download goes on from the next one; otherwise (new links, or a stream
  from another source, whose paths differ) it starts over.
- A dropped or stalled connection (`WithStallTimeout`, default 60 s) is
  asked again from where it broke off (Range), up to `WithRetries` times in
  a row (default 5, waiting 1 s, doubling to at most a minute). 5xx, 403,
  408 and 429 are tried again, 404 is `ErrNotFound`.
- Cancelling `ctx` stops it and keeps the `.part` (and its sidecar). A
  failed ffmpeg run keeps them too, so the next call only remuxes.

### With progress

```go
for p := range v.DownloadWithProgress(ctx, link, `D:\videos`) {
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
waits on the receiver. Percent counts the segments (the one coming in by
its bytes) and, when ffmpeg remuxes, that last step; 100 comes only with
the final value.

## Options

- `WithHTTPClient(*http.Client)`: default as above (20 s connect, 30 s to
  the answer's headers, no limit on a body). Use it for a proxy or VPN.
- `WithUserAgent(string)`: default `UserAgent`, a desktop Chrome.
- `WithRetries(n, wait)`, `WithStallTimeout(d)`, `WithSourceTimeout(d)`.

## Tests

`go test -race ./...` runs against a fake VidHide on 127.0.0.1 (TLS, every
host dialled to it): the real page's packed script
(`testdata/embed_packed.js`, the test video's as served on 2026-12-02 with
its tokens, times, hash, server name and CDN subdomain replaced), a page
packed with the long packer form and non-JSON links, an unpacked page, the
deleted-video page, 404, the file page; hls4 on the page's host, hls3 and
hls2 on their CDN hosts with hls2's token checked on every link and the
Referer/Origin on every stream request; each source failing as on
2026-12-02 (a slow 504 cut by the source timeout, Cloudflare's 403, a
refused connection, a connect that times out) and with 404 or a page that
is no playlist; a urlset master whose best stream is listed second, with an
I-frame playlist to skip; AES-128 keys; segments with Range, cuts, blocks,
statuses; resume, cancel without a leaked goroutine. `TestDownloadRealFFmpeg`
remuxes a stream made by ffmpeg and skips when ffmpeg is not on PATH.
Nothing reaches the internet.

## Real check (2026-12-02, during the outage)

On the test video `https://vstream.id/embed/dwaulnr37425`, from a
throwaway program (deleted afterwards):

```
Metadata took 1m10.999s, err <nil>
  Title        Emma Suka Kaya GiniHOT51
  Description  EmmaSukaKayaGiniHOT51
  ThumbnailURL https://pixibay.cc/dwaulnr37425_xt.jpg
  FileID       44093149
  Duration     2208.78 (the player's)   SizeText 355.3 MB   Size 372559052
  hls4 .../master.m3u8 did not load: no answer in 30s: context deadline exceeded
  hls3 .../master.txt answered 403 Forbidden
  hls2 .../master.m3u8 did not load: dial tcp 94.131.217.42:443: i/o timeout
  StreamErr ... errors.Is ErrUnreachable: true
Download [1m10.506s] Err: ... (the same three reasons) ... is ErrUnreachable: true
```

Nothing was written. Not verified because no source answered: the real
master and media playlists (qualities, whether the audio is muxed into
each stream as Byse's `-v1-a1` was, a key, the segments' Range answers),
a real download, cancel and resume.

## Real download (2026-12-02)

On `https://vstream.id/embed/v9rq6pzy6391` (segments disguised as PNG,
see 6 above), from a throwaway program (deleted afterwards), the whole
video in 6 s from hls4: `Diam Diam Sama Pacar Teman.mp4`, 15145607 bytes,
80 s, ffprobe: h264 608x1080 + aac; `ffmpeg -v error -i <mp4> -f null -`
printed nothing (a clean decode). Cancel and resume were not tried live.
