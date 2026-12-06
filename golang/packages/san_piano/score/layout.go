package score

import (
	"math"
	"slices"
	"sort"
)

// Positions and lengths in a score are counted in sixteenth notes: a quarter
// note is 4.
const unitsPerQuarter = 4

// Item is one thing written on a staff: a chord (one note or several struck
// together) or a rest.
type Item struct {
	// Pitches are the chord's MIDI notes, low to high; a rest has none.
	Pitches []int
	// Start is where it begins in its measure and Dur how long it lasts, in
	// sixteenth notes.
	Start, Dur int
	// Type is the written value: "whole", "half", "quarter", "eighth" or
	// "16th", with Dots dots.
	Type string
	Dots int
	// TieStop and TieStart tie a chord to the one before and the one after:
	// a note longer than any single value, or one held over a barline, is
	// written as several tied ones.
	TieStop, TieStart bool
	// MeasureRest is a rest filling the whole measure.
	MeasureRest bool
}

// Rest reports whether the item is a rest.
func (it Item) Rest() bool { return len(it.Pitches) == 0 }

// Measure is one bar: what the right hand's staff (Staves[0], treble clef)
// and the left hand's (Staves[1], bass clef) hold.
type Measure struct {
	Staves [2][]Item
}

// Score is a take written out.
type Score struct {
	Settings Settings
	// Key is the key signature written; Guessed says it came from the notes.
	Key     Key
	Guessed bool
	// Start is where measure 1 begins in the take, in seconds. Whole
	// measures with nothing played before the first note (the count-in) are
	// left out.
	Start    float64
	Measures []Measure
	// Notes is how many notes are written, counting a tied note once.
	Notes int
	// Written is every note as written, a chord's notes one by one, in
	// order: what hand edits start from (see Edits).
	Written []Written
	// Edited says the notes were written by hand (Take.Edited).
	Edited bool
}

// MeasureLength is the length of one measure in sixteenth notes.
func (s Settings) MeasureLength() int { return s.Beats * unitsPerQuarter * 4 / s.BeatType }

// UnitSeconds is how long a sixteenth note lasts at the tempo.
func (s Settings) UnitSeconds() float64 { return 60 / s.BPM / unitsPerQuarter }

// group is notes struck together on one staff: a chord, in sixteenths.
type group struct {
	start, end int
	pitches    []int // low to high
	vels       []int // how hard each was struck, in the order of pitches
}

// qnote is a note on the grid, in sixteenths.
type qnote struct{ pitch, vel, start, end int }

// Build writes the take as a score: the notes written by hand when it has
// them (Edited), otherwise what was played, snapped to the grid. Keys still
// held at until end there. The settings must pass Check.
func Build(t Take, until float64) Score {
	set := t.Settings
	sc := Score{Settings: set}
	var staves [2][]qnote
	var keyNotes []Note
	bars := 0
	if t.Edited != nil {
		sc.Edited, bars = true, t.Edited.Bars
		for _, w := range t.Edited.Notes {
			staves[set.staff(w.Pitch)] = append(staves[set.staff(w.Pitch)],
				qnote{pitch: w.Pitch, vel: w.Vel, start: w.Start, end: w.Start + w.Dur})
			keyNotes = append(keyNotes, Note{Pitch: w.Pitch, Start: float64(w.Start), End: float64(w.Start + w.Dur)})
		}
	} else {
		keyNotes = t.Notes(until)
		staves = snapPlayed(keyNotes, set)
	}

	guess := GuessKey(keyNotes)
	if set.Key != nil {
		sc.Key = Key{Fifths: *set.Key, Minor: guess.Minor && guess.Fifths == *set.Key}
	} else {
		sc.Key, sc.Guessed = guess, true
	}

	var groups [2][]group
	first := -1
	for s, qs := range staves {
		groups[s] = chords(qs)
		if len(groups[s]) > 0 && (first < 0 || groups[s][0].start < first) {
			first = groups[s][0].start
		}
	}

	m := set.MeasureLength()
	trim, total := 0, 0
	// Whole empty bars before the first note (the count-in) are left out of
	// a played take. Hand-written notes stay where they were put.
	if first >= 0 && !sc.Edited {
		trim = first / m * m
	}
	for s := range groups {
		for i := range groups[s] {
			groups[s][i].start -= trim
			groups[s][i].end -= trim
			total = max(total, groups[s][i].end)
			for j, p := range groups[s][i].pitches {
				sc.Written = append(sc.Written, Written{Pitch: p, Start: groups[s][i].start,
					Dur: groups[s][i].end - groups[s][i].start, Vel: groups[s][i].vels[j]})
			}
		}
	}
	sort.SliceStable(sc.Written, func(i, j int) bool {
		a, b := sc.Written[i], sc.Written[j]
		return a.Start < b.Start || a.Start == b.Start && a.Pitch < b.Pitch
	})
	sc.Notes = len(sc.Written)
	sc.Start = float64(trim) * set.UnitSeconds()
	count := max((total+m-1)/m, bars, 1)
	sc.Measures = make([]Measure, count)
	for s, gs := range groups {
		pos := 0
		for _, g := range gs {
			if g.start > pos {
				sc.place(s, nil, pos, g.start)
			}
			sc.place(s, g.pitches, g.start, g.end)
			pos = g.end
		}
		sc.place(s, nil, pos, count*m)
	}
	return sc
}

// staff is the staff a note goes on: 0, the treble, from the split key up;
// 1, the bass, below it.
func (s Settings) staff(pitch int) int {
	if pitch < s.Split {
		return 1
	}
	return 0
}

