package san_ascii

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseStyle(t *testing.T) {
	st, err := ParseStyle("name=cb  color=color charset=blocks cols=90 bg=0.6")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "cb" || st.Color != "color" || st.Charset != "blocks" || st.Cols != 90 || st.Background == nil || *st.Background != 0.6 {
		t.Fatalf("parsed %+v", st)
	}
	if got := st.String(); got != "name=cb color=color charset=blocks cols=90 bg=0.6" {
		t.Fatalf("String() = %q", got)
	}
	back, err := ParseStyle(st.String())
	if err != nil || back.String() != st.String() {
		t.Fatalf("round trip: %+v %v", back, err)
	}

	opt, err := st.Options()
	if err != nil {
		t.Fatal(err)
	}
	if opt.Cols != 90 || opt.Chars != Charsets["blocks"] || opt.Background != 0.6 || opt.Color != ColorFull {
		t.Fatalf("options %+v", opt)
	}

	zero := 0.0
	opt, _ = Style{Background: &zero}.Options()
	if opt.Background != 0 {
		t.Fatalf("bg=0 must give pure black, got %v", opt.Background)
	}
	opt, _ = Style{}.Options()
	def := DefaultOptions()
	if opt.Cols != def.Cols || opt.Background != def.Background || opt.Chars != def.Chars {
		t.Fatalf("empty style must keep the defaults: %+v", opt)
	}
}

func TestParseStyleErrors(t *testing.T) {
	for _, s := range []string{
		"color=pink", "charset=nope", "cols=0", "cols=x", "bg=2", "bg=-1", "size=3", "green",
	} {
		if _, err := ParseStyle(s); err == nil {
			t.Errorf("%q: no error", s)
		}
	}
}

func TestStyleYAML(t *testing.T) {
	var got struct {
		Styles []Style `yaml:"styles"`
	}
	src := `styles:
  - {name: mono-dots, color: mono, charset: dots, cols: 200}
  - name=amber color=amber charset=blocks cols=120
  - {name: black, bg: 0}
`
	if err := yaml.Unmarshal([]byte(src), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Styles) != 3 {
		t.Fatalf("styles %+v", got.Styles)
	}
	if s := got.Styles[0]; s.Name != "mono-dots" || s.Cols != 200 || s.Charset != "dots" {
		t.Fatalf("mapping form: %+v", s)
	}
	if s := got.Styles[1]; s.Name != "amber" || s.Cols != 120 || s.Color != "amber" {
		t.Fatalf("text form: %+v", s)
	}
	if s := got.Styles[2]; s.Background == nil || *s.Background != 0 {
		t.Fatalf("bg 0: %+v", s)
	}
	if err := yaml.Unmarshal([]byte("styles: [\"color=pink\"]"), &got); err == nil || !strings.Contains(err.Error(), "pink") {
		t.Fatalf("bad text style: %v", err)
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range []struct{ w, h, max, ww, wh int }{
		{1920, 1080, 1280, 1280, 720},
		{1080, 1920, 1280, 720, 1280},
		{640, 360, 1280, 1280, 720},
		{853, 480, 0, 854, 480},
		{1000, 333, 1280, 1280, 426},
		{0, 100, 1280, 0, 0},
	} {
		w, h := FitSize(c.w, c.h, c.max)
		if w != c.ww || h != c.wh {
			t.Errorf("FitSize(%d, %d, %d) = %dx%d, want %dx%d", c.w, c.h, c.max, w, h, c.ww, c.wh)
		}
	}
}
