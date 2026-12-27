vstream vidhide

# san_avtub crawler

`go run ./cmd/crawler` (in this folder) walks the old site's sitemap and, for each post
not done yet: downloads its video (Vidara through San Remote, Byse, VidHide, DoodStream
over HTTP), uploads it to Vidara, waits for Vidara's thumbnail and posts it on MovieMov.
State is in a san_btree index at `index_dir`. Settings: `crawler.yaml` (copy
`crawler.yaml.example`), or `CRAWLER_*` environment variables. `go run ./cmd/crawler
compact` compacts the index files (the X index's too).

## The pending check

Asked for by San (2026-12-27: "make it check every 3 minute by spawn own goroutine"). A
sitemap pass can take hours, so the leftovers are not left to the next pass: once San
Remote is ready, a goroutine checks every `pending_every` (3m, `CRAWLER_PENDING_EVERY`)
for the clips not posted on X yet and the videos on Vidara but not on MovieMov (thumbnail
not ready, or the post failed), and posts the ones it can. The pass only handles new
videos; one already in the index is left to this check.

Both post, so every post (X, the thumbnail check, MovieMov) and the index write after it
take one lock and read the video from the index first: a video is posted once, and no two
posts run at once. A failed X post is still tried once per pass (`max_attempts` counts
passes, not checks).

## The X step: an ASCII clip on X

Asked for by San (the user, 2026-12-03: "Can it, in san_avtub crawler, after download, crop
to 20 second, convert it to ASCII and post in X too"; his picks: "1c 2 random choose 3
before movie mov post and save state on DB too 4 I'll set later in config 5b 6a").

```
download --> X clip ------> Vidara upload --> X post -----------> thumbnail --> MovieMov post
             random 20 s,   deletes the       San Remote :7478,
             random style   download          X SchedulePost
```

1. **Clip, right after the download.** A random part of `x.clip_seconds` (20) is cut: the
   start is uniform in `[0, duration - 20]`, or the whole video when it is shorter. It is
   converted to ASCII by `golang/packages/san_ascii` in a style picked at random from
   `x.styles`, and written to `<x.clip_dir>/<id>.mp4` (H.264 + AAC, longer side
   `x.max_side` = 1280, CRF 23, 30 fps; a 20 s clip is about 3 to 10 MB, made in about
   5 s). It has to happen here: the Vidara upload deletes the download.
2. **Post on X, after the Vidara upload and before the MovieMov post**, through San
   Remote's X service in `remote_browser`, with `x.caption` filled in and the clip
   attached. San Remote's api only schedules posts and X wants a time at least 10 minutes
   ahead, so the post is scheduled `x.lead` (11 min) ahead, on the next whole minute: the
   nearest time X allows. No X account check is made first (5b).
3. **A failure never holds up MovieMov.** A failed clip or post is logged and recorded,
   and the MovieMov post goes on. A failed post keeps its clip; the pending check tries it
   again once per pass, up to `x.max_attempts` (3) tries in all.
4. **The clip is deleted** once X took the post. A clip whose post was given up after
   `max_attempts` stays in `clip_dir` (delete it, or raise `max_attempts` to try again).
   A video Vidara refuses for its size is skipped as before, and its clip and X state are
   dropped.

### Where the X state is

In its own index, `x.index_dir` (default `index_dir` + `-x`, e.g. `D:/tmp/avtub/data-x`),
keyed by the same resource ID: `san_avtub.XPost`.

| Field | What |
|---|---|
| `ClipPath` | the clip waiting to be posted; empty once posted (or when making it failed) |
| `ClipStart`, `ClipSeconds` | the part of the video taken |
| `Style` | the style's name |
| `ClipAt` | when the clip was made (Unix seconds) |
| `PostedAt` | when X took the post; 0 = not posted |
| `ScheduledAt`, `Shown` | when X publishes it, and the line X showed ("Will send on ..."). X's scheduler gives no post link or id back. |
| `Caption` | the text posted |
| `Attempts`, `LastTryAt`, `LastError` | post tries, the last one, and the last failure |

The main index's `Resource` type is unchanged on purpose: san_btree ties an index's files
to its value type, so a new field there would make the existing index refuse to open
(`ErrTypeMismatch`). A test pins this.

Videos posted on MovieMov before the X step was on get no clip: their downloads are gone.

### Turning it on

In `crawler.yaml`:

```yaml
x:
  enabled: true
  caption: "{title}\n\n{vidara}\n\n{tags}"
```

Or `CRAWLER_X_ENABLED=true` and `CRAWLER_X_CAPTION=...`. While `enabled` is false or
`caption` is empty, the step is off entirely: no clip, no X index, no X call. The browser
in `remote_browser` must be signed in to X.

| Key (`x:`) | Env (`CRAWLER_`) | Default | What |
|---|---|---|---|
| `enabled` | `X_ENABLED` | `false` | the switch |
| `caption` | `X_CAPTION` | `""` | the post's text; placeholders below |
| `clip_seconds` | `X_CLIP_SECONDS` | `20` | clip length, 1 to 140 (X's limit) |
| `styles` | `X_STYLES` | San's six (below) | one picked at random per video |
| `max_side` | `X_MAX_SIDE` | `1280` | the clip's longer side in px; 0 = the source's |
| `crf` | `X_CRF` | `23` | x264 quality |
| `preset` | `X_PRESET` | `medium` | x264 preset |
| `fps` | `X_FPS` | `30` | 0 = the source's |
| `lead` | `X_LEAD` | `11m` | how far ahead the post is scheduled (10m at least) |
| `max_attempts` | `X_MAX_ATTEMPTS` | `3` | post tries before it is given up |
| `index_dir` | `X_INDEX_DIR` | `index_dir` + `-x` | the X state's index |
| `clip_dir` | `X_CLIP_DIR` | `base_videos/x` | where clips wait |

Caption placeholders: `{title}` the title, `{tags}` the tags as hashtags (`#New_Film`),
`{vidara}` the Vidara link, `{style}` the style's name. X counts 280 at most (a link counts
23): over that, the last hashtags are dropped first, then the title is shortened.

Styles (San's picks): `green` (green, standard), `amber-blocks` (amber, blocks, 120 cols),
`mono-dots` (mono, dots, 200), `color-dense` (color, dense, 240), `green-binary` (green,
binary, 140), `color-blocks` (color, blocks, 90, bg 0.6). In YAML each is a mapping
`{name, color, charset, cols, bg}` or a line `name=green color=green charset=standard`;
`CRAWLER_X_STYLES` takes such lines separated by commas.

### Tests

`go test ./...` here: the clip window and style picks (seeded), the caption, the schedule
time, the clip handler with a fake converter and with real ffmpeg on a generated video
(skipped without ffmpeg), the post handler and the run order against a fake San Remote X
service and a fake old site on 127.0.0.1 (X before MovieMov, an X failure not blocking
MovieMov, the retry run, giving up, the step off), the pending check (a late thumbnail
posted without a new pass; the pass and the check together posting each video once, never
two posts at once: run it with `-race`), the config and `crawler.yaml.example`,
and the X index next to an index made with today's `Resource`.
