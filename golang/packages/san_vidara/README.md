# san_vidara

Go package for Vidara (vidara.to) videos: `github.com/wargasipil/san_vidara`.

- **Metadata without a browser**, over plain HTTP, the way Vidara's player
  reads a video: title, thumbnail, and from its HLS stream the duration,
  picture size, frame rate, bitrate, codecs and subtitles. Used by the
  tower's Vidara Metadata node.
- **Upload, list, download, status in a browser**, through a running
  `san_remote api` (San Remote's VidaraService, via the san_remote SDK).

HLS playlists are read with `github.com/wargasipil/san_remote/hls`, the
parser San Remote's own Vidara download uses too.

## Metadata (no browser)

```go
import (
	"github.com/wargasipil/san_vidara"
)

v := san_vidara.New() // or san_vidara.New(san_vidara.WithHTTPClient(hc))
m, err := v.Metadata(ctx, "https://vidara.to/v/8SdwOuKAAk92t")
switch {
case errors.Is(err, san_vidara.ErrNotVidara): // another site's link: nothing was asked
case errors.Is(err, san_vidara.ErrNotFound): // Vidara has no such video; err says why
case errors.Is(err, san_vidara.ErrUnreachable): // Vidara's pages did not answer
case err != nil: // ErrBadLink: text that is no link, <iframe> code or code
}
fmt.Println(m.Title, m.Duration, m.Width, m.Height, m.Codecs) // test 224.84 1920 792 avc1.640028,mp4a.40.2
if m.StreamErr != nil || m.PlaylistErr != nil {
	// the rest is still good: only the stream's part is missing
}
pic, err := v.Thumbnail(ctx, m.ThumbnailURL, m.ThumbnailReferer) // pic.Data, pic.Width, pic.Height
```

The link may be `https://vidara.to/v/<code>`, the player's `/e/<code>`, on
vidara.so or another of Vidara's domains, the player's `<iframe>` code, or
the bare code (`san_vidara.ParseLink`).

What it reads, in order:

1. the video's page (the link's own, then `https://vidara.to/v/<code>` when
   that lacks something): og:image, title, and the player's host, which
   Vidara rotates (the /v/ page's `<iframe>`, the /e/ page's `MIRROR`);
2. `POST <player host>/api/stream`: title, thumbnail, subtitles and the HLS
   master playlist's link. The player's hosts are asked first: vidara.to's
   own /api/stream answers from behind Vidara's front proxy, so its token
   is the proxy's and its playlist answers 404;
3. the master playlist: the best stream (most pixels, then most bits a
   second);
4. that stream's playlist: `Duration` is the sum of its `#EXTINF`.

A failure after the page is a field (`StreamErr`, `PlaylistErr`), not an
error; `Notes` say what was read instead of what was asked first.

## Browser part (San Remote)

```go
import (
	"github.com/wargasipil/san_remote"
	"github.com/wargasipil/san_vidara"
)

sr := san_remote.NewClient("http://127.0.0.1:7478", san_remote.WithBrowser("Chrome"))
v := san_vidara.New(san_vidara.WithRemote(sr))

video, err := v.Upload(ctx, `D:/videos/night.mp4`, "Night Train", "Promo/2026")
if errors.Is(err, san_remote.ErrRefused) { /* e.g. signed out */ }
fmt.Println(video.Code, video.URL, video.Status) // ... Processing

videos, total, err := v.List(ctx, "night", 20)
d, err := v.Download(ctx, "https://vidara.to/v/"+video.Code, `D:/videos/`)
st, err := v.Status(ctx) // st.SignedIn, st.Username, st.Storage
```

The results are this package's own small types (`Video`, `Downloaded`,
`Status`), copied from San Remote's answers; errors are San Remote's
(`errors.Is` with `san_remote.ErrRefused`, `ErrNotThere`, ...). Without
`WithRemote` each of these returns `ErrNoRemote`.

### Download with progress

`DownloadWithProgress` is `Download` telling how far it is, from San Remote
itself (segments saved of all of them, over its `DownloadVideoProgress`
stream). The channel gets progress values (`Percent`, 0 to 100, rising),
then exactly one final value, then it is closed:

```go
for p := range v.DownloadWithProgress(ctx, "https://vidara.to/v/"+video.Code, `D:/videos/`) {
	switch {
	case p.Err != nil:
		log.Println("failed:", p.Err) // ErrNoRemote, ctx's error, or San Remote's
	case p.IsCompleted:
		fmt.Println("saved", p.Downloaded.Path, p.Downloaded.Bytes) // p.Percent is 100
	default:
		fmt.Printf("%.0f%%\n", p.Percent)
	}
}
```

Range until the channel is closed. A slow receiver misses some progress
values (the newest wins), never the final one, and the download never
waits for the receiver; cancel `ctx` to stop it (the final value is then
`ctx`'s error).

### Upload with progress

`UploadWithProgress` is `Upload` telling how far it is, from San Remote's
`UploadVideoProgress` stream, with the same channel rules as
`DownloadWithProgress`. `Percent` rises from 0: putting the file in
Vidara's page is the first 5, the page's bar (sending the file) 5 to 95,
and waiting for the Export page and finding the video in My videos the
rest; 100 comes only with `IsCompleted`. While the bar moves, `Speed` and
`Left` are the page's own text for them (`"Upload speed: 2.1 Mb/s"`), ""
otherwise. `Upload` itself is unchanged.

```go
for p := range v.UploadWithProgress(ctx, res.LocalPath, res.Title, "") {
	switch {
	case p.Err != nil:
		log.Println("failed:", p.Err) // ErrNoRemote, ctx's error, or San Remote's
	case p.IsCompleted:
		fmt.Println("uploaded", p.Video.URL, p.Video.Status) // p.Percent is 100
	default:
		fmt.Printf("%.0f%% %s %s\n", p.Percent, p.Speed, p.Left)
	}
}
```

## Tests

`go test ./...`: fakes on 127.0.0.1 only (Vidara over HTTP, and San
Remote's VidaraService over Connect); nothing reaches the real Vidara or a
browser.
