# san_hls

Reads HLS playlists, the text a video player fetches before the video
itself. Pure Go, standard library only.

```mermaid
flowchart LR
    caller["caller fetches the playlist text"] --> master{"#EXT-X-STREAM-INF?"}
    master -- "master playlist" --> ParseMaster --> SortBest --> media["fetch the best stream's playlist"]
    master -- "media playlist" --> ParseMedia
    media --> ParseMedia
    ParseMedia --> out["segments, duration, encryption"]
```

## 1. What it is for

A video host's player first reads a master playlist (the streams, one per
size and bitrate), then one stream's media playlist (its segments). The
packages that read video hosts (`san_vidara`, `san_byse`, `san_filemoon`,
`san_lulustream`, `san_vidhide`) and San Remote Apps' Vidara download all
read the same format, so they share this parser. Nothing is fetched here:
each caller reads the text its own way (plain HTTP, or a browser tab).

## 2. API

```go
import hls "github.com/wargasipil/san_hls"

if !hls.IsPlaylist(body) { ... }                 // starts with #EXTM3U
streams := hls.ParseMaster(masterURL, text)       // links resolved against the master's
streams = hls.ParseMaster(masterURL, text, hls.KeepQuery()) // and the master's query on bare links (Vidara's token)
hls.SortBest(streams)                             // most pixels, then most bits a second
m := hls.ParseMedia(streams[0].URI, mediaText)   // segments, duration, encryption
```

- `Stream`: URI, Bandwidth, AverageBandwidth, Resolution with Width and
  Height, codecs and frame rate as the playlist gives them; `Pixels()`.
- `SortByBandwidth`: most bits a second first.
- `Lines`, `Attrs` and `Resolve`: the playlist's lines (CRLF or LF), an
  attribute list (`BANDWIDTH=3000000,CODECS="avc1.640028,mp4a.40.2"`, names
  upper-cased) and a link resolved against another.

The package name is `hls`; import it with that name, as above.

## 3. Defaults

| Thing | Default |
|---|---|
| A stream's link | resolved against the master's link |
| The master's query on a stream's link | not added, unless `KeepQuery()` |
| Order of `ParseMaster`'s streams | the playlist's |

## 4. Development

```bash
go vet ./... && go test ./...
```

It was `github.com/wargasipil/san_remote/hls` until 2026-12-04, when San
Remote was split into the browser bridge and its site apps; a playlist
parser is neither.
