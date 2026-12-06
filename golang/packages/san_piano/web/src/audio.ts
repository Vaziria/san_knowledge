// Sound in the page: a sampled grand piano, the metronome, and playing a take
// back as it was played.

import type { PlayedEvent, Take } from './api';

let context: AudioContext | null = null;

// audio is the page's one AudioContext. Browsers only let it start after a
// click, so call it from one.
export function audio(): AudioContext {
  if (!context) context = new AudioContext({ latencyHint: 'interactive' });
  if (context.state === 'suspended') void context.resume();
  return context;
}

// running waits until the audio clock runs: a new AudioContext takes a
// moment (up to half a second) to start, and until then its currentTime
// stays at 0, so anything timed against it would be late.
export async function running(): Promise<AudioContext> {
  const ctx = audio();
  await ctx.resume();
  const since = performance.now();
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  let started = false;
  while (!((ctx.getOutputTimestamp().contextTime ?? 0) > 0) && performance.now() - since < 2000) {
    started = true;
    await sleep(10);
  }
  // A clock that has just started reports uneven output times for a moment.
  if (started) await sleep(250);
  return ctx;
}

// heardAt is when a sound scheduled at AudioContext time `when` comes out of
// the speakers, as a performance.now() time. The output timestamp maps the
// audio clock to the page's clock including the sound card's delay.
export function heardAt(when: number): number {
  const ctx = audio();
  const ts = ctx.getOutputTimestamp();
  if (ts.contextTime && ts.performanceTime) return ts.performanceTime + (when - ts.contextTime) * 1000;
  const delay = (ctx.outputLatency || 0) + (ctx.baseLatency || 0);
  return performance.now() + (when - ctx.currentTime + delay) * 1000;
}

// The samples, every minor third from A0 to C8 (public/samples).
const SAMPLES: [string, number][] = [['A0', 21]];
for (let octave = 1; octave <= 7; octave++) {
  for (const [name, pc] of [['C', 0], ['Ds', 3], ['Fs', 6], ['A', 9]] as const) {
    SAMPLES.push([`${name}${octave}`, 12 * (octave + 1) + pc]);
  }
}
SAMPLES.push(['C8', 108]);

export type Voice = { source: AudioBufferSourceNode; gain: GainNode };

class Piano {
  private buffers = new Map<number, AudioBuffer>();
  private loading: Promise<void> | null = null;
  private output: GainNode | null = null;

  load(): Promise<void> {
    if (!this.loading) {
      const ctx = audio();
      this.loading = Promise.all(
        SAMPLES.map(async ([name, midi]) => {
          const resp = await fetch(`/samples/${name}.mp3`);
          if (!resp.ok) throw new Error(`piano sample ${name}: ${resp.status}`);
          this.buffers.set(midi, await ctx.decodeAudioData(await resp.arrayBuffer()));
        }),
      ).then(() => undefined);
      this.loading.catch(() => (this.loading = null));
    }
    return this.loading;
  }

  get ready(): boolean {
    return this.buffers.size === SAMPLES.length;
  }

  private out(): GainNode {
    if (!this.output) {
      const ctx = audio();
      this.output = ctx.createGain();
      this.output.gain.value = 0.7;
      const comp = ctx.createDynamicsCompressor(); // keeps big chords from clipping
      this.output.connect(comp).connect(ctx.destination);
    }
    return this.output;
  }

  // press sounds a note at when (AudioContext time), pitched from the nearest
  // sample. Nothing sounds until the samples are loaded.
  press(note: number, velocity: number, when: number): Voice | null {
    if (!this.ready) return null;
    let nearest = SAMPLES[0][1];
    for (const [, midi] of SAMPLES) if (Math.abs(midi - note) < Math.abs(nearest - note)) nearest = midi;
    const ctx = audio();
    const source = ctx.createBufferSource();
    source.buffer = this.buffers.get(nearest)!;
    source.playbackRate.value = Math.pow(2, (note - nearest) / 12);
    const gain = ctx.createGain();
    gain.gain.value = Math.pow(Math.max(1, Math.min(127, velocity)) / 127, 1.7);
    source.connect(gain).connect(this.out());
    source.start(Math.max(when, ctx.currentTime));
    return { source, gain };
  }

  // release lets a note go at when: the damper stops it within a moment.
  release(v: Voice, when: number) {
    const at = Math.max(when, audio().currentTime);
    v.gain.gain.setTargetAtTime(0, at, 0.08);
    v.source.stop(at + 1);
  }
}

export const piano = new Piano();

// click sounds one metronome click; the first beat of a bar is higher.
function click(when: number, accent: boolean) {
  const ctx = audio();
  const osc = ctx.createOscillator();
  const gain = ctx.createGain();
  osc.frequency.value = accent ? 1760 : 1100;
  gain.gain.setValueAtTime(0.0001, when);
  gain.gain.exponentialRampToValueAtTime(0.5, when + 0.002);
  gain.gain.exponentialRampToValueAtTime(0.0001, when + 0.06);
  osc.connect(gain).connect(ctx.destination);
  osc.start(when);
  osc.stop(when + 0.07);
}

