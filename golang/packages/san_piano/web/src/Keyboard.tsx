// An 88-key keyboard, A0 to C8, that lights the keys being played: blue for
// the piano, green for playback.

const BLACK = new Set([1, 3, 6, 8, 10]);
const NAMES = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B'];

export const noteName = (n: number) => `${NAMES[n % 12]}${Math.floor(n / 12) - 1}`;

type Props = { down: Set<number>; playing: Set<number> };

export function Keyboard({ down, playing }: Props) {
  const whites: number[] = [];
  for (let n = 21; n <= 108; n++) if (!BLACK.has(n % 12)) whites.push(n);
  const width = 100 / whites.length;
  const cls = (n: number) => (down.has(n) ? ' down' : playing.has(n) ? ' playing' : '');
  return (
    <div className="keyboard" aria-label="Piano keys">
      {whites.map((n) => (
        <div key={n} className={'white' + cls(n)} title={noteName(n)}>
          {n % 12 === 0 && <span>{noteName(n)}</span>}
        </div>
      ))}
      {Array.from({ length: 88 }, (_, i) => i + 21)
        .filter((n) => BLACK.has(n % 12))
        .map((n) => {
          const left = whites.indexOf(n - 1) + 1; // right edge of the white key below
          return (
            <div
              key={n}
              className={'black' + cls(n)}
              title={noteName(n)}
              style={{ left: `calc(${left * width}% - ${width * 0.3}%)`, width: `${width * 0.6}%` }}
            />
          );
        })}
    </div>
  );
}
