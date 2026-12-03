// Package san_ascii turns video frames into coloured ASCII-art frames.
//
// A Renderer works on raw RGB24 buffers: the source frame comes in already
// scaled down to the character grid (one pixel per character cell, which
// ffmpeg does cheaply with an area filter), and the output frame is drawn by
// copying pre-rasterised glyph masks into the cells, tinted per cell. Convert
// wires this between two ffmpeg processes (decode -> Render -> encode).
package san_ascii

import (
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"sort"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Colour modes for Options.Color.
const (
	ColorFull  = "color" // each glyph takes its cell's colour from the video
	ColorMono  = "mono"  // white glyphs
	ColorGreen = "green" // terminal green
	ColorAmber = "amber" // old amber monitor
)

var tints = map[string][3]float64{
	ColorMono:  {1, 1, 1},
	ColorGreen: {0.25, 1, 0.45},
	ColorAmber: {1, 0.69, 0.12},
}

// Options control the look of the rendered frames. Start from
// DefaultOptions and change what you need.
type Options struct {
	Cols   int // characters per row (default 160)
	Width  int // output frame width in pixels (required)
	Height int // output frame height in pixels (required)

	Chars string // the character ramp, any order (default Charsets["standard"])
	Font  []byte // TTF/OTF data, ideally monospace (default Fonts["gomonobold"])

	Color      string  // ColorFull (default), ColorMono, ColorGreen or ColorAmber
	Background float64 // cell background as a fraction of the cell colour, 0 = black (default 0.22)
	Boost      float64 // 0..1, how far glyph colours are pushed to full brightness (default 0.7)
	Gamma      float64 // curve on brightness before picking a glyph; <1 brightens (default 0.65)

	LineSpacing float64 // cell height as a multiple of the font's line height (default 0.85)
	AutoLevels  bool    // stretch each frame's brightness range, smoothed over time (default true)
}

// DefaultOptions returns the default look. Width and Height stay 0: the
// caller sets them (Convert uses the source video's size).
func DefaultOptions() Options {
	return Options{
		Cols:        160,
		Chars:       Charsets["standard"],
		Font:        Fonts["gomonobold"],
		Color:       ColorFull,
		Background:  0.22,
		Boost:       0.7,
		Gamma:       0.65,
		LineSpacing: 0.85,
		AutoLevels:  true,
	}
}

// Renderer draws ASCII frames. Render may be called from one goroutine at a
// time (it keeps the smoothed brightness levels between frames); it spreads
// each frame's work over all CPUs itself.
type Renderer struct {
	opt           Options
	cols, rows    int
	width, height int
	xs, ys        []int // cell boundaries in pixels, len cols+1 and rows+1
	maskW, maskH  int
	fontSize      float64
	chars         []rune    // sorted by ink, emptiest first
	cover         []float64 // ink fraction of each glyph
	masks         [][]uint8 // glyph alpha masks, maskW*maskH each
	tint          *[3]float64

	lo, hi float64 // smoothed brightness range
	primed bool
	tLUT   [256]float64 // luma -> 0..1 after levels and gamma
	gLUT   [256]int     // luma -> glyph index
}

// NewRenderer rasterises the ramp's glyphs and lays out the grid. The cell
// width is Width/Cols; the font is sized so one glyph advance fills it, and
// the row count follows from the font's line height. Cells tile the frame
// exactly (cell sizes differ by at most one pixel), so there is no border.
func NewRenderer(opt Options) (*Renderer, error) {
	if opt.Width <= 0 || opt.Height <= 0 {
		return nil, errors.New("san_ascii: width and height must be positive")
	}
	if opt.Cols <= 0 || opt.Cols > opt.Width {
		return nil, fmt.Errorf("san_ascii: cols must be between 1 and the width (%d)", opt.Width)
	}
	if opt.Gamma <= 0 {
		return nil, errors.New("san_ascii: gamma must be positive")
	}
	if opt.LineSpacing <= 0 {
		return nil, errors.New("san_ascii: line spacing must be positive")
	}
	if opt.Background < 0 || opt.Background > 1 || opt.Boost < 0 || opt.Boost > 1 {
		return nil, errors.New("san_ascii: background and boost must be between 0 and 1")
	}
	r := &Renderer{opt: opt, width: opt.Width, height: opt.Height, cols: opt.Cols}
	switch opt.Color {
	case ColorFull, "":
	default:
		t, ok := tints[opt.Color]
		if !ok {
			return nil, fmt.Errorf("san_ascii: unknown colour mode %q (use color, mono, green or amber)", opt.Color)
		}
		r.tint = &t
	}
	chars := opt.Chars
	if chars == "" {
		chars = Charsets["standard"]
	}
	runes := uniqueRunes(chars)
	if len(runes) < 2 {
		return nil, errors.New("san_ascii: the character ramp needs at least 2 different characters")
	}
	if len(runes) > 256 {
		return nil, errors.New("san_ascii: the character ramp is limited to 256 characters")
	}
	fontData := opt.Font
	if fontData == nil {
		fontData = Fonts["gomonobold"]
	}
	f, err := opentype.Parse(fontData)
	if err != nil {
		return nil, fmt.Errorf("san_ascii: font: %w", err)
	}

	// Measure the font at 1000 px per em to get its proportions.
	var buf sfnt.Buffer
	const em = 1000
	ppem := fixed.I(em)
	ref, err := f.GlyphIndex(&buf, 'M')
	if err != nil || ref == 0 {
		if ref, err = f.GlyphIndex(&buf, runes[len(runes)-1]); err != nil {
			return nil, fmt.Errorf("san_ascii: font: %w", err)
		}
	}
	adv, err := f.GlyphAdvance(&buf, ref, ppem, font.HintingNone)
	if err != nil || adv <= 0 {
		return nil, errors.New("san_ascii: font: cannot measure the glyph width")
	}
	m, err := f.Metrics(&buf, ppem, font.HintingNone)
	if err != nil {
		return nil, fmt.Errorf("san_ascii: font: %w", err)
	}
	advRatio := float64(adv) / 64 / em
	lineRatio := float64(m.Ascent+m.Descent) / 64 / em

	cellW := float64(opt.Width) / float64(opt.Cols)
	r.fontSize = cellW / advRatio
	r.rows = int(math.Round(float64(opt.Height) / (r.fontSize * lineRatio * opt.LineSpacing)))
	r.rows = max(1, min(r.rows, opt.Height))
	r.xs = bounds(opt.Width, r.cols)
	r.ys = bounds(opt.Height, r.rows)
	r.maskW = maxStep(r.xs)
	r.maskH = maxStep(r.ys)

	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: r.fontSize, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, fmt.Errorf("san_ascii: font: %w", err)
	}
	defer face.Close()
	fm := face.Metrics()
	baseline := (fixed.I(r.maskH)-(fm.Ascent+fm.Descent))/2 + fm.Ascent

	type glyph struct {
		r     rune
		cover float64
		mask  []uint8
	}
	glyphs := make([]glyph, 0, len(runes))
	for _, ru := range runes {
		gi, err := f.GlyphIndex(&buf, ru)
		if err != nil || gi == 0 {
			return nil, fmt.Errorf("san_ascii: the font has no glyph for %q", ru)
		}
		img := image.NewAlpha(image.Rect(0, 0, r.maskW, r.maskH))
		a, _ := face.GlyphAdvance(ru)
		d := font.Drawer{
			Dst:  img,
			Src:  image.Opaque,
			Face: face,
			Dot:  fixed.Point26_6{X: (fixed.I(r.maskW) - a) / 2, Y: baseline},
		}
		d.DrawString(string(ru))
		sum := 0
		for _, v := range img.Pix {
			sum += int(v)
		}
		cover := float64(sum) / 255 / float64(r.maskW*r.maskH)
		if cover == 0 && !unicode.IsSpace(ru) {
			return nil, fmt.Errorf("san_ascii: %q renders blank in this font", ru)
		}
		glyphs = append(glyphs, glyph{ru, cover, img.Pix})
	}
	sort.SliceStable(glyphs, func(i, j int) bool { return glyphs[i].cover < glyphs[j].cover })
	for _, g := range glyphs {
		r.chars = append(r.chars, g.r)
		r.cover = append(r.cover, g.cover)
		r.masks = append(r.masks, g.mask)
	}
	r.lo, r.hi = 0, 255
	r.buildLUT()
	return r, nil
}

