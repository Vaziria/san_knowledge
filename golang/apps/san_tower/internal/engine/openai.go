package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	bridge "github.com/wargasipil/san_ai_bridge"
	v1 "github.com/wargasipil/san_tower/gen/san/tower/v1"
	"github.com/wargasipil/san_tower/internal/store"
)

// OpenAI API (the user, 2026-11-03: "Can I have open ai compatible node,
// that can configure port and listen host, and can connected to any ai chat
// browser node in tower ?"). An OpenAI API step of a workflow switched on is
// an HTTP server that speaks OpenAI's chat API: GET /v1/models and POST
// /v1/chat/completions, streamed or not, with tools and images. Each
// request starts a run from the step, and the run's OpenAI Reply answers
// it. Linked to the Messages of a browser ask (ChatGPT, Gemini, Grok,
// Claude on claude.ai; browserchat.go), any OpenAI client talks with those
// sites through the tower. How a request's conversation reaches the chat
// (the user: "we have session right ? If no session, method 1 seem pretty",
// "But if it is have session connected node, is methon 2"):
//   - method 1, with no Browser Chat Session's kept chat: the whole
//     conversation as one prompt, in a new chat each request, as stateless as
//     the real API;
//   - method 2, into a session's kept chat, which remembers the turns before:
//     only the newest message.
//
// The protocol itself (the server and its answers, the messages, the
// emulated tool calls, the images) is the package san_ai_bridge, which the
// standalone bridge serves too (the user, 2026-12-02: "yes" to 1a 2a 3a:
// one copy of the code). The engine keeps the trigger and the runs: an
// openAIServer is the bridge's Backend, starting a run per request and
// waiting for its OpenAI Reply, one request at a time per step.

const (
	OpenAIAPI   = "openai-api"
	OpenAIReply = "openai-reply"
)

// An OpenAI API step's defaults. Port 7480 is clear of San's tools: 7476
// san_remote serve, 7477 the tower, 7478 san_remote_apps api.
const (
	openAIHost    = "127.0.0.1"
	openAIPort    = "7480"
	openAIModel   = "browser-chat"
	openAITimeout = 10 * time.Minute
)

var openAIKinds = []*kind{
	{
		StepKind: &v1.StepKind{
			Kind: OpenAIAPI, Title: "OpenAI API", Category: "AI", Group: "OpenAI API",
			Description: "Serves an OpenAI-compatible chat API at http://Host:Port/v1 while the workflow is switched on (GET /v1/models, POST /v1/chat/completions, streamed or not, with tools): each request starts a run, and the run's OpenAI Reply answers it. Messages is the conversation (images in it saved as files for the run), for a ChatGPT, Gemini, Grok or Claude (Browser) Ask's Messages; Tools the request's tools, tool_choice and parallel_tool_calls (null without tools), for the Ask's Tools; Prompt all of it as one labelled text; Last Message the newest user message; Model the model asked for; Request the request's JSON. With API Key set, a request needs Authorization: Bearer *** Requests run one at a time, each answered within Timeout (10m).",
			Outputs:     []*v1.Socket{sock("Event", Event), sock("Messages", Object), sock("Tools", Object), sock("Prompt", Text), sock("Last Message", Text), sock("Model", Text), sock("Request", Object)},
			Settings: []*v1.Setting{
				{Name: "Host", Placeholder: "127.0.0.1: this computer only"},
				{Name: "Port", Placeholder: "7480"},
				{Name: "Models", Placeholder: "browser-chat: the models /v1/models lists, commas between"},
				{Name: "API Key", Placeholder: "empty: no key needed"},
				{Name: "Timeout", Placeholder: "10m: how long a request may wait for its answer"},
			},
		},
		trigger: openAIFired,
	},
	{
		StepKind: &v1.StepKind{
			Kind: OpenAIReply, Title: "OpenAI Reply", Category: "AI", Group: "OpenAI API",
			Description: "Answers the OpenAI API request this run is for with Answer, such as a ChatGPT Ask's Answer: the client gets it as the assistant's message. Tool Calls, linked to the Ask's Tool Calls, answers with those calls instead when there are some (tool_calls, finish_reason tool_calls); the client runs the tools and sends their results in its next request. A run that ends without an OpenAI Reply, or fails, answers the client with an error; a second one in a run is ignored.",
			Outputs:     []*v1.Socket{sock("Done", Event)},
			Inputs:      []*v1.Socket{sock("Event", Event), {Name: "Answer", Type: Text, Field: true}, sock("Tool Calls", Object)},
		},
		run: openAIReplyStep,
	},
}

