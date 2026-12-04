package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/wargasipil/san_remote/cli/mcp"
	"github.com/wargasipil/san_remote/hubtest"
)

func runCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := &cli.Command{
		Name: "san_remote", Reader: strings.NewReader(stdin), Writer: &out,
		Flags: Flags(), Commands: Commands(Options{Version: "test"}),
	}
	err := root.Run(context.Background(), append([]string{"san_remote"}, args...))
	return out.String(), err
}

// browsers lists each browser's worker services, "-" for none.
func TestBrowsersServices(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	hubtest.Attach(t, url, "b2", "Edge", nil)
	out, err := runCLI(t, "", "--server", url, "browsers")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "WORKER SERVICES") ||
		!strings.Contains(lines[1], "Chrome") || !strings.HasSuffix(lines[1], hubtest.WorkerTestServices[0]) ||
		!strings.Contains(lines[2], "Edge") || !strings.HasSuffix(lines[2], "-") {
		t.Errorf("browsers:\n%s", out)
	}
}

func TestCommands(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.Attach(t, url, "b1", "Chrome", nil)

	for _, c := range []struct {
		stdin string
		args  []string
		want  string
	}{
		{"", []string{"exec", "return", "1"}, `"return 1"`},
		{"return 2", []string{"exec", "-"}, `"return 2"`},
		{"", []string{"tabs"}, "Example"},
		{"", []string{"browsers"}, "Chrome"},
		{"", []string{"open", "https://example.org/"}, "#8"},
		{"", []string{"navigate", "--tab", "3", "https://example.org/"}, "#3"},
	} {
		out, err := runCLI(t, c.stdin, append([]string{"--server", url}, c.args...)...)
		if err != nil || !strings.Contains(out, c.want) {
			t.Errorf("%v: %q %v, want %q", c.args, out, err, c.want)
		}
	}
	if _, err := runCLI(t, "", "--server", url, "exec", "throw"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("throw: %v", err)
	}
	if _, err := runCLI(t, "", "--server", url, "exec"); err == nil || !strings.Contains(err.Error(), "no code") {
		t.Errorf("no code: %v", err)
	}
}

func TestServeLoopbackOnly(t *testing.T) {
	_, err := runCLI(t, "", "serve", "--listen", "0.0.0.0:7476")
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("err = %v", err)
	}
}

func TestNotRunning(t *testing.T) {
	_, err := runCLI(t, "", "--server", "http://127.0.0.1:1", "tabs")
	if err == nil || !strings.Contains(err.Error(), "san_remote serve") {
		t.Errorf("err = %v", err)
	}
}

// The mcp command serves the bridge's tools and the program's MCPTools,
// made from the command line it runs with.
func TestMCPTools(t *testing.T) {
	_, url := hubtest.Start(t)
	var server string
	extra := func(cmd *cli.Command) []mcp.Tools {
		server = cmd.String("server")
		return []mcp.Tools{{
			Defs: []any{mcp.Tool("hello_say", "Say hello", "Says hello.", mcp.Schema(map[string]any{}), true, false)},
			Call: func(context.Context, string, json.RawMessage) ([]any, error) {
				return []any{mcp.TextContent("hello")}, nil
			},
		}}
	}
	var out bytes.Buffer
	root := &cli.Command{
		Name: "san_remote_apps", Reader: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), Writer: &out,
		Flags: Flags(), Commands: Commands(Options{Version: "test", MCPTools: extra}),
	}
	if err := root.Run(context.Background(), []string{"san_remote_apps", "--server", url, "mcp"}); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result struct {
			Tools []struct{ Name string }
		}
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	tools := reply.Result.Tools
	if len(tools) != 9 || tools[0].Name != "remote_browsers" || tools[8].Name != "hello_say" {
		t.Errorf("tools = %v", tools)
	}
	if server != url {
		t.Errorf("MCPTools saw --server %q, want %q", server, url)
	}
}
