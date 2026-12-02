package san_ai_bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Tool calls through the browser chats (the user, 2026-11-03: "Can we add
// tool call and image ?", then "Yea I follow your recommendation, go
// ahead"). The web chats have no function calling an outside program can
// use, so it is emulated with a prompt protocol: the chat is told the
// request's tools, with their JSON schemas, and asked to answer a call as
// one JSON object in a code block (PromptWithTools). The answer is read
// tolerantly (a code block or not, prose around it, one call as a bare
// object, arguments as a string), and an answer that tried to call a tool
// and failed, or plain text when a call was required, is corrected once
// (ReadToolAnswer). The client gets the calls as OpenAI's tool_calls, runs
// the tools and sends their results, which go to the chat as text.

// ToolFunction is a tool call's function: its name, and its arguments, a
// JSON object written as text, as OpenAI's API has them.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolCall is an assistant's tool call, in OpenAI's shape.
type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolDef is a function a request offers as a tool, with the JSON schema
// of its arguments.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ToolFields are a chat request's fields on tools, as it sent them.
type ToolFields struct {
	Tools      []json.RawMessage `json:"tools,omitempty"`
	ToolChoice json.RawMessage   `json:"tool_choice,omitempty"`
	Parallel   *bool             `json:"parallel_tool_calls,omitempty"`
}

// ToolSpec is what a request says of tools, read: the functions it offers,
// tool_choice (auto, none, required, or function: the one named Name), and
// whether several calls may come in one answer.
type ToolSpec struct {
	Tools    []ToolDef
	Choice   string
	Name     string
	Parallel bool
}

// Spec reads a request's tools: nil when it offers none (a tool_choice
// alone is left out).
func (f ToolFields) Spec() (*ToolSpec, error) {
	if len(f.Tools) == 0 {
		return nil, nil
	}
	s := &ToolSpec{Choice: "auto", Parallel: f.Parallel == nil || *f.Parallel}
	for i, raw := range f.Tools {
		var t struct {
			Type     string   `json:"type"`
			Function *ToolDef `json:"function"`
			ToolDef           // the Responses API's flat shape
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("tools[%d]: give an object such as {\"type\": \"function\", \"function\": {\"name\": ..., \"parameters\": ...}}", i)
		}
		if t.Type != "" && t.Type != "function" {
			return nil, fmt.Errorf("tools[%d]: type %q: only function tools reach the chat", i, t.Type)
		}
		def := t.ToolDef
		if t.Function != nil {
			def = *t.Function
		}
		def.Name = strings.TrimSpace(def.Name)
		switch {
		case def.Name == "":
			return nil, fmt.Errorf("tools[%d].function.name is empty", i)
		case strings.ContainsAny(def.Name, " \t\r\n\"'()[]{}"):
			return nil, fmt.Errorf("tools[%d].function.name %q: give letters, digits, _ or -", i, def.Name)
		case s.Tool(def.Name) != "":
			return nil, fmt.Errorf("tools: two are named %s", def.Name)
		}
		if p := bytes.TrimSpace(def.Parameters); len(p) == 0 || string(p) == "null" {
			def.Parameters = nil
		} else {
			// Keys sorted, as the tower's Tools (a structpb) gives them
			// back, so a list reads the same either way.
			dec := json.NewDecoder(bytes.NewReader(p))
			dec.UseNumber()
			var schema any
			if err := dec.Decode(&schema); err != nil {
				return nil, fmt.Errorf("tools[%d].function.parameters: %v", i, err)
			}
			b, err := json.Marshal(schema)
			if err != nil {
				return nil, fmt.Errorf("tools[%d].function.parameters: %v", i, err)
			}
			def.Parameters = b
		}
		s.Tools = append(s.Tools, def)
	}
	choice := bytes.TrimSpace(f.ToolChoice)
	var word string
	var named struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function *struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	switch {
	case len(choice) == 0 || string(choice) == "null":
	case json.Unmarshal(choice, &word) == nil:
		switch w := strings.ToLower(strings.TrimSpace(word)); w {
		case "auto", "none", "required":
			s.Choice = w
		default:
			return nil, fmt.Errorf(`tool_choice %q: give auto, none, required, or {"type": "function", "function": {"name": ...}}`, word)
		}
	case json.Unmarshal(choice, &named) == nil:
		name := named.Name
		if named.Function != nil {
			name = named.Function.Name
		}
		switch t := strings.ToLower(named.Type); {
		case strings.TrimSpace(name) != "":
			s.Choice, s.Name = "function", s.Tool(strings.TrimSpace(name))
			if s.Name == "" {
				return nil, fmt.Errorf("tool_choice names %s, which is not in tools", name)
			}
		case t == "auto" || t == "none" || t == "required":
			s.Choice = t
		default:
			return nil, errors.New(`tool_choice: give auto, none, required, or {"type": "function", "function": {"name": ...}}`)
		}
	default:
		return nil, errors.New(`tool_choice: give auto, none, required, or {"type": "function", "function": {"name": ...}}`)
	}
	return s, nil
}

// Tool is the name of the tool called name, the same letters in another
// case too; "" when there is none.
func (s *ToolSpec) Tool(name string) string {
	for _, t := range s.Tools {
		if t.Name == name {
			return t.Name
		}
	}
	for _, t := range s.Tools {
		if strings.EqualFold(t.Name, name) {
			return t.Name
		}
	}
	return ""
}

// Names are the tools' names, in order; none for a nil spec.
func (s *ToolSpec) Names() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.Tools))
	for i, t := range s.Tools {
		out[i] = t.Name
	}
	return out
}