// openAIRun is an OpenAI API run's data: the request's id, the model asked
// for, the conversation, its tools as the request gave them, and the
// request's body as it came.
type openAIRun struct {
	ID       string           `json:"id"`
	Model    string           `json:"model"`
	Messages []bridge.Message `json:"messages"`
	bridge.ToolFields
	Request json.RawMessage `json:"request,omitempty"`
}

// turnsValue is a conversation as the Messages output gives it: a list of
// {role, content}, with tool_calls, tool_call_id, name and images where a
// message has them, in OpenAI's shape, which turnsOf reads back.
func turnsValue(turns []bridge.Message) *structpb.Value {
	b, err := json.Marshal(turns)
	if err != nil {
		return structpb.NewNullValue()
	}
	return payload(b)
}

// turnsOf reads a Messages input: a list of messages, as an OpenAI API's
// Messages, or an object with messages, as its Request.
func turnsOf(v *structpb.Value) ([]bridge.Message, error) {
	b, err := json.Marshal(v.AsInterface())
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		var req bridge.ChatRequest
		if json.Unmarshal(b, &req) != nil || req.Messages == nil {
			return nil, errors.New("Messages: give a list of messages, such as an OpenAI API's Messages")
		}
		raw = req.Messages
	}
	turns, err := bridge.ParseMessages(raw, true)
	if errors.Is(err, bridge.ErrNoMessages) {
		return nil, errors.New("Messages: there are none: link an OpenAI API's Messages")
	}
	if err != nil {
		return nil, fmt.Errorf("Messages: %w", err)
	}
	return turns, nil
}

// openAIFired starts a run of an OpenAI API step: Messages is the
// conversation, Tools the request's tools (null without), Prompt all of the
// conversation as one text (method 1's), Last Message the newest user
// message, Model and Request the request's.
func openAIFired(st *v1.Step, data []byte) (map[string]proto.Message, []string, error) {
	d, err := openAIRunOf(st, data)
	if err != nil {
		return nil, nil, err
	}
	tools, err := d.ToolFields.Spec()
	if err != nil {
		return nil, nil, err
	}
	return map[string]proto.Message{
		"Messages": turnsValue(d.Messages), "Tools": toolsValue(tools), "Prompt": stringValue(bridge.ConversationPrompt(d.Messages)),
		"Last Message": stringValue(bridge.LastUserText(d.Messages)), "Model": stringValue(d.Model), "Request": payload(d.Request),
	}, []string{"Event"}, nil
}

// openAIRunOf reads an OpenAI API run's data: the engine's (openAIRun), a
// chat request's JSON typed in Run, or plain text, a user message.
func openAIRunOf(st *v1.Step, data []byte) (openAIRun, error) {
	var d openAIRun
	data = bytes.TrimSpace(data)
	switch {
	case len(data) > 0 && data[0] == '{':
		req, turns, err := bridge.ParseRequest(data, true)
		if err != nil {
			return d, err
		}
		var more struct {
			ID      string          `json:"id"`
			Request json.RawMessage `json:"request"`
		}
		_ = json.Unmarshal(data, &more)
		d = openAIRun{ID: more.ID, Model: req.Model, Messages: turns, ToolFields: req.ToolFields, Request: more.Request}
		if len(d.Request) == 0 {
			d.Request = data
		}
	case len(data) > 0:
		d = openAIRun{Messages: []bridge.Message{{Role: "user", Content: string(data)}}, Request: data}
	default:
		return d, errors.New("no request: run it by hand with a message, as text or as a chat request's JSON (messages)")
	}
	if d.Model == "" {
		d.Model = firstModel(st)
	}
	return d, nil
}

func firstModel(st *v1.Step) string {
	if m := list(st.GetValues()["Models"]); len(m) > 0 {
		return m[0]
	}
	return openAIModel
}

// errNotOpenAIRun is an OpenAI Reply in a run no request started.
var errNotOpenAIRun = errors.New("this run was not started by a request to an OpenAI API step's server, so there is no request to answer")

