import { create, type JsonValue, toJson } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import type { Command, Result } from './background/commands';
import { Feed } from './background/feed';
import {
  EntryState,
  type LogEntry as LogEntryMessage,
  LogEntrySchema,
  Path,
  type WatchLogResponse,
  WatchLogResponseSchema,
} from './gen/san/remote/extension/v1/extension_pb';
import { AttachResponseSchema, ReplyRequestSchema, World } from './gen/san/remote/v1/remote_pb';

// The debug log: every command the hub sent and every RemoteService call a
// website made, with the reply, newest last. Only the service worker writes
// it, and keeps it in chrome.storage.session, so it outlives a restart of the
// worker. The side panel reads it through ExtensionService.WatchLog.

export interface LogEntry {
  id: string; // the hub's command id, or one made for a website call
  kind: string; // exec, openTab, navigate, closeTab, listTabs, focusTab, screenshot, listBrowsers, worker (a worker-service call through the hub)
  path?: 'hub' | 'website'; // how it came; entries saved before websites could call have none: the hub
  origin?: string; // a website call's caller
  at: number; // when it arrived, in ms
  summary: string; // one line: the tab, the world, the url
  request: string; // exec: its code; otherwise the command as JSON
  state: 'running' | 'ok' | 'error';
  ms?: number; // how long it took
  reply?: string; // exec: its result; otherwise the answer as JSON; or the error
}

// From is how a command came: down the hub's Attach stream, or from a website
// (or one of the extension's own pages) over a chrome.runtime port.
export type From = { path: 'hub' } | { path: 'website'; origin: string };

const keep = 200;
const maxText = 20_000;

// logFeed has one message per change, as WatchLog sends them.
export const logFeed = new Feed<WatchLogResponse>();

let entries: Promise<LogEntry[]> | undefined;

async function loadLog(): Promise<LogEntry[]> {
  const { log } = await chrome.storage.session.get('log');
  return (log as LogEntry[] | undefined) ?? [];
}

// snapshot is the whole log, as WatchLog's first message.
export async function snapshot(): Promise<WatchLogResponse> {
  entries ??= loadLog();
  return create(WatchLogResponseSchema, { reset: true, entries: (await entries).map(toMessage) });
}

// save keeps the log and tells the watchers what changed: one entry, or with
// none the whole log (cleared). An entry that is no longer in the log (it was
// cleared while it ran) is not sent, so it does not come back in the panel.
async function save(changed?: LogEntry): Promise<void> {
  const log = await entries!;
  if (log.length > keep) log.splice(0, log.length - keep);
  if (!changed) logFeed.publish(create(WatchLogResponseSchema, { reset: true, entries: log.map(toMessage) }));
  else if (log.includes(changed)) logFeed.publish(create(WatchLogResponseSchema, { entries: [toMessage(changed)] }));
  await chrome.storage.session.set({ log });
}

// logStart adds an entry for a call that has just come in.
export async function logStart(e: Omit<LogEntry, 'at' | 'state' | 'path' | 'origin'>, from: From): Promise<LogEntry> {
  entries ??= loadLog();
  const entry: LogEntry = { ...e, at: Date.now(), state: 'running', path: from.path };
  if (from.path === 'website') entry.origin = from.origin;
  (await entries).push(entry);
  await save(entry);
  return entry;
}

// logDone records how a call ended.
export async function logDone(entry: LogEntry, state: 'ok' | 'error', reply: string): Promise<void> {
  entry.ms = Date.now() - entry.at;
  entry.state = state;
  entry.reply = clip(reply);
  await save(entry);
}

export function logCommand(id: string, cmd: Command, from: From): Promise<LogEntry> {
  const tab = (id: number) => (id ? `tab ${id}` : 'active tab');
  let summary = '';
  switch (cmd.case) {
    case 'exec':
      summary = `${tab(cmd.value.tabId)} · ${cmd.value.world === World.MAIN ? 'main' : 'isolated'} world`;
      break;
    case 'openTab':
      summary = [
        cmd.value.url,
        cmd.value.background && 'background',
        cmd.value.focus && 'focus',
        cmd.value.newWindow && 'new window',
      ].filter(Boolean).join(' · ');
      break;
    case 'focusTab':
    case 'screenshot':
      summary = tab(cmd.value.tabId);
      break;
    case 'navigate':
      summary = `${tab(cmd.value.tabId)} → ${cmd.value.url}`;
      break;
    case 'closeTab':
      summary = tab(cmd.value.tabId);
      break;
  }
  const request =
    cmd.case === 'exec'
      ? clip(cmd.value.code)
      : clip(JSON.stringify(oneof(toJson(AttachResponseSchema, create(AttachResponseSchema, { command: cmd }))), null, 2));
  return logStart({ id, kind: cmd.case ?? 'unknown', summary, request }, from);
}

export function logReply(entry: LogEntry, result: Result): Promise<void> {
  const reply = create(ReplyRequestSchema, { result });
  const r = reply.result;
  if (r.case === 'error') return logDone(entry, 'error', r.value);
  if (r.case === 'exec') return logDone(entry, 'ok', pretty(r.value.resultJson));
  if (r.case === 'screenshot') return logDone(entry, 'ok', `PNG, ${Math.round(r.value.png.length / 1024)} KB`);
  return logDone(entry, 'ok', JSON.stringify(oneof(toJson(ReplyRequestSchema, reply)), null, 2));
}

// oneof is the value of the message's one set oneof field, as JSON.
function oneof(json: JsonValue): JsonValue {
  const fields = Object.entries(json as Record<string, JsonValue>).filter(([k]) => k !== 'commandId');
  return fields[0]?.[1] ?? {};
}

export async function clearLog(): Promise<void> {
  entries = Promise.resolve([]);
  await save();
}

const entryStates = { running: EntryState.RUNNING, ok: EntryState.OK, error: EntryState.ERROR };

function toMessage(e: LogEntry): LogEntryMessage {
  return create(LogEntrySchema, {
    id: e.id,
    kind: e.kind,
    path: e.path === 'website' ? Path.WEBSITE : Path.HUB,
    origin: e.origin ?? '',
    at: timestampFromMs(e.at),
    summary: e.summary,
    request: e.request,
    state: entryStates[e.state],
    durationMs: e.ms,
    reply: e.reply,
  });
}

function pretty(json: string): string {
  try {
    return JSON.stringify(JSON.parse(json), null, 2);
  } catch {
    return json;
  }
}

export function clip(s: string): string {
  return s.length > maxText ? `${s.slice(0, maxText)}\n… ${s.length - maxText} more characters` : s;
}
