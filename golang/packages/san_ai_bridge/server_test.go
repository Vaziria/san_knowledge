package san_ai_bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// openAIErrorOf reads an error in OpenAI's shape.
func openAIErrorOf(t *testing.T, body []byte) (message, typ, code string) {
	t.Helper()
	var b struct {
		Error struct {
			Message string  `json:"message"`
			Type    string  `json:"type"`
			Code    *string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &b); err != nil || b.Error.Message == "" {
		t.Fatalf("not an OpenAI error: %s", body)
	}
	if b.Error.Code != nil {
		code = *b.Error.Code
	}
	return b.Error.Message, b.Error.Type, code
}

// fakeBackend answers with answer, keeping each request.
type fakeBackend struct {
	mu     sync.Mutex
	reqs   []*Request
	answer func(ctx context.Context, req *Request) (*Answer, error)
}

func (f *fakeBackend) Ask(ctx context.Context, req *Request) (*Answer, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	answer := f.answer
	f.mu.Unlock()
	if answer == nil {
		return &Answer{Text: "you said: " + LastUserText(req.Messages)}, nil
	}
	return answer(ctx, req)
}

func (f *fakeBackend) last(t *testing.T) *Request {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reqs) == 0 {
		t.Fatal("no request reached the backend")
	}
	return f.reqs[len(f.reqs)-1]
}