func openAIReplyStep(c *call) error {
	answer := c.text("Answer")
	calls, err := toolCallsOf(c.object("Tool Calls"))
	if err != nil {
		return err
	}
	if strings.TrimSpace(answer) == "" && len(calls) == 0 {
		return fmt.Errorf("Answer %w: link the answer, such as a ChatGPT Ask's Answer", errEmpty)
	}
	if c.env.OpenAIReply == nil {
		return errNotOpenAIRun
	}
	note, err := c.env.OpenAIReply(bridge.Answer{Text: answer, ToolCalls: calls})
	if err != nil {
		return err
	}
	switch {
	case note != "":
		c.log(v1.LogLevel_LOG_LEVEL_WARNING, note)
	case len(calls) > 0:
		names := make([]string, len(calls))
		for i, tc := range calls {
			names[i] = tc.Function.Name + " " + tc.ID
		}
		c.logf(v1.LogLevel_LOG_LEVEL_INFO, "answered the request with %s: %s", plural(len(calls), "tool call", "tool calls"), strings.Join(names, ", "))
	default:
		c.logf(v1.LogLevel_LOG_LEVEL_INFO, "answered the request (%d characters)", utf8.RuneCountInString(answer))
	}
	c.fire(Done)
	return nil
}

// openAIWait is a request waiting for its run's OpenAI Reply.
type openAIWait struct{ answer chan bridge.Answer } // holds one

// openAIReplier is a run's Env.OpenAIReply: it answers the request whose
// run data is, once; a second answer in the run, or one for a request no
// longer waiting, is a note to log, not sent.
func (e *Engine) openAIReplier(data []byte) func(bridge.Answer) (string, error) {
	var mu sync.Mutex
	replied := false
	return func(answer bridge.Answer) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if replied {
			return "the request is answered already, by this run's first OpenAI Reply: this answer is not sent", nil
		}
		var d openAIRun
		if json.Unmarshal(data, &d) != nil || d.ID == "" {
			return "", errNotOpenAIRun
		}
		replied = true
		e.oaMu.Lock()
		w := e.oaWaiting[d.ID]
		e.oaMu.Unlock()
		if w == nil {
			return "the request is not waiting any more (its client went away, or its Timeout passed): the answer is not sent", nil
		}
		w.answer <- answer
		return "", nil
	}
}

// openAIConfig is an OpenAI API step's settings, read.
type openAIConfig struct {
	host, port string // where it listens; port 0 takes any free one
	models     []string
	key        string
	timeout    time.Duration
}

func (c openAIConfig) addr() string { return net.JoinHostPort(c.host, c.port) }

// bridge is the settings as the step's server takes them, with the tower's
// own words in its answers (where the key is set, the models' owner); any
// model a request names is taken.
func (c openAIConfig) bridge() bridge.Config {
	return bridge.Config{Models: c.models, Key: c.key, KeyHint: "give this OpenAI API step's API Key", Timeout: c.timeout, OwnedBy: "san-tower"}
}

// readOpenAIConfig reads an OpenAI API step's settings, with their
// defaults.
func readOpenAIConfig(st *v1.Step) (openAIConfig, error) {
	v := st.GetValues()
	c := openAIConfig{
		host: strings.TrimSpace(v["Host"]), key: strings.TrimSpace(v["API Key"]),
		models: list(v["Models"]), timeout: openAITimeout,
	}
	c.host = strings.TrimSuffix(strings.TrimPrefix(cmp.Or(c.host, openAIHost), "["), "]")
	if strings.ContainsAny(c.host, "/ \t") {
		return c, fmt.Errorf("Host %q: give an address such as 127.0.0.1, without http:// or a path", c.host)
	}
	if _, _, err := net.SplitHostPort(c.host); err == nil {
		return c, fmt.Errorf("Host %q: give the port in Port", c.host)
	}
	port := cmp.Or(strings.TrimSpace(v["Port"]), openAIPort)
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return c, fmt.Errorf("Port %q: give a number from 1 to 65535", port)
	}
	c.port = strconv.Itoa(n)
	if len(c.models) == 0 {
		c.models = []string{openAIModel}
	}
	if t := strings.TrimSpace(v["Timeout"]); t != "" {
		d, err := days(t)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("Timeout %q: give a duration such as 10m or 90s", t)
		}
		c.timeout = d
	}
	return c, nil
}

