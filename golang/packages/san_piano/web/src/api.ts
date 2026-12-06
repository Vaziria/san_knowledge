// The San Piano server's API (../server/api.go), as the page uses it.

export type Settings = {
  bpm: number;
  beats: number;
  beat_type: number;
  grid: 8 | 16;
  key: number | null; // fifths, -7 to 7; null guesses it
  split: number; // lowest MIDI note of the treble staff
};

export const defaultSettings: Settings = { bpm: 90, beats: 4, beat_type: 4, grid: 16, key: null, split: 60 };

export type PlayedEvent = {
  t: number; // seconds from the take's start (the count-in's first click)
  type: 'on' | 'off' | 'pedal';
  note?: number;
  vel?: number;
  value?: number;
};

// Written is a note as the score writes it, in sixteenths from measure 1.
export type Written = { pitch: number; start: number; dur: number; vel: number };
export type Edits = { notes: Written[]; bars: number };

export type Take = {
  version: number;
  name: string;
  created: string;
  device?: string;
  settings: Settings;
  length: number;
  events: PlayedEvent[];
  edited?: Edits;
};

export type View = {
  musicxml: string;
  start: number; // where measure 1 begins in the take, in seconds
  key: string;
  fifths: number;
  guessed: boolean;
  measures: number;
  notes: number;
  written: Written[]; // every note as written: what editing and not angka start from
  edited: boolean; // the notes were edited by hand
};

export type TakeView = { take: Take; view: View; elapsed?: number };

export type State = {
  device: string;
  device_error: string;
  dir: string;
  recording: boolean;
  take: TakeView | null;
  test_input: boolean;
};

export type SongInfo = {
  id: string;
  name: string;
  created: string;
  bpm: number;
  beats: number;
  length: number;
  notes: number;
};

export type Song = SongInfo & { take: Take; view: View; files: string[] };

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const resp = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await resp.json().catch(() => ({ error: `${resp.status} ${resp.statusText}` }));
  if (!resp.ok) throw new Error(data.error || `${resp.status} ${resp.statusText}`);
  return data as T;
}

const song = (id: string) => `/api/songs/${encodeURIComponent(id)}`;

export const api = {
  state: () => call<State>('GET', '/api/state'),
  record: (settings: Settings, lead: number, replace: boolean) =>
    call<State>('POST', '/api/record', { settings, lead, replace }),
  stop: () => call<TakeView>('POST', '/api/stop'),
  // retake writes the unsaved take again: new settings, edits, or both
  // (edited null throws the edits away).
  retake: (change: { settings?: Settings; edited?: Edits | null }) => call<TakeView>('PUT', '/api/take', change),
  discard: () => call<State>('DELETE', '/api/take'),
  save: (name: string) => call<Song>('POST', '/api/songs', { name }),
  songs: () => call<SongInfo[]>('GET', '/api/songs'),
  song: (id: string) => call<Song>('GET', song(id)),
  update: (id: string, change: { name?: string; settings?: Settings; edited?: Edits | null }) =>
    call<Song>('PUT', song(id), change),
  remove: (id: string) => call<{ ok: boolean }>('DELETE', song(id)),
  reveal: (id: string) => call<{ ok: boolean }>('POST', `${song(id)}/reveal`),
  fileURL: (id: string, kind: 'mid' | 'musicxml' | 'mxl') => `${song(id)}/file/${kind}`,
};

export type Handlers = {
  state: (s: State) => void;
  device: (d: { name: string; error: string }) => void;
  midi: (e: PlayedEvent) => void;
  score: (v: View) => void;
  songs: () => void;
  connected: (up: boolean) => void;
};

// listen follows the server's events; EventSource reconnects by itself, and
// the server sends the whole state again on every connect.
export function listen(h: Handlers): () => void {
  const es = new EventSource('/api/events');
  const on = <T,>(name: string, f: (v: T) => void) =>
    es.addEventListener(name, (e) => f(JSON.parse((e as MessageEvent).data) as T));
  on<State>('state', (s) => {
    h.connected(true);
    h.state(s);
  });
  on('device', h.device);
  on('midi', h.midi);
  on('score', h.score);
  es.addEventListener('songs', () => h.songs());
  es.onerror = () => h.connected(false);
  return () => es.close();
}
