package san_ai_bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/wargasipil/san_remote_apps"
	chatgptv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1/chatgptv1connect"
	claudev1 "github.com/wargasipil/san_remote_apps/gen/san/remote/claude/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/claude/v1/claudev1connect"
	geminiv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/gemini/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/gemini/v1/geminiv1connect"
	grokv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/grok/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/grok/v1/grokv1connect"
)

// remoteAsk is an ask as the fake San Remote got it.
type remoteAsk struct {
	site, browser, prompt, chat string
	keep                        bool
	files                       []string
	present                     int // how many of files were there while it asked
}

// fakeRemote is San Remote's four chats: a new kept chat gets a link of
// its own, <base>kept<n>; the chat <base>gone is not there; answers come
// from script, in order, then "answer <n>"; refuse makes every ask a
// refusal; delay holds each ask that long.
type fakeRemote struct {
	mu      sync.Mutex
	asks    []remoteAsk
	script  []string
	made    int
	refuse  string
	delay   time.Duration
	answers int // every answer so far, for "answer <n>"
	busy    map[string]int
	maxBusy map[string]int
	maxAll  int
}

var siteBases = map[string]string{"ChatGPT": "https://chatgpt.com/c/", "Gemini": "https://gemini.google.com/app/", "Claude": "https://claude.ai/chat/", "Grok": "https://grok.com/c/"}

func (f *fakeRemote) ask(site, browser, prompt, chat string, keep bool, files []string) (string, string, error) {
	f.mu.Lock()
	a := remoteAsk{site: site, browser: browser, prompt: prompt, chat: chat, keep: keep, files: files}
	for _, p := range files {
		if _, err := os.Stat(p); err == nil {
			a.present++
		}
	}
	f.asks = append(f.asks, a)
	f.answers++
	n := f.answers
	f.busy[site]++
	all := 0
	for _, b := range f.busy {
		all += b
	}
	f.maxBusy[site] = max(f.maxBusy[site], f.busy[site])
	f.maxAll = max(f.maxAll, all)
	delay, refuse := f.delay, f.refuse
	answer := fmt.Sprintf("answer %d", n)
	if len(f.script) > 0 {
		answer, f.script = f.script[0], f.script[1:]
	}
	base := siteBases[site]
	switch {
	case chat == base+"gone":
		f.busy[site]--
		f.mu.Unlock()
		return "", "", connect.NewError(connect.CodeNotFound, errors.New(strings.ToLower(site)+": the chat is not there"))
	case chat == "" && keep:
		f.made++
		chat = fmt.Sprintf("%skept%d", base, f.made)
	}
	f.mu.Unlock()
	time.Sleep(delay)
	f.mu.Lock()
	f.busy[site]--
	f.mu.Unlock()
	if refuse != "" {
		return "", "", connect.NewError(connect.CodeFailedPrecondition, errors.New(refuse))
	}
	return answer, chat, nil
}

func (f *fakeRemote) take() []remoteAsk {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.asks
	f.asks = nil
	return a
}

func (f *fakeRemote) say(answers ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = answers
}

type gptRemote struct {
	chatgptv1connect.UnimplementedChatGPTServiceHandler
	*fakeRemote
}

func (f gptRemote) Ask(_ context.Context, req *connect.Request[chatgptv1.AskRequest]) (*connect.Response[chatgptv1.AskResponse], error) {
	m := req.Msg
	text, link, err := f.ask("ChatGPT", m.Browser, m.Prompt, m.Chat, m.Keep, m.Files)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&chatgptv1.AskResponse{Text: text, Chat: link, Temporary: link == ""}), nil
}

type geminiRemote struct {
	geminiv1connect.UnimplementedGeminiServiceHandler
	*fakeRemote
}

func (f geminiRemote) Ask(_ context.Context, req *connect.Request[geminiv1.AskRequest]) (*connect.Response[geminiv1.AskResponse], error) {
	m := req.Msg
	text, link, err := f.ask("Gemini", m.Browser, m.Prompt, m.Chat, m.Keep, m.Files)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&geminiv1.AskResponse{Text: text, Chat: link, Temporary: link == ""}), nil
}

