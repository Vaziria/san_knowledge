package san_ai_bridge

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// The tools of the tests: get_time and add.
const testTools = `"tools": [
	{"type": "function", "function": {"name": "get_time", "description": "The time now in a time zone.", "parameters": {"type": "object", "properties": {"tz": {"type": "string"}}, "required": ["tz"]}}},
	{"type": "function", "function": {"name": "add", "description": "Adds two numbers.", "parameters": {"type": "object", "properties": {"a": {"type": "number"}, "b": {"type": "number"}}}}}]`

func testSpec(t *testing.T, more string) *ToolSpec {
	t.Helper()
	var f ToolFields
	if err := json.Unmarshal([]byte("{"+testTools+more+"}"), &f); err != nil {
		t.Fatal(err)
	}
	s, err := f.Spec()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A request's tools, tool_choice and parallel_tool_calls, read; what is
// wrong with them says where.
func TestToolSpec(t *testing.T) {
	s := testSpec(t, "")
	if !reflect.DeepEqual(s.Names(), []string{"get_time", "add"}) || s.Choice != "auto" || !s.Parallel ||
		string(s.Tools[0].Parameters) != `{"properties":{"tz":{"type":"string"}},"required":["tz"],"type":"object"}` {
		t.Errorf("auto: %+v", s)
	}
	for more, want := range map[string]string{
		`, "tool_choice": "required", "parallel_tool_calls": false`:          "required false",
		`, "tool_choice": "NONE"`:                                            "none true",
		`, "tool_choice": {"type": "function", "function": {"name": "add"}}`: "function true add",
		`, "tool_choice": {"type": "function", "name": "Get_Time"}`:          "function true get_time",
		`, "tool_choice": {"type": "required"}, "parallel_tool_calls": true`: "required true",
		`, "tool_choice": null`:                                              "auto true",
	} {
		s := testSpec(t, more)
		got := s.Choice + " " + strconv.FormatBool(s.Parallel)
		if s.Name != "" {
			got += " " + s.Name
		}
		if got != want {
			t.Errorf("%s: %s, want %s", more, got, want)
		}
	}
	// The Responses API's flat shape.
	if s, err := (ToolFields{Tools: []json.RawMessage{json.RawMessage(`{"type": "function", "name": "f", "parameters": null}`)}}).Spec(); err != nil || s.Tools[0].Name != "f" || s.Tools[0].Parameters != nil {
		t.Errorf("flat: %+v, %v", s, err)
	}
	for body, wantErr := range map[string]string{
		`{"tools": [{"type": "web_search"}]}`:                                                  `tools[0]: type "web_search"`,
		`{"tools": [{"type": "function", "function": {}}]}`:                                    "tools[0].function.name is empty",
		`{"tools": [{"type": "function", "function": {"name": "a b"}}]}`:                       "give letters",
		`{"tools": [{"function": {"name": "a"}}, {"function": {"name": "a"}}]}`:                "two are named a",
		`{"tools": [{"function": {"name": "a"}}], "tool_choice": "always"}`:                    `tool_choice "always"`,
		`{"tools": [{"function": {"name": "a"}}], "tool_choice": {"type": "x"}}`:               "tool_choice: give",
		`{"tools": [{"function": {"name": "a"}}], "tool_choice": {"function": {"name": "b"}}}`: "names b, which is not in tools",
		`{"tools": ["x"]}`: "tools[0]: give an object",
	} {
		var f ToolFields
		if err := json.Unmarshal([]byte(body), &f); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Spec(); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: %v, want %q", body, err, wantErr)
		}
	}
	// No tools: nothing, a tool_choice alone too.
	if s, err := (ToolFields{ToolChoice: json.RawMessage(`"required"`)}).Spec(); s != nil || err != nil || s.On() || s.Names() != nil {
		t.Errorf("no tools: %v, %v", s, err)
	}
	// A request with bad tools is a bad request.
	if _, _, err := ParseRequest([]byte(`{"tools": [{"type": "x"}], "messages": [{"role": "user", "content": "hi"}]}`), false); err == nil || !strings.Contains(err.Error(), "only function tools") {
		t.Errorf("a request: %v", err)
	}
	if testSpec(t, "").Hash() == (&ToolSpec{Tools: testSpec(t, "").Tools[:1]}).Hash() || testSpec(t, "").Hash() != testSpec(t, `, "tool_choice": "required"`).Hash() {
		t.Error("hash: the list of tools tells them apart, tool_choice does not")
	}
	if v, _ := json.Marshal(testSpec(t, `, "tool_choice": {"type": "function", "function": {"name": "add"}}`).ChoiceValue()); string(v) != `{"function":{"name":"add"},"type":"function"}` {
		t.Errorf("ChoiceValue: %s", v)
	}
}

