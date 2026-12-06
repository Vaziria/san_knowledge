// Not angka: the score in Indonesian number notation. Each note is the number
// of its scale step from do (1 do, 2 re ... 7 si), relative to the key's major
// tonic ("Do = G"), so a song in A minor is written from do = C with la (6)
// as its home, as Indonesian song books do.
//
// - A number lasts one beat; each "." after it holds it one beat more.
// - Shorter notes are underlined together within their beat: one line for
//   eighths, two for sixteenths, with "." holding a note inside the beat.
// - 0 is a rest, one per beat (or per part of a beat).
// - A dot above the number is an octave up, below an octave down.
// - A slash through the number raises it a semitone (/), a backslash lowers
//   it (\).
// - Notes struck together (a chord) are stacked, the highest on top.

import { events, type Ctx, type Doc } from './edit.ts';
import { keyAlters, majorTonic, spell } from './music.ts';

export type Num = { digit: number; acc: number; dots: number }; // dots: up (+) or down (-) octaves
export type Cell = { kind: 'note'; nums: Num[] } | { kind: 'hold' } | { kind: 'rest' };
export type Beat = { sub: 1 | 2 | 4; cells: Cell[] }; // sub 2: underlined once, 4: twice
export type AngkaBar = { staves: [Beat[], Beat[]] }; // right hand, left hand
export type Angka = { doName: string; bars: AngkaBar[]; used: [boolean, boolean] };

type Slot = { kind: 'note'; pitches: number[] } | { kind: 'hold' } | { kind: 'rest'; start: boolean };

export function notAngka(doc: Doc, c: Ctx): Angka {
  const tonic = majorTonic(c.fifths);
  const alters = keyAlters(c.fifths);
  const beatsPerBar = c.measure / 4;
  const total = Math.max(...[0, 1].map((s) => events(doc, c, s as 0 | 1).at(-1)?.end ?? c.measure));
  const bars: AngkaBar[] = Array.from({ length: total / c.measure }, () => ({ staves: [[], []] }));
  const used: [boolean, boolean] = [false, false];

  for (const staff of [0, 1] as const) {
    // What is at every sixteenth.
    const slots: Slot[] = Array.from({ length: total }, () => ({ kind: 'rest', start: false }));
    for (const ev of events(doc, c, staff)) {
      if (!ev.pitches.length) {
        slots[ev.start] = { kind: 'rest', start: true };
        continue;
      }
      used[staff] = true;
      slots[ev.start] = { kind: 'note', pitches: ev.pitches };
      for (let u = ev.start + 1; u < ev.end; u++) slots[u] = { kind: 'hold' };
    }

    // The octave do sits in: the one that puts the fewest dots on this hand;
    // between equals, the one nearest middle C (the bass: an octave lower).
    const written = doc.notes
      .filter((n) => (n.pitch < c.split ? 1 : 0) === staff)
      .map((n) => spell(n.pitch, c.fifths))
      .map((p) => p.octave * 7 + p.step);
    const home = staff === 0 ? 4 * 7 : 3 * 7; // C4, C3 as diatonic positions
    let base = 0;
    let best = Infinity;
    for (let oct = 0; oct <= 8; oct++) {
      const b = oct * 7 + tonic.step;
      const cost = written.reduce((sum, pos) => sum + Math.abs(Math.floor((pos - b) / 7)), 0) * 100 + Math.abs(b - home);
      if (cost < best) [best, base] = [cost, b];
    }
    const num = (pitch: number): Num => {
      const p = spell(pitch, c.fifths);
      return {
        digit: ((p.step - tonic.step + 7) % 7) + 1,
        acc: p.alter - alters[p.step],
        dots: Math.floor((p.octave * 7 + p.step - base) / 7),
      };
    };

    for (let b = 0; b < bars.length; b++) {
      for (let beat = 0; beat < beatsPerBar; beat++) {
        const u0 = b * c.measure + beat * 4;
        // Where something begins inside the beat decides how finely it is cut.
        const starts = [1, 2, 3].filter((k) => {
          const s = slots[u0 + k];
          return s.kind === 'note' || (s.kind === 'rest' && s.start);
        });
        const sub: 1 | 2 | 4 = starts.length === 0 ? 1 : starts.every((k) => k === 2) ? 2 : 4;
        const cells: Cell[] = [];
        for (let k = 0; k < sub; k++) {
          const s = slots[u0 + (k * 4) / sub];
          cells.push(
            s.kind === 'note'
              ? { kind: 'note', nums: s.pitches.map(num) }
              : s.kind === 'hold'
                ? { kind: 'hold' }
                : { kind: 'rest' },
          );
        }
        bars[b].staves[staff].push({ sub, cells });
      }
    }
  }
  return { doName: tonic.name, bars, used };
}
