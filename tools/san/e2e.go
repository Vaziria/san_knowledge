package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// reportDir is where a run's report lands here: .san/e2e_report/<run>/ at
// the repo root (gitignored), whether the suites ran here or on the e2e PC.
// Under the hidden .san/, so knowledge sync never reads its summary.md.
const reportDir = ".san/e2e_report"

// suiteCap bounds all the suites of one run on the e2e PC.
const suiteCap = 60 * time.Minute

// suiteResult is one suite of a finished run.
type suiteResult struct {
	Name    string `json:"name"`
	Exit    int    `json:"exit"`
	Seconds int    `json:"seconds"`
	// Ran is false for a suite the run never reached.
	Ran bool `json:"ran"`
}

// runID names a run: when and from which machine.
func runID(now time.Time) string {
	host, _ := os.Hostname()
	host = regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(host, "-")
	host = strings.Trim(host, "-")

	if host == "" {
		host = "here"
	}

	return now.Format("20060102-150405") + "-" + strings.ToLower(clip(host, 30))
}

// printList is `san test e2e list`.
func printList(out io.Writer, cfg devConfig) {
	fmt.Fprintln(out, "suites, in run order:")

	for _, s := range suites {
		headed := ""
		if s.Headed {
			headed = " (shows its browser for headless: false)"
		}

		fmt.Fprintf(out, "  %-15s %s\n  %-15s %s%s\n", s.Name, s.Root, "", s.About, headed)
	}

	fmt.Fprintf(out, "\na run goes to %s%s; --local runs here\n", cfg.Where(), configNote(cfg))
}

func configNote(cfg devConfig) string {
	if cfg.file == "" {
		return " (no development.yaml)"
	}

	return " (" + filepath.Base(cfg.file) + " type: " + cfg.E2E.Type + ")"
}

// runOptions are `san test e2e run`'s flags.
type runOptions struct {
	Local  bool
	DryRun bool
	Names  []string
}

// runE2E is `san test e2e run`. It returns the exit code: 0 every suite
// passed, 1 one failed or the run stopped, 69 the e2e PC is unreachable.
func runE2E(ctx context.Context, root string, cfg devConfig, opt runOptions, out io.Writer) (int, error) {
	ss, err := pickSuites(opt.Names)
	if err != nil {
		return 2, err
	}

	remote := cfg.Remote() && !opt.Local
	id := runID(time.Now())

	if opt.DryRun {
		return 0, dryRun(root, cfg, ss, remote, id, out)
	}

	var (
		results []suiteResult
		jobExit int
	)

	start := time.Now()

	fmt.Fprint(out, headedNote(cfg, ss))

	if remote {
		results, jobExit, err = runRemote(ctx, root, cfg, ss, id, out)
	} else {
		results, err = runLocal(ctx, root, cfg, ss, id, out)
	}

	var un *unreachable
	if errors.As(err, &un) {
		return exitUnreachable, err
	}

	if err != nil && results == nil {
		return 1, err
	}

	place := "here"
	if remote {
		place = "on " + cfg.E2E.SSH.String()
	}

	dir := filepath.Join(root, reportDir, id)
	writeSummary(dir, place, results, jobExit, time.Since(start))

	code := verdict(out, place, results, jobExit, filepath.ToSlash(filepath.Join(reportDir, id)))
	if err != nil {
		fmt.Fprintf(out, "✗ %v\n", err)

		code = 1
	}

	return code, nil
}

// verdict prints the last line and returns the exit code.
func verdict(out io.Writer, place string, results []suiteResult, jobExit int, rel string) int {
	var failed, missing []string

	for _, r := range results {
		switch {
		case !r.Ran:
			missing = append(missing, r.Name)
		case r.Exit != 0:
			failed = append(failed, r.Name)
		}
	}

	switch {
	case len(failed) > 0:
		fmt.Fprintf(out, "✗ %d of %d suites failed %s: %s (report: %s)\n", len(failed), len(results), place,
			strings.Join(failed, ", "), rel)
	case len(missing) > 0 || jobExit != 0:
		fmt.Fprintf(out, "✗ the run %s stopped before %s ran: %s (exit %d; report: %s)\n", place,
			strings.Join(missing, ", "), jobReason(jobExit), jobExit, rel)
	default:
		fmt.Fprintf(out, "✓ %d suites passed %s (report: %s)\n", len(results), place, rel)

		return 0
	}

	return 1
}

