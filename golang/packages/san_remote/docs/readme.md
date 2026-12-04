# san_remote: the browser bridge

Runs JavaScript in your own browser, the one you use every day and are
signed in to. The San Remote extension ([extension/](../extension)) sits in
Chrome or Edge and attaches to `san_remote serve` on this computer. The CLI,
the MCP server and Go code send the server JavaScript to run in a tab, plus
tab commands, and the extension runs them and sends back the result. Go code
can also call Connect services the extension's service worker serves
(worker services).

```
san_remote exec / MCP / Go ──RemoteService──▶ san_remote serve ◀──BrowserService── extension ──▶ tab
                                               127.0.0.1:7476      (Connect RPC)      userScripts.execute
```

Unlike the chromedp tools, there is no separate Chrome, no debugging port
and no profile of its own: it is your real browser with your real sign-ins.

This is the bridge only: tabs, JavaScript, screenshots and worker services.
Posting to Threads, X, Facebook and the other sites is **San Remote Apps**
(`san_remote_apps`, in `golang/apps/san_remote_apps` of the san_knowledge
repository), built on this package and the same extension. Why it is built
this way is in the design doc, `docs/external_repo/san_remote.md` in that
repository.

Module `github.com/wargasipil/san_remote`, Go 1.26; the CLI is the module
`github.com/wargasipil/san_remote/cli` in `cli/`.

## Install

You need:
- Go 1.26
- Node 24 with npm
- Chrome or Edge 135 or newer
- buf, `protoc-gen-go`, `protoc-gen-connect-go` and `protoc-gen-es`, only to
  regenerate code from the proto

1. Build the CLI: `pwsh build.ps1` (or `bash build.sh`) in this package's
   folder. It vets and tests the package and `cli/`, and writes
   `bin/san_remote.exe` and `bin/san_remote`.
2. Build the extension: in `extension/`, run `npm install`, then
   `npm run build`. It writes `dist/`.
3. Load it:
   1. Open `chrome://extensions` (Edge: `edge://extensions`).
   2. Turn on **Developer mode**.
   3. Choose **Load unpacked** and pick `extension/dist`.
4. On the San Remote card, open **Details** and turn on **Allow User
   Scripts**. Without it the extension attaches but cannot run JavaScript,
   and its popup says so.

## Quickstart

```powershell
bin\san_remote.exe serve            # leave it running in its own terminal
```

The extension attaches within 30s, or at once when you open its popup. The
popup shows **Connected**. Then:

```powershell
bin\san_remote.exe browsers                       # Chrome, attached
bin\san_remote.exe tabs                           # its tabs
bin\san_remote.exe exec 'return document.title'   # the active tab's title
```

To see it end to end, `$env:SAN_REMOTE_E2E=1; go test ./e2e -run Google -v`
searches Google for "cute cat" in your browser (see Development).

## CLI

```powershell
bin\san_remote.exe serve                          # the server; 127.0.0.1:7476
bin\san_remote.exe serve --idle 15m               # and stop after 15 minutes with no command
bin\san_remote.exe browsers                       # attached browsers, with the worker services each serves
bin\san_remote.exe tabs                           # id, window, active, title, url
bin\san_remote.exe exec 'return document.title'   # in the active tab
bin\san_remote.exe exec --tab 123 --world main --timeout 10s 'return window.ytInitialData?.responseContext'
Get-Content script.js | bin\san_remote.exe exec -
bin\san_remote.exe exec --file script.js
bin\san_remote.exe open https://example.com       # new tab, waits for the load
bin\san_remote.exe open --focus https://example.com   # and brings the window to the front
bin\san_remote.exe open --background https://example.com
bin\san_remote.exe open --new-window https://example.com   # a window of its own, the size of the current one
bin\san_remote.exe navigate --tab 123 https://example.com
bin\san_remote.exe close --tab 123
bin\san_remote.exe focus --tab 123                # make it the active tab, window to the front
bin\san_remote.exe screenshot --tab 123 -o shot.png
bin\san_remote.exe mcp                            # MCP on stdio, for Claude
```

**exec.** The code is the body of an async function, so `return` gives the
result and `await` works. The result is printed as JSON. DOM nodes don't
survive JSON, so return their text or attributes.
- An exception comes back as an error with its stack.
- A syntax error comes back as the `SyntaxError`.
- Without `--tab` the code runs in the active tab of the window you used
  last.

