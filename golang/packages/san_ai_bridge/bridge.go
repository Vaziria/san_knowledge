// Package san_ai_bridge is an OpenAI-compatible chat server whose answers
// come from somewhere else: a Backend. Its own backend, Browser, asks the
// browser chats (ChatGPT, Gemini, Claude on claude.ai, Grok on grok.com)
// in San's Chrome through a running san_remote_apps api, so any OpenAI client
// (Hermes, the openai SDKs, curl) talks with those sites (the user,
// 2026-12-02: "b", a standalone package rather than only the tower's
// OpenAI API trigger). The tower's OpenAI API trigger serves the same
// protocol from this package, with a backend that starts a workflow run
// (the user, 2026-12-02: "yes" to 1a 2a 3a: one copy of the code).
//
// The protocol parts:
//
//   - Server: GET /v1/models, GET /v1/models/<id> and POST
//     /v1/chat/completions, streamed or not, with an optional API key,
//     errors in OpenAI's shape, an SSE comment every KeepAlive while a
//     streamed answer is still to come.
//   - Messages: a request's conversation read (ParseRequest), written as
//     one labelled prompt for a chat that has seen none of it
//     (ConversationPrompt, method 1) or as only the newest turn for a chat
//     that has the rest (NewTurn, method 2).
//   - Tool calls, emulated: the web chats have no function calling, so the
//     request's tools go to the chat as a prompt protocol
//     (PromptWithTools) and the calls are read back from its answer
//     (ReadToolAnswer).
//   - Images in: a request's image parts saved as files (SaveImages), which
//     a browser ask attaches.
//
// A bridge to the browser chats, with its kept chats remembered in a file:
//
//	sessions, _ := san_ai_bridge.OpenSessions(path, 0)
//	b := san_ai_bridge.NewBrowser(san_ai_bridge.BrowserConfig{Sessions: sessions})
//	srv := san_ai_bridge.NewServer(b, san_ai_bridge.Config{Models: san_ai_bridge.Models, CheckModel: true}, log)
//	http.ListenAndServe("127.0.0.1:7481", srv)
package san_ai_bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Message is a message of a conversation, its content as text. An
// assistant's message may have tool calls, and a tool message is the result
// of the call ToolCallID, of the tool Name (tools.go). Images are the files
// of the message's images, [image n] in its text (images.go); refs are a
// request's images until they are saved. Its JSON is OpenAI's message, as
// the tower's Messages output gives it.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	Images     []string   `json:"images,omitempty"`
	refs       []imageRef
}

// StreamOptions is a request's stream_options.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// ChatRequest is what is read of a chat completion request; Spec is its
// tools, read (nil without). Fields it does not use (temperature,
// max_tokens, ...) are taken and ignored.
type ChatRequest struct {
	Model         string            `json:"model"`
	Messages      []json.RawMessage `json:"messages"`
	Stream        bool              `json:"stream"`
	StreamOptions *StreamOptions    `json:"stream_options"`
	ToolFields
	Spec *ToolSpec `json:"-"`
}

// ErrNoMessages is a conversation with no message.
var ErrNoMessages = errors.New("give at least one message")

