# san_ascii

Turns a video into a coloured ASCII-art video, in Go. It needs `ffmpeg` and
`ffprobe` on PATH. The font is embedded (Go Mono), so nothing else needs to be
installed.

```
san_ascii -o out.mp4 -ss 25 -t 10 input.mp4
```

The conversion itself is the package `golang/packages/san_ascii` (module
`github.com/wargasipil/san_ascii`), which this app imports through a `replace` line; the
app (module `github.com/wargasipil/san_ascii_app`) is the CLI and this README.

A 10 s 1080p clip renders at about 50 fps on a 16-thread PC, so in about 7 s.

## Build

```bash
cd golang/apps/san_ascii
go build -o bin/san_ascii.exe ./cmd/san_ascii
```

## Usage

```
san_ascii [flags] <input video>
```

The input can come before or after the flags. Without `-o`, the output is
`<input>_ascii.mp4` next to the input.

| Flag | Default | What it does |
|---|---|---|
| `-o` | `<input>_ascii.mp4` | Output file. `.mp4`, `.mkv` or `.mov` gives H.264 with the source's audio. `.gif` gives an animated GIF. `.png` gives one frame, for a quick look. |
| `-ss` | | Start time, such as `12.5` or `00:01:05`. |
| `-t` | | Duration, such as `10`. |
| `-cols` | `160` | Characters per row. More columns show more detail with smaller characters. |
| `-charset` | `standard` | Character ramp: `standard`, `dense`, `blocks`, `dots` or `binary`. |
| `-chars` | | Your own characters in any order, for example `" .oO@"`. This overrides `-charset`. |
| `-color` | `color` | `color` takes each character's colour from the video. `mono` is white, `green` is terminal green and `amber` is an old amber monitor. |
| `-bg` | `0.22` | Cell background brightness. `0` is pure black, `1` is the full cell colour. |
| `-boost` | `0.7` | 0 to 1. How far character colours are pushed towards full brightness. |
| `-gamma` | `0.65` | Brightness curve before a character is picked. Below 1 brightens. |
| `-line-spacing` | `0.85` | Row height as a multiple of the font's line height. Lower values mean denser rows. |
| `-auto-levels` | `true` | Stretches each frame's brightness range, smoothed over time. |
| `-font` | `gomonobold` | `gomonobold`, `gomono`, or a path to a `.ttf`/`.otf` file (monospace works best). |
| `-width`, `-height` | source size | Output size in pixels. For example, use `-width 1080 -height 1920` for a vertical video. |
| `-fps` | `30` | Output frame rate. `0` keeps the source's rate. |
| `-crf` | `18` | x264 quality. Lower is better and bigger. ASCII is full of fine detail, so files are large; `23` roughly halves the size. |
| `-preset` | `medium` | x264 preset. |
| `-no-audio` | | Drops the audio. |

### Examples

```bash
# check the look on one frame first
san_ascii -o frame.png -ss 12 clip.mp4

# full colour, the default look
san_ascii -o ascii.mp4 clip.mp4

# more detail
san_ascii -o dense.mp4 -charset dense -cols 220 clip.mp4

# "matrix" look
san_ascii -o matrix.mp4 -color green -charset binary -cols 200 clip.mp4

# blocks on pure black, amber monitor
san_ascii -o amber.mp4 -color amber -charset blocks -bg 0 clip.mp4

# short GIF
san_ascii -o loop.gif -ss 5 -t 3 -width 640 -height 360 -cols 80 -fps 15 clip.mp4
```

## How it works

```
ffprobe ─► size, fps, duration
                                                   ┌───────── source audio ─────────┐
ffmpeg decode ──raw RGB24, cols×rows──► Renderer ──raw RGB24, W×H──► ffmpeg encode (x264 + aac) ─► out.mp4
  (fps + area scale: one pixel per cell)   (Go)
```

1. **Probe.** `ffprobe` reads the source's size, frame rate and duration. The
   output size defaults to the source's size. It is made even, because x264 in
   yuv420p needs even sizes.
2. **Grid.** The cell width is `width / cols`. The font is sized so that one
   glyph fills that width, and the row count follows from the font's line
   height × `-line-spacing`. Cells tile the frame exactly, so there is no
   border. Cell sizes differ by at most 1 px.
3. **Glyphs.** Each character is drawn once into an alpha mask
   (`golang.org/x/image/font/opentype`). Its ink coverage is measured and the
   ramp is sorted by it, so the order you type the characters in does not
   matter. A character the font lacks, or one that renders blank, is an error
   rather than a silent gap.
4. **Decode.** ffmpeg scales each source frame straight down to `cols×rows`
   with an area filter, so each pixel is the average colour of one cell.
5. **Render.** For each cell, the brightness (after auto-levels and gamma)
   picks the glyph, and the colour gives the glyph colour and a dim
   background. The glyph mask is then blended into the output frame. Rows are
   split across all CPUs.
6. **Encode.** Raw frames go to a second ffmpeg through a pipe, which muxes the
   source's audio back in from the same `-ss`/`-t` range.

Decoding, rendering and encoding run in three goroutines with recycled
buffers, so the three stages overlap. ffmpeg's stderr is captured in a buffer
(Go copies it in a goroutine, so a full pipe cannot deadlock) and is shown in
errors.

**Auto-levels.** Each frame's 1st to 99.5th percentile brightness is stretched
to the full range, smoothed between frames (15% per frame) so the picture
does not pump. The stretch is capped at 2×. A narrower range is widened on
each side in proportion to the room left there, so:

- a dark scene gets brighter but stays dark,
- black stays black and white stays white,
- a flat mid-tone frame, such as a title card, stays mid-tone.

## As a library

The conversion is the package `github.com/wargasipil/san_ascii`
(`golang/packages/san_ascii`, see its README), usable without the CLI:

```go
opt := san_ascii.DefaultOptions()
opt.Cols = 120
err := san_ascii.Convert(ctx, san_ascii.Job{Input: "in.mp4", Output: "out.mp4", Options: opt})

// or frame by frame, on your own RGB24 buffers:
opt.Width, opt.Height = 1920, 1080
r, _ := san_ascii.NewRenderer(opt)
cols, rows := r.Grid()         // src must be cols×rows×3 bytes
r.Render(dst, src)             // dst is 1920×1080×3 bytes
```

It also has named styles (`san_ascii.ParseStyle("color=mono charset=dots cols=200")`) and
`FitSize`; the san_avtub crawler uses them for its X clips.

## Limits

- Output is H.264 (mp4/mkv/mov), GIF or PNG only.
- Only the first video stream and the first audio stream are used.
- There are no effects or scenes yet (audio-reactive visuals, glow,
  transitions). This version converts footage only.
- The embedded Go Mono font has no CJK or katakana. Use `-font` with a font
  that has them for such ramps.

## Tests

```bash
cd golang/packages/san_ascii   # the tests live with the package
go test ./...          # about 5 s; the Convert tests skip if ffmpeg is missing
go test -race ./...
go test -run x -bench Render1080p .   # about 2.2 ms per 1080p frame
```

Render tests cover the grid tiling the frame, ramp sorting, black, white and
flat frames, auto-levels, colour modes and bad options. Convert tests run
real ffmpeg on a generated clip: video with audio, a clip without audio, odd
sizes, PNG, GIF, errors and cancel.
