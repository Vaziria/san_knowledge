package san_ai_bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/wargasipil/san_remote_apps"
	chatgptv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1"
	claudev1 "github.com/wargasipil/san_remote_apps/gen/san/remote/claude/v1"
	geminiv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/gemini/v1"
	grokv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/grok/v1"
)

// Browser is the bridge's own Backend: it asks the browser chats in San's
// Chrome through a running san_remote_apps api (the san_remote SDK). A
// request's model picks the site (Models). Each site answers one request
// at a time, as a browser chat does; the next waits its turn. Kept chats
// (the default) go on from request to request (Sessions, method 2 for a
// conversation that goes on); with Temporary every request is a Temporary
// chat that gets the whole conversation (method 1) and nothing is kept.
// Tool calls are emulated (PromptWithTools, ReadToolAnswer), and a
// request's images attached.

// Models are the models Browser answers, each a site: chatgpt (ChatGPT),
// gemini (Gemini), claude (Claude on claude.ai), grok (Grok on grok.com).
var Models = []string{"chatgpt", "gemini", "claude", "grok"}

// siteNames are the sites by model, as San Remote and the tower name them.
var siteNames = map[string]string{"chatgpt": "ChatGPT", "gemini": "Gemini", "claude": "Claude", "grok": "Grok"}

// SiteOf is the site a model names (ChatGPT, Gemini, Claude, Grok), in
// any case; "" for a model Browser does not answer.
func SiteOf(model string) string { return siteNames[strings.ToLower(strings.TrimSpace(model))] }

// BrowserConfig sets up a Browser.
type BrowserConfig struct {
	// Remote is the san_remote_apps api's client (san_remote_apps.NewClient(url,
	// san_remote_apps.WithBrowser(name))). Nil: the api at san_remote_apps.DefaultURL,
	// the only browser attached.
	Remote *san_remote_apps.Client
	// Temporary asks each request in a Temporary chat (Private on Grok,
	// incognito on claude.ai) with the whole conversation, keeping nothing
	// in the site's history. Otherwise each conversation goes on in a kept
	// chat, which stays in the history.
	Temporary bool
	// Sessions remembers the kept chats (OpenSessions). Nil: in memory
	// only, until the program ends.
	Sessions *Sessions
	// Log gets the notes of each ask. Nil: none.
	Log *slog.Logger
}

// Browser asks the browser chats; see the type's comment above. It is safe
// for concurrent use.
type Browser struct {
	remote    *san_remote_apps.Client
	temporary bool
	sessions  *Sessions
	log       *slog.Logger
	turns     map[string]chan struct{} // by site: holds a token while it asks
}

// NewBrowser is a Browser set up by c.
func NewBrowser(c BrowserConfig) *Browser {
	b := &Browser{remote: c.Remote, temporary: c.Temporary, sessions: c.Sessions, log: c.Log, turns: map[string]chan struct{}{}}
	if b.remote == nil {
		b.remote = san_remote_apps.NewClient(san_remote_apps.DefaultURL)
	}
	if b.sessions == nil {
		b.sessions, _ = OpenSessions("", 0)
	}
	if b.log == nil {
		b.log = slog.New(slog.DiscardHandler)
	}
	for _, site := range siteNames {
		b.turns[site] = make(chan struct{}, 1)
	}
	return b
}

// Sessions are the browser's kept chats.
func (b *Browser) Sessions() *Sessions { return b.sessions }

// askLog is an ask's notes, as Log, on the browser's logger.
type askLog struct{ l *slog.Logger }

func (a askLog) Infof(format string, args ...any) { a.l.Info(fmt.Sprintf(format, args...)) }
func (a askLog) Warnf(format string, args ...any) { a.l.Warn(fmt.Sprintf(format, args...)) }

// Ask answers req on the site its model names. With kept chats, a
// conversation whose start a kept chat holds goes on in it with only its
// new turn; any other starts a new kept chat with all of it (PlanAsk). A
// kept chat deleted on the site is started again, with all of it.
func (b *Browser) Ask(ctx context.Context, req *Request) (*Answer, error) {
	site := SiteOf(req.Model)
	if site == "" {
		return nil, &Error{http.StatusNotFound, "invalid_request_error", "model_not_found",
			fmt.Sprintf("The model %q does not exist: this server has %s", req.Model, strings.Join(Models, ", "))}
	}
	turn := b.turns[site]
	select {
	case turn <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("it waited all along for the %s request before it", site)
	}
	defer func() { <-turn }()
	log := askLog{b.log.With("id", req.ID, "site", site)}
	turns := req.Messages
	keep := !b.temporary
	var sess Session
	found := false
	if keep {
		sess, found = b.sessions.Take(site, turns)
	}
	chat, seen := "", ""
	if found {
		chat, seen = sess.Chat, sess.Tools
	}
	chat, prompt, err := PlanAsk(turns, chat, false, log)
	if err != nil {
		return nil, BadRequest(err.Error())
	}
	images := AskImages(turns, chat == "", log)
	asked := PromptWithTools(req.Spec, turns, prompt, chat, seen, log)
	answer, link, err := b.ask(ctx, site, asked, images, chat, keep)
	if err != nil && chat != "" && ChatGone(err) {
		log.Warnf("the chat %s is not there (deleted on the site?): starting a new one", chat)
		found, chat, seen = false, "", ""
		prompt = ConversationPrompt(turns)
		log.Infof("Messages: the whole conversation (%s) goes to the new chat", CountMessages(len(turns)))
		images = AskImages(turns, true, log)
		asked = PromptWithTools(req.Spec, turns, prompt, chat, seen, log)
		answer, link, err = b.ask(ctx, site, asked, images, chat, keep)
	}
	if err != nil {
		if found { // a retry of the request goes on in the same chat
			_ = b.sessions.Put(sess)
		}
		return nil, b.remoteError(ctx, site, err)
	}
	tools := seen
	if link != chat {
		tools = "" // a new chat has seen no tools but those of this ask
	}
	var calls []ToolCall
	if req.Spec.On() {
		tools = req.Spec.Hash()
		again := func(prompt, chat string) (string, string, error) {
			var files []string
			if chat == "" { // a new chat, which has not seen the images
				files = images
			}
			return b.ask(ctx, site, prompt, files, chat, keep)
		}
		if answer, calls, err = ReadToolAnswer(req.Spec, turns, prompt, asked, answer, link, again, log); err != nil {
			if found && link == sess.Chat {
				_ = b.sessions.Put(sess)
			}
			return nil, b.remoteError(ctx, site, err)
		}
	}
	a := &Answer{Text: answer, ToolCalls: WithCallIDs(calls)}
	if keep && link != "" {
		conv := append(slices.Clone(turns), assistantMessage(a))
		if err := b.sessions.Put(Session{Site: site, Chat: link, Key: Fingerprint(conv), Messages: len(conv), Tools: tools}); err != nil {
			log.Warnf("the session could not be saved (%v): the conversation's next request starts a new chat", err)
		}
		log.Infof("answered in the kept chat %s (%s)", link, CountMessages(len(conv)))
	} else {
		log.Infof("answered in a Temporary chat (%s)", CountMessages(len(turns)))
	}
	return a, nil
}

