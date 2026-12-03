import { Code, ConnectError, type ServiceImpl } from '@connectrpc/connect';
import { callerKey } from '@wargasipil/connectrpc-service-worker';
import { WorkerTestService } from '../gen/san/remote/workertest/v1/workertest_pb';
import { requireTab, targetKey } from './target';

// WorkerTestService, the worker service the end-to-end test calls from Go
// through the hub. Only a test build registers it (VITE_TEST_SERVICES=1,
// services.ts); a production bundle does not contain this file.

// How each Hang call ended, by its id, for Outcome.
const outcomes = new Map<string, string>();

export const workerTest: ServiceImpl<typeof WorkerTestService> = {
  echo(req, ctx) {
    const target = ctx.values.get(targetKey);
    const caller = ctx.values.get(callerKey);
    ctx.responseHeader.set('x-echo', req.text);
    return {
      text: req.text,
      data: req.data,
      browser: target.browser ?? '',
      tab: target.tab ?? 0,
      callerExternal: caller?.external ?? false,
      callerOrigin: caller?.origin ?? '',
    };
  },
  async *count(req, ctx) {
    for (let n = 1; n <= req.to; n++) {
      if (req.intervalMs > 0) await sleep(req.intervalMs, ctx.signal);
      yield { number: n };
    }
  },
  async hang(req, ctx) {
    outcomes.set(req.id, 'running');
    try {
      await sleep(req.durationMs > 0 ? req.durationMs : 2 ** 31 - 1, ctx.signal);
    } catch (e) {
      outcomes.set(req.id, 'cancelled');
      throw e;
    }
    outcomes.set(req.id, 'finished');
    return {};
  },
  outcome(req) {
    return { state: outcomes.get(req.id) ?? '' };
  },
  needTab(_req, ctx) {
    return { tab: requireTab(ctx) };
  },
};

// sleep waits ms, or rejects with the signal's reason when it aborts first.
function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason ?? new ConnectError('cancelled', Code.Canceled));
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal.reason ?? new ConnectError('cancelled', Code.Canceled));
    };
    signal.addEventListener('abort', onAbort, { once: true });
  });
}
