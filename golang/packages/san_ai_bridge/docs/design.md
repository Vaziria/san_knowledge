# san_ai_bridge: design note

What was decided, and why. San's answers are quoted as he wrote them.

## Context

Hermes can use any OpenAI-compatible endpoint as a custom model. The tower
already served one: the OpenAI API trigger (`engine/openai.go`), which
starts a workflow run per request, the run asking a browser chat through San
Remote. San asked "lets discuss first, can we have san_ai_bridge".

## Decisions

- **A standalone package** (the user, 2026-12-02: "b"). The options were
  a) use the tower's OpenAI API trigger as it is, b) a standalone package,
  c) a generic adapter for other model APIs. The bridge runs without the
  tower: `san_ai_bridge serve` talks to `san_remote_apps api` directly.
- **1a, kept chats** (the user, 2026-12-02: "yes" to 1a 2a 3a). The bridge
  remembers which client conversation belongs to which chat link, in a small
  JSON file, and sends only the new turn (method 2). A conversation it does
  not know (new, or one whose history the client compressed or rewrote, so
  the start no longer matches) starts a new kept chat with the whole
  conversation flattened (method 1). `--temporary` is the other mode: every
  request a Temporary chat with the whole conversation, nothing kept.
- **2a, the tower switches now** (same answer). One copy of the code: the
  protocol (server, messages, emulated tool calls, images) moved from the
  tower's `engine/openai.go`, `openaitools.go`, `openaiimages.go` and the
  non-tower part of `browserchat.go` into this package, with their tests.
  The engine keeps only its trigger and run glue: the OpenAI API step's
  servers, a run per request, OpenAI Reply, one request at a time per step,
  504 on timeout while the run goes on, Browser Chat Session in the tower's
  database. The tower's OpenAI API answers exactly as before.
- **3a, Hermes gets an alias** (same answer): configured outside this repo,
  base URL `http://127.0.0.1:7481/v1`, model `chatgpt`, `gemini`, `claude`
  or `grok`.

## Defaults chosen while building

- Port 7481, loopback only by default; a non-loopback `--listen` logs a
  warning, as the tower does for its OpenAI API step.
- No API key by default; `--key` sets one.
- `GET /v1/models` lists `chatgpt`, `gemini`, `claude`, `grok`; another
  model is a 404 `model_not_found` (the tower still takes any model name).
- Sessions file `%AppData%\san_ai_bridge\sessions.json`, the newest 200
  kept chats. A conversation's fingerprint is a chain hash over each
  message's role, trimmed text, tool calls (id, name, arguments with sorted
  keys) and tool_call_id; a request goes on in a chat only when its
  messages up to the last assistant one match that chat's fingerprint
  exactly, and the chat is taken out of the sessions while it answers, so
  two requests with the same start never share a chat.
- San Remote's refusals (not signed in, a consent dialog) answer 403
  `refused`, which OpenAI clients do not retry, rather than a 500 they
  would retry twice. San Remote not running is a 503.
- The bridge never presses consent or terms dialogs; the ask fails with the
  dialog's text and San presses it once himself.
