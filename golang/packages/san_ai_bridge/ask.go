package san_ai_bridge

import (
	"errors"
	"strings"

	"connectrpc.com/connect"
)

// What a browser chat is sent, shared by the tower's browser Ask steps and
// Browser (the user, 2026-11-03: "we have session right ? If no session,
// method 1 seem pretty", "But if it is have session connected node, is
// methon 2").

// PlanAsk is what an ask of a conversation sends, and into which chat:
//   - into a chat that goes on (chat, a kept chat's link), only the newest
//     turn (NewTurn): the chat has the turns before it (method 2);
//   - into a new chat (chat ""), the whole conversation as one prompt
//     (ConversationPrompt, method 1);
//   - a conversation at its start (no assistant message) while a session
//     keeps a chat (session) goes to a new chat, which the session keeps
//     from then on, so two of the client's conversations do not mix.
//
// It gives the chat to ask in ("" a new one) and the prompt.
func PlanAsk(turns []Message, chat string, session bool, log Log) (string, string, error) {
	switch {
	case chat == "":
		log.Infof("Messages: the whole conversation (%s) as one prompt, in a new chat", CountMessages(len(turns)))
		return "", ConversationPrompt(turns), nil
	case session && NewConversation(turns):
		log.Infof("Messages: a new conversation (no assistant message yet): a new chat rather than the session's %s, which it keeps from now on", chat)
		return "", ConversationPrompt(turns), nil
	}
	turn := NewTurn(turns)
	if turn == "" {
		return "", "", errors.New("Messages: nothing after the last assistant message to send")
	}
	log.Infof("Messages: only the newest message, into the chat %s, which has the turns before it", chat)
	return chat, turn, nil
}

// ChatGone says whether San Remote found no chat at an ask's link: it was
// deleted on the site, or is another account's (the sites' ErrChatGone,
// NotFound with "the chat is not there").
func ChatGone(err error) bool {
	var ce *connect.Error
	return errors.As(err, &ce) && ce.Code() == connect.CodeNotFound && strings.Contains(ce.Message(), "the chat is not there")
}
