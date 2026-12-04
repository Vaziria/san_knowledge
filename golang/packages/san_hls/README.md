# san_hls

An HLS playlist parser as a Go module, `github.com/wargasipil/san_hls`
(package `hls`): a master playlist's streams and a media playlist's
segments, duration and encryption. Standard library only. Nothing is
fetched here: callers read the playlist text themselves.

Used by San Remote Apps' Vidara download (in the browser's tab) and, over
plain HTTP, by san_vidara, san_byse, san_filemoon, san_lulustream and
san_vidhide. It was `github.com/wargasipil/san_remote/hls` until San Remote
was split into the browser bridge and its site apps (2026-12-04).

How it reads a playlist, and its API: [docs/readme.md](docs/readme.md).
