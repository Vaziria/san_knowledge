package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	chatgptv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1/chatgptv1connect"

	bridge "github.com/wargasipil/san_ai_bridge"
)

// chatGPT is San Remote's ChatGPT, answering "OK" in a kept chat.
type chatGPT struct {
	chatgptv1connect.UnimplementedChatGPTServiceHandler
	asks []*chatgptv1.AskRequest
}

func (f *chatGPT) Ask(_ context.Context, req *connect.Request[chatgptv1.AskRequest]) (*connect.Response[chatgptv1.AskResponse], error) {
	f.asks = append(f.asks, req.Msg)
	chat := req.Msg.Chat
	if chat == "" && req.Msg.Keep {
		chat = "https://chatgpt.com/c/test1"
	}
	return connect.NewResponse(&chatgptv1.AskResponse{Text: "OK", Chat: chat}), nil
}

// serve listens on loopback, answers with San Remote's chats, keeps its
// sessions in the file, and stops at Ctrl+C (its context); sessions lists
// them.
func TestServe(t *testing.T) {
	f := &chatGPT{}
	mux := http.NewServeMux()
	mux.Handle(chatgptv1connect.NewChatGPTServiceHandler(f))
	remote := httptest.NewServer(mux)
	defer remote.Close()
	sessions := filepath.Join(t.TempDir(), "sessions.json")
	addr := make(chan string, 1)
	listening = func(a string) { addr <- a }
	defer func() { listening = nil }()
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- app(io.Discard, &logs).Run(ctx, []string{"san_ai_bridge", "serve", "--listen", "127.0.0.1:0", "--remote", remote.URL, "--browser", "Chrome", "--key", "k", "--sessions", sessions})
	}()
	var base string
	select {
	case a := <-addr:
		base = "http://" + a + "/v1"
	case err := <-done:
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve does not listen")
	}
	get := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get("GET", "/models", ""); code != 200 || !strings.Contains(body, `"id":"chatgpt"`) || !strings.Contains(body, `"id":"grok"`) {
		t.Errorf("models: %d %s", code, body)
	}
	if code, body := get("POST", "/chat/completions", `{"model": "chatgpt", "messages": [{"role": "user", "content": "TES: reply with exactly OK"}]}`); code != 200 || !strings.Contains(body, `"content":"OK"`) {
		t.Errorf("chat: %d %s", code, body)
	}
	if code, _ := get("POST", "/chat/completions", `{"model": "gpt-4o", "messages": [{"role": "user", "content": "x"}]}`); code != 404 {
		t.Errorf("unknown model: %d", code)
	}
	if len(f.asks) != 1 || f.asks[0].Browser != "Chrome" || !f.asks[0].Keep {
		t.Errorf("asks: %+v", f.asks)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("stopped: %v", err)
	}
	if l := logs.String(); !strings.Contains(l, "san_ai_bridge is serving") || !strings.Contains(l, "api_key=true") || strings.Contains(l, "beyond this computer") {
		t.Errorf("logs: %s", l)
	}

	var out bytes.Buffer
	if err := app(&out, io.Discard).Run(context.Background(), []string{"san_ai_bridge", "sessions", "--sessions", sessions}); err != nil {
		t.Fatal(err)
	}
	var list []bridge.Session
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || list[0].Chat != "https://chatgpt.com/c/test1" || list[0].Messages != 2 {
		t.Errorf("sessions: %s, %v", out.String(), err)
	}
	if err := app(io.Discard, io.Discard).Run(context.Background(), []string{"san_ai_bridge", "serve", "--listen", "nonsense"}); err == nil || !strings.Contains(err.Error(), "give host:port") {
		t.Errorf("a bad --listen: %v", err)
	}
}
