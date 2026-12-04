// Command san_ai_bridge serves an OpenAI-compatible chat API whose answers
// come from the browser chats (ChatGPT, Gemini, Claude on claude.ai, Grok
// on grok.com) in San's Chrome, through a running san_remote_apps api: any
// OpenAI client (Hermes, the openai SDKs, curl) can use them as a model.
//
//	san_ai_bridge serve                      # http://127.0.0.1:7481/v1, kept chats
//	san_ai_bridge serve --temporary          # Temporary chats, nothing kept
//	san_ai_bridge sessions                   # the kept chats it remembers
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/san_remote_apps"

	bridge "github.com/wargasipil/san_ai_bridge"
)

var version = "dev"

// The defaults. Port 7481 is clear of San's tools: 7476 san_remote serve,
// 7477 the tower, 7478 san_remote_apps api, 7480 the tower's OpenAI API step.
const (
	defaultListen  = "127.0.0.1:7481"
	defaultTimeout = 10 * time.Minute
)

// listening, when set (tests), gets the address serve listens on.
var listening func(addr string)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := app(os.Stdout, os.Stderr).Run(ctx, os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "san_ai_bridge:", err)
		os.Exit(1)
	}
}

func app(out, logs io.Writer) *cli.Command {
	sessionsFlag := &cli.StringFlag{Name: "sessions", Usage: "the JSON file of the kept chats (default: <config folder>/san_ai_bridge/sessions.json)"}
	return &cli.Command{
		Name:    "san_ai_bridge",
		Usage:   "an OpenAI-compatible chat API answered by the browser chats (ChatGPT, Gemini, Claude, Grok) through san_remote",
		Version: version,
		Commands: []*cli.Command{
			{
				Name:  "serve",
				Usage: "serve the API at http://<listen>/v1 until Ctrl+C",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "listen", Value: defaultListen, Usage: "host:port to listen on; anything but loopback lets others on the network use the browser accounts"},
					&cli.StringFlag{Name: "remote", Value: san_remote_apps.DefaultURL, Usage: "the san_remote_apps api"},
					&cli.StringFlag{Name: "browser", Usage: "the attached browser's name or id (default: the only one attached)"},
					&cli.StringFlag{Name: "key", Usage: "API key every request must bring as Authorization: Bearer <key> (default: none)", Sources: cli.EnvVars("SAN_AI_BRIDGE_KEY")},
					&cli.DurationFlag{Name: "timeout", Value: defaultTimeout, Usage: "how long a request may wait for its answer"},
					sessionsFlag,
					&cli.BoolFlag{Name: "temporary", Usage: "ask every request in a Temporary chat with the whole conversation, keeping nothing in the sites' history"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error { return serve(ctx, cmd, logs) },
			},
			{
				Name:  "sessions",
				Usage: "print the kept chats the bridge remembers (site, link, messages, last answer), newest last",
				Flags: []cli.Flag{sessionsFlag},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					s, err := openSessions(cmd.String("sessions"))
					if err != nil {
						return err
					}
					enc := json.NewEncoder(out)
					enc.SetIndent("", "  ")
					list := s.List()
					if list == nil {
						list = []bridge.Session{}
					}
					return enc.Encode(list)
				},
			},
		},
	}
}

func openSessions(path string) (*bridge.Sessions, error) {
	if path == "" {
		p, err := bridge.DefaultSessionsPath()
		if err != nil {
			return nil, fmt.Errorf("no config folder for the sessions (%v): give --sessions", err)
		}
		path = p
	}
	return bridge.OpenSessions(path, 0)
}

// serve runs the bridge until ctx ends.
func serve(ctx context.Context, cmd *cli.Command, logs io.Writer) error {
	log := slog.New(slog.NewTextHandler(logs, nil))
	addr := cmd.String("listen")
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--listen %q: give host:port, such as %s", addr, defaultListen)
	}
	if cmd.Duration("timeout") <= 0 {
		return errors.New("--timeout: give a duration such as 10m")
	}
	temporary := cmd.Bool("temporary")
	var sessions *bridge.Sessions
	if !temporary {
		if sessions, err = openSessions(cmd.String("sessions")); err != nil {
			return err
		}
	}
	remote := san_remote_apps.NewClient(cmd.String("remote"), san_remote_apps.WithBrowser(cmd.String("browser")))
	b := bridge.NewBrowser(bridge.BrowserConfig{Remote: remote, Temporary: temporary, Sessions: sessions, Log: log})
	key := cmd.String("key")
	srv := bridge.NewServer(b, bridge.Config{
		Models: bridge.Models, Key: key, KeyHint: "give the key san_ai_bridge serve --key has",
		Timeout: cmd.Duration("timeout"), CheckModel: true,
	}, log)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mode := "kept chats, remembered in " + b.Sessions().Path()
	if temporary {
		mode = "Temporary chats, nothing kept"
	}
	log.Info("san_ai_bridge is serving", "url", "http://"+ln.Addr().String()+"/v1", "models", bridge.Models, "chats", mode, "remote", remote.URL(), "api_key", key != "")
	if !bridge.Loopback(host) {
		log.Warn("it listens beyond this computer: anyone on that network who reaches it uses the browser chats' accounts", "address", addr, "api_key", key != "")
	}
	if listening != nil {
		listening(ln.Addr().String())
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 30 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	log.Info("san_ai_bridge stops")
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shut); err != nil {
		_ = hs.Close()
	}
	return nil
}
