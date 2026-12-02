package san_ai_bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kept chats (the user, 2026-12-02: "yes" to 1a). OpenAI clients send the
// whole conversation with each request, and a browser chat remembers its
// own turns, so a conversation should go on in the chat that has its
// earlier turns, with only the new turn sent (method 2). Sessions remembers
// which chat that is: each kept chat by the fingerprint of the
// conversation it holds, ending with the answer the bridge gave. A request
// whose messages start with a remembered conversation goes on in its chat;
// any other (a new conversation, or one the client rewrote or compressed,
// so the start no longer matches) starts a new kept chat with the whole
// conversation (method 1). A chat therefore only ever gets the turns of a
// conversation whose history is exactly what the chat has.

// Session is a kept chat and the conversation it holds.
type Session struct {
	// Site is the chat's site: ChatGPT, Gemini, Claude or Grok.
	Site string `json:"site"`
	// Chat is the kept chat's link.
	Chat string `json:"chat"`
	// Key is the Fingerprint of the conversation the chat holds, its last
	// message the bridge's answer, as the client sends it back.
	Key string `json:"key"`
	// Messages is how many messages that conversation has.
	Messages int `json:"messages"`
	// Tools is the Hash of the tools the chat has been told, "" none.
	Tools string `json:"tools,omitempty"`
	// Updated is when the chat last answered.
	Updated time.Time `json:"updated"`
}

// DefaultMaxSessions is how many kept chats Sessions remembers by default:
// the newest.
const DefaultMaxSessions = 200

// Sessions remembers kept chats, in a JSON file (or only in memory). It is
// safe for concurrent use.
type Sessions struct {
	path string
	max  int
	mu   sync.Mutex
	list []Session
}

// sessionsFile is the file's shape.
type sessionsFile struct {
	Version  int       `json:"version"`
	Sessions []Session `json:"sessions"`
}

// DefaultSessionsPath is where the CLI keeps its sessions:
// <the user's config folder>/san_ai_bridge/sessions.json (on Windows
// %AppData%\san_ai_bridge\sessions.json).
func DefaultSessionsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "san_ai_bridge", "sessions.json"), nil
}

// OpenSessions reads the sessions kept in the file at path (none when it
// is not there yet), keeping at most max (DefaultMaxSessions when 0 or
// less). An empty path keeps them in memory only.
func OpenSessions(path string, max int) (*Sessions, error) {
	if max <= 0 {
		max = DefaultMaxSessions
	}
	s := &Sessions{path: path, max: max}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	var f sessionsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	s.list = f.Sessions
	s.trim()
	return s, nil
}

// Path is the sessions' file, "" in memory.
func (s *Sessions) Path() string { return s.path }

// List is the sessions, oldest first.
func (s *Sessions) List() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

// Take finds the kept chat on site that holds the start of turns: all of
// it up to its last assistant message, followed by messages the chat has
// not seen yet. It is taken out of the sessions, for the ask that goes on
// in it, which puts it back (Put) with the conversation it then holds, so
// a second request with the same start cannot go on in the same chat.
// False when there is none: a new chat.
func (s *Sessions) Take(site string, turns []Message) (Session, bool) {
	n := 0 // the start a kept chat would hold: up to the last assistant message
	for i, t := range turns {
		if t.Role == "assistant" {
			n = i + 1
		}
	}
	if n == 0 || n >= len(turns) {
		return Session{}, false
	}
	key := Fingerprint(turns[:n])
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.list, func(x Session) bool { return x.Site == site && x.Key == key && x.Messages == n })
	if i < 0 {
		return Session{}, false
	}
	sess := s.list[i]
	s.list = slices.Delete(s.list, i, i+1)
	_ = s.save()
	return sess, true
}

// Put keeps sess, replacing one with its chat or its conversation, and
// keeps only the newest sessions; the file is written at once.
func (s *Sessions) Put(sess Session) error {
	if sess.Updated.IsZero() {
		sess.Updated = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = slices.DeleteFunc(s.list, func(x Session) bool {
		return x.Site == sess.Site && (x.Chat == sess.Chat || x.Key == sess.Key)
	})
	s.list = append(s.list, sess)
	s.trim()
	return s.save()
}

// trim keeps the newest max sessions, oldest first.
func (s *Sessions) trim() {
	slices.SortStableFunc(s.list, func(a, b Session) int { return a.Updated.Compare(b.Updated) })
	if len(s.list) > s.max {
		s.list = slices.Delete(s.list, 0, len(s.list)-s.max)
	}
}

// save writes the file: a new one beside it, renamed over it, so a crash
// leaves the old or the new one whole. Called with mu held.
func (s *Sessions) save() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(sessionsFile{Version: 1, Sessions: s.list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Fingerprint tells one conversation from another: a hash over each
// message's role, its text trimmed, its tool calls (id, name, arguments
// with their keys sorted) and the call a tool message answers. Images
// count by their [image n] in the text. Two conversations with the same
// fingerprint read the same to a chat.
func Fingerprint(turns []Message) string {
	h := "san_ai_bridge/1"
	for _, t := range turns {
		type call struct {
			ID, Name, Arguments string
		}
		norm := struct {
			Role       string
			Content    string
			Calls      []call `json:",omitempty"`
			ToolCallID string `json:",omitempty"`
		}{Role: t.Role, Content: strings.TrimSpace(t.Content), ToolCallID: strings.TrimSpace(t.ToolCallID)}
		for _, tc := range t.ToolCalls {
			norm.Calls = append(norm.Calls, call{strings.TrimSpace(tc.ID), tc.Function.Name, canonicalArgs(tc.Function.Arguments)})
		}
		b, _ := json.Marshal(norm)
		sum := sha256.Sum256(append([]byte(h+"\n"), b...))
		h = hex.EncodeToString(sum[:])
	}
	return h
}

// canonicalArgs is a call's arguments with their keys sorted and no
// spaces, as text; what is not JSON stays as it is, trimmed.
func canonicalArgs(args string) string {
	dec := json.NewDecoder(strings.NewReader(args))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return strings.TrimSpace(args)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(args)
	}
	return string(b)
}
