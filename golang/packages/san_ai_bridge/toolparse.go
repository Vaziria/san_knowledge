package san_ai_bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Reading a chat's answer under the tools protocol (tools.go), and JSON a
// chat wrote as text.

// ParseToolAnswer reads a chat's answer under the tools protocol: the calls
// in it, none for plain text; bad says why an answer that tried to call
// tools, or had to, is not a valid call. The calls are in the answer's code
// blocks (each may hold some), or in the answer itself, with prose around
// them; a call may be {"name", "arguments"} or OpenAI's {"function": ...},
// in tool_calls, a list, or alone; arguments may be an object or a JSON
// string of one.
func ParseToolAnswer(answer string, tools *ToolSpec) (calls []ToolCall, bad string) {
	found := false
	for _, block := range CodeBlocks(answer) {
		raw := LooseJSON(block)
		if raw == nil {
			continue
		}
		items, isCall, why := callItems(raw)
		if !isCall {
			continue
		}
		found = true
		if why == "" {
			var cs []ToolCall
			cs, why = tools.readCalls(items)
			calls = append(calls, cs...)
		}
		if why != "" && bad == "" {
			bad = why
		}
	}
	if found {
		if bad != "" {
			return nil, bad
		}
		return calls, ""
	}
	if raw := LooseJSON(answer); raw != nil {
		if items, isCall, why := callItems(raw); isCall {
			if why == "" {
				calls, why = tools.readCalls(items)
			}
			if why != "" {
				return nil, why
			}
			return calls, ""
		}
	}
	if strings.Contains(answer, `"tool_calls"`) || strings.Contains(answer, `"tool\_calls"`) {
		return nil, "it mentions tool_calls, but holds no JSON object that reads as a call"
	}
	switch tools.Choice {
	case "required":
		return nil, "it is plain text, but this turn must ask for a function"
	case "function":
		return nil, "it is plain text, but this turn must ask for " + tools.Name
	}
	if deniesTools(answer, tools) {
		return nil, "it says it cannot use the functions, but it can: by replying with the JSON object"
	}
	return nil, ""
}

// toolDenial is a sentence saying tools cannot be used: "the get_time and
// add tools aren't connected to this chat", "I couldn't invoke the external
// tools" (ChatGPT, 2026-11-03, answering itself instead).
var toolDenial = regexp.MustCompile(`(?i)\b(?:(?:are|is)n't|(?:are|is) not|not)\s+(?:directly\s+|currently\s+|actually\s+)?(?:connected|available|accessible|hooked up|integrated)\b|\b(?:can't|cannot|can not|couldn't|could not|unable to|don't have (?:access|the ability) to|do not have (?:access|the ability) to)\s+(?:directly\s+|actually\s+)?(?:call|invoke|run|use|access|execute|reach)\b`)

var sentenceEnd = regexp.MustCompile(`[.!?\n]+`)

// deniesTools says whether a plain answer says, in a sentence naming a
// function (or "tool"), that it cannot use them: a refusal of the protocol
// that one correction usually ends.
func deniesTools(answer string, tools *ToolSpec) bool {
	for _, sentence := range sentenceEnd.Split(answer, -1) {
		lower := strings.ToLower(sentence)
		named := strings.Contains(lower, "tool") || strings.Contains(lower, "function")
		for _, n := range tools.Names() {
			named = named || strings.Contains(lower, strings.ToLower(n))
		}
		if named && toolDenial.MatchString(sentence) {
			return true
		}
	}
	return false
}

// askForTools is a message asking in so many words for the tools: "use the
// tools for both", "call the get_time tool", "with your tools".
var askForTools = regexp.MustCompile(`(?i)\b(?:use|using|call|calling|run|running|with|via)\s+(?:the\s+|your\s+|my\s+|these\s+|those\s+|a\s+|an\s+)?(?:[\w-]+\s+)?tools?\b`)