// openAISource is an OpenAI API step's state's source: its base URL, and
// whether others can reach it.
func openAISource(c openAIConfig, port string) string {
	s := "http://" + net.JoinHostPort(c.host, port) + "/v1"
	switch {
	case bridge.Loopback(c.host):
	case c.key == "":
		s += " (open to the network, no API key)"
	default:
		s += " (open to the network)"
	}
	return s
}

// openAIServer is an OpenAI API step of a workflow switched on, serving:
// san_ai_bridge's server (handler), whose Backend it is.
type openAIServer struct {
	e        *Engine
	workflow uint32
	name     string // the workflow's, for a clash's error; guarded by Engine.mu
	step     string
	addr     string // as set: host:port, port 0 for any free one
	port     string // the port it listens on
	cancel   context.CancelFunc
	srv      *http.Server
	handler  *bridge.Server
	state    *v1.TriggerState // guarded by Engine.mu
	// busy holds a token while a request's run goes on: one request at a
	// time, since a browser chat answers one at a time.
	busy chan struct{}
}

// stop stops serving: the address is free once it returns, for another
// step that waited for it. Requests waiting for their answer end.
func (s *openAIServer) stop() {
	s.cancel()
	_ = s.srv.Close()
}

// setConfig changes the server's settings in place, for the requests to
// come.
func (s *openAIServer) setConfig(c openAIConfig) { s.handler.SetConfig(c.bridge()) }

// openAITakenNote ends the error of an OpenAI API step whose address
// another one has.
const openAITakenNote = "'s OpenAI API step listens there: give this one another Port"

// syncOpenAI keeps workflow w's OpenAI API steps serving while it is
// active: a server per step, started again when its Host or Port changed;
// the other settings change in place, for the requests to come. An address
// another workflow's step has is an error in the step's state, until that
// one lets it go. Called with e.mu held.
func (e *Engine) syncOpenAI(w store.Workflow) { e.syncOpenAIOf(w, true) }