type claudeRemote struct {
	claudev1connect.UnimplementedClaudeServiceHandler
	*fakeRemote
}

func (f claudeRemote) Ask(_ context.Context, req *connect.Request[claudev1.AskRequest]) (*connect.Response[claudev1.AskResponse], error) {
	m := req.Msg
	text, link, err := f.ask("Claude", m.Browser, m.Prompt, m.Chat, m.Keep, m.Files)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&claudev1.AskResponse{Text: text, Chat: link, Incognito: link == ""}), nil
}

type grokRemote struct {
	grokv1connect.UnimplementedGrokServiceHandler
	*fakeRemote
}

func (f grokRemote) Ask(_ context.Context, req *connect.Request[grokv1.AskRequest]) (*connect.Response[grokv1.AskResponse], error) {
	m := req.Msg
	text, link, err := f.ask("Grok", m.Browser, m.Prompt, m.Chat, m.Keep, m.Files)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&grokv1.AskResponse{Text: text, Chat: link, Private: link == ""}), nil
}

// newFakeRemote serves the four chats on loopback; the client names the
// browser Chrome.
func newFakeRemote(t *testing.T) (*fakeRemote, *san_remote_apps.Client) {
	t.Helper()
	f := &fakeRemote{busy: map[string]int{}, maxBusy: map[string]int{}}
	mux := http.NewServeMux()
	mux.Handle(chatgptv1connect.NewChatGPTServiceHandler(gptRemote{fakeRemote: f}))
	mux.Handle(geminiv1connect.NewGeminiServiceHandler(geminiRemote{fakeRemote: f}))
	mux.Handle(claudev1connect.NewClaudeServiceHandler(claudeRemote{fakeRemote: f}))
	mux.Handle(grokv1connect.NewGrokServiceHandler(grokRemote{fakeRemote: f}))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return f, san_remote_apps.NewClient(ts.URL, san_remote_apps.WithBrowser("Chrome"))
}

// bridgeServer is the bridge as the CLI serves it, on f's San Remote.
func bridgeServer(t *testing.T, remote *san_remote_apps.Client, temporary bool, sessions *Sessions) (*Server, *Browser) {
	t.Helper()
	b := NewBrowser(BrowserConfig{Remote: remote, Temporary: temporary, Sessions: sessions})
	return NewServer(b, Config{Models: Models, CheckModel: true}, nil), b
}

// conv is a chat request's body: model, then role and content pairs.
func conv(model string, turns ...string) string {
	var msgs []Message
	for i := 0; i+1 < len(turns); i += 2 {
		msgs = append(msgs, Message{Role: turns[i], Content: turns[i+1]})
	}
	b, _ := json.Marshal(map[string]any{"model": model, "messages": msgs})
	return string(b)
}

// answerOf is a chat.completion's text.
func answerOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var c Completion
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || w.Code != 200 || len(c.Choices) != 1 || c.Choices[0].Message.Content == nil {
		t.Fatalf("not an answer: %d %s", w.Code, w.Body)
	}
	return *c.Choices[0].Message.Content
}

func post(t *testing.T, s http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, s, "POST", "/v1/chat/completions", "", body)
}

