# san_ai_bridge

An OpenAI-compatible chat API whose answers come from the browser chats in
San's Chrome: ChatGPT, Gemini, Claude (claude.ai) and Grok (grok.com),
reached through a running `san_remote_apps api`. Any OpenAI client (Hermes, the
openai SDKs, curl) can then use those chats as a model.
Go package `github.com/wargasipil/san_ai_bridge`, with a CLI
`san_ai_bridge serve`.

The same package serves the tower's OpenAI API trigger: the tower plugs in a
backend that starts a workflow run per request instead of asking a browser
chat. See [docs/design.md](docs/design.md) for the decisions.

## Run it

Needs `san_remote serve` (Chrome attached) and `san_remote_apps api` running.

```sh
bash build.sh                       # vet, test, bin/san_ai_bridge.exe and bin/san_ai_bridge
bin/san_ai_bridge.exe serve         # http://127.0.0.1:7481/v1, kept chats
bin/san_ai_bridge.exe serve --temporary
bin/san_ai_bridge.exe sessions      # the kept chats it remembers, as JSON
```

`serve` flags:

| Flag | Default | What |
|---|---|---|
| `--listen` | `127.0.0.1:7481` | host:port. Anything but loopback lets others on the network use the browser accounts: it logs a warning. 7480 is the tower's OpenAI API step, 7476/7477/7478 San Remote serve, the tower, San Remote api. |
| `--remote` | `http://127.0.0.1:7478` | the san_remote_apps api |
| `--browser` | the only one attached | the attached browser's name or id |
| `--key` | none | API key every request must bring as `Authorization: Bearer <key>` (or `SAN_AI_BRIDGE_KEY`) |
| `--timeout` | `10m` | how long a request may wait for its answer (504 after) |
| `--sessions` | `%AppData%\san_ai_bridge\sessions.json` | the kept chats' file |
| `--temporary` | off | every request a Temporary chat, nothing kept |

## Connect a client

- base URL `http://127.0.0.1:7481/v1`
- model `chatgpt`, `gemini`, `claude` or `grok` (what `GET /v1/models`
  lists; another name is a 404 `model_not_found`)
- API key: anything, or the `--key` value when set

```sh
curl http://127.0.0.1:7481/v1/models
curl http://127.0.0.1:7481/v1/chat/completions -H 'Content-Type: application/json' \
  -d '{"model": "chatgpt", "messages": [{"role": "user", "content": "Reply with exactly OK"}]}'
curl -N http://127.0.0.1:7481/v1/chat/completions -H 'Content-Type: application/json' \
  -d '{"model": "chatgpt", "stream": true, "messages": [{"role": "user", "content": "Reply with exactly OK"}]}'
```

Hermes (or any agent) points a custom OpenAI-compatible provider at that
base URL with one of the four models.

## What it serves

- `GET /v1/models`, `GET /v1/models/<id>`, `POST /v1/chat/completions`,
  streamed (Server-Sent Events: the role at once, an SSE comment every 15 s
  while the chat works, the answer as one chunk, the end chunk, a usage
  chunk with `stream_options.include_usage`, `data: [DONE]`) or not.
- Messages with role system, developer, user, assistant (with `tool_calls`)
  or tool; content a string or parts. Text and `image_url` parts are used;
  other parts (audio, files) and fields it has no use for (`temperature`,
  `max_tokens`, `top_p`, ...) are taken and ignored.
- Images in: an `image_url` that is a `data:` URL (base64) or an http(s)
  link, png/jpeg/webp/gif up to 20 MB. Each is saved to a temp folder,
  attached to the chat, and removed once the request is answered. At most
  10 go with one ask (the newest). Images the chat makes do not come back.
- Tool calls, emulated (below). `usage` is counted roughly, a quarter of
  the characters.
- Errors in OpenAI's shape, `{"error": {"message", "type", "param",
  "code"}}`: 400 a bad body, 401 the key, 403 `refused` (the browser or
  site refuses: not signed in, a dialog waiting for San), 404 an unknown
  path or model, 405 a wrong method, 503 the san_remote_apps api or the browser
  not there, 504 no answer within `--timeout`, 500 anything else.

## Kept chats (sessions)

A client sends the whole conversation with every request. A browser chat
remembers its own turns, so the bridge sends each conversation to the chat
that already has its earlier turns, with only the new turn:

- The first request of a conversation starts a new kept chat with the whole
  conversation, each message labelled ([System], [User], ...).
- The bridge remembers that chat by a fingerprint of the conversation it
  holds, its answer included (role, text trimmed, tool calls with their ids
  and arguments, the call a tool result answers).
- A request whose messages start with a remembered conversation goes on in
  its chat and sends only what came after the last answer.
- Anything else starts a new kept chat with the whole conversation: a new
  conversation, a client that edited, rewrote or compressed its history (so
  the start no longer matches), a regenerated answer, another model.
- Two conversations at once never mix: each chat only ever gets the turns
  of a conversation whose history is exactly what the chat holds.
- A kept chat deleted on the site is started again, with the whole
  conversation.
- The sessions file keeps the newest 200 chats and survives a restart.

`--temporary` instead asks every request in a Temporary chat (Private on
Grok, incognito on claude.ai) with the whole conversation, keeping nothing:
nothing stays in San's history, but every turn sends everything again.

## Tool calls

The web chats have no function calling for outside programs, so the bridge
emulates it: the chat is told the request's functions (with their JSON
schemas) and asked to answer a call as one JSON object in a code block. The
answer is read tolerantly; a broken call, or a refusal to use the functions,
is corrected once. Calls come back as OpenAI's `tool_calls` (`id`
`call_<random>`, `finish_reason` tool_calls); the client runs them and sends
the results as `tool` messages, which go to the chat as text. A kept chat is
told the full list once, then a short reminder each turn.

## Limits

- Slow: a browser chat takes seconds to minutes per answer.
- One request at a time per site (a browser chat answers one at a time);
  the next waits its turn, within its timeout. Different sites answer at
  once.
- Tool calls are emulated: the chat may still answer in plain text or call
  a tool it did not need.
- Kept chats stay in San's history on the site (delete them there);
  `san_ai_bridge sessions` lists their links.
- A client that changes its history every turn (a timestamp in the system
  prompt, compression) gets a new chat each turn, with everything sent again.
- A consent dialog on the site (Gemini's first image upload) refuses the
  ask with its text until San presses it once himself.

## As a Go package

```go
sessions, err := san_ai_bridge.OpenSessions(path, 0) // "" = in memory
b := san_ai_bridge.NewBrowser(san_ai_bridge.BrowserConfig{
	Remote:   san_remote.NewClient(san_remote.DefaultURL, san_remote.WithBrowser("Chrome")),
	Sessions: sessions,
})
srv := san_ai_bridge.NewServer(b, san_ai_bridge.Config{Models: san_ai_bridge.Models, CheckModel: true}, log)
http.ListenAndServe("127.0.0.1:7481", srv)
```

Another answerer is a `Backend`:

```go
type Backend interface {
	Ask(ctx context.Context, req *Request) (*Answer, error)
}
```

The protocol pieces are exported for such backends and the tower:
`ParseRequest`, `ConversationPrompt` (method 1), `NewTurn` (method 2),
`PlanAsk`, `PromptWithTools`, `ReadToolAnswer`, `SaveImages`, `AskImages`.
