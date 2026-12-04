# San Remote extension

The browser half of the San Remote bridge. It attaches to `san_remote serve`
on this computer and runs the JavaScript and tab commands the server sends, in
this browser's tabs. Websites served on this computer's loopback can call the
same commands straight from the page, without the server. How to install and
use it is in [docs/readme.md](../docs/readme.md). It is part of the
`github.com/wargasipil/san_remote` package (its `go.mod` here is an empty
module that keeps Go tooling out of `node_modules`). It knows no site: the
site services (X, Threads, ...) are San Remote Apps', in Go, and reach the
page through `Exec` like any other caller.

Manifest V3, Chrome or Edge 135+. Written in TypeScript; the popup and the
debug side panel use React and Chakra UI. Vite builds it into `dist/`.

```powershell
npm install
npm run build      # typecheck + build into dist/
npm run dev        # rebuild on change; then reload the extension
npm run gen        # regenerate src/gen from the protos (runs buf in golang/packages/san_remote)
```

To install, open `chrome://extensions`, turn on Developer mode, use **Load
unpacked** on `dist/`, then turn on **Allow User Scripts** in the
extension's Details. The `key` in `public/manifest.json` fixes the
extension id to `kmlmiiljeiakjbilabmpdiegmoagkmkg`, which the server checks.
After a change to `public/manifest.json`, press **Reload** on the extension
in `chrome://extensions`: an unpacked extension reads its manifest only then.

## The services in the service worker

