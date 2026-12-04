# san_remote_apps

San Remote Apps: the site services on the San Remote browser bridge, as a
CLI, an MCP server for Claude and a Connect API, plus a typed Go client.
Through your own browser it schedules Threads posts; uploads, lists,
deletes and downloads Vidara videos; posts to Facebook (your profile, a
Page or a group), schedules, and lists or deletes profile posts; and posts,
schedules, moves and deletes threads on X. It writes markdown articles into
Medium and LinkedIn drafts and schedules them, schedules TikTok videos
through TikTok Studio, uploads YouTube videos and Shorts through YouTube
Studio, schedules Instagram photos, carousels and Reels in Meta Business
Suite or shares them at once on instagram.com, makes and deletes Telegram
bots (through @BotFather) and groups and adds and removes group members in
Telegram Web, reads the places Google Maps lists around a point (name,
address, phone, website, social media links, plus code), reads a keyword's
related queries (Top and Rising) on Google Trends' new Explore, and asks
ChatGPT and Gemini in a Temporary chat, Grok on grok.com in a Private chat,
and Claude on claude.ai in an incognito chat. `san_remote_apps api` offers
these site services to other programs over Connect (gRPC), first the
tower's workflows.

Module `github.com/wargasipil/san_remote_apps`. It is built on the browser
bridge, the module `github.com/wargasipil/san_remote` in
[golang/packages/san_remote](../../packages/san_remote/README.md), a
submodule of the repository
[wargasipil/san_remote](https://github.com/wargasipil/san_remote) (the hub,
the extension, the tab and JavaScript commands, the page toolkit, the
command line as a package), which knows no site (the user, 2026-12-04:
"handling site like X, thread and other should not be there"). This app is
every site on top of it: the site services and their injected scripts
(`sites/`), their protos, the api and the `server` package the tower
embeds, the client SDK (`san_remote_apps.NewClient`), the CLI
(`cmd/san_remote_apps`, which has the bridge's commands too) and the
sites' MCP tools.

- [docs/readme.md](docs/readme.md): install, quickstart, CLI, MCP, API,
  Threads, Vidara, Facebook, X, Medium, LinkedIn, TikTok, YouTube,
  Instagram, Telegram, Shopee, Google Maps, Google Trends, ChatGPT, Gemini,
  Grok, Claude, configuration, troubleshooting, development.
- [docs/external_repo/san_remote.md](../../../docs/external_repo/san_remote.md)
  in the parent repository: the design and the reasons behind it.

## Use it from Go

```
require github.com/wargasipil/san_remote_apps v0.0.0

replace (
	github.com/wargasipil/san_remote_apps => ../../apps/san_remote_apps
	github.com/wargasipil/san_remote => ../../packages/san_remote
	github.com/wargasipil/san_remote/cli => ../../packages/san_remote/cli
	github.com/wargasipil/san_hls => ../../packages/san_hls
)
```

(Every module this one requires from the repository needs its `replace`
too: Go does not take them from a dependency.)

```go
import (
	"errors"

	"github.com/wargasipil/san_remote_apps"
	threadsv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/threads/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

sr := san_remote_apps.NewClient("", san_remote_apps.WithBrowser("Chrome")) // "": DefaultURL, the api on 7478

_, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{
	Markdown: "Hello from Go",
	At:       timestamppb.New(at),
})
switch {
case errors.Is(err, san_remote_apps.ErrNotSignedIn):
	// sign in to Threads in that Chrome
case errors.Is(err, san_remote_apps.ErrRefused):
	log.Printf("refused: %s", san_remote_apps.Reason(err))
case err != nil:
	return err
}
```

- **Every site has an accessor**: `Threads()`, `X()`, `Facebook()`,
  `Vidara()`, `Medium()`, `LinkedIn()`, `TikTok()`, `YouTube()`,
  `Instagram()`, `Telegram()`, `Shopee()`, `GoogleMaps()`, `Trends()`,
  `ChatGPT()`, `Gemini()`, `Grok()`, `Claude()`, plus the bridge's
  `Remote()` (the api passes RemoteService through to serve). Each has one
  method per RPC; a server-streaming RPC
  (`Vidara().DownloadVideoProgress`, `Vidara().UploadVideoProgress`) returns
  a `*ServerStream`.
- **It is the bridge's client** (`san_remote.Client`, embedded): the
  browser filled in every request, `WithTimeout`, errors as `*Error`
  matching `ErrInvalid`, `ErrRefused`, `ErrNotThere`, `ErrRateLimited`,
  `ErrUnavailable`, `ErrAborted`, `ErrTimeout`, `ErrUnimplemented`. Those
  and the options are here too, so one import is enough.
- **The sites' finer refusals** (each also `ErrRefused`): `ErrNotSignedIn`,
  and Shopee's `ErrCooldown`, `ErrSlotsFull`, `ErrNotLive`.

**Embedding the services**, as the tower does: `server.NewHub` (the
bridge's hub) on `server.HubAddr`, and `server.API(hubURL, log)` (the site
services) on `server.APIAddr`; `LANAPI` for the local network.