// snapPlayed snaps played notes to the grid and sorts them onto the staves.
func snapPlayed(notes []Note, set Settings) [2][]qnote {
	unit, step := set.UnitSeconds(), 16/set.Grid
	snap := func(sec float64) int {
		return max(int(math.Round(sec/unit/float64(step)))*step, 0)
	}
	var staves [2][]qnote
	seen := map[[2]int]int{} // pitch and start -> index in its staff
	for _, n := range notes {
		q := qnote{pitch: n.Pitch, vel: n.Vel, start: snap(n.Start), end: snap(n.End)}
		if q.end <= q.start {
			q.end = q.start + step
		}
		staff := set.staff(n.Pitch)
		// The same key struck twice within one grid step is one note.
		if i, ok := seen[[2]int{q.pitch, q.start}]; ok {
			staves[staff][i].end = max(staves[staff][i].end, q.end)
			continue
		}
		seen[[2]int{q.pitch, q.start}] = len(staves[staff])
		staves[staff] = append(staves[staff], q)
	}
	for s, qs := range staves {
		onsets := onsetsOf(qs)
		for i, q := range qs {
			// A note let go a little before the next one is written as
			// lasting until it (legato): a short gap, at most the note's
			// own length and at most a beat, is how hands play, not a rest.
			if o := nextOnset(onsets, q.start); o > q.end && o-q.end <= max(step, min(q.end-q.start, unitsPerQuarter)) {
				staves[s][i].end = o
			}
		}
	}
	return staves
}

func onsetsOf(qs []qnote) []int {
	var onsets []int
	for _, q := range qs {
		onsets = append(onsets, q.start)
	}
	sort.Ints(onsets)
	return slices.Compact(onsets)
}

// nextOnset is the first onset after start, or -1.
func nextOnset(onsets []int, start int) int {
	if i := sort.SearchInts(onsets, start+1); i < len(onsets) {
		return onsets[i]
	}
	return -1
}

// chords groups a staff's notes into chords, in order: the notes that start
// together. The same key twice at one start counts once. One staff writes one
// line of chords, so a chord ends where the next begins.
func chords(qs []qnote) []group {
	onsets := onsetsOf(qs)
	byStart := map[int]*group{}
	for _, q := range qs {
		g := byStart[q.start]
		if g == nil {
			g = &group{start: q.start}
			byStart[q.start] = g
		}
		g.end = max(g.end, q.end)
		if i := slices.Index(g.pitches, q.pitch); i >= 0 {
			g.vels[i] = max(g.vels[i], q.vel)
			continue
		}
		g.pitches = append(g.pitches, q.pitch)
		g.vels = append(g.vels, q.vel)
	}
	var out []group
	for _, g := range byStart {
		if o := nextOnset(onsets, g.start); o >= 0 && g.end > o {
			g.end = o
		}
		idx := make([]int, len(g.pitches))
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool { return g.pitches[idx[a]] < g.pitches[idx[b]] })
		p, v := make([]int, len(idx)), make([]int, len(idx))
		for i, k := range idx {
			p[i], v[i] = g.pitches[k], g.vels[k]
		}
		g.pitches, g.vels = p, v
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// place writes a chord (or a rest, with no pitches) from start to end on a
// staff, split at the barlines and into written values, tied together.
func (sc *Score) place(staff int, pitches []int, start, end int) {
	m := sc.Settings.MeasureLength()
	first := true
	for start < end {
		bar := start / m
		stop := min(end, (bar+1)*m)
		pos, length := start-bar*m, stop-start
		if len(pitches) == 0 && pos == 0 && length == m {
			sc.Measures[bar].Staves[staff] = append(sc.Measures[bar].Staves[staff],
				Item{Start: 0, Dur: m, Type: "whole", MeasureRest: true})
		} else {
			for _, v := range splitValues(pos, length, len(pitches) == 0) {
				it := Item{Pitches: pitches, Start: pos, Dur: v.units, Type: v.name, Dots: v.dots}
				if len(pitches) > 0 {
					it.TieStop = !first
					it.TieStart = pos+v.units < stop-bar*m || stop < end
				}
				sc.Measures[bar].Staves[staff] = append(sc.Measures[bar].Staves[staff], it)
				pos += v.units
				first = false
			}
		}
		start = stop
	}
}

// value is a written note value: its length in sixteenths, its name and
// dots, and the positions it may start on in a measure (multiples of align).
type value struct {
	units int
	name  string
	dots  int
	align int
}

var (
	// Notes may start off the beat (syncopation, as pop songs have it): a
	// quarter on the "and", a half note on any beat.
	noteValues = []value{
		{16, "whole", 0, 16}, {12, "half", 1, 4}, {8, "half", 0, 4}, {6, "quarter", 1, 2},
		{4, "quarter", 0, 2}, {3, "eighth", 1, 1}, {2, "eighth", 0, 1}, {1, "16th", 0, 1},
	}
	// Rests show where the beats are: no dots, each on a multiple of its own
	// length.
	restValues = []value{{16, "whole", 0, 16}, {8, "half", 0, 8}, {4, "quarter", 0, 4}, {2, "eighth", 0, 2}, {1, "16th", 0, 1}}
)

// splitValues writes length sixteenths from pos in a measure as written
// values, the longest that fits first.
func splitValues(pos, length int, rest bool) []value {
	table := noteValues
	if rest {
		table = restValues
	}
	var out []value
	for length > 0 {
		for _, v := range table {
			if v.units <= length && pos%v.align == 0 {
				out = append(out, v)
				pos += v.units
				length -= v.units
				break
			}
		}
	}
	return out
}
