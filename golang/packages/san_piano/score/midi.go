package score

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
)

// ticksPerQuarter is the MIDI file's time resolution.
const ticksPerQuarter = 480

// MIDI writes the take as a standard MIDI file (format 0) exactly as it was
// played, not snapped to the grid: the times and how hard each key was
// struck, and the sustain pedal. It starts where the score's measure 1 does
// and carries the tempo, time signature and key, so a program that imports it
// (MuseScore) finds the same bars. A take edited by hand is written as its
// notes are written, on the beat.
func (sc Score) MIDI(t Take) []byte {
	set := sc.Settings
	type msg struct {
		tick  int
		order int // at the same tick: pedal, then releases, then presses
		data  []byte
	}
	tickOf := func(sec float64) int {
		return max(int(math.Round((sec-sc.Start)*set.BPM/60*ticksPerQuarter)), 0)
	}
	var msgs []msg
	held := map[int]bool{}
	events := t.Events
	if sc.Edited {
		events = nil
		for _, w := range sc.Written {
			on, off := w.Start*ticksPerQuarter/unitsPerQuarter, (w.Start+w.Dur)*ticksPerQuarter/unitsPerQuarter
			msgs = append(msgs, msg{on, 2, []byte{0x90, byte(w.Pitch), byte(clamp(w.Vel, 1, 127))}},
				msg{off, 1, []byte{0x80, byte(w.Pitch), 64}})
		}
	}
	for _, ev := range events {
		switch ev.Type {
		case On:
			if held[ev.Note] { // pressed again before it was let go
				msgs = append(msgs, msg{tickOf(ev.T), 1, []byte{0x80, byte(ev.Note), 64}})
			}
			held[ev.Note] = true
			msgs = append(msgs, msg{tickOf(ev.T), 2, []byte{0x90, byte(ev.Note), byte(clamp(ev.Vel, 1, 127))}})
		case Off:
			if held[ev.Note] {
				delete(held, ev.Note)
				msgs = append(msgs, msg{tickOf(ev.T), 1, []byte{0x80, byte(ev.Note), 64}})
			}
		case Pedal:
			msgs = append(msgs, msg{tickOf(ev.T), 0, []byte{0xB0, 64, byte(clamp(ev.Value, 0, 127))}})
		}
	}
	end := tickOf(max(t.Length, sc.Start))
	if sc.Edited {
		end = len(sc.Measures) * sc.Settings.MeasureLength() * ticksPerQuarter / unitsPerQuarter
	}
	for note := range held {
		msgs = append(msgs, msg{end, 1, []byte{0x80, byte(note), 64}})
	}
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].tick != msgs[j].tick {
			return msgs[i].tick < msgs[j].tick
		}
		return msgs[i].order < msgs[j].order
	})

	var track bytes.Buffer
	meta := func(kind byte, data []byte) {
		track.WriteByte(0) // at tick 0
		track.Write([]byte{0xFF, kind})
		writeVarLen(&track, len(data))
		track.Write(data)
	}
	if t.Name != "" {
		meta(0x03, []byte(t.Name))
	}
	tempo := int(math.Round(60e6 / set.BPM)) // microseconds per quarter note
	meta(0x51, []byte{byte(tempo >> 16), byte(tempo >> 8), byte(tempo)})
	meta(0x58, []byte{byte(set.Beats), 2, 24, 8}) // x/4: the denominator as a power of 2
	minor := byte(0)
	if sc.Key.Minor {
		minor = 1
	}
	meta(0x59, []byte{byte(int8(sc.Key.Fifths)), minor})
	last := 0
	for _, m := range msgs {
		writeVarLen(&track, m.tick-last)
		track.Write(m.data)
		last = m.tick
	}
	writeVarLen(&track, max(end-last, 0))
	track.Write([]byte{0xFF, 0x2F, 0}) // end of track

	var b bytes.Buffer
	b.WriteString("MThd")
	binary.Write(&b, binary.BigEndian, uint32(6))
	binary.Write(&b, binary.BigEndian, [3]uint16{0, 1, ticksPerQuarter})
	b.WriteString("MTrk")
	binary.Write(&b, binary.BigEndian, uint32(track.Len()))
	b.Write(track.Bytes())
	return b.Bytes()
}

// writeVarLen writes a MIDI variable-length number: seven bits a byte, the
// high bit set on every byte but the last.
func writeVarLen(b *bytes.Buffer, n int) {
	var buf [5]byte
	i := len(buf) - 1
	buf[i] = byte(n & 0x7F)
	for n >>= 7; n > 0; n >>= 7 {
		i--
		buf[i] = byte(n&0x7F) | 0x80
	}
	b.Write(buf[i:])
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }
