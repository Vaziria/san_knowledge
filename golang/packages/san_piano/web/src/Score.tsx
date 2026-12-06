// The score, drawn by OpenSheetMusicDisplay from the server's MusicXML, with
// a cursor that follows playback, notes that can be clicked to select them
// for editing, and the selection shown in blue.

import { OpenSheetMusicDisplay, PointF2D, type GraphicalNote } from 'opensheetmusicdisplay';
import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';

export type ScoreHandle = {
  // follow moves the cursor to the note at the given place in the score,
  // in whole notes from measure 1, or hides it (null).
  follow: (whole: number | null) => void;
};

// Mark is what to show selected: a staff's notes (or rests, pitch null)
// from start to end, in sixteenths from measure 1.
export type Mark = { staff: 0 | 1; start: number; end: number; pitch: number | null };

export type Hit = { staff: 0 | 1; time: number; pitch: number | null };

type Props = {
  musicxml: string;
  // live keeps the newest bar in view while a take is being recorded.
  live: boolean;
  mark?: Mark | null;
  // onPick gets a click on a note or rest: its staff, its place in
  // sixteenths and its key (null for a rest); null for a click elsewhere.
  onPick?: ((hit: Hit | null) => void) | null;
};

// A drawn note or rest.
type Drawn = Hit & { heads: Element[]; group: Element | null; gn: GraphicalNote };

// OSMD's half tone is 48 for middle C (MIDI 60): its octave 1 is MusicXML's
// octave 4, counted 12 half tones an octave from its octave 0.
const MIDI_OFFSET = 12;

// drawnNotes lists every note and rest OSMD drew, with its SVG elements.
export function drawnNotes(osmd: OpenSheetMusicDisplay): Drawn[] {
  const out: Drawn[] = [];
  for (const measure of osmd.GraphicSheet?.MeasureList ?? []) {
    measure.forEach((staffMeasure, staff) => {
      for (const entry of staffMeasure?.staffEntries ?? []) {
        for (const ve of entry.graphicalVoiceEntries) {
          for (const gn of ve.notes) {
            const note = gn.sourceNote;
            const vf = gn as GraphicalNote & {
              getNoteheadSVGs?: () => HTMLElement[];
              getSVGGElement?: () => SVGGElement;
              vfnoteIndex?: number;
            };
            const rest = note.isRest();
            const heads = rest ? [] : (vf.getNoteheadSVGs?.() ?? []);
            const own = heads.length > 1 && vf.vfnoteIndex !== undefined ? heads[vf.vfnoteIndex] : undefined;
            out.push({
              staff: staff === 0 ? 0 : 1,
              time: Math.round(note.getAbsoluteTimestamp().RealValue * 16),
              pitch: rest || !note.Pitch ? null : note.Pitch.getHalfTone() + MIDI_OFFSET,
              heads: own ? [own] : heads,
              group: vf.getSVGGElement?.() ?? null,
              gn,
            });
          }
        }
      }
    });
  }
  return out;
}

const OPTIONS = {
  backend: 'svg',
  autoBeam: true,
  drawTitle: true,
  drawComposer: false,
  drawCredits: false,
  drawPartNames: false,
  drawMeasureNumbers: true,
  drawMetronomeMarks: true,
};