// Kept chats (the user, 2026-12-02: "yes" to 1a): a conversation's first
// request starts a kept chat with all of it; each next one goes on in that
// chat with only its new turn; a history the client rewrote or compressed
// starts a new chat with all of it; the same on the four sites.
func TestBrowserKeptChats(t *testing.T) {
	for model, site := range siteNames {
		t.Run(site, func(t *testing.T) {
			f, remote := newFakeRemote(t)
			s, b := bridgeServer(t, remote, false, nil)
			base := siteBases[site]
			first := []string{"system", "Be brief.", "user", "TES san_ai_bridge: hi"}
			a1 := answerOf(t, post(t, s, conv(model, first...)))
			asks := f.take()
			if len(asks) != 1 || asks[0].site != site || asks[0].chat != "" || !asks[0].keep || asks[0].browser != "Chrome" ||
				asks[0].prompt != ConversationNote+"\n\n[System]\nBe brief.\n\n[User]\nTES san_ai_bridge: hi" {
				t.Fatalf("first: %+v", asks)
			}
			// Goes on: only the new turn, into the chat.
			second := append(append([]string{}, first...), "assistant", a1, "user", "and you?")
			a2 := answerOf(t, post(t, s, conv(model, second...)))
			if asks = f.take(); len(asks) != 1 || asks[0].chat != base+"kept1" || asks[0].prompt != "and you?" {
				t.Fatalf("second: %+v", asks)
			}
			// Rewritten history: a new chat, with all of it.
			rewritten := append(append([]string{}, first...), "assistant", "not what it said", "user", "and you?")
			answerOf(t, post(t, s, conv(model, rewritten...)))
			if asks = f.take(); len(asks) != 1 || asks[0].chat != "" || !asks[0].keep || !strings.Contains(asks[0].prompt, "[Assistant]\nnot what it said") {
				t.Fatalf("rewritten: %+v", asks)
			}
			// Compressed by the client (a summary instead of the turns): a new chat.
			answerOf(t, post(t, s, conv(model, "system", "Be brief. Summary: the user said hi.", "user", "and then?")))
			if asks = f.take(); len(asks) != 1 || asks[0].chat != "" || !strings.Contains(asks[0].prompt, "Summary: the user said hi.") {
				t.Fatalf("compressed: %+v", asks)
			}
			// The first conversation still goes on in its chat; whitespace
			// around the answer does not matter.
			third := append(append([]string{}, second...), "assistant", "  "+a2+"\n", "user", "bye")
			answerOf(t, post(t, s, conv(model, third...)))
			if asks = f.take(); len(asks) != 1 || asks[0].chat != base+"kept1" || asks[0].prompt != "bye" {
				t.Fatalf("third: %+v", asks)
			}
			// The same request again (a retry after the answer came): its
			// chat has moved on, so a new chat.
			answerOf(t, post(t, s, conv(model, third...)))
			if asks = f.take(); len(asks) != 1 || asks[0].chat != "" {
				t.Fatalf("again: %+v", asks)
			}
			if n := len(b.Sessions().List()); n != 4 {
				t.Errorf("sessions: %d %+v", n, b.Sessions().List())
			}
		})
	}
}

// Two conversations at once, on one site, never mix: each turn goes into
// its own conversation's chat, even when both start the same way.
func TestBrowserParallel(t *testing.T) {
	f, remote := newFakeRemote(t)
	f.delay = 20 * time.Millisecond
	s, _ := bridgeServer(t, remote, false, nil)
	var wg sync.WaitGroup
	histories := map[string][]string{"A": {"user", "conversation A"}, "B": {"user", "conversation B"}}
	var mu sync.Mutex
	for turn := range 3 {
		for _, name := range []string{"A", "B"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				mu.Lock()
				h := append([]string{}, histories[name]...)
				mu.Unlock()
				a := answerOf(t, post(t, s, conv("chatgpt", h...)))
				mu.Lock()
				histories[name] = append(h, "assistant", a, "user", fmt.Sprintf("%s turn %d", name, turn+2))
				mu.Unlock()
			}()
		}
		wg.Wait()
	}
	chats := map[string]string{} // conversation -> its chat
	for _, a := range f.take() {
		name := "A"
		if strings.Contains(a.prompt, "B") {
			name = "B"
		}
		chat := a.chat
		if chat == "" {
			if chats[name] != "" {
				t.Errorf("%s got a second new chat: %+v", name, a)
			}
			continue
		}
		if chats[name] == "" {
			chats[name] = chat
		}
		if chats[name] != chat {
			t.Errorf("%s asked in %s and %s", name, chats[name], chat)
		}
	}
	if f.maxBusy["ChatGPT"] != 1 {
		t.Errorf("ChatGPT answered %d at once", f.maxBusy["ChatGPT"])
	}

	// Both start the same and get the same answer: one goes on in a chat
	// that holds exactly its history, the other gets a new chat with all
	// of its history, never the same chat as the first.
	f.say("OK", "OK")
	answerOf(t, post(t, s, conv("gemini", "user", "Reply with exactly OK")))
	answerOf(t, post(t, s, conv("gemini", "user", "Reply with exactly OK")))
	f.take()
	answerOf(t, post(t, s, conv("gemini", "user", "Reply with exactly OK", "assistant", "OK", "user", "from A")))
	answerOf(t, post(t, s, conv("gemini", "user", "Reply with exactly OK", "assistant", "OK", "user", "from B")))
	asks := f.take()
	if len(asks) != 2 || asks[0].chat == "" || asks[0].prompt != "from A" || asks[1].chat != "" || !strings.Contains(asks[1].prompt, "[Assistant]\nOK\n\n[User]\nfrom B") {
		t.Errorf("the same start: %+v", asks)
	}
}

