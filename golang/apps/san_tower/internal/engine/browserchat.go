package engine

import (
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	bridge "github.com/wargasipil/san_ai_bridge"
	v1 "github.com/wargasipil/san_tower/gen/san/tower/v1"
	"github.com/wargasipil/san_tower/internal/store"
)

// Browser chats that go on (the user, 2026-10-27: ChatGPT, Gemini and Claude
// on claude.ai with a session, as Claude Ask (CLI) has with Claude Chat
// Session; Grok on grok.com since 2026-11-08). An ask step's Chat Link is a chat's link, which it goes on in,
// or a Browser Chat Session's session: then its first ask starts a kept
// chat, whose link the session keeps (the tower's database, by session and
// site), and each later ask, in this run or another, goes on in it. Its
// Chat Link output is the chat's link either way.

var browserChatKinds = []*kind{{
	StepKind: &v1.StepKind{
		Kind: "browser-chat-session", Title: "Browser Chat Session", Category: "AI",
		Description: "A chat with ChatGPT, Gemini, Grok or Claude on claude.ai that goes on from run to run: link Chat Link to the Chat Link of their Ask steps. The first ask starts a chat kept in the history, whose link the session keeps; each later ask, in this run or another, goes on in it. A session keeps one chat per site. New Chat Hourly or Daily starts a new one each hour or day (UTC), for a workflow that runs often, whose chat would grow too long.",
		Outputs:     []*v1.Socket{sock("Chat Link", Text)},
		Settings:    []*v1.Setting{{Name: "New Chat", Options: []string{"Never", "Hourly", "Daily"}}},
	},
	run: func(c *call) error {
		key := store.ChatSessionKey(c.env.Workflow, c.step.GetId())
		// A session per hour or day (the user, 2026-10-30: a trading tick
		// every 5 minutes, whose one chat would soon be too long).
		switch now := time.Now().UTC(); c.setting("New Chat") {
		case "Hourly":
			key += "@" + now.Format("2006-01-02T15")
		case "Daily":
			key += "@" + now.Format("2006-01-02")
		}
		c.outputs["Chat Link"] = stringValue(key)
		return nil
	},
}}

// browserAsk is what a browser ask step does on its site, through San
// Remote: chat is the link to go on in (empty: a new chat), keep makes a
// new chat a kept one; stay leaves its tab open, and idle keeps it open on
// the chat for the chat's next ask until idle goes by without one. It gives
// the answer and the chat's link (empty for a Temporary one). files are
// images to attach before the prompt (absolute paths; openaiimages.go).
type browserAsk func(c *call, r remoteClients, prompt string, files []string, wait time.Duration, chat string, keep, stay bool, idle time.Duration) (answer, link string, err error)

