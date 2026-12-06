// Music helpers shared by editing and not angka: they follow the Go score
// package (score/key.go), so the page spells notes as the score does.

export const STEPS = ['C', 'D', 'E', 'F', 'G', 'A', 'B'];
const STEP_PC = [0, 2, 4, 5, 7, 9, 11];
const SHARP_ORDER = [3, 0, 4, 1, 5, 2, 6]; // F C G D A E B
const FLAT_ORDER = [6, 2, 5, 1, 4, 0, 3]; // B E A D G C F
const MAJOR = ['Cb', 'Gb', 'Db', 'Ab', 'Eb', 'Bb', 'F', 'C', 'G', 'D', 'A', 'E', 'B', 'F#', 'C#'];

// keyAlters is the sharp (1) or flat (-1) the key signature gives each step, C to B.
export function keyAlters(fifths: number): number[] {
  const alters = [0, 0, 0, 0, 0, 0, 0];
  for (let i = 0; i < fifths; i++) alters[SHARP_ORDER[i]] = 1;
  for (let i = 0; i < -fifths; i++) alters[FLAT_ORDER[i]] = -1;
  return alters;
}

export type Pitch = { step: number; alter: number; octave: number }; // step 0 (C) to 6 (B)

// spell writes a MIDI note in a key, as score.Spell does.
export function spell(midi: number, fifths: number): Pitch {
  const pc = ((midi % 12) + 12) % 12;
  const alters = keyAlters(fifths);
  let step = -1;
  let alter = 0;
  for (let i = 0; i < 7; i++) {
    if ((STEP_PC[i] + alters[i] + 12) % 12 === pc) {
      step = i;
      alter = alters[i];
    }
  }
  if (step < 0) for (let i = 0; i < 7; i++) if (STEP_PC[i] === pc) step = i;
  if (step < 0) {
    const sharp = fifths > 0 || (fifths === 0 && pc !== 3 && pc !== 10);
    for (let i = 0; i < 7; i++) {
      if (sharp && STEP_PC[i] + 1 === pc) [step, alter] = [i, 1];
      if (!sharp && STEP_PC[i] - 1 === pc) [step, alter] = [i, -1];
    }
  }
  return { step, alter, octave: Math.floor((midi - alter - STEP_PC[step]) / 12) - 1 };
}

// majorTonic is the major key a key signature names: its letter (0 is C) and
// its name, such as "F♯".
export function majorTonic(fifths: number): { step: number; name: string } {
  const name = MAJOR[fifths + 7];
  return { step: STEPS.indexOf(name[0]), name: name.replace('#', '♯').replace('b', '♭') };
}

// letterPitch is the key a letter names in a key (F in G major is F♯), in the
// octave nearest to `near`, kept on the piano.
export function letterPitch(letter: string, fifths: number, near: number): number {
  const step = STEPS.indexOf(letter.toUpperCase());
  const pc = STEP_PC[step] + keyAlters(fifths)[step];
  let best = pc + 12 * Math.round((near - pc) / 12);
  for (const c of [best - 12, best + 12]) if (Math.abs(c - near) < Math.abs(best - near)) best = c;
  while (best < 21) best += 12;
  while (best > 108) best -= 12;
  return best;
}