// ParseMessages reads a conversation's messages: each a role (developer,
// the newer clients' name for system, is system; function, the old name
// for tool, is tool), its content as text, its images, an assistant's tool
// calls, and the call a tool message answers, whose tool's name it takes
// when it has none. files says the messages may name image files
// (images), as the tower's own Messages do; a request's may not, or a
// client could have a chat sent any image on this computer.
func ParseMessages(raw []json.RawMessage, files bool) ([]Message, error) {
	if len(raw) == 0 {
		return nil, ErrNoMessages
	}
	turns := make([]Message, 0, len(raw))
	called := map[string]string{} // a call's tool, by the call's id
	images := 0                   // the conversation's, so far
	for i, r := range raw {
		var m struct {
			Role       string            `json:"role"`
			Content    json.RawMessage   `json:"content"`
			ToolCalls  []json.RawMessage `json:"tool_calls"`
			ToolCallID string            `json:"tool_call_id"`
			Name       string            `json:"name"`
			Images     []string          `json:"images"`
		}
		if err := json.Unmarshal(r, &m); err != nil {
			return nil, fmt.Errorf("messages[%d]: give an object with role and content", i)
		}
		role := strings.ToLower(strings.TrimSpace(m.Role))
		switch role {
		case "":
			return nil, fmt.Errorf("messages[%d].role is empty", i)
		case "developer":
			role = "system"
		case "function":
			role = "tool"
		}
		text, refs, err := contentOf(m.Content, &images)
		if err != nil {
			return nil, fmt.Errorf("messages[%d].content: %w", i, err)
		}
		t := Message{Role: role, Content: text, refs: refs}
		if files {
			for _, p := range m.Images {
				if p = strings.TrimSpace(p); !filepath.IsAbs(p) {
					return nil, fmt.Errorf("messages[%d].images: %q is not an absolute path", i, p)
				}
				t.Images = append(t.Images, p)
			}
		}
		for j, tc := range m.ToolCalls {
			id, name, args, _, err := ReadCall(tc)
			if err != nil {
				return nil, fmt.Errorf("messages[%d].tool_calls[%d]: %v", i, j, err)
			}
			t.ToolCalls = append(t.ToolCalls, ToolCall{ID: id, Type: "function", Function: ToolFunction{Name: name, Arguments: args}})
			if id != "" {
				called[id] = name
			}
		}
		if role == "tool" {
			t.ToolCallID, t.Name = strings.TrimSpace(m.ToolCallID), strings.TrimSpace(m.Name)
			if t.Name == "" {
				t.Name = called[t.ToolCallID]
			}
		}
		turns = append(turns, t)
	}
	return turns, nil
}

