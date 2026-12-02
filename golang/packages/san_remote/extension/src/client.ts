import { ConnectError, createClient } from '@connectrpc/connect';
import { createServiceWorkerTransport } from '@wargasipil/connectrpc-service-worker';
import { useEffect, useState } from 'react';
import {
  ExtensionService,
  type LogEntry,
  type Status,
  type WatchLogResponse,
} from './gen/san/remote/extension/v1/extension_pb';

// The popup's and the side panel's client of the service worker's
// ExtensionService, over a chrome.runtime port (no HTTP). The worker answers
// only the extension's own pages.
export const extension = createClient(ExtensionService, createServiceWorkerTransport());

// The worker keeps the newest 200 log entries; so does the panel.
const keep = 200;

// watch reads a server stream until stop is called. When the stream breaks
// (Chrome stopped or reloaded the worker: unavailable), it calls again after
// a second, which starts the worker again; the first message then brings the
// whole state back.
function watch<T>(open: (signal: AbortSignal) => AsyncIterable<T>, each: (msg: T) => void): () => void {
  const abort = new AbortController();
  void (async () => {
    while (!abort.signal.aborted) {
      try {
        for await (const msg of open(abort.signal)) each(msg);
      } catch (e) {
        if (abort.signal.aborted) return;
        console.warn('san_remote: the worker stream broke, trying again', ConnectError.from(e).message);
      }
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  })();
  return () => abort.abort();
}

// useStatus is the worker's link to the hub, live (WatchStatus).
export function useStatus(): Status | undefined {
  const [status, setStatus] = useState<Status>();
  useEffect(() => watch((signal) => extension.watchStatus({}, { signal }), (msg) => setStatus(msg.status)), []);
  return status;
}

// useLog is the command log, oldest first, live (WatchLog).
export function useLog(): LogEntry[] {
  const [log, setLog] = useState<LogEntry[]>([]);
  useEffect(() => watch((signal) => extension.watchLog({}, { signal }), (msg) => setLog((log) => merge(log, msg))), []);
  return log;
}

function merge(log: LogEntry[], msg: WatchLogResponse): LogEntry[] {
  if (msg.reset) return msg.entries;
  const next = [...log];
  for (const e of msg.entries) {
    const i = next.findIndex((old) => old.id === e.id);
    if (i >= 0) next[i] = e;
    else next.push(e);
  }
  return next.length > keep ? next.slice(next.length - keep) : next;
}
