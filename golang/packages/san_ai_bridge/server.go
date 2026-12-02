package san_ai_bridge

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// The server: OpenAI's chat API, GET /v1/models, GET /v1/models/<id> and
// POST /v1/chat/completions, streamed or not, with tools (tools.go) and
// images (images.go). Each chat request is read, its images saved, and its
// answer asked of the Backend; the answer goes back as one chat.completion
// or as Server-Sent Events.

// Answer is a backend's answer to a request: text, or tool calls (each
// with an id; the server gives one, call_<random>, to a call without).
type Answer struct {
	Text      string
	ToolCalls []ToolCall
}

// Request is a chat completion request as a Backend gets it.
type Request struct {
	// ID is the completion's id, chatcmpl-<random>.
	ID string
	// Model is the model asked for (with Config.CheckModel, the listed id
	// it matched), or the first of Config.Models when none was.
	Model string
	// Messages is the conversation, its images saved as files (Images).
	Messages []Message
	// Tools are the request's fields on tools, as it sent them; Spec is
	// them read, nil without tools.
	Tools ToolFields
	Spec  *ToolSpec
	// Stream says the answer goes back streamed.
	Stream bool
	// Body is the request's body, with each data: URL's base64 left out
	// when it has images (WithoutImageData).
	Body []byte
	// Timeout is how long the request may wait for its answer, counted from
	// the start of Ask; Ask's context ends then, with ErrTimeout as its
	// cause.
	Timeout time.Duration

	mu     sync.Mutex
	kept   bool
	remove func()
}

// KeepImages keeps the request's image files past Ask's return, for work
// that goes on after it (the tower's run): the files go only when the
// returned func is called. Without it they go once Ask has returned.
func (r *Request) KeepImages() (remove func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kept = true
	if r.remove == nil {
		return func() {}
	}
	return r.remove
}

// done removes the request's images, unless KeepImages kept them.
func (r *Request) done() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.kept && r.remove != nil {
		r.remove()
	}
}

// Backend answers the server's chat requests. Ask must return once ctx
// ends (the client went away, or Timeout passed). An *Error goes to the
// client as it is; any other error is a 500 server_error with its text, or
// a 504 when the request's Timeout passed.
type Backend interface {
	Ask(ctx context.Context, req *Request) (*Answer, error)
}

// Holder is a Backend that may turn a request away before any work is done
// for it (the tower, while it stops): Hold is called once the request has
// been read, before its images are saved. An error answers the request (an
// *Error as it is, else 503); release is called once it is answered.
type Holder interface {
	Hold() (release func(), err error)
}

// DefaultTimeout is how long a request waits for its answer when
// Config.Timeout is not set.
const DefaultTimeout = 10 * time.Minute

// MaxBody bounds a request's body: a long conversation is still far below
// it.
const MaxBody = 32 << 20

// KeepAlive is how often a streamed answer still to come sends an SSE
// comment, so a client or proxy does not give up on a quiet connection.
var KeepAlive = 15 * time.Second

// ErrTimeout is the cause of Ask's context when the request's Timeout
// passed.
var ErrTimeout = errors.New("the request's timeout passed")

// Config is a Server's settings, which SetConfig changes in place.
type Config struct {
	// Models are what GET /v1/models lists; a request that names no model
	// gets the first. Empty: "browser-chat".
	Models []string
	// Key, when set, is the API key every request must bring as
	// Authorization: Bearer <key>.
	Key string
	// KeyHint ends the 401 of a wrong key, saying where the key is set
	// ("give this OpenAI API step's API Key"). Empty: "give the server's
	// API key".
	KeyHint string
	// Timeout is how long a request may wait for its answer. Zero:
	// DefaultTimeout.
	Timeout time.Duration
	// CheckModel makes a chat request for a model that is not one of
	// Models a 404 model_not_found; without it any model is taken (clients
	// send their own defaults), as the tower does.
	CheckModel bool
	// OwnedBy is the models' owned_by. Empty: "san-ai-bridge".
	OwnedBy string
}