func (f *fakeBackend) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func do(t *testing.T, h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// sseEvents are a streamed answer's data lines; comments are left out.
func sseEvents(t *testing.T, body []byte) []string {
	t.Helper()
	var out []string
	for _, ev := range strings.Split(strings.TrimSpace(string(body)), "\n\n") {
		if strings.HasPrefix(ev, ":") {
			continue
		}
		data, ok := strings.CutPrefix(ev, "data: ")
		if !ok {
			t.Fatalf("not an SSE event: %q", ev)
		}
		out = append(out, data)
	}
	return out
}

// The server's answers that need no backend: the models, the key, and
// what it does not serve, each error in OpenAI's shape.
func TestServerHTTP(t *testing.T) {
	f := &fakeBackend{}
	s := NewServer(f, Config{Models: []string{"browser-chat", "gemini"}, OwnedBy: "san-tower"}, nil)
	w := do(t, s, "GET", "/v1/models", "", "")
	var models struct {
		Object string `json:"object"`
		Data   []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			OwnedBy string `json:"owned_by"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &models); err != nil || w.Code != 200 || models.Object != "list" || len(models.Data) != 2 ||
		models.Data[1].ID != "gemini" || models.Data[1].Object != "model" || models.Data[1].OwnedBy != "san-tower" || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("models: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/v1/models/gemini", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"gemini"`) {
		t.Errorf("a model: %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		method, path, body string
		status             int
		typ, code, text    string
	}{
		{"GET", "/v1/models/gpt-9", "", 404, "invalid_request_error", "model_not_found", "does not exist"},
		{"GET", "/v1/embeddings", "", 404, "invalid_request_error", "unknown_url", "Invalid URL (GET /v1/embeddings)"},
		{"GET", "/", "", 404, "invalid_request_error", "unknown_url", "Invalid URL"},
		{"POST", "/v1/models", "", 405, "invalid_request_error", "method_not_allowed", "use GET"},
		{"GET", "/v1/chat/completions", "", 405, "invalid_request_error", "method_not_allowed", "use POST"},
		{"POST", "/v1/chat/completions", "{", 400, "invalid_request_error", "", "not a chat request's JSON"},
		{"POST", "/v1/chat/completions", `{"messages": [{"role": "system", "content": "x"}]}`, 400, "invalid_request_error", "", "give a user message"},
	} {
		w := do(t, s, c.method, c.path, "", c.body)
		msg, typ, code := openAIErrorOf(t, w.Body.Bytes())
		if w.Code != c.status || typ != c.typ || code != c.code || !strings.Contains(msg, c.text) {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	if got := do(t, s, "POST", "/v1/models", "", "").Header().Get("Allow"); got != "GET" {
		t.Errorf("Allow: %q", got)
	}
	if f.count() != 0 {
		t.Errorf("the backend was asked %d times", f.count())
	}

	s.SetConfig(Config{Models: []string{"browser-chat"}, Key: "sekret", KeyHint: "give this OpenAI API step's API Key"})
	for auth, want := range map[string]int{"": 401, "Bearer wrong": 401, "sekret": 401, "Bearer sekret": 200, "bearer sekret": 200} {
		w := do(t, s, "GET", "/v1/models", auth, "")
		if w.Code != want {
			t.Errorf("Authorization %q: %d", auth, w.Code)
		}
		if want == 401 {
			msg, _, code := openAIErrorOf(t, w.Body.Bytes())
			if code != "invalid_api_key" || (auth != "" && msg != "Incorrect API key provided: give this OpenAI API step's API Key") {
				t.Errorf("Authorization %q: %q %q", auth, code, msg)
			}
		}
	}
	// The defaults.
	if c := NewServer(f, Config{}, nil).Config(); len(c.Models) != 1 || c.Models[0] != "browser-chat" || c.Timeout != DefaultTimeout || c.OwnedBy != "san-ai-bridge" {
		t.Errorf("defaults: %+v", c)
	}
	if !Loopback("127.0.0.1") || !Loopback("::1") || !Loopback("[::1]") || !Loopback("LOCALHOST") || Loopback("0.0.0.0") || Loopback("192.168.1.5") {
		t.Error("Loopback")
	}
}

// A chat request reaches the backend read (its id, model, messages, tools,
// body), and its answer comes back whole or streamed, with the usage; tool
// calls get ids.
func TestServerComplete(t *testing.T) {
	f := &fakeBackend{}
	s := NewServer(f, Config{Models: []string{"browser-chat", "other"}, Timeout: time.Minute}, nil)

	// Whole; fields the server does not use are taken.
	w := do(t, s, "POST", "/v1/chat/completions", "", `{"model": "other", "temperature": 0.3, "max_tokens": 50, "messages": [{"role": "system", "content": "Be brief."}, {"role": "user", "content": "hi"}]}`)
	var c Completion
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || w.Code != 200 || c.Object != "chat.completion" || !strings.HasPrefix(c.ID, "chatcmpl-") || c.Model != "other" ||
		len(c.Choices) != 1 || c.Choices[0].Message.Content == nil || *c.Choices[0].Message.Content != "you said: hi" || *c.Choices[0].FinishReason != "stop" ||
		c.Usage == nil || c.Usage.TotalTokens != c.Usage.PromptTokens+c.Usage.CompletionTokens || c.Usage.CompletionTokens != RoughTokens("you said: hi") {
		t.Errorf("whole: %d %s", w.Code, w.Body)
	}
	req := f.last(t)
	if req.ID != c.ID || req.Model != "other" || len(req.Messages) != 2 || req.Spec != nil || req.Stream || req.Timeout != time.Minute || !strings.Contains(string(req.Body), `"temperature": 0.3`) {
		t.Errorf("the request: %+v", req)
	}

	// Streamed, with the usage; no model asked for is the first.
	w = do(t, s, "POST", "/v1/chat/completions", "", `{"stream": true, "stream_options": {"include_usage": true}, "messages": [{"role": "user", "content": "yo"}]}`)
	events := sseEvents(t, w.Body.Bytes())
	if w.Code != 200 || len(events) != 5 || events[4] != "[DONE]" || w.Header().Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("stream: %d %q", w.Code, events)
	}
	var chunks [4]Completion
	for i := range 4 {
		if err := json.Unmarshal([]byte(events[i]), &chunks[i]); err != nil || chunks[i].Object != "chat.completion.chunk" || chunks[i].ID != chunks[0].ID || chunks[i].Model != "browser-chat" {
			t.Errorf("chunk %d: %s", i, events[i])
		}
	}
	if d := chunks[0].Choices[0].Delta; d.Role != "assistant" || d.Content == nil || *d.Content != "" || chunks[0].Choices[0].FinishReason != nil {
		t.Errorf("role chunk: %s", events[0])
	}
	if d := chunks[1].Choices[0].Delta; d.Content == nil || *d.Content != "you said: yo" {
		t.Errorf("answer chunk: %s", events[1])
	}
	if f := chunks[2].Choices[0].FinishReason; f == nil || *f != "stop" || !strings.Contains(events[2], `"delta":{}`) {
		t.Errorf("last chunk: %s", events[2])
	}
	if len(chunks[3].Choices) != 0 || chunks[3].Usage == nil || !strings.Contains(events[3], `"choices":[]`) {
		t.Errorf("usage chunk: %s", events[3])
	}
	if !f.last(t).Stream {
		t.Error("Stream not set")
	}

	// Tool calls: content null, finish_reason tool_calls, an id for each.
	f.answer = func(_ context.Context, req *Request) (*Answer, error) {
		return &Answer{ToolCalls: []ToolCall{{Type: "function", Function: ToolFunction{"get_time", `{"tz":"UTC"}`}}, {ID: "call_x", Type: "function", Function: ToolFunction{"add", `{"a":2,"b":3}`}}}}, nil
	}
	body := `{` + testTools + `, "messages": [{"role": "user", "content": "Time in UTC, and 2+3?"}]}`
	w = do(t, s, "POST", "/v1/chat/completions", "", body)
	var tc struct {
		Choices []struct {
			Message struct {
				Role      string     `json:"role"`
				Content   *string    `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tc); err != nil || w.Code != 200 || len(tc.Choices) != 1 {
		t.Fatalf("tool calls: %d %s", w.Code, w.Body)
	}
	m := tc.Choices[0].Message
	if m.Content != nil || !strings.Contains(w.Body.String(), `"content":null`) || tc.Choices[0].FinishReason != "tool_calls" || len(m.ToolCalls) != 2 ||
		!strings.HasPrefix(m.ToolCalls[0].ID, "call_") || m.ToolCalls[1].ID != "call_x" || m.ToolCalls[0].Function != (ToolFunction{"get_time", `{"tz":"UTC"}`}) {
		t.Errorf("tool calls: %s", w.Body)
	}
	if req := f.last(t); req.Spec == nil || len(req.Spec.Tools) != 2 || len(req.Tools.Tools) != 2 {
		t.Errorf("tools: %+v", req)
	}
	// Streamed: the role, a chunk per call, the end with tool_calls, [DONE].
	w = do(t, s, "POST", "/v1/chat/completions", "", strings.Replace(body, "{", `{"stream": true, `, 1))
	events = sseEvents(t, w.Body.Bytes())
	if len(events) != 5 || events[4] != "[DONE]" || !strings.Contains(events[2], `"tool_calls":[{"index":1,"id":"call_x","type":"function","function":{"name":"add","arguments":"{\"a\":2,\"b\":3}"}}]`) ||
		!strings.Contains(events[3], `"finish_reason":"tool_calls"`) {
		t.Errorf("tool calls, streamed: %q", events)
	}
}

// A streamed answer still to come gets an SSE comment every KeepAlive.
func TestServerKeepAlive(t *testing.T) {
	KeepAlive = 30 * time.Millisecond
	defer func() { KeepAlive = 15 * time.Second }()
	f := &fakeBackend{answer: func(context.Context, *Request) (*Answer, error) {
		time.Sleep(200 * time.Millisecond)
		return &Answer{Text: "late"}, nil
	}}
	ts := httptest.NewServer(NewServer(f, Config{}, nil))
	defer ts.Close()
	res, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"stream": true, "messages": [{"role": "user", "content": "hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if n := strings.Count(string(b), ": waiting for the answer\n\n"); n < 2 || !strings.Contains(string(b), `"content":"late"`) {
		t.Errorf("%d comments: %s", n, b)
	}
	// Not streamed: no comments.
	w := do(t, NewServer(f, Config{}, nil), "POST", "/v1/chat/completions", "", `{"messages": [{"role": "user", "content": "hi"}]}`)
	if strings.Contains(w.Body.String(), "waiting") || w.Code != 200 {
		t.Errorf("whole: %s", w.Body)
	}
}

// holder turns requests away while closing.
type holder struct {
	fakeBackend
	err      error
	released int
}

func (h *holder) Hold() (func(), error) {
	if h.err != nil {
		return nil, h.err
	}
	return func() { h.released++ }, nil
}

// The backend's errors in OpenAI's shape: an *Error as it is, any other a
// 500, a timeout a 504, streamed as an event; an unknown model with
// CheckModel a 404 before anything; a Holder's refusal a 503.
func TestServerErrors(t *testing.T) {
	f := &fakeBackend{}
	s := NewServer(f, Config{Models: Models, CheckModel: true, Timeout: 200 * time.Millisecond}, nil)
	msg := `{"model": "chatgpt", "messages": [{"role": "user", "content": "hi"}]}`
	f.answer = func(context.Context, *Request) (*Answer, error) {
		return nil, &Error{403, "invalid_request_error", "refused", "ChatGPT: the browser is not signed in to ChatGPT"}
	}
	w := do(t, s, "POST", "/v1/chat/completions", "", msg)
	if m, typ, code := openAIErrorOf(t, w.Body.Bytes()); w.Code != 403 || typ != "invalid_request_error" || code != "refused" || !strings.Contains(m, "not signed in") {
		t.Errorf("an *Error: %d %s", w.Code, w.Body)
	}
	f.answer = func(context.Context, *Request) (*Answer, error) { return nil, errors.New("boom") }
	w = do(t, s, "POST", "/v1/chat/completions", "", msg)
	if m, typ, _ := openAIErrorOf(t, w.Body.Bytes()); w.Code != 500 || typ != "server_error" || m != "boom" {
		t.Errorf("an error: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "POST", "/v1/chat/completions", "", strings.Replace(msg, "{", `{"stream": true, `, 1))
	if events := sseEvents(t, w.Body.Bytes()); w.Code != 200 || len(events) != 2 || !strings.Contains(events[0], `"role":"assistant"`) {
		t.Errorf("an error, streamed: %d %q", w.Code, events)
	} else if m, _, _ := openAIErrorOf(t, []byte(events[1])); m != "boom" {
		t.Errorf("an error, streamed: %s", events[1])
	}
	f.answer = func(ctx context.Context, _ *Request) (*Answer, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	w = do(t, s, "POST", "/v1/chat/completions", "", msg)
	if m, _, code := openAIErrorOf(t, w.Body.Bytes()); w.Code != 504 || code != "timeout" || !strings.Contains(m, "no answer within the timeout (200ms)") {
		t.Errorf("timeout: %d %s", w.Code, w.Body)
	}
	f.answer = func(context.Context, *Request) (*Answer, error) { return nil, nil }
	if w = do(t, s, "POST", "/v1/chat/completions", "", msg); w.Code != 500 {
		t.Errorf("no answer: %d %s", w.Code, w.Body)
	}
	// Models: unknown is a 404 before the backend; another case is the
	// listed one.
	n := f.count()
	w = do(t, s, "POST", "/v1/chat/completions", "", `{"model": "gpt-4o", "stream": true, "messages": [{"role": "user", "content": "hi"}]}`)
	if m, _, code := openAIErrorOf(t, w.Body.Bytes()); w.Code != 404 || code != "model_not_found" || !strings.Contains(m, "this server has chatgpt, gemini, claude, grok") || f.count() != n {
		t.Errorf("unknown model: %d %s", w.Code, w.Body)
	}
	f.answer = nil
	if w = do(t, s, "POST", "/v1/chat/completions", "", `{"model": "ChatGPT", "messages": [{"role": "user", "content": "hi"}]}`); w.Code != 200 || f.last(t).Model != "chatgpt" {
		t.Errorf("another case: %d %s", w.Code, w.Body)
	}
	if w = do(t, s, "POST", "/v1/chat/completions", "", `{"messages": [{"role": "user", "content": "hi"}]}`); w.Code != 200 || f.last(t).Model != "chatgpt" {
		t.Errorf("no model: %d %s", w.Code, w.Body)
	}
	// A Holder: refused, a 503 (an *Error as it is); held, released once
	// answered.
	h := &holder{err: errors.New("the tower is stopping")}
	hs := NewServer(h, Config{}, nil)
	if w = do(t, hs, "POST", "/v1/chat/completions", "", msg); w.Code != 503 || h.count() != 0 {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}
	h.err = nil
	if w = do(t, hs, "POST", "/v1/chat/completions", "", msg); w.Code != 200 || h.released != 1 {
		t.Errorf("held: %d %s, released %d", w.Code, w.Body, h.released)
	}
}

// A request's images are files while the backend asks, gone once it has
// answered, unless it keeps them; the body it gets leaves their base64
// out; a bad image is a 400 before the backend.
func TestServerImages(t *testing.T) {
	var during []string
	f := &fakeBackend{answer: func(_ context.Context, req *Request) (*Answer, error) {
		for _, m := range req.Messages {
			for _, p := range m.Images {
				if _, err := os.Stat(p); err == nil {
					during = append(during, p)
				}
			}
		}
		return &Answer{Text: "I see it."}, nil
	}}
	s := NewServer(f, Config{}, nil)
	image := append(append([]byte{}, testPNG...), []byte("TES 4721"+strings.Repeat(".", 100))...)
	ask := `{"messages": [{"role": "user", "content": [{"type": "text", "text": "What number?"}, {"type": "image_url", "image_url": {"url": "` + pngURL(image) + `"}}], "images": ["C:/Windows/secret.png"]}]}`
	if w := do(t, s, "POST", "/v1/chat/completions", "", ask); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	req := f.last(t)
	if len(during) != 1 || len(req.Messages[0].Images) != 1 || req.Messages[0].Images[0] != during[0] || req.Messages[0].Content != "What number?\n[image 1]" ||
		strings.Contains(string(req.Body), pngURL(image)[30:]) || !strings.Contains(string(req.Body), "data:image/png;base64,…") {
		t.Fatalf("asked: %v %+v %s", during, req.Messages, req.Body)
	}
	if _, err := os.Stat(during[0]); !os.IsNotExist(err) {
		t.Errorf("the image is still there: %v", err)
	}
	// Kept: there until the backend removes it.
	var remove func()
	f.answer = func(_ context.Context, req *Request) (*Answer, error) {
		remove = req.KeepImages()
		return &Answer{Text: "later"}, nil
	}
	if w := do(t, s, "POST", "/v1/chat/completions", "", ask); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	kept := f.last(t).Messages[0].Images[0]
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("kept, it is gone: %v", err)
	}
	remove()
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Errorf("removed, it is there: %v", err)
	}
	n := f.count()
	w := do(t, s, "POST", "/v1/chat/completions", "", strings.Replace(ask, pngURL(image), "data:image/png;base64,bm90IGFuIGltYWdl", 1))
	if m, typ, _ := openAIErrorOf(t, w.Body.Bytes()); w.Code != 400 || typ != "invalid_request_error" || !strings.Contains(m, "image 1 is text/plain") || f.count() != n {
		t.Errorf("a bad image: %d %s", w.Code, w.Body)
	}
}
