# san_ascii

Go package that turns a video into a coloured ASCII-art video (H.264 + AAC MP4, GIF or a
PNG frame). It needs `ffmpeg` and `ffprobe` on PATH; the font is embedded (Go Mono).

Module `github.com/wargasipil/san_ascii`, package `san_ascii`. It was the app's
`asciivid` package; it moved here so other tools can use it (the user, 2026-12-03: "6a").
The CLI is `golang/apps/san_ascii` (module `github.com/wargasipil/san_ascii_app`), and
`golang/packages/san_avtub` uses it for its X clips.

```
require github.com/wargasipil/san_ascii v0.0.0-00010101000000-000000000000
replace github.com/wargasipil/san_ascii => ../../packages/san_ascii
```

## Quick start

```go
opt := san_ascii.DefaultOptions()
opt.Cols = 120
err := san_ascii.Convert(ctx, san_ascii.Job{
	Input: "in.mp4", Output: "out.mp4",
	Start: "25", Duration: "20", // a part only (ffmpeg time syntax)
	Options: opt,
})
```

With a named style and a fitted size:

```go
st, _ := san_ascii.ParseStyle("name=mono-dots color=mono charset=dots cols=200")
opt, _ := st.Options()                  // DefaultOptions with the style applied
p, _ := san_ascii.ProbeVideo(ctx, "in.mp4")
opt.Width, opt.Height = san_ascii.FitSize(p.Width, p.Height, 1280) // longer side 1280, even
err := san_ascii.Convert(ctx, san_ascii.Job{Input: "in.mp4", Output: "out.mp4", CRF: 23, Options: opt})
```

Frame by frame, on your own RGB24 buffers:

```go
opt.Width, opt.Height = 1920, 1080
r, _ := san_ascii.NewRenderer(opt)
cols, rows := r.Grid()  // src must be cols×rows×3 bytes
r.Render(dst, src)      // dst is 1920×1080×3 bytes
```

## API

| Name | What |
|---|---|
| `Job`, `Convert(ctx, Job)` | one conversion: ffmpeg decode -> Renderer -> ffmpeg encode with the source's audio from the same `Start`/`Duration`. Output `.mp4`/`.mkv`/`.mov`, `.gif` or `.png`. Cancel ctx to stop (both ffmpeg are killed). |
| `ProbeVideo(ctx, path)` | size, frame rate and duration (ffprobe) |
| `ParseTime(s)` | seconds from `12.5`, `MM:SS` or `HH:MM:SS(.ms)` |
| `Options`, `DefaultOptions()` | the look: cols, size, ramp, font, colour mode, background, boost, gamma, line spacing, auto-levels |
| `NewRenderer(Options)`, `Renderer.Render` | one frame at a time |
| `Charsets`, `Fonts`, `CharsetNames()`, `FontNames()` | built-in ramps (`standard`, `dense`, `blocks`, `dots`, `binary`) and fonts |
| `ColorFull`, `ColorMono`, `ColorGreen`, `ColorAmber` | colour modes |
| `Style`, `ParseStyle(s)`, `Style.Options()`, `Style.String()`, `Style.Label()` | a named look (name, color, charset, cols, bg); reads from YAML as a mapping or as a `key=value ...` line (`encoding.TextUnmarshaler`, so environment variables work too) |
| `FitSize(w, h, maxSide)` | an output size with the longer side scaled to `maxSide`, aspect kept, both even |

How the conversion works (grid, glyph sorting, auto-levels, the three-goroutine
pipeline) is in the app's README: `golang/apps/san_ascii/README.md`.

## Tests

```bash
go test ./...          # about 5 s; the Convert tests skip if ffmpeg is missing
go test -race ./...
go test -run x -bench Render1080p .
```

Render tests cover the grid, ramp sorting, black/white/flat frames, auto-levels, colour
modes and bad options; Convert tests run real ffmpeg on a generated clip; style tests
cover parsing, YAML, the defaults kept by an empty style and `FitSize`.
