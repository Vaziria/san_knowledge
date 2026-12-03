package san_ascii

import (
	"strings"
	"testing"
)

func newTest(t *testing.T, mod func(*Options)) *Renderer {
	t.Helper()
	opt := DefaultOptions()
	opt.Width, opt.Height, opt.Cols = 320, 180, 40
	if mod != nil {
		mod(&opt)
	}
	r, err := NewRenderer(opt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBuiltinCharsetsAndFonts(t *testing.T) {
	for _, font := range FontNames() {
		for _, name := range CharsetNames() {
			t.Run(font+"/"+name, func(t *testing.T) {
				r := newTest(t, func(o *Options) { o.Chars, o.Font = Charsets[name], Fonts[font] })
				if got, want := len([]rune(r.Chars())), len(uniqueRunes(Charsets[name])); got != want {
					t.Fatalf("ramp has %d glyphs, want %d", got, want)
				}
				if r.chars[0] != ' ' || r.cover[0] != 0 {
					t.Fatalf("emptiest glyph is %q (cover %v), want space", r.chars[0], r.cover[0])
				}
				for i := 1; i < len(r.cover); i++ {
					if r.cover[i] < r.cover[i-1] {
						t.Fatalf("ramp not sorted by ink at %d: %q", i, r.Chars())
					}
				}
			})
		}
	}
}

func TestBadOptions(t *testing.T) {
	cases := map[string]struct {
		mod  func(*Options)
		want string
	}{
		"missing glyph": {func(o *Options) { o.Chars = " a漢" }, "no glyph"},
		"one char":      {func(o *Options) { o.Chars = "@@@" }, "at least 2"},
		"colour":        {func(o *Options) { o.Color = "pink" }, "unknown colour"},
		"cols":          {func(o *Options) { o.Cols = 0 }, "cols"},
		"size":          {func(o *Options) { o.Width = 0 }, "width and height"},
		"gamma":         {func(o *Options) { o.Gamma = 0 }, "gamma"},
		"bg":            {func(o *Options) { o.Background = 2 }, "between 0 and 1"},
		"font":          {func(o *Options) { o.Font = []byte("not a font") }, "font"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			opt := DefaultOptions()
			opt.Width, opt.Height, opt.Cols = 320, 180, 40
			c.mod(&opt)
			_, err := NewRenderer(opt)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestGridTilesTheFrame(t *testing.T) {
	for _, sz := range [][3]int{{1920, 1080, 160}, {333, 177, 37}, {1080, 1920, 90}, {64, 64, 64}} {
		r := newTest(t, func(o *Options) { o.Width, o.Height, o.Cols = sz[0], sz[1], sz[2] })
		cols, rows := r.Grid()
		if cols != sz[2] || rows < 1 {
			t.Fatalf("%v: grid %dx%d", sz, cols, rows)
		}
		if r.xs[0] != 0 || r.xs[cols] != sz[0] || r.ys[0] != 0 || r.ys[rows] != sz[1] {
			t.Fatalf("%v: cells do not cover the frame: x %d..%d y %d..%d", sz, r.xs[0], r.xs[cols], r.ys[0], r.ys[rows])
		}
		for i := 1; i <= cols; i++ {
			if w := r.xs[i] - r.xs[i-1]; w < r.maskW-1 || w > r.maskW {
				t.Fatalf("%v: cell %d is %d px wide, mask %d", sz, i, w, r.maskW)
			}
		}
	}
}

func TestDefaultGridIsAboutTwoToOne(t *testing.T) {
	r := newTest(t, func(o *Options) { o.Width, o.Height, o.Cols = 1920, 1080, 160 })
	w, h, _ := r.Cell()
	if ratio := float64(h) / float64(w); ratio < 1.4 || ratio > 2.2 {
		t.Fatalf("cell %dx%d, ratio %.2f", w, h, ratio)
	}
}

func frame(r *Renderer, c [3]byte) []byte {
	cols, rows := r.Grid()
	src := make([]byte, cols*rows*3)
	for i := 0; i < len(src); i += 3 {
		src[i], src[i+1], src[i+2] = c[0], c[1], c[2]
	}
	return src
}

func mean(b []byte) (m [3]float64) {
	for i := 0; i < len(b); i += 3 {
		for k := range 3 {
			m[k] += float64(b[i+k])
		}
	}
	for k := range 3 {
		m[k] /= float64(len(b) / 3)
	}
	return m
}

func TestBlackStaysBlack(t *testing.T) {
	r := newTest(t, nil)
	w, h := r.Size()
	dst := make([]byte, w*h*3)
	for i := range dst {
		dst[i] = 7 // prove every pixel is written
	}
	for range 3 {
		r.Render(dst, frame(r, [3]byte{0, 0, 0}))
	}
	for i, v := range dst {
		if v != 0 {
			t.Fatalf("pixel byte %d = %d, want 0", i, v)
		}
	}
}

func TestWhiteIsBrightAndDense(t *testing.T) {
	r := newTest(t, nil)
	w, h := r.Size()
	dst := make([]byte, w*h*3)
	r.Render(dst, frame(r, [3]byte{255, 255, 255}))
	if r.gLUT[255] != len(r.masks)-1 {
		t.Fatalf("white picks glyph %d, want the densest (%d)", r.gLUT[255], len(r.masks)-1)
	}
	m := mean(dst)
	if m[0] < 80 || m[0] != m[1] || m[1] != m[2] {
		t.Fatalf("mean colour %v, want bright neutral grey", m)
	}
}

func TestBrighterNeverPicksEmptierGlyph(t *testing.T) {
	r := newTest(t, func(o *Options) { o.Chars = Charsets["dense"] })
	src := frame(r, [3]byte{0, 0, 0})
	for i := 0; i < len(src); i += 3 { // a gradient, so levels see a range
		v := byte(i * 255 / len(src))
		src[i], src[i+1], src[i+2] = v, v, v
	}
	w, h := r.Size()
	r.Render(make([]byte, w*h*3), src)
	for v := 1; v < 256; v++ {
		if r.gLUT[v] < r.gLUT[v-1] {
			t.Fatalf("luma %d picks glyph %d, below luma %d's %d", v, r.gLUT[v], v-1, r.gLUT[v-1])
		}
	}
}

func TestDarkSceneStaysDarkish(t *testing.T) {
	r := newTest(t, nil)
	src := frame(r, [3]byte{0, 0, 0})
	for i := 0; i < len(src); i += 3 { // night scene: luma 0..60
		v := byte(i * 60 / len(src))
		src[i], src[i+1], src[i+2] = v, v, v
	}
	w, h := r.Size()
	r.Render(make([]byte, w*h*3), src)
	if r.hi < 128 {
		t.Fatalf("levels stretched a dark scene to hi=%v, want >= 128", r.hi)
	}
	if r.tLUT[60] >= 0.9 {
		t.Fatalf("the darkest scene's brightest pixel maps to %.2f, want it below full", r.tLUT[60])
	}
}

func TestFlatFramesKeepTheirTone(t *testing.T) {
	// A solid colour (a title card) must not collapse to black or white.
	for _, c := range []struct {
		v      byte
		lo, hi float64 // allowed t for that grey
	}{{0, 0, 0}, {40, 0.05, 0.5}, {96, 0.25, 0.75}, {180, 0.5, 0.95}, {255, 1, 1}} {
		r := newTest(t, nil)
		w, h := r.Size()
		r.Render(make([]byte, w*h*3), frame(r, [3]byte{c.v, c.v, c.v}))
		if got := r.tLUT[c.v]; got < c.lo || got > c.hi {
			t.Errorf("flat grey %d maps to t=%.2f, want %.2f..%.2f", c.v, got, c.lo, c.hi)
		}
	}
}

func TestLevelsAreSmoothed(t *testing.T) {
	r := newTest(t, nil)
	w, h := r.Size()
	dst := make([]byte, w*h*3)
	grad := func(top int) []byte {
		src := frame(r, [3]byte{})
		for i := 0; i < len(src); i += 3 {
			v := byte(i * top / len(src))
			src[i], src[i+1], src[i+2] = v, v, v
		}
		return src
	}
	r.Render(dst, grad(255))
	hi1 := r.hi
	r.Render(dst, grad(140)) // one darker frame must not jump the range
	if r.hi >= hi1 || r.hi < hi1-0.2*(hi1-140) {
		t.Fatalf("hi went %v -> %v, want a small step down", hi1, r.hi)
	}
}

func TestTintModes(t *testing.T) {
	for mode, dominant := range map[string]int{ColorGreen: 1, ColorAmber: 0} {
		r := newTest(t, func(o *Options) { o.Color = mode })
		w, h := r.Size()
		dst := make([]byte, w*h*3)
		r.Render(dst, frame(r, [3]byte{200, 50, 255}))
		m := mean(dst)
		for k := range 3 {
			if k != dominant && m[k] >= m[dominant] {
				t.Fatalf("%s: mean %v, channel %d should dominate", mode, m, dominant)
			}
		}
	}
}

func TestFullColourKeepsHue(t *testing.T) {
	r := newTest(t, nil)
	w, h := r.Size()
	dst := make([]byte, w*h*3)
	r.Render(dst, frame(r, [3]byte{30, 60, 200}))
	m := mean(dst)
	if !(m[2] > m[1] && m[1] > m[0]) {
		t.Fatalf("blue source rendered as mean %v", m)
	}
}

func TestRenderPanicsOnWrongSizes(t *testing.T) {
	r := newTest(t, nil)
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	r.Render(make([]byte, 10), make([]byte, 10))
}

func TestParseTime(t *testing.T) {
	cases := map[string]float64{"12.5": 12.5, "1:05": 65, "00:01:05.5": 65.5, "0": 0, "2:00:00": 7200}
	for in, want := range cases {
		if got, ok := ParseTime(in); !ok || got != want {
			t.Errorf("ParseTime(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "abc", "-1", "1:2:3:4", "5s"} {
		if _, ok := ParseTime(bad); ok {
			t.Errorf("ParseTime(%q) accepted", bad)
		}
	}
}

func TestParseRate(t *testing.T) {
	cases := map[string]float64{"30/1": 30, "30000/1001": 30000.0 / 1001, "25": 25, "0/0": 0, "": 0, "x/1": 0}
	for in, want := range cases {
		if got := parseRate(in); got != want {
			t.Errorf("parseRate(%q) = %v, want %v", in, got, want)
		}
	}
}

func BenchmarkRender1080p(b *testing.B) {
	opt := DefaultOptions()
	opt.Width, opt.Height = 1920, 1080
	r, err := NewRenderer(opt)
	if err != nil {
		b.Fatal(err)
	}
	src := frame(r, [3]byte{})
	for i := range src {
		src[i] = byte(i * 7)
	}
	dst := make([]byte, 1920*1080*3)
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		r.Render(dst, src)
	}
}
