package score

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"
)

// played is a note as a test plays it: the key, and its start and length in
// beats from the take's start (the count-in bar is beats 0 to 4 in 4/4).
type played struct {
	pitch         int
	beat, length  float64
	early, jitter float64 // seconds let go early, seconds struck late
}

// take records notes at 120 BPM (half a second a beat) in the given settings.
func take(set Settings, notes ...played) Take {
	t := Take{Settings: set}
	beat := 60 / set.BPM
	for _, n := range notes {
		start := n.beat*beat + n.jitter
		end := (n.beat+n.length)*beat - n.early
		t.Events = append(t.Events,
			Event{T: start, Type: On, Note: n.pitch, Vel: 80},
			Event{T: end, Type: Off, Note: n.pitch})
		t.Length = max(t.Length, end)
	}
	// Sort by time as the piano would send them.
	for i := 1; i < len(t.Events); i++ {
		for j := i; j > 0 && t.Events[j].T < t.Events[j-1].T; j-- {
			t.Events[j], t.Events[j-1] = t.Events[j-1], t.Events[j]
		}
	}
	return t
}

func set120() Settings {
	s := DefaultSettings()
	s.BPM = 120
	return s
}

// staffText writes a staff as "C4 q, D4 q, rest h": the pitch names (or
// "rest"), the value's first letter, a dot per dot, and "~" for a tie on.
func staffText(sc Score, staff int) string {
	var parts []string
	for i, m := range sc.Measures {
		if i > 0 {
			parts = append(parts, "|")
		}
		for _, it := range m.Staves[staff] {
			name := "rest"
			if !it.Rest() {
				var ps []string
				for _, p := range it.Pitches {
					sp := Spell(p, sc.Key.Fifths)
					ps = append(ps, sp.Step+map[int]string{-1: "b", 0: "", 1: "#"}[sp.Alter]+fmt.Sprint(sp.Octave))
				}
				name = strings.Join(ps, "+")
			}
			v := map[string]string{"whole": "w", "half": "h", "quarter": "q", "eighth": "8", "16th": "16"}[it.Type]
			if it.MeasureRest {
				v = "bar"
			}
			s := name + " " + v + strings.Repeat(".", it.Dots)
			if it.TieStart {
				s += "~"
			}
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

func TestNotes(t *testing.T) {
	tk := Take{Events: []Event{
		{T: 0.1, Type: On, Note: 60, Vel: 70},
		{T: 0.2, Type: On, Note: 64, Vel: 71},
		{T: 0.3, Type: On, Note: 60, Vel: 72}, // again, before it was let go
		{T: 0.4, Type: Off, Note: 60},
		{T: 0.5, Type: Off, Note: 67}, // never pressed
		{T: 0.6, Type: Pedal, Value: 127},
	}}
	got := tk.Notes(1.0)
	want := []Note{{60, 70, 0.1, 0.3}, {64, 71, 0.2, 1.0}, {60, 72, 0.3, 0.4}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Notes = %v, want %v", got, want)
	}
}

func TestBuild(t *testing.T) {
	cases := []struct {
		name         string
		set          Settings
		notes        []played
		treble, bass string
		start        float64
		measures     int
	}{{
		name: "melody after the count-in, played a little loose",
		set:  set120(),
		notes: []played{
			{pitch: 60, beat: 4, length: 1, early: 0.05, jitter: 0.03},
			{pitch: 62, beat: 5, length: 1, early: 0.1, jitter: -0.02},
			{pitch: 64, beat: 6, length: 2, early: 0.04},
		},
		treble: "C4 q, D4 q, E4 h", bass: "rest bar", start: 2, measures: 1,
	}, {
		name:   "a note held over the barline is tied",
		set:    set120(),
		notes:  []played{{pitch: 67, beat: 6, length: 4}},
		treble: "rest h, G4 h~, |, G4 h, rest h", bass: "rest bar, |, rest bar", start: 2, measures: 2,
	}, {
		name: "hands split at middle C, chords",
		set:  set120(),
		notes: []played{
			{pitch: 48, beat: 4, length: 4}, {pitch: 55, beat: 4, length: 4},
			{pitch: 64, beat: 4, length: 4}, {pitch: 67, beat: 4, length: 4}, {pitch: 72, beat: 4, length: 4},
		},
		treble: "E4+G4+C5 w", bass: "C3+G3 w", start: 2, measures: 1,
	}, {
		name:   "rests fall on the beats",
		set:    set120(),
		notes:  []played{{pitch: 69, beat: 5, length: 1}},
		treble: "rest q, A4 q, rest h", bass: "rest bar", start: 2, measures: 1,
	}, {
		name: "pop syncopation: eighth, quarter, eighth, half",
		set:  set120(),
		notes: []played{
			{pitch: 72, beat: 4, length: 0.5}, {pitch: 74, beat: 4.5, length: 1},
			{pitch: 76, beat: 5.5, length: 0.5}, {pitch: 77, beat: 6, length: 2},
		},
		treble: "C5 8, D5 q, E5 8, F5 h", bass: "rest bar", start: 2, measures: 1,
	}, {
		name: "staccato quarters are written as quarters, a real gap as a rest",
		set:  set120(),
		notes: []played{
			{pitch: 60, beat: 4, length: 1, early: 0.25}, {pitch: 62, beat: 5, length: 1, early: 0.25},
			{pitch: 64, beat: 6, length: 0.5},
		},
		treble: "C4 q, D4 q, E4 8, rest 8, rest q", bass: "rest bar", start: 2, measures: 1,
	}, {
		name: "3/4: a full bar is a dotted half",
		set: func() Settings {
			s := set120()
			s.Beats = 3
			return s
		}(),
		notes:  []played{{pitch: 65, beat: 3, length: 3}, {pitch: 53, beat: 3, length: 1}},
		treble: "F4 h.", bass: "F3 q, rest q, rest q", start: 1.5, measures: 1,
	}, {
		name: "an eighth-note grid snaps sixteenths away",
		set: func() Settings {
			s := set120()
			s.Grid = 8
			return s
		}(),
		// Struck 70 ms late: a sixteenth late on a sixteenth grid, on the beat on an eighth grid.
		notes:  []played{{pitch: 60, beat: 4, length: 1, jitter: 0.07}, {pitch: 62, beat: 5, length: 3}},
		treble: "C4 q, D4 h.", bass: "rest bar", start: 2, measures: 1,
	}, {
		name:   "a pickup in the count-in bar keeps that bar",
		set:    set120(),
		notes:  []played{{pitch: 67, beat: 3, length: 1}, {pitch: 72, beat: 4, length: 4}},
		treble: "rest h, rest q, G4 q, |, C5 w", bass: "rest bar, |, rest bar", start: 0, measures: 2,
	}, {
		name:   "nothing played is one empty bar",
		set:    set120(),
		treble: "rest bar", bass: "rest bar", start: 0, measures: 1,
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tk := take(c.set, c.notes...)
			sc := Build(tk, tk.Length)
			if got := staffText(sc, 0); got != c.treble {
				t.Errorf("treble = %q, want %q", got, c.treble)
			}
			if got := staffText(sc, 1); got != c.bass {
				t.Errorf("bass = %q, want %q", got, c.bass)
			}
			if sc.Start != c.start {
				t.Errorf("Start = %v, want %v", sc.Start, c.start)
			}
			if len(sc.Measures) != c.measures {
				t.Errorf("%d measures, want %d", len(sc.Measures), c.measures)
			}
			// Every measure is full on both staves.
			for i, m := range sc.Measures {
				for s, items := range m.Staves {
					sum := 0
					for _, it := range items {
						sum += it.Dur
					}
					if sum != c.set.MeasureLength() {
						t.Errorf("measure %d staff %d holds %d sixteenths, want %d", i+1, s+1, sum, c.set.MeasureLength())
					}
				}
			}
		})
	}
}

func TestBuildHeldNoteGrowsUntil(t *testing.T) {
	tk := Take{Settings: set120(), Events: []Event{{T: 2, Type: On, Note: 60, Vel: 80}}}
	if got := staffText(Build(tk, 2.5), 0); got != "C4 q, rest q, rest h" {
		t.Errorf("at 2.5 s: %q", got)
	}
	if got := staffText(Build(tk, 4), 0); got != "C4 w" {
		t.Errorf("at 4 s: %q", got)
	}
}

func TestSpell(t *testing.T) {
	cases := []struct {
		midi, fifths int
		want         string
	}{
		{60, 0, "C4"}, {61, 0, "C#4"}, {63, 0, "Eb4"}, {66, 0, "F#4"}, {68, 0, "G#4"}, {70, 0, "Bb4"},
		{66, 1, "F#4"}, {65, 1, "F4"}, {70, -1, "Bb4"}, {61, -1, "Db4"}, {63, 2, "D#4"}, {63, -3, "Eb4"},
		{65, 6, "E#4"}, {71, -6, "Cb5"}, {60, 7, "B#3"}, {64, -7, "Fb4"}, {21, 0, "A0"}, {108, 0, "C8"},
	}
	for _, c := range cases {
		p := Spell(c.midi, c.fifths)
		got := p.Step + map[int]string{-1: "b", 0: "", 1: "#"}[p.Alter] + fmt.Sprint(p.Octave)
		if got != c.want {
			t.Errorf("Spell(%d, %d) = %s, want %s", c.midi, c.fifths, got, c.want)
		}
	}
}

func TestGuessKey(t *testing.T) {
	scale := func(pitches ...int) []Note {
		var ns []Note
		for i, p := range pitches {
			ns = append(ns, Note{Pitch: p, Start: float64(i), End: float64(i) + 1})
		}
		return ns
	}
	cases := []struct {
		name  string
		notes []Note
		want  string
	}{
		{"C major scale", scale(60, 62, 64, 65, 67, 69, 71, 72, 67, 64, 60), "C major"},
		{"D major scale", scale(62, 64, 66, 67, 69, 71, 73, 74, 69, 66, 62), "D major"},
		{"F major scale", scale(65, 67, 69, 70, 72, 74, 76, 77, 72, 69, 65), "F major"},
		{"A harmonic minor", scale(57, 59, 60, 62, 64, 65, 68, 69, 64, 60, 57, 64, 57), "A minor"},
		{"too few notes", scale(61, 66), "C major"},
	}
	for _, c := range cases {
		if got := GuessKey(c.notes).Name(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestMusicXML(t *testing.T) {
	// C#, C# again, then C natural in one measure; a tie into the next.
	tk := take(set120(),
		played{pitch: 61, beat: 4, length: 1}, played{pitch: 61, beat: 5, length: 1},
		played{pitch: 60, beat: 6, length: 3}, played{pitch: 48, beat: 4, length: 4})
	zero := 0
	tk.Settings.Key = &zero
	sc := Build(tk, tk.Length)
	out := sc.MusicXML("Lagu <baru> & lama")

	// Well-formed, every element closed.
	dec := xml.NewDecoder(bytes.NewReader(out))
	dec.Strict = true
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("not well-formed: %v\n%s", err, out)
		}
	}
	var doc struct {
		Title string `xml:"work>work-title"`
		Parts []struct {
			Measures []struct {
				Notes []struct {
					Step       string    `xml:"pitch>step"`
					Alter      int       `xml:"pitch>alter"`
					Accidental string    `xml:"accidental"`
					Staff      int       `xml:"staff"`
					Rest       *struct{} `xml:"rest"`
					Ties       []struct {
						Type string `xml:"type,attr"`
					} `xml:"tie"`
				} `xml:"note"`
			} `xml:"measure"`
		} `xml:"part"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Lagu <baru> & lama" {
		t.Errorf("title %q", doc.Title)
	}
	var treble []string
	for _, m := range doc.Parts[0].Measures {
		for _, n := range m.Notes {
			if n.Staff != 1 {
				continue
			}
			s := "rest"
			if n.Rest == nil {
				s = n.Step + fmt.Sprint(n.Alter) + "[" + n.Accidental + "]"
			}
			for _, tie := range n.Ties {
				s += "~" + tie.Type
			}
			treble = append(treble, s)
		}
	}
	want := "C1[sharp] C1[] C0[natural]~start C0[]~stop rest rest"
	if got := strings.Join(treble, " "); got != want {
		t.Errorf("treble notes:\n got %s\nwant %s", got, want)
	}
	for _, s := range []string{"<fifths>0</fifths>", "<beats>4</beats>", "<per-minute>120</per-minute>",
		`<clef number="2"><sign>F</sign>`, "<backup><duration>16</duration></backup>"} {
		if !bytes.Contains(out, []byte(s)) {
			t.Errorf("missing %s", s)
		}
	}
}

func TestMIDI(t *testing.T) {
	tk := take(set120(), played{pitch: 60, beat: 4, length: 1}, played{pitch: 64, beat: 5, length: 1})
	tk.Name = "Tes"
	tk.Events = append(tk.Events, Event{T: 2.25, Type: Pedal, Value: 127})
	tk.Events = append(tk.Events, Event{T: 4.0, Type: On, Note: 67, Vel: 200}) // held at the end
	tk.Length = 4.5
	sc := Build(tk, tk.Length)
	out := sc.MIDI(tk)

	if string(out[:4]) != "MThd" || string(out[14:18]) != "MTrk" {
		t.Fatalf("bad chunks: %q", out[:18])
	}
	var hdr [3]uint16
	binary.Read(bytes.NewReader(out[8:14]), binary.BigEndian, &hdr)
	if hdr != [3]uint16{0, 1, 480} {
		t.Errorf("header %v", hdr)
	}
	if n := binary.BigEndian.Uint32(out[18:22]); int(n) != len(out)-22 {
		t.Errorf("track length %d, file has %d", n, len(out)-22)
	}
	// Read the track back.
	r := bytes.NewReader(out[22:])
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
	var got []string
	for r.Len() > 0 {
		tick += readVar()
		status, _ := r.ReadByte()
		if status == 0xFF {
			kind, _ := r.ReadByte()
			data := make([]byte, readVar())
			r.Read(data)
			if kind == 0x51 {
				got = append(got, fmt.Sprintf("%d tempo %d", tick, int(data[0])<<16|int(data[1])<<8|int(data[2])))
			}
			continue
		}
		d1, _ := r.ReadByte()
		d2, _ := r.ReadByte()
		got = append(got, fmt.Sprintf("%d %X %d %d", tick, status, d1, d2))
	}
	want := "0 tempo 500000, 0 90 60 80, 240 B0 64 127, 480 80 60 64, 480 90 64 80, 960 80 64 64, 1920 90 67 127, 2400 80 67 64"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("track:\n got %s\nwant %s", s, want)
	}
}

func TestCheck(t *testing.T) {
	if err := DefaultSettings().Check(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Settings){
		func(s *Settings) { s.BPM = 5 },
		func(s *Settings) { s.Beats = 0 },
		func(s *Settings) { s.BeatType = 8 },
		func(s *Settings) { s.Grid = 4 },
		func(s *Settings) { k := 8; s.Key = &k },
		func(s *Settings) { s.Split = 10 },
	}
	for i, f := range bad {
		s := DefaultSettings()
		f(&s)
		if s.Check() == nil {
			t.Errorf("case %d: no error for %+v", i, s)
		}
	}
}
