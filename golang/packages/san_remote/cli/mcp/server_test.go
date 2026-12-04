package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/wargasipil/san_remote/hub"
	"github.com/wargasipil/san_remote/hubtest"
)

// serve runs s on the lines of in and gives its replies.
func serve(t *testing.T, s *Server, in ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(in, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("stdout is not JSON-RPC: %q", line)
		}
		replies = append(replies, m)
	}
	return replies
}

// text is a tools/call reply's first text, and whether it is an error.
func text(t *testing.T, reply map[string]any) (string, bool) {
	t.Helper()
	r := reply["result"].(map[string]any)
	isErr, _ := r["isError"].(bool)
	return r["content"].([]any)[0].(map[string]any)["text"].(string), isErr
}

func TestServe(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.Attach(t, url, "b1", "Chrome", nil)
	s := &Server{Client: hub.NewClient(url), Server: url, Version: "test"}

	replies := serve(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"remote_exec","arguments":{"code":"return document.title"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"remote_tabs","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"remote_exec","arguments":{"code":"throw"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"remote_exec","arguments":{"code":"x","world":"nope"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"remote_screenshot","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"threads_post","arguments":{"text":"halo"}}}`,
	)
	if len(replies) != 9 {
		t.Fatalf("%d replies, want 9 (no reply to the notification)", len(replies))
	}
	init := replies[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || !strings.Contains(init["instructions"].(string), "remote_exec") {
		t.Errorf("initialize %v", init)
	}
	if n := len(replies[1]["result"].(map[string]any)["tools"].([]any)); n != 8 {
		t.Errorf("%d tools, want the 8 remote_* ones", n)
	}
	if txt, isErr := text(t, replies[2]); isErr || !strings.Contains(txt, `"return document.title"`) || !strings.Contains(txt, "#7") {
		t.Errorf("exec: %v %s", isErr, txt)
	}
	if txt, isErr := text(t, replies[3]); isErr || !strings.Contains(txt, "#7 window 1 [active] Example https://example.com/") {
		t.Errorf("tabs: %v %s", isErr, txt)
	}
	if txt, isErr := text(t, replies[4]); !isErr || !strings.Contains(txt, "boom") {
		t.Errorf("throw: %v %s", isErr, txt)
	}
	if txt, isErr := text(t, replies[5]); !isErr || !strings.Contains(txt, "world") {
		t.Errorf("bad world: %v %s", isErr, txt)
	}
	if replies[6]["error"] == nil {
		t.Errorf("unknown method: %v", replies[6])
	}
	shot := replies[7]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if shot["type"] != "image" || shot["mimeType"] != "image/png" || shot["data"] != base64.StdEncoding.EncodeToString(hubtest.PNG) {
		t.Errorf("screenshot: %v", shot)
	}
	// A site's tool is not the bridge's.
	if txt, isErr := text(t, replies[8]); !isErr || !strings.Contains(txt, "unknown tool") {
		t.Errorf("threads_post on the bridge alone: %v %s", isErr, txt)
	}
}

// A program's Tools are listed after the bridge's, their instructions
// follow the bridge's, and their calls (with the arguments as sent) go to
// their Call, with "serve is not running" said plainly.
func TestTools(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.Attach(t, url, "b1", "Chrome", nil)
	var got []string
	extra := Tools{
		Instructions: "\nhello_* greet.\n",
		Defs:         []any{Tool("hello_say", "Say hello", "Says hello.", Schema(map[string]any{"name": Str("Who"), "browser": BrowserProp}, "name"), true, false)},
		Call: func(ctx context.Context, name string, raw json.RawMessage) ([]any, error) {
			got = append(got, name+" "+string(raw))
			var a struct{ Name string }
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &a); err != nil {
					return nil, err
				}
			}
			if a.Name == "" {
				return nil, errors.New("give a name")
			}
			if a.Name == "down" {
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
			}
			return []any{TextContent("hello " + a.Name)}, nil
		},
	}
	s := &Server{Client: hub.NewClient(url), Server: url, Tools: []Tools{extra}}

	replies := serve(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hello_say","arguments":{"name":"Ana"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"hello_say"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"remote_tabs","arguments":{}}}`,
	)
	instr := replies[0]["result"].(map[string]any)["instructions"].(string)
	if !strings.HasPrefix(instr, "san_remote runs JavaScript") || !strings.HasSuffix(instr, "\nhello_* greet.") {
		t.Errorf("instructions end %q", instr[max(0, len(instr)-60):])
	}
	tools := replies[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 9 || tools[0].(map[string]any)["name"] != "remote_browsers" || tools[8].(map[string]any)["name"] != "hello_say" {
		t.Errorf("tools: %d, last %v", len(tools), tools[len(tools)-1])
	}
	if txt, isErr := text(t, replies[2]); isErr || txt != "hello Ana" {
		t.Errorf("hello_say: %v %s", isErr, txt)
	}
	if txt, isErr := text(t, replies[3]); !isErr || !strings.Contains(txt, "give a name") {
		t.Errorf("hello_say without arguments: %v %s", isErr, txt)
	}
	if txt, isErr := text(t, replies[4]); isErr || !strings.Contains(txt, "Example") {
		t.Errorf("remote_tabs with extra tools: %v %s", isErr, txt)
	}
	if strings.Join(got, "|") != `hello_say {"name":"Ana"}|hello_say ` {
		t.Errorf("Call got %q", got)
	}
	if _, err := s.Call(context.Background(), "hello_say", json.RawMessage(`{"name":"down"}`)); err == nil || !strings.Contains(err.Error(), "san_remote serve") {
		t.Errorf("down: %v", err)
	}
}

func TestNotRunning(t *testing.T) {
	url := "http://127.0.0.1:1"
	s := &Server{Client: hub.NewClient(url), Server: url}
	_, err := s.Call(context.Background(), "remote_tabs", nil)
	if err == nil || !strings.Contains(err.Error(), "san_remote serve") {
		t.Errorf("err = %v", err)
	}
}