// Grid returns the character grid size. Source frames passed to Render
// must be exactly cols x rows pixels.
func (r *Renderer) Grid() (cols, rows int) { return r.cols, r.rows }

// Size returns the output frame size in pixels.
func (r *Renderer) Size() (width, height int) { return r.width, r.height }

// Cell returns the largest cell size in pixels and the font size used.
func (r *Renderer) Cell() (w, h int, fontSize float64) { return r.maskW, r.maskH, r.fontSize }

// Chars returns the ramp in the order used, emptiest glyph first.
func (r *Renderer) Chars() string { return string(r.chars) }

// Render draws one frame. src is the source frame scaled to the grid
// (cols x rows, RGB24); dst receives the ASCII frame (width x height, RGB24).
func (r *Renderer) Render(dst, src []byte) {
	if len(src) != r.cols*r.rows*3 {
		panic(fmt.Sprintf("san_ascii: source frame is %d bytes, want %d", len(src), r.cols*r.rows*3))
	}
	if len(dst) != r.width*r.height*3 {
		panic(fmt.Sprintf("san_ascii: output frame is %d bytes, want %d", len(dst), r.width*r.height*3))
	}
	r.updateLevels(src)
	workers := min(runtime.GOMAXPROCS(0), r.rows)
	var wg sync.WaitGroup
	for w := range workers {
		j0, j1 := w*r.rows/workers, (w+1)*r.rows/workers
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := j0; j < j1; j++ {
				r.renderRow(dst, src, j)
			}
		}()
	}
	wg.Wait()
}

