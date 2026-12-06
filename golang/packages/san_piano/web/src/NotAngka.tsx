// Draws a score as not angka (see angka.ts): bars of beats, the right
// hand above the left.

import type { Angka, Beat, Num } from './angka.ts';

function NumView({ n }: { n: Num }) {
  const cls = 'num' + (n.acc > 0 ? ' up' : n.acc < 0 ? ' down' : '');
  return (
    <span className={cls}>
      {n.dots > 0 && <i className="dots hi">{'•'.repeat(n.dots)}</i>}
      {n.digit}
      {n.dots < 0 && <i className="dots lo">{'•'.repeat(-n.dots)}</i>}
    </span>
  );
}

function BeatView({ beat }: { beat: Beat }) {
  return (
    <span className={`beat sub${beat.sub}`}>
      <span className="cells">
        {beat.cells.map((cell, i) => (
          <span className="cell" key={i}>
            {cell.kind === 'note' ? (
              <span className="chord">
                {[...cell.nums].reverse().map((n, j) => (
                  <NumView n={n} key={j} />
                ))}
              </span>
            ) : cell.kind === 'hold' ? (
              <span className="num hold">.</span>
            ) : (
              <span className="num">0</span>
            )}
          </span>
        ))}
      </span>
    </span>
  );
}

type Props = { angka: Angka; title: string; beats: number; bpm: number };

export function NotAngka({ angka, title, beats, bpm }: Props) {
  const staves = ([0, 1] as const).filter((s) => angka.used[s]);
  if (!staves.length) staves.push(0);
  return (
    <div className="angka">
      <h2>{title}</h2>
      <div className="angka-head">
        <b>Do = {angka.doName}</b>
        <span>{beats}/4</span>
        <span>♩ = {bpm}</span>
      </div>
      <div className="angka-bars">
        {angka.bars.map((bar, i) => (
          <div className={'angka-bar' + (i === angka.bars.length - 1 ? ' last' : '')} key={i}>
            <span className="bar-no">{i + 1}</span>
            {staves.map((s) => (
              <div className="angka-row" key={s}>
                {bar.staves[s].map((beat, j) => (
                  <BeatView beat={beat} key={j} />
                ))}
              </div>
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}