// ToolsAsked says whether the message an ask answers asks for the tools by
// name or in so many words: then a plain answer is corrected once, since
// ChatGPT sometimes worked such a question out itself (2026-11-03: "UTC
// time: 15:04 ... 1234 + 5678 = 6912" to "Use the tools for both"). The
// message is the newest user message when nothing came after it (tool
// results are answered with what they gave), or prompt without a
// conversation (turns nil). Only tool names with _ or - count: "add" is a
// word too.
func ToolsAsked(turns []Message, prompt string, tools *ToolSpec) bool {
	text := prompt
	if turns != nil {
		if len(turns) == 0 || turns[len(turns)-1].Role != "user" {
			return false
		}
		text = turns[len(turns)-1].Content
	}
	if askForTools.MatchString(text) {
		return true
	}
	lower := strings.ToLower(text)
	for _, n := range tools.Names() {
		if strings.ContainsAny(n, "_-") && strings.Contains(lower, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

// CodeBlocks are the texts of an answer's fenced code blocks, as markdown
// reads fences: a line of three or more backticks opens one, a line of at
// least as many and nothing else closes it.
func CodeBlocks(answer string) []string {
	lines := strings.Split(answer, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		n := len(t) - len(strings.TrimLeft(t, "`"))
		if n < 3 {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if c := strings.TrimSpace(lines[j]); len(c) >= n && strings.Trim(c, "`") == "" {
				end = j
				break
			}
		}
		out = append(out, strings.Join(lines[i+1:end], "\n"))
		i = end
	}
	return out
}

// LooseJSON is the JSON in text: all of it, or from its first { to its
// last } (or [ to ]), repaired (RepairJSON, Unmarkdown) as a chat site's
// Copy button gives it; nil when none reads.
func LooseJSON(text string) json.RawMessage {
	text = strings.TrimSpace(text)
	var cands []string
	if text != "" && (text[0] == '{' || text[0] == '[') {
		cands = append(cands, text)
	}
	if i, j := strings.Index(text, "{"), strings.LastIndex(text, "}"); i >= 0 && j > i {
		cands = append(cands, text[i:j+1])
	}
	if i, j := strings.Index(text, "["), strings.LastIndex(text, "]"); i >= 0 && j > i {
		cands = append(cands, text[i:j+1])
	}
	for _, c := range cands {
		for _, try := range []string{c, RepairJSON(c), RepairJSON(Unmarkdown(c))} {
			if json.Valid([]byte(try)) {
				return json.RawMessage(try)
			}
		}
	}
	return nil
}

// Unmarkdown reads s as markdown source would show: a backslash before
// ASCII punctuation shows only the punctuation. ChatGPT writes its answer
// as markdown, and JSON written as text comes with its backslashes
// doubled for markdown (2026-10-28: \\"$f\\" for \"$f\", which ends the
// string early).
func Unmarkdown(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// RepairJSON undoes what an answer goes through on its way: San Remote
// reads it with the site's Copy button, which gives markdown, and JSON
// written as text comes out with markdown's escapes, a backslash before
// * _ : [ and such (2026-10-27, Gemini: "\*\*bold\*\*"), which JSON does
// not have. In the object's strings, a backslash before a character JSON
// does not escape is dropped, and a raw line break or tab, which a chat
// may write, is escaped.
func RepairJSON(s string) string {
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case !in:
			in = ch == '"'
			b.WriteByte(ch)
		case ch == '"':
			in = false
			b.WriteByte(ch)
		case ch == '\\':
			if i+1 < len(s) && strings.IndexByte(`"\/bfnrtu`, s[i+1]) >= 0 {
				b.WriteString(s[i : i+2])
				i++
			}
		case ch == '\n':
			b.WriteString(`\n`)
		case ch == '\r':
			b.WriteString(`\r`)
		case ch == '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// callItems are the calls in a JSON value: tool_calls' items, a list of
// calls, or one call alone. isCall says the value is meant as calls; why,
// what is wrong with it then.
func callItems(raw json.RawMessage) (items []json.RawMessage, isCall bool, why string) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		if len(list) == 0 || !slices.ContainsFunc(list, LooksLikeCall) {
			return nil, false, ""
		}
		return list, true, ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil, false, ""
	}
	if tc, ok := obj["tool_calls"]; ok {
		if json.Unmarshal(tc, &list) == nil {
			return list, true, ""
		}
		if LooksLikeCall(tc) {
			return []json.RawMessage{tc}, true, ""
		}
		return nil, true, "tool_calls is not a list of calls"
	}
	if LooksLikeCall(raw) {
		return []json.RawMessage{raw}, true, ""
	}
	return nil, false, ""
}

// LooksLikeCall says whether a JSON value is an object shaped as a call:
// a name with arguments, or a function with a name.
func LooksLikeCall(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	var name string
	if json.Unmarshal(obj["name"], &name) == nil && name != "" {
		_, args := obj["arguments"]
		_, params := obj["parameters"]
		return args || params
	}
	var fn struct {
		Name string `json:"name"`
	}
	return json.Unmarshal(obj["function"], &fn) == nil && fn.Name != ""
}

// ReadCall reads a call: its id when it has one, its name, and its
// arguments as a JSON object's text ({} for none); argsOK says they are an
// object (or a JSON string of one), else args is what was given.
func ReadCall(raw json.RawMessage) (id, name, args string, argsOK bool, err error) {
	var c struct {
		ID         string          `json:"id"`
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
		Parameters json.RawMessage `json:"parameters"`
		Function   *struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"function"`
	}
	if e := json.Unmarshal(raw, &c); e != nil {
		return "", "", "", false, errors.New("a call is not an object")
	}
	name, a := c.Name, c.Arguments
	if len(a) == 0 {
		a = c.Parameters
	}
	if c.Function != nil {
		name, a = c.Function.Name, c.Function.Arguments
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", "", false, errors.New("a call has no name")
	}
	args, argsOK = callArguments(a)
	return strings.TrimSpace(c.ID), name, args, argsOK, nil
}

// callArguments is a call's arguments as a JSON object's text, compact:
// an object, a JSON string of one, or none ({}). A string that is not one
// is given back as it is, with ok false.
func callArguments(raw json.RawMessage) (args string, ok bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s = strings.TrimSpace(s); s == "" {
			return "{}", true
		}
		raw = []byte(s)
		if !json.Valid(raw) {
			if r := RepairJSON(s); json.Valid([]byte(r)) {
				raw = []byte(r)
			}
		}
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		if s != "" {
			return s, false
		}
		return string(raw), false
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw), true
	}
	return b.String(), true
}

// readCalls checks an answer's calls against the request's tools: each
// names one of them, with an object as its arguments, and the one
// tool_choice names when it names one.
func (s *ToolSpec) readCalls(items []json.RawMessage) ([]ToolCall, string) {
	if len(items) == 0 {
		return nil, "tool_calls is empty"
	}
	var calls []ToolCall
	for _, it := range items {
		_, name, args, ok, err := ReadCall(it)
		if err != nil {
			return nil, err.Error()
		}
		def := s.Tool(name)
		switch {
		case def == "":
			return nil, fmt.Sprintf("there is no function %q (the functions are %s)", name, strings.Join(s.Names(), ", "))
		case !ok:
			return nil, fmt.Sprintf("the arguments of %s are not a JSON object", def)
		case s.Choice == "function" && def != s.Name:
			return nil, fmt.Sprintf("it asks for %s, but this turn must ask for %s", def, s.Name)
		}
		calls = append(calls, ToolCall{Type: "function", Function: ToolFunction{Name: def, Arguments: args}})
	}
	return calls, ""
}

// RandomID is 24 random hex digits, for a completion's id
// (chatcmpl-<id>) and a call's (CallID).
func RandomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// CallID is a new tool call's id: call_<random>.
func CallID() string { return "call_" + RandomID() }

// WithCallIDs gives each call without an id one (CallID).
func WithCallIDs(calls []ToolCall) []ToolCall {
	for i := range calls {
		if calls[i].ID == "" {
			calls[i].ID = CallID()
		}
	}
	return calls
}
