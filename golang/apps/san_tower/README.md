# san_tower

The tower: one place to watch the whole project. `san_tower serve` runs, on
http://127.0.0.1:7477:
- TowerService (Connect RPC), which says the tower is up;
- WorkflowService: the workflows (graphs of steps, like n8n's but the
  user's own) in the tower's database (SQLite through GORM,
  `<data>/tower.db`), and the engine that runs them, by hand or from their
  triggers (see Workflows below);
- ConnectionService: the connections to other programs that workflow steps
  use, first San Remote (see Connections below);
- StorageService: the storages, named base folders that workflow steps use
  (see Storage below);
- ChatService: the tower's own chat, chats with workflows that have a Tower
  Chat step (see Chat below);
- KnowledgeService: the knowledge, each with a storage of its own, in
  folders (see Knowledge below);
- the San Message broker ([golang/packages/san_message](../../packages/san_message/README.md),
  a submodule of the repository wargasipil/san_message since 2026-12-08)
  with its MessageService, so apps publish and subscribe at the tower's
  address: embedded in the tower, or a separate `san_message server` at a
  URI, on this machine or another, whose calls the tower passes on (see
  Message broker below);
- the tower's UI ([typescripts/san_tower_frontend](../../../typescripts/san_tower_frontend),
  built into the binary). Home shows the tower's status; Chat, after it,
  the chats with workflows; Knowledge, after Chat, lists, creates, moves
  and deletes the knowledge and their folders; Message Broker shows the broker's status and manages its topics and subscribers;
  Workflow lists, creates, edits, runs, switches on and deletes the workflows;
  Connections manages the connections; Storage the storages; Browser Remote Server switches on
  the San Remote server inside the tower (see below); Settings holds the
  tower's settings
  (which broker: inside the tower with its data directory, or a separate
  server's URI).

What else the tower watches is still to be decided.

Workflows ready to import are in [examples/](examples/README.md) (the user,
2026-11-03: "Create example workflow in folder examples, in tower").

Module `github.com/wargasipil/san_tower`, Go 1.26. It uses san_message,
San Remote's generated clients (the bridge's and San Remote Apps'), and
san_knowledge's `graph` package (the
knowledge tool's store, sync and AI step), from this repository (`replace`
in go.mod).

```powershell
pwsh build.ps1                          # UI build + vet + test + bin/san_tower.exe, bin/san_tower, bin/san_tower-linux-arm64
bin\san_tower.exe serve                 # then open http://127.0.0.1:7477
bin\san_tower.exe serve --listen 0.0.0.0:7477 --lan   # on the network too (no login: see Network)
go run .\cmd\san_tower dev              # tower + the UI's Vite dev server; open Vite's address (http://localhost:5173)
go run .\cmd\san_tower dev --watch      # the same, and a Go change rebuilds and restarts the tower once no run is in progress
bin\san_tower.exe status                # asks the running tower (--server, $env:SAN_TOWER_SERVER)
bin\san_tower.exe update                # install the newest release and restart the tower into it (see Updating)
bin\san_tower.exe restart               # restart the running tower, once no run is in progress
# after editing a proto: Go and TS for TowerService, then TS for san_message's MessageService
buf generate; buf generate --template buf.gen.san_message.yaml
```

The broker's CLI works against the tower too:
`go run ../../packages/san_message/cmd/san_message --server http://127.0.0.1:7477 topic list`.

## Release

A release is made on this computer with the repo tool `bin/san` (the user,
2026-12-11; design in `tools/san/docs/readme.md`, "Release"):

```powershell
bin\san.exe release v1.10.0             # build GitHub's main in a clean checkout, package, check, tag here
bin\san.exe release v1.10.0 --publish   # push the tag, make the GitHub release, check it is the latest
```

It does what `.github/workflows/release.yml` did on a pushed tag (the user,
2026-10-25), which now starts by hand only: `build.ps1` with
`SAN_TOWER_VERSION` set to the tag (the binaries' `--version`; `build.sh`
takes it too, and a local build without it is stamped with the date), so the
UI is built and the tower vetted and tested, then the extension's build, then
the GitHub release of the tag, with:
- `san_tower-<tag>-windows-amd64.zip`: `san_tower.exe`, `start.bat`, the
  extension and `README.txt`, the setup for whoever gets it
  (`release/` holds both files);
- `san_tower-<tag>-linux-amd64.tar.gz`: the same with the Linux binary;
- `san_tower-<tag>-linux-arm64.tar.gz`: the same for 64-bit ARM Linux, the
  Raspberry Pi (2026-10-26);
- `san_remote_extension-<tag>.zip`: the extension alone.

The extension's manifest gets the tag's version (v1.2.3 is 1.2.3, its
`version_name` the whole tag). Since 2026-10-25 the workflow's jobs do not
start (the GitHub account is locked over billing): v1.7.0 and v1.8.0 were
built and uploaded by hand, and v1.9.0 has no files. `san_tower update`
installs GitHub's latest release, so a release without its files stops every
tower from updating; `san release --publish` checks that the latest has all
four.

## Updating

`san_tower update` (the user's ask, 2026-10-26: a command run by hand, not
a background updater; `internal/update`, `cmd/san_tower/update.go`) asks
GitHub for the latest release of Vaziria/san_knowledge (public: no token),
and when it is newer than this binary's version downloads its bundle for
this system and processor (`san_tower-<tag>-<os>-<arch>`, .zip on Windows,
else .tar.gz). It unpacks it beside the running binary, checks that the new
san_tower runs here and says it is that tag (`--version`), then puts the
files in place: README.txt, start.bat and the extension's folder (whole,
through a `.old`), then the binary last (Linux: renamed over it; Windows,
where a running file can be renamed but not overwritten: the old one to
`san_tower.exe.old`, which the new tower removes once the old one has
exited: it tries every half second for a minute after it starts, and the
next start removes it otherwise). A local build
(stamped with the date, not a version) is not updated without `--force`,
which also installs the same version again. `--check` only says whether a
newer release is out.

