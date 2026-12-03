import { create, toJson } from '@bufbuild/protobuf';
import { Code, ConnectError, type ConnectRouter, type HandlerContext, type ServiceImpl } from '@connectrpc/connect';
import { callerKey } from '@wargasipil/connectrpc-service-worker';
import { ExtensionService } from '../gen/san/remote/extension/v1/extension_pb';
import { ListBrowsersResponseSchema, RemoteService } from '../gen/san/remote/v1/remote_pb';
import { WorkerTestService } from '../gen/san/remote/workertest/v1/workertest_pb';
import { clearLog as clear, type From, logDone, logFeed, logStart, snapshot } from '../log';
import { type Command, type Result, carryOut, thisBrowser } from './commands';
import { currentStatus, statusFeed } from './status';
import { workerTest } from './testing';

// The services the worker serves, with @wargasipil/connectrpc-service-worker
// (started in index.ts): over chrome.runtime ports, and the worker services
// also to Go code through the hub (tunnel.ts). Who may call which is decided
// in access.ts.

// A test build (VITE_TEST_SERVICES=1) also serves WorkerTestService.
// vite.config.ts defines the flag as a constant, so a production bundle
// drops the branch and testing.ts with it.
const testServices = import.meta.env.VITE_TEST_SERVICES === '1';

// routes registers every service. reattach attaches to the hub now, unless an
// attach is already running (index.ts).
export function routes(reattach: () => void) {
  return (router: ConnectRouter) => {
    router.service(RemoteService, remote);
    router.service(ExtensionService, extension(reattach));
    workerServices(router);
  };
}

// workerServices registers the worker services: Connect services Go code
// calls through the hub (golang/packages/san_remote/docs/worker-services.md).
// Register yours here. The worker announces each one to the hub when it
// attaches, and the hub forwards calls only for announced services. A method
// reads the browser and tab the caller picked with
// ctx.values.get(targetKey), or requireTab(ctx) when it needs a tab
// (target.ts). Pages of the extension and loopback websites may call them
// over ports too, as RemoteService.
function workerServices(router: ConnectRouter): void {
  if (testServices) router.service(WorkerTestService, workerTest);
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
