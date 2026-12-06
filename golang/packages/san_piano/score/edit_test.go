package score

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestWrittenRoundTrip checks that the notes a score writes, given back as
// hand edits, write the same score: editing starts from what is shown.
func TestWrittenRoundTrip(t *testing.T) {
	for _, tk := range sampleTakes() {
		if tk.Edited != nil {
			continue
		}
		sc := Build(tk, tk.Length)
		again := tk
		again.Edited = &Edits{Notes: sc.Written, Bars: len(sc.Measures)}
		sc2 := Build(again, again.Length)
		if !sc2.Edited || sc.Edited {
			t.Fatalf("Edited: %v then %v", sc.Edited, sc2.Edited)
		}
		for staff := range 2 {
			if a, b := staffText(sc, staff), staffText(sc2, staff); a != b {
				t.Errorf("staff %d changed:\n played %s\n edited %s", staff+1, a, b)
			}
		}
		if !reflect.DeepEqual(sc.Written, sc2.Written) {
			t.Errorf("Written changed:\n%v\n%v", sc.Written, sc2.Written)
		}
		if sc2.Start != 0 {
			t.Errorf("an edited score starts at %v, want 0", sc2.Start)
		}
	}
}

func TestEdited(t *testing.T) {
	tk := Take{Settings: set120(), Length: 99, Events: []Event{{T: 2, Type: On, Note: 60, Vel: 50}}}
	tk.Edited = &Edits{Bars: 4, Notes: []Written{
		{Pitch: 67, Start: 32, Dur: 4, Vel: 70}, // bar 3, beat 1
		{Pitch: 64, Start: 32, Dur: 8, Vel: 60}, // a chord: it lasts as long as its longest note
		{Pitch: 72, Start: 36, Dur: 2, Vel: 80},
		{Pitch: 48, Start: 0, Dur: 16, Vel: 90},
	}}
	sc := Build(tk, tk.Length)
	if got := staffText(sc, 0); got != "rest bar, |, rest bar, |, E4+G4 q, C5 8, rest 8, rest h, |, rest bar" {
		t.Errorf("treble %q", got)
	}
	if got := staffText(sc, 1); got != "C3 w, |, rest bar, |, rest bar, |, rest bar" {
		t.Errorf("bass %q", got)
	}
	want := []Written{{48, 0, 16, 90}, {64, 32, 4, 60}, {67, 32, 4, 70}, {72, 36, 2, 80}}
	if !reflect.DeepEqual(sc.Written, want) {
		t.Errorf("Written %v", sc.Written)
	}
	if sc.Notes != 4 || len(sc.Measures) != 4 {
		t.Errorf("%d notes, %d bars", sc.Notes, len(sc.Measures))
	}

	// The MIDI file has the edited notes on the beat, not what was played.
	got := midiNotes(t, sc.MIDI(tk))
	if w := "0 90 48 90, 1920 80 48 64, 3840 90 64 60, 3840 90 67 70, 4320 80 64 64, 4320 80 67 64, 4320 90 72 80, 4560 80 72 64"; got != w {
		t.Errorf("MIDI notes:\n got %s\nwant %s", got, w)
	}
}

// midiNotes reads the note messages of a format 0 file as "tick status key velocity".
func midiNotes(t *testing.T, data []byte) string {
	t.Helper()
	r := bytes.NewReader(data[22:])
	readVar := func() int {
		n := 0
		for {
			c, _ := r.ReadByte()
			n = n<<7 | int(c&0x7F)
			if c < 0x80 {
				return n
			}
		}
	}
	tick := 0
	var out []string
	for r.Len() > 0 {
		tick += readVar()
		status, _ := r.ReadByte()
		if status == 0xFF {
			r.ReadByte()
			r.Seek(int64(readVar()), io.SeekCurrent)
			continue
		}
		d1, _ := r.ReadByte()
		d2, _ := r.ReadByte()
		if status&0xE0 == 0x80 {
			out = append(out, fmt.Sprintf("%d %X %d %d", tick, status, d1, d2))
		}
	}
	return strings.Join(out, ", ")
}