// A conversation with tool calls and their results: read from a request,
// and labelled for the chat.
func TestToolTurns(t *testing.T) {
	req, turns, err := ParseRequest([]byte(`{`+testTools+`, "messages": [
		{"role": "system", "content": "Be brief."},
		{"role": "user", "content": "What time is it in UTC, and 2+3?"},
		{"role": "assistant", "content": null, "tool_calls": [
			{"id": "call_1", "type": "function", "function": {"name": "get_time", "arguments": "{\"tz\": \"UTC\"}"}},
			{"id": "call_2", "type": "function", "function": {"name": "add", "arguments": {"a": 2, "b": 3}}}]},
		{"role": "tool", "tool_call_id": "call_1", "content": "12:00"},
		{"role": "function", "name": "add", "tool_call_id": "call_2", "content": [{"type": "text", "text": "5"}]}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if req.Spec == nil || len(req.Spec.Tools) != 2 {
		t.Errorf("spec: %+v", req.Spec)
	}
	want := []Message{
		{Role: "system", Content: "Be brief."},
		{Role: "user", Content: "What time is it in UTC, and 2+3?"},
		{Role: "assistant", ToolCalls: []ToolCall{
			{ID: "call_1", Type: "function", Function: ToolFunction{Name: "get_time", Arguments: `{"tz":"UTC"}`}},
			{ID: "call_2", Type: "function", Function: ToolFunction{Name: "add", Arguments: `{"a":2,"b":3}`}}}},
		{Role: "tool", Content: "12:00", ToolCallID: "call_1", Name: "get_time"},
		{Role: "tool", Content: "5", ToolCallID: "call_2", Name: "add"},
	}
	if !reflect.DeepEqual(turns, want) {
		t.Errorf("turns:\n%+v\nwant\n%+v", turns, want)
	}
	wantText := ResultsNote + "\n\n[System]\nBe brief.\n\n[User]\nWhat time is it in UTC, and 2+3?\n\n" +
		"[Assistant]\n[Tool call call_1 get_time({\"tz\":\"UTC\"})]\n[Tool call call_2 add({\"a\":2,\"b\":3})]\n\n" +
		"[Tool result call_1 get_time({\"tz\":\"UTC\"})]\n12:00\n\n[Tool result call_2 add({\"a\":2,\"b\":3})]\n5"
	if got := ConversationPrompt(turns); got != wantText {
		t.Errorf("method 1:\n%s\nwant\n%s", got, wantText)
	}
	if got := NewTurn(turns); got != "[Tool result call_1 get_time({\"tz\":\"UTC\"})]\n12:00\n\n[Tool result call_2 add({\"a\":2,\"b\":3})]\n5" {
		t.Errorf("method 2: %q", got)
	}
	// A lone message labelled, for a prompt with tools.
	if got := LabelledConversation(turns[1:2]); got != ConversationNote+"\n\n[User]\nWhat time is it in UTC, and 2+3?" {
		t.Errorf("labelled: %q", got)
	}
	// An arguments string that is not JSON is kept as it came.
	_, turns, err = ParseRequest([]byte(`{"messages": [{"role": "user", "content": "x"}, {"role": "assistant", "tool_calls": [{"id": "c", "function": {"name": "f", "arguments": "{oops"}}]}]}`), false)
	if err != nil || turns[1].ToolCalls[0].Function.Arguments != "{oops" {
		t.Errorf("broken arguments: %+v, %v", turns, err)
	}
	if _, _, err := ParseRequest([]byte(`{"messages": [{"role": "user", "content": "x"}, {"role": "assistant", "tool_calls": [{"id": "c"}]}]}`), false); err == nil || !strings.Contains(err.Error(), "messages[1].tool_calls[0]: a call has no name") {
		t.Errorf("no name: %v", err)
	}
}

// The protocol's texts, as the chat reads them.
func TestToolsProtocol(t *testing.T) {
	s := testSpec(t, "")
	want := "FUNCTIONS\n\n" +
		"I have the functions listed below on my computer, and I run them for you. When you need one (for information it gives, or for something it does), ask me to run it by replying with only this JSON object in a ```json code block, with nothing before or after it:\n\n" +
		"```json\n{\"tool_calls\": [{\"name\": \"<function name>\", \"arguments\": {<the arguments, as the function's schema asks>}}]}\n```\n\n" +
		"I will run them and reply with their results, each under [Tool result <id> <name>(<arguments>)]; then go on: ask for more, or answer. To ask for several at once, put one item per call in tool_calls. " +
		"When none is needed, answer normally, in plain text, without that JSON. Ask only for the functions listed below, with arguments that match their schema, and do not guess what they would return or work it out yourself: ask me to run them.\n\n" +
		"The functions:\n\n" +
		"- get_time: The time now in a time zone.\n  Arguments (JSON schema): {\"properties\":{\"tz\":{\"type\":\"string\"}},\"required\":[\"tz\"],\"type\":\"object\"}\n" +
		"- add: Adds two numbers.\n  Arguments (JSON schema): {\"properties\":{\"a\":{\"type\":\"number\"},\"b\":{\"type\":\"number\"}},\"type\":\"object\"}"
	if got := s.Protocol(); got != want {
		t.Errorf("protocol:\n%s\nwant\n%s", got, want)
	}
	if got := testSpec(t, `, "parallel_tool_calls": false`).Protocol(); !strings.Contains(got, "Ask for one at a time: exactly one item in tool_calls.") {
		t.Errorf("one at a time: %s", got)
	}
	for more, want := range map[string]string{
		"":                            "Reminder: you can ask me to run the functions (get_time, add) by replying with only the JSON object {\"tool_calls\": [{\"name\": ..., \"arguments\": {...}}]} in a ```json code block. Ask whenever one of them can do what is asked, rather than answering from your own knowledge; when none is needed, answer normally in plain text.",
		`, "tool_choice": "required"`: "Reminder: you must ask me to run at least one of the functions (get_time, add) now: reply with only the JSON object {\"tool_calls\": [{\"name\": ..., \"arguments\": {...}}]} in a ```json code block.",
		`, "tool_choice": {"type": "function", "function": {"name": "add"}}`: "Reminder: you must ask me to run the function add now: reply with only the JSON object {\"tool_calls\": [{\"name\": \"add\", \"arguments\": {...}}]} in a ```json code block.",
	} {
		if got := testSpec(t, more).Reminder(false); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", more, got, want)
		}
	}
	if got := s.Reminder(true); got != "Reminder: the results of the functions you asked for are above, under [Tool result ...]: answer with them now, in plain text. Ask me to run a function again (only the JSON object {\"tool_calls\": [{\"name\": ..., \"arguments\": {...}}]} in a ```json code block) only for a result you do not have yet." {
		t.Errorf("after results: %s", got)
	}
	if got := s.Correction("there is no function \"now\"", true, false); !strings.HasPrefix(got, "Your last answer was not a valid function call: there is no function \"now\". You can ask me to run the functions (get_time, add) by replying") {
		t.Errorf("correction: %s", got)
	}
	if got := s.Correction("x", false, false); !strings.HasPrefix(got, "Note: an earlier answer to this was not a valid function call: x. You can ask me to run the functions (get_time, add)") {
		t.Errorf("correction, a new chat: %s", got)
	}
}

// An answer under the protocol, read tolerantly: the calls, none for plain
// text, or why it is not a valid call.
func TestParseToolAnswer(t *testing.T) {
	auto := testSpec(t, "")
	required := testSpec(t, `, "tool_choice": "required"`)
	named := testSpec(t, `, "tool_choice": {"type": "function", "function": {"name": "add"}}`)
	denied := "it says it cannot use the functions, but it can: by replying with the JSON object"
	call := func(name, args string) ToolCall {
		return ToolCall{Type: "function", Function: ToolFunction{Name: name, Arguments: args}}
	}
	for _, c := range []struct {
		name, answer string
		spec         *ToolSpec
		calls        []ToolCall
		bad          string
	}{
		{"fenced", "```json\n{\"tool_calls\": [{\"name\": \"get_time\", \"arguments\": {\"tz\": \"UTC\"}}]}\n```", auto, []ToolCall{call("get_time", `{"tz":"UTC"}`)}, ""},
		{"prose around", "Sure, let me check.\n\n```json\n{\"tool_calls\": [{\"name\": \"add\", \"arguments\": {\"a\": 2, \"b\": 3}}]}\n```\nI'll wait.", auto, []ToolCall{call("add", `{"a":2,"b":3}`)}, ""},
		{"no fence", "Calling: {\"tool_calls\": [{\"name\": \"add\", \"arguments\": {\"a\": 1, \"b\": 1}}]} now", auto, []ToolCall{call("add", `{"a":1,"b":1}`)}, ""},
		{"one call alone", "{\"name\": \"get_time\", \"arguments\": {\"tz\": \"WIB\"}}", auto, []ToolCall{call("get_time", `{"tz":"WIB"}`)}, ""},
		{"OpenAI's shape", `{"tool_calls": [{"id": "x", "type": "function", "function": {"name": "get_time", "arguments": "{\"tz\": \"UTC\"}"}}]}`, auto, []ToolCall{call("get_time", `{"tz":"UTC"}`)}, ""},
		{"arguments as a string", `{"tool_calls": [{"name": "add", "arguments": "{\"a\": 4, \"b\": 5}"}]}`, auto, []ToolCall{call("add", `{"a":4,"b":5}`)}, ""},
		{"a list", `[{"name": "add", "arguments": {"a": 1}}, {"name": "get_time", "arguments": {"tz": "UTC"}}]`, auto, []ToolCall{call("add", `{"a":1}`), call("get_time", `{"tz":"UTC"}`)}, ""},
		{"two blocks", "```json\n{\"name\": \"add\", \"arguments\": {}}\n```\nand\n```\n{\"tool_calls\": [{\"name\": \"get_time\"}]}\n```", auto, []ToolCall{call("add", `{}`), call("get_time", `{}`)}, ""},
		{"a name in another case", `{"tool_calls": [{"name": "GET_TIME", "arguments": {"tz": "UTC"}}]}`, auto, []ToolCall{call("get_time", `{"tz":"UTC"}`)}, ""},
		{"markdown escapes", "{\"tool\\_calls\": [{\"name\": \"get\\_time\", \"arguments\": {\"tz\": \"UTC\"}}]}", auto, []ToolCall{call("get_time", `{"tz":"UTC"}`)}, ""},
		{"plain", "It is noon.", auto, nil, ""},
		{"plain, a function not usable for this", "The add function cannot take text, so here it is by hand: ab.", auto, nil, ""},
		{"denies, not connected", "I can calculate both, but the `get_time` and `add` tools described aren't connected to this chat.\n\n- 6912", auto, nil, denied},
		{"denies, couldn't invoke", "- 6912\n\nI couldn't invoke the external `get_time` and `add` tools through the provided JSON interface.", auto, nil, denied},
		{"denies, directly", "Note: I can use the clock widget, but your program's custom `get_time` and `add` tools aren't directly connected to this chat.", auto, nil, denied},
		{"plain with JSON that is no call", "Here:\n```json\n{\"a\": 1}\n```", auto, nil, ""},
		{"unknown tool", `{"tool_calls": [{"name": "now", "arguments": {}}]}`, auto, nil, `there is no function "now" (the functions are get_time, add)`},
		{"arguments not an object", `{"tool_calls": [{"name": "add", "arguments": "a=1"}]}`, auto, nil, "the arguments of add are not a JSON object"},
		{"tool_calls not a list", `{"tool_calls": "add"}`, auto, nil, "tool_calls is not a list of calls"},
		{"empty", `{"tool_calls": []}`, auto, nil, "tool_calls is empty"},
		{"malformed", "```json\n{\"tool_calls\": [{\"name\": \"add\", \"arguments\": {\"a\": 1,}]\n```", auto, nil, "it mentions tool_calls, but holds no JSON object that reads as a call"},
		{"required, plain", "It is noon.", required, nil, "it is plain text, but this turn must ask for a function"},
		{"named, plain", "5", named, nil, "it is plain text, but this turn must ask for add"},
		{"named, another", `{"tool_calls": [{"name": "get_time", "arguments": {"tz": "UTC"}}]}`, named, nil, "it asks for get_time, but this turn must ask for add"},
		{"named", `{"tool_calls": [{"name": "add", "arguments": {"a": 2, "b": 2}}]}`, named, []ToolCall{call("add", `{"a":2,"b":2}`)}, ""},
	} {
		calls, bad := ParseToolAnswer(c.answer, c.spec)
		if !reflect.DeepEqual(calls, c.calls) || bad != c.bad {
			t.Errorf("%s: %+v %q, want %+v %q", c.name, calls, bad, c.calls, c.bad)
		}
	}
	// Ids: made up for calls without one, kept for those with one.
	calls := WithCallIDs([]ToolCall{call("add", "{}"), {ID: "call_9", Type: "function", Function: ToolFunction{Name: "f", Arguments: "{}"}}})
	if !strings.HasPrefix(calls[0].ID, "call_") || len(calls[0].ID) != 29 || calls[1].ID != "call_9" {
		t.Errorf("ids: %+v", calls)
	}
}

// A message that asks for the tools, by name or in so many words; a
// conversation whose last message is not the user's never does.
func TestToolsAsked(t *testing.T) {
	spec := testSpec(t, "")
	for text, want := range map[string]bool{
		"What time is it now in UTC, and what is 1234 + 5678? Use the tools for both.": true,
		"Call the get_time tool for Jakarta.":                                          true,
		"what does get_time say?":                                                      true,
		"Answer with your tools, please":                                               true,
		"What is 2 + 3? add them up":                                                   false,
		"What time is it in UTC?":                                                      false,
		"Which tools do carpenters use?":                                               false,
	} {
		if got := ToolsAsked([]Message{{Role: "user", Content: text}}, "", spec); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
		if got := ToolsAsked(nil, text, spec); got != want {
			t.Errorf("Prompt %q: %v, want %v", text, got, want)
		}
	}
	if ToolsAsked([]Message{{Role: "user", Content: "Use the tools."}, {Role: "tool", Content: "5"}}, "", spec) {
		t.Error("after a tool's result")
	}
}

// The prompt with tools: the protocol, the whole conversation labelled and
// the reminder into a new chat; a reminder alone into a chat that has seen
// these tools; the protocol again for other tools; plain text asked with
// tool_choice none; nothing changes without tools.
func TestPromptWithTools(t *testing.T) {
	spec := testSpec(t, "")
	turns := []Message{{Role: "user", Content: "What time is it in UTC?"}}
	log := &recorder{}
	want := spec.Protocol() + "\n\n---\n\n" + ConversationNote + "\n\n[User]\nWhat time is it in UTC?\n\n---\n\n" + spec.Reminder(false)
	if got := PromptWithTools(spec, turns, "What time is it in UTC?", "", "", log); got != want {
		t.Errorf("a new chat:\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(log.text(), "Tools: get_time, add (tool_choice auto): the protocol goes with the prompt") {
		t.Errorf("log: %s", log.text())
	}
	if got := PromptWithTools(spec, turns, "q", "https://chatgpt.com/c/1", spec.Hash(), log); got != "q\n\n"+spec.Reminder(false) {
		t.Errorf("seen: %q", got)
	}
	if got := PromptWithTools(spec, turns, "q", "https://chatgpt.com/c/1", "other", log); !strings.HasPrefix(got, "FUNCTIONS\n\n") || !strings.Contains(got, "\n\n---\n\nq\n\n---\n\n") {
		t.Errorf("other tools seen: %q", got)
	}
	none := testSpec(t, `, "tool_choice": "none"`)
	if got := PromptWithTools(none, turns, "q", "https://chatgpt.com/c/1", spec.Hash(), log); got != "q\n\n"+ToolsOff {
		t.Errorf("none, seen: %q", got)
	}
	if got := PromptWithTools(none, turns, "q", "", "", log); got != "q" {
		t.Errorf("none, new: %q", got)
	}
	if got := PromptWithTools(nil, turns, "q", "", "", log); got != "q" {
		t.Errorf("no tools: %q", got)
	}
}

// An answer under the protocol: the calls read; a broken one corrected
// once, in the chat or, from a Temporary chat, in a new one with what was
// asked; still broken, plain text with auto, an error with required.
func TestReadToolAnswer(t *testing.T) {
	spec := testSpec(t, "")
	turns := []Message{{Role: "user", Content: "What time is it in UTC?"}}
	callJSON := "```json\n{\"tool_calls\": [{\"name\": \"get_time\", \"arguments\": {\"tz\": \"UTC\"}}]}\n```"
	type ask struct{ prompt, chat string }
	var asks []ask
	answers := []string{}
	again := func(prompt, chat string) (string, string, error) {
		asks = append(asks, ask{prompt, chat})
		a := "plain"
		if len(answers) > 0 {
			a, answers = answers[0], answers[1:]
		}
		return a, chat, nil
	}
	log := &recorder{}
	answer, calls, err := ReadToolAnswer(spec, turns, "", "ASKED", callJSON, "", again, log)
	if err != nil || answer != callJSON || len(calls) != 1 || calls[0].Function.Name != "get_time" || len(asks) != 0 {
		t.Errorf("a call: %q %+v %v %+v", answer, calls, err, asks)
	}
	answers = []string{callJSON}
	_, calls, err = ReadToolAnswer(spec, turns, "", "ASKED", `{"tool_calls": [{"name": "now", "arguments": {}}]}`, "", again, log)
	if err != nil || len(calls) != 1 || len(asks) != 1 || asks[0].chat != "" ||
		asks[0].prompt != "ASKED\n\n"+spec.Correction(`there is no function "now" (the functions are get_time, add)`, false, false) {
		t.Errorf("corrected in a new chat: %+v %v %+v", calls, err, asks)
	}
	asks, answers = nil, []string{callJSON}
	if _, calls, err = ReadToolAnswer(spec, turns, "", "ASKED", `{"tool_calls": "x"}`, "https://chatgpt.com/c/1", again, log); err != nil || len(calls) != 1 ||
		asks[0].chat != "https://chatgpt.com/c/1" || asks[0].prompt != spec.Correction("tool_calls is not a list of calls", true, false) {
		t.Errorf("corrected in the chat: %+v %v %+v", calls, err, asks)
	}
	asks, answers = nil, []string{`{"tool_calls": "y"}`}
	if answer, calls, err = ReadToolAnswer(spec, turns, "", "ASKED", `{"tool_calls": "x"}`, "", again, log); err != nil || calls != nil || answer != `{"tool_calls": "y"}` ||
		!strings.Contains(log.text(), "still not a valid tool call (tool_calls is not a list of calls): it goes as a plain answer") {
		t.Errorf("still broken, auto: %q %+v %v", answer, calls, err)
	}
	answers = []string{"Still noon."}
	if _, _, err = ReadToolAnswer(testSpec(t, `, "tool_choice": "required"`), turns, "", "ASKED", "It is noon.", "", again, log); err == nil ||
		!strings.Contains(err.Error(), "did not call a tool as tool_choice required asks, after a correction (it is plain text, but this turn must ask for a function): its answer: Still noon.") {
		t.Errorf("still plain, required: %v", err)
	}
	// parallel_tool_calls false: the first call only.
	two := `[{"name": "add", "arguments": {"a": 1, "b": 2}}, {"name": "get_time", "arguments": {"tz": "UTC"}}]`
	if _, calls, err = ReadToolAnswer(testSpec(t, `, "parallel_tool_calls": false`), turns, "", "ASKED", two, "", again, log); err != nil || len(calls) != 1 || calls[0].Function.Name != "add" {
		t.Errorf("one at a time: %+v %v", calls, err)
	}
	// An error of the second ask comes back as it is.
	boom := errors.New("boom")
	if _, _, err = ReadToolAnswer(spec, turns, "", "ASKED", `{"tool_calls": "x"}`, "", func(string, string) (string, string, error) { return "", "", boom }, log); !errors.Is(err, boom) {
		t.Errorf("again fails: %v", err)
	}
}

// JSON a chat wrote as text: markdown's escapes undone, raw line breaks in
// strings escaped.
func TestLooseJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"a": 1}`:                            `{"a": 1}`,
		"Here: {\"a\": \"x\ny\"} done":        `{"a": "x\ny"}`,
		`{"text": "\*\*bold\*\*"}`:            `{"text": "**bold**"}`,
		"```\n[1, 2]\n```":                    "[1, 2]",
		`{\"name\": \"get\_time\"}`:           `{"name": "get_time"}`,
		`no json at all`:                      "",
		`{"broken": }`:                        "",
		`{"q": "say \\"hi\\"", "n": 1}`:       `{"q": "say \"hi\"", "n": 1}`,
		"{\"tab\": \"a\tb\", \"cr\": \"\r\"}": `{"tab": "a\tb", "cr": "\r"}`,
	} {
		if got := string(LooseJSON(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if b := CodeBlocks("a\n````json\n{}\n```\nnot the end\n````\nb\n```\nx"); len(b) != 2 || b[0] != "{}\n```\nnot the end" || b[1] != "x" {
		t.Errorf("code blocks: %q", b)
	}
}
