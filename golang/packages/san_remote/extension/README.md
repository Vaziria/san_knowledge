# San Remote extension

The browser half of san_remote. It attaches to `san_remote serve` on this
computer and runs the JavaScript and tab commands the server sends, in this
browser's tabs. Websites served on this computer's loopback can call the same
commands straight from the page, without the server. How to install and use it
is in [golang/apps/san_remote/docs/readme.md](../../../apps/san_remote/docs/readme.md).
It is part of the `golang/packages/san_remote` package (its `go.mod` here is
an empty module that keeps Go tooling out of `node_modules`).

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

The worker serves two Connect services over `chrome.runtime` ports, with
[@wargasipil/connectrpc-service-worker](../../../../typescripts/packages/connectrpc-service-worker/README.md)
(no HTTP: callers use `createServiceWorkerTransport()` instead of a URL).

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

The hub link itself is unchanged: the worker attaches to `san_remote serve`
with `BrowserService.Attach` and answers each command with `Reply`.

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
  - `services.ts` ExtensionService and RemoteService over ports.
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
- `src/settings.ts`: settings in `chrome.storage.local`. `defaultServer` is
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

Load it in Playwright's Chromium with `launchPersistentContext` and
`--load-extension`. Allow User Scripts is off there too; turn it on from a
`chrome://extensions` page, as its toggle does:
`chrome.developerPrivate.updateExtensionConfiguration({ extensionId, userScriptsAccess: true })`.