func (e *Engine) syncOpenAIOf(w store.Workflow, retry bool) {
	prefix := fmt.Sprintf("%s%d-", subscriberPrefix, w.ID)
	type want struct {
		cfg   openAIConfig
		state *v1.TriggerState
		step  string
	}
	wanted := make(map[string]want)
	var keys []string
	var states []*v1.TriggerState
	if w.Active {
		for _, st := range w.Graph.GetSteps() {
			if st.GetKind() != OpenAIAPI {
				continue
			}
			ts := &v1.TriggerState{StepId: st.GetId(), Source: "openai api"}
			states = append(states, ts)
			cfg, err := readOpenAIConfig(st)
			if err != nil {
				ts.Error = err.Error()
				continue
			}
			ts.Source = openAISource(cfg, cfg.port)
			key := prefix + st.GetId()
			wanted[key] = want{cfg, ts, st.GetId()}
			keys = append(keys, key)
		}
	}
	freed := false
	for key, s := range e.oaServers {
		if want, ok := wanted[key]; strings.HasPrefix(key, prefix) && (!ok || want.cfg.addr() != s.addr) {
			s.stop()
			delete(e.oaServers, key)
			freed = true
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		want := wanted[key]
		if s := e.oaServers[key]; s != nil {
			s.setConfig(want.cfg)
			s.name = w.Name
			want.state.Source = openAISource(want.cfg, s.port)
			want.state.Listening, want.state.Error = s.state.Listening, s.state.Error
			s.state = want.state
			continue
		}
		if other := e.openAIAt(want.cfg.addr()); other != nil {
			want.state.Error = fmt.Sprintf("%s is taken: workflow %q%s", want.cfg.addr(), other.name, openAITakenNote)
			continue
		}
		e.startOpenAI(key, w, want.step, want.cfg, want.state)
	}
	if len(states) == 0 {
		delete(e.oaStates, w.ID)
	} else {
		e.oaStates[w.ID] = states
	}
	if freed && retry {
		e.retryOpenAI(w.ID)
	}
}

// openAIAt is the server listening at addr as set, nil when none is; any
// free port (0) is never taken.
func (e *Engine) openAIAt(addr string) *openAIServer {
	if strings.HasSuffix(addr, ":0") {
		return nil
	}
	for _, s := range e.oaServers {
		if strings.EqualFold(s.addr, addr) {
			return s
		}
	}
	return nil
}

// retryOpenAI starts again the OpenAI API steps of other workflows than
// skip that waited for an address to be let go. Called with e.mu held.
func (e *Engine) retryOpenAI(skip uint32) {
	for id, states := range e.oaStates {
		if id == skip || !slices.ContainsFunc(states, func(s *v1.TriggerState) bool { return strings.HasSuffix(s.GetError(), openAITakenNote) }) {
			continue
		}
		if w, err := e.store.GetWorkflow(id); err == nil {
			e.syncOpenAIOf(w, false)
		}
	}
}

// dropOpenAI stops the servers of workflows not in known, which are gone.
// Called with e.mu held.
func (e *Engine) dropOpenAI(known map[uint32]bool) {
	for key, s := range e.oaServers {
		if id, _ := subscriberWorkflow(key); !known[id] {
			s.stop()
			delete(e.oaServers, key)
		}
	}
	for id := range e.oaStates {
		if !known[id] {
			delete(e.oaStates, id)
		}
	}
}

// openAIStatesOf are workflow id's OpenAI API steps' states. Called with
// e.mu held.
func (e *Engine) openAIStatesOf(id uint32) []*v1.TriggerState { return e.oaStates[id] }

// startOpenAI starts an OpenAI API step's server, until it is synced away
// or the engine closes; an address it cannot listen on is its state's
// error. Called with e.mu held.
func (e *Engine) startOpenAI(key string, w store.Workflow, stepID string, cfg openAIConfig, state *v1.TriggerState) {
	ln, err := net.Listen("tcp", cfg.addr())
	if err != nil {
		state.Error = err.Error()
		e.log.Warn("an OpenAI API step cannot listen", "workflow", w.ID, "step", stepID, "address", cfg.addr(), "err", err)
		return
	}
	ctx, cancel := context.WithCancel(e.ctx)
	s := &openAIServer{
		e: e, workflow: w.ID, name: w.Name, step: stepID, addr: cfg.addr(), cancel: cancel, state: state,
		busy: make(chan struct{}, 1),
	}
	s.handler = bridge.NewServer(s, cfg.bridge(), e.log.With("workflow", w.ID, "step", stepID))
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		s.port = strconv.Itoa(a.Port)
	} else {
		s.port = cfg.port
	}
	srv := &http.Server{Handler: s.handler, ReadHeaderTimeout: 30 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	s.srv = srv
	if err := e.background(func() {
		stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
		defer stop()
		err := srv.Serve(ln)
		if ctx.Err() == nil {
			e.log.Warn("an OpenAI API step stopped serving", "workflow", s.workflow, "step", s.step, "err", err)
			e.mu.Lock()
			s.state.Listening, s.state.Error = false, "stopped serving: "+err.Error()
			e.mu.Unlock()
		}
	}); err != nil {
		cancel()
		_ = ln.Close()
		state.Error = err.Error()
		return
	}
	state.Source, state.Listening = openAISource(cfg, s.port), true
	e.oaServers[key] = s
	e.log.Info("an OpenAI API step is serving", "workflow", w.ID, "step", stepID, "url", "http://"+net.JoinHostPort(cfg.host, s.port)+"/v1")
	if !bridge.Loopback(cfg.host) {
		e.log.Warn("an OpenAI API step listens beyond this computer: anyone on that network who reaches it uses the browser chats' accounts",
			"workflow", w.ID, "step", stepID, "address", cfg.addr(), "api_key", cfg.key != "")
	}
}

// hold counts a request as a run of the engine, so Close waits for it,
// unless the engine is closing.
func (e *Engine) hold() (release func(), ok bool) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	if e.closed {
		return nil, false
	}
	e.runs.Add(1)
	return e.runs.Done, true
}

// Hold counts a request as a run of the engine, before its images are
// saved; a tower that is stopping turns it away (bridge.Holder).
func (s *openAIServer) Hold() (func(), error) {
	release, ok := s.e.hold()
	if !ok {
		return nil, &bridge.Error{Status: http.StatusServiceUnavailable, Type: "server_error", Message: "the tower is stopping"}
	}
	return release, nil
}

// Ask answers a request with a run of the step (bridge.Backend): its
// images stay files until the run ends, which may be after the request
// has given up.
func (s *openAIServer) Ask(ctx context.Context, req *bridge.Request) (*bridge.Answer, error) {
	d := openAIRun{ID: req.ID, Model: req.Model, Messages: req.Messages, ToolFields: req.Tools, Request: req.Body}
	answer, err := s.e.openAIAsk(ctx, s, d, len(req.Spec.Names()), req.Timeout, req.KeepImages())
	if err != nil {
		return nil, err
	}
	return &answer, nil
}

