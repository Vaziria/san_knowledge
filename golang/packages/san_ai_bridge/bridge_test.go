package san_ai_bridge

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A request's messages: content as a string or as parts (an image part is
// [image n] in the text, n over the conversation), developer as system; what
// is wrong with one says where. A request's messages cannot name files.
func TestParseRequest(t *testing.T) {
	req, turns, err := ParseRequest([]byte(`{"model": "gpt-4o", "stream": true, "stream_options": {"include_usage": true}, "messages": [
		{"role": "developer", "content": "Be brief."},
		{"role": "user", "content": [{"type": "text", "text": "Look:"}, {"type": "image_url", "image_url": {"url": "x"}}, {"type": "text", "text": "what is it?"}], "images": ["C:/secret.png"]},
		{"role": "assistant", "content": null},
		{"role": "Assistant", "content": "A cat."},
		{"role": "user", "content": [{"type": "input_image", "image_url": "https://example.com/b.png"}]}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []Message{{Role: "system", Content: "Be brief."}, {Role: "user", Content: "Look:\n[image 1]\nwhat is it?", refs: []imageRef{{1, "x"}}},
		{Role: "assistant", Content: ""}, {Role: "assistant", Content: "A cat."}, {Role: "user", Content: "[image 2]", refs: []imageRef{{2, "https://example.com/b.png"}}}}
	if !reflect.DeepEqual(turns, want) || req.Model != "gpt-4o" || !req.Stream || !req.StreamOptions.IncludeUsage {
		t.Errorf("got %+v, %+v", req, turns)
	}
	for body, wantErr := range map[string]string{
		`not json`:         "not a chat request's JSON",
		`{}`:               "messages: give at least one message",
		`{"messages": []}`: "messages: give at least one message",
		`{"messages": [{"role": "system", "content": "x"}]}`:                   "give a user message",
		`{"messages": [{"role": "user", "content": "  "}]}`:                    "has no text",
		`{"messages": [{"role": "user", "content": [{"type": "image_url"}]}]}`: "[0].image_url: give image_url as",
		`{"messages": [{"role": "user", "content": [{"type": "audio"}]}]}`:     "has no text and no image",
		`{"messages": [{"content": "x"}]}`:                                     "messages[0].role is empty",
		`{"messages": [{"role": "user", "content": 5}]}`:                       "messages[0].content: give text",
		`{"messages": ["hi"]}`:                                                 "messages[0]: give an object",
	} {
		if _, _, err := ParseRequest([]byte(body), false); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: %v, want %q", body, err, wantErr)
		}
	}
	// The tower's own run data may name image files, absolute only.
	_, turns, err = ParseRequest([]byte(`{"messages": [{"role": "user", "content": "x", "images": ["C:/a.png"]}]}`), true)
	if err != nil || !reflect.DeepEqual(turns[0].Images, []string{"C:/a.png"}) {
		t.Errorf("files: %+v, %v", turns, err)
	}
	if _, _, err := ParseRequest([]byte(`{"messages": [{"role": "user", "content": "x", "images": ["a.png"]}]}`), true); err == nil || !strings.Contains(err.Error(), "not an absolute path") {
		t.Errorf("a relative file: %v", err)
	}
}

// Fields a client sends that the bridge does not use (Hermes sends
// temperature, max_tokens and more), and content parts other than text and
// images, are taken and left out, not refused.
func TestParseRequestIgnores(t *testing.T) {
	req, turns, err := ParseRequest([]byte(`{"model": "chatgpt", "temperature": 0.2, "top_p": 1, "max_tokens": 4096, "max_completion_tokens": 100,
		"n": 1, "seed": 7, "stop": ["\n\n"], "presence_penalty": 0, "frequency_penalty": 0, "user": "hermes", "metadata": {"a": "b"},
		"reasoning_effort": "low", "response_format": {"type": "text"}, "logit_bias": {}, "store": false, "extra_body": {"x": 1},
		"messages": [{"role": "system", "content": "s", "cache_control": {"type": "ephemeral"}},
			{"role": "user", "name": "san", "content": [{"type": "text", "text": "hi", "cache_control": {"type": "ephemeral"}}, {"type": "input_audio", "input_audio": {"data": "x"}}, {"type": "file", "file": {}}]},
			{"role": "assistant", "content": "hello", "reasoning_content": "thinking", "refusal": null},
			{"role": "user", "content": "again"}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if req.Model != "chatgpt" || len(turns) != 4 || turns[1].Content != "hi" || turns[2].Content != "hello" || turns[3].Content != "again" {
		t.Errorf("%+v %+v", req, turns)
	}
}

// The whole conversation as one prompt (method 1), the newest turn (method
// 2), and whether a conversation is at its start.
func TestConversationText(t *testing.T) {
	one := []Message{{Role: "user", Content: " hi "}}
	if got := ConversationPrompt(one); got != "hi" {
		t.Errorf("a lone message: %q", got)
	}
	conv := []Message{{Role: "system", Content: "Be brief."}, {Role: "user", Content: "hi"}, {Role: "assistant", Content: "Hello!"}, {Role: "user", Content: "2+2?"}, {Role: "user", Content: "And 3+3?"}}
	want := ConversationNote + "\n\n[System]\nBe brief.\n\n[User]\nhi\n\n[Assistant]\nHello!\n\n[User]\n2+2?\n\n[User]\nAnd 3+3?"
	if got := ConversationPrompt(conv); got != want {
		t.Errorf("conversation:\n%s\nwant\n%s", got, want)
	}
	if got := NewTurn(conv); got != "2+2?\n\nAnd 3+3?" {
		t.Errorf("newest turn: %q", got)
	}
	if got := NewTurn([]Message{{Role: "system", Content: "s"}, {Role: "user", Content: "x"}}); got != "[System]\ns\n\n[User]\nx" {
		t.Errorf("a turn with a system message: %q", got)
	}
	if got := NewTurn([]Message{{Role: "user", Content: "x"}, {Role: "assistant", Content: "y"}}); got != "" {
		t.Errorf("nothing after the answer: %q", got)
	}
	if !NewConversation(one) || !NewConversation([]Message{{Role: "system", Content: "s"}, {Role: "user", Content: "x"}}) || NewConversation(conv) {
		t.Error("NewConversation")
	}
	if LastUserText(conv) != "And 3+3?" || LastUserText(nil) != "" {
		t.Error("LastUserText")
	}
	if CountMessages(1) != "1 message" || CountMessages(3) != "3 messages" {
		t.Error("CountMessages")
	}
}

// recorder is a Log that keeps its notes.
type recorder struct{ lines []string }

func (r *recorder) Infof(f string, a ...any) { r.lines = append(r.lines, "INFO "+fmt.Sprintf(f, a...)) }
func (r *recorder) Warnf(f string, a ...any) { r.lines = append(r.lines, "WARN "+fmt.Sprintf(f, a...)) }
func (r *recorder) text() string             { return strings.Join(r.lines, "\n") }

// What an ask of a conversation sends, and where: the whole of it into a
// new chat, the newest turn into a chat that goes on, a new conversation
// to a new chat even when a session keeps one.
func TestPlanAsk(t *testing.T) {
	first := []Message{{Role: "system", Content: "Be brief."}, {Role: "user", Content: "hi"}}
	next := append(append([]Message{}, first...), Message{Role: "assistant", Content: "hello"}, Message{Role: "user", Content: "and you?"})
	log := &recorder{}
	if chat, prompt, err := PlanAsk(first, "", false, log); err != nil || chat != "" || prompt != ConversationPrompt(first) || !strings.Contains(log.text(), "the whole conversation (2 messages)") {
		t.Errorf("new chat: %q %q %v %s", chat, prompt, err, log.text())
	}
	if chat, prompt, err := PlanAsk(next, "https://chatgpt.com/c/1", false, log); err != nil || chat != "https://chatgpt.com/c/1" || prompt != "and you?" {
		t.Errorf("goes on: %q %q %v", chat, prompt, err)
	}
	if chat, prompt, err := PlanAsk(first, "https://chatgpt.com/c/1", true, log); err != nil || chat != "" || prompt != ConversationPrompt(first) || !strings.Contains(log.text(), "a new conversation") {
		t.Errorf("a new conversation, a session's chat: %q %q %v", chat, prompt, err)
	}
	if _, _, err := PlanAsk(next[:3], "https://chatgpt.com/c/1", false, log); err == nil {
		t.Error("nothing to send: no error")
	}
}