// writeSummary writes summary.md and result.json into the run's report.
func writeSummary(dir, place string, results []suiteResult, jobExit int, took time.Duration) {
	_ = os.MkdirAll(dir, 0o755)

	var b strings.Builder

	fmt.Fprintf(&b, "# e2e run %s\n\nRan %s in %s.\n\n| suite | result | seconds | log |\n| --- | --- | --- | --- |\n",
		filepath.Base(dir), place, took.Round(time.Second))

	for _, r := range results {
		res := "pass"

		switch {
		case !r.Ran:
			res = "not run"
		case r.Exit != 0:
			res = fmt.Sprintf("FAIL (exit %d)", r.Exit)
		}

		fmt.Fprintf(&b, "| %s | %s | %d | [report/%s.log](report/%s.log) |\n", r.Name, res, r.Seconds, r.Name, r.Name)
	}

	if jobExit > 1 {
		fmt.Fprintf(&b, "\nThe job ended with exit %d: %s.\n", jobExit, jobReason(jobExit))
	}

	_ = os.WriteFile(filepath.Join(dir, "summary.md"), []byte(b.String()), 0o644)

	data, _ := json.MarshalIndent(struct {
		Place   string        `json:"place"`
		JobExit int           `json:"job_exit"`
		Seconds int           `json:"seconds"`
		Suites  []suiteResult `json:"suites"`
	}{place, jobExit, int(took.Seconds()), results}, "", "  ")
	_ = os.WriteFile(filepath.Join(dir, "result.json"), data, 0o644)
}

// dryRun says what a real run would do, without running or sending
// anything (and without connecting to the e2e PC).
func dryRun(root string, cfg devConfig, ss []suite, remote bool, id string, out io.Writer) error {
	if remote {
		p := cfg.E2E.SSH
		fmt.Fprintf(out, "→ where: the e2e PC %s, in ~/%s (it waits on ~/%s, the lock every e2e run there holds)\n",
			p, p.Dir, p.SharedLock)
	} else {
		bash, err := findBash()
		if err != nil {
			return err
		}

		fmt.Fprintf(out, "→ where: this machine, with %s\n", bash)
	}

	fmt.Fprintf(out, "→ headless: %t\n", !cfg.Headed())
	fmt.Fprint(out, headedNote(cfg, ss))
	fmt.Fprintf(out, "→ suites: %s\n", strings.Join(suiteNames(ss), ", "))

	if remote {
		roots := rootsOf(ss)

		files, err := collectFiles(root, roots)
		if err != nil {
			return err
		}

		for _, r := range roots {
			n, total := 0, int64(0)

			for _, f := range files {
				if strings.HasPrefix(f.Path, r+"/") {
					n++
					total += int64(len(f.Data))
				}
			}

			fmt.Fprintf(out, "  %-48s %5d files, %s\n", r, n, size(total))
		}

		fmt.Fprintf(out, "→ a real run sends only the files that changed since the PC last got them (it reads the PC's "+
			"list first), then runs the suites in the image %s\n", runnerImage())
	}

	fmt.Fprintf(out, "→ the report would be %s\n", filepath.ToSlash(filepath.Join(reportDir, id)))
	fmt.Fprintln(out, "(dry run: nothing ran, nothing was sent)")

	return nil
}

// runLocal runs the suites on this machine, one after another, each with
// bash from the repo root.
func runLocal(ctx context.Context, root string, cfg devConfig, ss []suite, id string, out io.Writer) ([]suiteResult, error) {
	bash, err := findBash()
	if err != nil {
		return nil, err
	}

	dir := filepath.Join(root, reportDir, id)
	tmp := filepath.Join(dir, "tmp")

	for _, d := range []string{filepath.Join(dir, "suites"), filepath.Join(dir, "report"), tmp} {
		err = os.MkdirAll(d, 0o755)
		if err != nil {
			return nil, err
		}
	}

	headed := "0"
	if cfg.Headed() {
		headed = "1"
	}

	fmt.Fprintf(out, "→ run %s here: %s\n", id, strings.Join(suiteNames(ss), ", "))

	results := make([]suiteResult, len(ss))
	for i, s := range ss {
		results[i] = suiteResult{Name: s.Name}
	}

	for i, s := range ss {
		if ctx.Err() != nil {
			return results, errors.New("stopped")
		}

		script := filepath.Join(dir, "suites", s.Name+".sh")

		err = os.WriteFile(script, []byte(scriptFor(s)), 0o644)
		if err != nil {
			return results, err
		}

		logPath := filepath.Join(dir, "report", s.Name+".log")

		code, secs, err := runSuiteHere(ctx, bash, root, script, logPath, []string{
			"SAN_E2E_PLACE=local",
			"EXE=" + exeSuffix(),
			"SAN_E2E_TMP=" + filepath.ToSlash(tmp),
			"SAN_E2E_HEADED=" + headed,
		})
		if err != nil {
			return results, err
		}

		results[i] = suiteResult{Name: s.Name, Exit: code, Seconds: secs, Ran: true}
		_ = os.WriteFile(filepath.Join(dir, "report", s.Name+".exit"), []byte(strconv.Itoa(code)+"\n"), 0o644)

		if code == 0 {
			fmt.Fprintf(out, "  ✓ %s (%ds)\n", s.Name, secs)
		} else {
			fmt.Fprintf(out, "  ✗ %s: exit %d (%ds), its last lines:\n", s.Name, code, secs)
			printTail(out, logPath, 15)
		}
	}

	return results, nil
}