// openAIAsk starts a run of server s's step for request d, which offers
// tools tools, and waits for its OpenAI Reply's answer (the server sends
// the stream's keep-alives meanwhile). One request runs at a time: the
// next waits until the run before it ends. A run that ends without an
// answer, or fails, is a server error; no answer within timeout is 504,
// and the run goes on. ended is called once the run has ended, or when
// none starts.
func (e *Engine) openAIAsk(ctx context.Context, s *openAIServer, d openAIRun, tools int, timeout time.Duration, ended func()) (bridge.Answer, *bridge.Error) {
	var none bridge.Answer
	started := false
	defer func() {
		if !started {
			ended()
		}
	}()
	gone := func(what string) *bridge.Error {
		if errors.Is(context.Cause(ctx), bridge.ErrTimeout) {
			return &bridge.Error{Status: http.StatusGatewayTimeout, Type: "server_error", Code: "timeout", Message: fmt.Sprintf("no answer within the Timeout (%s): %s", short(timeout), what)}
		}
		return &bridge.Error{Status: 499, Type: "server_error", Message: "the client went away: " + what} // nobody reads it
	}
	select {
	case s.busy <- struct{}{}:
	case <-ctx.Done():
		return none, gone("it waited all along for the request before it")
	}
	free := sync.OnceFunc(func() { <-s.busy })
	w, err := e.store.GetWorkflow(s.workflow)
	if err != nil || !w.Active {
		free()
		return none, &bridge.Error{Status: http.StatusServiceUnavailable, Type: "server_error", Message: "the workflow is switched off or gone"}
	}
	data, err := json.Marshal(d)
	if err != nil {
		free()
		return none, bridge.ServerError(err.Error())
	}
	wait := &openAIWait{answer: make(chan bridge.Answer, 1)}
	e.oaMu.Lock()
	e.oaWaiting[d.ID] = wait
	e.oaMu.Unlock()
	defer func() {
		e.oaMu.Lock()
		delete(e.oaWaiting, d.ID)
		e.oaMu.Unlock()
	}()
	trigger := fmt.Sprintf("openai api, %s, %s", d.Model, bridge.CountMessages(len(d.Messages)))
	if tools > 0 {
		trigger += ", " + plural(tools, "tool", "tools")
	}
	if n := bridge.ImageCount(d.Messages); n > 0 {
		trigger += ", " + plural(n, "image", "images")
	}
	run, err := e.begin(w, s.step, trigger, data)
	if err != nil {
		free()
		return none, bridge.ServerError("the run could not start: " + err.Error())
	}
	done := make(chan store.Run, 1)
	if err := e.background(func() {
		defer free()
		defer ended()
		fr, err := e.finish(w, run, s.step, data)
		if err != nil && fr.Error == "" {
			fr.Error = err.Error()
		}
		done <- fr
	}); err != nil {
		free()
		_, _ = e.store.FinishRun(run, v1.RunStatus_RUN_STATUS_INTERRUPTED, err.Error(), nil)
		return none, &bridge.Error{Status: http.StatusServiceUnavailable, Type: "server_error", Message: "the tower is stopping"}
	}
	started = true
	select {
	case answer := <-wait.answer:
		return answer, nil
	case fr := <-done:
		select {
		case answer := <-wait.answer: // given just before the run ended
			return answer, nil
		default:
		}
		switch {
		case fr.Status == v1.RunStatus_RUN_STATUS_FAILED:
			return none, bridge.ServerError(fmt.Sprintf("run %d of workflow %s failed: %s", fr.ID, w.Name, fr.Error))
		case fr.Error != "":
			return none, bridge.ServerError(fmt.Sprintf("run %d of workflow %s ended without an answer: %s", fr.ID, w.Name, fr.Error))
		}
		return none, bridge.ServerError(fmt.Sprintf("run %d of workflow %s ended without an OpenAI Reply: put one in the workflow, with its Answer linked", fr.ID, w.Name))
	case <-ctx.Done():
		return none, gone(fmt.Sprintf("run %d of workflow %s goes on in the tower", run.ID, w.Name))
	}
}
