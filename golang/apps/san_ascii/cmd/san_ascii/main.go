// Command san_ascii turns a video into a coloured ASCII-art video.
//
//	san_ascii [flags] input.mp4
//	san_ascii -o out.mp4 -cols 120 -charset dense input.mp4
//	san_ascii -o frame.png -ss 12 input.mp4      (one test frame)
//
// It needs ffmpeg and ffprobe on PATH.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/wargasipil/san_ascii"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "san_ascii:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	def := san_ascii.DefaultOptions()
	fs := flag.NewFlagSet("san_ascii", flag.ContinueOnError)
	out := fs.String("o", "", "output: .mp4/.mkv/.mov video, .gif, or .png for one frame (default <input>_ascii.mp4)")
	cols := fs.Int("cols", def.Cols, "characters per row")
	width := fs.Int("width", 0, "output width in pixels (default: the source's)")
	height := fs.Int("height", 0, "output height in pixels (default: the source's)")
	fps := fs.Float64("fps", 30, "output frame rate, 0 = the source's")
	ss := fs.String("ss", "", "start time, e.g. 12.5 or 00:01:05")
	dur := fs.String("t", "", "duration, e.g. 10")
	charset := fs.String("charset", "standard", "character ramp: "+strings.Join(san_ascii.CharsetNames(), ", "))
	chars := fs.String("chars", "", "custom characters, any order (overrides -charset)")
	color := fs.String("color", def.Color, "color, mono, green or amber")
	bg := fs.Float64("bg", def.Background, "cell background brightness, 0 = black, 1 = the full cell colour")
	boost := fs.Float64("boost", def.Boost, "0..1, push glyph colours to full brightness")
	gamma := fs.Float64("gamma", def.Gamma, "brightness curve before picking glyphs, <1 brightens")
	spacing := fs.Float64("line-spacing", def.LineSpacing, "row height as a multiple of the font's line height")
	levels := fs.Bool("auto-levels", def.AutoLevels, "stretch each frame's brightness range (smoothed)")
	fontName := fs.String("font", "gomonobold", "font: "+strings.Join(san_ascii.FontNames(), ", ")+", or a .ttf/.otf path")
	crf := fs.Int("crf", 18, "x264 quality, lower = better and bigger")
	preset := fs.String("preset", "medium", "x264 preset (ultrafast ... veryslow)")
	noAudio := fs.Bool("no-audio", false, "drop the source's audio")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: san_ascii [flags] <input video>\n\nTurns a video into a coloured ASCII-art video (needs ffmpeg on PATH).\n\nFlags:\n")
		fs.PrintDefaults()
	}

	// Allow the input before or after the flags.
	input := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		input, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if input == "" && fs.NArg() > 0 {
		input = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if input == "" {
		fs.Usage()
		return errors.New("no input video")
	}
	if *out == "" {
		*out = strings.TrimSuffix(input, filepath.Ext(input)) + "_ascii.mp4"
	}

	opt := def
	opt.Cols, opt.Width, opt.Height = *cols, *width, *height
	opt.Color, opt.Background, opt.Boost, opt.Gamma = *color, *bg, *boost, *gamma
	opt.LineSpacing, opt.AutoLevels = *spacing, *levels
	if *chars != "" {
		opt.Chars = *chars
	} else {
		c, ok := san_ascii.Charsets[*charset]
		if !ok {
			return fmt.Errorf("unknown -charset %q (use %s)", *charset, strings.Join(san_ascii.CharsetNames(), ", "))
		}
		opt.Chars = c
	}
	if f, ok := san_ascii.Fonts[*fontName]; ok {
		opt.Font = f
	} else {
		data, err := os.ReadFile(*fontName)
		if err != nil {
			return fmt.Errorf("-font: %w", err)
		}
		opt.Font = data
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	start := time.Now()
	total := 0
	lastPrint := time.Time{}
	job := san_ascii.Job{
		Input: input, Output: *out,
		Start: *ss, Duration: *dur, FPS: *fps, NoAudio: *noAudio,
		CRF: *crf, Preset: *preset, Options: opt,
		Started: func(r *san_ascii.Renderer, fps float64, frames int) {
			total = frames
			c, rows := r.Grid()
			w, h := r.Size()
			cw, ch, size := r.Cell()
			fmt.Fprintf(os.Stderr, "grid %dx%d chars, cell %dx%d px, font %.1f px, output %dx%d @ %g fps\n",
				c, rows, cw, ch, size, w, h, fps)
			fmt.Fprintf(os.Stderr, "ramp %q\n", r.Chars())
		},
		Progress: func(n int) {
			now := time.Now()
			if now.Sub(lastPrint) < 500*time.Millisecond && n != total {
				return
			}
			lastPrint = now
			el := now.Sub(start).Seconds()
			rate := float64(n) / max(el, 1e-9)
			if total > 0 {
				eta := time.Duration(float64(max(total-n, 0))/max(rate, 1e-9)) * time.Second
				fmt.Fprintf(os.Stderr, "\r%d/%d frames (%d%%)  %.1f fps  ETA %s   ",
					n, total, min(100, n*100/total), rate, eta.Round(time.Second))
			} else {
				fmt.Fprintf(os.Stderr, "\r%d frames  %.1f fps   ", n, rate)
			}
		},
	}
	err := san_ascii.Convert(ctx, job)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	st, err := os.Stat(*out)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%.1f MB) in %s\n", *out, float64(st.Size())/1e6, time.Since(start).Round(time.Second/10))
	return nil
}