// contentOf is a message's content as text, and its images: a string, or a
// list of parts whose text parts ({"type": "text", "text": ...}) are joined
// by line breaks, each image part ({"type": "image_url", "image_url":
// {"url": ...}}, or the Responses API's input_image) being [image n] there,
// n counted over the conversation (images); other parts, such as audio, are
// left out. No content, as an assistant's tool call has, is empty.
func contentOf(raw json.RawMessage, images *int) (string, []imageRef, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil, nil
	}
	var parts []struct {
		Type     string          `json:"type"`
		Text     *string         `json:"text"`
		ImageURL json.RawMessage `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", nil, errors.New("give text, or a list of text and image_url parts")
	}
	var texts []string
	var refs []imageRef
	for j, p := range parts {
		switch {
		case p.Text != nil:
			texts = append(texts, *p.Text)
		case p.Type == "image_url" || p.Type == "input_image" || (p.Type == "" && len(p.ImageURL) > 0):
			link, err := partImage(p.ImageURL)
			if err != nil {
				return "", nil, fmt.Errorf("[%d].image_url: %w", j, err)
			}
			*images++
			refs = append(refs, imageRef{N: *images, URL: link})
			texts = append(texts, fmt.Sprintf("[image %d]", *images))
		}
	}
	return strings.Join(texts, "\n"), refs, nil
}

// ParseRequest reads a chat completion request's body, its tools and its
// conversation, which must have a user message with text or an image.
// files says its messages may name image files (ParseMessages): the
// tower's own run data, never a client's request.
func ParseRequest(body []byte, files bool) (ChatRequest, []Message, error) {
	var req ChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return req, nil, fmt.Errorf("the body is not a chat request's JSON: %v", err)
	}
	spec, err := req.ToolFields.Spec()
	if err != nil {
		return req, nil, err
	}
	req.Spec = spec
	turns, err := ParseMessages(req.Messages, files)
	switch {
	case errors.Is(err, ErrNoMessages):
		return req, nil, fmt.Errorf("messages: %w", err)
	case err != nil:
		return req, nil, err
	}
	i := LastUser(turns)
	if i < 0 {
		return req, nil, errors.New("messages: give a user message")
	}
	if strings.TrimSpace(turns[i].Content) == "" {
		return req, nil, errors.New("the last user message has no text and no image")
	}
	return req, turns, nil
}

// LastUser is the index of the conversation's last user message, -1 when
// it has none.
func LastUser(turns []Message) int {
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].Role == "user" {
			return i
		}
	}
	return -1
}

// LastUserText is the conversation's last user message's text, "" when it
// has none.
func LastUserText(turns []Message) string {
	if i := LastUser(turns); i >= 0 {
		return turns[i].Content
	}
	return ""
}

func roleLabel(role string) string {
	switch role {
	case "":
		return "Message"
	case "system":
		return "System"
	case "user":
		return "User"
	case "assistant":
		return "Assistant"
	}
	return strings.ToUpper(role[:1]) + role[1:]
}

// ConversationNote heads a conversation written as one prompt, and
// ResultsNote one that ends with tool results: with "Answer only the last
// User message" there, ChatGPT asked for the same tools again and again
// (2026-11-03).
const (
	ConversationNote = "The conversation so far is below, each message under its speaker's label. Answer only the last User message, as the Assistant, without a label."
	ResultsNote      = "The conversation so far is below, each message under its speaker's label. It ends with the results of the functions the Assistant asked me to run, under [Tool result ...]: use them to answer the last User message, as the Assistant, without a label."
)

// EndsWithResults says whether a conversation ends with tool results,
// which the answer is to use.
func EndsWithResults(turns []Message) bool {
	return len(turns) > 0 && turns[len(turns)-1].Role == "tool"
}

// callsOf are the conversation's tool calls, by id: what a tool result
// answers, for its label.
func callsOf(turns []Message) map[string]ToolFunction {
	calls := map[string]ToolFunction{}
	for _, t := range turns {
		for _, tc := range t.ToolCalls {
			if tc.ID != "" {
				calls[tc.ID] = tc.Function
			}
		}
	}
	return calls
}

// callLabel names a call: its id, its tool, and its arguments, cut short.
func callLabel(id, name, args string) string {
	s := strings.TrimSpace(id + " " + name)
	if args != "" {
		s += "(" + clip(args, 300) + ")"
	}
	return s
}

// writeTurn writes a message under its speaker's label. An assistant's tool
// calls follow its text, each as [Tool call <id> <name>(<arguments>)]; a
// tool's result is under [Tool result <id> <name>(<arguments>)], the
// arguments of the call it answers.
func writeTurn(b *strings.Builder, t Message, calls map[string]ToolFunction) {
	if t.Role == "tool" {
		fmt.Fprintf(b, "[Tool result %s]\n%s\n\n", callLabel(t.ToolCallID, t.Name, calls[t.ToolCallID].Arguments), strings.TrimSpace(t.Content))
		return
	}
	text := strings.TrimSpace(t.Content)
	for _, tc := range t.ToolCalls {
		text = strings.TrimSpace(text + "\n[Tool call " + callLabel(tc.ID, tc.Function.Name, tc.Function.Arguments) + "]")
	}
	fmt.Fprintf(b, "[%s]\n%s\n\n", roleLabel(t.Role), text)
}

// ConversationPrompt is the whole conversation as one prompt, for a chat
// that has seen none of it (method 1): a lone user message as it is, else
// each message under its speaker's label ([System], [User], [Assistant]),
// in order, after a line asking for an answer to the last user message.
func ConversationPrompt(turns []Message) string {
	if len(turns) == 1 && turns[0].Role == "user" {
		return strings.TrimSpace(turns[0].Content)
	}
	return LabelledConversation(turns)
}

// LabelledConversation is the conversation with each message labelled, a
// lone one too.
func LabelledConversation(turns []Message) string {
	calls := callsOf(turns)
	var b strings.Builder
	if EndsWithResults(turns) {
		b.WriteString(ResultsNote + "\n\n")
	} else {
		b.WriteString(ConversationNote + "\n\n")
	}
	for _, t := range turns {
		writeTurn(&b, t, calls)
	}
	return strings.TrimSpace(b.String())
}

// NewTurn is what came after the conversation's last assistant message,
// for a chat that has the rest (method 2): the user's newest message, or
// messages, as they are, a blank line between; with any other message
// among them (a system one, a tool's result), each under its label.
func NewTurn(turns []Message) string {
	last := -1
	for i, t := range turns {
		if t.Role == "assistant" {
			last = i
		}
	}
	rest := turns[last+1:]
	plain := !slices.ContainsFunc(rest, func(t Message) bool { return t.Role != "user" })
	calls := callsOf(turns)
	var b strings.Builder
	for _, t := range rest {
		if plain {
			b.WriteString(strings.TrimSpace(t.Content) + "\n\n")
		} else {
			writeTurn(&b, t, calls)
		}
	}
	return strings.TrimSpace(b.String())
}

// CountMessages counts a conversation's messages: "1 message", "3
// messages".
func CountMessages(n int) string { return plural(n, "message", "messages") }

// NewConversation says whether a conversation is at its start: no
// assistant message yet.
func NewConversation(turns []Message) bool {
	return !slices.ContainsFunc(turns, func(t Message) bool { return t.Role == "assistant" })
}

// clip is s cut to n characters, with … when it was longer.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// plural is n things, as "1 tool" or "2 tools".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
