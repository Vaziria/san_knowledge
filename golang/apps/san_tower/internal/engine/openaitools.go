package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"google.golang.org/protobuf/types/known/structpb"

	bridge "github.com/wargasipil/san_ai_bridge"
)

// Tool calls through the browser chats (the user, 2026-11-03: "Can we add
// tool call and image ?", then "Yea I follow your recommendation, go
// ahead"). The web chats have no function calling an outside program can
// use, so san_ai_bridge emulates it with a prompt protocol
// (bridge.PromptWithTools, bridge.ReadToolAnswer). The OpenAI API trigger
// gives the request's tools as Tools, an Ask step whose Tools is linked
// tells the chat those tools and gives the calls it read as Tool Calls, and
// OpenAI Reply answers them as OpenAI's tool_calls; the client runs the
// tools and sends their results, which go to the chat as text. Here: those
// sockets' values, and which kept chats have been told which tools.

// The JSON a chat writes as text, read the way san_ai_bridge reads tool
// calls: Parse JSON, Remote Shell and the knowledge AI use them too.
var (
	codeBlocks = bridge.CodeBlocks
	looseJSON  = bridge.LooseJSON
	repairJSON = bridge.RepairJSON
	unmarkdown = bridge.Unmarkdown
)

// toolsValue is the trigger's Tools output: {tools, tool_choice,
// parallel_tool_calls}, in OpenAI's shape, which toolSpecOf reads back;
// null without tools.
func toolsValue(s *bridge.ToolSpec) *structpb.Value {
	if s == nil {
		return structpb.NewNullValue()
	}
	tools := make([]any, len(s.Tools))
	for i, t := range s.Tools {
		fn := map[string]any{"name": t.Name}
		if t.Description != "" {
			fn["description"] = t.Description
		}
		if t.Parameters != nil {
			var p any
			if json.Unmarshal(t.Parameters, &p) == nil {
				fn["parameters"] = p
			}
		}
		tools[i] = map[string]any{"type": "function", "function": fn}
	}
	v, err := structpb.NewValue(map[string]any{"tools": tools, "tool_choice": s.ChoiceValue(), "parallel_tool_calls": s.Parallel})
	if err != nil {
		return structpb.NewNullValue()
	}
	return v
}

// toolSpecOf reads a Tools input: an OpenAI API's Tools, its Request (the
// same fields), or a list of tools; nil for null or none.
func toolSpecOf(v *structpb.Value) (*bridge.ToolSpec, error) {
	if v == nil {
		return nil, nil
	}
	if _, null := v.GetKind().(*structpb.Value_NullValue); null {
		return nil, nil
	}
	b, err := json.Marshal(v.AsInterface())
	if err != nil {
		return nil, err
	}
	var f bridge.ToolFields
	if json.Unmarshal(b, &f.Tools) != nil {
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, errors.New("Tools: give an OpenAI API's Tools ({tools, tool_choice, parallel_tool_calls})")
		}
	}
	s, err := f.Spec()
	if err != nil {
		return nil, fmt.Errorf("Tools: %w", err)
	}
	return s, nil
}

// toolsSeen are the kept chats that have been told a list of tools, by
// link, with the list's hash: the next prompt into one of them gets a
// reminder only. It is in memory: after a tower restart a kept chat is told
// the tools once more, which does no harm.
var toolsSeen = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

func toolsSeenIn(chat string) string {
	toolsSeen.Lock()
	defer toolsSeen.Unlock()
	return toolsSeen.m[chat]
}

func setToolsSeen(chat, hash string) {
	if chat == "" {
		return
	}
	toolsSeen.Lock()
	defer toolsSeen.Unlock()
	if len(toolsSeen.m) >= 10000 { // a bound, for a tower that never stops
		clear(toolsSeen.m)
	}
	toolsSeen.m[chat] = hash
}

// callsValue is an Ask's Tool Calls output: [{name, arguments}], the
// arguments as an object; an empty list for a plain answer.
func callsValue(calls []bridge.ToolCall) *structpb.Value {
	list := &structpb.ListValue{Values: []*structpb.Value{}}
	for _, tc := range calls {
		var args any = map[string]any{}
		if json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil {
			args = tc.Function.Arguments
		}
		v, err := structpb.NewValue(map[string]any{"name": tc.Function.Name, "arguments": args})
		if err != nil {
			continue
		}
		list.Values = append(list.Values, v)
	}
	return structpb.NewListValue(list)
}

// toolCallsOf reads OpenAI Reply's Tool Calls: an Ask's Tool Calls, a list
// of OpenAI's tool calls, or {"tool_calls": [...]}; none for null or an
// empty list. A call without an id gets one, call_<random>.
func toolCallsOf(v *structpb.Value) ([]bridge.ToolCall, error) {
	if v == nil {
		return nil, nil
	}
	if _, null := v.GetKind().(*structpb.Value_NullValue); null {
		return nil, nil
	}
	b, err := json.Marshal(v.AsInterface())
	if err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if json.Unmarshal(b, &items) != nil {
		var obj struct {
			ToolCalls []json.RawMessage `json:"tool_calls"`
		}
		switch {
		case json.Unmarshal(b, &obj) == nil && obj.ToolCalls != nil:
			items = obj.ToolCalls
		case bridge.LooksLikeCall(b):
			items = []json.RawMessage{b}
		default:
			return nil, errors.New("Tool Calls: give a list of calls, such as an Ask's Tool Calls")
		}
	}
	calls := make([]bridge.ToolCall, 0, len(items))
	for i, it := range items {
		id, name, args, ok, err := bridge.ReadCall(it)
		if err != nil {
			return nil, fmt.Errorf("Tool Calls[%d]: %w", i, err)
		}
		if !ok {
			return nil, fmt.Errorf("Tool Calls[%d]: the arguments of %s are not a JSON object", i, name)
		}
		if id == "" {
			id = bridge.CallID()
		}
		calls = append(calls, bridge.ToolCall{ID: id, Type: "function", Function: bridge.ToolFunction{Name: name, Arguments: args}})
	}
	return calls, nil
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
