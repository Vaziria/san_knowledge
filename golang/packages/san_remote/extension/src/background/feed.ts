// Feed hands each published value to everyone watching it. It backs the
// server streams of ExtensionService (WatchStatus, WatchLog).
export class Feed<T> {
  private readonly watchers = new Set<(value: T) => void>();

  publish(value: T): void {
    for (const w of this.watchers) w(value);
  }

  // watch yields first(), then every value published after watch was called,
  // until signal aborts (the caller went away or cancelled). It starts
  // listening before first() runs, so nothing published meanwhile is lost: a
  // value can come twice, never zero times.
  async *watch(signal: AbortSignal, first: () => T | Promise<T>): AsyncGenerator<T> {
    const queue: T[] = [];
    let wake: (() => void) | undefined;
    const add = (value: T) => {
      queue.push(value);
      wake?.();
    };
    const stop = () => wake?.();
    this.watchers.add(add);
    signal.addEventListener('abort', stop);
    try {
      yield await first();
      while (!signal.aborted) {
        const next = queue.shift();
        if (next !== undefined) {
          yield next;
          continue;
        }
        await new Promise<void>((resolve) => (wake = resolve));
        wake = undefined;
      }
    } finally {
      this.watchers.delete(add);
      signal.removeEventListener('abort', stop);
    }
  }
}
