// Package score turns what was played on a piano into a score: the take as
// recorded (keys and pedal with their times), the notes snapped to a beat
// grid, written on two staves, and saved as MusicXML and as a MIDI file.
//
//	take := score.Take{Settings: score.DefaultSettings(), Events: events}
//	s := score.Build(take, take.Length)
//	os.WriteFile("song.musicxml", s.MusicXML("My song"), 0o644)
//	os.WriteFile("song.mid", s.MIDI(take), 0o644)
//
// The take keeps the exact times, so it can be written again with other
// settings (a coarser grid, another key) without playing it again.
package score

import (
	"fmt"
	"sort"
	"time"
)

// Settings say how a take is written as a score.
type Settings struct {
	// BPM is the tempo the take was played at, in quarter notes per minute:
	// the metronome's tempo. It sets where the beats fall.
	BPM float64 `json:"bpm"`
	// Beats and BeatType are the time signature, such as 4/4 or 3/4. Only a
	// quarter-note beat (BeatType 4) is supported.
	Beats    int `json:"beats"`
	BeatType int `json:"beat_type"`
	// Grid is the shortest note written: 16 for sixteenth notes, 8 for
	// eighth notes. Every start and end is snapped to it.
	Grid int `json:"grid"`
	// Key is the key signature as a number of fifths: 0 is C major or A
	// minor, 1 is one sharp (G major), -1 one flat (F major), up to 7 either
	// way. Nil guesses it from the notes.
	Key *int `json:"key"`
	// Split is the lowest note of the treble staff: notes from it up go to
	// the right hand's staff, the ones below to the bass staff. 60 is
	// middle C.
	Split int `json:"split"`
}

// DefaultSettings are 90 BPM in 4/4, a sixteenth-note grid, a guessed key
// and the staves split at middle C.
func DefaultSettings() Settings {
	return Settings{BPM: 90, Beats: 4, BeatType: 4, Grid: 16, Split: 60}
}

// Check reports the first setting that is out of range.
func (s Settings) Check() error {
	switch {
	case s.BPM < 20 || s.BPM > 300:
		return fmt.Errorf("tempo %.0f BPM is out of range: 20 to 300", s.BPM)
	case s.Beats < 1 || s.Beats > 12:
		return fmt.Errorf("time signature %d/%d: beats must be 1 to 12", s.Beats, s.BeatType)
	case s.BeatType != 4:
		return fmt.Errorf("time signature %d/%d: only a quarter-note beat (x/4) is supported", s.Beats, s.BeatType)
	case s.Grid != 8 && s.Grid != 16:
		return fmt.Errorf("grid %d: must be 8 (eighth notes) or 16 (sixteenth notes)", s.Grid)
	case s.Key != nil && (*s.Key < -7 || *s.Key > 7):
		return fmt.Errorf("key %d: must be -7 to 7 fifths", *s.Key)
	case s.Split < 21 || s.Split > 108:
		return fmt.Errorf("split note %d: must be 21 (A0) to 108 (C8)", s.Split)
	}
	return nil
}

// Event types in a Take.
const (
	On    = "on"    // a key pressed
	Off   = "off"   // a key released
	Pedal = "pedal" // the sustain pedal moved
)

// Event is one thing played.
type Event struct {
	// T is when it happened, in seconds from the start of the take: the
	// first click of the count-in. It can be a little below 0 for a key
	// pressed while the take was starting.
	T     float64 `json:"t"`
	Type  string  `json:"type"`            // On, Off or Pedal
	Note  int     `json:"note,omitempty"`  // MIDI note, for On and Off; 60 is middle C
	Vel   int     `json:"vel,omitempty"`   // how hard, 1 to 127, for On
	Value int     `json:"value,omitempty"` // for Pedal: 0 to 127, down from 64
}

// Take is one recording: what was played, as played.
type Take struct {
	Version  int       `json:"version"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Device   string    `json:"device,omitempty"`
	Settings Settings  `json:"settings"`
	// Length is how long the take ran, in seconds from its start.
	Length float64 `json:"length"`
	Events []Event `json:"events"`
	// Edited holds the notes when they were changed by hand; they replace
	// the played ones in the score, the MIDI file and playback. The events
	// stay as played, so the edits can be thrown away.
	Edited *Edits `json:"edited,omitempty"`
}

// Written is a note as the score writes it: its key, where it starts and how
// long it lasts in sixteenth notes from the start of measure 1, and how hard
// it was struck (1 to 127).
type Written struct {
	Pitch int `json:"pitch"`
	Start int `json:"start"`
	Dur   int `json:"dur"`
	Vel   int `json:"vel"`
}

// Edits are the notes of a take as changed by hand.
type Edits struct {
	Notes []Written `json:"notes"`
	// Bars is how many measures the score has; it gets more when the notes
	// need them. Empty bars at the end stay.
	Bars int `json:"bars"`
}

// Limits on hand edits.
const (
	MaxBars  = 1000
	MaxNotes = 20000
)

// Check reports the first note that can't be written: a key off the piano
// (A0 to C8), a start before measure 1, no length, a note past the last
// possible bar, or too many of them.
func (e Edits) Check(s Settings) error {
	if e.Bars < 0 || e.Bars > MaxBars {
		return fmt.Errorf("%d bars: at most %d", e.Bars, MaxBars)
	}
	if len(e.Notes) > MaxNotes {
		return fmt.Errorf("%d notes: at most %d", len(e.Notes), MaxNotes)
	}
	end := MaxBars * s.MeasureLength()
	for i, n := range e.Notes {
		switch {
		case n.Pitch < 21 || n.Pitch > 108:
			return fmt.Errorf("note %d: key %d is off the piano (21 to 108)", i+1, n.Pitch)
		case n.Start < 0 || n.Dur < 1 || n.Start+n.Dur > end:
			return fmt.Errorf("note %d: start %d, length %d sixteenths is out of range", i+1, n.Start, n.Dur)
		case n.Vel < 1 || n.Vel > 127:
			return fmt.Errorf("note %d: velocity %d: must be 1 to 127", i+1, n.Vel)
		}
	}
	return nil
}

// Note is a key held from Start to End, in seconds from the take's start.
type Note struct {
	Pitch      int
	Vel        int
	Start, End float64
}

// Notes pairs the take's presses and releases into notes, in order of start.
// A key still held at until (the end of the take, or now while it is being
// recorded) ends there. A key pressed again before it was released ends where
// it was pressed again.
func (t Take) Notes(until float64) []Note {
	var notes []Note
	held := map[int]int{} // pitch -> index in notes
	for _, ev := range t.Events {
		switch ev.Type {
		case On:
			if i, ok := held[ev.Note]; ok {
				notes[i].End = ev.T
			}
			held[ev.Note] = len(notes)
			notes = append(notes, Note{Pitch: ev.Note, Vel: ev.Vel, Start: ev.T, End: -1})
		case Off:
			if i, ok := held[ev.Note]; ok {
				notes[i].End = ev.T
				delete(held, ev.Note)
			}
		}
	}
	for _, i := range held {
		notes[i].End = max(until, notes[i].Start)
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].Start < notes[j].Start })
	return notes
}
