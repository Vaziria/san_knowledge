// Editing a score by hand, MuseScore-style: the notes as the score writes
// them (score.Written, in sixteenths from measure 1), and the changes the
// keys and buttons make. Pure functions: each takes a Doc and returns a new
// one, so undo is keeping the old one.

import { letterPitch } from './music.ts';

export type Note = { pitch: number; start: number; dur: number; vel: number };
export type Doc = { notes: Note[]; bars: number };
// Ctx is what an edit needs from the settings: the measure's length in
// sixteenths, the split key and the key signature.
export type Ctx = { measure: number; split: number; fifths: number };
// Sel is what is selected: a note of a chord (pitch) or a rest (null) that
// starts at `start` on a staff (0 treble, 1 bass).
export type Sel = { staff: 0 | 1; start: number; pitch: number | null };
// Ev is a chord or a rest on a staff as the score writes it. A chord is one
// piece even when it is tied over barlines; a rest is one written rest.
export type Ev = { start: number; end: number; pitches: number[] };

export const LENGTHS = [1, 2, 4, 8, 16]; // 1/16 to whole, in sixteenths
const VEL = 80; // how hard a note written by hand is played back

export const staffOf = (pitch: number, split: number): 0 | 1 => (pitch < split ? 1 : 0);

// length is the score's length in sixteenths: whole bars, enough for every
// note and at least doc.bars.
export function length(doc: Doc, c: Ctx): number {
  const end = Math.max(0, ...doc.notes.map((n) => n.start + n.dur));
  return Math.max(Math.ceil(end / c.measure), doc.bars, 1) * c.measure;
}

// normalize writes the notes as the score does (score.chords): one per key and
// start, a chord as long as its longest note, ending where the staff's next
// chord begins; sorted by start, then key.
export function normalize(doc: Doc, c: Ctx): Doc {
  const out: Note[] = [];
  for (const staff of [0, 1] as const) {
    const byStart = new Map<number, Map<number, Note>>();
    for (const n of doc.notes) {
      if (staffOf(n.pitch, c.split) !== staff) continue;
      const chord = byStart.get(n.start) ?? new Map<number, Note>();
      byStart.set(n.start, chord);
      const old = chord.get(n.pitch);
      chord.set(n.pitch, old ? { ...old, dur: Math.max(old.dur, n.dur), vel: Math.max(old.vel, n.vel) } : { ...n });
    }
    const starts = [...byStart.keys()].sort((a, b) => a - b);
    starts.forEach((start, i) => {
      const chord = [...byStart.get(start)!.values()];
      let end = Math.max(...chord.map((n) => start + n.dur));
      if (i + 1 < starts.length) end = Math.min(end, starts[i + 1]);
      for (const n of chord) out.push({ ...n, dur: end - start });
    });
  }
  out.sort((a, b) => a.start - b.start || a.pitch - b.pitch);
  return { notes: out, bars: doc.bars };
}

// REST_VALUES are the written rests, as score.restValues: each on a multiple
// of its own length.
const REST_VALUES = [16, 8, 4, 2, 1];

// events lists a staff's chords and written rests in order.
export function events(doc: Doc, c: Ctx, staff: 0 | 1): Ev[] {
  const chords = new Map<number, Ev>();
  for (const n of doc.notes) {
    if (staffOf(n.pitch, c.split) !== staff) continue;
    const ev = chords.get(n.start) ?? { start: n.start, end: n.start, pitches: [] };
    ev.end = Math.max(ev.end, n.start + n.dur);
    ev.pitches.push(n.pitch);
    chords.set(n.start, ev);
  }
  const list = [...chords.values()].sort((a, b) => a.start - b.start);
  list.forEach((ev, i) => {
    if (i + 1 < list.length) ev.end = Math.min(ev.end, list[i + 1].start);
    ev.pitches.sort((a, b) => a - b);
  });
  const out: Ev[] = [];
  const rests = (from: number, to: number) => {
    while (from < to) {
      const bar = Math.floor(from / c.measure);
      const stop = Math.min(to, (bar + 1) * c.measure);
      let pos = from - bar * c.measure;
      if (pos === 0 && stop - from === c.measure) {
        out.push({ start: from, end: stop, pitches: [] });
      } else {
        let left = stop - from;
        while (left > 0) {
          const v = REST_VALUES.find((v) => v <= left && pos % v === 0)!;
          out.push({ start: bar * c.measure + pos, end: bar * c.measure + pos + v, pitches: [] });
          pos += v;
          left -= v;
        }
      }
      from = stop;
    }
  };
  let pos = 0;
  for (const ev of list) {
    rests(pos, ev.start);
    out.push(ev);
    pos = ev.end;
  }
  rests(pos, length(doc, c));
  return out;
}

