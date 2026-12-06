// Unit tests for the editing model: node --test src/*.test.ts (npm test).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  addBar,
  events,
  normalize,
  pick,
  remove,
  removeBar,
  setLength,
  step,
  stepInChord,
  toggleDot,
  transpose,
  write,
  writeLetter,
  type Ctx,
  type Doc,
  type Note,
} from './edit.ts';
import { letterPitch, majorTonic, spell } from './music.ts';

const c: Ctx = { measure: 16, split: 60, fifths: 0 };
const n = (pitch: number, start: number, dur: number): Note => ({ pitch, start, dur, vel: 80 });
// C4 D4 E4 F4 in bar 1 (quarters), a C3 whole note in the bass.
const doc: Doc = { notes: [n(48, 0, 16), n(60, 0, 4), n(62, 4, 4), n(64, 8, 4), n(65, 12, 4)], bars: 1 };
const keys = (d: Doc) => d.notes.map((x) => `${x.pitch}@${x.start}+${x.dur}`).join(' ');
const evs = (d: Doc, staff: 0 | 1) =>
  events(d, c, staff)
    .map((e) => (e.pitches.length ? e.pitches.join('+') : 'r') + `@${e.start}-${e.end}`)
    .join(' ');

test('events: chords and written rests', () => {
  const d: Doc = { notes: [n(60, 4, 2), n(64, 4, 2), n(67, 20, 4)], bars: 2 };
  assert.equal(evs(d, 0), 'r@0-4 60+64@4-6 r@6-8 r@8-16 r@16-20 67@20-24 r@24-32');
  assert.equal(evs(d, 1), 'r@0-16 r@16-32');
});

test('normalize: one note per key and start, chords cut where the next begins', () => {
  const d = normalize({ notes: [n(60, 0, 8), n(60, 0, 2), n(64, 0, 4), n(67, 4, 4)], bars: 1 }, c);
  assert.equal(keys(d), '60@0+4 64@0+4 67@4+4');
});

test('pick: a click on a tied part selects the chord; a rest by its place', () => {
  assert.deepEqual(pick(doc, c, 0, 5, 62), { staff: 0, start: 4, pitch: 62 });
  assert.deepEqual(pick(doc, c, 1, 9, 48), { staff: 1, start: 0, pitch: 48 });
  const d: Doc = { notes: [n(60, 0, 4)], bars: 1 };
  assert.deepEqual(pick(d, c, 0, 9, null), { staff: 0, start: 8, pitch: null });
});

test('transpose: up a semitone, an octave, across the split', () => {
  let r = transpose(doc, c, { staff: 0, start: 4, pitch: 62 }, 1);
  assert.equal(keys(r.doc), '48@0+16 60@0+4 63@4+4 64@8+4 65@12+4');
  assert.deepEqual(r.sel, { staff: 0, start: 4, pitch: 63 });
  r = transpose(doc, c, { staff: 0, start: 4, pitch: 62 }, -12);
  assert.deepEqual(r.sel, { staff: 1, start: 4, pitch: 50 });
  // In the bass, the C3 whole note now ends where D3 begins.
  assert.equal(keys(r.doc), '48@0+4 60@0+4 50@4+4 64@8+4 65@12+4');
  assert.equal(evs(r.doc, 1), '48@0-4 50@4-8 r@8-16');
});

test('setLength: longer writes over what follows, shorter leaves a rest', () => {
  let r = setLength(doc, c, { staff: 0, start: 0, pitch: 60 }, 8);
  assert.equal(evs(r.doc, 0), '60@0-8 64@8-12 65@12-16');
  r = setLength(doc, c, { staff: 0, start: 0, pitch: 60 }, 2);
  assert.equal(evs(r.doc, 0), '60@0-2 r@2-4 62@4-8 64@8-12 65@12-16');
  // Past the last bar: a bar is added.
  r = setLength(doc, c, { staff: 0, start: 12, pitch: 65 }, 8);
  assert.equal(r.doc.bars, 2);
  assert.equal(evs(r.doc, 0), '60@0-4 62@4-8 64@8-12 65@12-20 r@20-24 r@24-32');
});

test('toggleDot: quarter to dotted quarter and back', () => {
  const r = toggleDot(doc, c, { staff: 0, start: 0, pitch: 60 });
  assert.equal(evs(r.doc, 0), '60@0-6 r@6-8 64@8-12 65@12-16');
  assert.equal(evs(toggleDot(r.doc, c, r.sel!).doc, 0), '60@0-4 r@4-8 64@8-12 65@12-16');
});

test('remove: a note of a chord, then the last one leaves a rest', () => {
  const d: Doc = { notes: [n(60, 0, 4), n(64, 0, 4), n(67, 4, 4)], bars: 1 };
  let r = remove(d, c, { staff: 0, start: 0, pitch: 64 });
  assert.equal(keys(r.doc), '60@0+4 67@4+4');
  assert.deepEqual(r.sel, { staff: 0, start: 0, pitch: 60 });
  r = remove(r.doc, c, r.sel!);
  assert.equal(keys(r.doc), '67@4+4');
  assert.deepEqual(r.sel, { staff: 0, start: 0, pitch: null });
});