// runSuiteHere runs one suite's script, its output into logPath.
func runSuiteHere(ctx context.Context, bash, root, script, logPath string, env []string) (int, int, error) {
	log, err := os.Create(logPath)
	if err != nil {
		return 0, 0, err
	}

	defer func() { _ = log.Close() }()

	cmd := exec.Command(bash, filepath.ToSlash(script))
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = log
	cmd.Stderr = log
	prepareTree(cmd)

	start := time.Now()

	err = cmd.Start()
	if err != nil {
		return 0, 0, err
	}

	done := make(chan error, 1)

	go func() { done <- cmd.Wait() }()

	select {
	case err = <-done:
	case <-ctx.Done():
		_ = killTree(cmd)
		<-done

		return 0, 0, errors.New("stopped")
	}

	secs := int(time.Since(start).Seconds())

	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), secs, nil
	}

	if err != nil {
		return 0, secs, err
	}

	return 0, secs, nil
}

// printTail prints the last n lines of a file, indented.
func printTail(out io.Writer, path string, n int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}

	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	for _, l := range lines {
		fmt.Fprintf(out, "    %s\n", l)
	}
}

// runInfo is info.json: who the run is, shown by a run that waits on the
// shared lock (warehouse_revamp's runner prints it too).
type runInfo struct {
	Repo    string   `json:"repo"`
	Run     string   `json:"run"`
	Sender  string   `json:"sender"`
	Suites  []string `json:"suites"`
	Started string   `json:"started"`
}

