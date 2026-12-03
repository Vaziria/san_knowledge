import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type Client } from '@connectrpc/connect';
import { codeToString } from '@connectrpc/connect/protocol-connect';
import type { CallHandler } from '@wargasipil/connectrpc-service-worker';
import { ExtensionService } from '../gen/san/remote/extension/v1/extension_pb';
import {
  BrowserService,
  type HeaderSchema,
  RemoteService,
  type RpcCall,
  type RpcReplySchema,
} from '../gen/san/remote/v1/remote_pb';
import { logDone, logStart } from '../log';
import { browserHeader, tabHeader } from './target';

// Worker services: Connect services this worker serves to Go code through
// the hub (docs/worker-services.md in golang/packages/san_remote; the user,
// 2026-12-03: "we need ability to call that service worker by san remote as
// connect rpc to"). A Go client calls the hub; the hub sends the call down
// the Attach stream as an rpc_call; serveCall runs it through the same
// Connect handler code the ports use (createCallHandler) and sends the
// response back with Reply, as numbered rpc_reply pieces, one at a time.

// The largest piece of a response per Reply: the hub's MaxWorkerChunkBytes.
const maxPiece = 1024 * 1024;

// Never served through the hub: the hub serves RemoteService and
// BrowserService itself, and ExtensionService is only for the extension's
// own pages.
const notThroughHub = new Set([RemoteService.typeName, BrowserService.typeName, ExtensionService.typeName]);

// announcedServices are the services the worker announces to the hub when
// it attaches (AttachRequest.services): the handler's, without the ones
// above.
export function announcedServices(handler: CallHandler): string[] {
  return handler.services.filter((s) => !notThroughHub.has(s));
}

// The calls running, by the hub's command id, so rpc_cancel can stop one.
const running = new Map<string, AbortController>();

type Part = NonNullable<MessageInitShape<typeof RpcReplySchema>['part']>;

// serveCall runs one rpc_call and answers it. It does not throw. When a
// Reply fails (the hub ended the call: cancelled, timed out, its caller
// went away) or the hub sends rpc_cancel, the method is cancelled and
// nothing more is sent.
export async function serveCall(
  client: Client<typeof BrowserService>,
  handler: CallHandler,
  announced: readonly string[],
  id: string,
  call: RpcCall,
  server: string,
): Promise<void> {
  const abort = new AbortController();
  running.set(id, abort);
  let seq = 0;
  const send = async (part: Part): Promise<void> => {
    try {
      await client.reply({ commandId: id, result: { case: 'rpcReply', value: { seq: ++seq, part } } });
    } catch (e) {
      abort.abort(new ConnectError(`the hub ended the call: ${ConnectError.from(e).rawMessage}`, Code.Canceled));
      throw e;
    }
  };
  const header = call.headers.map((h): [string, string] => [h.name, h.value]);
  const entry = await logStart({ id, kind: 'worker', summary: summary(call.path, header), request: '' }, { path: 'hub' });
  let state: 'ok' | 'error' = 'ok';
  let reply = '';
  try {
    const service = call.path.split('/')[1] ?? '';
    if (!announced.includes(service)) {
      throw new ConnectError(`${call.path} is not served through the hub`, Code.Unimplemented);
    }
    const res = await handler.handle({
      path: call.path,
      header,
      body: call.body,
      // The hub is an outside caller: requestGate keeps ExtensionService
      // from it, as from websites.
      caller: { external: true, origin: originOf(server), sender: { url: server } },
      signal: abort.signal,
    });
    await send({ case: 'head', value: { status: res.status, headers: headerList(res.header) } });
    for await (const chunk of res.body) {
      for (let at = 0; at < chunk.byteLength; at += maxPiece) {
        await send({ case: 'data', value: chunk.subarray(at, Math.min(at + maxPiece, chunk.byteLength)) });
      }
    }
    await send({ case: 'end', value: { trailers: headerList(res.trailer) } });
    reply = `HTTP ${res.status}`;
    if (res.status !== 200) state = 'error';
  } catch (e) {
    state = 'error';
    if (abort.signal.aborted) {
      reply = `stopped: ${reasonOf(abort.signal)}`;
    } else {
      const err = ConnectError.from(e, Code.Internal);
      reply = `${codeToString(err.code)}: ${err.rawMessage}`;
      await send({ case: 'error', value: { code: codeToString(err.code), message: err.rawMessage } }).catch(() => {});
    }
  } finally {
    running.delete(id);
  }
  await logDone(entry, state, reply);
}

// cancelCall stops a running call, for the hub's rpc_cancel.
export function cancelCall(id: string, reason: string): void {
  running.get(id)?.abort(new ConnectError(`cancelled by the hub: ${reason || 'no reason given'}`, Code.Canceled));
}

// cancelAll stops every running call: the Attach stream ended, so no Reply
// could reach the hub's caller any more.
export function cancelAll(reason: string): void {
  for (const abort of running.values()) abort.abort(new ConnectError(reason, Code.Canceled));
}

function headerList(h: Headers): MessageInitShape<typeof HeaderSchema>[] {
  const out: MessageInitShape<typeof HeaderSchema>[] = [];
  h.forEach((value, name) => out.push({ name, value }));
  return out;
}

function originOf(server: string): string {
  try {
    return new URL(server).origin;
  } catch {
    return server;
  }
}

function reasonOf(signal: AbortSignal): string {
  const r: unknown = signal.reason;
  return r instanceof ConnectError ? r.rawMessage : r instanceof Error ? r.message : String(r);
}

// summary is the log line: the method, and the target when one was sent.
function summary(path: string, header: [string, string][]): string {
  const get = (name: string) => header.find(([n]) => n.toLowerCase() === name.toLowerCase())?.[1];
  const target = [get(browserHeader) && `browser ${get(browserHeader)}`, get(tabHeader) && `tab ${get(tabHeader)}`].filter(Boolean);
  return target.length ? `${path} (${target.join(', ')})` : path;
}
