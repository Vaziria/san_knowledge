// Package mcp serves San Remote's browser bridge to Claude over the Model
// Context Protocol (JSON-RPC 2.0, newline-delimited on stdio): the
// remote_* tools (tabs, JavaScript, screenshots), and the tools a program
// built on the bridge adds (San Remote Apps adds its sites'). It is a
// client of a running `san_remote serve`, like the CLI.
//
// Stdout carries only JSON-RPC; nothing else may print to it.
package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
	"github.com/wargasipil/san_remote/hub"
)

// Server is the MCP server: the bridge's remote_* tools on Client, plus
// Tools.
type Server struct {
	// Client is serve's RemoteService.
	Client remotev1connect.RemoteServiceClient
	// Tools are more tools, after the bridge's own: each set's definitions
	// are listed, its instructions added, and its calls sent to its Call.
	Tools []Tools
	// Server is the URL Client talks to, for error messages.
	Server  string
	Version string
}

// Tools is a set of tools a program adds to the bridge's own (San Remote
// Apps: the sites' tools).
type Tools struct {
	// Instructions are added to the server's instructions, on lines of
	// their own.
	Instructions string
	// Defs are the tools' definitions, as Tool makes them; each one's
	// "name" is how a call finds Call.
	Defs []any
	// Call runs one of Defs' tools with its arguments (JSON, or empty) and
	// returns its content (TextContent, ImageContent). Its error goes back
	// to Claude as the tool's error, with "serve is not running" said
	// plainly.
	Call func(ctx context.Context, name string, args json.RawMessage) ([]any, error)
}

var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const instructions = `san_remote runs JavaScript in the user's own browser (Chrome or Edge with the San Remote extension), where they are signed in to their accounts.
remote_tabs lists the tabs; remote_exec runs code in one (tab_id 0 is the active tab of the focused window). The code is the body of an async function: use return and await; what it returns comes back as JSON. world isolated (the default) sees the page's DOM but not its JavaScript globals, and the page cannot see it; world main runs in the page's own JavaScript.
remote_open and remote_navigate load a page and wait until it has loaded. A script that navigates away loses its result, so navigate with remote_navigate, then exec. remote_screenshot shows what a tab shows. Chrome throttles a page that is not shown, so for anything more than reading, keep its window in front (remote_open with focus, remote_focus).
This is the user's real browser: read what the task needs, and ask the user before submitting forms, posting, buying or deleting anything. Clicks and key events made from JavaScript have isTrusted false, and some sites ignore them.`

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve answers requests from in until it closes.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 32<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": rpcError{-32700, "parse error"}})
			continue
		}
		result, rerr := s.dispatch(ctx, req)
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue // a notification
		}
		msg := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rerr != nil {
			msg["error"] = rerr
		} else {
			msg["result"] = result
		}
		if err := enc.Encode(msg); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		version := supportedVersions[0]
		for _, v := range supportedVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "san_remote", "title": "San Remote", "version": s.Version},
			"instructions":    s.Instructions(),
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.Defs()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid params"}
		}
		content, err := s.Call(ctx, p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"content": []any{TextContent("Error: " + err.Error())}, "isError": true}, nil
		}
		return map[string]any{"content": content}, nil
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil, nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

// Instructions are the bridge's instructions, then each Tools set's.
func (s *Server) Instructions() string {
	out := instructions
	for _, t := range s.Tools {
		if t.Instructions != "" {
			out += "\n" + strings.Trim(t.Instructions, "\n")
		}
	}
	return out
}

// Defs are every tool's definition: the bridge's, then each Tools set's.
func (s *Server) Defs() []any {
	defs := toolDefs()
	for _, t := range s.Tools {
		defs = slices.Concat(defs, t.Defs)
	}
	return defs
}

// TextContent is a tool's text result.
func TextContent(t string) map[string]any { return map[string]any{"type": "text", "text": t} }

// ImageContent is a tool's PNG result.
func ImageContent(png []byte) map[string]any {
	return map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(png), "mimeType": "image/png"}
}

// ---- tools ---------------------------------------------------------------------------

// Schema is a tool's input schema: an object with props, of which required
// must be given.
func Schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// Str, Intg, Flag, Strs and Enum are a schema's properties: a string, an
// integer, a boolean, a list of strings, one of vals.
func Str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func Intg(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
func Flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func Strs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}
func Enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": desc}
}