test('write: on a rest, then the selection moves on', () => {
  const d: Doc = { notes: [], bars: 1 };
  let r = write(d, c, { staff: 0, start: 0, pitch: null }, [67], 4);
  assert.equal(keys(r.doc), '67@0+4');
  assert.deepEqual(r.sel, { staff: 0, start: 4, pitch: null });
  r = write(r.doc, c, r.sel!, [64, 72], 8); // a chord from the piano
  assert.equal(keys(r.doc), '67@0+4 64@4+8 72@4+8');
  assert.deepEqual(r.sel, { staff: 0, start: 12, pitch: null });
  // At the end of the score a bar is added so entry can go on.
  r = write(r.doc, c, r.sel!, [60], 4);
  assert.equal(r.doc.bars, 2);
  assert.deepEqual(r.sel, { staff: 0, start: 16, pitch: null });
});

test('write: replacing a note writes over the following notes it reaches', () => {
  const r = write(doc, c, { staff: 0, start: 0, pitch: 60 }, [72], 8);
  assert.equal(evs(r.doc, 0), '72@0-8 64@8-12 65@12-16');
  assert.equal(evs(r.doc, 1), '48@0-16');
  assert.deepEqual(r.sel, { staff: 0, start: 8, pitch: 64 });
});

test('write: keys below the split go to the bass', () => {
  const r = write(doc, c, { staff: 0, start: 4, pitch: 62 }, [43, 67], 4);
  assert.equal(evs(r.doc, 0), '60@0-4 67@4-8 64@8-12 65@12-16');
  assert.equal(evs(r.doc, 1), '48@0-4 43@4-8 r@8-16');
});

test('write with addToChord adds to the selected chord', () => {
  const r = write(doc, c, { staff: 0, start: 4, pitch: 62 }, [65], 2, true);
  assert.equal(evs(r.doc, 0), '60@0-4 62+65@4-8 64@8-12 65@12-16');
  assert.deepEqual(r.sel, { staff: 0, start: 4, pitch: 65 });
});

test('writeLetter: the key signature and the nearest octave', () => {
  const g: Ctx = { ...c, fifths: 1 };
  const d: Doc = { notes: [n(76, 0, 4)], bars: 1 };
  const r = writeLetter(d, g, { staff: 0, start: 4, pitch: null }, 'f', 4, false);
  assert.equal(keys(r.doc), '76@0+4 78@4+4'); // F# above E5, not F#4
  const ch = writeLetter(d, c, { staff: 0, start: 0, pitch: 76 }, 'c', 4, true); // a C above E5
  assert.equal(keys(ch.doc), '76@0+4 84@0+4');
  // After D4 the nearest A is A3, below the split: on the treble staff it is A4.
  const t: Doc = { notes: [n(62, 0, 4)], bars: 1 };
  assert.equal(keys(writeLetter(t, c, { staff: 0, start: 4, pitch: null }, 'a', 4, false).doc), '62@0+4 69@4+4');
  // On the bass staff a letter stays below the split.
  const b: Doc = { notes: [n(57, 0, 4)], bars: 1 };
  assert.equal(keys(writeLetter(b, c, { staff: 1, start: 4, pitch: null }, 'd', 4, false).doc), '57@0+4 50@4+4');
});

test('step and stepInChord', () => {
  assert.deepEqual(step(doc, c, { staff: 0, start: 4, pitch: 62 }, 1), { staff: 0, start: 8, pitch: 64 });
  assert.deepEqual(step(doc, c, { staff: 0, start: 0, pitch: 60 }, -1), { staff: 0, start: 0, pitch: 60 });
  const d: Doc = { notes: [n(60, 0, 4), n(64, 0, 4), n(67, 0, 4)], bars: 1 };
  assert.deepEqual(stepInChord(d, c, { staff: 0, start: 0, pitch: 64 }, 1), { staff: 0, start: 0, pitch: 67 });
  assert.deepEqual(stepInChord(d, c, { staff: 0, start: 0, pitch: 60 }, -1), { staff: 0, start: 0, pitch: 60 });
});

test('addBar and removeBar', () => {
  const two = addBar(doc, c);
  assert.equal(two.bars, 2);
  assert.equal(removeBar(two, c)?.bars, 1);
  assert.equal(removeBar(doc, c), null); // bar 1 is the only one
  const used: Doc = { notes: [n(60, 20, 4)], bars: 2 };
  assert.equal(removeBar(used, c), null);
});

test('spell, letterPitch and majorTonic follow the Go score package', () => {
  const name = (m: number, f: number) => {
    const p = spell(m, f);
    return 'CDEFGAB'[p.step] + ({ '-1': 'b', '0': '', '1': '#' } as Record<string, string>)[p.alter] + p.octave;
  };
  const cases: [number, number, string][] = [
    [61, 0, 'C#4'], [63, 0, 'Eb4'], [70, 0, 'Bb4'], [66, 1, 'F#4'], [65, 1, 'F4'], [65, 6, 'E#4'], [71, -6, 'Cb5'],
    [60, 7, 'B#3'], [64, -7, 'Fb4'],
  ];
  for (const [m, f, want] of cases) assert.equal(name(m, f), want, `${m} in ${f}`);
  assert.equal(letterPitch('f', 1, 60), 66);
  assert.equal(letterPitch('B', -1, 60), 58);
  assert.equal(letterPitch('a', 0, 20), 21);
  assert.equal(majorTonic(-2).name, 'B♭');
  assert.equal(majorTonic(6).name, 'F♯');
});