func (c Config) withDefaults() Config {
	if len(c.Models) == 0 {
		c.Models = []string{"browser-chat"}
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	c.KeyHint = cmp.Or(c.KeyHint, "give the server's API key")
	c.OwnedBy = cmp.Or(c.OwnedBy, "san-ai-bridge")
	return c
}

// Server serves OpenAI's chat API, its answers from a Backend. It is an
// http.Handler, safe for concurrent use; the backend decides how many
// requests it answers at once.
type Server struct {
	backend Backend
	log     *slog.Logger
	mu      sync.Mutex // guards cfg
	cfg     Config
}

// NewServer is a server answering with b, set up by c; log (nil: none)
// gets a warning for each request that got no answer.
func NewServer(b Backend, c Config, log *slog.Logger) *Server {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Server{backend: b, log: log, cfg: c.withDefaults()}
}

// Config is the server's settings, with their defaults.
func (s *Server) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetConfig changes the server's settings, for the requests to come.
func (s *Server) SetConfig(c Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = c.withDefaults()
}

// Loopback says whether host is this computer only.
func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// Error is an error answered in OpenAI's shape: {"error": {"message",
// "type", "param", "code"}} with its HTTP status.
type Error struct {
	Status  int
	Type    string // invalid_request_error, server_error, ...
	Code    string // "" for none (null)
	Message string
}

func (e *Error) Error() string { return e.Message }

// ErrorBody is an error's JSON.
type ErrorBody struct {
	Error struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    *string `json:"code"`
	} `json:"error"`
}

// Body is the error's JSON body.
func (e *Error) Body() ErrorBody {
	var b ErrorBody
	b.Error.Message, b.Error.Type = e.Message, e.Type
	if e.Code != "" {
		b.Error.Code = &e.Code
	}
	return b
}

// BadRequest is a 400 invalid_request_error.
func BadRequest(text string) *Error {
	return &Error{http.StatusBadRequest, "invalid_request_error", "", text}
}

// ServerError is a 500 server_error.
func ServerError(text string) *Error {
	return &Error{http.StatusInternalServerError, "server_error", "", text}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func (e *Error) write(w http.ResponseWriter) { writeJSON(w, e.Status, e.Body()) }

// ModelInfo is a model as GET /v1/models lists it.
type ModelInfo struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

func modelInfo(id, owner string) ModelInfo {
	return ModelInfo{ID: id, Object: "model", Created: 1798761600, OwnedBy: owner}
}

// authorized says whether r carries key as its bearer token.
func authorized(r *http.Request, key string) bool {
	h := r.Header.Get("Authorization")
	if len(h) < 7 || !strings.EqualFold(h[:7], "Bearer ") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(h[7:])), []byte(key)) == 1
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	if cfg.Key != "" && !authorized(r, cfg.Key) {
		text := "Incorrect API key provided: " + cfg.KeyHint
		if r.Header.Get("Authorization") == "" {
			text = "You didn't provide an API key: send it as Authorization: Bearer ***"
		}
		(&Error{http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", text}).write(w)
		return
	}
	notAllowed := func(method string) {
		w.Header().Set("Allow", method)
		(&Error{http.StatusMethodNotAllowed, "invalid_request_error", "method_not_allowed",
			fmt.Sprintf("%s %s is not allowed: use %s", r.Method, r.URL.Path, method)}).write(w)
	}
	switch p := strings.TrimSuffix(r.URL.Path, "/"); {
	case p == "/v1/models":
		if r.Method != http.MethodGet {
			notAllowed(http.MethodGet)
			return
		}
		data := make([]ModelInfo, 0, len(cfg.Models))
		for _, m := range cfg.Models {
			data = append(data, modelInfo(m, cfg.OwnedBy))
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	case strings.HasPrefix(p, "/v1/models/"):
		if r.Method != http.MethodGet {
			notAllowed(http.MethodGet)
			return
		}
		id := strings.TrimPrefix(p, "/v1/models/")
		if !slices.Contains(cfg.Models, id) {
			noModel(id, cfg).write(w)
			return
		}
		writeJSON(w, http.StatusOK, modelInfo(id, cfg.OwnedBy))
	case p == "/v1/chat/completions":
		if r.Method != http.MethodPost {
			notAllowed(http.MethodPost)
			return
		}
		s.complete(w, r, cfg)
	default:
		(&Error{http.StatusNotFound, "invalid_request_error", "unknown_url",
			fmt.Sprintf("Invalid URL (%s %s): this server has GET /v1/models and POST /v1/chat/completions", r.Method, r.URL.Path)}).write(w)
	}
}

func noModel(id string, cfg Config) *Error {
	return &Error{http.StatusNotFound, "invalid_request_error", "model_not_found", fmt.Sprintf("The model %q does not exist: this server has %s", id, strings.Join(cfg.Models, ", "))}
}