// Tool is one tool's definition. Every tool reaches the open world (the
// user's real browser).
func Tool(name, title, desc string, input map[string]any, readOnly, destructive bool) map[string]any {
	return map[string]any{
		"name": name, "title": title, "description": desc, "inputSchema": input,
		"annotations": map[string]any{"readOnlyHint": readOnly, "destructiveHint": destructive, "openWorldHint": true},
	}
}

// The properties every tool shares: the browser, a tab, a timeout.
var (
	BrowserProp = Str("The browser's id or name (remote_browsers); may be left out when only one is attached")
	TabProp     = Intg("Tab id from remote_tabs; 0 or left out is the active tab of the focused window")
	TimeoutProp = Intg("Milliseconds to wait (default 30000)")
)

func toolDefs() []any {
	return []any{
		Tool("remote_browsers", "Attached browsers",
			"The browsers attached to san_remote through the San Remote extension.",
			Schema(map[string]any{}), true, false),
		Tool("remote_tabs", "List tabs",
			"Every tab of the browser: id, window, active, title and url.",
			Schema(map[string]any{"browser": BrowserProp}), true, false),
		Tool("remote_open", "Open a tab",
			"Open a url in a new tab and wait until it has loaded.",
			Schema(map[string]any{
				"url":        Str("The page to open"),
				"background": Flag("Open it without switching to it"),
				"focus":      Flag("Also bring the browser window to the front, when the user should watch"),
				"browser":    BrowserProp,
				"timeout_ms": TimeoutProp,
			}, "url"), false, false),
		Tool("remote_navigate", "Navigate a tab",
			"Load a url in a tab and wait until it has loaded.",
			Schema(map[string]any{
				"tab_id":     TabProp,
				"url":        Str("The page to load"),
				"browser":    BrowserProp,
				"timeout_ms": TimeoutProp,
			}, "url"), false, false),
		Tool("remote_close", "Close a tab",
			"Close a tab.",
			Schema(map[string]any{"tab_id": Intg("Tab id from remote_tabs"), "browser": BrowserProp}, "tab_id"), false, true),
		Tool("remote_focus", "Bring a tab to the front",
			"Make a tab the active one of its window and bring the window to the front, so its page is shown and not throttled.",
			Schema(map[string]any{"tab_id": TabProp, "browser": BrowserProp}), false, false),
		Tool("remote_screenshot", "Screenshot a tab",
			"What a tab shows, as an image. The tab becomes the active one of its window.",
			Schema(map[string]any{"tab_id": TabProp, "browser": BrowserProp}), true, false),
		Tool("remote_exec", "Run JavaScript",
			"Run JavaScript in a tab and return its result as JSON. The code is the body of an async function: `return document.title`, `await new Promise(r => setTimeout(r, 500))`. DOM nodes do not survive JSON; return their text or attributes.",
			Schema(map[string]any{
				"code":       Str("The body of an async function; its return value comes back as JSON"),
				"tab_id":     TabProp,
				"world":      Enum("isolated (default): sees the DOM, not the page's JavaScript; main: the page's own JavaScript world", "isolated", "main"),
				"browser":    BrowserProp,
				"timeout_ms": TimeoutProp,
			}, "code"), false, true),
	}
}

// args are the arguments of the remote_* tools.
type args struct {
	Browser    string `json:"browser"`
	TabID      int32  `json:"tab_id"`
	URL        string `json:"url"`
	Background bool   `json:"background"`
	Focus      bool   `json:"focus"`
	TimeoutMs  int32  `json:"timeout_ms"`
	Code       string `json:"code"`
	World      string `json:"world"`
}

// Call runs one tool and returns its content: text, or for
// remote_screenshot an image. A tool of a Tools set goes to its Call.
func (s *Server) Call(ctx context.Context, name string, raw json.RawMessage) ([]any, error) {
	for _, t := range s.Tools {
		if !defines(t.Defs, name) {
			continue
		}
		if string(raw) == "null" {
			raw = nil
		}
		content, err := t.Call(ctx, name, raw)
		if err != nil {
			return nil, hub.ClientError(err, s.Server)
		}
		return content, nil
	}
	var a args
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
	}
	if name == "remote_screenshot" {
		r, err := s.Client.Screenshot(ctx, connect.NewRequest(&v1.ScreenshotRequest{Browser: a.Browser, TabId: a.TabID}))
		if err != nil {
			return nil, hub.ClientError(err, s.Server)
		}
		return []any{ImageContent(r.Msg.Png)}, nil
	}
	text, err := s.call(ctx, name, a)
	if err != nil {
		return nil, hub.ClientError(err, s.Server)
	}
	return []any{TextContent(text)}, nil
}

