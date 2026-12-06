import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  api,
  defaultSettings,
  listen,
  type Settings,
  type Song,
  type SongInfo,
  type State,
  type Take,
  type View,
} from './api';
import { audio, heardAt, Metronome, piano, Player, running, takeNotes, type TakeNote, type Voice } from './audio';
import * as ed from './edit.ts';
import { Keyboard, noteName } from './Keyboard';
import { NotAngka } from './NotAngka';
import { notAngka } from './angka.ts';
import { PrintScore, Score, type Hit, type Mark, type ScoreHandle } from './Score';

const KEY_LABELS: Record<number, string> = {
  [-7]: 'C♭ major / A♭ minor (7♭)',
  [-6]: 'G♭ major / E♭ minor (6♭)',
  [-5]: 'D♭ major / B♭ minor (5♭)',
  [-4]: 'A♭ major / F minor (4♭)',
  [-3]: 'E♭ major / C minor (3♭)',
  [-2]: 'B♭ major / G minor (2♭)',
  [-1]: 'F major / D minor (1♭)',
  0: 'C major / A minor',
  1: 'G major / E minor (1♯)',
  2: 'D major / B minor (2♯)',
  3: 'A major / F♯ minor (3♯)',
  4: 'E major / C♯ minor (4♯)',
  5: 'B major / G♯ minor (5♯)',
  6: 'F♯ major / D♯ minor (6♯)',
  7: 'C♯ major / A♯ minor (7♯)',
};
const SPLITS = [48, 52, 53, 55, 57, 59, 60, 62, 64, 65, 67];
const LENGTH_NAMES: [number, string, string][] = [
  [1, '1/16', '3'],
  [2, '1/8', '4'],
  [4, '1/4', '5'],
  [8, '1/2', '6'],
  [16, '1', '7'],
];
const LENGTH_KEYS: Record<string, number> = { '3': 1, '4': 2, '5': 4, '6': 8, '7': 16 };
const EDITED_LOCK = 'The notes were edited by hand. Undo all edits to change this.';
const BEATS = [2, 3, 4, 5, 6];
const PAGE = 40;

function stored<T>(key: string, fallback: T): T {
  try {
    const v = localStorage.getItem('san_piano.' + key);
    return v === null ? fallback : { ...fallback, ...JSON.parse(v) };
  } catch {
    return fallback;
  }
}
const store = (key: string, v: unknown) => localStorage.setItem('san_piano.' + key, JSON.stringify(v));

const clock = (sec: number) => {
  const s = Math.max(0, Math.floor(sec));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
};
const day = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
// typing says a key goes to a field being typed in (or a menu), not to the
// page's shortcuts. A checkbox or button that has focus after a click does not
// count, so editing keys keep working after using the edit bar.
const typing = (t: EventTarget | null) =>
  t instanceof HTMLElement &&
  (t.isContentEditable ||
    t.tagName === 'TEXTAREA' ||
    t.tagName === 'SELECT' ||
    (t instanceof HTMLInputElement && !['checkbox', 'radio', 'button', 'submit'].includes(t.type)));

