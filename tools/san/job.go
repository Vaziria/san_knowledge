package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"strings"
	"text/template"
)

// runnerDockerfile is the runner image; its tag is the hash of this text, so
// a changed Dockerfile builds a new image and an unchanged one is reused.
//
//go:embed e2e-runner/Dockerfile
var runnerDockerfile string

// runnerImage is the image name and tag on the e2e PC.
func runnerImage() string {
	sum := sha256.Sum256([]byte(runnerDockerfile))

	return "san-knowledge-e2e-runner:" + hex.EncodeToString(sum[:])[:12]
}

// containerPrefix names San Knowledge's containers there. Never "san-e2e-":
// warehouse_revamp's runner removes every container with that prefix when it
// takes the shared lock.
const containerPrefix = "sk-e2e-"

// The job's exit codes, besides the suites' own 0 (all passed) and 1 (one
// failed).
const (
	jobExitDocker = 3
	jobExitFiles  = 4
	jobExitImage  = 6
	jobExitCap    = 124
	jobExitSignal = 130
)

// jobReason says what a job exit code means.
func jobReason(code int) string {
	switch code {
	case 0:
		return "every suite passed"
	case 1:
		return "a suite failed"
	case jobExitDocker:
		return "docker does not answer for this user there"
	case jobExitFiles:
		return "the files there did not match what was sent; run again (the next run sends the folders whole)"
	case jobExitImage:
		return "the runner image did not build"
	case jobExitCap:
		return "the suites ran past the time cap"
	case jobExitSignal:
		return "the run was stopped"
	}

	return "the job stopped"
}

// jobParams fill run.sh and inner.sh.
type jobParams struct {
	Run        string
	Dir        string // under $HOME
	SharedLock string // under $HOME
	Sender     string
	Suites     []suite
	Roots      []string
	Headed     bool
	Display    string
	DisplayNum string
	Image      string
	Container  string
	CapSeconds int
}

func (p jobParams) SuiteList() string { return strings.Join(suiteNames(p.Suites), " ") }

func (p jobParams) RootList() string { return strings.Join(p.Roots, " ") }

// shq quotes a word for bash.
func shq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var jobFuncs = template.FuncMap{"q": shq}

// jobScript is run.sh: the whole run on the e2e PC, started detached
// (setsid), so a dropped SSH connection does not stop it. run.log is its
// output and exit (written last) its code.
var jobScript = template.Must(template.New("run.sh").Funcs(jobFuncs).Parse(`#!/usr/bin/env bash
# One San Knowledge e2e run on this PC, written by ` + "`san test e2e run`" + ` on the
# sending machine (tools/san/docs/readme.md in San Knowledge).
set -u
BASE="$HOME"/{{q .Dir}}
RUN={{q .Run}}
RUNDIR="$BASE/runs/$RUN"
TREE="$BASE/tree"
LOCK="$HOME"/{{q .SharedLock}}
CONTAINER={{q .Container}}
IMAGE={{q .Image}}
ROOTS={{q .RootList}}
T0=$SECONDS
echo $$ > "$RUNDIR/pid"
say() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*"; }
finish() {
  say "exit $1 after $((SECONDS - T0))s"
  echo "$1" > "$RUNDIR/exit.tmp" && mv "$RUNDIR/exit.tmp" "$RUNDIR/exit"
  exit "$1"
}
trap 'docker rm -f "$CONTAINER" >/dev/null 2>&1; say "✗ stopped by a signal"; finish {{.ExitSignal}}' TERM INT HUP

say "→ run $RUN: {{.SuiteList}}, from {{.Sender}}"
if ! docker info >/dev/null 2>&1; then
  say "✗ $(id -un) cannot reach docker here: $(docker info 2>&1 | grep -i -m1 -E 'permission|denied|cannot|error')"
  finish {{.ExitDocker}}
fi

# 1. One e2e run at a time on this PC, warehouse_revamp's included: the same
#    flock file. flock goes with its holder, so a dead run never blocks.
mkdir -p "$(dirname "$LOCK")"
exec 9>"$LOCK"
if ! flock -n 9; then
  say "⏳ waiting: another e2e run holds this PC — $(cat "$LOCK.json" 2>/dev/null)"
  W=$SECONDS
  until flock -w 300 9; do say "⏳ still waiting ($(( (SECONDS - W) / 60 )) min) — $(cat "$LOCK.json" 2>/dev/null)"; done
  say "→ the other run ended after a $((SECONDS - W))s wait; this one starts"
fi
cp "$RUNDIR/info.json" "$LOCK.json"
for c in $(docker ps -aq --filter 'name=^{{.Prefix}}' 2>/dev/null); do
  say "→ removing container $c, left by a run that is gone (this run holds the lock)"
  docker rm -f "$c" >/dev/null 2>&1
done
# The newest 10 runs are kept.
ls -1dt "$BASE"/runs/*/ 2>/dev/null | tail -n +11 | while read -r d; do rm -rf "$d"; done

# 2. The files: what changed since the last run, then the whole list checked.
forget() {
  # Drop this run's folders from the list of what the PC holds, so the next
  # run sends them whole.
  awk -v roots="$ROOTS" 'BEGIN { n = split(roots, r, " ") }
    { p = substr($0, 67); keep = 1; for (i = 1; i <= n; i++) if (index(p, r[i] "/") == 1) keep = 0; if (keep) print }' \
    "$BASE/tree.sha256" > "$BASE/tree.sha256.tmp" 2>/dev/null
  mv "$BASE/tree.sha256.tmp" "$BASE/tree.sha256"
}
touch "$BASE/tree.sha256"
mkdir -p "$TREE"
cd "$TREE" || finish {{.ExitFiles}}
xargs -0 -r rm -f -- < "$RUNDIR/delete.lst"
if ! tar -xzf "$RUNDIR/files.tgz" -C "$TREE" 2>"$RUNDIR/untar.log"; then
  say "✗ unpacking the files failed: $(head -3 "$RUNDIR/untar.log")"
  forget; finish {{.ExitFiles}}
fi
if ! sha256sum --quiet --strict -c "$RUNDIR/files.sha256" >"$RUNDIR/verify.log" 2>&1; then
  say "✗ $(grep -c -v ': OK$' "$RUNDIR/verify.log") files here do not match what was sent (another run changed them in between?): $(head -3 "$RUNDIR/verify.log" | tr '\n' ' ')"
  forget; finish {{.ExitFiles}}
fi
forget
cat "$RUNDIR/files.sha256" >> "$BASE/tree.sha256"
say "→ files ready: $(wc -l < "$RUNDIR/files.sha256") in $ROOTS ($(cat "$RUNDIR/sent"))"

# 3. The runner image, built once per Dockerfile.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  say "→ building the runner image $IMAGE (the first time takes minutes)"
  B0=$SECONDS
  timeout 3600 docker build -t "$IMAGE" - < "$RUNDIR/Dockerfile" >"$RUNDIR/build.log" 2>&1 \
    || { say "✗ the image build failed:"; tail -30 "$RUNDIR/build.log"; finish {{.ExitImage}}; }
  say "→ image built in $((SECONDS - B0))s"
fi

# 4. headless: false shows the browsers on this PC's own screen: the
#    desktop's X display and its cookie, mounted into the runner.
HEADED={{if .Headed}}1{{else}}0{{end}}
XMOUNT=()
if [ "$HEADED" = 1 ]; then
  XA=$(ls -t /run/user/"$(id -u)"/.mutter-Xwaylandauth.* 2>/dev/null | head -1)
  [ -z "$XA" ] && [ -f "$HOME/.Xauthority" ] && XA="$HOME/.Xauthority"
  if [ -n "$XA" ] && [ -S /tmp/.X11-unix/X{{.DisplayNum}} ]; then
    XMOUNT=(-v /tmp/.X11-unix:/tmp/.X11-unix -v "$XA:/tmp/.san-xauth:ro" -e DISPLAY={{q .Display}} -e XAUTHORITY=/tmp/.san-xauth)
    say "→ headed: the browsers show on display {{.Display}}"
  else
    HEADED=0
    say "⚠ headless: no desktop session answers on display {{.Display}} (nobody logged in?)"
  fi
fi

# 5. The suites, in the runner.
mkdir -p "$BASE/cache/home" "$RUNDIR/report"
say "→ suites: {{.SuiteList}}"
R0=$SECONDS
timeout {{.CapSeconds}} docker run --rm --init --ipc=host --name "$CONTAINER" --user "$(id -u):$(id -g)" \
  -v "$TREE:/work" -v "$BASE/cache:/cache" -v "$RUNDIR:/san-run" "${XMOUNT[@]}" \
  -e HOME=/cache/home -e SAN_E2E_HEADED="$HEADED" \
  "$IMAGE" bash /san-run/inner.sh
CODE=$?
docker rm -f "$CONTAINER" >/dev/null 2>&1
say "→ the runner ended (exit $CODE) after $((SECONDS - R0))s"
finish "$CODE"
`))

