# Worker services

A **worker service** is a Connect service that the San Remote extension
serves from its service worker, and that Go code calls through the hub as
if it were any Connect server:

```go
client := thingv1connect.NewThingServiceClient(san_remote.HTTPClient(http.DefaultClient), "http://127.0.0.1:7476")
ctx = san_remote.WithTarget(ctx, san_remote.Target{Browser: "Chrome", Tab: 123})
res, err := client.Exec(ctx, connect.NewRequest(&thingv1.ExecRequest{Exec: "window.ddasd()"}))
```

The method runs inside the browser's extension, with every `chrome.*` API
the extension has (tabs, scripting, user scripts, storage, downloads), and
it knows which browser and tab the Go caller meant. San asked for it on
2026-12-03 ("we need ability to call that service worker by san remote as
connect rpc to"; "and what browser and tab we remote identity is passed in
connect rpc context"); the [decisions](#decisions) are at the end.

- [When to use a worker service](#when-to-use-a-worker-service)
- [How a call travels](#how-a-call-travels)
- [Add a worker service, step by step](#add-a-worker-service-step-by-step)
- [Call it from Go](#call-it-from-go)
- [Mount San Remote on your own server](#mount-san-remote-on-your-own-server)
- [The target: browser and tab](#the-target-browser-and-tab)
- [Errors](#errors)
- [Limits](#limits)
- [Security](#security)
- [Testing your service](#testing-your-service)
- [Troubleshooting](#troubleshooting)
- [Reference: the wire](#reference-the-wire)
- [Decisions](#decisions)

## When to use a worker service

San Remote already has two ways to make the browser do things:

| | Site services (San Remote Apps' `sites/<site>/`) | RemoteService (`Exec`, `OpenTab`, ...) | Worker services |
|---|---|---|---|
| Where the logic runs | Go, in `san_remote_apps api` (7478) | the extension, one fixed command each | the extension, your own TypeScript |
| What it reaches | a page, through `Exec` of injected JavaScript | tabs and JavaScript in a page | every `chrome.*` API of the extension, plus pages |
| Typed API | yes (proto per site) | yes (fixed) | yes (your proto) |
| Called at | the api, `san_remote_apps.NewClient` | the hub (`san_remote.NewClient`) or the api | the hub, `san_remote.Worker` |
| Adding one needs | Go + injected JS, rebuild the CLI or tower | nothing (fixed set) | TypeScript + proto, rebuild and Reload the extension |

Use a **site service** for a website flow (post, schedule, read) driven by
JavaScript in the page: it stays in Go, in San Remote Apps
(`golang/apps/san_remote_apps` in the san_knowledge repo), built on this
package's `page`, where the tower and the CLI test it. Use a **worker service** when the work belongs in the extension:
something only the extension's APIs can do (`chrome.downloads`,
`chrome.cookies`, `chrome.debugger`, `chrome.tabs` events, `chrome.storage`),
state that lives in the service worker, a stream of browser events, or a
helper that many site services could share. Exec stays the quick way for a
one-off script.

## How a call travels

```
Go code (connect-go client, Target in ctx)
   │  POST http://127.0.0.1:7476[/prefix]/<pkg.Service>/<Method>
   │  San-Remote-Browser: Chrome   San-Remote-Tab: 123   Connect-Timeout-Ms: ...
   ▼
hub (hub/worker.go: the mux's fallback route, behind Guard)
   │  picks the browser, checks it announced <pkg.Service>
   │  AttachResponse{command_id, rpc_call{path, headers, body}}
   ▼  ── down the browser's Attach stream (BrowserService.Attach, server stream) ──
extension service worker (extension/src/background/tunnel.ts)
   │  createCallHandler(...).handle(...)  same routes, gate and interceptors as the ports
   │  readTarget puts the headers in targetKey; your method runs
   ▼  ── BrowserService.Reply, one unary call per piece, each awaited ──
hub: rpc_reply{seq 1: head} {seq 2..n: data ≤ 1 MiB} {end | error}
   ▼
Go code: the Connect response (unary, or a server stream as it comes)
```

1. **Go → hub.** The Go client calls the hub's own URL. There is no
   `/worker` prefix: every path the hub does not serve itself (its
   `BrowserService` and `RemoteService` always win) is a worker service.
2. **Hub.** `hub/worker.go` reads the `San-Remote-Tab` header (a bad one
   fails here), reads the body (at most 4 MiB), picks the browser from
   `San-Remote-Browser` exactly as RemoteService picks one (and waits up to
   45 s for a browser when none is attached), and checks that browser
   announced the service. If not, it answers `unimplemented` at once; the
   browser never hears of the call.
3. **Hub → extension.** The call goes down the browser's Attach stream as
   an `rpc_call` carrying the path, the headers and the body.
4. **Extension.** `tunnel.ts` runs it through
   `createCallHandler` from `@wargasipil/connectrpc-service-worker`, the same
   handler code that serves the extension's ports: the same request gate,
   the `readTarget` interceptor, Connect's own deadline handling. The caller
   is marked as the hub (`external: true`, origin = the hub server's
   origin).
5. **Extension → hub.** The response goes back as `rpc_reply` pieces with
   `BrowserService.Reply`: a head (status and headers), the body in pieces
   of at most 1 MiB, then an end (or an error). The extension sends one,
   waits for the hub to take it, then sends the next, numbered from 1.
6. **Hub → Go.** The hub writes the pieces as the HTTP response. A stream
   goes out as it comes; a unary response is held until it is complete.

Unary and server-streaming methods work, the same as over the extension's
ports. A browser can't hold a client stream open to the hub, so
client-streaming and bidirectional methods are not supported.

The ports: the hub is `san_remote serve` on **7476** (or the tower's
Browser Remote Server, or the san_avtub crawler, on the same port). San
Remote Apps' api on **7478** does not carry worker services: the call must
reach the process that holds the browsers' Attach streams.

## Add a worker service, step by step

The example adds `TabToolsService` with a unary method and a stream. The
test-only `WorkerTestService`
(`protos/san/remote/workertest/v1/workertest.proto`,
`extension/src/background/testing.ts`) is a complete small one to copy from.

### 1. Write the proto

`protos/san/remote/tabtools/v1/tabtools.proto` in this package:

```proto
syntax = "proto3";

package san.remote.tabtools.v1;

// TabToolsService runs in the San Remote extension's service worker; Go
// calls it through the hub (docs/worker-services.md).
service TabToolsService {
  // Title is the title of the call's tab (San-Remote-Tab).
  rpc Title(TitleRequest) returns (TitleResponse);
  // WatchUrl streams the tab's URL each time it changes, until cancelled.
  rpc WatchUrl(WatchUrlRequest) returns (stream WatchUrlResponse);
}

message TitleRequest {}

message TitleResponse {
  string title = 1;
}

message WatchUrlRequest {}

message WatchUrlResponse {
  string url = 1;
}
```

Requests need no `browser` or `tab_id` field: the browser and the tab come
from the call's [target](#the-target-browser-and-tab). Only unary and
server-streaming methods work.

### 2. Generate Go and TypeScript

A worker service needs both: the Go client for the caller, the TypeScript
service definition for the extension. `buf.gen.yaml` already does that for
any new package, so **add nothing to it**:

- the Go plugins (`protoc-gen-go`, `protoc-gen-connect-go`) exclude only
  `san.remote.extension.v1`;
- `protoc-gen-es` excludes nothing (the site services' protos are not in
  this package: they are San Remote Apps', Go only).

Leave the new package out of the Go plugins' list.

```bash
cd golang/packages/san_remote/extension
npm run gen        # buf generate in golang/packages/san_remote, with protoc-gen-es from node_modules/.bin
```

This writes `gen/san/remote/tabtools/v1/` (Go: messages and the
`tabtoolsv1connect` client) and `extension/src/gen/san/remote/tabtools/v1/`
(TypeScript). `buf generate` rewrites every generated file, so afterwards
`git checkout --` the gen folders of the other packages that show as
changed only by line endings. `go generate` in this package (the client
SDK's RemoteService wrapper) leaves worker services out by itself: a
package generated for the extension too is not wrapped in `Client`.

### 3. Implement it in the extension

`extension/src/background/tabtools.ts`:

```ts
import type { ServiceImpl } from '@connectrpc/connect';
import { TabToolsService } from '../gen/san/remote/tabtools/v1/tabtools_pb';
import { requireTab } from './target';

export const tabTools: ServiceImpl<typeof TabToolsService> = {
  async title(_req, ctx) {
    const tab = await chrome.tabs.get(requireTab(ctx)); // invalid_argument without a tab
    return { title: tab.title ?? '' };
  },
  async *watchUrl(_req, ctx) {
    const tabId = requireTab(ctx);
    // Each change, until the Go caller cancels (ctx.signal aborts).
    const changes: string[] = [];
    let wake: (() => void) | undefined;
    const onUpdated = (id: number, info: chrome.tabs.TabChangeInfo) => {
      if (id === tabId && info.url) {
        changes.push(info.url);
        wake?.();
      }
    };
    chrome.tabs.onUpdated.addListener(onUpdated);
    try {
      while (!ctx.signal.aborted) {
        const url = changes.shift();
        if (url !== undefined) {
          yield { url };
          continue;
        }
        await new Promise<void>((resolve) => {
          wake = resolve;
          ctx.signal.addEventListener('abort', () => resolve(), { once: true });
        });
      }
    } finally {
      chrome.tabs.onUpdated.removeListener(onUpdated);
    }
  },
};
```

Register it in `workerServices` in `extension/src/background/services.ts`:

```ts
function workerServices(router: ConnectRouter): void {
  router.service(TabToolsService, tabTools);
  if (testServices) router.service(WorkerTestService, workerTest);
}
```

Every service registered there is announced to the hub when the worker
attaches. In a method, `ctx.values.get(targetKey)` is the call's target,
`ctx.values.get(callerKey)` its caller (the hub, a website or the
extension's own page), and `ctx.signal` aborts when the Go caller cancels,
its deadline passes, or the link to the hub drops. Throw a `ConnectError`
with a code to fail; the Go caller gets that code and message.

### 4. Build and reload the extension

```bash
cd golang/packages/san_remote/extension
npm run build      # tsc + vite into dist/
```

Then press **Reload** on San Remote in `chrome://extensions` (the worker
announces its services only when it attaches). Reloading drops the hub link
for a moment, so not while a long upload runs through San Remote.

### 5. Check the browser announces it

```bash
san_remote browsers
ID        NAME    ATTACHED             EXTENSION  WORKER SERVICES
4a76...   Chrome  2026-12-03 16:02:11  0.1.0      san.remote.tabtools.v1.TabToolsService
```

`-` means none: an extension built before worker services, or one not
reloaded since the build. (`--server` picks another hub, such as
`http://127.0.0.1:8080/san_remote`.)

### 6. Call it from Go

```go
tools := san_remote.Worker("", tabtoolsv1connect.NewTabToolsServiceClient)
ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Tab: 123})
res, err := tools.Title(ctx, connect.NewRequest(&tabtoolsv1.TitleRequest{}))
```

## Call it from Go

The generated client of a worker service is an ordinary connect-go client.
Two things make it a San Remote one: the URL is the hub's, and the HTTP
client adds the target headers from the context.

**The plain shape** (San's example):

```go
client := tabtoolsv1connect.NewTabToolsServiceClient(san_remote.HTTPClient(http.DefaultClient), "http://127.0.0.1:7476")
ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Browser: "Chrome", Tab: 123})
res, err := client.Title(ctx, connect.NewRequest(&tabtoolsv1.TitleRequest{}))
```

**`san_remote.Worker`**, the same with defaults: any generated constructor,
`HTTPClient(http.DefaultClient)`, and `DefaultHubURL` when the URL is empty.

```go
tools := san_remote.Worker("", tabtoolsv1connect.NewTabToolsServiceClient)                              // http://127.0.0.1:7476
tools = san_remote.Worker("http://127.0.0.1:8080/san_remote", tabtoolsv1connect.NewTabToolsServiceClient) // mounted under a prefix
tools = san_remote.Worker("", tabtoolsv1connect.NewTabToolsServiceClient, connect.WithProtoJSON())      // client options pass through
```

| API | What it does |
|---|---|
| `san_remote.Target{Browser, Tab}` | The browser (id or name; empty: the only one attached) and tab (0: none). |
| `san_remote.WithTarget(ctx, t)` | A context carrying the target. |
| `san_remote.TargetFrom(ctx)` | The target in ctx; the zero `Target` when none. |
| `san_remote.HTTPClient(hc)` | Wraps any `connect.HTTPClient` (nil: `http.DefaultClient`) to send the context's target as `San-Remote-Browser` / `San-Remote-Tab`. A header the request already has is kept. |
| `san_remote.Worker(hubURL, newClient, opts...)` | `newClient(HTTPClient(http.DefaultClient), hubURL or DefaultHubURL, opts...)`. |
| `san_remote.DefaultHubURL` | `http://127.0.0.1:7476`. |
| `san_remote.BrowserHeader`, `san_remote.TabHeader` | The header names, for setting them per request with `req.Header().Set(...)`. |

- **Which URL.** The hub: `san_remote serve`, the tower's Browser Remote
  Server and the san_avtub crawler all serve it on 7476. San Remote Apps'
  api on 7478 (`san_remote_apps.DefaultURL`) serves the site services
  only; worker-service calls there fail.
- **Deadlines and cancelling.** Use the context as usual. A deadline goes to
  the worker as `Connect-Timeout-Ms`, where the method's `ctx.signal` aborts
  when it passes; cancelling the context makes the hub send an `rpc_cancel`,
  which aborts it too. The hub also stops waiting at the deadline plus 5 s.
- **Errors** are the generated client's `*connect.Error`: use
  `connect.CodeOf(err)` and the table [below](#errors).
- **Streams** are `*connect.ServerStreamForClient`: `Receive`, `Msg`, `Err`,
  and `Close` when you leave early (which cancels the method).
- **Protocol.** Connect only, binary or JSON (`connect.WithProtoJSON()`).
  `connect.WithGRPC()` and `WithGRPCWeb()` are refused. Don't turn on
  request compression (`WithSendGzip`): the worker has no gzip.

## Mount San Remote on your own server

An app that already has an `http.ServeMux` can serve San Remote next to its
own routes, under a prefix (San picked "a", the prefix mount, for "if i
have already mux server that contain other app how can i register it"):

```go
package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/wargasipil/san_remote/server"
)

func main() {
	hub := server.NewHub(nil)

	app := http.NewServeMux()
	app.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("my app")) })
	// San Remote under /san_remote: the extension attaches, and Go code calls
	// worker services and RemoteService, at http://127.0.0.1:8080/san_remote.
	app.Handle("/san_remote/", http.StripPrefix("/san_remote", hub.Handler()))

	srv := &http.Server{
		Addr:    "127.0.0.1:8080",
		Handler: app,
		// No WriteTimeout: a browser's Attach stream stays open as long as
		// the browser runs, and a worker stream as long as it streams.
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		hub.Close() // ends the Attach streams, which Shutdown would wait on
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
```

- **Guard covers the prefix only.** `hub.Handler()` is behind `hub.Guard`:
  a loopback `Host` (against DNS rebinding), `BrowserService` only from the
  San Remote extension's origin, and no web page `Origin` anywhere else.
  `http.StripPrefix` hands it the path without the prefix, so those checks
  work as at the root. The app's other routes are not touched by it.
  `hub.LANHandler()` is the same for a server on the local network.
- **The extension's Server setting.** Open the San Remote popup, set
  **Server** to `http://127.0.0.1:8080/san_remote` and press **Save and
  reconnect**. A URL with a path is accepted; trailing slashes are dropped.
  `san_remote browsers --server http://127.0.0.1:8080/san_remote` then lists
  the browser.
- **Go clients** use the same URL: `san_remote.Worker("http://127.0.0.1:8080/san_remote", ...)`,
  and RemoteService at it too (`hub.NewClient(url)`).
- **One browser attaches to one server.** The extension has one Server
  setting. Pointing it at your app moves the browser away from
  `san_remote serve`, the tower and the crawler on 7476 until you set it
  back. A second browser (or a second profile with the extension) can
  attach to the other server.
- The tower and the san_avtub crawler keep serving the hub at the root of
  their own port; nothing changes for them.

## The target: browser and tab

The browser and tab a call is for travel as two Connect request headers.
Go fills them from the context through `san_remote.HTTPClient`; any
Connect client can also set them itself.

| Header | Value | Who reads it |
|---|---|---|
| `San-Remote-Browser` | the attached browser's id or name, as `san_remote browsers` lists it (name: any case) | the hub, to pick the browser: optional with one browser attached; with several and none named the call fails `failed_precondition` naming them. The worker also sees it. |
| `San-Remote-Tab` | a positive tab id (`chrome.tabs` id) | the worker. The hub refuses anything else with `invalid_argument`. |

In the extension, the `readTarget` interceptor (`src/background/target.ts`)
puts them in `targetKey`, for every service method, through the hub and
over ports alike:

```ts
import { requireTab, targetKey } from './target';

const target = ctx.values.get(targetKey); // { browser?: string; tab?: number }
const tabId = requireTab(ctx);            // the tab, or invalid_argument
```

- `target.browser` is what the caller sent (`undefined` when it left the
  pick to the hub). It is always this browser.
- `target.tab` is `undefined` when no tab was sent. **The convention:** a
  method that needs a tab calls `requireTab(ctx)`, which fails
  `invalid_argument` ("needs a tab: send the San-Remote-Tab header"). It
  never falls back to the active tab: a background job must not act on
  whatever tab San happens to look at.
- A method that works on the whole browser ignores the tab.

## Errors

What a Go caller can get, besides the method's own errors (whatever code
your TypeScript throws arrives unchanged):

| Code | When | What to do |
|---|---|---|
| `unimplemented` "browser X does not serve S (it serves ...)" | The picked browser did not announce the service. Answered by the hub at once; the browser never sees the call. | Register the service in `services.ts`, `npm run build`, press Reload. Check `san_remote browsers`. |
| `unimplemented` "browser X announces no worker services" | The extension is older than worker services, was not reloaded since the build, or registers none. | Update and Reload the extension. |
| `unimplemented` "... is not served by this service worker" | The service is announced but has no such method (an older build of the proto). | Rebuild and Reload the extension with the new proto. |
| `unimplemented` "worker services speak the Connect protocol only" | The client uses gRPC or gRPC-Web. | Drop `connect.WithGRPC()` / `WithGRPCWeb()`. |
| `unavailable` "no browser is attached" | No browser attached within 45 s. | Is the extension's Server setting this hub? Is the browser running? |
| `unavailable` "browser X went away before it answered" | The browser detached mid-call: Chrome stopped the worker, the extension was reloaded, the browser closed. A stream gets it after the messages that came. | Retry: the worker attaches again within 30 s. |
| `failed_precondition` "several browsers are attached" | Two or more browsers and no `San-Remote-Browser`. | Set `Target.Browser`. |
| `not_found` "no attached browser is called ..." | The named browser is not attached. | Check the name with `san_remote browsers`. |
| `invalid_argument` "San-Remote-Tab must be a positive tab id" | A bad tab header. Refused by the hub. | Pass a `chrome.tabs` id. |
| `invalid_argument` "... needs a tab" | The method called `requireTab` and no tab was sent. | Set `Target.Tab`. |
| `permission_denied` | The worker's request gate refused the hub (ExtensionService), or your method did. | ExtensionService is for the extension's own pages only. |
| `resource_exhausted` | The request is over 4 MiB, or a unary response over 32 MiB. | Send less; stream big answers. |
| `deadline_exceeded` | The context's deadline passed. The worker's method was cancelled. | Give the call more time. |
| `canceled` | The context was cancelled. The worker's method was cancelled. | |
| `internal` "browser X broke the response" | The extension sent replies out of order or malformed (a bug). The call is cancelled in the browser. | Report it with the side panel's log. |

## Limits

- **Unary and server-streaming only.** Client-streaming and bidirectional
  methods can't be carried (the browser answers with unary Replies).
- **Request: 4 MiB** (`hub.MaxWorkerRequestBytes`), sent to the browser in
  one Attach message. Bigger requests fail `resource_exhausted` before the
  browser sees them.
- **Response pieces: 1 MiB** (`hub.MaxWorkerChunkBytes`); bigger bodies are
  split. A unary response is held by the hub until complete, at most
  32 MiB; a stream has no total limit.
- **Flow control.** The hub queues up to 8 pieces per call. When the Go
  caller reads slower than the worker writes, the extension's next Reply
  waits, so the method slows down instead of the hub filling memory.
- **One browser, one server.** A browser attaches to the one server its
  Server setting names.
- **Connect protocol only**, no compression.
- **Keep-alive.** The Attach stream's pings keep the worker running while
  it is attached; a long method needs nothing more. When Chrome stops the
  worker anyway, its calls fail `unavailable`.

## Security

- **Same rules as the rest of San Remote.** The hub answers only on a
  loopback `Host`, takes no call with a web page's `Origin`, and only the
  San Remote extension may attach. There is no token: any program on this
  computer can call the hub, and so can call every worker service. Treat a
  worker service like `Exec`: it acts in the signed-in browser.
- **ExtensionService is never reachable through the hub.** The worker never
  announces it (nor RemoteService or BrowserService, which the hub serves
  itself), the hub forwards only announced services, the worker's tunnel
  refuses a path it did not announce, and its request gate keeps
  ExtensionService to the extension's own pages: a hub call is an external
  caller with the hub server's origin.
- **Ports too.** Worker services are also callable over `chrome.runtime`
  ports by the extension's own pages and by loopback websites, as
  RemoteService is. A website that could do that can already run `Exec`.
- **Mounted under a prefix,** Guard covers only the prefix: the app's own
  routes keep their own rules.

## Testing your service

**Go side, no browser.** `hubtest.AttachWorker` attaches a fake browser to
a test hub that announces services and serves them with a Go
`http.Handler`, the way the worker does (numbered Replies, rpc_cancel
cancels the request context). Serve your service with a Go fake of it:

```go
func TestTitleThroughTheHub(t *testing.T) {
	_, url := hubtest.Start(t)
	mux := http.NewServeMux()
	mux.Handle(tabtoolsv1connect.NewTabToolsServiceHandler(fakeTabTools{})) // your Go fake
	hubtest.AttachWorker(t, url, "b1", "Chrome", []string{tabtoolsv1connect.TabToolsServiceName}, mux)

	tools := san_remote.Worker(url, tabtoolsv1connect.NewTabToolsServiceClient)
	ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Tab: 7})
	res, err := tools.Title(ctx, connect.NewRequest(&tabtoolsv1.TitleRequest{}))
	...
}
```

`hubtest.NewWorkerTest()` is the test service in Go; `Worker.OnCall` lets a
test send odd replies by hand. `hub/worker_test.go` has the hub's own tests
(order, cancel, deadline, detach, slow reader, prefix mount).

**TypeScript side, no hub.** A service method is plain Connect code: run it
with `createRouterTransport` and set the target the way `readTarget` would,
with an interceptor (`req.contextValues.set(targetKey, { tab: 7 })`), or
send the headers.

**End to end.** `e2e/worker_test.go` in this package runs the real
extension in Playwright's Chromium against a throwaway server that has an
app route and San Remote under `/san_remote`, and calls `WorkerTestService`
from Go: unary, a 3 MiB body, a stream, cancel, deadline, `requireTab`,
unannounced services, the Guard, and stopping the worker mid-stream. It
needs a test build, which serves `WorkerTestService` and points at the
test's own port, never at 7476:

```bash
cd golang/packages/san_remote/extension
npm install                     # playwright-core is a devDependency
VITE_DEFAULT_SERVER=http://127.0.0.1:7586/san_remote VITE_TEST_SERVICES=1 \
  npx vite build --outDir "$TMPDIR/sr-ext-test" --emptyOutDir
cd ..
SAN_REMOTE_WORKER_E2E=1 SAN_REMOTE_E2E_EXTENSION="$TMPDIR/sr-ext-test" \
  go test -count=1 -run TestWorkerServices -v -timeout 5m ./e2e
```

`VITE_TEST_SERVICES=1` is the only way the test service gets in: in a
production build (`npm run build`) `vite.config.ts` defines the flag as `""`
and the bundle holds no trace of it (grep `dist/` for `x-echo`).
`SAN_REMOTE_E2E_CHROMIUM` points Playwright at another `chrome.exe` when
its own Chromium (for playwright-core 1.62.1) is not installed
(`npx playwright-core install chromium`).

## Troubleshooting

- **`unimplemented` right after adding a service.** The browser announces
  only at attach: press Reload in `chrome://extensions`, then check
  `san_remote browsers`. Is the build in `dist/` the one Chrome loaded
  (Load unpacked points at it)?
- **`san_remote browsers` shows `-`.** The extension predates worker
  services or was not reloaded after the build.
- **`unavailable` after a while.** Chrome stopped the worker or the browser
  went to sleep; the `reattach` alarm brings it back within 30 s. The side
  panel shows the link's state.
- **`failed_precondition`, several browsers.** Another browser (or a test
  Chromium) is attached to the same hub. Name yours with `Target.Browser`.
- **Calls hang until the deadline.** The worker method never returns: give
  it `ctx.signal` and check it in loops. Every worker call shows in the
  extension's debug side panel as `worker`, with its target and outcome.
- **Mounted under a prefix and nothing attaches.** The Server setting must
  include the prefix, and the mux pattern needs the trailing slash
  (`"/san_remote/"`), with `http.StripPrefix("/san_remote", ...)` without
  one.
- **A 403 "san_remote does not take calls from web pages".** The call came
  with an `Origin` header (a browser page). Worker services are for Go and
  other programs; pages on loopback use the extension's ports instead.

## Reference: the wire

All in `protos/san/remote/v1/remote.proto` (BrowserService). Old hubs and
extensions ignore the new fields, so the binary protocol stays compatible
both ways: an old extension announces nothing, and the hub then never sends
it an `rpc_call`.

| Message | Field | |
|---|---|---|
| `AttachRequest` | `repeated string services = 5` | Full names of the worker services the extension serves. |
| `Browser` | `repeated string services = 6` | The same, in `ListBrowsers`. |
| `AttachResponse.rpc_call = 10` | `RpcCall{path, headers, body}` | A call; `command_id` is its id. |
| `AttachResponse.rpc_cancel = 11` | `RpcCancel{reason}` | Stop the call with this `command_id`. |
| `ReplyRequest.rpc_reply = 10` | `RpcReply{seq, oneof part}` | One piece of the response, `seq` from 1. |
| `RpcReply.head` | `RpcHead{status, headers}` | First (unless an error comes first). |
| `RpcReply.data` | `bytes` | Up to 1 MiB of the body. |
| `RpcReply.end` | `RpcEnd{trailers}` | Last. |
| `RpcReply.error` | `RpcError{code, message}` | Last: the call failed outside Connect's own error handling. |

The rules the hub keeps:

- It forwards a request's headers except hop-by-hop ones, `Host`,
  `Content-Length`, `Cookie`, `Authorization`, `Accept-Encoding` and
  `Content-Encoding`; and the response's head headers likewise.
- Pieces must come in order (`seq` 1, 2, ...); a Reply waits while 8 are
  queued. A piece out of order, data before the head, a second head or a
  piece over 1 MiB fails that Reply with `invalid_argument`, ends the call
  with `internal` and sends `rpc_cancel`.
- A Reply for a call that is over (finished, cancelled, timed out) fails
  `not_found`; the extension then stops the method.
- When the browser detaches mid-stream, the hub ends the stream with a
  Connect end-of-stream message carrying `unavailable`, if the body so far
  ends between two messages; otherwise it breaks the connection.
- On the extension's side, `@wargasipil/connectrpc-service-worker`'s
  `createCallHandler` runs the call (see that package's README); its
  `serveServiceWorker` runs the ports' calls through the same code.

## Decisions

San's choices, 2026-12-03, in his words:

- The feature: "we need ability to call that service worker by san remote
  as connect rpc to", "and what browser and tab we remote identity is
  passed in connect rpc context", and "ok, and create propher
  documentation". His example of the Go side:

  ```go
  client := blablav1connect.NewBlaBlaThatExistInServiceWorkerServiceClient(http.DefaultClient, "http://san_remote_uri")
  req := connect.NewRequest(&blablav1.ExecRequest{ exec: "window.ddasd()" })
  res, err := client.Exec(ctxWithBrowserIdentity, req)
  ```

- Mounting: "if i have already mux server that contain other app how can i
  register it" — he picked "a": San Remote under a prefix on the app's mux,
  `appMux.Handle("/san_remote/", http.StripPrefix("/san_remote", h.Handler()))`,
  Guard covering only that subtree.
- Approved with "ok", each as proposed:
  1. The prefix mount above; the tower and the crawler keep the root.
  2. Registration: the worker announces its services when it attaches
     (`AttachRequest.services`); the hub forwards only those, answers
     `unimplemented` at once otherwise (and tells an old extension to
     reload), and its own BrowserService and RemoteService always win. The
     forwarding is a fallback route on the hub's own mux, so the base URL is
     the hub's.
  3. Identity in Connect metadata: `San-Remote-Browser` and
     `San-Remote-Tab`; in Go `san_remote.WithTarget` / `TargetFrom` (the
     name `WithBrowser` was taken by the client option), the
     `san_remote.HTTPClient` wrapper and `san_remote.Worker`; in the
     extension `targetKey`.
  4. No tab given: `targetKey.tab` is undefined, and a method that needs one
     fails `invalid_argument` (`requireTab`).
  5. Unary and server streaming; cancellation and deadlines reach the
     worker, and a worker that stops ends the Go call with `unavailable`.
  6. `@wargasipil/connectrpc-service-worker` 0.2.0 gets the
     transport-neutral `createCallHandler`, shared with the ports.
  7. RemoteService's seven commands stay on the existing command path.
  8. ExtensionService is never reachable through the hub.
  9. The tunnel rides Attach and Reply (`rpc_call`, `rpc_cancel`,
     numbered `rpc_reply` pieces of at most 1 MiB).
