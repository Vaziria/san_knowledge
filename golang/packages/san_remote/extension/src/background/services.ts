import { create, toJson } from '@bufbuild/protobuf';
import { Code, ConnectError, type ConnectRouter, type HandlerContext, type ServiceImpl } from '@connectrpc/connect';
import { callerKey } from '@wargasipil/connectrpc-service-worker';
import { ExtensionService } from '../gen/san/remote/extension/v1/extension_pb';
import { ListBrowsersResponseSchema, RemoteService } from '../gen/san/remote/v1/remote_pb';
import { clearLog as clear, type From, logDone, logFeed, logStart, snapshot } from '../log';
import { type Command, type Result, carryOut, thisBrowser } from './commands';
import { currentStatus, statusFeed } from './status';

// The services the worker serves over chrome.runtime ports, with
// @wargasipil/connectrpc-service-worker (started in index.ts). Who may call
// which is decided in access.ts.

// routes registers both services. reattach attaches to the hub now, unless an
// attach is already running (index.ts).
export function routes(reattach: () => void) {
  return (router: ConnectRouter) => {
    router.service(RemoteService, remote);
    router.service(ExtensionService, extension(reattach));
  };
}

// RemoteService for websites: the hub's commands, run in this browser by the
// same code (carryOut) and logged with the caller's origin. A failed command
// is aborted with its message, as it is through the hub.
const remote: ServiceImpl<typeof RemoteService> = {
  async listBrowsers(_req, ctx) {
    const entry = await logStart({ id: crypto.randomUUID(), kind: 'listBrowsers', summary: 'this browser', request: '{}' }, from(ctx));
    try {
      const res = create(ListBrowsersResponseSchema, { browsers: [await thisBrowser()] });
      await logDone(entry, 'ok', JSON.stringify(toJson(ListBrowsersResponseSchema, res), null, 2));
      return res;
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      await logDone(entry, 'error', message);
      throw new ConnectError(message, Code.Aborted);
    }
  },
  listTabs: (req, ctx) => call(ctx, { case: 'listTabs', value: req }),
  openTab: (req, ctx) => call(ctx, { case: 'openTab', value: req }),
  navigate: (req, ctx) => call(ctx, { case: 'navigate', value: req }),
  closeTab: (req, ctx) => call(ctx, { case: 'closeTab', value: req }),
  focusTab: (req, ctx) => call(ctx, { case: 'focusTab', value: req }),
  screenshot: (req, ctx) => call(ctx, { case: 'screenshot', value: req }),
  exec: (req, ctx) => call(ctx, { case: 'exec', value: req }),
};

type Kind = Exclude<Command['case'], 'ping' | undefined>;
type Answer<K extends Kind> = Extract<Result, { case: K }>['value'];

async function call<K extends Kind>(ctx: HandlerContext, cmd: Extract<Command, { case: K }>): Promise<Answer<K>> {
  const result = await carryOut(crypto.randomUUID(), cmd, from(ctx));
  if (result.case === 'error') throw new ConnectError(result.value, Code.Aborted);
  return result.value as Answer<K>;
}

function from(ctx: HandlerContext): From {
  return { path: 'website', origin: ctx.values.get(callerKey)?.origin ?? 'unknown' };
}

// ExtensionService for the popup and the side panel.
function extension(reattach: () => void): ServiceImpl<typeof ExtensionService> {
  return {
    getStatus: () => ({ status: currentStatus() }),
    async *watchStatus(_req, ctx) {
      for await (const status of statusFeed.watch(ctx.signal, currentStatus)) yield { status };
    },
    watchLog: (_req, ctx) => logFeed.watch(ctx.signal, snapshot),
    async clearLog() {
      await clear();
      return {};
    },
    reattach() {
      reattach();
      return {};
    },
  };
}