// innerScript is inner.sh, run inside the runner: each suite in turn from
// /work, its output in /san-run/report/<suite>.log.
var innerScript = template.Must(template.New("inner.sh").Funcs(jobFuncs).Parse(`#!/usr/bin/env bash
set -u
export SAN_E2E_PLACE=remote EXE= SAN_E2E_TMP=/san-run/tmp
export GOMODCACHE=/cache/gomod GOCACHE=/cache/gobuild npm_config_cache=/cache/npm
export PLAYWRIGHT_BROWSERS_PATH=/cache/ms-playwright GOFLAGS=-buildvcs=false
mkdir -p "$SAN_E2E_TMP" /san-run/report
FAILED=0
{{range .Suites}}S0=$SECONDS
echo "→ {{.Name}}"
(cd /work && bash /san-run/suites/{{.Name}}.sh) >/san-run/report/{{.Name}}.log 2>&1
C=$?
echo "$C" > /san-run/report/{{.Name}}.exit
echo "$((SECONDS - S0))" > /san-run/report/{{.Name}}.seconds
if [ "$C" = 0 ]; then
  echo "  ✓ {{.Name}} ($((SECONDS - S0))s)"
else
  echo "  ✗ {{.Name}}: exit $C ($((SECONDS - S0))s), its last lines:"
  tail -15 /san-run/report/{{.Name}}.log | sed 's/^/    /'
  FAILED=1
fi
{{end}}exit $FAILED
`))

// jobFiles renders the scripts a run sends: run.sh, inner.sh and one script
// per suite.
func jobFiles(p jobParams) (map[string][]byte, error) {
	data := struct {
		jobParams
		Prefix                                       string
		ExitDocker, ExitFiles, ExitImage, ExitSignal int
	}{p, containerPrefix, jobExitDocker, jobExitFiles, jobExitImage, jobExitSignal}

	out := map[string][]byte{}

	for name, t := range map[string]*template.Template{"run.sh": jobScript, "inner.sh": innerScript} {
		var b bytes.Buffer

		err := t.Execute(&b, data)
		if err != nil {
			return nil, err
		}

		out[name] = b.Bytes()
	}

	for _, s := range p.Suites {
		out["suites/"+s.Name+".sh"] = []byte(scriptFor(s))
	}

	out["Dockerfile"] = []byte(runnerDockerfile)

	return out, nil
}
