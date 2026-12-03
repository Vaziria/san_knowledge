# san_remote (package)

San Remote as a reusable Go module, `github.com/wargasipil/san_remote`: the
service that drives your own Chrome or Edge, signed in as you, through the
San Remote extension, and a typed client SDK to call it from other Go code
(the user, 2026-11-29: "the responsibility San remote in packages is provide
reusable service and SDK client that can use in other golang code").

```
your Go code ──sdk (Connect)──▶ site services (api, :7478) ──▶ hub (serve, :7476) ◀── extension ──▶ tab
your Go code ──worker service (Connect)──────────────────────▶ hub (serve, :7476) ◀── extension's service worker
a web page on loopback ──RemoteService over chrome.runtime ports──────────────────────▶ extension ──▶ tab
```

- **The hub** (`hub/`, served on 127.0.0.1:7476): the extension attaches to
  it and runs the JavaScript and tab commands it sends. It also carries
  calls to **worker services**, Connect services the extension's service
  worker serves ([docs/worker-services.md](docs/worker-services.md)).
- **The site services** (`sites/<site>/`, each with its injected `.js`, on
  `page/` and `attach/`; `api/` serves them over Connect on
  127.0.0.1:7478): Threads, X, Facebook, Vidara, Medium, LinkedIn, TikTok,
  YouTube, Instagram, Telegram, Shopee, Google Maps, Google Trends, ChatGPT,
  Gemini, Grok and Claude, plus RemoteService (browsers, tabs, exec,
  screenshot).
- **`server/`**: both of them inside another program, as the tower's
  Browser Remote Server runs them.
- **The client SDK** (this folder's `san_remote` package): `NewClient`, one
  accessor per service.
- **`protos/` and `gen/`**: the Connect API; `buf generate` here writes the
  Go code into `gen/` and the extension's TypeScript into
  `extension/src/gen/`. ExtensionService (`protos/san/remote/extension/v1`)
  is TypeScript only: `buf.gen.yaml` keeps it out of the Go plugins.
- **`extension/`**: the Chrome/Edge extension (TypeScript, Vite). Its own
  empty `go.mod` keeps Go tooling out of its `node_modules`.
- **`hubtest/`, `pagetest/`**: fake browsers and pages for tests
  (`hubtest.AttachWorker`: a fake browser serving worker services).
- **`docs/`**: [worker-services.md](docs/worker-services.md), the guide to
  worker services.
- **`hls/`**: an HLS playlist parser (master streams, media segments,
  duration), standard library only: the one Vidara's download here and
  the san_vidara package both use.

The CLI and the MCP server (`san_remote serve`, `api`, `threads post`, ...)
are the app [golang/apps/san_remote](../../apps/san_remote/README.md), built
on this package; how to install the extension and use each site is in its
[docs/readme.md](../../apps/san_remote/docs/readme.md).

## Use it from Go

A module in this repo points at the package with a `replace`:

```
require github.com/wargasipil/san_remote v0.0.0

replace github.com/wargasipil/san_remote => ../../packages/san_remote
```

### The client SDK

Something must serve the site services: `san_remote serve` plus
`san_remote api`, or a tower with its Browser Remote Server on (both at
127.0.0.1:7478).

```go
import (
	"errors"

	"github.com/wargasipil/san_remote"
	threadsv1 "github.com/wargasipil/san_remote/gen/san/remote/threads/v1"
	mediumv1 "github.com/wargasipil/san_remote/gen/san/remote/medium/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

sr := san_remote.NewClient("http://127.0.0.1:7478", san_remote.WithBrowser("Chrome"))

res, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{
	Markdown: "Hello from Go",
	At:       timestamppb.New(at),
})
switch {
case errors.Is(err, san_remote.ErrNotSignedIn):
	// sign in to Threads in that Chrome
case errors.Is(err, san_remote.ErrRefused):
	log.Printf("refused: %s", san_remote.Reason(err))
case err != nil:
	return err
}

scheduled, err := sr.Medium().ListScheduled(ctx, &mediumv1.ListScheduledRequest{})
```

- **Every service has an accessor**: `Remote()`, `Threads()`, `X()`,
  `Facebook()`, `Vidara()`, `Medium()`, `LinkedIn()`, `TikTok()`,
  `YouTube()`, `Instagram()`, `Telegram()`, `Shopee()`, `GoogleMaps()`,
  `Trends()`, `ChatGPT()`, `Gemini()`, `Grok()`, `Claude()`. Each has one
  method per RPC, which takes the request message and returns the response
  message (a nil request is an empty one). A server-streaming RPC
  (`Vidara().DownloadVideoProgress`: progress events, then done) returns a
  `*san_remote.ServerStream`: `for st.Receive() { st.Msg() }`, then
  `st.Err()` (mapped like a call's error) and `st.Close()`.
- **Upload with progress**: `Vidara().UploadVideoProgress` is `UploadVideo`
  as a server stream: progress events (`percent` 0 to 100 rising, below
  100: the file into the page 0-5, the page's bar 5-95 with its own `speed`
  and `left` text, Export and My videos the rest; at most about four a
  second), then one `done` with the video. The unary `UploadVideo` is
  unchanged.
- **`browser` is filled for you**: every request goes to `WithBrowser`'s
  browser (an id or a name, as `san_remote browsers` lists them), unless
  the request names one itself. Without it, san_remote takes the only
  browser attached.
- **Timeouts**: `WithTimeout(d)` bounds every call. The default is none,
  since a post or an answer can take minutes; the context still ends a call.
- **Errors** are `*san_remote.Error` (Code, Reason, Kind, Detail, Connect),
  and `errors.Is` matches the kind:

  | Error | Connect code | When |
  |---|---|---|
  | `ErrInvalid` | InvalidArgument | the site would refuse the request (checked before anything is pressed) |
  | `ErrRefused` | FailedPrecondition | refused for now: not signed in, another language, several browsers and none picked, Shopee's cooldown or full slots; `Reason(err)` says which |
  | `ErrNotSignedIn`, `ErrCooldown`, `ErrSlotsFull`, `ErrNotLive` | FailedPrecondition | finer kinds of `ErrRefused` (it matches too) |
  | `ErrNotThere` | NotFound | the post, chat, product or browser is not there |
  | `ErrRateLimited` | ResourceExhausted | Google Trends limits the browser: wait |
  | `ErrUnavailable` | Unavailable | serve not running, no browser attached, the browser went away |
  | `ErrAborted` | Aborted | the page's script failed in the browser |
  | `ErrTimeout` | DeadlineExceeded | the browser or the call's timeout ran out |
  | `ErrUnimplemented` | Unimplemented | that api lacks the service (an older san_remote) |

  `connect.CodeOf(err)` and `errors.As(err, &*connect.Error)` still work.
- **Anything not wrapped**: `sr.Threads().Raw()` is the generated Connect
  client, with the browser interceptor on it. `WithHTTPClient` and
  `WithConnectOptions` (your own interceptors, `connect.WithGRPC()`) set up
  every client.

### Embedding the service

What the tower does (`golang/apps/san_tower/internal/browserremote`): run the
hub and the site services in your own process, at the addresses the
extension, the CLI and a San Remote connection expect.

```go
import "github.com/wargasipil/san_remote/server"

h := server.NewHub(log)
defer h.Close()
hubURL := "http://" + server.HubAddr
// No WriteTimeout: the extension's Attach stream stays open, and a post
// takes a minute or two.
go (&http.Server{Addr: server.HubAddr, Handler: h.Handler(), ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
go (&http.Server{Addr: server.APIAddr, Handler: server.API(hubURL, log), ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()

for _, b := range h.Browsers() {
	fmt.Println(b.GetName(), b.GetId())
}
```

`Handler` and `API` take calls from this computer only; `LANHandler` and
`LANAPI` take them from the local network too (anyone there can then run
code in the browsers and post as you). A program that runs one site's steps
itself, as the CLI does, can use a site package directly (a
`sites/threads.Service` on a hub's RemoteService client; see the app's
`cmd/san_remote/threads.go`).

An app with its own `http.ServeMux` can serve the hub next to its routes,
under a prefix; the extension's Server setting and Go clients then add the
prefix (`http://127.0.0.1:8080/san_remote`):

```go
appMux.Handle("/san_remote/", http.StripPrefix("/san_remote", h.Handler()))
```

`Guard` (loopback Host, only the extension attaches, no web page Origin)
covers that subtree only. A full server with it is in
[docs/worker-services.md](docs/worker-services.md#mount-san-remote-on-your-own-server).

### Worker services

A worker service is a Connect service the extension's service worker
serves; Go calls it at the hub with a generated connect-go client, and the
hub carries the call down the browser's Attach stream. The browser and tab
go along from the context as Connect headers (`San-Remote-Browser`,
`San-Remote-Tab`):

```go
client := thingv1connect.NewThingServiceClient(san_remote.HTTPClient(http.DefaultClient), san_remote.DefaultHubURL)
// or: client := san_remote.Worker("", thingv1connect.NewThingServiceClient)
ctx = san_remote.WithTarget(ctx, san_remote.Target{Browser: "Chrome", Tab: 123})
res, err := client.Exec(ctx, connect.NewRequest(&thingv1.ExecRequest{...}))
```

The worker announces its services when it attaches (`san_remote browsers`
lists them); the hub answers `unimplemented` at once for any other. Unary
and server-streaming methods; cancelling and deadlines reach the worker.
How to add one (proto, `buf generate`, the TypeScript, Reload), the errors,
limits, security and tests:
**[docs/worker-services.md](docs/worker-services.md)**.

## From a web page, through the extension

The extension's service worker serves RemoteService itself too (`ListTabs`,
`OpenTab`, `Navigate`, `CloseTab`, `FocusTab`, `Screenshot`, `Exec`, and
`ListBrowsers` listing only that browser), over `chrome.runtime` ports with
`@wargasipil/connectrpc-service-worker`, to any page served on this
computer's loopback: http or https on `localhost`, `127.0.0.1` or `[::1]`,
any port. No `serve` is needed for that. The commands run the same code as
the hub's, and both kinds show in the extension's debug panel. A page calls
it with `createServiceWorkerTransport({ extensionId:
'kmlmiiljeiakjbilabmpdiegmoagkmkg' })` and a RemoteService client; see
[extension/README.md](extension/README.md#calling-from-a-website). Any page
served on this machine's loopback can then run code in the signed-in
browser.

## Development

```bash
go vet ./... && go test ./...      # the service and the SDK (the extension is its own module, so not walked)
go generate                         # after an RPC is added: rewrites sites_gen.go (internal/gensdk)
buf generate                        # after a proto change: Go in gen/, TS in extension/src/gen/
cd extension && npm ci && npm run build   # the extension, into extension/dist (Load unpacked there)
```

A new worker service needs its proto (in neither of `buf.gen.yaml`'s
exclude lists, so both Go and TypeScript are generated), its TypeScript in
`extension/src/background/` registered in `services.ts`, and a rebuild and
Reload of the extension: [docs/worker-services.md](docs/worker-services.md#add-a-worker-service-step-by-step).

A new site also needs: its `sites/<site>` package, its proto (and its
package in `buf.gen.yaml`'s `exclude_types`), its service in `api/` and in
`server/server.go`'s newAPI (`TestAPIHasEverySite`), `go generate`, and the
app's CLI command, MCP tools and docs.