func (r *Renderer) renderRow(dst, src []byte, j int) {
	y0, y1 := r.ys[j], r.ys[j+1]
	for i := range r.cols {
		p := src[(j*r.cols+i)*3:]
		cr, cg, cb := p[0], p[1], p[2]
		v := luma(cr, cg, cb)
		fg, bg := r.colors(cr, cg, cb, r.tLUT[v])
		mask := r.masks[r.gLUT[v]]
		x0, x1 := r.xs[i], r.xs[i+1]
		w := x1 - x0
		for y := y0; y < y1; y++ {
			row := mask[(y-y0)*r.maskW : (y-y0)*r.maskW+w]
			o := (y*r.width + x0) * 3
			for x, a8 := range row {
				a := uint32(a8)
				ia := 255 - a
				k := o + x*3
				dst[k] = uint8((bg[0]*ia + fg[0]*a + 127) / 255)
				dst[k+1] = uint8((bg[1]*ia + fg[1]*a + 127) / 255)
				dst[k+2] = uint8((bg[2]*ia + fg[2]*a + 127) / 255)
			}
		}
	}
}

// colors returns the glyph and background colour of a cell. t is the cell's
// brightness after levels and gamma (0..1).
func (r *Renderer) colors(cr, cg, cb uint8, t float64) (fg, bg [3]uint32) {
	c := [3]float64{float64(cr), float64(cg), float64(cb)}
	if r.tint != nil {
		lv := 0.3 + 0.7*t
		for k := range 3 {
			fg[k] = clamp255(r.tint[k] * 255 * lv)
			bg[k] = clamp255(r.tint[k] * 255 * t * r.opt.Background)
		}
		return fg, bg
	}
	// Glyphs cover only part of their cell, so plain pixel colours look
	// dim: push each colour towards its fully bright version (same hue).
	mx := max(c[0], c[1], c[2])
	lv := 0.7 + 0.3*t
	for k := range 3 {
		vivid := c[k]
		if mx > 0 {
			vivid = c[k] * 255 / mx
		}
		fg[k] = clamp255((c[k] + (vivid-c[k])*r.opt.Boost) * lv)
		bg[k] = clamp255(c[k] * r.opt.Background)
	}
	return fg, bg
}

// updateLevels tracks the frame's brightness range (1st to 99.5th
// percentile), smoothed over frames so the picture does not pump. The
// stretch is capped at 2x: a range narrower than minSpan is widened on both
// sides in proportion to the room left there, so a dark scene gets brighter
// but stays dark, black stays black, white stays white, and a flat mid-tone
// frame stays mid-tone.
func (r *Renderer) updateLevels(src []byte) {
	if !r.opt.AutoLevels {
		return
	}
	var hist [256]int
	for i := 0; i+2 < len(src); i += 3 {
		hist[luma(src[i], src[i+1], src[i+2])]++
	}
	total := len(src) / 3
	lo := percentile(&hist, total, 0.01)
	hi := percentile(&hist, total, 0.995)
	const minSpan = 128
	if d := minSpan - (hi - lo); d > 0 {
		below, above := lo, 255-hi // room is > 0 here, since hi-lo < 128
		lo -= d * below / (below + above)
		hi += d * above / (below + above)
	}
	if !r.primed {
		r.lo, r.hi, r.primed = lo, hi, true
	} else {
		const a = 0.15
		r.lo += (lo - r.lo) * a
		r.hi += (hi - r.hi) * a
	}
	r.buildLUT()
}

func (r *Renderer) buildLUT() {
	span := max(r.hi-r.lo, 1)
	n := float64(len(r.masks) - 1)
	for v := range 256 {
		t := min(max((float64(v)-r.lo)/span, 0), 1)
		t = math.Pow(t, r.opt.Gamma)
		r.tLUT[v] = t
		r.gLUT[v] = int(t*n + 0.5)
	}
}

func percentile(hist *[256]int, total int, q float64) float64 {
	want := int(q * float64(total))
	acc := 0
	for v, c := range hist {
		acc += c
		if acc > want {
			return float64(v)
		}
	}
	return 255
}

// luma is Rec. 709 brightness on the encoded values, 0..255.
func luma(r, g, b uint8) uint8 {
	return uint8((54*uint32(r) + 183*uint32(g) + 19*uint32(b)) >> 8)
}

func clamp255(v float64) uint32 {
	return uint32(min(max(v+0.5, 0), 255))
}

// bounds splits total pixels into n cells: b[i] is where cell i starts.
func bounds(total, n int) []int {
	b := make([]int, n+1)
	for i := range b {
		b[i] = i * total / n
	}
	return b
}

func maxStep(b []int) int {
	m := 0
	for i := 1; i < len(b); i++ {
		m = max(m, b[i]-b[i-1])
	}
	return m
}