// On says whether the chat is to be told the tools: there are some, and
// tool_choice is not none.
func (s *ToolSpec) On() bool { return s != nil && s.Choice != "none" }

// Hash tells one list of tools from another: a kept chat that has seen
// these gets a reminder, not the whole list again.
func (s *ToolSpec) Hash() string {
	b, _ := json.Marshal(s.Tools)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// ChoiceValue is tool_choice as a request gives it, and ChoiceText as the
// logs say it.
func (s *ToolSpec) ChoiceValue() any {
	if s.Choice == "function" {
		return map[string]any{"type": "function", "function": map[string]any{"name": s.Name}}
	}
	return s.Choice
}

// ChoiceText is tool_choice as the logs say it: auto, none, required, or
// "function <name>".
func (s *ToolSpec) ChoiceText() string {
	if s.Choice == "function" {
		return "function " + s.Name
	}
	return s.Choice
}

// The protocol's texts. A call's shape is the same everywhere it is said.
// The chat is asked to have the user run the functions, not to call tools:
// framed as tools connected to the chat, ChatGPT often answered that they
// "aren't connected to this chat" and answered itself (2026-11-03, 2 of 4
// asks); asked to have the user run them, it called them 3 of 3 times.
const (
	toolCallShape = `{"tool_calls": [{"name": "<function name>", "arguments": {<the arguments, as the function's schema asks>}}]}`
	toolCallBrief = `{"tool_calls": [{"name": ..., "arguments": {...}}]}`
)

// ToolsOff goes into a chat that has seen tools when tool_choice is none.
const ToolsOff = "(Answer this one in plain text, without asking me to run any function.)"

// Protocol tells a chat that has not seen these tools what they are and
// how to call them. The rule of this turn (tool_choice) is in Reminder,
// which ends every prompt with tools.
func (s *ToolSpec) Protocol() string {
	var b strings.Builder
	b.WriteString("FUNCTIONS\n\n")
	b.WriteString("I have the functions listed below on my computer, and I run them for you. When you need one (for information it gives, or for something it does), ask me to run it by replying with only this JSON object in a ```json code block, with nothing before or after it:\n\n")
	b.WriteString("```json\n" + toolCallShape + "\n```\n\n")
	b.WriteString("I will run them and reply with their results, each under [Tool result <id> <name>(<arguments>)]; then go on: ask for more, or answer. ")
	if s.Parallel {
		b.WriteString("To ask for several at once, put one item per call in tool_calls. ")
	} else {
		b.WriteString("Ask for one at a time: exactly one item in tool_calls. ")
	}
	b.WriteString("When none is needed, answer normally, in plain text, without that JSON. Ask only for the functions listed below, with arguments that match their schema, and do not guess what they would return or work it out yourself: ask me to run them.\n\n")
	b.WriteString("The functions:\n")
	for _, t := range s.Tools {
		b.WriteString("\n- " + t.Name)
		if d := strings.TrimSpace(t.Description); d != "" {
			b.WriteString(": " + strings.ReplaceAll(d, "\n", "\n  "))
		}
		params := "{}"
		if t.Parameters != nil {
			params = string(t.Parameters)
		}
		b.WriteString("\n  Arguments (JSON schema): " + params)
	}
	return b.String()
}

// Rule is this turn's rule, by tool_choice; results says the turn brings
// tool results, which the answer is to use: then tool_choice auto asks for
// the answer, and a call only for a result still missing ("ask whenever"
// had ChatGPT ask for the same tools again, 2026-11-03).
func (s *ToolSpec) Rule(results bool) string {
	list := strings.Join(s.Names(), ", ")
	switch s.Choice {
	case "required":
		return "you must ask me to run at least one of the functions (" + list + ") now: reply with only the JSON object " + toolCallBrief + " in a ```json code block."
	case "function":
		return fmt.Sprintf(`you must ask me to run the function %s now: reply with only the JSON object {"tool_calls": [{"name": %q, "arguments": {...}}]} in a `+"```json code block.", s.Name, s.Name)
	}
	if results {
		return "the results of the functions you asked for are above, under [Tool result ...]: answer with them now, in plain text. Ask me to run a function again (only the JSON object " + toolCallBrief + " in a ```json code block) only for a result you do not have yet."
	}
	return "you can ask me to run the functions (" + list + ") by replying with only the JSON object " + toolCallBrief + " in a ```json code block. Ask whenever one of them can do what is asked, rather than answering from your own knowledge; when none is needed, answer normally in plain text."
}

// Reminder ends each prompt with tools.
func (s *ToolSpec) Reminder(results bool) string { return "Reminder: " + s.Rule(results) }

// Correction asks once more after an answer that is not a valid call:
// inChat in the chat that gave it, else in a new chat, after the prompt.
func (s *ToolSpec) Correction(why string, inChat, results bool) string {
	if inChat {
		return "Your last answer was not a valid function call: " + why + ". " + capitalize(s.Rule(results))
	}
	return "Note: an earlier answer to this was not a valid function call: " + why + ". " + capitalize(s.Rule(results))
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Log takes the notes of an ask: what goes to the chat and why (Infof),
// and what was corrected or left out (Warnf). The tower writes them to the
// step's log, the CLI to its own.
type Log interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

// NopLog is a Log that drops every note.
type NopLog struct{}

func (NopLog) Infof(string, ...any) {}
func (NopLog) Warnf(string, ...any) {}

// PromptWithTools is the prompt an ask sends into chat ("" a new chat)
// with tools; seen is the hash (ToolSpec.Hash) of the tools that chat has
// been told ("" none). A chat that has not seen them gets the protocol,
// the prompt and the reminder; one that has, the prompt and the reminder.
// A new chat with a conversation (turns) gets the whole of it, each
// message labelled. With tool_choice none no tools are told, and a chat
// that has seen some is asked for plain text.
func PromptWithTools(tools *ToolSpec, turns []Message, prompt, chat, seen string, log Log) string {
	switch {
	case tools == nil:
		return prompt
	case !tools.On():
		if chat != "" && seen != "" {
			return prompt + "\n\n" + ToolsOff
		}
		return prompt
	case chat != "" && seen == tools.Hash():
		log.Infof("Tools: the chat has these %d tools already: a reminder goes with the message (tool_choice %s)", len(tools.Tools), tools.ChoiceText())
		return prompt + "\n\n" + tools.Reminder(EndsWithResults(turns))
	}
	if chat == "" && turns != nil {
		prompt = LabelledConversation(turns)
	}
	log.Infof("Tools: %s (tool_choice %s): the protocol goes with the prompt", strings.Join(tools.Names(), ", "), tools.ChoiceText())
	return tools.Protocol() + "\n\n---\n\n" + prompt + "\n\n---\n\n" + tools.Reminder(EndsWithResults(turns))
}

// AskAgain asks the site once more, as the first ask did: prompt into chat
// ("" a new chat); it gives the answer and the chat's link.
type AskAgain func(prompt, chat string) (answer, link string, err error)

// ReadToolAnswer reads an answer under the tools protocol: the calls it
// makes, none for plain text. An answer that tried to call tools and
// failed (no JSON that reads, an unknown tool, arguments that are not an
// object), plain text when tool_choice wants a call, one that says it
// cannot use the functions, or plain text to a message that asks for them
// (ToolsAsked: turns, or prompt without a conversation) is corrected once:
// in the chat it came from (link), or, from a Temporary chat, which cannot
// be opened again, in a new one with what was asked (asked) and the
// correction. Still not a valid call, it is plain text with tool_choice
// auto, else an error. An error of again comes back as it is. The calls
// have no ids yet.
func ReadToolAnswer(tools *ToolSpec, turns []Message, prompt, asked, answer, link string, again AskAgain, log Log) (string, []ToolCall, error) {
	results := EndsWithResults(turns)
	calls, bad := ParseToolAnswer(answer, tools)
	if bad == "" && len(calls) == 0 && ToolsAsked(turns, prompt, tools) {
		bad = "it is plain text, but the message asks for the functions: ask me to run them rather than answering yourself"
	}
	if bad != "" {
		log.Warnf("the answer is not a valid tool call (%s): asking once more", bad)
		var err error
		if link != "" {
			answer, _, err = again(tools.Correction(bad, true, results), link)
		} else {
			answer, _, err = again(asked+"\n\n"+tools.Correction(bad, false, results), "")
		}
		if err != nil {
			return "", nil, err
		}
		if calls, bad = ParseToolAnswer(answer, tools); bad != "" {
			if tools.Choice != "auto" {
				return "", nil, fmt.Errorf("the chat did not call a tool as tool_choice %s asks, after a correction (%s): its answer: %s", tools.ChoiceText(), bad, clip(answer, 300))
			}
			log.Warnf("still not a valid tool call (%s): it goes as a plain answer", bad)
			return answer, nil, nil
		}
	}
	if len(calls) > 1 && !tools.Parallel {
		log.Warnf("the answer calls %d tools, but parallel_tool_calls is false: only the first, %s, goes", len(calls), calls[0].Function.Name)
		calls = calls[:1]
	}
	if len(calls) == 0 {
		log.Infof("the answer is plain text: no tool call")
	} else {
		names := make([]string, len(calls))
		for i, tc := range calls {
			names[i] = tc.Function.Name
		}
		log.Infof("the answer calls %s: %s", plural(len(calls), "tool", "tools"), strings.Join(names, ", "))
	}
	return answer, calls, nil
}