// assistantMessage is an answer as the client sends it back in its next
// request: the text, or the tool calls with no text.
func assistantMessage(a *Answer) Message {
	if len(a.ToolCalls) > 0 {
		return Message{Role: "assistant", ToolCalls: a.ToolCalls}
	}
	return Message{Role: "assistant", Content: a.Text}
}

// ask asks site through San Remote: prompt, with files attached, into chat
// ("" a new chat, kept with keep, else Temporary). It waits for the answer
// as long as ctx lasts, and gives the answer and the chat's link ("" for a
// Temporary chat).
func (b *Browser) ask(ctx context.Context, site, prompt string, files []string, chat string, keep bool) (string, string, error) {
	var wait uint32 // 0: the service's own (10 minutes)
	if d, ok := ctx.Deadline(); ok {
		wait = uint32(max(time.Until(d)/time.Second, 1))
	}
	switch site {
	case "ChatGPT":
		res, err := b.remote.ChatGPT().Ask(ctx, &chatgptv1.AskRequest{Prompt: prompt, Files: files, WaitSeconds: wait, Chat: chat, Keep: keep})
		if err != nil {
			return "", "", err
		}
		return res.GetText(), res.GetChat(), nil
	case "Gemini":
		res, err := b.remote.Gemini().Ask(ctx, &geminiv1.AskRequest{Prompt: prompt, Files: files, WaitSeconds: wait, Chat: chat, Keep: keep})
		if err != nil {
			return "", "", err
		}
		return res.GetText(), res.GetChat(), nil
	case "Claude":
		res, err := b.remote.Claude().Ask(ctx, &claudev1.AskRequest{Prompt: prompt, Files: files, WaitSeconds: wait, Chat: chat, Keep: keep})
		if err != nil {
			return "", "", err
		}
		return res.GetText(), res.GetChat(), nil
	case "Grok":
		res, err := b.remote.Grok().Ask(ctx, &grokv1.AskRequest{Prompt: prompt, Files: files, WaitSeconds: wait, Chat: chat, Keep: keep})
		if err != nil {
			return "", "", err
		}
		return res.GetText(), res.GetChat(), nil
	}
	return "", "", fmt.Errorf("no site %s", site)
}

// remoteError is a San Remote error in OpenAI's shape, so a client tells a
// refusal it should not retry (the browser is not signed in, a dialog
// waits for San) from a passing one: 400 a request the site refuses as it
// is, 403 a refusal of the browser or site (code refused), 503 the api or
// the browser not there, 504 the site took too long, else 500. An error
// once ctx has ended goes on as it is, for the server's 504.
func (b *Browser) remoteError(ctx context.Context, site string, err error) error {
	var e *Error
	if errors.As(err, &e) || ctx.Err() != nil {
		return err
	}
	text := site + ": " + err.Error()
	if r := san_remote_apps.Reason(err); r != "" {
		text = site + ": " + r
	}
	switch {
	case errors.Is(err, san_remote_apps.ErrInvalid):
		return BadRequest(text)
	case errors.Is(err, san_remote_apps.ErrRefused):
		return &Error{http.StatusForbidden, "invalid_request_error", "refused", text}
	case errors.Is(err, san_remote_apps.ErrUnavailable) && !connect.IsWireError(err):
		return &Error{http.StatusServiceUnavailable, "server_error", "", fmt.Sprintf("%s: san_remote_apps api does not answer at %s: start it (san_remote serve, san_remote_apps api) with Chrome attached", site, b.remote.URL())}
	case errors.Is(err, san_remote_apps.ErrUnavailable), errors.Is(err, san_remote_apps.ErrNotThere):
		return &Error{http.StatusServiceUnavailable, "server_error", "", text}
	case errors.Is(err, san_remote_apps.ErrTimeout):
		return &Error{http.StatusGatewayTimeout, "server_error", "timeout", text}
	}
	return ServerError(text)
}