func TestEditsCheck(t *testing.T) {
	set := set120()
	ok := Edits{Bars: 2, Notes: []Written{{60, 0, 4, 80}, {21, 16, 16, 1}, {108, 30, 2, 127}}}
	if err := ok.Check(set); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Edits{
		{Bars: -1},
		{Bars: MaxBars + 1},
		{Notes: []Written{{20, 0, 4, 80}}},
		{Notes: []Written{{109, 0, 4, 80}}},
		{Notes: []Written{{60, -1, 4, 80}}},
		{Notes: []Written{{60, 0, 0, 80}}},
		{Notes: []Written{{60, MaxBars * 16, 1, 80}}},
		{Notes: []Written{{60, 0, 4, 0}}},
		{Notes: make([]Written, MaxNotes+1)},
	} {
		if bad.Check(set) == nil {
			t.Errorf("no error for %+v", bad.Notes[:min(len(bad.Notes), 1)])
		}
	}
}

func TestMXL(t *testing.T) {
	tk := take(set120(), played{pitch: 60, beat: 4, length: 2})
	sc := Build(tk, tk.Length)
	data := sc.MXL("Tes")
	if !bytes.Equal(data, sc.MXL("Tes")) {
		t.Error("the same score gives different bytes")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, " ") != "mimetype META-INF/container.xml score.musicxml" {
		t.Fatalf("entries %v", names)
	}
	if zr.File[0].Method != zip.Store {
		t.Error("mimetype is compressed")
	}
	read := func(i int) string {
		rc, _ := zr.File[i].Open()
		defer rc.Close()
		b, _ := io.ReadAll(rc)
		return string(b)
	}
	if read(0) != "application/vnd.recordare.musicxml" {
		t.Errorf("mimetype %q", read(0))
	}
	if !strings.Contains(read(1), `full-path="score.musicxml"`) {
		t.Errorf("container.xml %s", read(1))
	}
	if read(2) != string(sc.MusicXML("Tes")) {
		t.Error("score.musicxml differs from MusicXML")
	}
}

// sampleTakes are takes covering what the score writes: the cases of
// TestBuild, chromatic runs in every key, a hand-edited take, chords, ties
// and rests in 2/4 to 6/4, and a long bass note.
func sampleTakes() []Take {
	var takes []Take
	s120 := set120()
	takes = append(takes,
		take(s120, played{pitch: 60, beat: 4, length: 1, early: 0.05}, played{pitch: 62, beat: 5, length: 1},
			played{pitch: 64, beat: 6, length: 2}),
		take(s120, played{pitch: 67, beat: 6, length: 4}),
		take(s120, played{pitch: 48, beat: 4, length: 4}, played{pitch: 55, beat: 4, length: 4},
			played{pitch: 64, beat: 4, length: 4}, played{pitch: 67, beat: 4, length: 4}, played{pitch: 72, beat: 4, length: 4}),
		take(s120, played{pitch: 72, beat: 4, length: 0.5}, played{pitch: 74, beat: 4.5, length: 1},
			played{pitch: 76, beat: 5.5, length: 0.5}, played{pitch: 77, beat: 6, length: 2}),
		take(s120, played{pitch: 67, beat: 3, length: 1}, played{pitch: 72, beat: 4, length: 4}),
		take(s120),
	)
	for fifths := -7; fifths <= 7; fifths++ {
		set := s120
		set.Key = &fifths
		var ps []played
		for i := range 25 {
			ps = append(ps, played{pitch: 55 + i, beat: 4 + float64(i)*0.75, length: 0.75})
		}
		takes = append(takes, take(set, ps...))
	}
	for beats := 2; beats <= 6; beats++ {
		set := s120
		set.Beats = beats
		takes = append(takes, take(set,
			played{pitch: 41, beat: float64(beats), length: 7}, played{pitch: 65, beat: float64(beats) + 0.25, length: 1.5},
			played{pitch: 69, beat: float64(beats) + 2, length: 0.25}, played{pitch: 70, beat: float64(beats) + 3.5, length: 3}))
	}
	eighths := s120
	eighths.Grid = 8
	takes = append(takes, take(eighths, played{pitch: 60, beat: 4.25, length: 0.75}, played{pitch: 62, beat: 5, length: 3}))
	edited := take(s120, played{pitch: 60, beat: 4, length: 1})
	edited.Edited = &Edits{Bars: 3, Notes: []Written{{61, 1, 3, 80}, {66, 4, 6, 80}, {70, 4, 6, 80}, {40, 20, 9, 80}}}
	takes = append(takes, edited)
	return takes
}

