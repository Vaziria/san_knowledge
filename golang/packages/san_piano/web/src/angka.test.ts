import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Ctx, Doc, Note } from './edit.ts';
import { notAngka, type Angka, type Num } from './angka.ts';

const n = (pitch: number, start: number, dur: number): Note => ({ pitch, start, dur, vel: 80 });
const c = (fifths = 0, measure = 16): Ctx => ({ measure, split: 60, fifths });

// text writes not angka as text: a slash (/) or backslash (\) for raised and
// lowered, ' and , for octave dots, a chord low to high in parentheses,
// [..] for one underline and [[..]] for two, | between bars.
const numText = (x: Num) =>
  (x.acc > 0 ? '/' : x.acc < 0 ? '\\' : '') + x.digit + (x.dots > 0 ? "'".repeat(x.dots) : ','.repeat(-x.dots));
function text(a: Angka, staff: 0 | 1): string {
  return a.bars
    .map((bar) =>
      bar.staves[staff]
        .map((beat) => {
          const cells = beat.cells
            .map((cell) =>
              cell.kind === 'note'
                ? cell.nums.length > 1
                  ? '(' + cell.nums.map(numText).join(' ') + ')'
                  : numText(cell.nums[0])
                : cell.kind === 'hold'
                  ? '.'
                  : '0',
            )
            .join(' ');
          return beat.sub === 1 ? cells : beat.sub === 2 ? `[${cells}]` : `[[${cells}]]`;
        })
        .join(' '),
    )
    .join(' | ');
}

test('a C major melody over a bass note', () => {
  const doc: Doc = {
    notes: [n(60, 0, 4), n(62, 4, 4), n(64, 8, 4), n(65, 12, 4), n(67, 16, 8), n(64, 24, 8), n(48, 0, 32)],
    bars: 2,
  };
  const a = notAngka(doc, c());
  assert.equal(a.doName, 'C');
  assert.deepEqual(a.used, [true, true]);
  assert.equal(text(a, 0), '1 2 3 4 | 5 . 3 .');
  assert.equal(text(a, 1), '1 . . . | . . . .');
});

test('eighths, sixteenths, a dotted eighth and rests', () => {
  const doc: Doc = {
    notes: [n(60, 0, 2), n(62, 2, 2), n(64, 4, 1), n(65, 5, 1), n(67, 6, 1), n(69, 7, 1), n(71, 8, 3), n(72, 11, 1), n(67, 14, 2)],
    bars: 1,
  };
  assert.equal(text(notAngka(doc, c()), 0), "[1 2] [[3 4 5 6]] [[7 . . 1']] [0 5]");
});

test('the key: do = G, F# is 7; in C major F# is a raised 4 and Bb a lowered 7', () => {
  const doc: Doc = { notes: [n(67, 0, 4), n(66, 4, 4), n(71, 8, 4), n(74, 12, 4)], bars: 1 };
  const g = notAngka(doc, c(1));
  assert.equal(g.doName, 'G');
  assert.equal(text(g, 0), '1 7, 3 5');
  const cm: Doc = { notes: [n(66, 0, 4), n(70, 4, 4), n(72, 8, 8)], bars: 1 };
  assert.equal(text(notAngka(cm, c()), 0), "/4 \\7 1' .");
});

test('A minor is written from do = C, home on la (6)', () => {
  const doc: Doc = { notes: [n(57, 0, 4), n(60, 4, 4), n(64, 8, 4), n(69, 12, 4)], bars: 1 };
  const a = notAngka({ ...doc, notes: doc.notes.map((x) => ({ ...x, pitch: x.pitch + 12 })) }, c());
  assert.equal(a.doName, 'C');
  assert.equal(text(a, 0), "6, 1 3 6");
});

test('chords are stacked; an empty hand is not used; 3/4', () => {
  const doc: Doc = { notes: [n(60, 0, 12), n(64, 0, 12), n(67, 0, 12)], bars: 1 };
  const a = notAngka(doc, c(0, 12));
  assert.deepEqual(a.used, [true, false]);
  assert.equal(text(a, 0), '(1 3 5) . .');
  assert.equal(text(a, 1), '0 0 0');
});

test('flat keys: do = Bb', () => {
  const doc: Doc = { notes: [n(70, 0, 4), n(63, 4, 4), n(75, 8, 4), n(69, 12, 4)], bars: 1 };
  const a = notAngka(doc, c(-2));
  assert.equal(a.doName, 'B♭');
  // Equal dots either way: do is taken nearest middle C, Bb3.
  assert.equal(text(a, 0), "1' 4 4' 7");
});