// at finds the event of a staff that holds a moment, for a click.
export function at(doc: Doc, c: Ctx, staff: 0 | 1, time: number): Ev | undefined {
  return events(doc, c, staff).find((e) => e.start <= time && time < e.end);
}

// pick turns a click on the score into a selection: the chord or rest that
// holds that moment, and the clicked key when it is in the chord.
export function pick(doc: Doc, c: Ctx, staff: 0 | 1, time: number, pitch: number | null): Sel | null {
  const ev = at(doc, c, staff, time);
  if (!ev) return null;
  if (!ev.pitches.length) return { staff, start: ev.start, pitch: null };
  return { staff, start: ev.start, pitch: pitch !== null && ev.pitches.includes(pitch) ? pitch : ev.pitches.at(-1)! };
}

const chordAt = (doc: Doc, c: Ctx, staff: 0 | 1, start: number) =>
  doc.notes.filter((n) => n.start === start && staffOf(n.pitch, c.split) === staff);

// clear makes room on a staff from a to b, as writing over a stretch does:
// notes starting in it go, a note held into it is cut where it begins.
function clear(notes: Note[], c: Ctx, staff: 0 | 1, a: number, b: number): Note[] {
  const out: Note[] = [];
  for (const n of notes) {
    if (staffOf(n.pitch, c.split) !== staff) out.push(n);
    else if (n.start >= a && n.start < b) continue;
    else if (n.start < a && n.start + n.dur > a) out.push({ ...n, dur: a - n.start });
    else out.push(n);
  }
  return out;
}

const grow = (doc: Doc, c: Ctx, end: number): number => Math.max(doc.bars, Math.ceil(end / c.measure));

export type Result = { doc: Doc; sel: Sel | null };

// transpose moves the selected note by semitones (12 for an octave). A note
// moved past the split key goes to the other staff, keeping its place.
export function transpose(doc: Doc, c: Ctx, sel: Sel, by: number): Result {
  if (sel.pitch === null) return { doc, sel };
  const to = sel.pitch + by;
  if (to < 21 || to > 108) return { doc, sel };
  const notes = doc.notes.map((n) =>
    n.start === sel.start && n.pitch === sel.pitch && staffOf(n.pitch, c.split) === sel.staff ? { ...n, pitch: to } : n,
  );
  const next = normalize({ notes, bars: doc.bars }, c);
  return { doc: next, sel: { staff: staffOf(to, c.split), start: sel.start, pitch: to } };
}

// setLength gives the selected chord a new length, writing over what follows
// it on the staff or leaving a rest after it.
export function setLength(doc: Doc, c: Ctx, sel: Sel, units: number): Result {
  if (sel.pitch === null) return { doc, sel };
  const chord = chordAt(doc, c, sel.staff, sel.start);
  if (!chord.length) return { doc, sel };
  const end = sel.start + units;
  const rest = clear(
    doc.notes.filter((n) => !chord.includes(n)),
    c,
    sel.staff,
    sel.start,
    end,
  );
  const notes = [...rest, ...chord.map((n) => ({ ...n, dur: units }))];
  return { doc: normalize({ notes, bars: grow(doc, c, end) }, c), sel };
}

// dotted adds a dot to the selected chord's length (a half becomes three
// quarters) or takes it away.
export function toggleDot(doc: Doc, c: Ctx, sel: Sel): Result {
  if (sel.pitch === null) return { doc, sel };
  const chord = chordAt(doc, c, sel.staff, sel.start);
  if (!chord.length) return { doc, sel };
  const d = chord[0].dur;
  const plain = [2, 4, 8, 16];
  const dotted = [3, 6, 12, 24];
  if (dotted.includes(d)) return setLength(doc, c, sel, (d / 3) * 2);
  const i = plain.indexOf(d);
  return i < 0 ? { doc, sel } : setLength(doc, c, sel, dotted[i]);
}

// remove takes the selected note away; the last note of a chord leaves a
// rest. The selection moves to the chord's next note down, or the rest.
export function remove(doc: Doc, c: Ctx, sel: Sel): Result {
  if (sel.pitch === null) return { doc, sel };
  const notes = doc.notes.filter(
    (n) => !(n.start === sel.start && n.pitch === sel.pitch && staffOf(n.pitch, c.split) === sel.staff),
  );
  const next = normalize({ notes, bars: doc.bars }, c);
  const left = chordAt(next, c, sel.staff, sel.start).map((n) => n.pitch);
  if (left.length) {
    const below = left.filter((p) => p < sel.pitch!);
    return { doc: next, sel: { ...sel, pitch: below.length ? below.at(-1)! : left[0] } };
  }
  return { doc: next, sel: pick(next, c, sel.staff, sel.start, null) };
}