// Each site answers one request at a time; two sites answer at once.
func TestBrowserOneAtATime(t *testing.T) {
	f, remote := newFakeRemote(t)
	f.delay = 50 * time.Millisecond
	s, _ := bridgeServer(t, remote, true, nil)
	var wg sync.WaitGroup
	for _, model := range []string{"chatgpt", "chatgpt", "chatgpt", "grok", "grok"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answerOf(t, post(t, s, conv(model, "user", "hi")))
		}()
	}
	wg.Wait()
	if f.maxBusy["ChatGPT"] != 1 || f.maxBusy["Grok"] != 1 || f.maxAll != 2 {
		t.Errorf("at once: ChatGPT %d, Grok %d, all %d", f.maxBusy["ChatGPT"], f.maxBusy["Grok"], f.maxAll)
	}
	// A request that waits its turn past its timeout is a 504; the one
	// before it is answered.
	b := NewBrowser(BrowserConfig{Remote: remote, Temporary: true})
	patient := NewServer(b, Config{Models: Models, CheckModel: true, Timeout: time.Minute}, nil)
	hasty := NewServer(b, Config{Models: Models, CheckModel: true, Timeout: 80 * time.Millisecond}, nil)
	f.delay = 200 * time.Millisecond
	var first *httptest.ResponseRecorder
	wg.Add(1)
	go func() { defer wg.Done(); first = post(t, patient, conv("claude", "user", "one")) }()
	time.Sleep(20 * time.Millisecond)
	w := post(t, hasty, conv("claude", "user", "two"))
	wg.Wait()
	if m, _, code := openAIErrorOf(t, w.Body.Bytes()); w.Code != 504 || code != "timeout" || !strings.Contains(m, "waited all along for the Claude request before it") {
		t.Errorf("waited: %d %s", w.Code, w.Body)
	}
	if first.Code != 200 {
		t.Errorf("the first: %d %s", first.Code, first.Body)
	}
}

// Temporary: every request a Temporary chat with all of the conversation,
// nothing kept.
func TestBrowserTemporary(t *testing.T) {
	f, remote := newFakeRemote(t)
	s, b := bridgeServer(t, remote, true, nil)
	answerOf(t, post(t, s, conv("chatgpt", "user", "hi")))
	answerOf(t, post(t, s, conv("chatgpt", "user", "hi", "assistant", "answer 1", "user", "again")))
	asks := f.take()
	if len(asks) != 2 || asks[0].keep || asks[1].keep || asks[1].chat != "" || asks[0].prompt != "hi" ||
		!strings.HasPrefix(asks[1].prompt, ConversationNote) || !strings.HasSuffix(asks[1].prompt, "[User]\nagain") {
		t.Errorf("asks: %+v", asks)
	}
	if n := len(b.Sessions().List()); n != 0 {
		t.Errorf("kept %d", n)
	}
}

