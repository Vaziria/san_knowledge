package main

import (
	"fmt"
	"sort"
	"strings"
)

// suite is one heavy browser e2e suite. Its Script runs with bash from the
// root of the files (the checkout here, the copy on the e2e PC), after
// scriptPrelude. Root is the folder sent to the e2e PC: every suite is
// self-contained in it (no go.mod replace or import reaches outside).
type suite struct {
	Name  string
	Root  string
	About string
	// Headed is true when the suite opens its browser on screen for
	// headless: false (SAN_E2E_HEADED=1). None does yet: piano's PDF checks
	// need headless Chromium, and the extension suites start their own
	// browser in their (submodule) repos.
	Headed bool
	Script string
}

// suites are the browser e2e suites san runs, in run order. Left out on
// purpose: san_remote/e2e and san_remote_apps/e2e (they drive the user's
// real signed-in Chrome and live accounts, never on another PC) and the
// san_acceptance extension's e2e/pages.mjs (it needs a seeded demo server
// that nothing builds yet, and san_acceptance is beta: CLAUDE.md).
var suites = []suite{
	{
		Name:  "piano",
		Root:  "golang/packages/san_piano",
		About: "San Piano's page in Chromium against san_piano serve -test-input (web/e2e/run.mjs)",
		Script: `cd golang/packages/san_piano/web
npm_deps
pw_install playwright-core
npm run build
cd ..
go build -o "bin/san_piano$EXE" ./cmd/san_piano
cd web
npm run e2e
`,
	},
	{
		Name:  "remote-worker",
		Root:  "golang/packages/san_remote",
		About: "San Remote's worker services through a test build of the extension (e2e TestWorkerServices)",
		Script: `cd golang/packages/san_remote/extension
npm_deps
pw_install playwright-core
D="$SAN_E2E_TMP/san_remote-testdist"
VITE_DEFAULT_SERVER=http://127.0.0.1:7586/san_remote VITE_TEST_SERVICES=1 npx vite build --outDir "$D" --emptyOutDir
cd ..
SAN_REMOTE_WORKER_E2E=1 SAN_REMOTE_E2E_EXTENSION="$D" go test -count=1 -run TestWorkerServices -v -timeout 5m ./e2e
`,
	},
	{
		Name:  "service-worker",
		Root:  "typescripts/packages/connectrpc-service-worker",
		About: "connectrpc-service-worker's example extension in Playwright (npm run test:e2e)",
		Script: `cd typescripts/packages/connectrpc-service-worker
npm_deps
pw_install playwright
npm run test:e2e
`,
	},
}

// scriptPrelude comes before every suite's Script. SAN_E2E_PLACE is "local"
// or "remote"; EXE is ".exe" on Windows. On the e2e PC the node_modules a
// suite installs are kept between runs and installed again only when its
// package-lock.json changes; here an existing node_modules is used as is
// (as the packages' build scripts do), so a run never replaces the user's.
// Both places install the Chromium of the suite's Playwright version when it
// is missing.
const scriptPrelude = `set -euo pipefail
npm_deps() {
  if [ "$SAN_E2E_PLACE" = local ]; then
    [ -d node_modules ] || npm ci --no-audit --no-fund
    return 0
  fi
  local h
  h=$(sha256sum package-lock.json | cut -c1-64)
  if [ "$(cat node_modules/.san-e2e-lock 2>/dev/null)" != "$h" ]; then
    echo "→ npm ci ($(pwd))"
    npm ci --no-audit --no-fund
    echo "$h" > node_modules/.san-e2e-lock
  fi
}
pw_install() {
  # Playwright's Chromium for this folder's playwright version (a no-op when
  # it is there: ~/.cache/ms-playwright, %LOCALAPPDATA%\ms-playwright, or
  # /cache/ms-playwright on the e2e PC).
  npx --no-install "$1" install chromium
}
`

// scriptFor is the whole bash script of one suite.
func scriptFor(s suite) string {
	return "# san test e2e: suite " + s.Name + " (" + s.Root + ")\n" + scriptPrelude + s.Script
}

// headedNote is the warning for headless: false when none of the suites can
// show its browser; "" otherwise.
func headedNote(cfg devConfig, ss []suite) string {
	if !cfg.Headed() {
		return ""
	}

	for _, s := range ss {
		if s.Headed {
			return ""
		}
	}

	return "⚠ headless: false, but none of these suites can show its browser yet; they run headless\n"
}

// pickSuites returns the named suites in run order, or all of them for no
// names. An unknown name is refused with the list.
func pickSuites(names []string) ([]suite, error) {
	if len(names) == 0 {
		return suites, nil
	}

	want := map[string]bool{}

	for _, n := range names {
		found := false

		for _, s := range suites {
			if s.Name == n {
				found = true
			}
		}

		if !found {
			return nil, fmt.Errorf("no suite %q: the suites are %s", n, strings.Join(suiteNames(suites), ", "))
		}

		want[n] = true
	}

	var out []suite

	for _, s := range suites {
		if want[s.Name] {
			out = append(out, s)
		}
	}

	return out, nil
}

func suiteNames(ss []suite) []string {
	names := make([]string, len(ss))
	for i, s := range ss {
		names[i] = s.Name
	}

	return names
}

// rootsOf are the distinct folders the suites need, sorted.
func rootsOf(ss []suite) []string {
	seen := map[string]bool{}

	var roots []string

	for _, s := range ss {
		if !seen[s.Root] {
			seen[s.Root] = true
			roots = append(roots, s.Root)
		}
	}

	sort.Strings(roots)

	return roots
}
