package san_telemetry

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/pdata/ptrace"
)

// ReplayReport says what Replay sent.
type ReplayReport struct {
	Files   int // trace files read
	Batches int // lines sent, one OTLP export request each
	Spans   int // spans in those lines
	// Skipped holds "file:line" for lines that are not valid OTLP JSON and were
	// not sent, e.g. the last line of a file cut off by a crash.
	Skipped []string
}

// Replay sends the spans in trace files to an OTLP/HTTP endpoint, such as a
// running Jaeger: "http://localhost:4318". An endpoint without a path gets
// /v1/traces. Each pattern is a file path or a glob ("traces/*.json"); files
// are sent in name order, which for a RotatingWriter's files is the order they
// were written.
//
// Every line of a trace file is already the JSON body of an OTLP export
// request, so it is checked and posted as it is. Spans keep the times they
// were recorded at, so in Jaeger widen the search's Lookback for older files.
// Replaying a file twice stores its spans twice.
//
// Replay stops at the first request that fails.
func Replay(ctx context.Context, endpoint string, patterns ...string) (ReplayReport, error) {
	var report ReplayReport
	target, err := tracesURL(endpoint)
	if err != nil {
		return report, err
	}
	files, err := globFiles(patterns)
	if err != nil {
		return report, err
	}
	for _, path := range files {
		if err := replayFile(ctx, target, path, &report); err != nil {
			return report, err
		}
		report.Files++
	}
	return report, nil
}

func tracesURL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("san_telemetry: endpoint %q is not a URL like http://localhost:4318", endpoint)
	}
	if strings.Trim(u.Path, "/") == "" {
		u.Path = "/v1/traces"
	}
	return u.String(), nil
}

func globFiles(patterns []string) ([]string, error) {
	seen := map[string]bool{}
	var files []string
	for _, p := range patterns {
		matches, err := filepath.Glob(p)
		if err != nil {
			return nil, fmt.Errorf("san_telemetry: pattern %q: %w", p, err)
		}
		for _, m := range matches {
			if !seen[m] {
				seen[m] = true
				files = append(files, m)
			}
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("san_telemetry: no trace files match %q", patterns)
	}
	sort.Strings(files)
	return files, nil
}

func replayFile(ctx context.Context, target, path string, report *ReplayReport) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	var unmarshaler ptrace.JSONUnmarshaler
	for n := 1; ; n++ {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("%s:%d: %w", path, n, readErr)
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			td, err := unmarshaler.UnmarshalTraces(line)
			if err != nil {
				report.Skipped = append(report.Skipped, fmt.Sprintf("%s:%d", path, n))
			} else if spans := td.SpanCount(); spans > 0 {
				if err := post(ctx, target, line); err != nil {
					return fmt.Errorf("%s:%d: %w", path, n, err)
				}
				report.Batches++
				report.Spans += spans
			}
		}
		if readErr != nil {
			return nil // io.EOF
		}
	}
}

func post(ctx context.Context, target string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s answered %s: %s", target, resp.Status, bytes.TrimSpace(msg))
	}
	return nil
}