// Tools in a kept chat: the protocol with the first ask, the calls come
// back as tool_calls with ids, and the results go into the same chat with
// a reminder only; the answer that uses them is text.
func TestBrowserTools(t *testing.T) {
	f, remote := newFakeRemote(t)
	s, _ := bridgeServer(t, remote, false, nil)
	spec := testSpec(t, "")
	f.say("```json\n{\"tool_calls\": [{\"name\": \"get_time\", \"arguments\": {\"tz\": \"UTC\"}}]}\n```")
	body := `{"model": "chatgpt", ` + testTools + `, "messages": [{"role": "user", "content": "What time is it in UTC?"}]}`
	w := post(t, s, body)
	var c struct {
		Choices []struct {
			Message struct {
				Content   *string    `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || w.Code != 200 || c.Choices[0].FinishReason != "tool_calls" || len(c.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("tool calls: %d %s", w.Code, w.Body)
	}
	call := c.Choices[0].Message.ToolCalls[0]
	asks := f.take()
	if !strings.HasPrefix(call.ID, "call_") || call.Function != (ToolFunction{"get_time", `{"tz":"UTC"}`}) ||
		len(asks) != 1 || asks[0].chat != "" || asks[0].prompt != spec.Protocol()+"\n\n---\n\n"+ConversationNote+"\n\n[User]\nWhat time is it in UTC?\n\n---\n\n"+spec.Reminder(false) {
		t.Fatalf("first: %+v %+v", call, asks)
	}
	// The client sends the call back as it got it (arguments with other
	// spacing), and the tool's result.
	f.say("It is 12:00 UTC.")
	next := `{"model": "chatgpt", ` + testTools + `, "messages": [{"role": "user", "content": "What time is it in UTC?"},
		{"role": "assistant", "content": null, "tool_calls": [{"id": "` + call.ID + `", "type": "function", "function": {"name": "get_time", "arguments": "{\"tz\": \"UTC\"}"}}]},
		{"role": "tool", "tool_call_id": "` + call.ID + `", "content": "12:00"}]}`
	if got := answerOf(t, post(t, s, next)); got != "It is 12:00 UTC." {
		t.Errorf("the answer: %q", got)
	}
	asks = f.take()
	if len(asks) != 1 || asks[0].chat != "https://chatgpt.com/c/kept1" || asks[0].prompt != "[Tool result "+call.ID+" get_time({\"tz\":\"UTC\"})]\n12:00\n\n"+spec.Reminder(true) {
		t.Errorf("the result: %+v", asks)
	}
	// A broken call in the kept chat is corrected there.
	f.say(`{"tool_calls": [{"name": "now", "arguments": {}}]}`, "```json\n{\"tool_calls\": [{\"name\": \"add\", \"arguments\": {\"a\": 1, \"b\": 2}}]}\n```")
	third := strings.TrimSuffix(strings.TrimSpace(next), "]}") + `, {"role": "assistant", "content": "It is 12:00 UTC."}, {"role": "user", "content": "And 1+2? Use the tools."}]}`
	if w = post(t, s, third); w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"add"`) {
		t.Fatalf("third: %d %s", w.Code, w.Body)
	}
	if asks = f.take(); len(asks) != 2 || asks[0].chat != "https://chatgpt.com/c/kept1" || asks[0].prompt != "And 1+2? Use the tools.\n\n"+spec.Reminder(false) ||
		asks[1].chat != "https://chatgpt.com/c/kept1" || !strings.HasPrefix(asks[1].prompt, "Your last answer was not a valid function call: there is no function \"now\"") {
		t.Errorf("corrected in the chat: %+v", asks)
	}
}

// Kept chats survive a restart (the sessions' file), and the file keeps
// only the newest DefaultMaxSessions.
func TestSessionsFile(t *testing.T) {
	path := t.TempDir() + "/sub/sessions.json"
	f, remote := newFakeRemote(t)
	sessions, err := OpenSessions(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := bridgeServer(t, remote, false, sessions)
	a1 := answerOf(t, post(t, s, conv("claude", "user", "hi")))
	f.take()
	// Restarted: a new Browser on the same file.
	again, err := OpenSessions(path, 0)
	if err != nil || len(again.List()) != 1 || again.List()[0].Chat != "https://claude.ai/chat/kept1" || again.List()[0].Messages != 2 || again.List()[0].Site != "Claude" {
		t.Fatalf("reopened: %+v, %v", again.List(), err)
	}
	s2, _ := bridgeServer(t, remote, false, again)
	answerOf(t, post(t, s2, conv("claude", "user", "hi", "assistant", a1, "user", "still there?")))
	if asks := f.take(); len(asks) != 1 || asks[0].chat != "https://claude.ai/chat/kept1" || asks[0].prompt != "still there?" {
		t.Errorf("after a restart: %+v", asks)
	}
	// The newest 200 stay, oldest first. They start after now: the Claude
	// chat above was saved at time.Now(), and a fixed date that falls before
	// it once the clock passes it would keep that chat as the newest.
	start := time.Now().UTC().Add(time.Hour)
	for i := range DefaultMaxSessions + 5 {
		if err := again.Put(Session{Site: "ChatGPT", Chat: fmt.Sprintf("https://chatgpt.com/c/%d", i), Key: fmt.Sprint(i), Messages: 2, Updated: start.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	reread, err := OpenSessions(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	list := reread.List()
	if len(list) != DefaultMaxSessions || list[0].Chat == "https://claude.ai/chat/kept1" || list[len(list)-1].Chat != fmt.Sprintf("https://chatgpt.com/c/%d", DefaultMaxSessions+4) {
		t.Errorf("capped: %d, first %+v, last %+v", len(list), list[0], list[len(list)-1])
	}
	if _, err := OpenSessions(t.TempDir()+"/none.json", 0); err != nil {
		t.Errorf("no file yet: %v", err)
	}
	bad := t.TempDir() + "/bad.json"
	os.WriteFile(bad, []byte("{"), 0o600)
	if _, err := OpenSessions(bad, 0); err == nil {
		t.Error("a broken file: no error")
	}
}

// The fingerprint: whitespace around a text, the spacing and key order of
// a call's arguments do not count; a word, a role, a call's id do.
func TestFingerprint(t *testing.T) {
	call := func(id, args string) []ToolCall {
		return []ToolCall{{ID: id, Type: "function", Function: ToolFunction{"f", args}}}
	}
	base := []Message{{Role: "user", Content: "hi"}, {Role: "assistant", ToolCalls: call("call_1", `{"a":1,"b":[1,2]}`)}, {Role: "tool", ToolCallID: "call_1", Content: "ok"}}
	same := []Message{{Role: "user", Content: " hi\n"}, {Role: "assistant", ToolCalls: call("call_1", `{ "b": [1, 2], "a": 1 }`)}, {Role: "tool", ToolCallID: "call_1", Content: "ok ", Name: "f"}}
	if Fingerprint(base) != Fingerprint(same) {
		t.Error("the same conversation reads differently")
	}
	for name, other := range map[string][]Message{
		"a word": {{Role: "user", Content: "hi!"}, base[1], base[2]},
		"a role": {{Role: "system", Content: "hi"}, base[1], base[2]},
		"an id":  {base[0], {Role: "assistant", ToolCalls: call("call_2", `{"a":1,"b":[1,2]}`)}, base[2]},
		"args":   {base[0], {Role: "assistant", ToolCalls: call("call_1", `{"a":2,"b":[1,2]}`)}, base[2]},
		"fewer":  base[:2],
	} {
		if Fingerprint(other) == Fingerprint(base) {
			t.Errorf("%s: the same fingerprint", name)
		}
	}
}

// A kept chat deleted on the site: the conversation starts again in a new
// one, with all of it, which the session keeps from then on.
func TestBrowserChatGone(t *testing.T) {
	f, remote := newFakeRemote(t)
	sessions, _ := OpenSessions("", 0)
	s, _ := bridgeServer(t, remote, false, sessions)
	turns := []Message{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}}
	_ = sessions.Put(Session{Site: "Grok", Chat: "https://grok.com/c/gone", Key: Fingerprint(turns), Messages: 2})
	answerOf(t, post(t, s, conv("grok", "user", "hi", "assistant", "hello", "user", "q")))
	asks := f.take()
	if len(asks) != 2 || asks[0].chat != "https://grok.com/c/gone" || asks[0].prompt != "q" || asks[1].chat != "" || !strings.Contains(asks[1].prompt, "[Assistant]\nhello\n\n[User]\nq") {
		t.Errorf("asks: %+v", asks)
	}
	if l := sessions.List(); len(l) != 1 || l[0].Chat != "https://grok.com/c/kept1" || l[0].Messages != 4 {
		t.Errorf("sessions: %+v", l)
	}
}

// San Remote's errors in OpenAI's shape: a refusal 403 (not retried by
// clients), the api not running 503; a failed ask keeps the session, so a
// retry goes on in the same chat. An unknown model is a 404.
func TestBrowserErrors(t *testing.T) {
	f, remote := newFakeRemote(t)
	sessions, _ := OpenSessions("", 0)
	s, b := bridgeServer(t, remote, false, sessions)
	a1 := answerOf(t, post(t, s, conv("chatgpt", "user", "hi")))
	f.refuse = "chatgpt: the browser is not signed in to ChatGPT"
	next := conv("chatgpt", "user", "hi", "assistant", a1, "user", "again")
	w := post(t, s, next)
	if m, typ, code := openAIErrorOf(t, w.Body.Bytes()); w.Code != 403 || typ != "invalid_request_error" || code != "refused" || m != "ChatGPT: chatgpt: the browser is not signed in to ChatGPT" {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}
	f.refuse = ""
	f.take()
	answerOf(t, post(t, s, next))
	if asks := f.take(); len(asks) != 1 || asks[0].chat != "https://chatgpt.com/c/kept1" || asks[0].prompt != "again" {
		t.Errorf("the retry: %+v", asks)
	}
	// No api there.
	down := NewServer(NewBrowser(BrowserConfig{Remote: san_remote_apps.NewClient("http://127.0.0.1:1")}), Config{Models: Models, CheckModel: true}, nil)
	w = post(t, down, conv("gemini", "user", "hi"))
	if m, typ, _ := openAIErrorOf(t, w.Body.Bytes()); w.Code != 503 || typ != "server_error" || !strings.Contains(m, "san_remote_apps api does not answer at http://127.0.0.1:1") {
		t.Errorf("no api: %d %s", w.Code, w.Body)
	}
	// An unknown model, asked of the Browser directly.
	if _, err := b.Ask(context.Background(), &Request{Model: "gpt-4o", Messages: []Message{{Role: "user", Content: "hi"}}}); err == nil {
		t.Error("unknown model: no error")
	} else if e := (*Error)(nil); !errors.As(err, &e) || e.Status != 404 || e.Code != "model_not_found" {
		t.Errorf("unknown model: %v", err)
	}
	if SiteOf(" ChatGPT ") != "ChatGPT" || SiteOf("gpt") != "" {
		t.Error("SiteOf")
	}
}

// A request's images go to the chat as files, attached with the prompt:
// all of them into a new chat, the new turn's into a kept chat that goes
// on; they are gone once answered.
func TestBrowserImages(t *testing.T) {
	f, remote := newFakeRemote(t)
	s, _ := bridgeServer(t, remote, false, nil)
	part := func(text string, data []byte) string {
		return `[{"type": "text", "text": "` + text + `"}, {"type": "image_url", "image_url": {"url": "` + pngURL(data) + `"}}]`
	}
	first := `{"model": "chatgpt", "messages": [{"role": "user", "content": ` + part("What number?", testPNG) + `}]}`
	a1 := answerOf(t, post(t, s, first))
	asks := f.take()
	if len(asks) != 1 || len(asks[0].files) != 1 || asks[0].present != 1 || asks[0].prompt != "What number?\n[image 1]" {
		t.Fatalf("first: %+v", asks)
	}
	if _, err := os.Stat(asks[0].files[0]); !os.IsNotExist(err) {
		t.Errorf("the image is still there: %v", err)
	}
	second := strings.TrimSuffix(first, "]}") + `, {"role": "assistant", "content": "` + a1 + `"}, {"role": "user", "content": "Sure?"}]}`
	answerOf(t, post(t, s, second))
	if asks = f.take(); len(asks) != 1 || asks[0].chat == "" || len(asks[0].files) != 0 || asks[0].prompt != "Sure?" {
		t.Errorf("second: %+v", asks)
	}
}