export function App() {
  const [server, setServer] = useState<State | null>(null);
  const [connected, setConnected] = useState(true);
  const [songs, setSongs] = useState<SongInfo[]>([]);
  const [query, setQuery] = useState('');
  const [page, setPage] = useState(0);
  const [song, setSong] = useState<Song | null>(null); // the song shown; null shows the take
  const [live, setLive] = useState<View | null>(null); // the score while recording
  const [settings, setSettings] = useState<Settings>(() => stored('settings', defaultSettings));
  const [prefs, setPrefs] = useState(() =>
    stored('prefs', { metronome: true, hear: false, angka: false, pianoInput: false }),
  );
  const [bpmText, setBpmText] = useState(String(settings.bpm));
  const [countIn, setCountIn] = useState<number | null>(null);
  const [recordedAt, setRecordedAt] = useState(0); // performance.now() at the count-in's end
  const [now, setNow] = useState(0);
  const [down, setDown] = useState<Set<number>>(new Set());
  const [playingKeys, setPlayingKeys] = useState<Set<number>>(new Set());
  const [playing, setPlaying] = useState(false);
  const [name, setName] = useState('');
  const [songName, setSongName] = useState('');
  const [error, setError] = useState('');
  // Hand edits: the notes being edited (null: as the shown score has them),
  // undo and redo, the selection and the length new notes get.
  const [doc, setDoc] = useState<ed.Doc | null>(null);
  const [history, setHistory] = useState<ed.Doc[]>([]);
  const [future, setFuture] = useState<ed.Doc[]>([]);
  const [sel, setSel] = useState<ed.Sel | null>(null);
  const [inputLen, setInputLen] = useState(4);
  const [printing, setPrinting] = useState<null | 'staff' | 'angka'>(null);
  const editSeq = useRef(0);
  const baseEdited = useRef(false); // whether the score had edits before this run of undo history
  const metronome = useRef<Metronome | null>(null);
  const player = useRef<Player | null>(null);
  const scoreRef = useRef<ScoreHandle>(null);
  const voices = useRef(new Map<number, Voice>());
  const pedal = useRef({ down: false, kept: new Set<number>() });
  const prefsRef = useRef(prefs);
  prefsRef.current = prefs;

  const fail = useCallback((e: unknown) => setError(e instanceof Error ? e.message : String(e)), []);
  const refreshSongs = useCallback(() => api.songs().then(setSongs).catch(fail), [fail]);

  // What is shown: a song, the take being recorded, or the unsaved take.
  const recording = server?.recording ?? false;
  const take: { take: Take; view: View } | null = song
    ? { take: song.take, view: song.view }
    : recording && server?.take
      ? { take: server.take.take, view: live ?? server.take.view }
      : (server?.take ?? null);
  const editable = !!take && !recording && !prefs.angka;
  const ctx: ed.Ctx | null = take
    ? { measure: take.take.settings.beats * 4, split: take.take.settings.split, fifths: take.view.fifths }
    : null;
  const cur: ed.Doc | null = take ? (doc ?? { notes: take.view.written, bars: take.view.measures }) : null;

  // forget drops the edit state when another score is shown or the shown one
  // is written again from the take (new settings, edits thrown away).
  const forget = () => {
    setDoc(null);
    setHistory([]);
    setFuture([]);
    setSel(null);
  };

  useEffect(() => {
    void refreshSongs();
    return listen({
      state: (s) => {
        setServer(s);
        if (s.recording && s.take) setLive(s.take.view);
      },
      device: (d) => setServer((s) => (s ? { ...s, device: d.name, device_error: d.error } : s)),
      score: (v) => setLive(v),
      songs: () => void refreshSongs(),
      connected: setConnected,
      midi: (e) => {
        if (e.note === undefined && e.type !== 'pedal') return;
        if (e.type === 'on') stepEntry.current(e.note!);
        const hear = prefsRef.current.hear && piano.ready;
        const letGo = (n: number) => {
          const v = voices.current.get(n);
          if (v) piano.release(v, audio().currentTime);
          voices.current.delete(n);
        };
        if (e.type === 'on') {
          setDown((d) => new Set(d).add(e.note!));
          if (hear) {
            letGo(e.note!);
            const v = piano.press(e.note!, e.vel ?? 80, audio().currentTime);
            if (v) voices.current.set(e.note!, v);
            pedal.current.kept.delete(e.note!);
          }
        } else if (e.type === 'off') {
          setDown((d) => {
            const n = new Set(d);
            n.delete(e.note!);
            return n;
          });
          if (pedal.current.down) pedal.current.kept.add(e.note!);
          else letGo(e.note!);
        } else {
          pedal.current.down = (e.value ?? 0) >= 64;
          if (!pedal.current.down) {
            pedal.current.kept.forEach(letGo);
            pedal.current.kept.clear();
          }
        }
      },
    });
  }, [refreshSongs]);

  // Start the audio clock at the first click anywhere, so Record and Play
  // don't wait for it.
  useEffect(() => {
    const warm = () => void running();
    window.addEventListener('pointerdown', warm, { once: true });
    return () => window.removeEventListener('pointerdown', warm);
  }, []);

  useEffect(() => store('settings', settings), [settings]);
  useEffect(() => store('prefs', prefs), [prefs]);
  useEffect(() => setBpmText(String(settings.bpm)), [settings.bpm]);
  useEffect(() => setSongName(song?.name ?? ''), [song?.name]);
  useEffect(() => {
    if (!error) return;
    const t = window.setTimeout(() => setError(''), 8000);
    return () => window.clearTimeout(t);
  }, [error]);
  useEffect(() => {
    if (!recording) return;
    const t = window.setInterval(() => setNow(performance.now()), 250);
    return () => window.clearInterval(t);
  }, [recording]);

  const stopPlayback = () => player.current?.stop();

  // send stores the edited notes on the server, which writes the score again.
  // Only the newest answer is shown when edits come faster than answers.
  const send = (d: ed.Doc | null) => {
    const seq = ++editSeq.current;
    const edited = d && { notes: d.notes, bars: d.bars };
    const req: Promise<() => void> = song
      ? api.update(song.id, { edited }).then((s) => () => setSong(s))
      : api.retake({ edited }).then((tv) => () => setServer((st) => (st ? { ...st, take: tv } : st)));
    req.then((show) => seq === editSeq.current && show()).catch(fail);
  };

  // edit makes a change to the notes: kept for undo, sent to the server.
  const edit = (r: ed.Result) => {
    if (!cur) return;
    setSel(r.sel);
    if (r.doc === cur) return;
    if (!history.length) baseEdited.current = take?.view.edited ?? false;
    setHistory((h) => [...h.slice(-199), cur]);
    setFuture([]);
    setDoc(r.doc);
    stopPlayback();
    send(r.doc);
  };

  const undo = () => {
    if (!cur || !history.length) return;
    const prev = history[history.length - 1];
    setHistory(history.slice(0, -1));
    setFuture([cur, ...future]);
    setDoc(prev);
    setSel(null);
    // Back to where editing began on a score that had no edits: none again.
    send(history.length === 1 && !baseEdited.current ? null : prev);
  };

  const redo = () => {
    if (!cur || !future.length) return;
    setHistory([...history, cur]);
    setFuture(future.slice(1));
    setDoc(future[0]);
    setSel(null);
    send(future[0]);
  };

  const undoAll = async () => {
    if (!confirm('Undo all edits? The score goes back to what you played.')) return;
    stopPlayback();
    try {
      if (song) setSong(await api.update(song.id, { edited: null }));
      else {
        const tv = await api.retake({ edited: null });
        setServer((st) => (st ? { ...st, take: tv } : st));
      }
      forget();
    } catch (e) {
      fail(e);
    }
  };

  const onPick = (hit: Hit | null) => {
    if (!cur || !ctx) return;
    setSel(hit ? ed.pick(cur, ctx, hit.staff, hit.time, hit.pitch) : null);
  };

  const setLength = (units: number) => {
    setInputLen(units);
    if (cur && ctx && sel?.pitch != null) edit(ed.setLength(cur, ctx, sel, units));
  };

  // Keys pressed on the piano while "Enter from piano" is on write at the
  // selection; keys struck together (within 70 ms) make a chord.
  const chordKeys = useRef<{ keys: number[]; timer: number }>({ keys: [], timer: 0 });
  const stepEntry = useRef<(note: number) => void>(() => {});
  stepEntry.current = (note: number) => {
    if (!prefs.pianoInput || !editable || !sel || !cur || !ctx) return;
    const c = chordKeys.current;
    c.keys.push(note);
    if (c.timer) return;
    c.timer = window.setTimeout(() => {
      const keys = c.keys;
      c.keys = [];
      c.timer = 0;
      const len = sel.pitch !== null ? ed.chordLength(cur, ctx, sel) : inputLen;
      edit(ed.write(cur, ctx, sel, keys, len || inputLen));
    }, 70);
  };

  const record = async () => {
    if (recording) return;
    let replace = false;
    if (server?.take) {
      if (!confirm('The last take is not saved. Throw it away and record a new one?')) return;
      replace = true;
    }
    stopPlayback();
    setCountIn(0); // counting in from now; the beats number it
    try {
      const ctx = await running();
      void piano.load().catch(() => {});
      // The count-in's first click is scheduled a moment ahead, and the
      // server counts the take from when that click is heard.
      const start = ctx.currentTime + 0.25;
      const lead = heardAt(start) - performance.now();
      const st = await api.record(settings, lead, replace);
      const beat = 60 / settings.bpm;
      const m = new Metronome(settings.bpm, settings.beats, start, (n) => {
        setCountIn(n < settings.beats ? n + 1 : null);
      });
      m.sounding = prefs.metronome;
      m.run();
      metronome.current = m;
      setRecordedAt(performance.now() + lead + settings.beats * beat * 1000);
      setSong(null);
      forget();
      setLive(st.take?.view ?? null);
      setServer(st);
    } catch (e) {
      setCountIn(null);
      fail(e);
    }
  };

  const stop = async () => {
    metronome.current?.stop();
    metronome.current = null;
    setCountIn(null);
    try {
      const tv = await api.stop();
      setServer((s) => (s ? { ...s, recording: false, take: tv } : s));
      setLive(null);
      setName('');
      forget();
    } catch (e) {
      fail(e);
    }
  };

  const play = () => {
    if (!take || recording) return;
    stopPlayback();
    audio();
    const { take: t, view } = take;
    // Edited notes play as written, on the beat; otherwise as played.
    const unit = 60 / t.settings.bpm / 4;
    const notes: TakeNote[] = view.edited
      ? view.written.map((w) => ({
          note: w.pitch,
          vel: w.vel,
          start: view.start + w.start * unit,
          end: view.start + (w.start + w.dur) * unit,
        }))
      : takeNotes(t);
    const length = view.edited ? view.start + view.measures * t.settings.beats * 4 * unit : t.length;
    const p: Player = new Player(
      notes,
      length,
      (time, keys) => {
        setPlayingKeys((old) =>
          old.size === keys.size && [...keys].every((k) => old.has(k)) ? old : keys,
        );
        scoreRef.current?.follow(Math.max(0, ((time - view.start) * t.settings.bpm) / 60 / 4));
      },
      () => {
        if (player.current === p) player.current = null;
        setPlaying(false);
        setPlayingKeys(new Set());
        scoreRef.current?.follow(null);
      },
    );
    player.current = p;
    setPlaying(true);
    p.play(view.start).catch((e) => {
      fail(e);
      p.stop();
    });
  };

  // change applies new settings to what is shown (written again) and to the
  // next take.
  const change = async (patch: Partial<Settings>) => {
    const next = { ...settings, ...patch };
    setSettings(next);
    stopPlayback();
    try {
      if (song) setSong(await api.update(song.id, { settings: next }));
      else if (server?.take && !recording) {
        const tv = await api.retake({ settings: next });
        setServer((s) => (s ? { ...s, take: tv } : s));
      }
      forget();
    } catch (e) {
      fail(e);
      if (take) setSettings(take.take.settings);
    }
  };

  const commitBpm = () => {
    const bpm = Math.round(Number(bpmText) * 10) / 10;
    if (!(bpm >= 20 && bpm <= 300)) {
      setError('Tempo must be 20 to 300 BPM.');
      setBpmText(String(settings.bpm));
    } else if (bpm !== settings.bpm) void change({ bpm });
  };

  const open = async (id: string | null) => {
    stopPlayback();
    forget();
    if (id === null) {
      setSong(null);
      if (server?.take) setSettings(server.take.take.settings);
      return;
    }
    try {
      const s = await api.song(id);
      setSong(s);
      setSettings(s.take.settings);
    } catch (e) {
      fail(e);
      void refreshSongs();
    }
  };

  const save = async () => {
    const n = name.trim();
    if (!n) return setError('Give the song a name first.');
    try {
      const s = await api.save(n);
      setServer((st) => (st ? { ...st, take: null } : st));
      setSong(s);
      setName('');
      void refreshSongs();
    } catch (e) {
      fail(e);
    }
  };

  const discard = async () => {
    if (!confirm('Throw this take away? It cannot be brought back.')) return;
    stopPlayback();
    try {
      setServer(await api.discard());
      forget();
    } catch (e) {
      fail(e);
    }
  };

  const rename = async () => {
    const n = songName.trim();
    if (!song || n === song.name) return;
    if (!n) return setSongName(song.name);
    try {
      setSong(await api.update(song.id, { name: n }));
      void refreshSongs();
    } catch (e) {
      fail(e);
      setSongName(song.name);
    }
  };

  const remove = async () => {
    if (!song || !confirm(`Delete "${song.name}"? Its .json, .mid and .musicxml files are deleted.`)) return;
    stopPlayback();
    try {
      await api.remove(song.id);
      setSong(null);
      forget();
      void refreshSongs();
    } catch (e) {
      fail(e);
    }
  };

  // The keys: Space records and stops, Escape stops playback and drops the
  // selection, and the editing keys of the edit bar (as MuseScore has them).
  const onKey = (e: KeyboardEvent) => {
    if (typing(e.target) || e.metaKey) return;
    const k = e.key;
    if (e.ctrlKey && !e.altKey) {
      if (editable && (k === 'z' || k === 'Z') && !e.shiftKey) undo();
      else if (editable && (k === 'y' || k === 'Y' || ((k === 'z' || k === 'Z') && e.shiftKey))) redo();
      else if (editable && sel && cur && ctx && (k === 'ArrowUp' || k === 'ArrowDown')) {
        edit(ed.transpose(cur, ctx, sel, k === 'ArrowUp' ? 12 : -12));
      } else return;
      e.preventDefault();
      return;
    }
    if (k === ' ' && !e.altKey) {
      e.preventDefault();
      void (recording ? stop() : record());
      return;
    }
    if (k === 'Escape') {
      stopPlayback();
      setSel(null);
      return;
    }
    if (!editable || !cur || !ctx) return;
    if ((k === 'n' || k === 'N') && !e.altKey) {
      setPrefs({ ...prefs, pianoInput: !prefs.pianoInput });
      return;
    }
    if (!sel) return;
    let done = true;
    if (k === 'ArrowUp' || k === 'ArrowDown') {
      const dir = k === 'ArrowUp' ? 1 : -1;
      if (e.altKey) setSel(ed.stepInChord(cur, ctx, sel, dir));
      else edit(ed.transpose(cur, ctx, sel, dir));
    } else if (k === 'ArrowLeft' || k === 'ArrowRight') setSel(ed.step(cur, ctx, sel, k === 'ArrowRight' ? 1 : -1));
    else if (k === 'Delete' || k === 'Backspace') edit(ed.remove(cur, ctx, sel));
    else if (LENGTH_KEYS[k]) setLength(LENGTH_KEYS[k]);
    else if (k === '.') edit(ed.toggleDot(cur, ctx, sel));
    else if (/^[a-gA-G]$/.test(k) && !e.altKey) edit(ed.writeLetter(cur, ctx, sel, k, inputLen, e.shiftKey));
    else done = false;
    if (done) e.preventDefault();
  };
  const keyRef = useRef(onKey);
  keyRef.current = onKey;
  useEffect(() => {
    const h = (e: KeyboardEvent) => keyRef.current(e);
    window.addEventListener('keydown', h);
    return () => window.removeEventListener('keydown', h);
  }, []);

  // Print: the score drawn on A4 pages (or the not angka) goes into a print
  // area, and the browser's print dialog saves it as a PDF or prints it.
  useEffect(() => {
    const done = () => setPrinting(null);
    window.addEventListener('afterprint', done);
    return () => window.removeEventListener('afterprint', done);
  }, []);
  useEffect(() => {
    if (printing !== 'angka') return;
    const f = requestAnimationFrame(() => window.print());
    return () => cancelAnimationFrame(f);
  }, [printing]);
  const print = () => {
    stopPlayback();
    setPrinting(prefs.angka ? 'angka' : 'staff');
  };

  const angka = useMemo(() => (cur && ctx && prefs.angka ? notAngka(cur, ctx) : null), [cur, ctx?.measure, ctx?.split, ctx?.fifths, prefs.angka]);
  const selEv = cur && ctx && sel ? ed.events(cur, ctx, sel.staff).find((e) => e.start === sel.start) : undefined;
  const mark: Mark | null = sel && selEv ? { staff: sel.staff, start: selEv.start, end: selEv.end, pitch: sel.pitch } : null;
  const selLength = cur && ctx && sel?.pitch != null ? ed.chordLength(cur, ctx, sel) : inputLen;
  const title = song?.name ?? 'New take';
  const edited = take?.view.edited ?? false;

  const filtered = songs.filter((s) => s.name.toLowerCase().includes(query.trim().toLowerCase()));
  const pages = Math.max(1, Math.ceil(filtered.length / PAGE));
  const shownPage = Math.min(page, pages - 1);
  const locked = recording;
  const elapsed = recording && countIn === null ? (now - recordedAt) / 1000 : 0;
  const bar = Math.floor((elapsed * settings.bpm) / 60 / settings.beats) + 1;

  return (
    <>
    <div className="app">
      <header>
        <h1>🎹 San Piano</h1>
        <span className={'device ' + (server?.device ? 'on' : 'off')}>
          <i />
          {server ? server.device || server.device_error || 'No piano found' : 'Connecting…'}
        </span>
        {server?.test_input && <span className="pill">test input on</span>}
        <span className="dir" title="Where songs are saved">
          {server?.dir}
        </span>
      </header>

      {!connected && (
        <div className="banner">Lost the connection to San Piano: is <code>san_piano serve</code> still running?</div>
      )}
      {error && (
        <div className="banner error" onClick={() => setError('')}>
          {error}
        </div>
      )}

      <div className="body">
        <aside>
          <input
            className="search"
            placeholder="Search songs"
            aria-label="Search songs"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setPage(0);
            }}
          />
          <ul>
            {server?.take && !recording && (
              <li className={!song ? 'selected take' : 'take'} onClick={() => void open(null)}>
                <b>New take</b>
                <small>not saved · {server.take.view.notes} notes</small>
              </li>
            )}
            {filtered.slice(shownPage * PAGE, (shownPage + 1) * PAGE).map((s) => (
              <li key={s.id} className={song?.id === s.id ? 'selected' : ''} onClick={() => void open(s.id)}>
                <b>{s.name}</b>
                <small>
                  {day(s.created)} · {s.bpm} BPM · {clock(s.length)}
                </small>
              </li>
            ))}
            {filtered.length === 0 && <li className="none">{songs.length ? 'No song matches.' : 'No songs yet.'}</li>}
          </ul>
          {pages > 1 && (
            <div className="pager">
              <button disabled={shownPage === 0} onClick={() => setPage(shownPage - 1)}>
                ‹
              </button>
              {shownPage + 1} / {pages}
              <button disabled={shownPage >= pages - 1} onClick={() => setPage(shownPage + 1)}>
                ›
              </button>
            </div>
          )}
        </aside>

        <main>
          <div className="toolbar">
            {recording ? (
              <button className="record on" onClick={() => void stop()} title="Stop recording (Space)">
                ■ Stop
              </button>
            ) : (
              <button className="record" onClick={() => void record()} title="Record a new take (Space)">
                ● Record
              </button>
            )}
            {playing ? (
              <button onClick={stopPlayback} title="Stop playing (Esc)">
                ■ Stop playing
              </button>
            ) : (
              <button onClick={play} disabled={!take || recording || take.view.notes === 0} title="Play it back">
                ▶ Play
              </button>
            )}
            <span className="sep" />
            <label>
              Tempo
              <input
                type="number"
                min={20}
                max={300}
                value={bpmText}
                disabled={locked || edited}
                title={edited ? EDITED_LOCK : undefined}
                aria-label="Tempo in BPM"
                onChange={(e) => setBpmText(e.target.value)}
                onBlur={commitBpm}
                onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()}
              />
              BPM
            </label>
            <label>
              Time
              <select
                value={settings.beats}
                disabled={locked}
                aria-label="Time signature"
                onChange={(e) => void change({ beats: Number(e.target.value) })}
              >
                {BEATS.map((b) => (
                  <option key={b} value={b}>
                    {b}/4
                  </option>
                ))}
              </select>
            </label>
            <label>
              Shortest note
              <select
                value={settings.grid}
                disabled={locked || edited}
                title={edited ? EDITED_LOCK : undefined}
                aria-label="Shortest note"
                onChange={(e) => void change({ grid: Number(e.target.value) as 8 | 16 })}
              >
                <option value={16}>1/16</option>
                <option value={8}>1/8</option>
              </select>
            </label>
            <label>
              Key
              <select
                value={settings.key === null ? 'auto' : String(settings.key)}
                disabled={locked}
                aria-label="Key signature"
                onChange={(e) => void change({ key: e.target.value === 'auto' ? null : Number(e.target.value) })}
              >
                <option value="auto">Auto{take?.view.guessed ? ` (${take.view.key})` : ''}</option>
                {Object.keys(KEY_LABELS)
                  .map(Number)
                  .sort((a, b) => a - b)
                  .map((k) => (
                    <option key={k} value={k}>
                      {KEY_LABELS[k]}
                    </option>
                  ))}
              </select>
            </label>
            <label title="Notes from this key up go on the treble staff (right hand)">
              Hands split at
              <select
                value={settings.split}
                disabled={locked}
                aria-label="Hands split at"
                onChange={(e) => void change({ split: Number(e.target.value) })}
              >
                {SPLITS.map((n) => (
                  <option key={n} value={n}>
                    {noteName(n)}
                    {n === 60 ? ' (middle C)' : ''}
                  </option>
                ))}
              </select>
            </label>
            <span className="sep" />
            <label className="check">
              <input
                type="checkbox"
                checked={prefs.metronome}
                onChange={(e) => {
                  setPrefs({ ...prefs, metronome: e.target.checked });
                  if (metronome.current) metronome.current.sounding = e.target.checked;
                }}
              />
              Metronome
            </label>
            <label className="check" title="Play the keys through this PC too (for a keyboard without its own speakers)">
              <input
                type="checkbox"
                checked={prefs.hear}
                onChange={(e) => {
                  setPrefs({ ...prefs, hear: e.target.checked });
                  if (e.target.checked) void piano.load().catch(fail);
                }}
              />
              Sound from PC
            </label>
          </div>

          {song ? (
            <div className="docbar">
              <input
                className="name"
                value={songName}
                aria-label="Song name"
                onChange={(e) => setSongName(e.target.value)}
                onBlur={() => void rename()}
                onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()}
              />
              <span className="meta">
                {song.view.key}
                {song.view.guessed ? ' (guessed)' : ''} · {song.view.measures} bars · {song.view.notes} notes
                {song.view.edited && <span className="badge">edited by hand</span>}
              </span>
              <Views angka={prefs.angka} set={(a) => setPrefs({ ...prefs, angka: a })} />
              <button onClick={print} title="Print, or save as PDF from the print dialog">
                Print / PDF
              </button>
              <a href={api.fileURL(song.id, 'mid')} download>
                MIDI
              </a>
              <a href={api.fileURL(song.id, 'musicxml')} download title="MusicXML: opens in MuseScore, Sibelius, Finale, Dorico">
                MusicXML
              </a>
              <a href={api.fileURL(song.id, 'mxl')} download title="Compressed MusicXML (.mxl), for programs and sites that ask for it">
                .mxl
              </a>
              <button onClick={() => void api.reveal(song.id).catch(fail)}>Show in folder</button>
              <button className="danger" onClick={() => void remove()}>
                Delete
              </button>
            </div>
          ) : recording ? (
            <div className="docbar recording">
              {countIn !== null ? (
                <span className="countin">Count-in {countIn || ''}</span>
              ) : (
                <span>
                  <i className="dot" /> Recording {clock(elapsed)} · bar {bar}
                </span>
              )}
              <span className="meta">Stop with ■ Stop or Space.</span>
            </div>
          ) : server?.take ? (
            <div className="docbar">
              <b>New take</b>
              <span className="meta">
                not saved · {server.take.view.key} · {server.take.view.measures} bars · {server.take.view.notes} notes
                {server.take.view.edited && <span className="badge">edited by hand</span>}
              </span>
              <Views angka={prefs.angka} set={(a) => setPrefs({ ...prefs, angka: a })} />
              <button onClick={print} title="Print, or save as PDF from the print dialog">
                Print / PDF
              </button>
              <input
                className="name"
                placeholder="Song name"
                aria-label="Song name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && void save()}
              />
              <button className="primary" onClick={() => void save()}>
                Save
              </button>
              <button className="danger" onClick={() => void discard()}>
                Throw away
              </button>
            </div>
          ) : null}

          {editable && (
            <div className="editbar" aria-label="Edit">
              <span className="label">Edit</span>
              <span className="group" role="group" aria-label="Note length">
                {LENGTH_NAMES.map(([units, label, key]) => (
                  <button
                    key={units}
                    className={selLength === units ? 'active' : ''}
                    title={`${label} note (${key})`}
                    onClick={() => setLength(units)}
                  >
                    {label}
                  </button>
                ))}
                <button
                  title="Dotted (.)"
                  className={[3, 6, 12, 24].includes(selLength) ? 'active' : ''}
                  disabled={sel?.pitch == null}
                  onClick={() => cur && ctx && sel && edit(ed.toggleDot(cur, ctx, sel))}
                >
                  dot
                </button>
              </span>
              <button title="Undo (Ctrl+Z)" disabled={!history.length} onClick={undo}>
                ↶ Undo
              </button>
              <button title="Redo (Ctrl+Y)" disabled={!future.length} onClick={redo}>
                ↷ Redo
              </button>
              <button title="Add a bar at the end" onClick={() => cur && ctx && edit({ doc: ed.addBar(cur, ctx), sel })}>
                + Bar
              </button>
              <button
                title="Remove the last bar (when it is empty)"
                disabled={!cur || !ctx || !ed.removeBar(cur, ctx)}
                onClick={() => {
                  const d = cur && ctx && ed.removeBar(cur, ctx);
                  if (d) edit({ doc: d, sel: null });
                }}
              >
                − Bar
              </button>
              <label className="check" title="Keys pressed on the piano write at the selection (N)">
                <input
                  type="checkbox"
                  checked={prefs.pianoInput}
                  onChange={(e) => setPrefs({ ...prefs, pianoInput: e.target.checked })}
                />
                Enter from piano
              </label>
              {edited && (
                <button className="danger" onClick={() => void undoAll()}>
                  Undo all edits
                </button>
              )}
              <span className="hint">
                {sel
                  ? sel.pitch !== null
                    ? `${noteName(sel.pitch)} selected: ↑↓ pitch · Ctrl+↑↓ octave · Alt+↑↓ chord note · ←→ move · 3–7 length · . dot · Del delete · C–B replace · Shift+C–B add to chord`
                    : `Rest selected: C–B write a note · Shift+C–B too · 3–7 length of new notes · ←→ move${prefs.pianoInput ? ' · or play it on the piano' : ''}`
                  : 'Click a note or rest to edit it.'}
              </span>
            </div>
          )}

          <div className="paper">
            {take ? (
              prefs.angka && !recording && angka ? (
                <NotAngka angka={angka} title={title} beats={take.take.settings.beats} bpm={take.take.settings.bpm} />
              ) : (
                <>
                  {!!countIn && <div className="countin-big">{countIn}</div>}
                  <Score
                    ref={scoreRef}
                    musicxml={take.view.musicxml}
                    live={recording}
                    mark={editable ? mark : null}
                    onPick={editable ? onPick : null}
                  />
                </>
              )
            ) : (
              <div className="empty">
                <p>
                  Press <b>● Record</b> (or Space). The metronome counts one bar in; then play.
                </p>
                <p>The score is written as you play. Stop when you are done, give it a name and save it.</p>
                <p className="muted">
                  Set the tempo and time first: notes are placed on the metronome's beats. Shortest note, key and hand split
                  can be changed afterwards.
                </p>
              </div>
            )}
          </div>
        </main>
      </div>

      <Keyboard down={down} playing={playingKeys} />
    </div>

      {printing && take && (
        <div className="print-area">
          {printing === 'staff' ? (
            <PrintScore musicxml={take.view.musicxml} onReady={() => window.print()} />
          ) : (
            cur &&
            ctx && <NotAngka angka={notAngka(cur, ctx)} title={title} beats={take.take.settings.beats} bpm={take.take.settings.bpm} />
          )}
        </div>
      )}
    </>
  );
}

// Views switches between staff notation (not balok) and not angka.
function Views({ angka, set }: { angka: boolean; set: (angka: boolean) => void }) {
  return (
    <span className="views" role="group" aria-label="Notation">
      <button className={!angka ? 'active' : ''} onClick={() => set(false)}>
        Not balok
      </button>
      <button className={angka ? 'active' : ''} onClick={() => set(true)}>
        Not angka
      </button>
    </span>
  );
}