`--world`:
- `isolated` (default): the extension's own world. It sees the page's DOM
  but not its JavaScript globals, and the page cannot see it.
- `main`: the page's own world, with its globals (`window.ytInitialData`,
  the app's state). The page can see what you do there.

Both work on pages with a strict CSP or Trusted Types: the browser injects
the code, not `eval`.

**open, navigate.** These wait until the tab has finished loading.
JavaScript that navigates away loses its result, so navigate with
`navigate`, then `exec`.

A new tab becomes the active tab of its window, but the window stays behind
whatever you are working in. `--focus` brings it to the front, for when you
want to watch. Windows can refuse and only flash its taskbar button.

**A page that is not shown stalls.** Chrome throttles a hidden page hard:
- Animation frames stop, so menus that wait for one never open.
- After about 5 minutes hidden, timers fire at most once a minute.

Reading a page works in a background tab. Anything that clicks through a
site's interface needs its tab in front, which `focus` restores.

**close** always needs `--tab`: it never defaults to the active tab.

`san_remote_apps` (San Remote Apps) has all of these commands too, next to
its sites'.

## MCP

`san_remote mcp` serves the bridge to Claude over MCP (stdio). It is a
client of `serve` like the CLI, so start `serve` first. After rebuilding,
reconnect with `/mcp`. San Remote Apps' `san_remote_apps mcp` serves the
same tools plus its sites' (`threads_*`, `x_*`, ...); in the san_knowledge
repository `.mcp.json` registers that one as the `san_remote` server.

| Tool | Arguments |
|---|---|
| `remote_browsers` | |
| `remote_tabs` | browser |
| `remote_open` | url, background, focus, browser, timeout_ms |
| `remote_navigate` | url, tab_id, browser, timeout_ms |
| `remote_close` | tab_id, browser |
| `remote_focus` | tab_id, browser |
| `remote_screenshot` | tab_id, browser; returns the image |
| `remote_exec` | code, tab_id, world (`isolated`/`main`), browser, timeout_ms |

The server's instructions tell Claude it is your real browser, and to ask
you before it submits forms, posts, buys or deletes anything.

