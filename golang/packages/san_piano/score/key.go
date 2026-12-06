package score

import "math"

// Krumhansl-Kessler key profiles: how strongly each scale degree, from the
// tonic up in semitones, belongs to a major or a minor key.
var (
	majorProfile = [12]float64{6.35, 2.23, 3.48, 2.33, 4.38, 4.09, 2.52, 5.19, 2.39, 3.66, 2.29, 2.88}
	minorProfile = [12]float64{6.33, 2.68, 3.52, 5.38, 2.60, 3.53, 2.54, 4.75, 3.98, 2.69, 3.34, 3.17}
)

// majorFifths is the key signature, in fifths, of the major key on each
// pitch class (0 is C). F#/Gb is written as F# major.
var majorFifths = [12]int{0, -5, 2, -3, 4, -1, 6, 1, -4, 3, -2, 5}

var (
	majorNames = [15]string{"Cb", "Gb", "Db", "Ab", "Eb", "Bb", "F", "C", "G", "D", "A", "E", "B", "F#", "C#"}
	minorNames = [15]string{"Ab", "Eb", "Bb", "F", "C", "G", "D", "A", "E", "B", "F#", "C#", "G#", "D#", "A#"}
)

// Key is a key signature with the mode it was read as.
type Key struct {
	Fifths int  `json:"fifths"` // -7 to 7: flats below 0, sharps above
	Minor  bool `json:"minor"`
}

// Name is the key's name, such as "G major" or "E minor".
func (k Key) Name() string {
	if k.Minor {
		return minorNames[k.Fifths+7] + " minor"
	}
	return majorNames[k.Fifths+7] + " major"
}

// Mode is "major" or "minor", as MusicXML writes it.
func (k Key) Mode() string {
	if k.Minor {
		return "minor"
	}
	return "major"
}

// GuessKey picks the key the notes fit best, weighing each note by how long
// it sounds (Krumhansl-Schmuckler). With fewer than four notes it says C
// major.
func GuessKey(notes []Note) Key {
	if len(notes) < 4 {
		return Key{}
	}
	var weight [12]float64
	for _, n := range notes {
		weight[n.Pitch%12] += max(n.End-n.Start, 0.05)
	}
	best, bestKey := math.Inf(-1), Key{}
	for tonic := range 12 {
		if r := correlate(weight, majorProfile, tonic); r > best {
			best, bestKey = r, Key{Fifths: majorFifths[tonic]}
		}
		if r := correlate(weight, minorProfile, tonic); r > best {
			best, bestKey = r, Key{Fifths: majorFifths[(tonic+3)%12], Minor: true}
		}
	}
	return bestKey
}

// correlate is the Pearson correlation of the weights with the profile
// turned to start on tonic.
func correlate(weight, profile [12]float64, tonic int) float64 {
	var mw, mp float64
	for i := range 12 {
		mw += weight[i]
		mp += profile[i]
	}
	mw, mp = mw/12, mp/12
	var num, dw, dp float64
	for i := range 12 {
		w, p := weight[i]-mw, profile[(i-tonic+12)%12]-mp
		num += w * p
		dw += w * w
		dp += p * p
	}
	if dw == 0 || dp == 0 {
		return 0
	}
	return num / math.Sqrt(dw*dp)
}

// Pitch is a note as written: its letter, its sharp (1) or flat (-1), and its
// octave, where octave 4 starts at middle C.
type Pitch struct {
	Step   string
	Alter  int
	Octave int
}

var (
	stepNames  = [7]string{"C", "D", "E", "F", "G", "A", "B"}
	stepPC     = [7]int{0, 2, 4, 5, 7, 9, 11}
	sharpOrder = [7]int{3, 0, 4, 1, 5, 2, 6} // F C G D A E B, as step indexes
	flatOrder  = [7]int{6, 2, 5, 1, 4, 0, 3} // B E A D G C F
)

// keyAlters is the sharp or flat the key signature gives each step (C to B).
func keyAlters(fifths int) [7]int {
	var alters [7]int
	for i := 0; i < fifths; i++ {
		alters[sharpOrder[i]] = 1
	}
	for i := 0; i < -fifths; i++ {
		alters[flatOrder[i]] = -1
	}
	return alters
}

// Spell writes a MIDI note in a key: a note of the key's scale as the key
// signature has it (F# in G major, Bb in F major, E# in F# major), any other
// black key as a sharp in sharp keys and a flat in flat keys, and in C major
// as C#, Eb, F#, G# and Bb, the spellings pop songs use most.
func Spell(midi, fifths int) Pitch {
	pc := midi % 12
	alters := keyAlters(fifths)
	step, alter := -1, 0
	for i := range 7 {
		if (stepPC[i]+alters[i]+12)%12 == pc {
			step, alter = i, alters[i]
		}
	}
	if step < 0 {
		for i := range 7 {
			if stepPC[i] == pc {
				step = i // a white key outside the key, as a natural
			}
		}
	}
	if step < 0 {
		sharp := fifths > 0 || (fifths == 0 && pc != 3 && pc != 10)
		for i := range 7 {
			if sharp && stepPC[i]+1 == pc {
				step, alter = i, 1
			}
			if !sharp && stepPC[i]-1 == pc {
				step, alter = i, -1
			}
		}
	}
	// B#3 is MIDI 60 and Cb5 is MIDI 71: the octave follows the letter.
	return Pitch{Step: stepNames[step], Alter: alter, Octave: (midi-alter-stepPC[step])/12 - 1}
}
