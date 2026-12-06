package score

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// MusicXML writes the score as a MusicXML 4.0 file: one piano part on a
// grand staff, which MuseScore, Sibelius, Finale and Dorico open. The page
// draws the same file.
func (sc Score) MusicXML(title string) []byte {
	set := sc.Settings
	var b bytes.Buffer
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	w("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"no\"?>\n")
	w("<!DOCTYPE score-partwise PUBLIC \"-//Recordare//DTD MusicXML 4.0 Partwise//EN\" \"http://www.musicxml.org/dtds/partwise.dtd\">\n")
	w("<score-partwise version=\"4.0\">\n")
	if title != "" {
		w("  <work><work-title>%s</work-title></work>\n", esc(title))
	}
	w("  <identification><encoding><software>san_piano</software></encoding></identification>\n")
	w("  <part-list><score-part id=\"P1\"><part-name>Piano</part-name></score-part></part-list>\n")
	w("  <part id=\"P1\">\n")
	for i, meas := range sc.Measures {
		w("    <measure number=\"%d\">\n", i+1)
		if i == 0 {
			w("      <attributes>\n")
			w("        <divisions>%d</divisions>\n", unitsPerQuarter)
			w("        <key><fifths>%d</fifths><mode>%s</mode></key>\n", sc.Key.Fifths, sc.Key.Mode())
			w("        <time><beats>%d</beats><beat-type>%d</beat-type></time>\n", set.Beats, set.BeatType)
			w("        <staves>2</staves>\n")
			w("        <clef number=\"1\"><sign>G</sign><line>2</line></clef>\n")
			w("        <clef number=\"2\"><sign>F</sign><line>4</line></clef>\n")
			w("      </attributes>\n")
			w("      <direction placement=\"above\"><direction-type><metronome><beat-unit>quarter</beat-unit>"+
				"<per-minute>%s</per-minute></metronome></direction-type><staff>1</staff><sound tempo=\"%s\"/></direction>\n",
				num(set.BPM), num(set.BPM))
		}
		for staff, items := range meas.Staves {
			if staff == 1 {
				w("      <backup><duration>%d</duration></backup>\n", set.MeasureLength())
			}
			writeStaff(&b, items, staff, sc.Key.Fifths)
		}
		w("    </measure>\n")
	}
	w("  </part>\n</score-partwise>\n")
	return b.Bytes()
}

// writeStaff writes one staff's items of a measure. An accidental is written
// where a note differs from the key signature or from an earlier note on the
// same line in the measure, as engravers do; a note tied over from the bar
// before keeps its sound without one.
func writeStaff(b *bytes.Buffer, items []Item, staff, fifths int) {
	voice := 1 + staff*4 // voice 1 on the treble staff, 5 on the bass staff, by custom
	alters := keyAlters(fifths)
	current := map[string]int{} // step+octave -> alter in force
	for _, it := range items {
		if it.Rest() {
			fmt.Fprintf(b, "      <note>")
			if it.MeasureRest {
				fmt.Fprintf(b, "<rest measure=\"yes\"/><duration>%d</duration><voice>%d</voice>", it.Dur, voice)
			} else {
				fmt.Fprintf(b, "<rest/><duration>%d</duration><voice>%d</voice><type>%s</type>%s",
					it.Dur, voice, it.Type, strings.Repeat("<dot/>", it.Dots))
			}
			fmt.Fprintf(b, "<staff>%d</staff></note>\n", staff+1)
			continue
		}
		for i, midi := range it.Pitches {
			p := Spell(midi, fifths)
			line := fmt.Sprintf("%s%d", p.Step, p.Octave)
			inForce, ok := current[line]
			if !ok {
				inForce = alters[stepIndex(p.Step)]
			}
			accidental := ""
			if !it.TieStop && p.Alter != inForce {
				accidental = map[int]string{-1: "flat", 0: "natural", 1: "sharp"}[p.Alter]
			}
			if !it.TieStop {
				current[line] = p.Alter
			}

			fmt.Fprintf(b, "      <note>")
			if i > 0 {
				fmt.Fprintf(b, "<chord/>")
			}
			fmt.Fprintf(b, "<pitch><step>%s</step>", p.Step)
			if p.Alter != 0 {
				fmt.Fprintf(b, "<alter>%d</alter>", p.Alter)
			}
			fmt.Fprintf(b, "<octave>%d</octave></pitch><duration>%d</duration>", p.Octave, it.Dur)
			if it.TieStop {
				fmt.Fprintf(b, "<tie type=\"stop\"/>")
			}
			if it.TieStart {
				fmt.Fprintf(b, "<tie type=\"start\"/>")
			}
			fmt.Fprintf(b, "<voice>%d</voice><type>%s</type>%s", voice, it.Type, strings.Repeat("<dot/>", it.Dots))
			if accidental != "" {
				fmt.Fprintf(b, "<accidental>%s</accidental>", accidental)
			}
			fmt.Fprintf(b, "<staff>%d</staff>", staff+1)
			if it.TieStop || it.TieStart {
				fmt.Fprintf(b, "<notations>")
				if it.TieStop {
					fmt.Fprintf(b, "<tied type=\"stop\"/>")
				}
				if it.TieStart {
					fmt.Fprintf(b, "<tied type=\"start\"/>")
				}
				fmt.Fprintf(b, "</notations>")
			}
			fmt.Fprintf(b, "</note>\n")
		}
	}
}

func stepIndex(step string) int {
	for i, s := range stepNames {
		if s == step {
			return i
		}
	}
	return 0
}

// num writes a tempo without a needless fraction: 90, or 92.5.
func num(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", f), "0"), ".")
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}