**More tools.** A program built on the bridge serves its own tools next to
these: `cli/commands`' `Options.MCPTools` gives the `mcp` command a
`cli/mcp.Tools` (the tools' definitions, made with `mcp.Tool`; their
instructions, added after the bridge's; and a `Call` that runs them). The
bridge's server lists them after its own and sends their calls to `Call`,
saying plainly when `serve` is not running.

## Go

The client SDK (`san_remote.NewClient`, `Remote()`, typed errors), embedding
the hub in your own program (`server`), and the command line as a package
(`cli/commands`, `cli/mcp`): [README.md](../README.md).

## Worker services

Go code can also call Connect services that the extension serves from its
own service worker, through `serve`: worker services. The call goes to the
hub (`http://127.0.0.1:7476`, not San Remote Apps' api on 7478) with a generated
connect-go client, and the browser and tab go along as Connect headers
from the context:

```go
client := thingv1connect.NewThingServiceClient(san_remote.HTTPClient(http.DefaultClient), san_remote.DefaultHubURL)
ctx = san_remote.WithTarget(ctx, san_remote.Target{Browser: "Chrome", Tab: 123})
res, err := client.Exec(ctx, connect.NewRequest(&thingv1.ExecRequest{...}))
```

`browsers` shows what each browser serves in its WORKER SERVICES column
(`-`: none, or an extension older than worker services: Reload it). How to
add one, the errors and the limits:
[worker-services.md](worker-services.md).

## Debug panel

The extension keeps a log of every command the server sends and the reply
it gives. Open it with **Open debug panel** in the popup, or from Chrome's
side panel menu (San Remote). It stays to the right of the page while you
browse.

Each entry shows:
- the kind (`exec`, `openTab`, `navigate`, `closeTab`, `listTabs`, or
  `worker` for a worker-service call, with its method, browser and tab)
- running, ok or error, and how long it took
- the time and a one-line summary: tab, world, url
- the code, or the command as JSON
- the result as JSON, or the error with its stack

New entries arrive live at the top. The header shows the server and the
time of its last ping, which arrives every 20s while connected. **Clear**
empties the log.

The log keeps the last 200 commands, with each code or result cut at 20,000
characters, in `chrome.storage.session`. That storage survives the service
worker stopping and is emptied when the browser closes. Pings are not
logged.

## Configuration

| Where | Setting | Default |
|---|---|---|
| `serve --listen` | address to listen on, loopback only | `127.0.0.1:7476` |
| `serve --extension-id` | extension ids allowed to attach (repeatable) | `kmlmiiljeiakjbilabmpdiegmoagkmkg` |
| `serve --log-level` | debug, info, warn, error | `info` |
| `serve --idle` | stop after this long with no command, such as `15m` (see below) | `0`, never |
| `--server`, `$SAN_REMOTE_SERVER` | where the CLI and MCP find `serve`; with the prefix when San Remote is mounted under one (`http://127.0.0.1:8080/san_remote`) | `http://127.0.0.1:7476` |
| `--browser`, `$SAN_REMOTE_BROWSER` | browser id or name, when several are attached | |
| `--timeout` (exec, open, navigate) | how long to wait for the browser | `30s` |
| extension popup: Server | where the extension finds `serve`: an http or https URL, which may have a path for a hub mounted under a prefix on another program's server (`http://127.0.0.1:8080/san_remote`) | `http://127.0.0.1:7476` |
| extension popup: Browser name | name shown in `browsers`, used by `--browser` | `Chrome` or `Edge` |

Changing the server or the name in the popup reconnects at once.

**`serve --idle`** (the user, 2026-11-02: "shutdown San remote if no use in
15 minute"). With `--idle 15m`, `serve` stops by itself once 15 minutes have
passed with no command, and the extension shows it disconnected until the
next `serve`.
- A command is a call to RemoteService (from the CLI, the MCP server, or
  the api of a program built on the bridge, such as San Remote Apps') or to
  a worker service. The extension's own calls (attaching, its pings, its
  replies) are not, since an attached browser makes them all the time.
- A command still running keeps it up, however long it takes, such as a
  site's post waiting on the site's own checks. The 15 minutes count from
  when the last command ended.
- It checks every tenth of the limit (at most every 30 seconds), so it stops
  at most that much late. The tower's San Remote server is not affected.

## Security

Anything that can send commands can act as you on every site you are signed
in to, so the server is kept to this computer:

- `serve` refuses a non-loopback `--listen` address.
- Requests must have a loopback `Host`, against DNS rebinding.
- The one way onto the network is a program that runs the hub itself,
  through the `server` package, and asks for it: `LANHandler`
  (`hub.GuardLAN`; San Remote Apps' `LANAPI` for its site services) also
  takes a private network's address or this machine's name as `Host`, never
  another name, with the same `Origin` rules. The tower
  does so when its Browser Remote Server is set to All networks (the user,
  2026-10-28); anyone on that network can then act as you.
- Only the San Remote extension may attach. Its id is fixed by the `key` in
  its `manifest.json` and checked against the `Origin` header. Other
  extensions and web pages can neither attach nor read the commands.
- The CLI and MCP side refuses any request with an `Origin`, so web pages
  cannot send commands.

There is no token, because a local process running as you could read the
browser's cookies anyway. Reaching the server from another machine would
need a token and TLS first.

## Troubleshooting

| What you see | What to do |
|---|---|
| `san_remote is not running at http://127.0.0.1:7476` | Start `san_remote serve`. |
| `no browser is attached` | A command waits up to 45 s for a browser to attach (one that comes back after the server restarted) before saying this. Open the extension's popup. It retries at once and shows why it can't connect: a wrong server URL, or `serve` not running. |
| popup: **Allow User Scripts is off** | Use its button to open the details page and turn the toggle on. |
| `several browsers are attached, pick one` | Add `--browser <name or id>`; `san_remote browsers` lists them. |
| `Frame with ID 0 is showing error page`, or cannot access a page | Chrome won't let extensions run code on its error pages, `chrome://` pages or the Web Store. Load a normal page first. |
| `the code did not finish in 30000ms` | Raise `--timeout`. The code may still be running in the page. |
| `the page did not finish loading` | The page kept loading past the timeout. Raise `--timeout`, or `exec` anyway: the tab is there. |
| it ran, but nothing showed up | The tab opened in a window behind your other apps. Use `open --focus`, or look at the debug panel. |
| Chrome's taskbar button flashes: `bringing the window back to the front` | A step that needs its page on screen (a site service's post, for one) asks for Chrome, and Windows won't hand it over while you use another window. Click Chrome: the step asks again every 5 s for up to 3 minutes (the user's choice, 2026-10-25: wait, never force the window over your work, where your typing would land in the page), and Windows lets it through on its own once you have been away a while. After that it stops with `waited 3m0s for the window to be shown`. |
| the extension still acts the old way after `npm run build` | Press reload on its card in `chrome://extensions`. |
| the CLI or MCP still acts the old way after `build.ps1` | A running `serve` or `mcp` keeps the old binary; restart it (`/mcp` for MCP). Windows won't overwrite a running exe, so move it to `bin/san_remote.exe~` first. |
| `aborted: No current window` | Chrome is running with no window open. Open a Chrome window. |

## Development

The package is the hub (`hub/`), the page toolkit (`page/`), the `server`
package, the client SDK, the protos and generated code, and the extension
(`extension/`); `cli/` is the command line, a module of its own that points
at the package with a `replace`.

```powershell
pwsh build.ps1                                  # vet, test (package + cli/), build both binaries
cd extension
npm run build                                   # typecheck + build dist/
npm run dev                                     # rebuild on change; reload the extension
npm run gen                                     # buf generate in this package: Go in gen/, TS in extension/src/gen/
```

A new RemoteService RPC also needs `go generate` here, which rewrites the
client SDK's wrapper (`remote_gen.go`).

After a proto change, run `npm run gen`, rebuild both sides, and reload the
extension. The extension talks binary protobuf, which skips fields it
doesn't know, so a newer server keeps working with an extension that has
not been reloaded yet.

**Tests.**
- `go test ./...` (here and in `cli/`) runs the hub, the page toolkit, the
  client SDK, the CLI and the MCP server against fake browsers
  (`hubtest`) that attach over Connect as the extension does.
- `e2e/` drives your real browser through a running `serve`. It is skipped
  unless `SAN_REMOTE_E2E=1`:
  ```powershell
  $env:SAN_REMOTE_E2E=1; go test ./e2e -run Google -v
  ```
  `TestGoogleSearch` opens google.com with the window brought to the front.
  It types "cute cat" into the search box key by key, submits it, checks the
  results page's query and titles, and leaves the tab open.
- `TestWorkerServices` (`SAN_REMOTE_WORKER_E2E=1`, not `SAN_REMOTE_E2E`)
  touches no account and not your browser: it starts its own server on
  127.0.0.1:7586 (an app route plus San Remote under `/san_remote`), loads a
  test build of the extension into Playwright's Chromium
  (`extension/e2e/browser.mjs`) and calls the test worker service from Go.
  The build and the command are in
  [worker-services.md](worker-services.md#testing-your-service).

**A throwaway browser.** To test the extension without your own browser,
start a headless Chrome on a temp profile with `--remote-debugging-pipe
--enable-unsafe-extension-debugging`. Then:
1. Load `dist/` with the CDP command `Extensions.loadUnpacked`.
2. On `chrome://extensions`, turn on user scripts with
   `chrome.developerPrivate.updateExtensionConfiguration({extensionId,
   userScriptsAccess: true})`.

Give it its own server (`serve --listen 127.0.0.1:7499`, with the
extension's default server changed to match in a copy of `dist/`).
Otherwise it attaches to your `serve` as a second browser.

## Limitations

- Clicks and key events made from JavaScript (`el.click()`,
  `dispatchEvent`) have `isTrusted: false`. Most sites accept them; some
  upload or anti-bot flows don't.
- Chrome's error pages, `chrome://` pages and the Web Store can't run code.
- Only the top frame of a tab runs code.
- The extension is loaded unpacked. The Web Store does not allow extensions
  that run remote code.
- It is local only.
- Only the San Remote extension attaches by default (`serve
  --extension-id` adds others); its own worker serves the worker services.
  Other extensions with a connectrpc service worker using the bridge is
  planned, not built.

## See also

- [README.md](../README.md): the package: the client SDK, embedding the
  hub, the command line as a package
- [extension/README.md](../extension/README.md): the extension's files
- [worker-services.md](worker-services.md): worker services, Connect
  services of the extension's worker called from Go, and mounting San Remote
  under a prefix on your own server
