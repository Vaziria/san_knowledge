// Command san_remote_apps is San Remote Apps on the command line: the
// browser bridge's commands (serve, browsers, tabs, exec, open, navigate,
// close, focus, screenshot, mcp; github.com/wargasipil/san_remote/cli) and
// the sites' (threads, x, facebook, vidara, medium, linkedin, tiktok,
// youtube, instagram, telegram, shopee, gmaps, trends, chatgpt, gemini,
// grok, claude), plus `api`, the site services over Connect for other
// programs such as the tower. `san_remote_apps mcp` gives Claude the
// bridge's remote_* tools and the sites' tools.
//
//	san_remote_apps serve
//	san_remote_apps threads post --file thread.md
//	san_remote_apps x scheduled
//	san_remote_apps mcp
//	san_remote_apps api
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/urfave/cli/v3"

	"github.com/wargasipil/san_remote/cli/commands"
	bridgemcp "github.com/wargasipil/san_remote/cli/mcp"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"

	"github.com/wargasipil/san_remote_apps/internal/mcp"
)

// version is stamped at build time.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := root(os.Stdin, os.Stdout).Run(ctx, os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "san_remote_apps: %v\n", err)
		os.Exit(1)
	}
}

func root(in io.Reader, out io.Writer) *cli.Command {
	bridge := commands.Commands(commands.Options{Version: version, MCPTools: siteTools})
	return &cli.Command{
		Name:    "san_remote_apps",
		Usage:   "post, schedule and read on your sites through your own browser, over the San Remote bridge",
		Version: version,
		Reader:  in,
		Writer:  out,
		Flags:   commands.Flags(),
		Commands: append(bridge,
			threadsCommand(), vidaraCommand(), facebookCommand(), xCommand(),
			mediumCommand(), linkedinCommand(), tiktokCommand(), youtubeCommand(), instagramCommand(), telegramCommand(), shopeeCommand(), gmapsCommand(), trendsCommand(), chatgptCommand(), geminiCommand(), grokCommand(), claudeCommand(), apiCommand(),
		),
	}
}

// siteTools are the sites' MCP tools, after the bridge's remote_* ones.
// Their steps go to stderr, which Claude Code keeps in its MCP log; stdout
// carries only JSON-RPC.
func siteTools(cmd *cli.Command) []bridgemcp.Tools {
	s := &mcp.Sites{
		Threads: threadsService(cmd), Vidara: vidaraService(cmd), Facebook: facebookService(cmd), X: xService(cmd),
		Medium: mediumService(cmd), LinkedIn: linkedinService(cmd), TikTok: tiktokService(cmd), YouTube: youtubeService(cmd), Instagram: instagramService(cmd), ChatGPT: chatgptService(cmd),
		Gemini: geminiService(cmd), Grok: grokService(cmd), Claude: claudeService(cmd), Telegram: telegramService(cmd), Shopee: shopeeService(cmd), GoogleMaps: gmapsService(cmd), Trends: trendsService(cmd),
	}
	return []bridgemcp.Tools{s.Tools()}
}

// client calls serve, at the root's --server.
func client(cmd *cli.Command) remotev1connect.RemoteServiceClient { return commands.Client(cmd) }

// clientError says plainly when serve is not running.
func clientError(cmd *cli.Command, err error) error { return commands.ClientError(cmd, err) }

// clip cuts s to n characters, the last one an ellipsis.
func clip(s string, n int) string { return commands.Clip(s, n) }