export const Score = forwardRef<ScoreHandle, Props>(function Score({ musicxml, live, mark, onPick }, ref) {
  const box = useRef<HTMLDivElement>(null);
  const osmd = useRef<OpenSheetMusicDisplay | null>(null);
  const times = useRef<number[]>([]); // the cursor's stops, in whole notes
  const at = useRef(-1); // the cursor's stop, -1 when hidden
  const busy = useRef(false);
  const waiting = useRef<string | null>(null);
  const drawn = useRef<Drawn[]>([]);
  const [drawings, setDrawings] = useState(0); // counts finished drawings
  const liveRef = useRef(live);
  liveRef.current = live;
  const pickRef = useRef(onPick);
  pickRef.current = onPick;

  useEffect(() => {
    osmd.current = new OpenSheetMusicDisplay(box.current!, {
      ...OPTIONS,
      autoResize: true,
      followCursor: true,
      cursorsOptions: [{ type: 0, color: '#2f9e44', alpha: 0.45, follow: true }],
    });
    return () => {
      osmd.current?.clear();
      osmd.current = null;
    };
  }, []);

  useEffect(() => {
    // Drawing takes a moment on long scores; while one is drawn, only the
    // newest of the scores that arrive meanwhile is drawn next.
    const draw = async (xml: string) => {
      const o = osmd.current;
      if (!o) return;
      busy.current = true;
      try {
        const scroller = box.current?.parentElement;
        const top = scroller?.scrollTop ?? 0;
        await o.load(xml);
        o.render();
        if (scroller && !liveRef.current) scroller.scrollTop = top; // an edit keeps the place
        // Collect where the cursor stops, then hide it.
        const c = o.cursor;
        const stops: number[] = [];
        c.reset();
        for (let guard = 0; !c.Iterator.EndReached && guard < 100000; guard++) {
          stops.push(c.Iterator.currentTimeStamp.RealValue);
          c.next();
        }
        c.reset();
        c.hide();
        times.current = stops;
        at.current = -1;
        drawn.current = drawnNotes(o);
        setDrawings((n) => n + 1);
        if (liveRef.current) scroller?.scrollTo({ top: 1e9, behavior: 'smooth' });
      } catch (e) {
        console.error('drawing the score', e);
      } finally {
        busy.current = false;
      }
      const next = waiting.current;
      waiting.current = null;
      if (next !== null) void draw(next);
    };
    if (busy.current) waiting.current = musicxml;
    else void draw(musicxml);
  }, [musicxml]);

  // Show the selection: blue noteheads, or a blue rest.
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    el.querySelectorAll('.sel').forEach((e) => e.classList.remove('sel'));
    if (!mark) return;
    for (const d of drawn.current) {
      if (d.staff !== mark.staff || d.time < mark.start || d.time >= mark.end) continue;
      if (mark.pitch === null ? d.pitch === null : d.pitch === mark.pitch) {
        for (const e of d.pitch === null ? [d.group] : d.heads) e?.classList.add('sel');
      }
    }
  }, [mark, drawings]);

  // A click selects the note or rest under it, or the nearest one.
  useEffect(() => {
    const el = box.current!;
    const click = (e: MouseEvent) => {
      const pick = pickRef.current;
      if (!pick) return;
      const target = e.target as Element;
      let hit = drawn.current.find((d) => d.heads.some((h) => h.contains(target)));
      hit ??= drawn.current.find((d) => d.group?.contains(target));
      if (!hit && osmd.current?.GraphicSheet) {
        try {
          const sheet = osmd.current.GraphicSheet;
          const p = sheet.svgToOsmd(sheet.domToSvg(new PointF2D(e.clientX, e.clientY)));
          const near = sheet.GetNearestNote(p, new PointF2D(1.5, 2.5));
          hit = drawn.current.find((d) => d.gn === near);
        } catch {
          // no note near
        }
      }
      pick(hit ? { staff: hit.staff, time: hit.time, pitch: hit.pitch } : null);
    };
    el.addEventListener('click', click);
    return () => el.removeEventListener('click', click);
  }, []);

  useImperativeHandle(ref, () => ({
    follow(whole) {
      const o = osmd.current;
      if (!o || busy.current) return;
      const c = o.cursor;
      if (whole === null) {
        c.hide();
        at.current = -1;
        return;
      }
      let i = 0;
      const ts = times.current;
      while (i + 1 < ts.length && ts[i + 1] <= whole + 1e-6) i++;
      if (i === at.current) return;
      if (c.Hidden) c.show();
      if (at.current < 0 || i < at.current) {
        c.reset();
        at.current = 0;
      }
      while (at.current < i) {
        c.next();
        at.current++;
      }
      c.update();
    },
  }));

  return <div className={'score' + (onPick ? ' editable' : '')} ref={box} data-drawings={drawings} />;
});

// PrintScore draws the score on A4 pages for printing, then calls onReady.
export function PrintScore({ musicxml, onReady }: { musicxml: string; onReady: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const ready = useRef(onReady);
  ready.current = onReady;
  useEffect(() => {
    const o = new OpenSheetMusicDisplay(box.current!, { ...OPTIONS, autoResize: false, pageFormat: 'A4_P' });
    let gone = false;
    void o.load(musicxml).then(() => {
      if (gone) return;
      o.render();
      ready.current();
    });
    return () => {
      gone = true;
      o.clear();
    };
  }, [musicxml]);
  return <div className="print-score" ref={box} />;
}