// Metronome clicks from a start time on; the first bar is the count-in,
// which always clicks. After it, it clicks only while `sounding` is true.
export class Metronome {
  private timer = 0;
  private next = 0;
  sounding = true;

  constructor(
    private bpm: number,
    private beats: number,
    private start: number,
    private onBeat: (beat: number) => void,
  ) {}

  run() {
    const ctx = audio();
    const beat = 60 / this.bpm;
    const tick = () => {
      while (this.start + this.next * beat < ctx.currentTime + 0.15) {
        const when = this.start + this.next * beat;
        const n = this.next;
        if (n < this.beats || this.sounding) click(when, n % this.beats === 0);
        window.setTimeout(() => this.onBeat(n), Math.max(0, (when - ctx.currentTime) * 1000));
        this.next++;
      }
    };
    tick();
    this.timer = window.setInterval(tick, 25);
  }

  stop() {
    window.clearInterval(this.timer);
  }
}

// A sounding note of a take: from start to end, with the sustain pedal
// already applied (a key let go while the pedal is down sounds until it is
// lifted).
export type TakeNote = { note: number; vel: number; start: number; end: number };

export function takeNotes(take: Take): TakeNote[] {
  const out: TakeNote[] = [];
  const down = new Map<number, TakeNote>(); // keys held
  const kept = new Map<number, TakeNote>(); // let go, held by the pedal
  let pedal = false;
  const end = (n: TakeNote, t: number) => (n.end = Math.max(t, n.start + 0.02));
  const events: PlayedEvent[] = [...take.events].sort((a, b) => a.t - b.t);
  for (const e of events) {
    if (e.type === 'on' && e.note !== undefined) {
      const old = down.get(e.note) ?? kept.get(e.note);
      if (old) end(old, e.t);
      kept.delete(e.note);
      const n = { note: e.note, vel: e.vel ?? 80, start: e.t, end: Infinity };
      down.set(e.note, n);
      out.push(n);
    } else if (e.type === 'off' && e.note !== undefined) {
      const n = down.get(e.note);
      if (!n) continue;
      down.delete(e.note);
      if (pedal) kept.set(e.note, n);
      else end(n, e.t);
    } else if (e.type === 'pedal') {
      pedal = (e.value ?? 0) >= 64;
      if (!pedal) {
        for (const n of kept.values()) end(n, e.t);
        kept.clear();
      }
    }
  }
  for (const n of [...down.values(), ...kept.values()]) end(n, take.length);
  return out;
}

// Player plays a take back from a point in it (seconds), scheduling a
// little ahead as it goes. tick gets the take's time on every frame and the
// keys sounding; done is called at the end or on stop.
export class Player {
  private timer = 0;
  private frame = 0;
  private voices: Voice[] = [];
  private stopped = false;

  constructor(
    private notes: TakeNote[],
    private length: number,
    private tick: (t: number, keys: Set<number>) => void,
    private done: () => void,
  ) {}

  async play(from: number) {
    await piano.load();
    if (this.stopped) return;
    const ctx = audio();
    const zero = ctx.currentTime + 0.1 - from; // AudioContext time of the take's second 0
    const todo = this.notes.filter((n) => n.start >= from - 0.001).sort((a, b) => a.start - b.start);
    let i = 0;
    const schedule = () => {
      const horizon = ctx.currentTime + 0.5 - zero;
      for (; i < todo.length && todo[i].start < horizon; i++) {
        const n = todo[i];
        const v = piano.press(n.note, n.vel, zero + n.start);
        if (v) {
          piano.release(v, zero + Math.min(n.end, this.length + 2));
          this.voices.push(v);
        }
      }
      if (this.voices.length > 400) this.voices = this.voices.slice(-200);
    };
    schedule();
    this.timer = window.setInterval(schedule, 100);
    const last = Math.max(this.length, ...this.notes.map((n) => (Number.isFinite(n.end) ? n.end : 0)));
    const frame = () => {
      const t = ctx.currentTime - zero;
      const keys = new Set<number>();
      for (const n of this.notes) if (n.start <= t && t < n.end) keys.add(n.note);
      this.tick(t, keys);
      if (t > last + 0.3) this.stop();
      else this.frame = requestAnimationFrame(frame);
    };
    this.frame = requestAnimationFrame(frame);
  }

  stop() {
    if (this.stopped) return;
    this.stopped = true;
    window.clearInterval(this.timer);
    cancelAnimationFrame(this.frame);
    const now = audio().currentTime;
    for (const v of this.voices) {
      try {
        piano.release(v, now);
      } catch {
        // already stopped
      }
    }
    this.voices = [];
    this.done();
  }
}