// TestSchema validates the MusicXML of every sample take, and the .mxl
// container, against the official MusicXML 4.0 schemas (testdata/schema)
// with xmllint. It needs node and web/node_modules (build.sh installs them);
// without them it is skipped, unless SAN_PIANO_SCHEMA=1 asks for it.
func TestSchema(t *testing.T) {
	node, err := exec.LookPath("node")
	script := filepath.Join("..", "web", "scripts", "validate-xml.mjs")
	if _, serr := os.Stat(filepath.Join("..", "web", "node_modules", "xmllint-wasm")); err != nil || serr != nil {
		if os.Getenv("SAN_PIANO_SCHEMA") != "" {
			t.Fatal("the schema check needs node and web/node_modules (npm ci in web)")
		}
		t.Skip("the schema check needs node and web/node_modules: run build.sh, or npm ci in web")
	}
	dir := t.TempDir()
	var scores []string
	var mxls [][]byte
	for i, tk := range sampleTakes() {
		sc := Build(tk, tk.Length)
		f := filepath.Join(dir, fmt.Sprintf("take%02d.musicxml", i))
		if err := os.WriteFile(f, sc.MusicXML(fmt.Sprintf("Tes %d <&>", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		scores = append(scores, f)
		mxls = append(mxls, sc.MXL("Tes"))
	}
	zr, err := zip.NewReader(bytes.NewReader(mxls[0]), int64(len(mxls[0])))
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := zr.File[1].Open()
	container, _ := io.ReadAll(rc)
	rc.Close()
	containerFile := filepath.Join(dir, "container.xml")
	os.WriteFile(containerFile, container, 0o644)

	run := func(schema string, files ...string) ([]byte, error) {
		abs, _ := filepath.Abs(filepath.Join("testdata", "schema", schema))
		cmd := exec.Command(node, append([]string{filepath.Base(script), abs}, files...)...)
		cmd.Dir = filepath.Dir(script)
		return cmd.CombinedOutput()
	}
	for schema, files := range map[string][]string{"musicxml.xsd": scores, "container.xsd": {containerFile}} {
		out, err := run(schema, files...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", schema, err, out)
		}
		t.Logf("%s: %s", schema, strings.TrimSpace(string(out)))
	}

	// The check catches a mistake: <type> before <duration> in a note.
	good, _ := os.ReadFile(scores[0])
	bad := bytes.Replace(good, []byte("<duration>4</duration><voice>1</voice><type>quarter</type>"),
		[]byte("<type>quarter</type><duration>4</duration><voice>1</voice>"), 1)
	if bytes.Equal(bad, good) {
		t.Fatal("found no note to break")
	}
	badFile := filepath.Join(dir, "bad.musicxml")
	os.WriteFile(badFile, bad, 0o644)
	if out, err := run("musicxml.xsd", badFile); err == nil || !strings.Contains(string(out), "type") {
		t.Errorf("a broken file passed: %v\n%s", err, out)
	}
}
