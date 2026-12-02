package san_ai_bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Delta is a streamed chunk's delta.
type Delta struct {
	Role      string      `json:"role,omitempty"`
	Content   *string     `json:"content,omitempty"`
	ToolCalls []ToolDelta `json:"tool_calls,omitempty"`
}

// ToolDelta is a tool call in a streamed chunk: each comes whole, in one
// chunk, by its index.
type ToolDelta struct {
	Index    int          `json:"index"`
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ReplyMessage is the assistant's message of a chat.completion: its text,
// or, with tool calls, none (null).
type ReplyMessage struct {
	Role      string     `json:"role"`
	Content   *string    `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

// Choice is a chat.completion's choice, or a chunk's.
type Choice struct {
	Index        int           `json:"index"`
	Message      *ReplyMessage `json:"message,omitempty"`
	Delta        *Delta        `json:"delta,omitempty"`
	Logprobs     any           `json:"logprobs"`
	FinishReason *string       `json:"finish_reason"`
}

// Usage is a completion's tokens, counted roughly (RoughTokens).
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Completion is a chat.completion, or a chat.completion.chunk of a
// streamed one.
type Completion struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []Choice `json:"choices"`
	Usage   *Usage   `json:"usage,omitempty"`
}

// RoughTokens counts a text's tokens roughly, as a quarter of its
// characters: no site says what it used.
func RoughTokens(s string) int { return (utf8.RuneCountInString(s) + 3) / 4 }

func usageOf(turns []Message, answer Answer) *Usage {
	out := answer.Text
	if len(answer.ToolCalls) > 0 {
		b, _ := json.Marshal(answer.ToolCalls)
		out = string(b)
	}
	u := &Usage{CompletionTokens: RoughTokens(out)}
	for _, t := range turns {
		u.PromptTokens += RoughTokens(t.Content)
		for _, tc := range t.ToolCalls {
			u.PromptTokens += RoughTokens(tc.Function.Name + tc.Function.Arguments)
		}
	}
	u.TotalTokens = u.PromptTokens + u.CompletionTokens
	return u
}

var (
	stop          = "stop"
	toolCallsStop = "tool_calls"
)

// message is an answer as a chat.completion's message, and the reason it
// ends with.
func (a Answer) message() (*ReplyMessage, *string) {
	if len(a.ToolCalls) > 0 {
		return &ReplyMessage{Role: "assistant", ToolCalls: a.ToolCalls}, &toolCallsStop
	}
	return &ReplyMessage{Role: "assistant", Content: &a.Text}, &stop
}

// stream writes a streamed answer as server-sent events.
type stream struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	chunk Completion // the chunks' id, created and model
}

// startStream answers a streamed request's headers and the first chunk,
// the assistant's role, at once; the answer comes later.
func startStream(w http.ResponseWriter, id string, created int64, model string) *stream {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	s := &stream{w: w, rc: http.NewResponseController(w), chunk: Completion{ID: id, Object: "chat.completion.chunk", Created: created, Model: model}}
	empty := ""
	s.delta(&Delta{Role: "assistant", Content: &empty}, nil)
	return s
}

func (s *stream) send(v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(s.w, "data: %s\n\n", b)
	_ = s.rc.Flush()
}

func (s *stream) delta(d *Delta, finish *string) {
	c := s.chunk
	c.Choices = []Choice{{Delta: d, FinishReason: finish}}
	s.send(c)
}

// alive sends an SSE comment, which clients skip.
func (s *stream) alive() {
	fmt.Fprint(s.w, ": waiting for the answer\n\n")
	_ = s.rc.Flush()
}

// finish sends the answer, the chunk that ends it, the usage when asked
// for, and [DONE]. Text comes as one chunk; tool calls each in a chunk of
// its own, whole (index, id, type, name, arguments), and the last chunk's
// finish_reason is tool_calls.
func (s *stream) finish(answer Answer, usage *Usage, withUsage bool) {
	_, reason := answer.message()
	if len(answer.ToolCalls) == 0 {
		s.delta(&Delta{Content: &answer.Text}, nil)
	}
	for i, tc := range answer.ToolCalls {
		s.delta(&Delta{ToolCalls: []ToolDelta{{Index: i, ID: tc.ID, Type: "function", Function: tc.Function}}}, nil)
	}
	s.delta(&Delta{}, reason)
	if withUsage {
		c := s.chunk
		c.Choices, c.Usage = []Choice{}, usage
		s.send(c)
	}
	fmt.Fprint(s.w, "data: [DONE]\n\n")
	_ = s.rc.Flush()
}

// fail sends an error once the stream has started: OpenAI's clients read
// an event with an error as one.
func (s *stream) fail(e *Error) { s.send(e.Body()) }

// complete answers a chat completion request: the backend's answer, as one
// chat.completion or streamed as chunks.
func (s *Server) complete(w http.ResponseWriter, r *http.Request, cfg Config) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		BadRequest("the body cannot be read: " + err.Error()).write(w)
		return
	}
	req, turns, err := ParseRequest(body, false)
	if err != nil {
		BadRequest(err.Error()).write(w)
		return
	}
	model := strings.TrimSpace(req.Model)
	if cfg.CheckModel && model != "" {
		known := ""
		for _, m := range cfg.Models {
			if strings.EqualFold(m, model) {
				known = m
				break
			}
		}
		if known == "" {
			noModel(model, cfg).write(w)
			return
		}
		model = known
	}
	if h, ok := s.backend.(Holder); ok {
		release, err := h.Hold()
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				e = &Error{http.StatusServiceUnavailable, "server_error", "", err.Error()}
			}
			e.write(w)
			return
		}
		defer release()
	}
	// The images are files until the request is done with them, or, kept
	// (KeepImages), until the backend removes them.
	removeImages, err := SaveImages(r.Context(), turns)
	if err != nil {
		BadRequest(err.Error()).write(w)
		return
	}
	if HasImages(turns) {
		body = WithoutImageData(body)
	}
	rq := &Request{ID: "chatcmpl-" + RandomID(), Model: cmp.Or(model, cfg.Models[0]), Messages: turns, Tools: req.ToolFields, Spec: req.Spec,
		Stream: req.Stream, Body: body, Timeout: cfg.Timeout, remove: removeImages}
	created := time.Now().Unix()
	ctx, cancel := context.WithTimeoutCause(r.Context(), cfg.Timeout, ErrTimeout)
	defer cancel()
	var st *stream
	if req.Stream {
		st = startStream(w, rq.ID, created, rq.Model)
	}
	answer, e := s.ask(ctx, rq, st)
	rq.done()
	if e != nil {
		s.log.Warn("an OpenAI API request got no answer", "status", e.Status, "err", e.Message)
	}
	switch {
	case st != nil && e != nil:
		st.fail(e)
	case st != nil:
		st.finish(answer, usageOf(turns, answer), req.StreamOptions != nil && req.StreamOptions.IncludeUsage)
	case e != nil:
		e.write(w)
	default:
		msg, reason := answer.message()
		writeJSON(w, http.StatusOK, Completion{
			ID: rq.ID, Object: "chat.completion", Created: created, Model: rq.Model,
			Choices: []Choice{{Message: msg, FinishReason: reason}},
			Usage:   usageOf(turns, answer),
		})
	}
}

// ask asks the backend, sending an SSE comment every KeepAlive meanwhile
// when the answer is streamed (st), and gives its answer or its error in
// OpenAI's shape.
func (s *Server) ask(ctx context.Context, rq *Request, st *stream) (Answer, *Error) {
	type result struct {
		answer *Answer
		err    error
	}
	done := make(chan result, 1)
	go func() {
		a, err := s.backend.Ask(ctx, rq)
		done <- result{a, err}
	}()
	tick := time.NewTicker(KeepAlive)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			if r.err != nil {
				return Answer{}, errorOf(ctx, r.err, rq.Timeout)
			}
			if r.answer == nil {
				return Answer{}, ServerError("the backend gave no answer")
			}
			a := *r.answer
			a.ToolCalls = WithCallIDs(a.ToolCalls)
			return a, nil
		case <-tick.C:
			if st != nil {
				st.alive()
			}
		}
	}
}

// errorOf is a backend's error in OpenAI's shape: an *Error as it is, a
// 504 when the request's timeout passed, else a 500.
func errorOf(ctx context.Context, err error, timeout time.Duration) *Error {
	var e *Error
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(context.Cause(ctx), ErrTimeout):
		return &Error{http.StatusGatewayTimeout, "server_error", "timeout", fmt.Sprintf("no answer within the timeout (%s): %v", short(timeout), err)}
	case ctx.Err() != nil:
		return &Error{499, "server_error", "", "the client went away: " + err.Error()} // nobody reads it
	}
	return ServerError(err.Error())
}

// short writes a duration without its zero units: "1m", not "1m0s".
func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}