// write puts keys at the selection: on a rest, or replacing the selected
// chord, a new chord of `units` sixteenths (writing over what follows), then
// selects what comes after it, adding a bar at the end so entry can go on.
// With `addToChord`, the keys join the selected chord instead.
export function write(doc: Doc, c: Ctx, sel: Sel, pitches: number[], units: number, addToChord = false): Result {
  pitches = [...new Set(pitches)].filter((p) => p >= 21 && p <= 108).sort((a, b) => a - b);
  if (!pitches.length) return { doc, sel };
  const chord = chordAt(doc, c, sel.staff, sel.start);
  if (addToChord && sel.pitch !== null && chord.length) {
    const dur = chord[0].dur;
    const added = pitches.filter((p) => !chord.some((n) => n.pitch === p));
    const notes = [...doc.notes, ...added.map((pitch) => ({ pitch, start: sel.start, dur, vel: VEL }))];
    const next = normalize({ notes, bars: doc.bars }, c);
    const top = pitches.at(-1)!;
    return { doc: next, sel: { staff: staffOf(top, c.split), start: sel.start, pitch: top } };
  }
  const end = sel.start + units;
  let notes = doc.notes.filter((n) => !chord.includes(n));
  for (const staff of new Set(pitches.map((p) => staffOf(p, c.split)))) {
    notes = clear(notes, c, staff, sel.start, end);
  }
  notes.push(...pitches.map((pitch) => ({ pitch, start: sel.start, dur: units, vel: VEL })));
  let next = normalize({ notes, bars: grow(doc, c, end) }, c);
  if (end >= length(next, c)) next = { ...next, bars: length(next, c) / c.measure + 1 };
  const staff = staffOf(pitches.at(-1)!, c.split);
  const after = events(next, c, staff).find((e) => e.start >= end);
  return {
    doc: next,
    sel: after ? { staff, start: after.start, pitch: after.pitches.at(-1) ?? null } : null,
  };
}

// writeLetter writes the note a letter names (C to B, as the key signature
// has it), near the selected note or the note before the selection.
export function writeLetter(doc: Doc, c: Ctx, sel: Sel, letter: string, units: number, addToChord: boolean): Result {
  let near = sel.pitch;
  if (near === null) {
    const before = events(doc, c, sel.staff).filter((e) => e.start < sel.start && e.pitches.length);
    near = before.length ? before.at(-1)!.pitches.at(-1)! : sel.staff === 0 ? 71 : 50;
  }
  let pitch = letterPitch(letter, c.fifths, addToChord ? near + 4 : near);
  // A letter typed on a staff stays on it: the nearest octave on that side
  // of the split key.
  if (!addToChord && sel.staff === 0 && pitch < c.split && pitch + 12 <= 108) pitch += 12;
  if (!addToChord && sel.staff === 1 && pitch >= c.split && pitch - 12 >= 21) pitch -= 12;
  return write(doc, c, sel, [pitch], sel.pitch !== null && !addToChord ? chordLength(doc, c, sel) : units, addToChord);
}

// chordLength is the selected chord's length, or 0 for a rest.
export function chordLength(doc: Doc, c: Ctx, sel: Sel): number {
  return chordAt(doc, c, sel.staff, sel.start)[0]?.dur ?? 0;
}

// step moves the selection to the next (1) or previous (-1) chord or rest on
// its staff.
export function step(doc: Doc, c: Ctx, sel: Sel, dir: 1 | -1): Sel {
  const evs = events(doc, c, sel.staff);
  const i = evs.findIndex((e) => e.start === sel.start);
  const ev = evs[Math.min(Math.max(i + dir, 0), evs.length - 1)];
  if (!ev) return sel;
  return { staff: sel.staff, start: ev.start, pitch: ev.pitches.length ? ev.pitches.at(-1)! : null };
}

// stepInChord selects the chord's next note up (1) or down (-1).
export function stepInChord(doc: Doc, c: Ctx, sel: Sel, dir: 1 | -1): Sel {
  if (sel.pitch === null) return sel;
  const ps = chordAt(doc, c, sel.staff, sel.start)
    .map((n) => n.pitch)
    .sort((a, b) => a - b);
  const i = ps.indexOf(sel.pitch);
  return { ...sel, pitch: ps[Math.min(Math.max(i + dir, 0), ps.length - 1)] ?? sel.pitch };
}

// addBar adds an empty bar at the end; removeBar takes the last bar away
// when nothing is in it.
export function addBar(doc: Doc, c: Ctx): Doc {
  return { ...doc, bars: length(doc, c) / c.measure + 1 };
}

export function removeBar(doc: Doc, c: Ctx): Doc | null {
  const bars = length(doc, c) / c.measure;
  if (bars <= 1 || doc.notes.some((n) => n.start + n.dur > (bars - 1) * c.measure)) return null;
  return { ...doc, bars: bars - 1 };
}