Then, when the tower at `--server` runs from the file just replaced
(GetStatus's `executable`), the update asks it to restart (TowerService's
Restart) and waits until it answers as the new version. A tower with runs
in progress refuses (`san_tower restart` once they end, or `--force`, which
cuts them short; they are marked interrupted). Restart answers, closes the
tower as a stop does, then starts it again from its executable: on Linux in
the same process (`syscall.Exec`), so a supervisor (the Pi's `run.sh` loop,
systemd) sees no exit; on Windows as a new process in the same console
(start.bat's window stays: it pauses after the first one ends). The new one
retries its address for 10 s (`SAN_TOWER_RESTARTED`), while the old one
lets go of it. `dev` cannot restart itself; `dev --watch` restarts the
tower when its source changes, once no run is in progress.

## Network

The tower has no login, so `serve` listens on loopback only. `--lan` (the
user's choice, 2026-10-26, for the Raspberry Pi opened from the PC) lets
`--listen` take any address (`0.0.0.0:7477`), and the log warns that anyone
on the network can use it. Behind it, `GuardLAN` still keeps out other
sites and DNS rebinding: Host must be loopback, an address of a private
network (10/8, 172.16/12, 192.168/16, fc00::/7, link-local, 100.64/10 as
VPNs give out) or this machine's name (`raspi`, `raspi.local`, `raspi.lan`),
and a browser call must come from the tower's own page (its Origin's host
is the Host) or a loopback one. The Browser Remote Server's addresses stay
on loopback unless its own Listen on setting says All networks (see Browser
Remote Server below). Listening on every address, the tower reaches itself (its
triggers' broker streams) at 127.0.0.1 (`selfURL`), never at `[::]`. An
OpenAI API step listens on its own Host and Port, 127.0.0.1 unless set
otherwise (see Workflows).

## Raspberry Pi

The user's Pi (`ssh raspi`, 192.168.1.5, 64-bit Debian, no sudo) runs the
linux-arm64 release in `~/san_tower`, open on the LAN at
http://192.168.1.5:7477 (2026-10-26). `deploy/raspi/run.sh` keeps it
running as san_radio's run.sh does: crontab `@reboot`, one copy (`flock`),
started again 10 s after it stops, `serve --listen 0.0.0.0:7477 --lan --data
data`, the log in `san_tower.log` (under 5 MB), and san_radio's unpacked
ffmpeg on the PATH for the video steps. Installed with:

```sh
curl -fsSL -o /tmp/st.tgz https://github.com/Vaziria/san_knowledge/releases/download/<tag>/san_tower-<tag>-linux-arm64.tar.gz
tar -xzf /tmp/st.tgz -C ~                         # ~/san_tower/...
cp run.sh ~/san_tower/; (crontab -l; echo "@reboot /home/pi/san_tower/run.sh") | crontab -
setsid -f ~/san_tower/run.sh                     # start it now
```

Then `~/san_tower/san_tower update` there brings it to each new release.
Steps that drive a browser need the San Remote extension in a browser on
the Pi, which has none: there it runs the other steps (Telegram, schedules,
HTTP, files, video).

## Workflows

A workflow is a graph of steps joined by links between typed sockets:
`event` links say which step runs next, `object` (a google.protobuf.Value)
and `text` (a StringValue) links carry data. The engine (`internal/engine`)
defines the kinds of step, each with a one-sentence description for the
editor's Add menu (a test checks every kind has one) and, for a step of one
site or service, a group, its sub-menu in its category (Social › Threads,
Messengers › Telegram); the UI asks for them
(ListStepKinds). The categories, in the Add menu's order, are Trigger,
Logic, Data, Storage (the user, 2026-10-27: Storage, File Path, Read File
and Glob, moved out of Data), Datetime, Action, Messengers (the user,
2026-10-27: Telegram's and WhatsApp's steps, their triggers too, each
messenger a sub-menu), Social, Shop (the user, 2026-11-03: Shopee), Maps (the user, 2026-11-06: Google Maps), Web (the user, 2026-11-08: MovieMov, a site made from web_movie), Finance (the user, 2026-10-27: Binance),
Knowledge (the user, 2026-10-28) and AI; the UI gives each a colour and an
icon (`catalog.ts`, `AddPalette.tsx`). A kind says whether it is a trigger
(StepKind's `trigger`), which the UI reads rather than the category, since
a messenger's trigger is in Messengers. All of them run: Manual, Topic Event, Schedule, Log Event, Tower Restart, Tower Chat, OpenAI API and
Telegram Message (triggers), Filter, Prefix Filter, Regex Filter, Pick Greater, Template, Format
Text, Storage, File Path, Read File, Glob, UUID, MD5 Hash, Stringify, Parse JSON, Get Value, Now, Datetime,
Datetime Operation, String to Datetime, Wait, HTTP Request, Bash, Publish to Topic, Download File, Cut Video, Crop Video, Video Thumbnail, Delete File, Delete Folder and Log,
and
the Tower Chat Send, San Remote, Telegram and WhatsApp steps (Social and Messengers, below).

- Manual (the user, 2026-10-27: "What if I need have workflow, but I just
  run it manually") is a trigger that only the editor's Run button (or
  RunWorkflow) starts: nothing else fires it, and the Active switch does
  not change that, so a workflow meant to be run by hand cannot start on
  its own. Payload is the data typed in Run (JSON, text, or nothing); the
  Run dialog picks a Manual step first, with no data.
- A run starts at a trigger step, which fires its event outputs (Topic
  Event: Event, and Payload is the event's data, JSON as it is, other text
  as a string). A step runs when an event link from a fired output reaches
  it, then fires its own. A data input takes the linked output's value: from
  a step that already ran, from a pure step (no event input, such as
  Template) run then, or the value typed in the step for an unlinked field
  input. The first step that fails ends the run; a run stops after 1000
  steps, against a loop. An empty field input shows its name greyed in its
  box, and with Socket.placeholder an example after it, as "Zoom: 15 (3 to
  21; 12 is a city)" (the user, 2026-11-06: "add watermark in node so it
  can be help"; the Google Maps Places step has them).
- Log Event (Trigger; `logevent.go`; the user's ask, 2026-10-25) starts a
  run for each line another workflow's run logs: a Log step's, with its
  Type, or any other step's (Download File's, Cut Video's...), as info. A
  run that fails is a failed line too, with its error, so "tell me when
  anything fails" needs no Log steps. Type is Any (the default), info,
  success, warning, failed or debug; Workflow is empty for every workflow,
  or one's name (case aside) or id. The lines are those the editor's Logs
  show. Message is the line, Type and Workflow its, and Log all of it
  (`message`, `type`, `workflow`, `workflow_id`, `run_id`, `step_id`,
  `step_kind`, `at`); a run by hand with text is an info line of it. A
  run's trigger reads "log, Backup run 12". Lines go out as each step is
  recorded (`Env.Logged`, from `execution.record`), so a long run's early
  lines start their runs before it ends. Against loops: a workflow never
  hears its own lines, and a run that Log Event started hands on none, so
  lines never start runs in a chain (two workflows listening to each other
  would otherwise run forever). It listens while its workflow is on and
  needs no broker; an unknown Type shows as its trigger's error.
- Tower Restart (Trigger; `towerrestart.go`; the user, 2026-10-26: a chat
  before and after a restart, to be aware) fires Before once the tower has
  agreed to restart (TowerService's Restart: `san_tower restart`, `san_tower
  update`, `dev --watch`), with no other run in progress; the tower waits
  for these runs to end, up to a minute, then stops (`engine.BeforeRestart`,
  from the server's Restart). It leaves `restarting.json` (its version and
  the time) in the data folder; the tower started next finds it on Start,
  removes it, and fires After. Version is the tower's (the old one for
  Before, the new one for After), Previous the one it restarted from, Down
  For how long it was away ("4s"). A stop that is no restart (Ctrl+C, a
  crash) fires neither. Its runs read "tower, before restart" and "tower,
  after restart"; by hand, text "before" fires Before, else After. It has
  no trigger state: it needs nothing to listen to. The workflow "Tower
  Restart Notice" uses it to send the user a Telegram chat (Developer Bot)
  before and after.
- A loop (Glob's Each, 2026-10-25) fires one event output once per item:
  each time, the steps it links to run to the end of their branch before
  the next item, reading the item from the step's outputs (Item). Pure
  steps that read it (also through other pure steps) are worked out again
  for each item; the others keep their once-per-run value. A step in the
  branch that fails ends the run as anywhere else: the looping step's
  Failed is for its own failure. The editor shows each looped step's last
  run.
- Every step with a Done output (HTTP Request, Publish to Topic, the San
  Remote and Telegram steps) also has In Progress, Failed and Error (the
  user, 2026-10-25, for easy wiring). In Progress fires as the step starts:
  the steps it links to run, to the end of their branch, before the step
  does. When the step fails and Failed is linked, Failed fires instead of
  Done, with Error (text) the error, and the run goes on (it ends Succeeded
  unless a later step fails); the step is still recorded with its error.
  With Failed not linked, the run fails as before. Fail Run (the user,
  2026-10-27) at the end of a Failed branch that cleans up ends the run as
  failed after all: with its Message, or when that is empty with the error
  of the last step whose Failed fired ("Fail Run: X Post Download: …").
- Expressions are CEL (`cel.dev/cel-go`, pure Go): Filter's If is a
  condition over `payload` (`payload.total > 1000000`), Template's Text puts
  `{{ expression }}` values in text. Numbers from JSON are doubles and
  compare with integers.
- Format Text puts its Text input (e.g. a Telegram Message's Text) into
  Format, where `{{ text }}` stands for it: `pesan "{{text}}"`. The
  `{{ }}` are CEL too, over the variable text (`{{ text.size() }}`,
  `{{ text.startsWith("/") ? "command" : "chat" }}`); Template's are over
  payload.
- Prefix Filter and Regex Filter test a text input (e.g. a Telegram
  Message's Text) and go on by Match or Else, as Filter does. Prefix Filter:
  the text starts with Prefix, as typed (case and a trailing space count:
  "/say "). Regex Filter: the text matches Pattern, a Go regular expression
  (RE2: `^/(start|help)\b`; `(?i)` ignores case), found anywhere unless
  anchored. An empty Prefix or Pattern, or a Pattern that does not compile,
  fails the step.
- Pick Greater (Logic, pure; `pick.go`; the user's ask, 2026-10-25) gives
  the greater of its A and B field inputs as Value, as it came: two numbers
  as numbers (3 and 10 give 10, not "3"), or two times, the later one (a
  Datetime in any zone, a Date, a time alone for today). An empty one gives
  the other, so a Last Scheduled Post that found nothing leaves Now; a tie
  gives A. Anything else, such as a number and a date, fails the step.
- Knowledge Base, Knowledge Search and Knowledge Explain (Knowledge;
  `engine/knowledge.go`; the user, 2026-10-28) look in a knowledge of the
  Knowledge page (Knowledge below) with the knowledge tool's own search and
  explain. All three are pure. Knowledge Base's Knowledge setting picks one
  (its value the knowledge's id, carried by name in an export, as a
  storage is); its output is a socket of a type of its own, `knowledge`
  (the id), which only the other two take. With Sync Yes it reads the
  knowledge's files again first, so a file added since is found. Knowledge
  Search gives the nodes that hold every word of Query, best first, up to
  Limit (10); Knowledge Explain the nodes that match any word of Question
  (English and Indonesian common words aside), up to Limit (5), each with
  its domains and the nodes Depth (1, at most 3) links away. Both have AI
  Format (the user's ask): Yes makes Text a context block for an AI's
  prompt (headed with the knowledge's name, each node with its kind, key,
  file:line to cite, domains, keywords, and its summary, or the start of
  its text while it has none; Explain's is the knowledge tool's own
  explain block), No a list for a person (title, file:line, summary;
  Explain's with domains and "See also"). Explain's starts at Yes, Search's
  at No. Results (Search) and Matches (Explain) are the same nodes as an
  object list, and Count how many matched. They read the graph as last
  synced: the knowledge's page, its Sync, or Knowledge Base's Sync.
- Knowledge Query (Knowledge; `engine/knowledge.go`; the user, 2026-10-29:
  "Don't make read only, it's full access allowed") runs Query, raw Cypher,
  on the linked knowledge's graph (goraphdb's Cypher, as the knowledge
  tool's `query` command), writes included: MATCH … RETURN, CREATE, MERGE,
  MATCH … SET and MATCH … DELETE. Since it can write, it is not pure but
  runs when an event reaches it (Event, then Done or Failed), each time.
  Text is the table it returns, a row per line between tabs, as `query`
  prints it (a node `key [node_type] "title"`, a link `from -rel-> to`),
  then "N rows"; Rows is the same as an object list, one object per row by
  column, a node as its properties plus `id` and `labels`, a link as its
  properties plus `id`, `from`, `rel` and `to` (node keys); Count is the
  number of rows. It gives up after 30 s. A node's label is its title made
  Cypher-safe ("Internet Marketing" → `InternetMarketing`; no backtick
  quoting), so a query matches by property: `MATCH (s)-[r:section_of]->(d
  {key: 'docs/x.md'}) RETURN s, r, d`. Writes go straight to the graph,
  with goraphdb's own rules: SET on a title leaves the old label, and docs
  and sections still follow their files on the next sync (a summary set by
  hand is kept until the text changes).
- Knowledge Sync and Knowledge Summarize (Knowledge; `engine/knowledgeai.go`;
  the user, 2026-10-29: "2 new node, 1 sync, and 2. Summaries with ai (and
  can chose what node ai handle it)") are the Knowledge page's Sync and
  summaries as steps, so a workflow keeps a knowledge up to date (Schedule
  nightly → Knowledge Sync → Knowledge Summarize → an AI step, Text to
  Telegram). Both run when an event reaches them and take the Knowledge of
  a Knowledge Base step. Knowledge Sync reads the files again (no AI): Text
  is what changed in a line ("Guide: 2 docs added, 1 section updated. 4
  nodes need a summary."), Report the knowledge tool's sync report as data,
  Needs Summary the number of nodes waiting for one. Knowledge Summarize
  writes the summaries, keywords and domains of the docs that need them
  (`graph.RunAI`), with the AI you choose: for each doc, in name order,
  Each fires with Prompt and Doc (its path); you link Each to any AI step
  (Claude Ask (CLI), ChatGPT Ask, Gemini Ask, …) with Prompt as its prompt,
  and its answer back into Summarize's Answer. Prompt holds the rules of
  Claude's own summaries, the JSON to answer with (in a ```json code block),
  what is needed (the doc's summary, a domain, which section keys), the
  existing domains to reuse, and the doc's text, cut at 40,000 bytes (then
  with each section's own text). The answer is read like Remote Shell's
  (its code block, else the whole answer; a chat site's markdown escapes
  repaired) and checked: a summary when one is needed, a domain when the
  doc has none, every given section key and no other. One that fails is
  asked again once, with what is wrong put before the prompt; if that one
  is still not right, what is usable in it is kept and the rest stays
  pending, and a doc with no usable answer stays pending, for the next run.
  With Each linked nowhere, Claude Code writes them itself (claude -p,
  `SummarizePrompt`, Model, 3 docs at once), as the page's button does.
  Limit is how many docs a run does (empty: all), the rest left for the
  next. Text says what was done ("Guide: 2 docs, 4 summaries, new domain
  Basics; 1 failed (still pending)"), Report is `AIReport` as data,
  Summarized the number of nodes. When every doc failed, the step fails.

  Answer is a link back into the loop: the engine's kinds can name inputs
  (`kind.back`) that come from a step in their own loop. Those are not read
  before the step runs; `call.back` reads one after each item, and before
  each item the value of its step is dropped, so an item whose AI step did
  not run gives no answer rather than the one before.
- The brain steps (Knowledge; `engine/brain.go`; the research repo's
  docs/brain.md: a brain is a self-improving memory next to a knowledge's
  graph, in `knowledge_data/brains/`, used through `san_knowledge/graph`).
  Each takes the Knowledge of a Knowledge Base step and a Brain (root when
  empty).
  - Brain Learn has the brain learn the docs that are new or changed since
    it last did (`graph.Brains.Learn`): two `claude -p` calls per doc (your
    login), Model proposes claims with their quotes and Verify Model checks
    each; Limit caps the docs a run does.
  - Brain Sleep tidies it after a snapshot (decay, merge, retire, stale; no
    AI). With AI Yes, `Brains.Dream` follows (Model, up to two calls):
    claims that are contested or won in some runs and lost in others get
    `applies_when` contexts where their evidence or runs show them, 8 a
    sleep, and once a week a grammar proposal may be written to
    `brains/proposals/` for the gate, never applied.
  - Brain Recall (pure, no AI) gives an AI step's prompt what the brain
    recalls for Task: claims, best first, and the docs and sections to cite
    (`Recall.Markdown`).
  - Brain Run records Task and Answer as a run (`Brains.Answered`): what it
    used are the claims behind the recalled facts the answer cites by
    file:line. Its outcome comes from Success (yes or no, with Score,
    Detail and Check: a task's own check), else from the citation check
    (Outcome Citation Check: Verify Model reads each cited section and
    judges the line that cites it; a pass when every citation holds,
    nothing when it cites none), else later (Outcome Later). Run is the
    run's key, Passed whether it passed.
  - Brain Outcome gives a waiting run its outcome later, once: the user's
    reaction, a post's reach.
  - Brain Tool (a tool, like Knowledge Tool) gives an AI step `recall
    [task]` and `check [answer]`: check runs the citation check on the
    answer and records the run of the last recall's task.

  Claude Ask (CLI)'s Project MCP (the user, 2026-11-01: "let primordial bot
  can access folder project setting mcp", "not only just defined tool in
  workflow"): with Yes, Claude also gets the servers of Directory's own
  `.mcp.json`, in the same `--mcp-config` as the tower's tools, and
  `--allowedTools` allows `mcp__<server>` for each. `--strict-mcp-config`
  stays with Tools None and Read Only, so the user's other MCP servers (the
  browser, Blender, claude.ai connectors) stay out. Without Directory, or
  without a `.mcp.json` there, the step fails and says so.

  `data/add-brain-workflow.ps1` made workflow 29, `nightly brain`, switched
  off: at 03:00 Knowledge Sync → Brain Learn (Limit 20) → Brain Sleep with
  AI, on Research Marketing's root brain.
- Storage (Storage), UUID and MD5 Hash (Data; the user's ask, 2026-10-25) are pure
  steps: they run when a step takes one of their outputs, once per run.
  Storage gives the storage its Storage setting picks (Storage below): Path
  as set on the Storage page, and Absolute Path, where it is (e.g. for
  Vidara Download's Save To, which san_remote reads from its own folder). A
  storage that is gone fails the step. UUID makes a random version 4 UUID
  (crypto/rand), so every step that takes it in a run gets the same one and
  the next run a new one. MD5 Hash gives the MD5 of its Text field input,
  as 32 lowercase hexadecimal digits.
- File Path (Storage, pure) is a file's path from its File Name (a field
  input, e.g. a UUID through Format Text: `{{ text }}.mp4`): Path and
  Absolute Path, with / as storages have. With a Storage picked, the name
  is inside it (`tmp/videos` + `test.mp4`: `tmp/videos/test.mp4` and
  `<data>/tmp/videos/test.mp4`), and a name that leaves it (`../`, an
  absolute path) fails the step. With none ("No storage: the data
  folder"), a relative name is in the tower's data folder and an absolute
  one is itself. It only makes the path: it creates and checks nothing.
- Read File (Storage, pure; `filepath.go`; the user's ask, 2026-10-25) gives
  the text of the file at Path as Text. Path is placed as File Path places
  a name (Storage setting, else the data folder, or absolute). UTF-8 text
  up to 10 MB: a byte order mark is dropped and Windows line ends become
  `\n`. A file that is not there, a folder, a bigger file or a binary one
  fails the step. Linked from Glob's Item, it reads each file in turn.
- The JSON Lines and CSV steps (Storage; `datafiles.go`; the user,
  2026-11-06: "is we have jsonl file append node ?", "yes, perline per
  item", "add node to read too", "add node append csv and read csv too")
  keep records in a file, such as Google Maps Places' Places, and read them
  back. Path is placed as File Path places a name.
  - **Append JSONL** writes Record (an Object input) as JSON, one value a
    line: a list adds a line per item, anything else one line. JSON, a
    typed field, is used when nothing is linked to Record (no step parses
    JSON text into an object). A missing file and its folders are made, a
    file without its last line end gets one first, and a call's lines are
    written at once under a lock per file, so runs appending together do
    not mix. File and Lines come out.
  - **Read JSONL** gives Records, the file's values (blank lines skipped,
    and a line that is not JSON skipped and named in the log), Count, and
    Each once per record with Item it, then Done, as Glob loops.
  - **Append CSV** writes rows, a list's items one row each: an object by
    the file's header row, a new file's header from Columns or else the
    first record's keys, sorted (a key the header lacks is left out and
    logged; a list or object cell is JSON, a missing one empty), and an
    item that is a list as its values. Separator Comma, Semicolon (Excel
    with Windows set to Indonesian) or Tab. File, Rows and Columns come
    out.
  - **Read CSV** gives Records (Header First Row: an object of text cells a
    row, by the first row's names, an empty one "column N" and a repeated
    one "_2"; None: a list a row), Columns, Count, and Each with Item.
    Separator Auto takes whichever of comma, semicolon and tab the first
    line has most of. Both read steps take files up to 50 MB, with or
    without a byte order mark.
- Glob (Storage; `glob.go`; the user's ask, 2026-10-25) finds the files
  matching Pattern, a field input placed as File Path places a name (in
  the picked storage, the data folder, or absolute): `articles/*/*.md`;
  `*`, `?` and `[ab]` match within one name and `**` any number of folders
  (`videos/**/*.mp4`). Files only, sorted, absolute with /. A pattern
  without them is that one file when it is there; a folder before the first
  pattern that is not there fails the step. It is a loop: Each fires once
  per file with Item its path, then Done fires once. Files (a list), First
  and Count are set before the loop.
- Download File (Action; `download.go`; the user's ask, 2026-10-25) GETs
  URL (http or https) into Save To, placed the same way: a file, or a
  folder (one that is there, a path ending in /, or empty for the storage or
  the data folder itself), where the file takes the server's name
  (Content-Disposition) or the URL's last part. Folders are made, a file
  there is replaced, and it is written to a `.part` file beside it first,
  so a failed download leaves nothing. A 4xx or 5xx fails the step. File
  is where it went; it waits a minute at most for the answer to start, and
  as long as the file takes.
- Cut Video (Action; `video.go`; the user's ask, 2026-10-25) cuts the part
  of the video File from Start to End, in seconds (`12.5`, or `12,5`),
  with this computer's ffmpeg (on PATH; `winget install Gyan.FFmpeg`). An
  empty Start is 0, an empty End the video's end. File is taken as it is
  when absolute (a Download File's File links in), else placed as File
  Path places a name. The part is encoded again (`ffmpeg -ss Start -i File
  -t End-Start`), so it starts and ends at those seconds, not at the
  nearest keyframes, with the codecs ffmpeg picks for the extension (H.264
  and AAC for .mp4). Save To is a file or a folder, placed the same way;
  empty, the cut goes beside File as `clip_10s-25s.mp4` (`clip_10s-end.mp4`
  with no End). It is written to a `.part` file beside its place first and
  moved there once whole. A Start past the video's end fails the step; an
  End past it cuts to the end, which the log says. File is the cut
  video, e.g. for Telegram Send's File.
- Crop Video (Action; `video.go`; the user's ask, 2026-10-25) crops the
  picture of the video File with ffmpeg's crop filter, the whole length.
  Aspect 9:16 (the default), 1:1, 4:5 or 16:9 keeps the largest middle
  part of that shape (`crop=w='trunc(min(iw,ih*9/16)/2)*2':h=...`: a
  1920x1080 video at 9:16 keeps 606x1080 from its middle); Custom shows
  Width, Height, X and Y and keeps Width x Height pixels at X, Y from the
  top left, centred on an axis whose X or Y is empty. Sizes are made even,
  as H.264 needs (a Width of 33 is 32); a crop larger than the picture
  fails with ffmpeg's message. File, Save To, the codecs and the `.part`
  file are as Cut Video's (shared in `video.go`: `videoIn`, `videoOut`,
  `ffmpegTo`); beside File it is `clip_9x16.mp4` or `clip_crop_32x20.mp4`.
  The log says the sizes ("from 1920x1080 to 606x1080").
- Video Thumbnail (Action; `video.go`; the user's ask, 2026-11-07) takes
  one frame of the video File as a picture, with ffmpeg. From Start (the
  default) takes it Seconds after the start (empty: the first frame); End,
  Seconds before the end (empty: the last frame); Random, at a random time
  in the video's middle 90%, past the fade-ins and end cards a video's
  first and last moments often have (Seconds is hidden). The last frame is
  found by letting ffmpeg write every frame from a second before the end
  over the one before (`-update 1`), so it is the real last one in a phone
  video, whose frames come unevenly, and, failing that, from 10 seconds
  before or the start, for a video whose sound goes on after its picture.
  Saved beside File as `clip_thumb_2.5s.jpg` (`clip_thumb_end.jpg`,
  `clip_thumb_end-2s.jpg`), or at Save To, a file or a folder placed as
  Cut Video's; Save To's extension says the format: .jpg (quality 2),
  .jpeg, .png or .webp. Aspect (the user's ask, 2026-11-07: "add custom
  ratio too") crops it first to the largest middle part of 9:16, 1:1, 4:5
  or 16:9, or, with Custom, of Ratio, width:height (`3:2`, `1.91:1`,
  `1,91:1`), its sizes made even as Crop Video's (shared: `cropShape`);
  Original, the default, keeps the whole frame. The shape goes into the
  name (`clip_thumb_2.5s_9x16.jpg`). Width then scales it (keeping its
  shape); empty is the video's size. File is the picture, Second the time it was taken at (the
  last frame's own, from ffmpeg's showinfo). A time past the end fails the
  step.
- The datetime steps (category Datetime, their own group in the Add
  menu; pure; `datetime.go`; the user's ask,
  2026-10-25) give a time three ways, in the tower's local time: Datetime
  in RFC 3339 (`2026-10-25T09:00:00+07:00`, which the post steps' At and
  CEL's `timestamp()` take), Date (`2026-10-25`) and Time (`09:00`). Now is
  the time the run asks for it. Datetime puts a Date and a Time together
  (no date: today; no time: midnight). Datetime Operation adds an Amount
  (a whole number) of Minutes, Hours, Days, Weeks, Months or Years to a
  Datetime, or subtracts it (days and longer by the calendar: 09:00 stays
  09:00). Their datetime, date and time inputs are pickers in the editor
  (Socket.picker: `datetime` 2026-10-25T09:00, `date`, `time` 09:00) but
  text sockets all the same, so they link to and from any text; a
  datetime input also takes RFC 3339, a space for the T, seconds, or a
  date alone.
- String to Datetime (Datetime, pure) reads a time from its Text and gives it
  as Value, in the form To picks: Datetime (RFC 3339), Date or Time. With
  no Format it reads what the other datetime steps take, a time alone
  (today at it), and Unix seconds or milliseconds (all digits, as a
  Telegram message's date). A Format reads anything else, in tokens:
  YYYY, YY, MMMM (January), MMM (Jan), MM, M, DD, D, HH (24-hour), hh and
  h (12-hour, with A for AM/PM), mm, ss; other characters are taken as
  they are, so `DD/MM/YYYY HH:mm` reads 20/11/2026 09:00. Month names are
  English.
- Wait (Datetime; the user, 2026-10-27) holds the run For a while, typed
  or linked (`30s`, `1m`, `2h`, `1d`, `1d12h`), then goes on by Done. A run
  stopped while it waits (the tower stopping) ends there. While it waits,
  the run is in progress, so `dev --watch` and Restart wait for it too.
- Claude Ask (CLI) (AI › Claude; the user's ask, 2026-10-25) asks Claude
  with this computer's Claude Code: `claude -p --output-format json --tools
  "" --strict-mcp-config --no-session-persistence` with the Prompt on stdin,
  in the temporary folder, as the knowledge tool's AI step runs it, or in
  Directory, an absolute folder, when it is set (the user's ask: a base
  project directory, the working directory of the call), so that project's
  CLAUDE.md and settings come in. Directory is a field input (2026-10-26),
  typed in the step or linked from any text, as Prompt is. It is the
  user's own Claude Code login.
  - Model (2026-10-26, the user's ask: a model and its version, as Claude
    Code's /model lists them) is Default, Fable 5.1, Opus 5.5, Opus 5.5
    (1M), Sonnet 5.5, Sonnet 5.5 (1M) or Haiku 5.5, sent as their full
    names (`claude-fable-5-1`, `claude-opus-5-5`, `claude-opus-5-5[1m]`,
    …). Opus, Sonnet and Haiku, the choices before versions, still run, as
    claude's aliases for the latest of each, and the editor still shows
    them in a step set to one (a select shows a value it no longer offers).
    A model the account cannot use fails the step with what Claude Code
    says about it. Effort is Default, Low, Medium, High, XHigh or Max
    (`--effort`). Default leaves either to Claude Code.
  - Tools (2026-10-26, the user's ask) is None (the default: `--tools ""
    --strict-mcp-config`, no tools and no MCP servers, for a prompt that
    may come from a message anyone sent), Read Only (`--tools
    Read,Grep,Glob`, still no MCP: Claude reads and searches the files of
    Directory), or Full (no tool flags: all of Claude Code's tools, the
    MCP servers of the project and the user, and the skills). claude -p
    cannot ask for permission, so a tool runs only when Permission Mode or
    the user's Claude Code settings (the `allow` rules of
    `~/.claude/settings.json` and the project's `.claude/settings.json`)
    allow it; anything else Claude is refused, and says so.
  - Permission Mode (2026-10-26, the user's ask) is `--permission-mode`:
    Default (none sent: the settings' `defaultMode`, else Manual), Manual
    (only what the settings allow), Accept Edits (file edits in Directory
    too), Auto (Claude Code's safety check allows what is safe and refuses
    what is risky, as in an auto-mode session), Plan (looks and plans,
    changes nothing), Don't Ask (only what the settings allow, never
    asking), or Bypass Permissions (everything, nothing checked). Bypass
    Permissions is only for prompts the user writes: a Telegram message or
    a failure line could then run anything on this computer. Auto is the
    one for a workflow that should act on its own.
  - Wait bounds the answer (default 10m).
  Answer is its reply; an error Claude Code reports (a usage limit, not
  signed in) fails the step with it. With a Session ID (a field input,
  2026-10-26: the user's ask, so that several steps attach the same
  session) it keeps the conversation: no `--no-session-persistence`, but
  `--resume <id>`, and when Claude Code has no such conversation yet
  ("No conversation found"), `--session-id <id>`, which starts it. Session
  ID must be a UUID, as claude takes.
  - A session's questions go to one live process while it answers
    (`claudelive.go`; the user, 2026-10-26: the Telegram chat as
    interactive as Claude Code itself, built by hand to learn how): claude
    -p in stream-json both ways (`--input-format stream-json
    --output-format stream-json --verbose --replay-user-messages`), each
    question a JSON line on stdin with a uuid of its own. Experiments with
    claude 2.1.306 showed what it does, which the fake claude in
    `claudelive_test.go` copies (and `TestClaudeLiveReal`, with
    `SAN_TOWER_CLAUDE_LIVE=1`, checks against the real one): a question sent
    while Claude works is queued by Claude Code and answered next, in the
    same process; questions queued when a turn begins are read as one turn
    and answered once; each question is echoed back with its uuid as it is
    taken into a turn, so the turn's answer (its `result`) goes to the run
    of the last question taken, and the runs of the others end firing
    nothing, logging that they were read with it; `--json-schema` still
    shapes each answer; a `--resume` of a conversation Claude Code does not
    have yet is a `result` with "No conversation found" before any `init`,
    and the process is started again with `--session-id` and the questions
    sent again. Once no question waits, stdin is closed and the process
    ends: nothing runs, or takes memory, between conversations, and the
    next question starts it again (one arriving while it ends waits for
    that). The process's settings (Model, Tools...) are its first
    question's. The tool calls and what Claude says become the step's log
    lines.
  - Claude Interrupt (AI › Claude) stops the turn going on in a Session ID
    as Esc does: a `control_request` of subtype interrupt. Claude Code
    notes "[Request interrupted by user]", the turn ends without an answer
    (`error_during_execution`), the Claude Ask (CLI) waiting on it fires
    Stopped, and the conversation and the questions queued behind it go
    on. It fires Stopped, or Idle when nothing was going on. A question
    whose Wait runs out is interrupted the same way; a tower that stops
    kills the process.
  - With Status Bot (a Telegram Bot connection) and Status Chat, the step
    sends a Telegram message that shows what Claude does, as Claude Code
    does on screen: "Queued" while another question is answered, then
    "Working · 1m 20s · 5 steps" with the last six steps ("Read
    claude.go", the Bash step's description, "“Let me look…”"), edited at
    most every 3 s (Telegram allows about one message a second in a chat),
    and at the end "Done", "Stopped", "Failed" or "Read together with your
    next message". It is plain text, edited with editMessageText.
  - The Dev Workflow uses it: a Prefix Filter sends "/stop" to Claude
    Interrupt (replying "Stopped." or "Nothing is running."), everything
    else to Claude Ask (CLI) with the live status in the same chat. Claude says
  whether it answered or needs feedback (2026-10-26, the user's ask: tell
  the two apart): the step asks for its reply in a shape (`--json-schema`,
  `{needs_feedback, text}`), and when Claude cannot answer without more
  information or a decision from the person, Needs Feedback fires instead
  of Done, with Question its question. When Needs Feedback links nowhere,
  a question goes out by Done as Answer (and Question), so a workflow that
  only reads Answer still gets it; a reply not in the shape is an answer.
  The step does not wait for the reply: it comes in a later run, to a
  Claude Ask (CLI) with the same Session ID (a Telegram Message trigger
  in the same workflow, say), and Claude goes on from its question.
- Claude Chat Session (AI › Claude, pure, 2026-10-26) gives a Session ID
  for Claude Ask (CLI) steps: linked to several, they ask in one
  conversation, which goes on from run to run. It is a UUID (version 5)
  made from the workflow's id and the step's, so every run gives the same
  one, and another Claude Chat Session step, or this one in an imported
  copy of the workflow, gives another. Its conversation is a Claude Code
  session like any other: `claude --resume <id>` opens it, and it is in
  `/resume` of the folder its first question ran in.
- Stringify (Data, pure) writes its Object input as JSON text: Compact on
  one line or Pretty, indented by two spaces; keys sorted, whole numbers
  without a decimal point, `< > &` as they are (it is for messages), and
  null when nothing is linked. Template's `{{ payload }}` gives the compact
  form too.
- Parse JSON (Data; the user, 2026-11-08: "have we node to string ->
  compose object", then "2", the Parse JSON proposed) is Stringify's other
  way: it reads its Text (linked, or typed in the step) as JSON into
  Object, e.g. `{"title": "Night Train", "year": 2024}` from a Telegram
  message, an HTTP body or a file, for Template, Filter, HTTP Request or
  MovieMov, and goes on by Done. Text that is not JSON goes on by Not JSON,
  with Error saying why and where (`Text is not JSON: invalid character
  'h' looking for beginning of value (at character 1)`); when Not JSON is
  not linked the step fails with it. Read: Only JSON (the default) takes
  the whole text, trimmed, or a text that is one fenced ```json block; JSON
  in Text also finds it inside other text, such as an AI's answer: its
  first code block that holds JSON, else from the first `{` to the last `}`
  (or `[` to `]`), repaired as the OpenAI API steps repair a chat site's
  copy. Expect: Any (the default), Object or List, so a list where an
  object is wanted goes by Not JSON too. Numbers are read as decimals, so a
  whole number past 2^53 (as some ids) loses its last digits: send those as
  text.
- Get Value (Data, pure; the user, 2026-11-08: "Can we have Json extract
  value from path ?") takes the value at Path (typed or linked) in Object:
  keys and list indexes split by dots, `body.items.0.title`; brackets too,
  `items[0]`, `items[-1]` for the last, `["a.b"]` or `['a b']` for a key
  with dots or spaces; `*` for every item of a list (or object, by key),
  so `items.*.title` is the list of the titles, skipping items without
  one; a leading `$.` (JSONPath's) is ignored, and an empty Path is the
  whole Object. A text met on the way that holds JSON is read as JSON (a
  tool call's arguments, an HTTP body sent as a string). Value keeps the
  value's type (an object or list for later steps), Text is it as text
  (as Template writes it: whole numbers without a decimal point, null as
  nothing, objects and lists as compact JSON), Found is Yes or No. Missing:
  Use Default (the default) gives Default (nothing typed: null, Text
  empty), so a Filter or Regex Filter on Found can branch; Fail fails the
  step saying why (`no "titel" in body.items.0 (it has: id, title,
  year)`, `body.items has 3 items, no 5`). For a condition or a sum on the
  object, Filter's and Template's expressions (`payload.items.size()`)
  remain the way.
- Delete File (Action) deletes the file at Path (a field input, e.g. File
  Path's Absolute Path; a relative path is in the tower's data folder) and
  goes on by Done. A file that is not there counts as done too, since it
  is gone either way (the user's choice), with a log line saying so ("...
  was not there"). Files only: a folder is refused.
- Delete Folder (Action; the user's ask, 2026-10-25) deletes the folder at
  Path with everything in it. Path is placed as File Path places a name:
  in the picked Storage (and inside it), else in the data folder, or
  absolute. A folder not there counts as done, with a log line, as for
  Delete File; a deleted one logs how many files it held. Refused, so a
  slip cannot wipe the tower or a disk: a file (Delete File's), a drive's
  root, the tower's data folder or any folder holding it, and the picked
  storage's own folder (give a folder inside it).
- Bash (the user, 2026-10-27: "Add node bash for executing shell and it can
  connect to storage as working directory"; `engine/bash.go`) runs Script
  with bash in the folder of the storage its Storage setting picks, or in
  the tower's data folder when none is, with Input on its standard input.
  Stdout and Stderr (each its first 1 MB, the last newline trimmed) and
  Exit Code are its outputs, and its log line says the exit code, how long
  it took and where it ran. An exit code other than 0 fails the step
  (Failed, with Error the code and stderr's last lines) unless Non-zero
  Exit is Goes On. After Timeout (5m, up to 24h), or when the tower stops,
  it is stopped with everything it started: a process group on Linux, a
  job object of its own on Windows, where it starts suspended, joins the
  job and then runs (msys's fork loses the parent links `taskkill /T`
  follows: a `sleep 30 &` outlived the script, 2026-10-27). What a script
  leaves running when it ends by itself goes on, as in a terminal. The
  script goes through a temporary file, not `-c`. On Windows it is Git
  Bash's bash (beside git, or where Git for Windows installs it), never the
  `bash.exe` of System32 or WindowsApps, which starts WSL and which a
  cmd.exe's PATH finds first; `SAN_TOWER_BASH` names another.
- SSH Session and SSH Exec (Action › SSH; the user, 2026-10-31: "ssh
  session node and ssh execution node"; `engine/ssh.go`,
  `internal/sshshell` on golang.org/x/crypto/ssh) run commands in one shell
  on a server, through an SSH connection (Connections, below), which goes
  on from run to run, as a terminal left open does: a `cd` or an `export`
  holds for the next command, in this run or a later one.
  - SSH Session picks the connection and gives a Session, linked to the
    Session of SSH Exec steps. As Claude Chat Session's ID, it is a UUID
    (version 5) of the workflow's id and the step's, the same every run;
    another SSH Session step, or this one in an imported copy, has another
    shell. It opens nothing itself: the first SSH Exec does. Close After
    (15m, up to 24h) closes the shell after that long with no command; the
    tower stopping closes them all.
  - SSH Exec runs Command in the session's shell, with Input on its
    standard input (else nothing: a command never reads the next one).
    Stdout, Stderr (each its first 1 MB, the last line break trimmed) and
    Exit Code are its outputs, and it logs the exit code, how long it took
    and user@host:port. An exit code other than 0 fails the step (Failed,
    with Error the code and stderr's last lines) unless Non-zero Exit is
    Goes On. One command runs at a time in a shell: a second SSH Exec on
    the same session waits for the first.
  - The shell is the user's login shell with no terminal, reading
    commands on its standard input: each command goes in a `{ ... }` group,
    then the exit code is printed after a random mark, so the server's
    shell must be sh-like (sh, bash, dash, zsh), not cmd or PowerShell. A
    program that needs a terminal (`sudo` asking for its password, `top`,
    an editor) cannot get one. Without a terminal nothing stops a command,
    so one still running after Timeout (5m, up to 24h) fails the step and
    the shell is closed. A command that ends the shell (`exit`) is logged.
    In both cases, and when the connection's settings changed since the
    shell opened, the next command opens a new shell, in the login folder.
  - The first shell on a connection without a host key keeps the server's
    key in the connection, and logs its fingerprint; from then on a server
    that gives another key is refused, the error naming both.
- HTTP Request sends its Body (when linked) as JSON with its Method to its
  URL, whose `{{ expressions }}` read Body as `payload`; GET sends no body.
  Response is the answer: status, headers and body (JSON when it is JSON).
  A 4xx or 5xx fails the step, with its Response still in the run; it waits
  30 s at most.
- Publish to Topic publishes Payload on a topic of the tower's broker: an
  object as JSON, text as it is, nothing when unlinked. Result is the topic
  and the event's id. A workflow that publishes to its own trigger's topic
  runs again on each event it publishes.
- GitHub Create Issue (Action › GitHub; `engine/github.go`; the user,
  2026-10-31: "github node, create issue") creates an issue on a GitHub
  connection (Connections, below) in Repository: owner/name, or any
  github.com link of it (`https://github.com/owner/name/issues/12` is
  owner/name). Title is required; Body is Markdown, as GitHub shows it;
  Labels and Assignees are lists separated by commas (or lines; an @
  before a name is dropped), which GitHub keeps only when the token's
  account can push to the repository and drops silently otherwise. Issue
  is the issue as GitHub
  answers it, Number its number and URL its page; the step logs both.
  GitHub answers 404 for a repository the token cannot see as for one
  that is not there, and 403 when the token may not write issues there;
  the step's error says so (a fine-grained token needs the repository and
  Issues: Read and write, a classic one the `repo` scope, or `public_repo`
  for a public repository).
- Social steps (category Social, and AI for ChatGPT, Gemini, Grok and
  Claude) work on the user's Threads, X, Facebook, Vidara, Medium, LinkedIn,
  TikTok, YouTube, Instagram, ChatGPT, Gemini, Grok (grok.com) and claude.ai
  through `san_remote_apps api`, the San Remote connection their Connection
  setting names:
  - Threads Post, X Post, Facebook Post schedule a post: Text (lines that
    are only `---` split a thread into posts; Facebook takes one) and At.
    At is a datetime picker on every post step (the user, 2026-10-25), or a
    linked time (Now, Datetime Operation; RFC 3339 or local) or delay from
    the run ("+90m", "+1d"). It is rounded up onto the times the site
    offers: a whole minute (Threads, X, Medium), a 5-minute mark (Facebook,
    TikTok), a quarter hour (LinkedIn), since a time from Now has seconds
    that X refused ("not on a whole minute"). They only schedule (the
    user's choice, 2026-10-24); an empty At fails the step. A post over
    the site's length (X: 280 in its count without Premium) fails the step
    too, before anything is posted: it is neither split into a thread nor
    cut (the user's choice, 2026-10-25). Threads takes a
    Topic for the first post; Facebook a To (profile, or `page: <name>`)
    and an Audience. Result is when the site will publish it.
  - Format and Source (the user's ask, 2026-10-25), on Threads, X, Facebook
    and TikTok Post: Format is Plain (the text as it is, the default) or
    Markdown, and Source is the text input (Text, TikTok's Caption) or File
    (an absolute path, such as File Path's), which the editor shows instead.
    A plain File is read by the step. Markdown goes to San Remote, which
    reads it as its post files: frontmatter (`at:`, Threads' `topic:`,
    Facebook's `to:` and `audience:`, TikTok's `video:`), `---` between
    posts, `![](image)` attached to its post (relative to the file; text
    needs absolute paths), and the rest written as plain text, since the
    sites have no markup: `**bold**` is bold, `# Title` is Title,
    `[text](url)` is "text (url)", lists keep their markers. So an AI step's
    markdown Answer can be posted as it is. With Markdown, At (and TikTok's
    Video) may be left empty for the frontmatter's; what the step gives
    wins.
  - X Post with Plain (the user's ask, 2026-10-25) takes Caption (instead of
    Text, or a File), Image and Video, shown while Format is Plain (a
    Socket's when can join conditions with commas, "Format=Plain,Source=Text"):
    Image is up to 4 files, one per line, Video one video or GIF, since X
    takes one or the other in a post; they go on the first post (in San
    Remote's API, `Post.media`, absolute paths). A relative path is in the
    tower's data folder; a file not there fails the step before anything is
    sent, as do 5 images or both. The Caption may be empty when there is
    media. A step saved before Caption, whose Text is linked (Underground
    Flow's Gemini Answer), still posts its Text: Caption wins when it has
    any. With Markdown, Text is shown as before and Image and Video are not
    used: its `![](file)` images go on their posts.
  - Vidara Upload uploads File (a path on this computer) with its Title,
    into Folder (the user's ask, 2026-10-25): one of the account's folders
    by name, or `Promo/2026` for one in a folder, picked in the Upload
    page's Folder list; a top-level folder that is not there is made
    (-Create new-), one in a folder must be there; empty is the root.
    Link is the uploaded video's link (the user's ask, 2026-10-25), as
    My videos shows it, or https://vidara.to/v/<code> when its row has
    none; Video is all My videos lists of it.
  - X Post Download (Social › X; `xdownload.go`; the user's ask,
    2026-10-25) reads anyone's post from its Link (or id) through San
    Remote, in a background tab, and saves its images and videos (each
    video's best mp4), and an X Article's cover and images, in Save To: a
    folder placed as File Path places a name (Storage setting; empty is the
    storage or data folder itself). Caption is the post's text, Text an X
    Article as markdown (images pointing at the saved files) or else the
    caption, Title the article's title, Tags the hashtags as `#a #b`, Media
    the saved files (a list), First the first of them, Post all of it.
    Markdown (the user's ask, 2026-10-25) is the post as markdown: an
    article's Text, or the caption with each saved image and video under it
    as `![alt](file)` (absolute paths, in `<>` when they have a space), so a
    Threads, X or Facebook Post with Format Markdown posts it again with its
    media. First links into TikTok Post's Video; Text or Markdown into a
    Medium or LinkedIn Article with Source = Text.
  - X Reposts and X Undo Repost (Social › X; `xreposts.go`; the user,
    2026-11-08: "Can we have node to get reposted post, and cancel reposted
    post", then "get reposts and process to workflow, and after finish, it
    derepost"): a workflow takes each post the account reposted, does its
    work with it, and undoes the repost, so the next run does not take it
    again.
    - X Reposts lists the reposts of the X account signed in in the San
      Remote connection's browser (whichever account X shows there), from
      its profile's Reposts tab, read in a background tab: the latest
      repost first, up to Limit (default 20, 1 to 200). It only reads.
      Each fires once per repost, with Item that repost and Link its link,
      then Done; Reposts is the list and Count how many (Done fires with
      Count 0 when there are none). Item is the reposted post: `link`
      (`https://x.com/<author>/status/<id>`, without `?s=`), `id`,
      `author` (the name shown), `handle` (without @), `text` (as its
      author wrote it, not X's translation), `created` (when it was
      posted), `hasMedia` and `media` (photo, video, animated_gif), and
      `reposted`. **The repost time is not on X's page**: `reposted` is
      read from X's own app data and is missing when that cannot be read,
      so a workflow should not depend on it; the list's order is the order
      of the reposts. The account's own posts, its pinned post and ads are
      not in the list.
    - X Undo Repost undoes the account's repost of the post at Link (any
      of X's forms of a link: twitter.com, `mobile.`, `/photo/1`,
      `/video/1`, `?s=...`, or the bare id; X Reposts' Link on its Each).
      San Remote opens the post in a tab brought to the front (X's menus
      only open in a shown page) and, when its Repost button is green,
      presses it and Undo repost, then checks the button turned back:
      Undone fires. When the account had not reposted the post, nothing is
      pressed and Not Reposted fires. Done fires after either, and the log
      says which, so it is safe to repeat (a run that stopped halfway can
      run again). A post that is gone fails the step with X's words
      ("Hmm...this page doesn’t exist."), Failed when it is linked; a Link
      that is not an X post's link fails it before San Remote is asked.
  - Vidara Download saves the video Link names (https://vidara.to/v/...,
    or its code) to Save To, a folder on this computer, where the file is
    named after the video's title, or a file; it must be an absolute path,
    and an existing file is not overwritten. File is the path written (an
    .mp4 when ffmpeg is on the PATH, else a .ts), Result also has its title,
    stream ("1280x720, 3.0 Mbps") and size. It is Vidara's own encoding of
    the video, read through its player in a background tab, and takes as
    long as the stream does.
  - Vidara Metadata (Social › Vidara; `vidarameta.go`; the user,
    2026-11-08: "Can we have vidara metadata node video, it contain
    thumbnail and duration, remove node thumbnail", in place of Vidara
    Thumbnail: "can we have get thumbnail url from vidara video ?, use this
    sample https://vidara.to/v/8SdwOuKAAk92t", then "Yes" to downloading
    it by default) reads a video's details over plain HTTP, without San
    Remote or a browser, the way Vidara's player does. Link is the video's
    link on vidara.to, vidara.so or another of Vidara's domains (`/v/`,
    `/e/` or `/d/` and the code), its `<iframe>` code (its src), or the
    bare code. In order, each request as a browser (its User-Agent, 20
    seconds, 2 MB at most):
    1. The video's page, the link's own first, then
       `https://vidara.to/v/<code>` when that one does not load, is not
       there or lacks something: its `og:image` (the thumbnail), its title,
       and the player's host, which Vidara rotates (`as9u7bgh9.com` for
       the sample): the /v/ page's `<iframe>`, the /e/ page's `MIRROR`.
    2. `POST <player host>/api/stream` with `{"filecode": "<code>",
       "device": "web", "codecs": []}`, as the player sends it: the title,
       thumbnail, subtitles and `streaming_url`, an HLS master playlist
       whose token is bound to the IP that asked. vidara.to's own
       `/api/stream` answers too, but from behind Vidara's front proxy, so
       its token is the proxy's and its playlist answers 404: it is asked
       only when the player's host does not answer.
    3. The master playlist: its best stream (the most pixels, then the most
       bits a second).
    4. That stream's playlist: Duration is the sum of its segments
       (`#EXTINF`), for a playlist that ends (`#EXT-X-ENDLIST`).
    Setting Thumbnail **Download** (the default) then fetches the picture
    (JPEG, PNG or WebP by its bytes, 2 MB at most, as MovieMov takes) into
    the run's own folder (`<data>/tmp/run-<id>-…/vidara-<code>.jpg`,
    removed when the run ends): Thumbnail is its path, which links straight
    into MovieMov Upload Movie's Thumbnail, so the site keeps a copy of its
    own, and Thumbnail URL its link. **Link Only** fetches no picture and
    gives only Thumbnail URL (for MovieMov's Thumbnail URL): the picture
    stays on Vidara's image server, whose random-looking name
    (`m996yefd.s1q2105.com`) changes as Vidara moves domains, so a kept
    link can break later. Link Thumbnail or Thumbnail URL into the upload,
    never both: given both, the upload refuses. Vidara's thumbnails are
    small and wide: the sample's is a 320x132 JPEG of about 4 KB, not 16:9,
    and Vidara offers no bigger one. The outputs, for the sample:
    - Title (`test`: the API's, else og:title, else the page's title
      without the /v/ page's "Watch "), Video ID (`8SdwOuKAAk92t`), Embed
      URL (`https://vidara.to/e/8SdwOuKAAk92t`), Thumbnail, Thumbnail URL.
    - Duration in seconds (`224.84`), Duration Minutes (whole minutes,
      rounded, at least 1: `4`, for MovieMov Upload Movie's Duration),
      Duration Text (`3:45`, or `1:02:03` past an hour).
    - Width (`1920`), Height (`792`), Frame Rate (`30`), Bitrate (the
      stream's BANDWIDTH, bits a second: `3000000`) and Codecs
      (`avc1.640028,mp4a.40.2`) of the best stream. That stream is
      Vidara's own encoding of the video (H.264), not the file uploaded.
    - Subtitles: the API's list of subtitles, empty when there are none.
    - Metadata: all of it as one object for Get Value or Stringify, keys in
      snake_case (`duration`, `duration_minutes`, `width`, ...), numbers as
      numbers, plus `thumbnail_width` and `thumbnail_height` of a
      downloaded picture, `average_bitrate` and `default_subtitle`.
    A value not found is empty, and left out of Metadata. Found fires when
    Vidara has the video (a thumbnail or a stream), Not Found when it has
    not (a link that is not a Vidara video's, such as another player's; a
    video gone, whose pages answer 404; neither a thumbnail nor a stream),
    logged as a warning, then Done either way. A part after the page that
    fails (the API refusing, the playlist not there, a playlist that does
    not end) only adds a warning naming it: Found still fires with what was
    found, the stream's outputs empty. Pages that never load, or a picture
    that is not one or is over 2 MB, fail the step. Own Thumbnail, when
    given (a Telegram Form's photo answer), is passed on as Thumbnail
    (Thumbnail URL stays empty) and Vidara's picture is not downloaded; the
    rest is still read, and Vidara not answering at all is then a warning
    with only Done, not a failure. So a form's optional photo question and
    this step give the photo sent, or Vidara's thumbnail when it was
    skipped, and Vidara's duration either way (`examples/telegram-moviemov`).
  - Medium Article (Social › Medium) writes File, a markdown article (an
    absolute path), or with Source Text the Article input (markdown whose
    images need absolute paths), into a Medium draft, images included; with At it is
    scheduled too, with Topics ("Programming, Golang", as Medium suggests
    them). Without At it stays a private draft. Link is the draft's.
  - LinkedIn Article (Social › LinkedIn) does the same in LinkedIn's article
    editor (File, or the Article text), with an optional Cover image
    (absolute path); with At (on a
    quarter hour) it is scheduled, shared with Text.
  - TikTok Post (Social › TikTok) schedules Video (an absolute path) with
    Caption for Everyone at At, on a 5-minute step up to 30 days ahead;
    `#hashtags` are picked from TikTok's suggestions.
  - Instagram Post (Social › Instagram; the user, 2026-10-29: an Instagram
    node, photos, carousels and Reels, "both, chosen by At") posts through
    San Remote's InstagramService. With Format Plain,
    Media is the files, one per line (up to 20, photos and videos mixed; a
    relative path is in the tower's data folder, and a file not there fails
    the step), with Caption or a File. With Markdown, Text or a File is a
    post file, whose `![alt](file)` images are the media with their alt
    text, so X Post Download's Markdown is a post as it is. One video is a
    Reel, anything else a feed post. With At (on the minute, 15 minutes to
    29 days ahead) it is scheduled in Meta Business Suite, where
    @archetipe__, a creator account, is signed in: up to 10 files, no AI
    label, and alt text is not set. **An empty At shares it at once** on
    instagram.com, which has no schedule: Instagram publishes the post as
    soon as Share is pressed. This is the one post step that does not only
    schedule. AI Label Yes turns on Add AI label there. Share to Threads and
    Facebook are always off. Post is the response (`scheduled` and `at` for
    a scheduled one), and Link the post's (https://www.instagram.com/p/<code>/)
    when shared now, found on the profile after Share (empty when the
    profile does not show it yet, and for a scheduled post). Social
    Status reads Instagram, and Social Posts lists its Published posts (the
    latest 10, pinned ones included; Last is the newest by time) or its
    Scheduled ones (Business Suite's Dijadwalkan), which Last Scheduled Post
    reads too; Post Count leaves it out.
  - Instagram Delete (Social › Instagram; the user, 2026-10-29: "dont
    forget instagram delete node") deletes a post. List Published: Post is
    its link or code (an Instagram Post's Link), deleted from its page on
    instagram.com, which keeps it in Recently deleted for 30 days. List
    Scheduled: the one post scheduled in Business Suite whose caption starts
    with Caption and, when given, goes out at At, such as a Last Scheduled
    Post's Text and Datetime; it cannot be undone. Several or no posts
    matching fail the step. Post is the post as it was listed.
  - YouTube Upload (Social › YouTube; the user, 2026-10-26: YouTube in San
    Remote, Shorts too) uploads Video (an absolute path) through YouTube
    Studio (San Remote's YouTubeService) with Title, Description and Tags
    (commas between them), not made for kids, and schedules it at At
    (rounded up to a quarter hour, Studio's only times; at least 15 minutes
    ahead), or without At saves it as Private:
    never public at once. Kind Short is for a Short, which YouTube makes of
    a vertical or square video of at most 3 minutes by itself: the step
    fails when Studio lists it under Videos (it is saved all the same).
    Video is the response (the video's id, link, visibility, date, Studio
    link, channel), Link its link (youtube.com/shorts/<id> for a Short).
    Social Status reads who is signed in on YouTube; Social Posts lists
    Studio's Videos and Shorts: Scheduled, Published (Public), or Drafts
    (Private and Unlisted), each at its day (Studio's date column has no
    time), so Last Scheduled Post gives the last day one is scheduled.
  - YouTube Make Private (Social › YouTube) makes Video (its id or a link,
    such as a YouTube Upload's Link) Private in Studio's content list; a
    scheduled one loses its schedule. YouTube Delete deletes one for good
    (Delete forever), but never a Public video (the user, 2026-10-26: a
    workflow has nobody to ask; make it Private first when that is meant):
    it sends `allow_public` false. It cannot be undone.
  - ChatGPT Ask (AI › ChatGPT) asks ChatGPT the Prompt in a Temporary chat,
    which ChatGPT does not keep (the user's choice, 2026-10-25); Answer is
    its reply as markdown. Wait bounds a long answer (default 10m).
  - Gemini Ask (AI › Gemini) does the same on Gemini, in a Temporary chat;
    it brings Chrome to the front while it asks, since Gemini sends a prompt
    only from a shown page.
  - Grok Ask (AI › Grok; the user, 2026-11-08: "Can we have node ai that
    supported grok ?", a browser node like Gemini Ask rather than xAI's API)
    does the same on Grok at grok.com, signed in with the browser's X
    account, in a Private chat, which Grok keeps out of the history
    (Temporary Yes); Answer is its reply as markdown, from Grok's Copy
    response button, links as `[text](url)`. It brings Chrome to the front
    while it asks: a prompt sent from a hidden tab goes out, but Grok shows
    the answer only once the page is on screen. Its Chat Link is
    https://grok.com/c/... (empty for a Private chat), and images go in
    through the prompt box's file input. Grok's interface must be in
    English.
  - Claude Ask (Browser) (AI › Claude) does the same on claude.ai, in an
    incognito chat kept out of the history, in a background tab; Answer is
    markdown. Social Status reads ChatGPT, Gemini, Grok and Claude too.
  - Chat, on those four (the user's ask, 2026-10-25): Leave, the default,
    closes the tab when the ask is over; Stay leaves it open on the chat,
    to read on or go on in it. A Temporary or incognito chat is gone once
    that tab is closed.
  - Temporary, on those four (the user's ask, 2026-10-25): Yes, the
    default, asks in a Temporary chat (incognito on claude.ai, Private on
    Grok) that the site does not keep; No asks in a normal chat, kept in the
    history.
  - Chat Link, on those four (the user, 2026-10-27: sessions as Claude Ask
    (CLI) has; `browserchat.go`): an input that goes on in a kept chat, a
    chat's link (https://chatgpt.com/c/..., https://gemini.google.com/app/...,
    https://grok.com/c/..., https://claude.ai/chat/...) or a Browser Chat
    Session's; and an output, the chat's link (empty for a Temporary chat).
    A chat that goes on is always a kept one: Temporary does not apply, and
    the step's log says so.
  - Browser Chat Session (AI) is a chat that goes on from run to run: link
    its Chat Link to the asks' Chat Link. The first ask on a site starts a
    kept chat and the session keeps its link (the tower's database,
    `chat_sessions`, by session and site; a deleted workflow's go with it),
    so each later ask, in this run or another, goes on in it. One session
    holds a chat per site, so the same session can go to ChatGPT, Gemini,
    Grok and Claude. San Remote opens the chat by its link, as a person
    opens one they kept. A session's chat deleted on the site (the user, 2026-10-28: "can it refresh when I delete session"; san_remote says NotFound, "the chat is not there") is started again: the ask goes to a new kept chat, the session keeps it, and the step logs a warning; Remote Shell does so for the user's message at the start of a run, the new chat getting the protocol. A chat's link typed in, not a session's, still fails.
    New Chat (Never, Hourly, Daily; the user, 2026-10-30, for the trading
    tick every 5 minutes, whose one chat would soon be too long) makes the
    session one per hour or day (UTC): its Chat Link is the session's key
    with the hour or day after `@`, so a new hour starts a new kept chat.
  - Messages, on those four (the user, 2026-11-03, for the OpenAI API
    below; "Is Claude and Gemini supported it ?": the same on each): an
    object input for an OpenAI API's Messages, the conversation a client
    sent, asked instead of Prompt. How it reaches the chat (the user: "we
    have session right ? If no session, method 1 seem pretty", "But if it
    is have session connected node, is methon 2"):
    - method 1, a new chat: with no Chat Link (a Temporary chat each
      request, stateless like the real API), or a Browser Chat Session with
      no kept chat yet on the site. The whole conversation goes as one
      prompt: a lone user message as it is, else a line asking to answer
      only the last User message, then each message under `[System]`,
      `[User]` or `[Assistant]`. A session's first ask starts its kept chat
      with all of it.
    - method 2, a chat that goes on: a session's kept chat (or a chat's link
      typed in), which has the turns before. Only the newest turn goes: the
      user's message(s) after the last assistant message.
    - A conversation at its start (no assistant message) while the session
      keeps a chat goes to a new chat, which the session keeps from then
      on, so a client's second conversation does not land in the first's
      chat. The step's log says which way it went. A session holds one
      conversation at a time: two clients talking at once through one
      session mix in its chat.
    - Images in the messages (an OpenAI API request's, saved as files for
      the run) go with the prompt: San Remote attaches them in the chat's
      composer before it writes the prompt, and waits until each shows
      uploaded. Into a new chat (method 1) all of the conversation's go, the
      newest 10 at most; into a chat that goes on (method 2) those of the
      newest turn. Each message's text says `[image n]` where its image was,
      and the file is `image-<n>.<ext>`, so the chat can tell them apart.
  - Tools and Tool Calls, on those four (the user, 2026-11-03: "Can we add
    tool call and image ?", then "Yea I follow your recommendation, go
    ahead"; `engine/openaitools.go`). The web chats have no function
    calling a program can use, so it is a prompt protocol. Tools, linked to
    an OpenAI API's Tools, tells the chat the request's functions, each with
    its description and JSON schema, framed as functions the user runs on
    their computer: to have one run, the chat answers with only
    `{"tool_calls": [{"name": ..., "arguments": {...}}]}` in a ```json
    code block (framed as the chat's own tools, ChatGPT often answered
    that they "aren't connected to this chat" and worked the answer out
    itself). Each prompt ends with a one-line reminder of the turn's rule:
    tool_choice auto (ask when a function can do it), required (must ask
    for one), a named function (must ask for that one), none (no protocol,
    plain text); after tool results, auto asks for the answer and a call
    only for a result still missing. A new chat (method 1) gets the
    protocol with the whole conversation every time; a kept chat (method
    2) gets it once per list of tools (the tower remembers, by chat link,
    until it restarts) and then the reminder with each newest turn, which
    may be tool results (`[Tool result <id> <name>(<arguments>)]` and the
    result's text; an assistant's calls read `[Tool call <id>
    <name>(<arguments>)]`).
    - The answer is read tolerantly: the JSON in a code block or not, prose
      around it, a call alone (`{"name", "arguments"}`) or a list, OpenAI's
      own `{"function": ...}` shape, arguments as an object or a JSON
      string, markdown escapes (`tool\_calls`). Each call must name one of
      the request's functions (another case is taken) with an object as
      arguments; parallel_tool_calls false keeps the first call.
    - An answer that tried and failed (no JSON that reads, an unknown
      function, arguments that are not an object), plain text when
      tool_choice wants a call, a reply that says it cannot use the
      functions ("I couldn't invoke the external tools"), or plain text to a
      message that asks for them in so many words ("use the tools", a
      function's name with `_` or `-`) is corrected once: in the kept chat,
      or, from a Temporary chat, in a new one with the whole prompt and the
      correction (and the images again). Still not a call, it goes as a
      plain answer with tool_choice auto, else the step fails with the
      chat's answer. The log says which way it went.
    - Tool Calls is the calls read, `[{name, arguments}]`, an empty list for
      a plain answer; Answer is the chat's text either way. Without Tools
      linked, or a request without tools, nothing changes.
  - OpenAI API and OpenAI Reply (AI › OpenAI API; `engine/openai.go`; the
    user, 2026-11-03: "Can I have open ai compatible node, that can
    configure port and listen host, and can connected to any ai chat
    browser node in tower ?"). OpenAI API is a trigger: while its workflow
    is switched on, the tower serves an OpenAI-compatible chat API at
    `http://<Host>:<Port>/v1`, with tool calls and images in. The protocol
    now lives in the package
    [san_ai_bridge](../../packages/san_ai_bridge/README.md), which also runs
    standalone on the browser chats; the tower's behaviour is unchanged:
    - `GET /v1/models` lists Models (and `GET /v1/models/<id>` one);
      `POST /v1/chat/completions` takes `messages` (role system, developer,
      user, assistant (with `tool_calls`) or tool (with `tool_call_id`);
      content a string or a list of `{"type": "text", "text": ...}` and
      `{"type": "image_url", "image_url": {"url": ...}}` parts), `tools`
      (function tools), `tool_choice`, `parallel_tool_calls` and `stream`. Not streamed, the answer is one
      `chat.completion` (`choices[0].message`, `finish_reason` stop, `usage`
      counted roughly as a quarter of the characters); streamed, Server-Sent
      Events: the assistant's role at once, an SSE comment every 15 s while
      the run works, the answer as one chunk when it is ready, the chunk
      with `finish_reason` stop, a usage chunk when `stream_options.include_usage`,
      then `data: [DONE]`. Any model name is taken (clients send their own
      defaults); none is the first of Models.
    - Each request starts a run from the step: Messages (the conversation,
      each `{role, content}` with the content as text, and `tool_calls`,
      `tool_call_id`, `name` and `images` where a message has them), Tools
      (`{tools, tool_choice, parallel_tool_calls}`, null without tools),
      Prompt (all of it as
      one labelled text, method 1's, for steps that are not browser chats),
      Last Message (the newest user message), Model, and Request (the body).
      The run's OpenAI Reply answers it with its Answer; a second one in the
      run only logs that it was not sent. A run that ends without one, or
      fails, answers 500 with the run's error; no answer within Timeout
      (10m, counted from the request) answers 504, and the run goes on. The
      requests to one step run one at a time, the next when the run before
      it has ended, since a browser chat answers one at a time. A run by
      hand reads text, or a request's JSON, but its OpenAI Reply fails: no
      request waits for it.
    - Settings: Host (127.0.0.1, this computer only), Port (7480; clear of
      san_remote serve 7476, the tower 7477 and san_remote_apps api 7478), Models
      (`browser-chat`), API Key (empty: none needed; set, a request needs
      `Authorization: Bearer <key>`, else 401) and Timeout. An edit of Host
      or Port starts the server again; the others change in place. A port
      in use, a bad Host or Port, or one that another workflow's OpenAI API
      step has (which starts once that one lets it go) is the step's state's
      error, and the tower goes on. Errors are OpenAI's
      `{"error": {"message", "type", "param", "code"}}`: 400 a bad body,
      401, 404 an unknown path or model, 405 a wrong method.
    - A Host other than loopback (a LAN address, 0.0.0.0) lets anyone on that
      network use the browser accounts: the log warns, the state says "open
      to the network", and Windows Firewall asks once for san_tower.exe. Set
      an API Key then. An exported workflow carries the key in its values.
    - A workflow: OpenAI API → ChatGPT Ask (its Messages from the OpenAI
      API's Messages, its Chat Link from a Browser Chat Session for method
      2, or none and Temporary Yes for method 1) → OpenAI Reply (Event from
      Done, Answer from Answer, Tool Calls from Tool Calls), with Tools from
      the OpenAI API's Tools. Ready to import in
      [examples/openai-api](examples/openai-api/README.md), with a router
      whose `model` (chatgpt, gemini, claude) picks the site.
    - Tool calls: OpenAI Reply's Tool Calls, linked to the Ask's, answers
      with those calls when there are some: the message's `content` is null
      and its `tool_calls` are `[{id: "call_<random>", type: "function",
      function: {name, arguments}}]` (arguments a JSON string),
      `finish_reason` tool_calls; streamed, each call comes whole in a chunk
      of its own (`index`, `id`, `type`, `function.name`,
      `function.arguments`), then the chunk with `finish_reason` tool_calls.
      The client runs the functions and sends their results as `tool`
      messages in its next request, which the chat gets as text. A full
      agent loop (a `get_time` and an `add` tool) worked through ChatGPT,
      Gemini and Claude, streamed or not.
    - Images in: a part's `image_url` is a `data:` URL with the image in
      base64, or an http(s) link the tower downloads (within 30 s): a png,
      jpeg, webp or gif of at most 20 MB (ChatGPT's own limit).
      Each is saved as `image-<n>.<ext>` in a folder of the request's own in
      the system's temp folder, removed when its run ends (a tower that
      dies mid-run leaves it there), and Messages carries the files'
      absolute paths as each message's `images`; a client's own `images`
      field is ignored, so it cannot name files on this computer. A bad
      image is a 400 before any run starts. The run's Request keeps the
      body with each `data:` URL's base64 left out. Images the chat makes
      do not come back. Gemini asks once per account to agree to
      "Creating content from images and files" before its first upload;
      until someone presses Agree in Gemini, its asks with images fail
      saying so.
    - Any OpenAI client talks to it with base URL `http://127.0.0.1:7480/v1`
      and any API key (or the step's):

      ```sh
      curl http://127.0.0.1:7480/v1/models
      curl http://127.0.0.1:7480/v1/chat/completions -H 'Content-Type: application/json' \
        -d '{"model": "browser-chat", "messages": [{"role": "user", "content": "Reply with the single word: pong"}]}'
      curl -N http://127.0.0.1:7480/v1/chat/completions -H 'Content-Type: application/json' \
        -d '{"stream": true, "messages": [{"role": "user", "content": "Reply with the single word: pong"}]}'
      ```

      ```python
      from openai import OpenAI
      client = OpenAI(base_url="http://127.0.0.1:7480/v1", api_key="not-needed")
      r = client.chat.completions.create(model="browser-chat", messages=[{"role": "user", "content": "hi"}])
      print(r.choices[0].message.content)
      ```
  - Remote Shell (AI; the user, 2026-10-27: "Implement
    remote_shell_protocol.md. it to be node"; `engine/remoteshell.go`) is
    the Web Machine Shell Protocol of
    [remote_shell_protocol.md](../san_remote/docs/remote_shell_protocol.md):
    a web chat on Site (ChatGPT, the default, Gemini or Claude) talks with
    the user and the machine, a bash shell on this computer, in one chat.
    Each message to the chat is a WebchatRequest and each answer a
    WebchatResponse (`protos/san/tower/v1/remote_shell.proto`), as JSON with
    the proto's field names. Message, the user's, goes first, from
    `FROM_TYPE_USER`; a new chat gets the protocol in that same message (who
    talks, the two JSON shapes, the shell and its folder). Each answer's
    `chat` fires Chat, with Reply its text, so a Telegram Send on Chat
    tells the user; its `execute` runs as Bash runs a script (in Storage's
    folder, else the data folder; Timeout, 5m, each), and its exit code,
    stdout and stderr (each 8000 characters at most, the middle left out)
    go back to the chat from `FROM_TYPE_EXECUTE`. An answer with nothing to
    execute ends the step (Done): the chat waits for the user's next
    Message, in a later run. San Remote reads the answer with the site's
    Copy button, which gives markdown, and JSON written as text does not
    come back as it was: Gemini's copy adds markdown's escapes
    (`\*\*bold\*\*`, `https\://`; 2026-10-27), and ChatGPT writes its
    backslashes doubled for markdown (`\\"$f\\"` for `\"$f\"`, which ends
    the string early; 2026-10-28). So the protocol, its reminder and the
    ask again ask for the JSON in a ```` ```json ```` code block, escaped as
    JSON only, which neither touches. The answer's first code block is read, its fences as markdown reads them (a longer fence, four backticks, around JSON whose chat holds a code block; a ``` in the one-line JSON's strings ends nothing; 2026-10-28),
    when it has one, else, or when it holds no WebchatResponse, the whole answer, from its first `{` to its last `}`. One
    that is not JSON as it is is read again with markdown's added escapes
    dropped (and a raw line break in a string escaped), then as markdown
    shows it (a backslash before punctuation dropped once). One that is
    still not a
    WebchatResponse is asked for again once, then fails the step. The chat
    is always a kept one, in one tab (the user, 2026-10-27: a tab opened
    and closed for each turn flickered): San Remote keeps the tab open on
    the chat (`idle_seconds`, its `page.Kept`), each turn and each later run
    goes on in it, and it is closed once 5 minutes go by without an ask; a
    tab the user closed is opened again by the chat's link. Chat Link goes
    on in a chat, a chat's link or a
    Browser Chat Session's, which keeps the conversation from run to run,
    and the output is the chat's link. The protocol goes only in a new
    chat's first message; in a chat that goes on, the user's Message comes
    after a one-line reminder of it (the user's choice, 2026-10-27: a chat
    picked up hours later may have drifted), while a script's result, seconds
    after the last answer, comes without one. Commands counts the scripts
    run. There is no limit on them unless Max Commands sets one (the user,
    2026-10-27: long jobs, such as making a video or setting up a project,
    take many scripts); a script asked for past it fails the step. The step
    fails too when the chat looks stuck: the same script with the same
    result 3 times in a row (a script polling something whose result
    changes goes on). A script that only prints text it holds (echo or printf of plain words, no variable, substitution, redirection or pipe) is not run and ends the chat's turn (Done): a chat with nothing left to do ran echo OK, echo Selesai, echo Siap... one after another without end (2026-10-28); the protocol and its reminder say execute is only for the machine's shell, for work the user asked for, never for conversation, which goes in chat; a command the user asked how to run themselves is explained in chat, not run (2026-10-28: "how do I preview HyperFrames" ran `npx hyperframes preview`), and a command that does not end by itself (a preview or dev server, a watcher) is started in the background, never in the foreground. The step logs, as it goes (see the Logs below), the chat's answers, each script, what it prints and how it ended; each script runs in a new bash in the storage's folder (a cd does not carry over), which the protocol tells the chat, with the Timeout. The web chat runs any script it wants with the tower's rights
    (the protocol asks it to ask the user first before what cannot be
    undone, which it may not do): give it a storage to work in.
  - Tools (`engine/tools.go`; the user, 2026-10-29: "we have Tool meta, like
    if telegram we have Telegram Tool Meta, and in ai remote shell have input
    tool ... tool meta that connected to remote shell mean remote shell can
    use that tools"). A tool step gives a tool, on a socket of its own type,
    `tool` (pink in the editor), and Remote Shell's Tools input takes any
    number of them: an input of that type keeps every link drawn into it
    (the engine gives the step the list, `execution.tools`; the editor's
    `manyLinks`), while any other input keeps one. A tool that is not linked
    does not exist for the chat. Knowledge Tool gives the knowledge of a
    Knowledge Base step, with explain (Knowledge Explain's AI block), search
    (the nodes holding every word, the first 10) and get (one doc or section
    by key: loc, keywords, summary, links and its text, up to 8,000
    characters). Telegram Tool gives a bot (Connection) and the one Chat it
    may write to, with send (plain text, split like Telegram Send's). Each
    has a Name, the tool's name for the chat (knowledge, telegram): two
    tools of one name fail the step. With tools linked, the protocol grows a
    key (the user's design, 2026-10-29): an answer's `tools` is one call,
    `{"tool_name": "knowledge", "command": "explain", "arguments":
    ["..."]}`, or null; the tower runs it and the next request carries its
    result as `tools_result`, from `FROM_TYPE_TOOLS`, or with a script's
    result from `FROM_TYPE_EXECUTE` when the answer had both
    (`remote_shell.proto`: `ToolCall`, `tools_result`). The protocol's first
    message lists the tools and their commands, and the reminder says tools
    is null when done. A call to a tool that is not there, an unknown
    command or a missing argument is answered with an error in
    `tools_result`, for the chat to correct. A tool call counts as a
    command (Commands, Max Commands), and the same call with the same
    result 3 times in a row is stuck. A chat that writes `"tools": ""`, `[]`
    or `{}`, or an argument as a string, is read as meant (`looseTools`).
    Without tools linked, the protocol is as it was.
  - More tools (`engine/toolsmore.go`; the user, 2026-10-29: "Implement all
    rest"). Most commands run the step that does the same in a workflow
    (`call.runStep`), so a tool checks and does what that step does, and
    its lines go to the AI step's log:
    - Telegram Tool, besides send: send_file and send_photo [path or link,
      caption] (Telegram Send with Media Document or Photo; a relative path
      is in the AI step's folder, a Remote Shell's storage), and read [how
      many] (its chat's latest messages the tower kept, 10 by default).
    - Workflow Tool: a workflow by its Name (names are unique and survive an
      export, ids do not; `store.GetWorkflowByName`), run [input]: its
      Manual trigger, else its first, gets the input as its payload, the run
      is recorded (trigger "tool") and the AI gets how it ended and what its
      steps logged. Its description tells the AI what the workflow is for. A
      workflow cannot be its own tool (one at a time, it would wait for
      itself).
    - WhatsApp Tool: send [text] and send_file [path, caption], to its one
      Chat (WhatsApp Send).
    - Binance Tool, read only: indicators [symbol, intervals] (Binance
      Indicators' text), candles [symbol, interval, limit] (1h and 50 by
      default), portfolio, positions [symbol], orders [symbol, open |
      history | stops]; market data from the connection's network (only
      the test network answers from this PC). No order command: orders go
      through a workflow (Workflow Tool) whose Binance Order has limits.
    - Social Tool: draft [markdown article] on Medium or LinkedIn (Site),
      through San Remote (Medium Article, LinkedIn Article); never
      published.
    - File Tool: a storage's files, read only: list [pattern] (the first
      200) and read [path] (up to 12,000 characters), inside the storage.
    - HTTP Tool: get [url], GET only, a page as text (script, style and
      markup dropped, a line per block), up to 12,000 characters; with
      Allowed set, only URLs that start with it.
  - Remote Shell's Shell (On, Off): Off gives the chat no shell, only its
    tools: the protocol (`chatProtocol`, `chatReminder`) has no execute, an
    answer is `{"chat": "...", "tools": null}`, and an execute written
    anyway is logged and not run. With no tools either, it is a plain chat
    in JSON.
  - Claude Ask (CLI) takes Tools too, natively over MCP
    (`engine/toolserver.go`, `internal/toolmcp`): the step registers its
    tools under a random token, writes a `--mcp-config` file naming the
    tower's own executable as the server (`san_tower tool-mcp --url <the
    tower> --token <token>`, a hidden command), and runs claude with
    `--allowedTools mcp__tower`; with Tools None (`--tools ""
    --strict-mcp-config`) those are all it may use. The MCP server (JSON-RPC
    over stdio) lists each tool with a command and arguments to give, and
    passes each call to the tower (`GET`/`POST /api/tools/<token>`), which
    runs it as the step's, one at a time, logging each. The token and the
    file go once claude ends. Checked with the real claude (2026-10-29,
    Haiku): it listed the tool, called it and answered from its result. Not
    with a Session ID yet (a Claude Chat Session's process outlives the
    step): the step says so and asks without them.
  - Social Status says who is signed in on a Site (ChatGPT too). Social Posts
    lists a Site's Scheduled or Published posts, or Drafts (Facebook, Medium,
    LinkedIn); Vidara lists its videos, and TikTok's scheduled posts are the
    ones still ahead in Studio's list. Last is the last scheduled one (the
    latest time) or the newest published one, or for Facebook, drafts and
    Vidara the first listed.
  - Last Scheduled Post finds a Site's (Threads, X, Facebook, Medium,
    LinkedIn or TikTok; Text is an article's title or a video's caption) scheduled
    post with the latest time and goes on by Found, or by None when
    nothing is scheduled, and then by Done either way. Post is it, Text its text, and Datetime, Date
    and Time its time as the datetime steps give it (Datetime in RFC 3339,
    local, which a post step's At takes; an At output before them, the
    user's ask, 2026-10-25). Facebook's list has no times, so there it is
    the first listed and the three are empty. For a post the day after:
    Datetime Operation (Add 1 Days) on Datetime, into the post step's At.
  - Post Count (the user, 2026-10-27: "add node for getting post count at
    input date in X"; `postcount.go`) counts a Site's (X or Threads, whose
    lists tell each post's time) posts on Date: a day in local time
    (2026-10-28, a datetime counts its day, empty is today). List is
    Both, Scheduled or Published. Count is the total, Scheduled and
    Published each list's count (empty when not counted), Posts the posts
    counted with their `list`, Date the day. Published reads the latest 100
    posts from the profile; when all 100 are on or after the day, the log
    says older ones were not counted.
  - A post brings Chrome to the front for a minute or two. A Vidara
    upload opens its tab but does not wait for Chrome to be in front: it
    goes on behind other windows, as long as the file takes.
- Shopee steps (category Shop › Shopee; `engine/shopee.go`; the user,
  2026-11-03: "Upload product shopee, delete produk shopee and up product
  shopee", then "Add node to get list product too") work on the shop in
  Shopee Seller Centre through `san_remote_apps api` (san_remote's ShopeeService,
  his choice over the Shopee Open Platform API), at the San Remote
  connection their Connection setting names:
  - **Shopee Products** lists Produk Saya, newest change first: Filter is
    the tab (All, Live, Archived, Review, Violation, Draft), Search the
    list's search box (name, SKU, id), Limit at most how many (default 50,
    up to 500), Media Yes each product's photos and video too. Products
    holds each product with its models (options, price, stock, SKU); Total
    is the tab's count, Count how many came.
  - **Shopee Upload Product** adds a product through Tambah Produk Baru
    from a product file (markdown with frontmatter: san_remote's readme,
    "Shopee"), a File or the Product text (photos by absolute paths), with
    up to 2 variations and a price, stock and SKU per combination. The
    form is read back before it is saved. Publish As Written follows the
    file (archived when it says nothing); Archived or Live overrides it.
    Rehearse Yes fills and checks the form and saves nothing. Video (an
    MP4 of 10 to 60 seconds, up to 30 MB) is the product's Video Produk,
    over the file's `video:`. ID and Link are the new product's.
  - **Shopee Delete Product** deletes a product by its id or a Seller
    Centre or shop link; a live one is archived first. It cannot be undone.
  - **Shopee Update Media** (the user, 2026-11-03: "Also replace video or
    photo in existing") replaces a product's photos (the whole gallery, one
    absolute path a line, the first the cover) and/or its video (Video, or
    Remove Video Yes), on its page in Seller Centre, saved with Update so
    the product stays live or archived as it was; Rehearse Yes saves
    nothing. Product and Before carry the photos and video after and
    before.
  - **Shopee Naikkan Produk** bumps a live product ("up product": Seller
    Centre's 5 slots, 4 hours each). Boosted fires with Until (RFC 3339)
    and Slots ("2 of 5"); a product that is not live, one on its 4-hour
    cooldown, or all slots in use fire Refused with the Reason instead
    (san_remote refuses before pressing anything), so a scheduled workflow
    goes on; Done fires either way.
- The Google Maps step (category Maps › Google Maps; `engine/gmaps.go`;
  the user, 2026-11-06: "can we remote google map ? and make it to node in
  san tower", with a point, a zoom level and a keyword, for each place's
  name, address, social media links, phone number and plus code) reads
  Google Maps through `san_remote_apps api` (san_remote's GoogleMapsService) at
  the San Remote connection its Connection setting names, in that
  connection's browser: no Places API key.
  - **Google Maps Places** searches Keyword around a point at Zoom (3 to
    21, default 15) and reads every place the list holds (Maps lists about
    120 at most) or at most Limit (1 to 500). Location Coordinates takes
    Latitude and Longitude (or both in Latitude, "-6.2, 106.816", as Maps
    copies a point); Location Plus Code takes a full plus code
    ("6P58RR48+P4"). Each place in Places has its name, category, address,
    phone (and tel), website, social links, plus code (full, and as Maps
    shows it), latitude and longitude, rating and reviews, place id and
    Maps link. Social Links From Websites (the default, the user's choice)
    also reads each place's website for the profiles it links to; Website
    Only keeps the website when it is a profile. Count is how many came,
    End Of List Yes when the list was read to its end. It reads in a
    background tab, a few seconds a place.
- The MovieMov steps (category Web › MovieMov; `engine/moviemov.go`,
  `internal/moviemov`; the user, 2026-11-08: "In tower can we have node to
  upload to this web that deployed with web_movie ?") work on a site made
  from web_movie (`php/apps/web_movie`: MovieMov at https://moviemov.id, or
  any other deploy of it) through its API (its `docs/API.md` and
  `docs/openapi.json`), as the admin of the MovieMov connection (below)
  their Connection setting names. The tower logs in itself and keeps the
  token in memory per connection and login, so a run does not log in (the
  site allows 5 logins a minute; the tower holds a sixth back itself and
  says when to try again); a token the site refuses (401) is replaced once.
  Each login is logged, never the password or the token. A field the site
  refuses (422) is named in the error: `MovieMov: embed_url: The embed url
  field must be a valid URL. (422)`. What the tower can check (required
  fields, sizes, counts, times, the thumbnail) fails the step before the
  site is called. A list input (Backup Embed URLs, Categories, Tags) is an
  object socket that is also a field: link a list to it (a movie's
  categories come back as their names), or type the items (Categories and
  Tags separated by commas or lines, players a line each), or JSON
  (`["Drama, Noir"]`); `[]` is an empty list.
  - **MovieMov Upload Movie** creates a movie: Title and Embed URL (the
    player's https link or its whole `<iframe>` code) are required; Backup
    Embed URLs (up to 5, Server 2, 3, ...), Thumbnail (a file: JPEG, PNG or
    WebP by its bytes, 2 MB at most as the site counts it, such as Video
    Thumbnail's File with Aspect 16:9 or Vidara Metadata's Thumbnail; a
    relative path is in the data folder) or Thumbnail URL, Categories (up
    to 10, unknown ones are made), Tags (up to 20, unknown ones are made
    too; both are matched by slug, so Sci Fi is the site's Sci-Fi),
    Synopsis, Release Year (1870 to 2100),
    Duration (minutes, 1 to 1440, such as Vidara Metadata's Duration
    Minutes) and Slug (empty: the site makes one from the title) are
    optional. Status Draft (the default) keeps it hidden;
    Published puts it live now, or at Publish At when that has passed;
    Scheduled puts it live by itself at Publish At, which must be to come.
    Publish At is the picker's time in WIB (`2026-11-09T20:00`), or RFC 3339
    as the Datetime steps give it, and is sent with its offset. With a
    Thumbnail file it is sent as a form (lists as `categories[]`, so a
    comma in a name stays), else as JSON. Movie is the movie as the site
    answers it (`payload.slug`, `payload.url`, `payload.thumbnail_url`,
    `payload.status`, `payload.published_at` in UTC), URL its page and
    Slug its slug.
  - Upload and Update take Status From Input (the user, 2026-11-08, for a
    Telegram Form's status question): the status is Status Value's,
    Draft, Published or Scheduled in any case. With their **Refused**
    output linked, a refusal of the fields (422) fires Refused instead of
    failing, with Reason (the site's message) and Errors (the refused
    fields' messages by field, `{"slug": "The slug has already been
    taken."}`), which a Telegram Form's Fix and Errors take to ask those
    questions again (see Telegram forms, below). Unlinked, a 422 fails the
    step as before.
  - **MovieMov Update Movie** changes the movie Slug (its slug or its
    page's link): only the fields that are typed or linked are sent; New
    Slug changes its address; a list typed as `[]` empties it. A Thumbnail
    file goes as a form to POST /movies/{slug} (PHP reads uploaded files
    on POST only), anything else as JSON to PATCH. Remove Thumbnail Yes
    takes the picture off. Status Keep (the default) leaves it as it is,
    with Publish At hidden; Draft hides it; Published puts it live (one
    already live keeps its date); Scheduled, at Publish At. Nothing to
    change fails the step. A slug the site does not have says so.
  - **MovieMov Movies** lists movies of Status (Published, Draft, Scheduled
    or All: drafts need the admin's token, which the step has) matching
    Search (titles and synopses), Category and Tags (all of up to 5; a name
    is turned into its slug, Sci Fi is sci-fi), by Sort (Created, the
    newest first, Trending, Rating, Views or Duration) and Direction
    (Default, Descending or Ascending). Pages One reads Page of Per Page
    movies (24 by default, 100 at most); All reads every page, 100 a page,
    up to Limit movies (1000 by default, 100 pages at most). Each fires
    once per movie with Item it and Slug its slug, then Done; Movies is the
    list, Count how many came and Total how many the site has.
  - **MovieMov Categories and Tags** (the user, 2026-11-08: a form's tag
    buttons from the tags already on moviemov.id) reads the site's public
    lists, without logging in: every category (`GET /categories`) and the
    tags of published movies (`GET /tags`). Order Most Used (the default)
    puts those with the most published movies first, then by name; Name
    orders them by name. Limit (default 10, 0: all) keeps that many of
    each. Categories and Tags are their names, as lists, which link
    straight into a Telegram Form's `kategori Choices` and `tag Choices`
    (Telegram forms, below); Category Items and Tag Items are the site's
    objects (`id`, `name`, `slug`, `movies_count`, `url`, a category's
    `description`). Done fires once both are read.
  - **MovieMov Delete Movie** deletes the movie Slug, with its ratings and
    its uploaded thumbnail. Deleted fires when it was deleted, Not Found
    (a warning in the log) when the site has no such movie, and Done either
    way: deleting what is already gone is not a failure, so a clean-up
    branch goes on, and Not Found can lead to a Fail Run where a wrong
    slug matters.
  - **MovieMov Reports** lists the movies whose players visitors reported
    broken ("Video tidak bisa diputar?"), most reported first: each with
    `movie.slug`, `movie.title`, `open_reports`, `servers` (reports per
    player, "1" being Embed URL), `reasons` (not_loading, wrong_video,
    bad_quality, other) and `latest_at`. Each fires once per movie with
    Item it and Slug its movie's slug, then Done; Reports is the list and
    Count how many movies.
  - **MovieMov Resolve Report** marks every open report of the movie Slug
    (such as MovieMov Reports' Slug in its Each) fixed; Resolved is how
    many there were, 0 when none was open.
- Telegram steps work as a bot, through the Telegram Bot connection their
  Connection setting names (the Bot API, over plain net/http,
  `internal/telegram`):
  - Telegram Message (Messengers › Telegram, a trigger) starts a run for each message the bot
    gets, in any chat or in the one its Chat names (a chat's id or
    @username). Message is the message as Telegram sent it (`payload.text`,
    `payload.chat.id`, `payload.from.username`), Text its text (or a
    photo's caption), Chat its chat's id, which a Telegram Send can take to
    reply. A run's trigger reads "telegram, chat @heri, message 1010".
  - Telegram Send (Messengers › Telegram) sends Text to Chat (a chat's id, a
    group's such as -1001234567890, or a channel's @username), Plain, HTML
    or Markdown, as a reply when Reply To has a message id. Message is the
    message sent.
  - Long Text (2026-10-28: a web chat's long answer made Telegram refuse a
    message, "message is too long"; the user asked for it as a choice):
    Split, the default, sends a Text over a message's 4096 characters as
    several messages of at most 4000, counted as Telegram counts (UTF-16,
    an emoji two), each ending between lines (a longer line between words,
    a longer word anywhere), each formatted on its own, only the first a
    reply; the step logs how many, and Message is the last. Fail sends it
    whole, and Telegram refuses it. A Media caption is never split.
  - Markdown (2026-10-26, after Telegram refused a Claude answer with
    "can't parse entities") is Markdown as people and Claude write it
    (`**bold**`, `` `code` `` in bold, lists, fenced code, links), turned
    into Telegram's HTML by `telegram.MarkdownHTML`: bold, italic, strike,
    code, code blocks, quotes and http(s) links as tags, headings bold,
    lists with • or their numbers, the rest as escaped text. Telegram's own
    "Markdown" parse mode reads only its old dialect (`*bold*`, nothing
    nested) and refuses the whole message otherwise. When Telegram still
    cannot read a message's formatting (HTML typed by hand, too), the step
    sends the text as it is, without parse_mode, and logs a warning.
  - Its Media (the user's ask, 2026-10-25) sends a Photo, Video, Audio,
    Voice, Document or Animation instead, with Text as its caption
    (optional, up to 1024 characters). The File input, shown once Media is
    not None, is one of: an http(s) link, which Telegram downloads (up to
    5 MB for a photo, 20 MB otherwise); a file on this computer, absolute
    or in the tower's data folder, uploaded as multipart/form-data and
    streamed (up to 10 MB for a photo, 50 MB otherwise, checked before
    the upload); or, when no such file is there, the file_id of a file
    Telegram has, such as a received photo's (`payload.photo`).
  - A send is tried up to three times (the user's ask, 2026-10-25, after
    one over IPv6 got no answer: `wsarecv ... did not properly respond`),
    2 s and then 5 s apart (`telegram.DefaultRetry`), when another try may
    get through: no answer (the next tries reach Telegram over IPv4, since
    a path that breaks mid-call is often IPv6's), Telegram failing itself
    (5xx), or 429 Too Many Requests (after its `retry_after`, up to 30 s).
    A mistake (chat not found, bad request) is not tried again, and a
    media file is uploaded afresh each try. Each new try is a warning line
    in the run ("try 2 in 2s, after: ... (now over IPv4)"). A send whose
    answer was lost after Telegram took it is sent twice: the Bot API has
    no way to tell.
  - Telegram Messages (Messengers › Telegram) lists the newest messages the bot
    got, in every chat or in Chat; Last is the newest. The Bot API cannot
    read a chat's history, so these are the messages the tower kept: what
    the bot received since its connection was made, the newest 1000 per
    connection.
  - The tower reads each bot connection's updates all the time it runs,
    used by a workflow or not (getUpdates, long polling, 50 s at a time),
    keeps each message, then starts the runs; an update is confirmed once
    that is done. Telegram keeps a bot's updates for 24 hours, so messages
    sent while the tower is stopped run when it is back, if within a day;
    one sent again after a restart is kept and run once. A bot has one
    reader: another program reading the same bot, or a webhook set on it,
    makes Telegram answer 409 Conflict, which the trigger's state shows. In
    a group the bot gets every message only with its privacy mode off
    (@BotFather, /setprivacy); otherwise commands, replies and mentions.
    With Allowed Users on the connection (Connections, below), only those
    people's messages start Telegram Message runs (and a channel's posts,
    which have no person); someone else writing to the bot in a private
    chat is told their id. With the list empty, every message runs, as
    before the list.
- Telegram forms (the user, 2026-11-08: fill in data through a Telegram
  chat so a workflow can use it, such as uploading a movie to MovieMov,
  without opening the tower or the site; `engine/telegramform.go`,
  `engine/telegramformtalk.go`, the design in `docs/telegram-forms.md`,
  an example in `examples/telegram-moviemov`). Three steps in
  Messengers › Telegram, on a Telegram Bot connection with **Allowed
  Users**:
  - **Telegram Command** (a trigger) has Commands, a table of Command
    (`upload`, a to z, 0 to 9 and _, up to 32) and Description: each
    command is an output of its own (`/upload`) that fires when a listed
    person sends it, as `/upload`, `/upload@thebot` or with text after it;
    Text is that text (`/hapus night-train` gives `night-train`), Chat and
    User who sent it, Command the command, Message the message. The
    commands of the active workflows' Command steps, with their
    descriptions and `/cancel` ("Batalkan form yang sedang diisi"), are the
    bot's / menu (setMyCommands, set again only when they change). A run's
    trigger reads "telegram, chat @heri, /upload".
  - **Telegram Menu** sends Text to Chat with Buttons, a table of Button
    (the label) and Command (`upload`, or `hapus night-train` with its
    text), Per Row 2 (or 1, 3) to a row. A tap is as if the person sent
    the command: it starts that command's output of the Telegram Command
    trigger, so the button and the command lead to the same steps, built
    once (link Command's `/start` to the menu, and `/upload` to the form).
    The tap is answered (answerCallbackQuery) and the menu message shows
    the pick ("MovieMov: mau ngapain?\n\n→ Upload film"), without buttons.
    Done fires once it is sent; Message is the message.
  - **Telegram Form** asks User (the Command's User; empty: Chat's, for a
    private chat) in Chat its Questions, one by one, and gives each answer
    as an output of the question's name. Questions is a table, edited
    row by row on the step (Edit): Name (the output: letters, digits and
    _, not one of the form's own outputs), Question (what the bot asks),
    Type, Required (Yes; No gets a **Lewati** button), Default (a button,
    "Pakai Draft"), Choices, Custom, Min, Max, Starts With, File Types and
    Field (below). The types, their checks and outputs:
    - Text (Min and Max characters, Starts With) and Number (Min, Max; a
      comma is a decimal point: "1,5" is 1.5), text outputs.
    - Link (http or https, Max characters, Starts With: "Link harus
      diawali https://") and Link or Iframe (an https link or a whole
      `<iframe>` code, as MovieMov's Embed URL takes).
    - Choice (a button per choice, or the choice typed in any case) and
      Multiple Choice (buttons that tick ✅, then **Selesai**; Min and
      Max items; an object output, the list of picks). Their buttons are
      Choices, then the names that a list linked to the question's own
      input `<name> Choices` brings (`kategori Choices`: a list, or text
      by commas or lines, such as MovieMov Categories and Tags'
      Categories), each once by slug (`sci fi` is `Sci-Fi`), 60 at most.
      Renaming the question moves that input's link; Choices may be left
      empty when the input gives them. **Custom** Yes (the user,
      2026-11-08: "In ask category can it optional to send custom text and
      create automatically") also takes names typed, each up to 50
      characters (MovieMov's most for a tag):
      - Multiple Choice ("(pilih satu atau lebih, atau ketik sendiri
        dipisah koma, lalu Selesai)"): a message of names, by commas or
        lines, ticks them, a choice by its slug in any case and any other
        name as a ✅ button of its own, which unticks like the others; empty
        ones are left out and a name given twice is one, as first spelt.
        Max counts every tick ("Maksimal 10 (sudah 9 dipilih)."), a name too
        long is said ("Maksimal 50 karakter per nama (ini 61: …)."). Typing
        does not end the question: Selesai, tapped or typed, does. The
        output lists the picks as the buttons go, the choices first, then
        the names typed. Ubah and a refusal (Fix) ask it again with the
        picks still ticked; a typed name left unticked is dropped once the
        question is sent again.
      - Choice ("(pilih atau ketik sendiri)"): a text typed is the answer,
        a choice's own spelling when it is one by its slug.
      - A Default or Prefill may be a name that is none of the choices.
        MovieMov makes the categories and tags it does not have, by slug,
        so Custom pairs with MovieMov Upload Movie's Categories and Tags.
      - A question with no buttons at all is typed only with Custom
        ("(ketik sendiri, dipisah koma, lalu Selesai)" for a multiple
        choice) and fails the step without it, saying so. Custom No (the
        default) is as before: a typed choice must be a button's ("Pilih
        dari tombol: Draft, Published").
    - List: items typed, separated by commas or lines, each once (Min,
      Max items; an object output), as MovieMov's Tags take.
    - Yes/No: buttons **Ya** and **Tidak**, or typed (ya, iya, y, yes, ok, oke;
      tidak, t, gak, nggak, enggak, no, n); the output is `Yes` or `No` (a Prefix Filter
      on Yes branches on it).
    - Photo: a Telegram photo, or an image sent as a file (jpg, png, webp
      or gif by its bytes) for full quality; Max MB (default 10). File:
      any file, File Types (`pdf, docx`) and Max MB (default 20; a bot can
      fetch at most 20 MB). Both are downloaded (getFile) into the run's
      own folder (`<data>/tmp/run-<id>-…`), removed when the run ends; the
      output is the file's path, so a thumbnail links straight into
      MovieMov Upload Movie's Thumbnail, or into Vidara Metadata's Own
      Thumbnail, which gives the Vidara video's own when it was skipped.
    - Date (2026-11-09, 9/11/2026, 9-11-2026, 9 Nov 2026, 17 Agustus 2026)
      and Date Time (the same with a time: 20:00, 20.00, "jam 20.30", "pukul
      07:05 WIB"; or RFC 3339), read in WIB: a date outputs `2026-11-09`, a
      date time RFC 3339 with +07:00, as MovieMov's Publish At takes.
    A wrong answer is asked again, the reason first ("Maksimal 40 karakter
    (ini 41).", "Harus angka, misalnya 2024.", "Pilih dari tombol: Draft,
    Published", "Foto maksimal 2 MB (ini 2.5 MB).", "File ini bukan gambar
    (jpg, png, webp atau gif).", "Tanggal tidak terbaca. Contoh: 2026-11-09
    atau 9/11/2026."). Prefill (link the Command's Text) answers the first
    question (`/hapus night-train`), or several when it is JSON by name (a
    list as text or a JSON list).
    After the last question the bot sends "Cek dulu ya:" with each answer
    (its question's name as a label, a file as its name and size) and
    **Kirim**, **Ubah** and **Batal**: Kirim fires Done with the outputs
    and Answers (all of them, by name); Ubah asks "Mau ubah yang mana?" with
    a button per question, asks that one again and shows the summary
    again; Batal and `/cancel`, at any time, say "Dibatalkan" and fire
    Cancelled. No answer within Timeout (default 10m, 10s to 24h) says
    "Waktu habis, form dibatalkan" and fires Timed Out. Each pick edits
    its message to show it ("→ Drama, Thriller") and drops its buttons.
  - A site's refusal goes back to the form: link MovieMov Upload Movie's
    Refused to the form's **Fix** and its Errors to the form's **Errors**.
    Each question's Field names the site's fields it is sent as (`title,
    slug` for a title the slug is made from; `embed_url`; `categories`,
    which also takes `categories.0`; empty: the question's name). The form
    says "Ditolak: The slug has already been taken." and asks that
    question again (the other answers it keeps), then fires Done again,
    without a second summary, so the upload is tried again. A refusal of
    no question's field is shown ("Ditolak: …") with the summary, to
    change any answer (Ubah) and Kirim again. After Tries
    (default 3) refusals it says "Masih ditolak setelah 3 kali coba: …
    Form dibatalkan." and fails the step.
  - Who: only the bot connection's Allowed Users (the user's answer "a").
    Someone else who sends a command, taps a menu or writes to the bot in
    a private chat is told "Maaf, tidak punya akses (ID kamu: 777)" (a
    tap's answer shows it), to copy the id into the list; nothing runs.
    In a group, other people's plain messages get no answer. **An empty
    list** keeps old workflows working: the Telegram Message trigger takes
    every message, as before; Telegram Command refuses every command (its
    trigger state says why, "Allowed Users is empty on the bot
    connection…"), and Telegram Menu and Form fail, saying so, since a
    form that anyone could fill is not what the user asked for.
  - Routing: a person (bot, chat and user) has at most one open form. While
    it is open their messages and taps go to it, not to new runs; other
    people and other chats work as usual, and their commands start runs
    of their own. A command sent during a form (or a menu tap) asks "Form
    yang tadi belum selesai. Batalkan dan mulai baru?" with Ya (the form
    is cancelled, "Dibatalkan", and the command runs) and Tidak ("Oke,
    lanjut.", and the question is asked again). A form's buttons carry
    `f:<run>:<step>:<n>:` and an action in callback_data (the run and a
    form count in base 36, the step id's first 8 characters: well within
    Telegram's 64 bytes): a tap on a button of a form
    that has ended is answered "Form ini sudah selesai", its buttons
    removed, and nothing runs; another person's tap on it, "Form ini bukan
    untukmu". getUpdates asks for callback_query besides message and
    channel_post, so the Telegram Message trigger is as it was.
  - A stop of the tower during a form loses the form (its run is
    interrupted, as every run is). Each open form is a row in the store
    (TelegramConversation), removed when it ends; the rows left at start
    are forms the stop cut off, and the bot tells each chat "Maaf, form
    terputus, silakan mulai lagi".
  - A step can wait like this because a form's run blocks in the form
    step until it ends, as OpenAI Reply waits for its request: the poller
    hands that person's updates to the form (`tgConv`), not to triggers.
- Telegram account steps (the user, 2026-10-27: "In telegram add node
  create bot, delete bot, create group, delete group, add user to group,
  remove user to group", then "We use San remote, not telegram API") work
  as your own Telegram account, in Telegram Web in your browser, through
  the San Remote connection their Connection setting names
  (`san.remote.telegram.v1.TelegramService`, `engine/telegramweb.go`; the
  steps themselves are San Remote's `sites/telegram`). Each brings
  Chrome to the front with a tab of its own for a minute or so: Telegram
  Web does not start in a hidden tab. All in Messengers › Telegram:
  - Telegram Create Bot asks @BotFather for a new bot with Name and
    Username (ending in bot) and adds it as a Telegram Bot connection named
    after the bot (the user's choice), or after the bot and its @username
    when that name is taken, so Telegram Message and Telegram Send can use
    it at once (its poller starts as on the Connections page). Bot is the
    bot without its token, Username and Link (t.me) its own, Connection ID
    the new connection's id. The token goes into the connection only, never
    into an output, which a run keeps and shows. @BotFather's refusal (a
    username taken) fails the step with what it said.
  - Telegram Delete Bot deletes one of your bots through @BotFather
    (/deletebot, with its confirmation). It cannot be undone. The bot's
    connection stays, and no longer works.
  - Telegram Create Group makes a group titled Title with no other members
    yet. Group ID is its chat id (-5012345678), which a basic group shares
    with the Bot API, so a Telegram Send can post to it once its bot is a
    member.
  - Telegram Delete Group deletes one of your groups for all its members
    (its menu's Delete Group, with "Delete for all members"). Group is its
    id, or its title when only one of your groups has it. A group you do
    not own is refused, never left. It cannot be undone.
  - Telegram Add Member and Telegram Remove Member add a user to one of
    your groups, or remove one, by username (User, with or without the @);
    Group as for Delete Group. A user already in the group is left as they
    are; one whose privacy settings keep them out of groups, or who is not
    a member to remove, fails the step.
- Tower Chat steps (Messengers › Tower Chat; `engine/towerchat.go`; the
  user, 2026-10-28: "after menu home, create menu chat. and we have node
  Tower Chat") talk with the Chat page (see Chat below), as the Telegram
  steps talk with a bot (the user's choice: a trigger and a send):
  - Tower Chat (a trigger) starts a run for each message sent, on the Chat
    page, in a chat with its workflow, while the workflow is switched on.
    Message is the message (`id`, `chat`, `chat_name`, `from`, `text`,
    `at`), Text its text, Chat its chat's id, which a Tower Chat Send takes
    to answer. A run's trigger reads "chat Dev, message 12"; one by hand
    with text is a message of that text in no chat.
  - Tower Chat Send sends Text to Chat: a chat's id (a Tower Chat's Chat) or
    its name (case aside, when only one chat has it), so a Schedule
    workflow can post in a chat too. Format is Markdown (the default),
    which the page shows formatted (headings, lists, code, tables, links),
    or Plain. A text over 64K characters is cut, saying so. Message is the
    message sent; a run may send several.
- WhatsApp steps (the user, 2026-10-26: WhatsApp like Telegram, with
  `go.mau.fi/whatsmeow`) work as the WhatsApp account of the WhatsApp
  connection their Connection setting names, which is a device linked to
  the account, as WhatsApp Web is (`internal/whatsapp`, `engine/whatsapp.go`):
  - The connection is made by linking, never typed in (the user: scan the
    QR code, and connected first): the Connections page's New connection,
    type WhatsApp, a Storage (required), Link with QR code, calls
    ConnectionService's PairWhatsApp, a server stream. It sends a QR code (the code, and a 320 px PNG made by
    `skip2/go-qrcode`) every 20 s or so; the user scans one with the phone
    (WhatsApp › Settings › Linked devices › Link a device); once the device
    is linked and then connected (whatsmeow logs in again after the link),
    the connection is created, with the device's JID, the account's number,
    its name and the storage, and the stream ends with it. A storage
    missing or gone, or a name in use, fails before the first code. Closing the dialog ends the stream, which stops the
    linking and keeps nothing. Editing renames it; another account is
    another connection. Deleting it logs the device out first, so the phone
    drops it from Linked devices (a device that cannot connect is only
    forgotten here).
  - Each connection's device keys are in a database file of its own in
    the folder of its storage (the user, 2026-10-26: a base storage from
    those registered, required), never in tower.db or an export: named by
    the SHA-256 of the connection's name as it was made, in hex, with .db
    (`whatsapp.FileName`; the user, 2026-10-26), and saved in the
    connection's settings (`database`), so a rename keeps it. Only a
    WhatsApp connection's name can change (UpdateConnection keeps its
    settings), and the store takes only such a file name, never a path out
    of the storage. It is whatsmeow's sqlstore on the same pure-Go SQLite
    (`glebarez/go-sqlite`). `engine.WhatsAppStores` opens each file once,
    when first needed (making the folder), and closes them after the
    engine; a linking that fails removes the file it made, and deleting the
    connection deletes it (with its -wal and -shm). A file that is gone is
    not made again empty: the trigger's state says to link again. The
    storage is looked up at each connect, so one that is gone shows as the
    trigger's state until it is back. The tower keeps each WhatsApp connection's device
    connected all the time it runs, used by a workflow or not, as a Telegram
    bot's poller; whatsmeow connects again by itself when the connection
    drops, and a first connect that fails is tried again after 1 s doubling
    to 30 s. Test says whether it is connected. When the phone logs the
    device out, the state says so: delete the connection and link again.
  - WhatsApp Message (Messengers › WhatsApp, a trigger) starts a run for each message the account
    gets, in any chat or the one Chat names: a phone number with its
    country code (any spaces, +, - or dots aside), which takes the chat
    with that number and that number's messages in groups, or a chat's JID
    (a group's ends in @g.us). From says whose: Others (the default),
    Others and me, or Me: yours are those you send from the phone or
    another device, such as in the chat with yourself; the messages the
    tower sent never start runs (it remembers the last 500 it sent), and a
    message that comes twice runs once. Message is all of it (`id`, `chat`,
    `sender`, `phone`, `name`, `text`, `type`, `from_me`, `is_group`,
    `time`), Text its text or a photo's, video's or document's caption,
    Chat where to reply, Phone and Name the sender's number and own name.
    Reactions and protocol messages start nothing. A run's trigger reads
    "whatsapp, chat +628123456789, message 3EB0...". Messages that came
    while the tower was stopped arrive when it connects again.
  - WhatsApp Send (Messengers › WhatsApp) sends Text to Chat, a phone number
    with its country code or a JID (a WhatsApp Message's Chat, to reply);
    Message ID is the sent message's. With File (the user, 2026-10-27: a
    zip of the tower's build to a friend), a file on this computer,
    absolute or in the tower's data folder, up to 500 MB, goes as a
    document with Text as its caption (`whatsapp.Conn.SendFile`: encrypted
    and uploaded through a temporary file, not held in memory; its MIME
    type by its extension).
  - WhatsApp does not allow unofficial programs and may ban an account that
    uses one: the dialog says so; a number you can risk is safer.
- Runs go on in the background under the engine's own context, so a step
  that takes minutes is not cut off by whatever started it; stopping the
  tower cuts them short and records them as interrupted.
- By hand: RunWorkflow (the editor's Run) gives a trigger step data and
  waits for the run.
- From triggers: a workflow switched on (SetWorkflowActive) makes each of
  its Topic Event steps a pull subscriber, `workflow-<id>-<step id>`, on its
  topic in the broker the tower uses, and the engine keeps a Subscribe
  stream open for each: to the tower's own address when the broker is
  inside it, or straight to the separate server, which so needs no way back
  to the tower (the tower only listens on loopback). An event is acked once
  its run is recorded as started, and the run follows; a failed run is
  still a done event. An event for a workflow or step that is gone or
  switched off is acked and skipped. Only a failure to record the run, or a
  tower that is stopping, leaves it unacked: the stream ends, is opened
  again after a wait (1 s doubling to 30 s), and the broker sends the event
  again. The subscribers live in the broker, so events that come while the
  tower is down run once it is back. The triggers follow every save of an
  active workflow, are rebuilt on start and when the tower switches
  brokers, and say whether they listen (Workflow.triggers: "topic orders
  does not exist", "not connected to the broker: ...").
- Topic Event's Ack says when its events are acked (the user, 2026-11-08,
  for upload twitter to vidara: the events waiting stay in the topic
  instead of becoming runs that wait; `engine/topicack.go`):
  - On Start (the default, and what a step saved before it had) is as
    above: an event is acked once its run is recorded, so the broker sends
    the next at once and the runs go side by side.
  - After Run: the trigger's stream takes one event, runs the workflow on
    it there, and acks it when the run ends, succeeded or failed, or
    earlier at an Ack step. San Message holds one unacked event per pull
    stream and one stream per subscriber, so the next event stays in the
    topic (its backlog) until then, not as a run: one run at a time per
    trigger, in the topic's order. A tower that stops during the run leaves
    its event unacked: the run is Interrupted, and the broker sends the
    event again after the restart, which runs it as a new run whose trigger
    ends "(again: the tower stopped before it was done)". An event sent
    again while the tower still runs, after its run ended (its ack late or
    lost), is acked without a run: the tower remembers each trigger's last
    16 events.
  - Ack Time is how long the broker waits for the ack before it sends the
    event again (the stream's `Hello.ack_timeout_seconds`), in the Wait
    step's format ("30s", "6h", "1d"): empty is the broker's own 30 s for
    On Start and 6 h for After Run, and it is at most 24 h, the broker's
    limit. A run longer than its Ack Time gets its event sent again: the
    tower acks that copy without running it, unless it restarted in
    between; after its tries (10 by default) the broker gives up on the
    event and sends the next, which waits in the stream until the run
    ends. A trigger with an Ack or Ack
    Time it cannot take does not listen, and says why (`Ack Time "2 days":
    give a time such as "30s", "6h" or "1d", at most 24h`). An After Run
    trigger's state reads "topic jobs, ack after run (6h)".
  - Changing Ack or Ack Time on an active workflow opens the trigger's
    stream again. A run going on ends on the old stream, which stays open
    until its event is acked, and the new one opens only then (the trigger
    says "waiting for the run going on to end: it started before the
    trigger changed" meanwhile), so the event is not run twice.
  - With One run at a time (below), an After Run trigger's events do not
    go through the workflow's queue too, where they would wait twice. Every
    run of a one-at-a-time workflow takes the workflow's turn before it
    runs, the queue's and the After Run trigger's alike, in the order they
    asked for it: a manual run or a Telegram message that comes during a
    topic run waits in the queue, the topic's next event waits for the
    queue's run going on, and two runs of the workflow never overlap. The
    time an event waits for its turn counts toward its Ack Time.
  - Runs in progress (GetStatus's `runs_in_progress`, which Restart and
    `dev --watch` wait on) count an After Run trigger's run going on, not
    the events waiting in its topic. The next event follows an ack within
    moments, so with a backlog a rebuild seldom finds no run in progress; a
    forced restart cuts only the run going on, whose event comes again.
- Folder Watch and File Watch (Trigger; `watch.go`; the user, 2026-10-27:
  "add node that can watch file add, edited, deleted in folder and
  subfolder with base storage. And add node file watch too") start a run
  for each file added, changed or deleted: Folder Watch in Folder of its
  Storage (the whole storage when empty) and every folder under it, folders
  made later too (their files count as added); File Watch for File in its
  Storage. A file's events (fsnotify) count once the file has been quiet
  for 2 s, so a copy or a save in parts is one run; a file that came and
  went in that time is none, and one replaced by a save is changed. Folders
  themselves are not told. The run's outputs are Path (in the storage, with
  /), Absolute Path, Change (added, changed or deleted), and Event with
  Added, Changed or Deleted fired; its trigger reads "folder watch, added
  inbox/a.mp4". A watch works only while its workflow is switched on, and
  says so in the editor ("folder Videos/inbox", or why not: no storage, a
  path outside it, a folder that is not there). Changes made while the
  tower is stopped are not told afterwards. A workflow that writes into the
  folder it watches starts itself again.
- Schedule steps of a workflow switched on are timers in the engine
  (`schedule.go`), with no broker. Every is a time between runs, a Go
  duration that may start with days ("5m", "90m", "1d", "7d"), at whole
  multiples of it in local time whenever the tower started (one that
  divides a day from midnight: "5m" at :00, :05, ...; whole days at
  midnight, "7d" on Mondays); or a cron line in local time (robfig/cron:
  five fields, "0 9 * * *", "*/15 9-17 * * 1-5", or "@daily", "@hourly").
  Runs are at least a minute apart. Payload is the time the run was due,
  `{"time": "2026-10-25T09:00:00+07:00"}` (now, when run by hand), and the
  run's trigger reads "schedule, every 5m". A time missed while the tower
  was stopped, or the computer slept, is skipped, not made up; a time that
  comes while the run before it is still going is skipped too, so a post
  slower than its Every is not made twice at once. An edit that keeps
  Every keeps the timer; the step's state says when it runs next
  (TriggerState.next) or why it cannot ("Every \"soon\": give a time between
  runs ...").
- Every run is kept with what each step did (its error, the event outputs
  it fired, its log lines, its data outputs as google.protobuf.Any): the
  newest 100 per workflow. A run still going when the tower stops is
  marked interrupted on the next start.
- What a run keeps is bounded (the user, 2026-10-27: "what if log contain
  many log"; `store/runlimit.go`), so neither tower.db nor the pages that
  show runs grow without end, however much a step logs (a loop, a long
  Claude session) or outputs (a whole file or page). The run itself has it
  all; what is stored is cut, with a note saying what was left out: a log
  line to 2000 characters, a step's lines to its last 500, an output to
  64 KB (a text keeps its start, any other value becomes a note), a run's
  steps to 2 MB in all (the steps after keep only their errors and what
  they fired). Each run also stores its summary (`RunSummary`): its last
  20 lines, each cut to 300 characters, and how many came before. The Logs
  pages, which ask every 2 s for up to 200 runs, get the summaries
  (`Run.more_logs` the count left out) and never read the steps; opening a
  run (GetRun) shows them. A run stored before summaries gets its summary
  the first time a list reads it.
- A running run's lines show as they come (the user, 2026-10-27: "When
  remote shell node execute command, can it log streamed to frontend log";
  `engine/live.go`). A run's steps are stored only when it ends, so a
  step that works long logs with `call.log` as well, which passes each line
  on at once (`Env.Live`): the engine keeps a running run's last 20 lines
  in memory, and the Logs pages get them, with the count before them, as
  the run's summary until it ends and its record has them. Remote Shell
  logs this way: the web chat's answers, each script, each line the script
  prints to stdout or stderr (debug; a `\r` ends a line, so a progress bar
  shows as it moves), and how it ended. A step logging without end keeps
  its last 500 lines as it runs, with a first line counting the ones that
  went. Opening a running run shows nothing yet.
- The pages that ask again and again (the Logs, the editor's Runs, the
  Browser Remote Server page) ask nothing while their browser tab is hidden,
  and again as soon as it is shown, and never twice at once
  (`usePoll`, `src/poll.ts`). The Logs keep a run that did not change as
  it was drawn.
- A description (the user, 2026-10-27), up to 2000 characters, says what
  a workflow is for: given when it is made (CreateWorkflow), shown under
  its name in the list and in the editor, edited in its settings (the
  pencil in the editor, Settings in the list's menu), found by the search
  as the name is, and carried by an export. Workflow.description is
  optional: UpdateWorkflow replaces it when it is sent and keeps it when
  not, as the editor's saves of the graph do.
- One run at a time (the user, 2026-10-27: X links sent to Underground
  Flow in a burst ran together, fought over the browser, scheduled their
  posts for the same minute, and failed together), a workflow setting
  beside the name and description (Workflow.one_at_a_time, optional as the
  description is, carried by an export). Its queue is in the message
  broker (the user: "I need undercover flow use our message broker";
  `engine/queue.go`):
  - Each run is published, as its event came, to the workflow's topic
    `tower-queue-<id>`, and waits as Running. The workflow's queue reader,
    the pull subscriber of that topic, takes the runs one at a time and
    runs each to its end before it takes the next. A run that waited a
    second or more says so in its trigger's log.
  - A run's event is acked when the run ends, succeeded or failed, or
    earlier by an Ack step. One not acked stays in the broker: after a
    restart it runs again as a new run, its trigger ending "(again: the
    tower stopped before it was done)". Put Ack after the step that must
    not happen twice (Underground Flow: after X Post); a run that ran to
    its end but whose ack was lost is not run twice.
  - The reader's stream asks San Message to hold each event for up to 6
    hours (Hello.ack_timeout_seconds); the broker's loop does not wait for
    a pull stream's ack, so a run of minutes holds up no other subscriber.
  - A run that cannot join its queue (the broker does not answer) is
    recorded as failed. Switching the setting off leaves a queue that
    still holds runs being read until it is empty; deleting the workflow
    deletes its queue. Runs of other workflows are not held up.
  - A Topic Event trigger with Ack After Run runs its events on its own
    stream, not through the queue; the queue's runs and its runs take the
    workflow's turn, so they never overlap (see Topic Event's Ack above).
  - Queue Progress (Data; the user, 2026-10-29: "add progress state node,
    so underground flow can chat me 1/2 completed"; `engine/progress.go`,
    `store.RunBatch`) says how far the run's batch has got: the runs of
    the workflow each started (queued) before the one before it ended, so
    a batch starts again once the queue has emptied, and a run the tower
    stopped ends one. Done counts this run and those of the batch that
    ended before it (failed or not), Total adds the runs still waiting,
    Left is those, and Text is Done/Total, such as 1/2. It counts this run
    as done, so it goes where the run's work is over: Underground Flow
    sends "1/2 completed" after its last step, or "1/2 completed (this one
    failed)" before Fail. It reads the runs' records, so it holds after a
    restart.
- Folders (the user, 2026-10-27: "In workflow, add folder like. So I can
  manage workflow easily"; `store/folder.go`): a workflow is in one folder
  or at the top, and folders nest (WorkflowService's ListFolders,
  CreateFolder, UpdateFolder, DeleteFolder, MoveWorkflows; ListWorkflows
  lists one folder's workflows, or with all_folders every folder's, as a
  search does). A folder's name is unique in the folder it is in, ignoring
  case; a folder cannot go into itself or a folder inside it. Deleting a
  folder deletes no workflow: what was in it moves up to its parent (a
  folder named like one there gets " (2)"). Workflow names stay unique
  across folders. The Workflow page shows one folder (`?folder=<id>`), its
  folders first with how much is in each, under a breadcrumb back to the
  top; New workflow and New folder make them there; a row's menu has Move
  to..., and a workflow dragged onto a folder, or onto a folder of the
  breadcrumb, moves there. A search looks in every folder and shows each
  workflow's folder. The editor's back link returns to the workflow's
  folder. An export does not carry folders yet: imported workflows land at
  the top.
- Export and import (the user's ask, 2026-10-26; `internal/server/transfer.go`):
  ExportWorkflows writes some workflows, or all, to a file for
  ImportWorkflows, here or in another tower: a `WorkflowFile` as JSON
  (`format` "san_tower.workflows", `version` 1, `exported_at`, `tower`,
  and each workflow's name, steps with their places and values, and
  links), indented two spaces (protojson varies its spacing, so it is
  indented again). Runs and whether a workflow is on stay behind. A step's
  Connection and Storage (the settings whose kind says `connection_type`
  or `storage`) go into the file's `connections` and `storages` with only
  a name and a connection's type, by their id here: never their settings,
  so a bot's token never leaves the tower. One workflow is
  `<name>.workflow.json`, several `san_tower-workflows-2026-10-26.json`.
  ImportWorkflows creates the file's workflows switched off, a name in use
  getting " (2)", " (3)"...; each Connection becomes this tower's of the
  same name (case aside) and type, else the only one of that type, else
  nothing to pick; each Storage the one of the same name, else nothing
  (a storage is a folder: never guessed). The notes say what did not carry
  over as it was (a name taken, a connection matched otherwise or missing,
  a storage missing, a kind of step this tower does not have). A file of
  another format, a newer version or no workflows is refused, and a
  workflow that cannot be saved (e.g. two steps with one id) takes back
  the ones made before it, so a refused file leaves nothing.
  [examples/](examples/README.md) holds such files, made by exporting.

## Chat

The Chat page, after Home in the menu (the user, 2026-10-28), is the tower's
own chat, kept in `tower.db` (`store/towerchat.go`). A chat talks with one
workflow (the user's choice), picked when it is made among those with a
Tower Chat step (ChatService's ListChatWorkflows), and named after it unless
named otherwise:
- What the user sends (SendChatMessage) is kept and starts a run of each of
  the workflow's Tower Chat steps; the workflow answers with Tower Chat Send
  steps. A workflow switched off, gone, or without a Tower Chat step takes
  nothing (FailedPrecondition, and nothing is kept): the page says so
  instead of the box to write in, and the chat's header has the workflow's
  On/Off switch.
- The page asks every second, while its tab is shown, for the messages
  after its newest (ListChatMessages' `after_id`) and how the runs of the
  user's messages still going are doing (`watch_runs`): under each message,
  Running with the last line its steps logged as they went (the Logs' live
  lines), or Failed with the error and a link to the workflow's Runs. A run
  that succeeded shows nothing: its answer is in the chat.
- A chat keeps its newest 2000 messages; the page shows the newest 100 and
  Older messages pages back. The chats are listed with the newest message
  first; Rename and Delete are in a chat's menu. Deleting a workflow deletes
  its chats.

## Connections

A connection is how workflow steps reach another program, managed on the
Connections page (ConnectionService), with a tab per type after All (the
user, 2026-10-28), and kept in `tower.db`: a name (unique,
ignoring case), a type, and the type's settings (ConnectionSettings, one
field per type, stored as protojson). A step picks one in a setting with a
connection type; its value is the connection's id, and a step whose
connection is gone fails, saying so.

- **San Remote**: the URL of `san_remote_apps api` (default
  http://127.0.0.1:7478; golang/apps/san_remote_apps), which posts through the
  user's own browser and needs `san_remote serve`. Test (TestConnection)
  lists the browsers attached behind it, without opening anything in them.
  Browser (the user, 2026-11-03: "Is San Tower accomodating that ?") picks
  the attached browser the connection's steps drive, by its name in the San
  Remote popup or its id, any case; empty takes the only one attached, and
  with several attached a step fails saying so. Each Chrome profile is a
  browser of its own, with its own sign-ins, so a connection per profile is
  an account per connection. The engine puts it on every request to
  san_remote (`pickBrowser`, an interceptor), so no step names a browser.
  Test says whether Browser is among the attached ones, and the form offers
  them (by name, or by id when two share a name).
- **Telegram Bot**: a bot's token from @BotFather (`/newbot`), checked for
  its shape (`123456:ABC-DEF1234`). Test asks the Bot API which bot it is
  (getMe), which reads no messages. Deleting the connection deletes the
  messages it kept. The token is a secret: it is stored and listed as it
  is (the tower only answers on loopback), and kept out of errors.
  **Allowed Users** (the user, 2026-11-08) are the Telegram user ids, typed
  separated by commas, that may use the bot, in every workflow of it:
  Telegram Command, Menu and Form talk only with them, and while the list
  has anyone, only their messages start Telegram Message runs. Someone
  else gets "Maaf, tidak punya akses (ID kamu: 123456789)": send the bot a
  command and copy your id from the answer. An id is a person's, a
  positive number (a group's, negative, is refused); each is kept once.
  Empty: Telegram Message takes everyone, as before the list, and
  Command, Menu and Form refuse to run. The list is read as it is saved,
  without a restart. `SAN_TOWER_TELEGRAM_API` points every bot at another
  Bot API (a fake one, for a throwaway tower's test).
- **Binance** (the user, 2026-10-27, as autotrade reaches Binance): a USD-M
  futures account through an API key and its secret, on a network:
  testnet (testnet.binancefuture.com, the default), demo
  (demo-fapi.binance.com, Binance's Demo Trading) or live
  (fapi.binance.com: real money). Test reads the wallet with the key
  (nothing is traded) and says when the account is in hedge mode, which
  Binance Order cannot trade. The secret is stored and listed as a bot's
  token is. From this PC only the test network answered: fapi.binance.com
  and demo-fapi.binance.com timed out (2026-10-27, likely the ISP).
- **Exness** (the user, 2026-11-14: "Can we have exness ?", then a Finance
  connection like Binance; `golang/packages/san_exness`): an Exness trading
  account through the Exness Trader API. API Key is the key's identifier
  from Exness's Key Management (`exnsk-...`), Private Key the Ed25519 key
  that signs the requests (Key Management's 128 hexadecimal characters, or
  your own key as unencrypted PKCS#8 PEM; saving checks it can be read),
  Account the trading account's number, Gateway the host Key Management's
  DNS widget shows (https only), where the account's Access Point is asked
  once, and Access Point, optional, skips asking. Exness has no test
  network, so every order is real money: **Allow Trading** is off by
  default, and while it is off Exness Order, Close Position and Move Stop
  refuse before anything reaches Exness (the user, 2026-11-14: "A", this
  switch and the Order step's limits both). The private key goes in and
  never comes out, as a MovieMov password: every connection
  ConnectionService returns has it empty with `private_key_set` true,
  saving it empty keeps the saved one, and Test uses the saved one by the
  connection's id; an export leaves it behind. Test reads the account and
  its money, which changes nothing ("Exness 123456 answers: Standard, USD,
  leverage 1:200, balance 10000.00, equity 10000.00, 0 open positions;
  Allow Trading is off: the steps only read"). The clients are kept in
  memory by the connection's settings (`engine.ExnessClients`), with the
  Access Point and the offset from Exness's clock they learned, so a step
  does not ask the Gateway each time. Exness's requirements: a fully
  verified Exness trading account (standard MetaTrader accounts cannot
  connect), in a region where the API is offered. Not yet run against a
  real account.
- **GitHub** (the user, 2026-10-31: "github connection with api key";
  `internal/github`): a GitHub account through a personal access token
  (GitHub › Settings › Developer settings › Personal access tokens),
  fine-grained (`github_pat_...`, kept to the repositories and permissions
  set on it) or classic (`ghp_...`, with scopes), checked for its shape
  (letters, digits and `_`, 20 or more). Test asks GitHub whose token it
  is (GET /user), which changes nothing, and says a classic token's scopes
  and when the token expires. The token is stored and listed as a bot's
  token is; the table shows only its kind. GitHub Create Issue (Action ›
  GitHub, under Workflows) uses it.
- **SSH** (the user, 2026-10-31; `internal/sshshell`): an account on a
  server: its host (a name or address), port (22 when empty), the user,
  and a private key (the key file's text, OpenSSH or PEM, with its
  passphrase when it is locked) or else a password, which also answers a
  keyboard-interactive login. Saving checks that the key can be read with
  the passphrase given. Host Key is the server's key as a line of
  known_hosts has it without the host (`ssh-ed25519 AAAA...`): empty, it
  is kept the first time an SSH Exec connects (trusted on first use), and
  a server that gives another one is refused from then on. Clear it when
  the server's key changed on purpose; changing the host or the port
  clears it. Test logs in and runs `uname -snrm`, which changes nothing,
  and says the host key's fingerprint, without keeping it. Connecting and
  logging in wait 20 s at most. The password, key and passphrase are
  stored and listed as a bot's token is; the table shows user@host:port.
  SSH Session and SSH Exec (Action › SSH, under Workflows) use it.
- **MovieMov** (the user, 2026-11-08: "For login, we create new
  connection type and paste username and password and base uri";
  `internal/moviemov`): an admin login on a site made from web_movie. Base
  URI is the site's API (https://moviemov.id/api when empty; a site's
  address with no path gets `/api`), Username the admin's email, Password
  the admin's password. The password goes in and never comes out: every
  connection ConnectionService returns has it empty with `password_set`
  true, the form shows "Saved; type a new one to change it", saving with
  it empty keeps the saved one, and Test sends the connection's id
  (TestConnectionRequest.id) so the tower tests with the saved one. It is
  stored in `tower.db` like the other connections' secrets and an export
  leaves it behind. Test logs in, or uses the kept token, and asks the
  site who it is (GET /me), which changes nothing
  ("https://moviemov.id/api answers: admin Admin (admin@moviemov.id)").
  The tokens are kept in memory per connection and login (a hash of the
  base URI, username and password),
  so an edit logs in anew; each login makes a token named `san-tower` on
  the site, which never expires (a restarted tower makes one more). The
  MovieMov steps (Web › MovieMov, under Workflows) use it.

## Finance

The Finance steps (the user, 2026-10-27: "new node category ... finance.
And add binance. It can execute order (limit / market / stoploss and take
profit option), get the candle, get the Porto, get order history, get open
or close position"; `engine/finance.go`) work on a Binance connection, with
the client autotrade uses (`internal/binance`, adopted from
`golang/apps/autotrade/internal/binance`: signed requests on the server's
clock, stop losses and take profits through the Algo Order API). They are
in Finance › Binance. Every line they log starts with the network
("testnet: BUY 0.012 BTCUSDT MARKET at 80000.1, order 11 FILLED"), so a run
says whether it traded for real.

- **Binance Order** places a Market order, or a Limit one at Price (Time In
  Force: GTC, Post Only, IOC or FOK), to Buy (long) or Sell (short)
  Quantity of Symbol (BTCUSDT, or btc/usdt; rounded down to the symbol's
  step, a price to its tick), Reduce Only or not, with Leverage set first
  when given (1 to 125). A Stop Loss and a Take Profit are trigger prices
  on the mark price: reduce-only stop-market and take-profit-market orders
  for the order's quantity (a market order's fill, a limit order's whole
  quantity, which protects it from its first fill). Refused before
  anything is placed: a stop on the wrong side of the entry (a limit's
  price, a market order's best ask or bid), a quantity below the symbol's
  least, stops with Reduce Only, and an account in hedge mode (the steps
  trade in one-way mode, as autotrade does). When the exchange refuses a
  stop after the order went in, the order is undone, so no position stays
  without the protection asked for: the stops already placed are
  cancelled, a limit order cancelled, and what filled closed at market;
  the step fails saying what was refused and what was undone. Order is the
  order as Binance took it, Order ID its id, Stop Loss Order and Take
  Profit Order the conditional orders.
- **Binance Candles** reads Symbol's latest candles (klines) at Interval
  (1m to 1M), Limit of them (100, up to 1500), oldest first, from the
  public market data of Network: Testnet (the default, the market Testnet
  orders fill on), Live or Demo; no connection or key. Candles is the list
  (open and close times, open, high, low, close, volume, quote volume,
  trades), Last Closed the newest that has closed (the last one is usually
  still forming), Close its close price.
- **Binance Portfolio**: Account the totals in USD (wallet, available,
  margin balance, unrealized PnL), Assets each asset held, Positions the
  open positions.
- **Binance Orders** lists orders, newest first, by Show: History, the
  Symbol's latest orders of any status (Limit, 50, up to 1000; Binance
  keeps a cancelled order that never filled for a few days only); Open,
  the orders that can still fill, of Symbol or every symbol; Stop Orders,
  the stop losses and take profits waiting to trigger. Last is the newest.
- **Binance Positions** lists the open positions, of Symbol or every
  symbol, and goes on by Found or None, then Done. Position is the first:
  side (LONG or SHORT), amount (negative for a short), entry, break-even,
  mark and liquidation price, unrealized PnL, notional.
- **Binance Close Position** closes Symbol's position at market
  (reduce-only, its whole amount), then cancels the symbol's stop orders
  still waiting. An entry waiting (a limit order that opens, not
  reduce-only) is cancelled first, with its stops, so it cannot fill after
  the close; what it filled is closed with the rest (2026-10-30). None when
  there was neither a position nor an entry. Order is the closing order,
  Position the position as it was, Cancelled the entries cancelled.
- Which candle is still forming is decided by the exchange's clock
  (`binance.Client.ServerNow`, measured once per client), not this PC's:
  it ran about 4 minutes fast, which made a forming 5m candle look closed
  for most of its 5 minutes (Binance Indicators, Snapshot and Candles' Last
  Closed; 2026-10-30).

For an AI trading through workflows (the user, 2026-10-29: "create like
autotrade but workflow style"; `engine/trading.go`, `engine/indicators.go`):

- **Binance Order** takes an **Order** object too, the whole order an AI
  gave (symbol, side buy or sell, type market or limit, quantity, price,
  stop_loss, take_profit, leverage, time_in_force), over its settings and
  fields. Its own limits, checked before anything is placed at the price
  the order gets (the book's best for a market order, the limit price):
  **Require Stop**, **Max Notional** (quantity × price, USDT) and **Max
  Loss** (lost at the stop, USDT; it needs a stop), each refusal saying the
  most that fits; reduce-only orders are not held to them. **Testnet Only**
  refuses a live connection. The limits are where the order is placed, so a
  prompt cannot get past them. Since 2026-10-30 (autotrade's rules, "closer
  to autotrade"): **One Per Symbol** refuses an order while Symbol has a
  position or an entry waiting, and before placing one cancels the stop
  orders left from a closed position, which would act on the new one;
  **Max Leverage** refuses a higher Leverage and sets it when none is
  given; and a limit order that opens waits **Expires** minutes (the
  object's `expires_min`, else **Limit Expiry**), written into its client
  order id (`twx-<unix>-<random>`), for Binance Tidy to cancel it after.
- **Binance Move Stop** moves the stop loss, and the take profit, of
  Symbol's open position: the new one first (reduce-only, the whole
  position, on the mark price), then the old one cancelled, so the position
  is never without a stop. A stop loss only ever moves closer (up for a
  long, down for a short) and stays on the right side of the mark price.
  An Order object can give symbol, stop_loss and take_profit.
- **Binance Indicators**: what autotrade's snapshot reads from candles, for
  each of Intervals (15m,1h,4h) from the closed candles of 300: EMA 20, 50,
  200 and the trend they make, RSI 14 (Wilder), MACD 12/26/9, ATR 14 (also
  as % of the price), Bollinger 20/2 and where the price is in it, volume
  against its 20-candle average, the last candle's change, the prior
  candle's high and low, and the 3 nearest swing highs above and lows below
  (beyond 3 candles each side); then the 24h high and low and the price.
  Text for a person or an AI, Indicators as data. From the connection's
  network: the test network's prices follow the real market, its volumes
  are its own.

The trading loop's steps (the user, 2026-10-30: "can we have autotrade, to
workflow version?", closer to autotrade: limit entries and positioning;
`engine/tradeloop.go`). autotrade keeps a journal of its limit entry; these
read everything from the exchange, where an entry is a symbol's open limit
order that is not reduce-only:

- **Binance Tidy** is autotrade's reconcile, for each of Symbols: an entry
  past its expiry (its client order id's, else Expiry minutes from when it
  was placed), one whose take profit the mark price reached before it
  filled, or one whose stop loss is gone is cancelled with its stops; a
  partly filled one keeps what filled (and its stops) and the rest is
  cancelled; stop orders with neither a position nor an entry are
  cancelled. Text says what was done ("nothing to tidy"), Actions the same
  as data.
- **Binance Snapshot** is autotrade's snapshot for several Symbols. First
  the account: wallet, available, unrealized PnL, and what the positions
  lose together at their stops (a position without a stop is said first).
  Then for each pair: what Tidy did (with Tidy Yes, it tidies first, as
  autotrade's snapshot reconciles first), the position (size, entry, mark,
  PnL, liquidation, its stop loss and take profit as % from the entry) or
  the entry waiting (price, stops, expiry), the book, mark price, funding
  and fee rates on the connection's network, Binance Indicators on each of
  Intervals (5m,15m,1h,4h; the first is the trading interval, whose next
  close is said and whose last Candles, 6, are a table with their taker buy
  share) from Market's candles (Live, the default: the real market's, as
  autotrade reads them; Connection: the connection's network's), and with
  Positioning (Yes) the real market's open interest (now, over 4h and
  24h), taker buy/sell volume (last hour, 24h), long/short ratios of all
  accounts and of top traders' positions (now and 24h ago) and the last
  funding rates, as autotrade has them (`binance/positioning.go`, adopted
  from autotrade: the `/futures/data` endpoints, which only the mainnet
  serves; fapi.binance.com answered from this PC again on 2026-10-30). A
  part that cannot be read says "Unavailable" and the rest goes on. Notes
  close it. Text for an AI, Snapshot as data.
- **Binance Closed Trades** rebuilds the trades that closed in the last
  Hours (24, at most 168) from the account's fills (`/fapi/v1/userTrades`)
  of each of Symbols: from flat to flat (a flip from long to short in one
  fill ends one trade and starts the next), its side, size, average entry
  and exit, times, PnL, fees and net (USDT). A trade under way before the
  Hours is left out, its entry unknown. Its id is its symbol and close time
  (`BTCUSDT-20261030-130512`); those in Leave Out are left out (the ids of
  the lessons written). Found or None, then Done.
- The **Binance Tool** has `snapshot [symbols]` and `closed [symbol,
  hours]` too.

The trading workflows are in [workflows/trading](workflows/trading)
(2026-10-30; the 10-29 set, made by a script in the git-ignored `data/`,
was not on this PC): **trade tick** every 5 minutes with Gemini in Remote
Shell (Shell Off, one chat per hour), and **trade open**, **trade close**,
**trade protect**, **trade lesson** and **trade approach**, which it runs
through Workflow Tools, on the Trading Journal knowledge (`rules.md`,
`approaches/`, `trades/`, `lessons/`, `decisions/`). Its README says how
they map to autotrade and how to set them up (`setup.ps1`). They import
switched off.

Tested against a fake Binance (`finance_test.go`, and the client's own
tests from autotrade), and live on the test network on 2026-10-27: a
workflow of the six steps through the tower's Binance connection (candles,
portfolio, a market buy of 10 XRPUSDT at 5x with its stop loss and take
profit, the position Found, both stops listed, the position closed and
its stops cancelled, then None and the history), and
`SAN_TOWER_BINANCE_LIVE=1` with the testnet key (`finance_live_test.go`,
`binance/live_test.go`): a market buy and a limit sell that filled at once,
each with its stops and closed, a post-only order that would have taken and
a stop on the wrong side refused, nothing left open. XRPUSDT, because
autotrade trades BTC, ETH, BNB and BCH with the same key. The test network
answers a market order with an average price of 0; the order is read back
for its price. On 2026-10-30, `TestTradeLoopLive` (same switch): a snapshot
of XRPUSDT and BTCUSDT with the real market's positioning, the closed XRP
trades rebuilt from the fills, and a post-only XRP entry under the price
that One Per Symbol then guarded and Binance Tidy cancelled, with its
stops, once it expired. A take profit already passed by the mark price is
refused by the exchange ("would immediately trigger"), and Binance Order
then cancels the entry.

### Exness

The Exness steps (the user, 2026-11-14: the basic set, "Basic: connection
+ Order, Candles, Portfolio, Orders history, Positions, Close Position,
Move Stop"; `engine/exness.go`) work on an Exness connection through
`golang/packages/san_exness`. They are in Finance › Exness. Every line they
log starts with the account ("Exness 123456: buy 0.10 XAUUSD at market
(2650.200), stop loss 2640.000, take profit 2700.000: confirmed"). An
instrument is named as the account shows it, case kept (XAUUSD, or
EURUSDm on some account types). Exness takes a trading request at once
and does it after: the steps that trade wait until Exness says it is done
(30 s at most, asking every 0.5 s) and fail with Exness's reason when it
refuses ("refused: TRADING_RULE_INSUFFICIENT_MARGIN (5006)"). A wait that
runs out says to look at the account before sending again. Exness Order,
Close Position and Move Stop refuse unless the connection's Allow Trading
is ticked.

- **Exness Order**: Market opens a position now, Limit and Stop wait at
  Price; Buy or Sell Volume lots of Instrument, rounded down to its volume
  step (prices to its digits), with an optional Stop Loss and Take Profit.
  An **Order** object, as an AI gives it through a Workflow Tool
  (instrument or symbol, side, type market, limit or stop, volume or
  quantity, price, stop_loss, take_profit), wins over the settings and
  fields. Refused before anything is sent: a volume under the
  instrument's least or over its most, a stop or a take profit on the
  wrong side of the entry (the ask for a market buy, the bid for a sell,
  the order's price for a limit or stop), and the step's own limits:
  **Require Stop**; **Max Volume** (lots); **Max Loss** (USD lost at the
  stop: the distance × volume × contract size, in USD for an instrument
  quoted in USD, divided by the price at the stop for one based on USD
  such as USDJPY; it needs a stop, and other instruments, such as EURGBP,
  are refused under it). A refusal says the most that fits. Order is what
  was sent with its operation's status, Operation ID the operation's id.
- **Exness Candles** reads Instrument's latest candles at Timeframe (M1 to
  MN), Limit of them (100, up to 1000), oldest first, as Bid (Exness's
  charts), Ask or Both. Last Closed is the newest that has closed by
  Exness's clock, Close its close (the bid's for Both).
- **Exness Portfolio**: Account (currency, leverage, balance, equity, used
  and free margin, allow_trading), Positions, and Orders waiting.
- **Exness Orders**, newest first, of Instrument or every instrument, by
  Show: Open, the orders waiting (limit, stop, and the positions' SL/TP
  orders); History, the orders filled, cancelled or rejected in the last
  Days (7, up to 365); Deals, the deals of those days (opens, closes,
  balance changes), in Deals. Limit, 50, up to 1000. Last is the newest.
- **Exness Positions**: the open positions, of Instrument or every one,
  Found or None, then Done. An account can hold several positions of one
  instrument, both ways; Position is the first.
- **Exness Close Position** closes Instrument's open positions at market,
  whole; their SL/TP orders go with them. The instrument's limit and stop
  orders still waiting are cancelled first, so none fills after. **Position
  ID** closes only that position and cancels nothing. None when there was
  nothing, then Done. Positions are the positions as they were, Cancelled
  the orders cancelled.
- **Exness Move Stop** moves the stop loss, and the take profit, of
  Instrument's open position: its SL/TP order is changed (PATCH), or one
  placed when it has none. A stop loss only ever moves closer to the price
  (up for a buy, down for a sell) and stays on the right side of it (the
  bid for a buy, the ask for a sell). With several positions of the
  instrument, Position ID picks one; an Order object can give instrument,
  position_id, stop_loss and take_profit.

Tested against a fake Exness Access Point (`san_exness/exnesstest`: it
checks every request's signature as Exness documents it and keeps an
account in memory) in `exness_test.go`, and the connection in
`server/exness_test.go`. Not run against a real account yet: there is no
key, Exness has no test network, and from this PC Exness's hosts may be
blocked as fapi.binance.com was.

## Storage

A storage is a named base folder on this computer, which workflow steps use
(the user, 2026-10-25), managed on the Storage page (StorageService) and kept
in `tower.db`: a name (unique, ignoring case) and a base path, absolute
(`D:/videos`) or relative. A relative path is inside the tower's data folder,
as the broker's data directory setting is (`videos` is `<data>/videos`);
ListStorages says where that is, and every storage comes with its absolute
path. Paths use `/` between folders, on Windows too (the user, 2026-10-25):
a `\` typed is saved as `/`, one saved earlier is given out with `/`, and the
absolute path and the data folder come with `/` (Windows takes both). The
tower does not create, check or delete the folder: deleting a
storage leaves it as it is (Vidara Download makes the folders it saves in). A step picks a storage in a setting with
`storage` set; its value is the storage's id. A knowledge's storage is
deleted only with the knowledge (Knowledge below); a storage comes with the
name of the knowledge it holds (`knowledge`, empty for one of its own),
which the Storage page shows as a tag.

## Knowledge

A knowledge (the user, 2026-10-28; `store/knowledge.go`,
`server/knowledge.go`, KnowledgeService) is a knowledge graph of the
markdown files in a folder, adopted from the knowledge tool
([golang/packages/san_knowledge](../../packages/san_knowledge), whose
`graph` package the tower uses: the same store, sync and AI step), on the
Knowledge page, after Chat. CreateKnowledge takes a name and a path, and
makes a storage of the same name at that path (absolute, or relative to the
data folder, as any storage), the folder there if it is not there, and the
graph's `knowledge_data` in it with a `config.json` that tracks every
`.md` file in the folder (one already there, as in a project the knowledge
tool keeps, stays as it is); a folder that cannot be made leaves nothing
behind. Names are
unique, ignoring case, among the knowledge and among the storages, since
the storage takes the knowledge's name. DeleteKnowledge deletes the
knowledge and its storage and leaves the folder and its files;
DeleteStorage refuses a knowledge's storage, saying to delete the
knowledge. Knowledge are in folders as workflows are (Folders under
Workflows), in a tree of their own (`knowledge_folders`; ListKnowledgeFolders,
CreateKnowledgeFolder, UpdateKnowledgeFolder, DeleteKnowledgeFolder,
MoveKnowledge; ListKnowledge lists one folder's).

The graph is the knowledge tool's: every `.md` file is a doc node (its
first `# ` heading the title), every other heading a section under its
parent, a markdown link to another file or heading a reference, and
frontmatter `domain:`, `keyword:` and `summary:` are applied as written.
SyncKnowledge brings it in line with the files (no AI; a changed section
keeps its summary and needs a new one), GetKnowledgeGraph gives every node
and link, and GetKnowledgeNode one node with its links and its text from
the file (6000 characters at most). The brains of a knowledge (its
folder's `knowledge_data/brains`, the Brain steps' memories) are read with
ListBrains (each with its counts; none without making one), ListBrainClaims
(a page of claims with their sources, filtered and sorted),
ListBrainRuns (the latest runs and outcomes) and RecallBrain (no AI), for
the Knowledge page's Brain view (`internal/server/brain.go`; the user,
2026-11-01): read-only, a brain opened per call. Summaries are written by a workflow's
Knowledge Summarize step (with the AI you choose, or `claude -p` with
`engine.SummarizePrompt`, a system prompt for knowledge about anything):
the SummarizeKnowledge call behind the page's old Summarize button is gone
(the user, 2026-10-29: the button was a weaker copy of the step, always
Claude, no limit, the page waiting for minutes). The graph is opened per
call (bbolt lets
one process at a time; a call that meets it busy says to try again), so
the knowledge tool (`knowledge --data <folder>/knowledge_data`) can use the
same graph between calls.

A sample (2026-10-28): the knowledge General (`D:/tmp/general`) holds 8
docs explaining San Tower (overview, workflows, chat, connections and
storage, message broker, browser remote, knowledge, deploying), with
frontmatter domains and summaries and links between them; its sections
wait for Summarize.

## Keyword Research

A keyword research (the user, 2026-11-11; `store/keyword_research.go`,
`keywordresearch/`, `server/keyword_research.go`, KeywordResearchService)
maps a seed keyword's related queries on Google Trends into a graph, on the
Keyword Research page, after Knowledge. The lookups go through a San Remote
connection, in the user's Chrome (San Remote's Trends site,
`san.remote.trends.v1.TrendsService`, which reads Trends' new Explore).

- **The list** (`/keyword-research`): the researches one folder at a time,
  in a tree of their own (`keyword_research_folders`; the same folder code
  as the workflows' and the knowledge's), with search across every folder,
  New research (name and description: the user, 2026-11-12, "remove seed
  keyword in created popup"; its page takes the seed keyword, and Run waits
  for one), Rename, Move to...,
  Duplicate (with its graph, as "<name> (copy)"; a running one's copy is
  Stopped) and Delete (with its graph; a running one stops first). Its
  status column (Idle, Waiting, Running, Stopped, Done, Failed) and keyword
  counts are live.
- **A research's page** (`/keyword-research/<id>`): across the top the seed
  keyword, the deep limit (1 to 10), Trends' filters as Trends lists them
  (Location and Region, Date range with Custom range, Category, Search
  type), the San Remote connection, saved as they change, and Run or Stop.
  The filters start at Indonesia, Past 12 months, All categories, Web Search
  and deep limit 2. Trends' lists are read through San Remote the first
  time (a Pickers call, which shows a Trends tab for some seconds) and kept
  in `<data>/keyword_research/trends_options.json` (a country's regions
  when it is picked; "Read Trends' lists again" in the page's menu reads
  them again). Under them the graph's seeds ("Seeds (2): aplikasi kasir,
  pos kasir", each a link to it in the graph, and "'x' is added as another
  seed on Run" for a new seed keyword), the status line (`Running · 48
  keywords · depth 1 · now: aplikasi kasir android`, or the place in the
  queue), and before a Run an estimate: up to N lookups and how long, from
  the graph's own average of Top queries per lookup (about 50 while it has
  none), the new seed keyword counted as Run adds it. The graph
  is drawn with cytoscape, sorted by Leiden community (the user,
  2026-11-12: "Is Leiden sorted?"): each community laid out on its own
  (san_knowledge's cose layout inside it), the communities packed in rows,
  the largest first; fill is the community, size the search interest,
  solid links Top, dashed links Rising, a dashed border a keyword found only
  as Rising, a thick border a seed (every seed). The wheel zooms at the
  pointer by how far it turns, 1.25 times a mouse notch and as much for a
  touchpad's swipe of as many pixels (the user, 2026-11-12: "scoll is to
  slow"; cytoscape's own wheel zoom gave 1.03 times a notch), in Pan and
  Select alike; over 300 keywords and links zooming and panning show a
  picture of the graph at a pixel ratio of 1 at most, links hidden, drawn
  sharp when they stop, and labels under 8 px on screen are not drawn. A
  legend of the communities (a click
  shows only one), Relayout, Fit, Download CSV (one row per keyword:
  Keyword, Type, Interest, Change, Breakout, Depth, Community count, the
  user's columns, 2026-11-12; sorted by community, then interest; UTF-8
  with a byte order mark for Excel; made in the page from the graph it
  shows) and Find a keyword. A click on a keyword opens its panel: its
  values, the keywords it was found from with the value it had in each,
  those it found, Open in Google Trends and Explore from here. Reset, by
  Run, empties the graph, its seeds too, to start again from the seed
  keyword; it asks first.
- **Seeds** (the user, 2026-11-12: "when i change seed keyword, dont ask
  reset, just add it, no reset"): a research's graph keeps every seed
  keyword it was run with, each a Keyword node with `seed` true at depth 0;
  the research's `seed` is the one now. Run with a new seed keyword never
  asks and never clears: it adds it to the graph as another seed, not looked
  up yet, so it is looked up first, then its Top keywords to the deep limit
  as usual; keywords looked up before are not looked up again. A seed
  keyword that is already an ordinary keyword of the graph becomes a seed as
  it is; looked up already, Run looks up its Top keywords not looked up yet
  within the deep limit. A keyword's depth is its shortest distance from any
  seed, over TOP and RISING relationships alike (`Graph.Relevel`, after each
  lookup and each seed put in), so a keyword a new seed finds nearer brings
  those found through it nearer too; a keyword no seed reaches (a child a
  blacklist entry kept) keeps its depth. Only changed **filters** (location,
  date range, category, search type) still ask to clear the graph: one graph
  would mix two time ranges' or places' numbers. The research's `graph_key`
  is those filters alone; a key saved before 2026-11-12 began with the seed,
  and opening the tower cuts it to its last four parts (the filters), so no
  graph made before asks to be cleared.
- **The crawl** (`keywordresearch/crawl.go`): seeds are depth 0. Each
  keyword looked up maps both its Top and its Rising queries (a Keyword
  node each, and a TOP or RISING relationship); only seeds and Top ones are
  looked up, breadth first, until the deep limit (the user, 2026-11-11:
  "from parent we explore top queries until deep limit"). A keyword is never
  looked up twice. Run on a graph that has keywords goes on from where it
  was, a new seed keyword added first (above); a research without a seed
  keyword is refused ("give the research a seed keyword first"). Stop ends
  the crawl after the lookup it is doing (what was found stays), and Run
  then goes on. Explore from here looks up one keyword once, past the deep
  limit or a Rising one too. A graph made with other filters is not
  continued: Run asks to clear it ("The graph was made with other filters:
  clear it and start over?"). Between lookups it
  pauses 3 to 7 s (the user, 2026-11-11: "Never hammer it"). A lookup may
  take up to 240 s (the tab is shown for it, and Windows may keep Chrome
  behind until the user clicks its flashing taskbar button). Google limiting
  the browser (San Remote's ResourceExhausted) waits 1, 3 and 10 minutes
  and tries again, then fails with what to do; a keyword Trends refuses is
  passed over; another failure is tried once more. The deep limit is read
  again before each lookup, so raising it while it runs goes deeper.
- **One crawl at a time** in the whole tower (they share the user's
  Chrome): another research's Run or Explore waits its turn (Waiting, with
  its place in the queue), and Stop takes a waiting one out. A running crawl
  counts as a run in progress (GetStatus's `runs_in_progress`), so `dev
  --watch` and Restart wait for it. The tower stopping ends it (recorded as
  Stopped: Run goes on); one left Running by a killed tower is marked
  Stopped when the tower starts.
- **Live** (the user, 2026-11-11: "is crawl realtime update the graph? make
  it realtime"): the pages do not poll. WatchResearch streams a research:
  first a snapshot (the research, its whole graph and communities), then
  each change as it happens: the research again when its status, progress,
  counts or settings change; what each lookup wrote (KeywordGraphChange:
  the keyword looked up and each keyword it found, as they are now, its
  TOP and RISING relationships, the keywords whose depth it changed, every
  Leiden community worked out again, and the other keywords whose community
  changed; a seed put in comes the same way, keyword "") right after it is
  written to the graph file; a new snapshot after Clear; `deleted`; and a
  heartbeat every 15 s. WatchResearches streams the list: every research
  and folder, then a research as it changes, and the whole list again when
  researches or folders are made, moved or deleted. Behind them is
  `keywordresearch.Watch` (`watch.go`), an in-process hub: the crawler and
  the service tell it of each change, and each watcher (several tabs can
  watch one research) has a buffered channel of its own; one that falls
  128 changes behind (a slow or gone page) is dropped (its stream ends with
  Unavailable), never waited for, so a page cannot hold the crawl. A change
  carries its values as they are, so one that comes twice changes nothing.
  The page draws each change into the graph without laying it out again:
  new keywords start next to the keyword they were found from, a short
  layout spreads only them (the others stay put), and they fade in with a
  pulse; changed ones are updated in place (size, colour, community), with
  the legend and the status line. The full community layout runs on the
  button and once when a crawl ends. A dropped stream (a tower restart) is
  opened again after 1, 2, 4 ... 30 s and starts from a new snapshot; a
  small Live / Reconnecting... shows which, and only while it is down the
  page asks every 15 s. A hidden tab closes its stream (the browser keeps
  six connections to the tower for all its tabs) and opens it again when
  it shows. The streams are Connect server streams, through Vite's proxy in
  dev too.
- **The blacklist** (the user, 2026-11-12: "Add tab blacklist keyword";
  "And in node when right click add context menu add to blacklist, and
  remove the node and child"; "Add select area and right click add to
  blacklist too"; `keywordresearch/blacklist.go`, AddToBlacklist and
  RemoveFromBlacklist): one blacklist per research, kept in `tower.db`
  (`keyword_blacklist_entries`) with the research, not in its graph file;
  Duplicate copies it and Delete deletes it. An entry is a keyword or
  phrase, normalized as keywords are; it matches a keyword when its words
  are in it as whole words, in order and next to each other ("kode pos"
  matches "kode pos", "kode pos jakarta" and "cek kode pos"; "pos" does not
  match "posisi"; "kode pos" does not match "kode jakarta pos"). Adding
  entries is one removal from the graph: each entry in turn takes out the
  keywords it matches with their relationships, then every keyword left
  without a path from any seed (those found only through them); a keyword
  also found from one that stays, stays, with only what the keywords it is
  still found from give it (Top, Rising, search interest, change), and one
  whose shortest path from the seeds went through a removed keyword gets the
  depth of its shortest path now. With `keep_children` (the user,
  2026-11-12: "in blacklist, ask blacklist selected keyword or selected
  keyword and child") only the keywords the entries match go: those found
  through them stay, with their own values, without the relationships from
  the removed ones; one no seed reaches any more keeps its depth, and a
  crawl looks it up as before when it is a Top keyword within the deep limit
  not looked up yet (a later entry with children does not sweep such
  keywords: it takes only those it leaves without a path). No seed is ever
  taken out: an entry that matches one (the research's seed keyword now, or
  a seed of before) is refused ("... matches the seed keyword ...: a seed
  keyword cannot be blacklisted"). Each entry keeps when it was added and how many
  keywords it took out then. A crawl never adds a keyword an entry matches
  from a lookup's Top or Rising queries, so it is never looked up: it reads
  the blacklist in its graph write, after each lookup, so an entry added
  while it runs counts from the lookup it is doing; a keyword blacklisted
  during its own lookup is dropped with what it found, and the crawl goes on
  to the next. Removing an entry does not bring back what it took out; a
  later lookup may find those keywords again; RemoveFromBlacklist takes one
  entry, several (`entries`) or all (`all`) in one call (the user,
  2026-11-12: "in blacklist, add button delete all"; "and add delete
  selected"), and its pages get the research once. AddToBlacklist's
  `dry_run` says what adding would take out, for the page's count before
  Add and its question. The removal goes out on WatchResearch as `removal`
  (KeywordGraphRemoval: the keywords and relationships taken out, the kept
  keywords changed, the communities worked out again), then the research
  with its counts and blacklist, so every open tab follows. On the page:
  two tabs, Graph (all of the above) and Blacklist (N): at a readable width
  a box for entries, one per line or comma separated, with "Also remove
  their children (found only through them)" (ticked by default) and "Adds
  2 entries, removes 12 keywords from the graph" before Add, and how
  matching works; then the entries over the page's width, the newest first:
  a search that filters them, 40 a page (the user, 2026-11-12: "is
  blacklist paginated ?"), two columns on a wide screen (xl and up; "if
  screen to wide, make it two grid in blacklist keyword"), each a compact
  row (a checkbox, the entry, "removed N · added <date>", a delete
  button); Select all on this page, Select all N matching, Delete selected
  (N) (asks for more than one) and Delete all ("Delete all 37 entries? The
  keywords they removed don't come back; a later lookup may find them
  again."). The selection clears after a delete, and entries deleted in
  another tab drop out of it. A right-click on a keyword opens a small menu:
  Add to blacklist (not on a seed), Open in Google Trends, Explore from
  here, Copy keyword; its panel has Add to blacklist too. Several keywords
  can be selected: Shift+drag on empty space (or a plain drag in Select: the
  graph's Pan / Select toggle, remembered by the browser), Ctrl/Cmd+click
  one more, Escape or a click on empty space for none; a right-click on one
  of them opens the selection's menu: Add N keywords to blacklist (each an
  entry, the seeds left out) and Copy keywords (one per line). Blacklisting
  from the graph always asks first, with two choices and what each removes
  (two dry runs): "Blacklist 'kode pos'?" · Only the keyword: removes 1 ·
  With children: removes 14, and the buttons Blacklist only the keyword,
  Blacklist with children and Cancel; the keywords fade out live, the rest
  of the graph stays where it is.

### The graph file

Each research's graph is a goraphdb graph of its own (the user,
2026-11-11: "Every research is independent graph file that using goraph"),
in `<data>/keyword_research/<id>/shard_0000.db` (one bbolt file), opened
per use (bbolt lets one opener at a time, so the crawl's writes and the
page's reads take turns; another program holding it gives "the graph's
file is open in another program").

- A node labelled `Keyword` per unique keyword, by its normalized `name`
  (trimmed, lower case, spaces collapsed; indexed), with `search_interest`
  (the highest seen, 0-100), `change` (the highest seen, in percent),
  `change_text` (as Trends writes it: "+350%", "Breakout"), `breakout`,
  `depth` (its shortest distance from any seed; seeds are 0), `explored`
  and `explored_at`, `seed` (one of the research's seed keywords, now or
  before: a graph can have several), `top` and `rising` (found in a Top
  list, in a Rising list), and `found_at`.
- A `TOP` or `RISING` relationship from the keyword looked up to each
  keyword it found, with that list's `search_interest`, `change`,
  `change_text`, `breakout` and `found_at`. A keyword found from several
  keywords has several: it is a graph, not a tree.
- The Leiden communities (san_knowledge's `graph.Leiden`, relationships
  undirected, once per pair) are worked out when read, not stored: 0 is the
  largest, each named after its keyword of the highest search interest.
- The blacklist is not in the graph: it is in `tower.db`. A blacklisted
  keyword is deleted from the graph with its relationships.

Cypher on it (goraphdb takes one relationship per pattern; `TestCypher`
runs these; `{seed: true}` matches every seed of the graph):

```cypher
MATCH (a:Keyword)-[r:RISING]->(b) RETURN b.name, r.change
MATCH (k:Keyword) WHERE k.depth = 1 RETURN k.name, k.search_interest ORDER BY k.search_interest DESC LIMIT 2
MATCH (s:Keyword {seed: true})-[r:TOP]->(k) RETURN k.name, r.search_interest
MATCH (k:Keyword {breakout: true}) RETURN k.name
MATCH (k:Keyword {explored: false}) WHERE k.depth < 2 RETURN k.name
```

A live check (2026-11-11): seed "aplikasi kasir", Indonesia, Past 12
months gave 138 keywords and 240 links in three communities ("kode pos",
"aplikasi kasir", "pos kasir") after 6 lookups. Trends lists about 48-50 Top
queries a keyword, so deep limit 2 is about 51 lookups (some 7-12 minutes),
and each level more multiplies that by about 50.

## Backtest Analysis

The Backtest Analysis page (`/backtest-analysis`, after Keyword Research;
the user, 2026-11-15: "We should have menu in tower named backtest" ...
"Sorry 'backtest analysis'"; `internal/backtestanalysis`,
`server/backtest_analysis.go`, BacktestAnalysisService) opens folders of
San Backtest reports on this computer (`golang/packages/san_backtest`,
written by `san_backtest run ... --out <dir>` or `Result.Save`; the user,
2026-11-15: "It can open directory that contain report log that generated
by backtest").

- **Read only.** It only opens reports and never starts a run (the user,
  2026-11-15: "1a"), and nothing in a report folder is written, moved or
  deleted. The tower reads the report files itself (run.json, the CSVs,
  decisions.jsonl); san_backtest is imported only by Live Trading.
- **Opening a folder:** a path, the folder picker (ListFolders: the tower
  lists this computer's drives and folders, since a browser's file dialog
  gives no real path; report folders are marked), or a recent folder. The
  last 10 folders opened are kept in `tower.json` (`backtest_analysis.
  recent`), never in the report folders; a recent one can be forgotten.
- **What is a report:** a folder with `run.json`, or an older one with
  `summary.txt` and `trades.csv` (before run.json: its stats come from
  summary.txt, and it has no candles or decision log, so no price chart).
  OpenFolder scans the folder and its subfolders (8 levels, 5000 folders;
  hidden folders, `node_modules` and `backtest_cache` are skipped).
- **The run list:** approach, instrument and step timeframe, range (WIB),
  trades, win %, profit factor, net %, max drawdown and the subfolder;
  sortable by each column, with a search. It is live (WatchFolder: the
  folder is read every 3 s, a heartbeat every 15 s): a report written into
  the open folder shows by itself. Ticking two or more runs compares them:
  their stats side by side and their equity curves on one chart, as return
  % from each run's start.
- **A run's page** (`/backtest-analysis/run?path=<folder>`): the candles of
  candles.csv (lightweight-charts; wheel zooms, drag pans) in the step
  timeframe or a higher one built from it (GetCandles: first open, highest
  high, lowest low, last close, summed volume; days from 00:00 UTC, weeks
  from Sunday, months from the 1st), every trade drawn (an arrow at the
  entry, a dot at the exit, green won and red lost, its stop and target as
  dashed lines while it is open), and under it the equity and the
  drawdown on the same time axis. The trades table filters by side,
  result, session (Tokyo 09-18, London 08-17, New York 08-17 local time, as
  San Backtest's `Session()`), month and reason, sorts, and a click on a
  trade jumps the chart to it with its entry, stop, target and exit as
  price lines. The decision log (GetDecisions) shows the selected trade's
  lines (signal to exit), or the 30 lines around a candle clicked on the
  chart or a missed signal. The stats panel has the summary, first against
  second half, skipped signals, the walk-forward windows with the
  out-of-sample line, params, account and costs. Times show in WIB.
  Every table sorts by any column (the user, 2026-11-15: "Add sort column
  in backtest analysis"): a click sorts, a second click reverses, and an
  unsorted header shows a faint up/down mark; sorting keeps the filters
  and starts again at page 1.
- **Several positions and pending orders** (San Backtest run.json schema
  2): trades.csv's `position_id`, `order_id`, `order_type` and `tag` show
  as the trades table's Pos and Order columns (with an Order filter), and
  missed.csv's as the missed table's Order column, where `expired` and
  `cancelled` orders are told apart from refused trades. On the chart each
  open position has its own stop, target and entry lines (overlapping
  trades go to separate lanes), and an order's entry arrow says `lmt` or
  `stp`. The decision log colours the `order_placed`, `order_filled`,
  `order_cancelled` and `order_expired` lines, and shows position and
  order numbers as `#n`. Older reports, without these columns, read as
  before.
- **Candles from a sibling report** (`internal/backtestanalysis/sibling.go`):
  san_research writes the full candles.csv only in each approach's `real`
  run; its year runs, `harsh` and `real-100k` keep a header-only one (to
  keep the repo small). A report whose own candles.csv is missing or has
  no rows charts with a sibling's (a folder next to it, same parent): the
  same instrument and step timeframe, `real` first, then one covering the
  report's whole range, then the largest overlap; clipped to the report's
  own range, read only and cached like any candles.csv. The run list and
  the run page say "candles ../real". The chart flag (HasCandles) comes
  from whether usable candles exist, not whether the file does. With none,
  the page says why: "this report saved no candles and no sibling report
  has them; run the backtest again to chart its trades" (or, with no
  candles.csv at all, that it was written before San Backtest wrote
  candles).
- **Paper sessions** (a source next to Open folder): Live Trading's paper
  sessions listed like a folder of reports (ListPaperRuns), with a PAPER
  badge and their status. Each opens like a report (path `paper:<id>`):
  the tower writes the session's report folder from its journal in the
  database (`live_trading/view/<id>` in the data folder, made again when
  the session changed), so its chart, trades, decision log and equity
  show, and it compares with backtests.
- **Local only:** the service names this computer's paths, so it answers
  only callers on this computer (a loopback peer), also on a tower started
  with `--lan`, where it refuses others with PermissionDenied.

## Live Trading

The Live Trading page (`/live-trading`, after Backtest Analysis; the user,
2026-11-15: "Beside backtest analysis, can we have realtime trading menu in
tower ?", named "Live Trading"; `internal/livetrading`,
`server/live_trading.go`, LiveTradingService). Its first stage is "Monitor
+ Signals (paper trading)" (the user, 2026-11-15: "1a"): **nothing on it
places, changes, cancels or closes an order or a position**, since San's
Exness account is real money.

- **Read only, enforced.** Every Exness call goes through
  `livetrading.Exness`, an interface with only Account, Snapshot, Candles,
  Instrument, Events and Ticks. `safety_test.go` fails if OpenPosition,
  PlaceOrder, ModifyOrder, CancelOrder or ClosePosition (or any trading
  method of san_exness) is named anywhere under `internal/livetrading` or
  in `server/live_trading.go`, or if the interface grows another method.
  The test fake (`livetrading/livefake`) refuses every trading route with
  403 and counts it; the tests check none was asked.
- **Monitor** (the user, 2026-11-15: "1a": the tower's existing Exness
  connection; the first one, or one picked when there are several): the
  account (balance, equity, margin, free margin), open positions and
  pending orders with live P/L, from the Events stream (its snapshot, then
  the transactions and the account state every ~2 s), with the REST
  Snapshot every 10 s while the stream is down; bid/ask from the Ticks
  stream for the instruments on screen. A dropped stream is dialled again
  (backing off to 30 s), resubscribed and rebuilt from its new snapshot.
  One monitor per connection, shared by every watcher; it stops 30 s after
  the last one leaves. The chart (GetLiveCandles, REST Candles) has the
  closed candles; the forming one is drawn from the ticks, with the
  positions' entry, SL and TP lines.
- **Paper sessions** (the user, 2026-11-15: "2a": run inside the tower with
  San Backtest's chain code; "several paper sessions at once"): a session
  is an approach of san_backtest's examples or san_research (ListApproaches;
  chains included), an instrument, balance, risk, leverage, max open, the
  approach's params, and Exness's real costs. It is San Backtest's engine
  stepped one closed candle at a time (`bt.Live`): the same fills, spread,
  swap, worst case, orders, positions and decisions as `san_backtest run`,
  so a session over a past range trades exactly as a backtest of it
  (proved in san_backtest's and san_research's tests). A new session
  starts with the step candle forming at its first start.
  - **Candles:** the warm-up history from the tower's cache
    (`live_trading/cache/` in the data folder, as san_backtest's Cache),
    then Exness's REST Candles. The session wakes 5 s after each close of
    its step timeframe and asks for the candles that closed since its last
    one, in order: a missed close (the PC asleep, the network down) is
    caught up at the next wake, and a failed read is tried again after
    30 s. The forming candle (ticks) is for the chart only; the approach
    never sees it. A signal at a close fills at the next candle's open.
  - **Market closed** (weekends): the session waits, asking nothing, and
    shows "market closed". Session hours come from Exness's instrument
    schedule, never fixed times (the user: "Time 20:00 and 24:00 is not
    fixed time").
  - **Storage** (the user, 2026-11-15: "4b (using storage)"): the
    settings, state (open positions and orders), trades, decisions, equity
    points, missed signals and the candles it ran are kept in the tower's
    database (`PaperSession`, `PaperRecord`), never in San's files.
  - **Restart** (the user, 2026-11-15: "3b"): sessions that were going
    when the tower stopped show "stopped" ("the tower restarted: start the
    session again to continue it") with their history, and wait to be
    started by hand. A start (after a restart or a Stop) replays the
    session from its first candle with the same engine on the same
    candles, which gives the same history up to the stop, then catches up
    the time it was stopped and goes on live; the journal is written again
    from the replay. This is simpler and safer than restoring engine state.
  - **Statuses:** starting, waiting (for the next candle), running,
    market closed, stopped, error (with the reason).
  - **Export** writes a session as a normal report folder (run.json,
    trades.csv, candles.csv, decisions.jsonl...; San Backtest's Save), by
    default under `live_trading/exports/` in the data folder.
- **Approach plugins** (the user, 2026-11-16: "backtest and live library
  can load 2 mode, first approach is from code, and approach from dll"):
  approaches built as programs of their own with San Backtest's `plugin`
  package (its README, "Approach plugins") and dropped as `*.exe` into
  `plugins/` in the data folder. The tower reads the folder at start and
  on **Reload plugins** (the Plugins panel at the bottom of Live Trading:
  each file, its modification time, its approaches, or why it can't be
  used: not a program, a version mismatch, a name already taken). The
  approach picker tags plugin approaches (`plugin · <file>`). A session of
  a plugin approach starts its own process of the file and keeps it until
  the session stops, also when the file is rebuilt meanwhile; the session
  then shows "plugin changed: restart the session to use the new build".
  A plugin gets only candles, positions, orders and the account over its
  stdin: no Exness client, no connection, no arguments, and a clean
  environment (no EXN_* or other keys; `TestPluginGetsNoCredentials`). It
  starts hidden, and a crash, panic or a step unanswered in 10 s stops
  only that session, with the reason. ListPlugins / ReloadPlugins in
  LiveTradingService.
- **Testing on a fake:** `SAN_TOWER_EXNESS_CA` (a PEM file of extra CAs the
  Exness clients trust) and `SAN_TOWER_LIVE_CLOCK`
  (`<start RFC3339>*<speed>@<anchor unix>`, a virtual clock for paper
  sessions) let a throwaway tower replay real candles at speed from a fake
  Access Point. Both log a warning; never set them on San's tower.
- **Local only:** like Backtest Analysis, it answers only callers on this
  computer, also with `--lan`.

## Data

`--data` (default `data`, relative to where the tower runs; `$env:SAN_TOWER_DATA`)
is the tower's folder, git-ignored. It holds:
- `tower.json`, the settings changed from the UI, and the Backtest
  Analysis page's recent folders. A broken file stops the tower from
  starting rather than falling back to the defaults.
- `tower.db` (with its `-wal` and `-shm` files), the tower's SQLite
  database: the workflows, their runs, the connections, the storages, the
  messages the Telegram bots got, and the keyword researches with their
  blacklists. Its tables are brought up to date
  when the tower starts (GORM's AutoMigrate).
- the topic and subscriber metadata and event logs of the broker inside
  the tower, in `<data>/san_message` unless the broker's data directory
  setting names another folder (Settings > Message Broker). A relative
  setting is inside `<data>`; an absolute one can be anywhere whose parent
  folder exists.
- `keyword_research/`: each keyword research's graph,
  `keyword_research/<id>/shard_0000.db` (Keyword Research above), deleted
  with its research, and `trends_options.json`, Google Trends' filter lists
  (locations, categories, time ranges, search types, and the regions of
  each country picked) as San Remote read them.

## Browser Remote Server

For when nothing else runs san_remote on this machine, the tower can run it
(the user, 2026-10-25): the hub the San Remote browser extension attaches to,
on `127.0.0.1:7476`, and the site services (Threads, X, Facebook, Vidara,
Medium, LinkedIn, TikTok, ChatGPT, Gemini, Grok, Claude), on
`127.0.0.1:7478`, as `san_remote serve` and `san_remote_apps api` run them
(through San Remote Apps' `server` package), so the extension, the CLI, the MCP
server and a San Remote connection find it at the usual addresses. The
Browser Remote Server page switches it on and off
(BrowserRemoteService), saved in `tower.json` as `browser_remote.active`, so
it starts with the tower; it shows the server URI to paste in the
extension's Server field, the API URI, and the attached browsers. When an
address is in use (san_remote already runs), it does not start and the page
says why. While it does not run in the tower, the page asks both addresses
whether a san_remote run outside the tower answers there, and shows the
browsers attached to that one (the user, 2026-10-25: it showed Off and no
browser while `san_remote serve` ran with Chrome attached). A fix to a site's steps needs the tower rebuilt, as the site code
is in the tower's binary.

Listen on (the user, 2026-10-28: "add setting for only localhost or all
network"; BrowserRemoteService's SetBrowserRemoteNetwork,
`browser_remote.network` in `tower.json`) is This computer only (127.0.0.1,
the default) or All networks:
- Both servers then listen on every address of this computer, at the same
  ports, behind san_remote's guard for the local network (`server.LANHandler`,
  `server.LANAPI`, `hub.GuardLAN`): Host may also be a private network's
  address or this machine's name, never another name, and the extension's
  Origin rule is the same. A browser on another computer can attach to it,
  or a tower elsewhere (the Raspberry Pi, which has no browser) can post
  through the browsers attached here, with a San Remote connection to
  `http://<this computer>:7478`. The site services still reach the hub at
  127.0.0.1.
- A change restarts a running server on its new addresses; when that fails,
  it goes on as it was and nothing is saved. A san_remote already answering
  on 127.0.0.1 at those ports is refused, as on loopback.
- The page asks before All networks, warns while it is on (there is no
  password: anyone on the network can run code in the attached browsers and
  post as the user), and lists the URIs at this computer's local network
  addresses. On Windows, the first listen on every address may bring up a
  Windows Firewall prompt for the tower's executable.

## Message broker

The tower uses one broker at a time (Settings > Message Broker, saved in
`tower.json` as `broker.remote`, `broker.uri` and `broker.data_dir`, all
kept whichever is in use):
- Inside the tower (the default): its own san_message broker, in the data
  directory.
- A separate server: a `san_message server` at a URI, http or https, such
  as `http://10.8.0.5:7070`. On another machine it must listen on an
  address this one reaches (`san_message server --listen 10.8.0.5:7070`,
  its VPN address); it has no access control of its own. The tower passes
  the MessageService calls made to it on to the server one by one (a
  Subscribe stream both ways), so the UI and the apps keep using the
  tower's address; apps may also go to the server directly. Its status
  shows the server's address instead of a size on disk.

Switching happens at once. The new broker is opened, or asked for its topics
(5 s), first; if it cannot open or does not answer, nothing changes. Then
MessageService goes to it, the broker inside the tower that was in use
closes (its pull subscribers are disconnected and reconnect), and the
workflows' triggers are made again in the new broker, at the end of its
topics. Nothing is moved or deleted: the topics and subscribers are those
of the broker in use, none in a new folder or server. A separate server
that stops answering does not stop the tower: the calls that reach it fail
with Unavailable, the status says Not answering, and the triggers' streams
keep trying.

San Message does not lock its folder, so point one tower at each broker
folder. Two towers on the same `--listen` cannot both start, since the
second fails to listen before it opens the broker.

## Files

- `protos/san/tower/v1/`: `tower.proto` (TowerService), `broker.proto`
  (BrokerService: the broker's settings, inside or a separate server, and
  its status: since when it is in use, its size on disk or the server's
  URI, topics and events published, subscribers, pull ones connected,
  those behind and those retrying) and `workflow.proto`
  (WorkflowService: the step kinds; list, create, get, update, switch on,
  delete; run, and list and get runs, one workflow's or, for the Workflow
  page's Logs, every workflow's or the active ones' (or, with `logs`, for
  the editor's Logs, one workflow's), and of any status or
  some, each then with its workflow's name and its log lines and their
  types (LogLevel, the Log step's Type: info, success, warning, failed,
  debug); a workflow's steps and links, and the
  Graph and RunSteps messages the database stores; a Setting with `storage`
  picks a storage), `connection.proto`
  (ConnectionService: list, create, update, delete, test; ConnectionSettings
  per type: San Remote, Telegram Bot, WhatsApp, Binance), `storage.proto`
  (StorageService: list, with the tower's data folder, create, update,
  delete; a storage's absolute path), `chat.proto` (ChatService: the
  chats, the workflows they can talk with, their messages and how the runs
  are doing, sending), `knowledge.proto` (KnowledgeService: list,
  create with its storage, delete, move, the knowledge's folders, and a
  knowledge's graph: sync, its nodes and links, a node, summarize) and
  `keyword_research.proto` (KeywordResearchService: the researches and
  their folders, Run, Explore from here, Stop, Clear, a research's graph,
  Trends' filter lists, and the WatchResearch and WatchResearches
  streams) and `backtest_analysis.proto` (BacktestAnalysisService: the
  folder picker, open a folder of San Backtest reports, a run, its candles
  and decision log, recent folders, the paper sessions as runs, and the
  WatchFolder stream) and `live_trading.proto` (LiveTradingService: the
  read-only monitor and its WatchMonitor stream, live candles, approaches,
  paper sessions with their WatchPaperSessions and WatchPaperSession
  streams, and Export).
  `buf.gen.yaml` makes their Go
  code (`gen/`) and the UI's TS client. `buf.gen.san_message.yaml` makes
  the UI's TS client for san_message's proto; the Go side uses san_message's
  own generated code.
- `cmd/san_tower/main.go`: the CLI (`serve`, `dev`, `status`; `dev --watch`
  in `devwatch.go`).
  - `serve` and `dev` open the database and the broker, then serve the
    tower with `san_message.ConfigureServer` (h2c, for the broker's
    Subscribe stream, and pings), and once it listens start the engine with
    the tower's own address (where the triggers stream from the broker
    inside it). On stop the engine closes first (the triggers' streams,
    then the runs), then the broker inside the tower, which ends the
    Subscribe streams still open.
  - `dev` serves the tower on `--listen` and runs Vite (`node
    node_modules/vite/bin/vite.js`, not npm, so stopping it leaves nothing
    behind) in the frontend's folder, found from the current folder up
    (`--frontend` to give it). `npm ci` runs first if `node_modules` is
    missing. Vite's proxy goes to this tower through `SAN_TOWER_SERVER`.
    When either one stops, so does the other; Ctrl+C stops both. A UI
    change reloads by itself; a Go change needs a restart.
  - `dev --watch` (`devwatch.go`; the user, 2026-10-26: the tower refreshes
    itself in dev, but not aggressively while Claude is implementing) runs
    the tower as a process of its own instead: `serve` built with `go build`
    from the source (`golang/apps/san_tower`, found from the current folder
    up) into a temporary folder. Every 0.5 s it looks at the source's Go
    files, go.mod and go.sum, and those of the modules go.mod replaces with
    a folder (San Remote, `../san_remote`, which the tower serves in its
    process), with the .js files beside Go files (San Remote's site
    scripts, go:embed); not hidden folders, node_modules or the data
    folder. Once they changed and then stayed the same for 2 s, it builds
    again, so several saves give one build, but only once the tower has no
    run in progress (TowerService's GetStatus, `runs_in_progress`, which
    counts an After Run topic trigger's run going on but not the events
    waiting in its topic; the
    user, 2026-10-27, before the PC runs out of memory): a build takes a few
    hundred MB for a minute, and Claude editing the tower through one of its
    runs would otherwise make one at each pause, of which only the last is
    used. It logs once that a change waits. A failed build is logged and the
    running tower goes on. A build that passes still waits until no run is
    in progress, since one may have started while it built: dev asks the
    tower for TowerService's Restart, which refuses while runs go on (the
    rule `san_tower restart` uses), and asks again every 0.5 s, logging why
    it waits. So Claude editing the tower through
    one of its own runs (Telegram, Claude Ask) is not cut short: the run
    ends, its reply gets out, then the tower restarts once, into the newest
    build. A tower that agreed stops by itself once its Tower Restart
    runs (Before) end, which dev waits for, up to 90 s, before it stops it.
    A tower that does not answer is stopped as it is. The new one
    starts on the same address (`SAN_TOWER_RESTARTED`, so it waits for the
    old one to let go). The tower it runs has `SAN_TOWER_DEV_CHILD` set: it
    stops when its stdin closes, which is how dev stops it (Windows cannot
    send a child Ctrl+C), so it also stops when dev ends however dev ends;
    and it takes a Restart as a stop, after which dev starts it again (from
    the newest build, so the UI's or `san_tower restart`'s Restart works
    too). One that has not stopped in 15 s is killed. One that fails by
    itself (a panic) is logged, and the next change starts it again.
    On Windows dev puts itself in a job object that kills what is in it
    when dev ends, however it ends (Ctrl+C, a closed window, Task Manager):
    Vite, the tower, a build, and what the tower started (claude). Vite
    shares the console, so its stdin does not close with dev. The builds'
    folder (`san_tower-dev-*` in the temporary folder) holds `dev.pid`;
    dev removes it when it ends, and at the start removes those whose dev
    is gone (one was left from a dev that was killed, 2026-10-27).
- `internal/server`: the HTTP server. It serves TowerService, BrokerService,
  WorkflowService (`workflow.go` the database's half, `engine.go` the
  engine's), ConnectionService (`connection.go`), BrowserRemoteService
  (`browser_remote.go`), StorageService (`storage.go`), ChatService
  (`chat.go`), KnowledgeService (`knowledge.go`), KeywordResearchService
  (`keyword_research.go`, its streams in `keyword_research_watch.go`; the
  lookups through a San Remote connection's TrendsService), MessageService
  and the UI behind `Guard`, which only accepts a loopback Host and
  loopback pages. `Close` ends the keyword research crawl and the watch
  streams before the HTTP server shuts down.
- `internal/backtestanalysis`: Backtest Analysis's readers of San
  Backtest's report files, read-only: `reports.go` (what a report is,
  run.json, the folder scan), `legacy.go` (summary.txt of reports before
  run.json), `run.go` (trades with their session, missed, equity with its
  drawdown and thinning, walk.csv), `candles.go` (candles.csv, higher
  timeframes, a small cache), `decisions.go` (decisions.jsonl by range or
  around a time), `folders.go` (the picker), `sibling.go` (a sibling
  report's candles for reports that saved none) and `paper.go` (the
  `paper:<id>` paths of paper sessions). `server/
  backtest_analysis.go` is its service (a type of its own,
  `analysisService`, since WorkflowService has a GetRun and a ListFolders
  too), the recent folders and the WatchFolder poll.
- `internal/livetrading`: Live Trading, read-only: `exness.go` (the
  read-only Exness interface), `monitor.go` (the account, positions and
  orders from the Events stream, REST fallback, ticks, reconnects),
  `manager.go` (sessions, approaches, restarts), `session.go` (a paper
  session's runner: warm-up, catch-up, a step per closed candle, the
  journal), `result.go` (a session as a san_backtest Result: the report
  view and Export), `clock.go` (the test clock), `safety_test.go` (no
  trading call) and `livefake/` (a fake Exness Access Point for tests).
  `server/live_trading.go` is its service; the store's
  `paper_session.go` keeps the sessions and their journals.
- `internal/keywordresearch`: Keyword Research's graphs (`graph.go`: a
  research's goraphdb graph, opened per use, its nodes and relationships,
  Leiden communities), the crawl (`crawl.go`: one at a time in the tower,
  the queue, Stop, the pace and backoff) and the watchers (`watch.go`: the
  in-process hub the pages' streams read).
- `internal/engine`: `kinds.go` the kinds of step and how each runs,
  `actions.go` HTTP Request and Publish to Topic, `social.go` the San Remote
  steps (clients of `san_remote_apps api`, the At times), `sites.go` the Medium,
  LinkedIn, TikTok, Instagram, YouTube, ChatGPT, Gemini, Grok and Claude
  (Browser) steps, `claude.go`
  Claude Ask (CLI), `run.go` running a
  graph (`Execute`, with an `Env` for connections, storages and publishing), `expr.go`
  CEL, `engine.go` runs (recorded in the store), the triggers' pull
  subscribers and their streams, and `publish` for Publish to Topic,
  `schedule.go` the Schedule steps' timers and their Every, `telegram.go`
  the Telegram steps and the bots' pollers (`SyncConnections`, after a
  connection changes), `towerchat.go` the Tower Chat steps and `Chat`, which
  keeps a message sent on the Chat page and starts its runs, `openai.go`
  the OpenAI API steps' servers and OpenAI Reply (`browserchat.go` the
  browser asks' Messages, `openaitools.go` the tools protocol,
  `openaiimages.go` the request's images).
- `internal/telegram`: the Bot API client (getMe, getUpdates,
  sendMessage); `telegramtest` is a fake Bot API for tests, which reach no
  Telegram.
- `internal/broker`: the broker the tower uses, inside it or a separate
  server. Its MessageService handler goes to the broker in use at each call,
  so `Set` can switch while the tower runs; for a separate server it is a
  relay (each call made to the server, a Subscribe stream relayed both
  ways). `NewClient` is a MessageService client that speaks h2c, as the
  streams need. `Publish` and `Status` work on either; `Status` counts from
  the topics and subscribers: a subscriber is behind when its pointer is not
  at its topic's end, retrying when it has a retry time.
- `internal/browserremote`: the San Remote server the tower runs when it is
  switched on: both addresses are taken before it serves, so one in use is
  an error rather than a server half up; off, it ends the browsers' streams
  and shuts down.
- `internal/settings`: `tower.json`, written whole through a temporary file;
  `Update` serializes the changes the parts of the tower save.
- `internal/store`: the database, `tower.db`. GORM with glebarez/sqlite (on
  modernc.org/sqlite, pure Go, so the build stays without cgo), WAL, one
  connection. A workflow is a row: id, name (unique, ignoring case, at most
  100 characters), its steps and links as one column (the proto Graph as
  protojson, through the `protojson` serializer in `protojson.go`; graphs
  saved earlier as snake_case JSON still load), active, created and updated
  times. An update checks that steps have an id of their own and a kind,
  and that links join steps that are there. A run (`run.go`) is a row too,
  its steps one protojson column (RunSteps). A connection
  (`connection.go`) is a row: name, type (a column, for lists of one type)
  and its ConnectionSettings as protojson. A storage (`storage.go`) is a
  row: name and path as given; the store knows its own folder (the data
  folder, made absolute), so it fills in each storage's absolute path
  (`AbsPath`) as it reads it. A Telegram message
  (`telegram.go`) is a row: connection, update id (kept once), chat id and
  @username, date, and the message's JSON. A chat of the Chat page
  (`towerchat.go`) is a row (name, workflow), and so is each of its
  messages (chat, from the user or the workflow, text, Markdown or not, the
  runs, time). A knowledge (`knowledge.go`) is a row: name, its storage and
  its folder. A keyword research (`keyword_research.go`) is a row: name,
  description, folder, seed, deep limit, Trends' filters, connection,
  status and message, last run, its graph's counts and the seed and
  filters it was made with (`graph_key`). Folders (`folder.go`) are three
  trees, the workflows' (`folders`), the knowledge's (`knowledge_folders`)
  and the keyword researches' (`keyword_research_folders`), with the same
  code (`folderTree`). Errors wrap `ErrNotFound`,
  `ErrInvalid` or `ErrExists`, which the server turns into Connect codes.
- `internal/web`: the embedded UI. `dist/` is the Vite build (git-ignored but
  for `.gitkeep`). Paths without a file extension get `index.html`, so the
  UI's routes can be reloaded and linked to. Before the first UI build the
  page answers 503.