// runRemote sends the suites' files to the e2e PC and runs them there, in the
// runner, following its log here. It returns the suites' results and the
// job's exit code.
func runRemote(ctx context.Context, root string, cfg devConfig, ss []suite, id string, out io.Writer) ([]suiteResult, int, error) {
	p := cfg.E2E.SSH
	roots := rootsOf(ss)

	files, err := collectFiles(root, roots)
	if err != nil {
		return nil, 0, err
	}

	for _, r := range roots {
		if !anyUnder(files, r) {
			return nil, 0, fmt.Errorf("%s has no files to send (a submodule not checked out?)", r)
		}
	}

	r, err := dialRemote(root, p, out)
	if err != nil {
		return nil, 0, err
	}

	defer r.close()

	v, err := r.output(dockerCheck)
	if err != nil || strings.TrimSpace(v) == "" {
		return nil, 0, &unreachable{Where: p.String(), Reason: dockerReason(p.User, err)}
	}

	base := `"$HOME"/` + shq(p.Dir)
	runDir := base + "/runs/" + shq(id)

	listed, err := r.output("cat " + base + "/tree.sha256 2>/dev/null || true")
	if err != nil {
		return nil, 0, fmt.Errorf("reading the PC's file list: %w", err)
	}

	pl := planSend(files, parseManifest(listed), roots)

	host, _ := os.Hostname()
	sender := host + ":" + filepath.ToSlash(root)

	bundle, err := runBundle(jobParams{
		Run:        id,
		Dir:        p.Dir,
		SharedLock: p.SharedLock,
		Sender:     sender,
		Suites:     ss,
		Roots:      roots,
		Headed:     cfg.Headed(),
		Display:    p.Display,
		DisplayNum: strings.TrimPrefix(p.Display, ":"),
		Image:      runnerImage(),
		Container:  containerPrefix + id,
		CapSeconds: int(suiteCap.Seconds()),
	}, pl, runInfo{
		Repo: "san_knowledge", Run: id, Sender: sender, Suites: suiteNames(ss),
		Started: time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return nil, 0, err
	}

	fmt.Fprintf(out, "→ run %s on %s: %s\n", id, p, strings.Join(suiteNames(ss), ", "))
	fmt.Fprintf(out, "→ sending %d changed files (%s) of %d, %d to delete there\n", len(pl.Send), size(pl.SendLen),
		len(files), len(pl.Delete))

	err = r.run("mkdir -p "+runDir+" && tar -xzf - -C "+runDir, bytes.NewReader(bundle), io.Discard)
	if err != nil {
		return nil, 0, fmt.Errorf("sending the run: %w", err)
	}

	err = r.run("cd "+runDir+" && (setsid nohup bash run.sh >run.log 2>&1 </dev/null &)", nil, io.Discard)
	if err != nil {
		return nil, 0, fmt.Errorf("starting the run: %w", err)
	}

	fmt.Fprintf(out, "→ the run goes on there if san stops here: san test e2e follow %s picks it up\n", id)

	jobExit, err := follow(ctx, r, runDir, id, out, true)
	if err != nil {
		return nil, 0, err
	}

	return fetchReport(r, root, p, runDir, id, ss, out), jobExit, nil
}

// fetchReport brings run.log and report/ back into .san/e2e_report/<run>/ and
// reads the suites' results from it.
func fetchReport(r *remote, root string, p sshPlace, runDir, id string, ss []suite, out io.Writer) []suiteResult {
	dir := filepath.Join(root, reportDir, id)

	var tgz bytes.Buffer

	err := r.run("cd "+runDir+" && tar -czf - run.log $(ls -d report build.log verify.log 2>/dev/null)", nil, &tgz)
	if err == nil {
		_, err = readTarGz(&tgz, dir)
	}

	if err != nil {
		fmt.Fprintf(out, "⚠ the report did not come back (%v); it stays there in ~/%s/runs/%s\n", err, p.Dir, id)
	}

	return readResults(filepath.Join(dir, "report"), ss)
}

// runIDRe is what a run id looks like (runID).
var runIDRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-z0-9-]+$`)

// followRun is `san test e2e follow <run>`: it picks up a run on the e2e PC
// that no san here follows any more (this machine's san stopped, or its
// connection did), prints the run's log from the start until the run ends,
// and fetches its report, as `run` would have. Ctrl+C here detaches and
// leaves the run going.
func followRun(ctx context.Context, root string, cfg devConfig, id string, out io.Writer) (int, error) {
	if !cfg.Remote() {
		return 2, errors.New("follow picks up runs on the e2e PC, and development.yaml does not have type: ssh")
	}

	if !runIDRe.MatchString(id) {
		return 2, errors.New("not a run id: want one such as 20261210-165745-desktop-1nspskq (run prints it first)")
	}

	p := cfg.E2E.SSH

	r, err := dialRemote(root, p, out)
	if err != nil {
		return exitUnreachable, err
	}

	defer r.close()

	runDir := `"$HOME"/` + shq(p.Dir) + "/runs/" + shq(id)

	text, err := r.output("cat " + runDir + "/info.json")
	if err != nil {
		return 1, fmt.Errorf("no run %s on %s (the newest 10 are kept in ~/%s/runs)", id, p, p.Dir)
	}

	var info runInfo

	err = json.Unmarshal([]byte(text), &info)
	if err != nil {
		return 1, fmt.Errorf("run %s: its info.json: %w", id, err)
	}

	ss := make([]suite, len(info.Suites))
	for i, n := range info.Suites {
		ss[i] = suite{Name: n}
	}

	fmt.Fprintf(out, "→ following run %s on %s: %s (started %s)\n", id, p, strings.Join(info.Suites, ", "), info.Started)

	jobExit, err := follow(ctx, r, runDir, id, out, false)
	if err != nil {
		return 1, err
	}

	results := fetchReport(r, root, p, runDir, id, ss, out)
	dir := filepath.Join(root, reportDir, id)
	place := "on " + p.String()

	writeSummary(dir, place, results, jobExit, logDuration(filepath.Join(dir, "run.log")))

	return verdict(out, place, results, jobExit, filepath.ToSlash(filepath.Join(reportDir, id))), nil
}

var exitLineRe = regexp.MustCompile(`exit -?[0-9]+ after ([0-9]+)s`)

// logDuration is how long a run took on the PC, from run.log's last line.
func logDuration(path string) time.Duration {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	m := exitLineRe.FindAllSubmatch(data, -1)
	if len(m) == 0 {
		return 0
	}

	n, _ := strconv.Atoi(string(m[len(m)-1][1]))

	return time.Duration(n) * time.Second
}

func anyUnder(files []sentFile, root string) bool {
	for _, f := range files {
		if strings.HasPrefix(f.Path, root+"/") {
			return true
		}
	}

	return false
}

// runBundle is the one gzipped tar a run sends: its scripts, the changed
// files (files.tgz), what to delete, and the full list to check.
func runBundle(p jobParams, pl plan, info runInfo) ([]byte, error) {
	scripts, err := jobFiles(p)
	if err != nil {
		return nil, err
	}

	var inner bytes.Buffer

	send := make([]tarEntry, len(pl.Send))
	for i, f := range pl.Send {
		send[i] = tarEntry{Name: f.Path, Data: f.Data, Mode: f.Mode, Time: f.Time}
	}

	err = writeTarGz(&inner, send)
	if err != nil {
		return nil, err
	}

	var del bytes.Buffer
	for _, d := range pl.Delete {
		del.WriteString(d)
		del.WriteByte(0)
	}

	infoJSON, err := json.Marshal(info)
	if err != nil {
		return nil, err
	}

	entries := []tarEntry{
		{Name: "files.tgz", Data: inner.Bytes(), Mode: 0o644},
		{Name: "files.sha256", Data: sumLines(pl.Files), Mode: 0o644},
		{Name: "delete.lst", Data: del.Bytes(), Mode: 0o644},
		{Name: "info.json", Data: infoJSON, Mode: 0o644},
		{Name: "sent", Data: []byte(fmt.Sprintf("%d sent, %d unchanged, %d deleted", len(pl.Send), pl.Unsent,
			len(pl.Delete))), Mode: 0o644},
	}

	for name, data := range scripts {
		entries = append(entries, tarEntry{Name: name, Data: data, Mode: 0o755})
	}

	var b bytes.Buffer

	err = writeTarGz(&b, entries)

	return b.Bytes(), err
}

// exitMark separates the log from the exit code in one poll's output.
const exitMark = "\x00san-exit:"

// pollEvery is how often follow asks the PC for news.
var pollEvery = 2 * time.Second

// follow prints the job's log as it grows, until its exit file appears, and
// returns that code. A dropped connection is dialled again (the job goes on
// there regardless). Ctrl+C here stops the job there when stop is true (a
// run san started), else detaches (follow).
func follow(ctx context.Context, r *remote, runDir, id string, out io.Writer, stop bool) (int, error) {
	var offset int64

	stopped := false
	failures := 0
	deadline := time.Time{}

	for {
		cmd := fmt.Sprintf("cd %s && tail -c +%d run.log 2>/dev/null; printf '%s'; cat exit 2>/dev/null; true",
			runDir, offset+1, strings.ReplaceAll(exitMark, "\x00", `\000`))

		text, err := r.output(cmd)
		if err != nil {
			failures++
			if failures > 5 {
				return 0, fmt.Errorf("lost the connection to the e2e PC (%v); the run goes on there: "+
					"san test e2e follow %s picks it up", err, id)
			}

			fmt.Fprintf(out, "⚠ the connection dropped (%v); dialling again\n", clip(err.Error(), 120))
			time.Sleep(5 * time.Second)
			_ = r.redial()

			continue
		}

		failures = 0

		logPart, code, _ := strings.Cut(text, exitMark)
		if logPart != "" {
			_, _ = io.WriteString(out, logPart)
			offset += int64(len(logPart))
		}

		if c := strings.TrimSpace(code); c != "" {
			n, err := strconv.Atoi(c)
			if err != nil {
				return 0, fmt.Errorf("the job's exit file says %q", c)
			}

			return n, nil
		}

		if ctx.Err() != nil && !stop {
			return 0, fmt.Errorf("detached; the run goes on there: san test e2e follow %s picks it up again", id)
		}

		if ctx.Err() != nil && !stopped {
			stopped = true
			deadline = time.Now().Add(60 * time.Second)

			fmt.Fprintln(out, "→ stopping the run there")

			_ = r.run("cd "+runDir+" && kill -TERM -- -\"$(cat pid)\" 2>/dev/null || kill -TERM \"$(cat pid)\"", nil, io.Discard)
		}

		if stopped && time.Now().After(deadline) {
			return jobExitSignal, nil
		}

		time.Sleep(pollEvery)
	}
}

// readResults reads report/<suite>.exit and .seconds as the runner left them.
func readResults(dir string, ss []suite) []suiteResult {
	results := make([]suiteResult, len(ss))

	for i, s := range ss {
		results[i] = suiteResult{Name: s.Name}

		e, err := os.ReadFile(filepath.Join(dir, s.Name+".exit"))
		if err != nil {
			continue
		}

		code, err := strconv.Atoi(strings.TrimSpace(string(e)))
		if err != nil {
			continue
		}

		secs, _ := os.ReadFile(filepath.Join(dir, s.Name+".seconds"))
		n, _ := strconv.Atoi(strings.TrimSpace(string(secs)))
		results[i] = suiteResult{Name: s.Name, Exit: code, Seconds: n, Ran: true}
	}

	return results
}
