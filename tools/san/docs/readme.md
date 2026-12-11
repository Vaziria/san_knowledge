# San (tools/san).

## General.

`san` is San Knowledge's repo-level tool. Its first job is the heavy browser
e2e suites, which load a machine for minutes: `san test e2e run` runs them on
this machine, or **wholly on another PC** (the e2e PC) over SSH, as the
machine's own `development.yaml` at the repo root says. Its second is
[San Tower's releases](#release): `san release <tag>` builds them on this
computer, since the GitHub account's Actions jobs do not start.

- It is its own Go module (`tools/san/go.mod`); the repo root has no
  `go.mod` or `go.work`, and a root `go.work` would put every other module in
  workspace mode. `build.ps1` / `build.sh` vet and test it and build
  `bin/san.exe` and `bin/san` next to `bin/knowledge`. From `tools/san`,
  `go run . test e2e …` works too.
- It finds the checkout from the working directory up (the folder holding
  `tools/san/go.mod`), else from the binary (`bin/../`), or
  `$SAN_KNOWLEDGE_ROOT`.
- It was designed with the user on 2026-12-10, one decision at a time; the
  answers are in [Decisions](#decisions).

## Flow.

```mermaid
sequenceDiagram
    participant S as san (this machine)
    participant P as the e2e PC
    participant D as docker there
    S->>S: read development.yaml, list the suites' files (git ls-files)
    alt type local, or --local
        S->>S: each suite's script with Git Bash, report in .san/e2e_report/run/
    else type ssh
        S->>P: SSH login (password), docker info, within 10 s
        Note over S,P: unreachable - one line, exit 69, nothing ran
        S->>P: read tree.sha256 (what the PC already holds)
        S->>P: one tar: the changed files, what to delete, the full list, the scripts
        S->>P: setsid run.sh (the run goes on if SSH drops)
        P->>P: flock warehouse_revamp_e2e/run.lock (wait while another e2e run holds it)
        P->>P: apply the files, sha256sum -c the whole list
        P->>D: build the runner image once per Dockerfile
        P->>D: docker run sk-e2e-run, inner.sh: each suite in turn
        S->>P: poll run.log every 2 s until the exit file appears
        S->>P: tar of run.log and report/
        S->>S: .san/e2e_report/run/, the verdict line
    end
```

## development.yaml.

At the repo root, **gitignored** (it holds the e2e PC's password). Copy
`development.example.yaml` and fill it in. No file means everything runs here.
`$SAN_DEVCONFIG` names another file instead (a test, a second setup).

```yaml
e2e_test:
  type: ssh          # ssh: the suites run on the e2e PC. local: here
  headless: true     # false: browsers show on the screen of the machine that runs them
  ssh:
    host: 192.168.1.100
    user: pdc
    password: ""     # read only for the SSH login
    # port: 22
    # display: ":0"                                 # the PC's X display, for headless: false
    # dir: san_knowledge_e2e                        # San Knowledge's folder in that user's home
    # shared_lock: warehouse_revamp_e2e/run.lock    # the flock every e2e run there holds
```

- Unknown keys are refused (a typo must not fall back to a default).
- `type: ssh` needs `host`, `user` and `password`.
- **The password is never shown.** It is a type that prints as `***` in every
  format and in JSON. Errors about the file name keys and line numbers, never
  a value from it: YAML's own errors are rewritten (`cannot unmarshal !!str
  (a value) into int`), and an unknown key is named only when it looks like a
  key (lowercase letters and `_`), since the password could sit under a wrong
  key. The tests check every path with a password in the file.
- **`headless: false`** mounts the PC desktop's X display into the runner
  (`/tmp/.X11-unix`, the session's Xauthority) and sets `SAN_E2E_HEADED=1`.
  No suite shows its browser yet (piano's PDF checks need headless Chromium;
  the two extension suites start their own browser in their own repos), so
  `san` warns and they run headless.

## Suites.

`san test e2e list` shows them. Each is self-contained in one folder (its
root): no go.mod `replace` or import reaches outside it, so a run sends only
the roots.

| suite | root | what it runs |
| --- | --- | --- |
| `piano` | `golang/packages/san_piano` | `npm run build` (the page), `go build` the binary, `web/e2e/run.mjs` against `san_piano serve -test-input` on 127.0.0.1:7491 |
| `remote-worker` | `golang/packages/san_remote` (submodule) | a test build of the extension (`VITE_TEST_SERVICES=1`, server 127.0.0.1:7586), then `go test -run TestWorkerServices ./e2e` |
| `service-worker` | `typescripts/packages/connectrpc-service-worker` (submodule) | `npm run test:e2e` (Playwright Test with the example extension) |

Left out on purpose:

- `san_remote/e2e` and `san_remote_apps/e2e` drive the user's real signed-in
  Chrome and live accounts (`SAN_REMOTE_E2E=1`): never on another PC.
- the san_acceptance extension's `e2e/pages.mjs` needs a seeded demo server
  that nothing builds yet, and san_acceptance is beta (CLAUDE.md).

Every suite script starts with a prelude (`set -euo pipefail`) and runs from
the root of the files with bash:

- `npm_deps`: here, an existing `node_modules` is used as is and a missing one
  is installed with `npm ci`, so a run never replaces the user's. On the e2e
  PC `node_modules` stays between runs and is installed again only when
  `package-lock.json` changes (its hash in `node_modules/.san-e2e-lock`).
- `pw_install`: the Chromium of the folder's own Playwright version
  (`npx playwright-core install chromium` / `npx playwright install
  chromium`), a no-op when it is there. The suites pin different Playwright
  versions, so the runner image's own browsers are not used.
- `EXE` is `.exe` on Windows; `SAN_E2E_PLACE` is `local` or `remote`;
  `SAN_E2E_TMP` is the run's scratch folder.

Here the scripts run with Git Bash (`$SAN_BASH`, else `bin\bash.exe` next to
git, never `System32\bash.exe`, which is WSL). Ctrl+C stops the suite and
everything it started (`taskkill /T`, or the process group off Windows).

## What is sent.

The files of the suites' roots **as they are on disk**, committed or not
(`git ls-files --cached --others --exclude-standard`, run in each root, so a
submodule lists its own files):

- never what git ignores, `node_modules`, `.env` / `.env.*`, `browser_profiles`;
- a text file git keeps with LF but this Windows checkout has with CRLF
  (`git ls-files --eol`: `i/lf w/crlf`), and a new text file with CRLF, goes
  as LF, as a Linux checkout has it; binary files go as they are;
- mode 0755 for `*.sh` and files git keeps executable, else 0644.

The PC keeps `tree.sha256`, the list (sha256sum's format) of every file `san`
sent. A run reads it first and sends only files that are new or changed, and
names the files under its roots that are gone here. The PC applies them, then
checks **the whole list of the run's roots** with `sha256sum -c`: if another
run changed a file in between, the run stops (exit 4) and those roots are
dropped from `tree.sha256`, so the next run sends them whole. Files the suites
make there (`node_modules`, `bin/`, `dist/`) are never in the list and stay.

## On the e2e PC.

```
~/san_knowledge_e2e/
  tree/            the suites' roots, kept between runs
  tree.sha256      what san sent there
  runs/<run>/      run.sh, inner.sh, suites/*.sh, Dockerfile, info.json,
                   files.tgz, files.sha256, delete.lst, run.log, exit, report/
  cache/           gomod, gobuild, npm, ms-playwright, home: kept between runs
~/warehouse_revamp_e2e/run.lock       the shared flock (and run.lock.json, its holder)
```

- `<run>` is `<yyyymmdd-hhmmss>-<this machine's name>`. The newest 10 runs
  are kept.
- **One e2e run at a time on that PC, warehouse_revamp's included**: `run.sh`
  takes the same `flock` file warehouse_revamp's runner takes
  (`~/warehouse_revamp_e2e/run.lock`) and writes `run.lock.json` with its
  `info.json` (`"repo": "san_knowledge"`), so a waiting run on either side
  says who holds the PC. It waits, saying so every 5 minutes. flock goes with
  its holder, so a dead run never blocks.
- **Containers are named `sk-e2e-<run>`, never `san-e2e-`**: warehouse_revamp's
  runner removes every `san-e2e-*` container when it takes the lock. A run
  holding the lock removes the `sk-e2e-*` containers a dead run left.
- The runner image `san-knowledge-e2e-runner:<12 hex of the Dockerfile's
  sha256>` is built from `e2e-runner/Dockerfile` (embedded in the binary)
  when that tag is missing: Playwright's image for Node and Chromium's system
  libraries, plus Go (`GOTOOLCHAIN=auto`) and git. It runs as the SSH user's
  uid, with `--init --ipc=host`, the tree at `/work`, the cache at `/cache`,
  the run folder at `/san-run`.
- The suites get 60 minutes together (`timeout`, exit 124).
- `run.sh` starts with `setsid`, so a dropped SSH connection does not stop it;
  `san` dials again (5 tries) and goes on following `run.log`. Ctrl+C here
  sends SIGTERM to the run's process group there; its trap removes the
  container and writes exit 130.
- **`san test e2e follow <run>` picks a run up again** when no `san` here
  follows it any more (this machine's `san` was stopped or killed, or the
  connection gave up): it reads the run's `info.json`, prints its `run.log`
  from the start until the exit file appears, fetches the report into
  `.san/e2e_report/<run>/` and gives the same verdict and exit code as `run`. Its
  Ctrl+C only detaches; the run goes on. `run` prints the command with the
  run id right after starting, and so do a lost connection and a detach. A
  run that waits on warehouse_revamp's lock can wait for a whole warehouse
  full run (half an hour or more): never start one under a time limit.

## Report.

Both places write the same report, `.san/e2e_report/<run>/` at the repo root
(gitignored; under the hidden `.san/` so `knowledge sync`, which reads every
`.md` outside hidden folders, never takes a report's `summary.md` into the
graph): `summary.md` (one row per suite), `result.json`,
`report/<suite>.log` and `.exit`, plus `run.log` (and `build.log` /
`verify.log` when they exist) for a run on the PC. The suites' scripts are in
`suites/` for a local run, in the run folder on the PC otherwise.

## Exit codes.

| code | meaning |
| --- | --- |
| 0 | every suite passed; a release built or published |
| 1 | a suite failed, or the run stopped before every suite ran; a release's build, checks or upload failed |
| 2 | usage, or development.yaml cannot be used (or `follow` without `type: ssh`); a release that must not start (see [Release](#release)) |
| 69 | the e2e PC cannot be used (dial, login, host key or docker): nothing ran there or here; `--local` runs here |

The job on the PC exits 3 (docker does not answer), 4 (the files did not
match), 6 (the image did not build), 124 (the time cap), 130 (stopped); `san`
names it in the verdict line.

## Host key.

The PC's key is checked against `~/.ssh/known_hosts` and `.san/known_hosts`
(gitignored). An unknown host is trusted on first contact and written to
`.san/known_hosts` with one line saying so; a key that CHANGED is refused
(exit 69) with the file to fix.

## Release.

San Tower's releases (the tower for Windows, Linux and the Raspberry Pi, with
the San Remote extension) were made by `.github/workflows/release.yml` on a
pushed tag. Since 2026-10-25 the account's Actions jobs do not start
(billing), so v1.7.0 and v1.8.0 were built and uploaded by hand and v1.9.0
was left with no files, which broke `san_tower update` (it installs GitHub's
latest release, by the file names below). `san release` does what the
workflow did, on this computer, in two steps:

```mermaid
sequenceDiagram
    participant S as san release
    participant G as git and gh
    participant H as GitHub
    S->>G: gh auth status; fetch main; tags here and there; gh release view
    Note over S: refuse (exit 2) unless main is GitHub's, the tag is new and newer, no release yet
    S->>S: clean checkout of GitHub's main (cache folder), san_remote and san_message at their pins
    S->>S: tower build.ps1 (UI, vet, test, 3 binaries stamped with the tag); extension npm ci + build
    S->>S: package the 4 files into .san/release/tag/, check them, tag the commit HERE
    Note over S: --publish, a separate command
    S->>H: same commit as GitHub's main? files unchanged? then push the tag
    S->>H: gh release create --verify-tag --latest with the 4 files and notes.md
    S->>H: read back releases/latest: this tag, 4 files of the right sizes
```

**`san release <tag>`** (the build):

- Refuses (exit 2), before building anything, when: the tag is not
  `vN.N.N` (no pre-releases: the updater only installs the latest); `gh` is
  not logged in; this checkout's `main` is not GitHub's `main` after a fetch
  (it names how many commits ahead and behind); the tag exists here or on
  GitHub; it is not newer than every `v` tag (towers only move up); GitHub
  already has a release of it. It warns when `release.yml` at that commit
  still starts on a tag push.
- Builds **GitHub's main in a clean checkout** in the user cache folder
  (`%LOCALAPPDATA%\san_knowledge\release\<tag>`, outside the repo, removed
  after), sharing this checkout's objects, with `san_remote` and
  `san_message` cloned at their pinned commits. Nothing of the working folder
  goes in (uncommitted edits, an old UI build, `node_modules`), and the
  tower's own `bin/`, which a running tower may be using, is not touched.
- Runs the tower's `build.ps1` (`build.sh` off Windows) with
  `SAN_TOWER_VERSION=<tag>`, then the extension's `npm ci` and `npm run
  build`. Their output goes to `.san/release/<tag>/build.log`; a failure
  prints its last 30 lines and exits 1. Ctrl+C stops the whole process tree.
- Packages the 4 files as `release.yml` does, in Go (so the Linux binaries
  keep their executable bit without a Linux machine):

  | file | holds |
  | --- | --- |
  | `san_tower-<tag>-windows-amd64.zip` | `san_tower/`: `san_tower.exe`, `start.bat` (CRLF), `README.txt`, `san_remote_extension/` |
  | `san_tower-<tag>-linux-amd64.tar.gz` | `san_tower/`: `san_tower` (0755), `README.txt`, `san_remote_extension/` |
  | `san_tower-<tag>-linux-arm64.tar.gz` | the same for the Raspberry Pi |
  | `san_remote_extension-<tag>.zip` | the extension's files at the top |

  `README.txt` and `start.bat` come from `golang/apps/san_tower/release/` as
  committed. The extension's `manifest.json` gets `version` 1.2.3 and
  `version_name` v1.2.3, keys in their order (as the workflow's jq).
- Checks every file before anything is tagged: all entries under
  `san_tower/`; the binary at its top for the right OS and CPU (`go version
  -m`), stamped with the tag, built from the commit with **no local changes**
  (`vcs.revision`, `vcs.modified=false`); the Linux binaries executable;
  `README.txt` as committed; `start.bat` with CRLF; the manifest's version in
  both copies of the extension; and the binary for this machine run with
  `--version`, which must print the tag (what `san_tower update` checks
  before it installs one). A failed check exits 1 and writes no
  `release.json`, so `--publish` cannot take the files.
- Then writes `release.json` (tag, commit, each file's size and SHA-256) and
  `notes.md` (the workflow's text; add a "What's new" before publishing),
  makes the annotated tag **here only**, and prints the next command.

**`san release <tag> --publish`** refuses (exit 2) when there is no build of
the tag, a file's size or checksum changed, the tag here is not at the
build's commit, GitHub's `main` moved since the build, GitHub has the tag at
another commit, or a release of it exists. It pushes the tag (no password
prompt: git uses gh's login), runs `gh release create <tag> <4 files> -R
Vaziria/san_knowledge --title "San Tower <tag>" --notes-file notes.md
--verify-tag --latest`, then reads `releases/latest` back: it must be this
tag with the 4 files at their sizes. When the upload fails after the tag is
pushed, `--publish` again carries on from the pushed tag (a half-made
release is deleted first with `gh release delete`).

To build a tag again, delete it here first (`git tag -d <tag>`): the build
refuses a tag that exists.

## Defaults.

| setting | default |
| --- | --- |
| no development.yaml | every suite runs here |
| `e2e_test.type` | `local` |
| `e2e_test.headless` | `true` |
| `e2e_test.ssh.port` | `22` |
| `e2e_test.ssh.display` | `:0` |
| `e2e_test.ssh.dir` | `san_knowledge_e2e` |
| `e2e_test.ssh.shared_lock` | `warehouse_revamp_e2e/run.lock` |
| SSH dial and login | 10 s |
| poll of `run.log` | every 2 s |
| suites per run on the PC | 60 min |
| runs kept on the PC | 10 |
| a run's report | `.san/e2e_report/<run>/` |
| a release's clean checkout | `<user cache>/san_knowledge/release/<tag>`, removed after |
| a release's files | `.san/release/<tag>/` (gitignored, hidden from knowledge sync) |
| `gh` | `gh` on PATH, or `$SAN_GH` |

## CLI.

```sh
bin/san.exe test e2e list                      # the suites, and where a run goes
bin/san.exe test e2e run --dry-run             # where, the files per root, the image; runs and sends nothing, no network
bin/san.exe test e2e run                       # every suite, where development.yaml says
bin/san.exe test e2e run piano service-worker  # some suites (run order stays the table's)
bin/san.exe test e2e run --local               # here this time, whatever development.yaml says
bin/san.exe test e2e follow 20261210-165745-desktop-1nspskq   # pick up a run on the e2e PC again (Ctrl+C detaches)
bin/san.exe release v1.10.0                    # build, package and check San Tower v1.10.0 from GitHub's main; tag it here
bin/san.exe release v1.10.0 --publish          # push the tag and make the GitHub release from those files
```

## Testing.

`go test ./...` (in `build.ps1`) covers the file, the password never
printing, file listing and line endings, the plan of what to send, the
scripts (`bash -n`), the SSH login, host keys, following a log, detaching and
`follow` picking up a finished run against an SSH server inside the test, and
local runs with stand-in suites. No test reads the checkout's own
development.yaml (the test helper refuses to).

The release tests run `san release` against a small repo shaped like this
one, its "GitHub" a bare repo and `gh` a stand-in (`testdata/fakegh`: auth,
release view and create with `--verify-tag` against the bare repo, and
`releases/latest`), with stand-in builds that make real Go binaries for the
three targets. They cover the build and publish end to end (the archives'
folders, modes, start.bat's CRLF, the manifest), every refusal, a failed
build, binaries not stamped or built with local changes, a file changed or
GitHub's main moved before publishing, a retry after a failed upload, and
that `release.yml` starts by hand only.

`run.sh` itself is checked against a stand-in e2e PC on this machine's
docker, `testdata/fakepc`: Ubuntu with sshd and the docker CLI on the host's
socket, its home at the same path in the container and on the docker host
(`/var/lib/sk-fakepc`) so `docker run -v` mounts the right folders.

```sh
docker build -t sk-fakepc:test tools/san/testdata/fakepc
docker run -d --name sk-fakepc -p 127.0.0.1:2222:22 -v /var/run/docker.sock:/var/run/docker.sock \
  -v /var/lib/sk-fakepc:/var/lib/sk-fakepc sk-fakepc:test
# a development.yaml for it: host 127.0.0.1, port 2222, user pdc, password fakepc-password
SAN_DEVCONFIG=<that file> bin/san.exe test e2e run
```

## Decisions.

The user, 2026-12-10, one question at a time:

1. Scope: local dev settings **plus running tests on another PC**, like
   warehouse_revamp's `development.yaml`.
2. What runs there: **only the heavy browser e2e** (the suites above);
   `go test`, Hai Tukang's DB tests and npm unit tests stay here.
3. Which PC: **the same Linux PC warehouse_revamp uses**, in its own folder.
4. Sharing it: **take warehouse_revamp's lock**, so the two never run at once.
5. What is sent: **the files as they are on disk**, uncommitted work included.
6. Login: **the password in the gitignored development.yaml** (not an SSH key).
7. Home: **a repo-level tool, `tools/san`** (`bin/san.exe`), not a package.
8. **`development.example.yaml` committed**, `development.yaml` gitignored.

Releases, the user, 2026-12-11:

1. First release: **a new v1.10.0 from main**, not v1.9.0's files.
2. Built from **a clean checkout of the tag** outside the working folder.
3. The tag: **`san release` makes it**, and pushes it only when publishing.
4. `release.yml`: **started by hand only** (`workflow_dispatch` with a tag).
5. Publishing: **two steps**, build and check, then `--publish`.

## Limitations.

- No suite shows its browser for `headless: false` yet (see above); the X
  display plumbing is there for the first one that does.
- piano's timing checks (the metronome's first click within 30 ms on five
  cold starts, clicks 500 ± 5 ms apart, and the notes of a played take) fail
  on a busy machine, with the original `run.mjs` too (checked 2026-12-10:
  they passed here on a quiet machine, and failed here and on the stand-in
  PC under load). On the e2e PC the metronome passed all five. "stopped take
  has 11 notes" read `.docbar .meta` once right after Stop and could catch
  the recording hint; since 2026-12-10 it waits up to 5 s for the count.
  Its other checks pass on Linux. Off Windows the page says
  "MIDI input is only supported on Windows" instead of "No piano found"
  (`san_piano.ErrUnsupported`), and `run.mjs` expects that there.
- The PC is assumed linux/amd64 (the Go download in the Dockerfile).