// defines says whether defs has a tool named name.
func defines(defs []any, name string) bool {
	for _, d := range defs {
		if m, ok := d.(map[string]any); ok && m["name"] == name {
			return true
		}
	}
	return false
}

func (s *Server) call(ctx context.Context, name string, a args) (string, error) {
	c := s.Client
	browser, tabID, url, timeoutMs := a.Browser, a.TabID, a.URL, a.TimeoutMs
	switch name {
	case "remote_browsers":
		r, err := c.ListBrowsers(ctx, connect.NewRequest(&v1.ListBrowsersRequest{}))
		if err != nil {
			return "", err
		}
		if len(r.Msg.Browsers) == 0 {
			return "No browser is attached.", nil
		}
		var b strings.Builder
		for _, br := range r.Msg.Browsers {
			fmt.Fprintf(&b, "%s (id %s), attached %s, extension %s\n%s\n",
				br.Name, br.Id, br.AttachedAt.AsTime().Local().Format("2006-01-02 15:04:05"), br.ExtensionVersion, br.UserAgent)
			if len(br.Services) > 0 {
				fmt.Fprintf(&b, "worker services: %s\n", strings.Join(br.Services, ", "))
			}
		}
		return b.String(), nil
	case "remote_tabs":
		r, err := c.ListTabs(ctx, connect.NewRequest(&v1.ListTabsRequest{Browser: browser}))
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, t := range r.Msg.Tabs {
			fmt.Fprintln(&b, FormatTab(t))
		}
		return b.String(), nil
	case "remote_open":
		if url == "" {
			return "", fmt.Errorf("url is required")
		}
		r, err := c.OpenTab(ctx, connect.NewRequest(&v1.OpenTabRequest{Browser: browser, Url: url, Background: a.Background, Focus: a.Focus, TimeoutMs: timeoutMs}))
		if err != nil {
			return "", err
		}
		return FormatTab(r.Msg.Tab), nil
	case "remote_navigate":
		if url == "" {
			return "", fmt.Errorf("url is required")
		}
		r, err := c.Navigate(ctx, connect.NewRequest(&v1.NavigateRequest{Browser: browser, TabId: tabID, Url: url, TimeoutMs: timeoutMs}))
		if err != nil {
			return "", err
		}
		return FormatTab(r.Msg.Tab), nil
	case "remote_close":
		if _, err := c.CloseTab(ctx, connect.NewRequest(&v1.CloseTabRequest{Browser: browser, TabId: tabID})); err != nil {
			return "", err
		}
		return fmt.Sprintf("Closed tab %d.", tabID), nil
	case "remote_focus":
		r, err := c.FocusTab(ctx, connect.NewRequest(&v1.FocusTabRequest{Browser: browser, TabId: tabID}))
		if err != nil {
			return "", err
		}
		return FormatTab(r.Msg.Tab), nil
	case "remote_exec":
		if a.Code == "" {
			return "", fmt.Errorf("code is required")
		}
		w, err := ParseWorld(a.World)
		if err != nil {
			return "", err
		}
		r, err := c.Exec(ctx, connect.NewRequest(&v1.ExecRequest{Browser: browser, TabId: tabID, Code: a.Code, World: w, TimeoutMs: timeoutMs}))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Ran in %s\n\n%s", FormatTab(r.Msg.Tab), r.Msg.ResultJson), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// FormatTab is one tab on one line: `#12 [active] Title (complete) https://...`.
func FormatTab(t *v1.Tab) string {
	if t == nil {
		return "(no tab)"
	}
	active := ""
	if t.Active {
		active = " [active]"
	}
	status := ""
	if t.Status != "" && t.Status != "complete" {
		status = " (" + t.Status + ")"
	}
	return fmt.Sprintf("#%d window %d%s %s%s %s", t.Id, t.WindowId, active, t.Title, status, t.Url)
}

// ParseWorld turns "isolated", "main" or "" into a World.
func ParseWorld(s string) (v1.World, error) {
	switch strings.ToLower(s) {
	case "", "isolated":
		return v1.World_WORLD_ISOLATED, nil
	case "main":
		return v1.World_WORLD_MAIN, nil
	}
	return 0, fmt.Errorf("world %q: want isolated or main", s)
}
