package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/wargasipil/san_piano/server"
)

// defaultDir is where songs are saved unless -dir says otherwise (the user,
// 2026-12-06: "2a", a folder on disk such as D:/music/san_piano).
const defaultDir = "D:/music/san_piano"

// runServe runs "san_piano serve": the page that writes what is played as a
// score, until Ctrl+C.
func runServe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("san_piano serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		listen    = fs.String("listen", "127.0.0.1:7490", "address for the page; 127.0.0.1 keeps it on this PC")
		dir       = fs.String("dir", defaultDir, "folder the songs are saved in (created when missing)")
		device    = fs.String("device", "", "MIDI input to listen to: its number from 'san_piano device list', or part of its name (default: the first)")
		open      = fs.Bool("open", true, "open the page in the browser")
		testInput = fs.Bool("test-input", false, "accept POST /api/test/midi, a MIDI message played as if by the piano (for tests)")
	)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: san_piano serve [-listen <host:port>] [-dir <folder>] [-device <number | name>] [-open=false]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return fmt.Errorf("serve: unexpected %q", fs.Arg(0))
	}

	srv, err := server.New(server.Config{
		Dir:       *dir,
		Device:    *device,
		TestInput: *testInput,
		Logf:      func(format string, a ...any) { fmt.Fprintf(stderr, "== "+format+"\n", a...) },
	})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("serve: %w (is San Piano already running? then open http://%s)", err, *listen)
	}
	url := "http://" + ln.Addr().String()
	fmt.Fprintf(stderr, "== San Piano on %s, songs in %s; Ctrl+C to stop\n", url, *dir)

	go srv.Run(ctx)
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		// The page's event stream never goes idle, so don't wait long.
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if hs.Shutdown(stop) != nil {
			hs.Close()
		}
	}()
	if *open {
		openBrowser(url)
	}
	if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// openBrowser opens url in the default browser, without waiting for it.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}
