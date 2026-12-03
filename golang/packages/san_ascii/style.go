package san_ascii

import (
	"fmt"
	"strconv"
	"strings"
)

// Style is a named look: the few Options that change it most. Empty fields
// keep DefaultOptions' value. It reads from YAML as a mapping
//
//	{name: mono-dots, color: mono, charset: dots, cols: 200}
//
// or, like every text form (an environment variable, a flag), as the
// space-separated "key=value" list ParseStyle reads:
//
//	name=mono-dots color=mono charset=dots cols=200 bg=0.6
type Style struct {
	Name    string `yaml:"name"`
	Color   string `yaml:"color"`   // ColorFull, ColorMono, ColorGreen or ColorAmber; "" = ColorFull
	Charset string `yaml:"charset"` // a Charsets name; "" = "standard"
	Cols    int    `yaml:"cols"`    // characters per row; 0 = DefaultOptions' 160
	// Background is the cell background (Options.Background); nil keeps the
	// default 0.22, so 0 (pure black) can be asked for.
	Background *float64 `yaml:"bg"`
}

// ParseStyle reads a Style from "key=value" pairs separated by spaces or
// tabs: name, color, charset, cols, bg. A pair may come in any order; an
// unknown key or a bad value is an error.
func ParseStyle(s string) (Style, error) {
	var st Style
	for _, f := range strings.Fields(s) {
		k, v, ok := strings.Cut(f, "=")
		if !ok || v == "" {
			return Style{}, fmt.Errorf("san_ascii: style %q: %q is not key=value", s, f)
		}
		switch strings.ToLower(k) {
		case "name":
			st.Name = v
		case "color":
			st.Color = v
		case "charset":
			st.Charset = v
		case "cols":
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return Style{}, fmt.Errorf("san_ascii: style %q: cols %q is not a positive number", s, v)
			}
			st.Cols = n
		case "bg":
			b, err := strconv.ParseFloat(v, 64)
			if err != nil || b < 0 || b > 1 {
				return Style{}, fmt.Errorf("san_ascii: style %q: bg %q is not between 0 and 1", s, v)
			}
			st.Background = &b
		default:
			return Style{}, fmt.Errorf("san_ascii: style %q: unknown key %q (name, color, charset, cols, bg)", s, k)
		}
	}
	if _, err := st.Options(); err != nil {
		return Style{}, err
	}
	return st, nil
}

// UnmarshalText reads the ParseStyle form, so a Style can come from text
// (YAML scalars, environment variables).
func (s *Style) UnmarshalText(b []byte) error {
	st, err := ParseStyle(string(b))
	if err != nil {
		return err
	}
	*s = st
	return nil
}

// String is the ParseStyle form of s, the fields that are set only.
func (s Style) String() string {
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	add("name", s.Name)
	add("color", s.Color)
	add("charset", s.Charset)
	if s.Cols > 0 {
		add("cols", strconv.Itoa(s.Cols))
	}
	if s.Background != nil {
		add("bg", strconv.FormatFloat(*s.Background, 'f', -1, 64))
	}
	return strings.Join(parts, " ")
}

// Label names s for logs and records: its Name, else its String.
func (s Style) Label() string {
	if s.Name != "" {
		return s.Name
	}
	return s.String()
}

// Options is DefaultOptions with s applied. It checks the colour mode and
// the charset name; the rest is checked by NewRenderer once the size is
// known.
func (s Style) Options() (Options, error) {
	opt := DefaultOptions()
	switch s.Color {
	case "", ColorFull:
	case ColorMono, ColorGreen, ColorAmber:
		opt.Color = s.Color
	default:
		return Options{}, fmt.Errorf("san_ascii: style %q: unknown color %q (color, mono, green, amber)", s.Label(), s.Color)
	}
	if s.Charset != "" {
		c, ok := Charsets[s.Charset]
		if !ok {
			return Options{}, fmt.Errorf("san_ascii: style %q: unknown charset %q (use %s)", s.Label(), s.Charset, strings.Join(CharsetNames(), ", "))
		}
		opt.Chars = c
	}
	if s.Cols < 0 {
		return Options{}, fmt.Errorf("san_ascii: style %q: cols must be positive", s.Label())
	}
	if s.Cols > 0 {
		opt.Cols = s.Cols
	}
	if s.Background != nil {
		if *s.Background < 0 || *s.Background > 1 {
			return Options{}, fmt.Errorf("san_ascii: style %q: bg must be between 0 and 1", s.Label())
		}
		opt.Background = *s.Background
	}
	return opt, nil
}

// FitSize is the output size for a source of w×h pixels whose longer side
// is scaled to maxSide (up or down), keeping the aspect ratio, both sides
// even (x264 in yuv420p needs that). maxSide <= 0 keeps the source's size,
// made even.
func FitSize(w, h, maxSide int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if maxSide > 0 {
		if w >= h {
			h = int(float64(h)*float64(maxSide)/float64(w) + 0.5)
			w = maxSide
		} else {
			w = int(float64(w)*float64(maxSide)/float64(h) + 0.5)
			h = maxSide
		}
	}
	even := func(n int) int { return max(n+n%2, 2) }
	return even(w), even(h)
}