The worker serves Connect services over `chrome.runtime` ports, with
[@wargasipil/connectrpc-service-worker](https://github.com/wargasipil/connectrpc-service-worker)
(no HTTP: callers use `createServiceWorkerTransport()` instead of a URL),
and its worker services also to Go code through the hub (see
[Worker services](#worker-services) below).

- **ExtensionService** (`protos/san/remote/extension/v1/extension.proto`,
  TypeScript only): for the extension's own popup and side panel. `GetStatus`
  and `WatchStatus` (the link to the hub: the current status first, then each
  change), `WatchLog` (the log so far, then each new command and reply),
  `ClearLog`, `Reattach`. Websites and content scripts are refused with
  `permission_denied`.
- **RemoteService** (`protos/san/remote/v1/remote.proto`, the same service the
  hub serves over HTTP): `ListBrowsers` (this browser only, with no
  `attached_at`), `ListTabs`, `OpenTab`, `Navigate`, `CloseTab`, `FocusTab`,
  `Screenshot`, `Exec`. They run the same code as the hub's commands
  (`src/background/commands.ts`), so they behave the same: a command that
  fails comes back `aborted` with its message, as through the hub. A
  request's `browser` field is ignored here: it is this browser.

- **Worker services** (none in a production build yet; a test build adds
  `WorkerTestService`): the services registered in `workerServices()` in
  `src/background/services.ts`.

The hub link itself is unchanged for the commands: the worker attaches to
`san_remote serve` with `BrowserService.Attach` and answers each command
with `Reply`. The Server setting may have a path, for a hub mounted under a
prefix on another server (`http://127.0.0.1:8080/san_remote`).

## Worker services

A worker service is a Connect service this worker serves to Go code through
the hub: Go calls the hub with a generated connect-go client, the hub sends
the call down the Attach stream as an `rpc_call`, and the worker answers
with numbered `rpc_reply` pieces through `Reply`. The full guide (adding
one, calling it from Go, errors, limits) is
[golang/packages/san_remote/docs/worker-services.md](../docs/worker-services.md).

- **Register** a service in `workerServices()` in
  `src/background/services.ts`. When the worker attaches it announces every
  service registered there (`AttachRequest.services`, from
  `announcedServices` in `tunnel.ts`); RemoteService, BrowserService and
  ExtensionService are never announced. The hub forwards calls only for
  announced services, so after adding one, rebuild and press **Reload**.
- **Running a call** (`src/background/tunnel.ts`): `serveCall` runs the
  `rpc_call` through `createCallHandler` from
  `@wargasipil/connectrpc-service-worker`, built in `index.ts` from the same
  routes, request gate and interceptors as the ports. The caller is the hub
  (`callerKey`: `external: true`, the hub server's origin), so the request
  gate refuses ExtensionService to it as to websites. The response goes back
  one Reply at a time (head, data of at most 1 MiB, end or error); a Reply
  that fails, the hub's `rpc_cancel`, or the Attach stream ending aborts the
  method's `ctx.signal`. Each call shows in the side panel as `worker`.
- **The target** (`src/background/target.ts`): the `readTarget` interceptor
  reads the `San-Remote-Browser` and `San-Remote-Tab` headers into
  `targetKey`, `{ browser?: string; tab?: number }`, for every method,
  through the hub and over ports. A method that needs a tab calls
  `requireTab(ctx)`, which fails `invalid_argument` when no tab was sent; it
  never falls back to the active tab.

```ts
import type { ServiceImpl } from '@connectrpc/connect';
import { requireTab, targetKey } from './target';

export const tabTools: ServiceImpl<typeof TabToolsService> = {
  async title(_req, ctx) {
    const tab = await chrome.tabs.get(requireTab(ctx));
    return { title: tab.title ?? '' };
  },
  whoAsked(_req, ctx) {
    return { browser: ctx.values.get(targetKey).browser ?? '' };
  },
};
```

### The test build flag

`VITE_TEST_SERVICES=1` builds `WorkerTestService` in (`src/background/testing.ts`,
for the end-to-end test). `vite.config.ts` defines the flag as a constant,
so `npm run build` without it leaves the test service out of the bundle
entirely; check with `grep -rl x-echo dist` (no output).

### Calling from a website

Any page served on this computer's loopback may call RemoteService: http or
https on `localhost`, `127.0.0.1` or `[::1]`, on any port. Two checks let it
in, both needed:

1. Chrome: `externally_connectable.matches` in `public/manifest.json` lists
   those hosts without a port, which matches every port (checked in
   Chromium 151: `http://127.0.0.1/*` let in two random ports, and
   `localhost` and `[::1]` the same way).
2. The worker: `allowOrigins` is `allowLoopback` in
   `src/background/access.ts`. It parses the origin with `new URL` and takes
   only those three hosts over http or https, so `http://127.0.0.1.evil.com`
   is refused even if a manifest let it connect.

Other origins get no `chrome.runtime.connect` at all, so their calls fail
with `unavailable`.

```ts
import { createClient } from '@connectrpc/connect';
import { createServiceWorkerTransport } from '@wargasipil/connectrpc-service-worker';
import { RemoteService } from './gen/san/remote/v1/remote_pb'; // generated from remote.proto

const remote = createClient(RemoteService, createServiceWorkerTransport({ extensionId: 'kmlmiiljeiakjbilabmpdiegmoagkmkg' }));

const { tabs } = await remote.listTabs({});
const { resultJson } = await remote.exec({ tabId: tabs[0].id, code: 'return document.title' });
```

The page needs `@wargasipil/connectrpc-service-worker`, `@connectrpc/connect`
2.3+ and `@bufbuild/protobuf`, and the TypeScript generated from
`remote.proto` with `protoc-gen-es`. When the extension is not installed (or
not reloaded since `externally_connectable` was added), calls fail with
`unavailable`.

**The risk:** any page served on this machine's loopback can then run code
in the signed-in browser, on every site it is signed in to, `Exec` included.
That means every local dev server, every tool that opens a local web UI, and
any local page a program on this computer serves. Run only servers you trust
on loopback while the extension is installed.

Each website call shows in the side panel next to the hub's commands, marked
`website` with the caller's origin (`hub` for the hub's).

## Files

- `src/background/`: the service worker, plain TypeScript.
  - `index.ts` serves the two services (at the top level, so a call wakes a
    stopped worker), attaches to the server, keeps the worker alive and
    reattaches.
  - `commands.ts` runs the commands, for both ways in (`carryOut`): tabs
    through `chrome.tabs`, code through `chrome.userScripts.execute`.
  - `services.ts` ExtensionService and RemoteService over ports, and the
    worker services (`workerServices()`).
  - `tunnel.ts` runs the worker-service calls that come through the hub.
  - `target.ts` `targetKey`, `readTarget` and `requireTab`.
  - `testing.ts` `WorkerTestService`, in test builds only.
  - `access.ts` who may call: `allowLoopback` and the request gate that
    keeps ExtensionService to the extension's own pages.
  - `status.ts` the link to the hub, for GetStatus and WatchStatus.
  - `feed.ts` hands each change to the open server streams.
- `src/popup/`: the popup. It shows the connection status, warns when Allow
  User Scripts is off, opens the debug panel, and has the server URL and
  browser name settings.
- `src/sidepanel/`: the debug panel. It shows every command the hub sent and
  every call a website made, with its reply, live.
- `src/client.ts`: the popup's and the panel's ExtensionService client, and
  the hooks that keep reading its streams (again after a worker restart).
- `src/log.ts`: the command log behind the panel. Only the worker writes it,
  and keeps it in `chrome.storage.session`, so it survives a restart of the
  worker.
- `e2e/browser.mjs`: the browser half of the worker-services end-to-end
  test (`e2e/worker_test.go` in the package starts it): Playwright's
  Chromium with a test build loaded, and a command to stop the worker.
- `src/settings.ts`: settings in `chrome.storage.local`; `normalizeServer`
  checks the Server setting (an http or https URL, with a path or not). `defaultServer` is
  `http://127.0.0.1:7476` unless the build sets `VITE_DEFAULT_SERVER`: a test
  build points it at a throwaway `san_remote serve`, so a test browser never
  attaches to the real hub.
- `src/ui.tsx`: mounting a page in Chakra, and the status badge.
- `src/gen/`: generated by `protoc-gen-es` (a devDependency, the same version
  as `@bufbuild/protobuf`). Don't edit it.
- `public/icons/`: the icon, a browser window with a `>_` prompt in dark grey
  (`#3c4043`). `icon.svg` is the source. The PNGs (16, 32, 48, 128) were
  drawn from it on a canvas in headless Chrome, so redraw them when the SVG
  changes.

## The connectrpc-service-worker dependency

`@wargasipil/connectrpc-service-worker` comes from npm (published from the
submodule `typescripts/packages/connectrpc-service-worker`, which is its
source: change it there, publish a new version, then bump it here and run
`npm install`). To try an unpublished change of the package in the extension,
point `package.json` at the folder for a while
(`"file:../../../../typescripts/packages/connectrpc-service-worker"`, after
`git -C ../../../.. submodule update --init typescripts/packages/connectrpc-service-worker`
and `npm ci; npm run build` there).

Worker services need 0.2.0 or later (`createCallHandler`), so the
extension depends on `"^0.2.0"`.

`vite.config.ts` dedupes `@connectrpc/connect` and `@bufbuild/protobuf`, so
the bundle holds one copy of each, also when the package comes from that
folder with its own `node_modules`.

## Testing in a throwaway Chromium

Build into a scratch folder with another hub, never 7476 while San Remote is
in use there (a second browser on that hub gives "several browsers are
attached"):

```bash
VITE_DEFAULT_SERVER=http://127.0.0.1:17476 npx vite build --outDir <scratch>/dist-test
```

Add `VITE_TEST_SERVICES=1` for a build that serves `WorkerTestService`, and
a path to the server for a hub mounted under a prefix
(`VITE_DEFAULT_SERVER=http://127.0.0.1:7586/san_remote`, what the
worker-services end-to-end test uses; how to run it is in
[docs/worker-services.md](../docs/worker-services.md#testing-your-service)).

Load it in Playwright's Chromium with `launchPersistentContext` and
`--load-extension`. Allow User Scripts is off there too; turn it on from a
`chrome://extensions` page, as its toggle does:
`chrome.developerPrivate.updateExtensionConfiguration({ extensionId, userScriptsAccess: true })`.