// askStep runs a browser ask step on site with ask. Its Messages, when
// linked, is asked rather than Prompt (bridge.PlanAsk), with the images of
// the messages it sends (bridge.AskImages); its Tools, when it has some, go
// with the prompt as the tools protocol (bridge.PromptWithTools), and the
// calls in the answer are its Tool Calls (bridge.ReadToolAnswer).
func askStep(site string, ask browserAsk) func(c *call) error {
	return func(c *call) error {
		r, err := c.sanRemote()
		if err != nil {
			return err
		}
		turns, err := c.askTurns()
		if err != nil {
			return err
		}
		tools, err := toolSpecOf(c.object("Tools"))
		if err != nil {
			return err
		}
		var prompt string
		var wait time.Duration
		if turns == nil {
			prompt, wait, err = c.askArgs()
		} else {
			wait, err = c.wait()
		}
		if err != nil {
			return err
		}
		chat, session, err := c.chatLink(site)
		if err != nil {
			return err
		}
		if turns != nil {
			if chat, prompt, err = bridge.PlanAsk(turns, chat, session != "", c.notes()); err != nil {
				return err
			}
		}
		keep := c.setting("Temporary") == "No"
		if !keep && (chat != "" || session != "") {
			// A Temporary chat cannot be opened again.
			keep = true
			c.logs = append(c.logs, "a chat that goes on is kept in the history: Temporary does not apply")
			c.levels = append(c.levels, v1.LogLevel_LOG_LEVEL_INFO)
		}
		stay := c.setting("Chat") == "Stay"
		var images []string
		if turns != nil {
			images = bridge.AskImages(turns, chat == "", c.notes())
		}
		asked := bridge.PromptWithTools(tools, turns, prompt, chat, toolsSeenIn(chat), c.notes())
		answer, link, err := ask(c, r, asked, images, wait, chat, keep, stay, 0)
		if err != nil && session != "" && chat != "" && chatGone(err) {
			// The session's chat was deleted on the site: a new one.
			c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "the chat %s is not there (deleted on the site?): starting a new one", chat)
			chat = ""
			if turns != nil {
				prompt = bridge.ConversationPrompt(turns)
				c.logf(v1.LogLevel_LOG_LEVEL_INFO, "Messages: the whole conversation (%s) goes to the new chat", bridge.CountMessages(len(turns)))
				images = bridge.AskImages(turns, true, c.notes())
			}
			asked = bridge.PromptWithTools(tools, turns, prompt, chat, toolsSeenIn(chat), c.notes())
			answer, link, err = ask(c, r, asked, images, wait, chat, keep, stay, 0)
		}
		if err != nil {
			return remoteErr(err)
		}
		if err := c.keepChat(session, site, chat, link); err != nil {
			return err
		}
		var calls []bridge.ToolCall
		if tools.On() {
			setToolsSeen(link, tools.Hash())
			again := func(prompt, chat string) (string, string, error) {
				var files []string
				if chat == "" { // a new chat, which has not seen the images
					files = images
				}
				answer, link, err := ask(c, r, prompt, files, wait, chat, keep, stay, 0)
				return answer, link, remoteErr(err)
			}
			if answer, calls, err = bridge.ReadToolAnswer(tools, turns, prompt, asked, answer, link, again, c.notes()); err != nil {
				return err
			}
		}
		c.outputs["Answer"] = stringValue(answer)
		c.outputs["Tool Calls"] = callsValue(calls)
		c.outputs["Chat Link"] = stringValue(link)
		c.fire("Done")
		return nil
	}
}

// askTurns reads the step's Messages, the conversation an OpenAI API's
// request brought: nil when Messages is not linked, and Prompt is asked.
func (c *call) askTurns() ([]bridge.Message, error) {
	v, ok := c.inputs["Messages"].(*structpb.Value)
	if !ok {
		if c.inLinked != nil && c.inLinked("Messages") {
			return nil, errors.New("Messages is linked, but no messages came: link an OpenAI API's Messages")
		}
		return nil, nil
	}
	return turnsOf(v)
}

// stepNotes is a step's log as san_ai_bridge's Log: what an ask sends where
// and why, and what it corrected.
type stepNotes struct{ c *call }

func (n stepNotes) Infof(format string, args ...any) {
	n.c.logf(v1.LogLevel_LOG_LEVEL_INFO, format, args...)
}

func (n stepNotes) Warnf(format string, args ...any) {
	n.c.logf(v1.LogLevel_LOG_LEVEL_WARNING, format, args...)
}

func (c *call) notes() bridge.Log { return stepNotes{c} }

// errChatGone is an ask whose chat link opened no chat.
var errChatGone = errors.New("the chat is not there")

// chatGone says whether San Remote found no chat at an ask's link: it was
// deleted on the site, or is another account's.
var chatGone = bridge.ChatGone

// chatLink reads the step's Chat Link on site: the chat to go on in, empty
// for a new one, and the Browser Chat Session's session when it is one.
func (c *call) chatLink(site string) (chat, session string, err error) {
	chat = strings.TrimSpace(c.text("Chat Link"))
	if !store.IsChatSession(chat) {
		return chat, "", nil
	}
	if c.env.ChatLink == nil || c.env.SetChatLink == nil {
		return "", "", errors.New("Chat Link: this run cannot keep chats")
	}
	session = chat
	chat, err = c.env.ChatLink(session, site)
	return chat, session, err
}

// keepChat keeps link, the chat an ask went on in, as session's chat on
// site when the ask started it.
func (c *call) keepChat(session, site, chat, link string) error {
	if session == "" || link == "" || link == chat {
		return nil
	}
	return c.env.SetChatLink(session, site, link)
}
