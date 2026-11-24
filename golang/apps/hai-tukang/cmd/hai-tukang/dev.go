package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/hai-tukang/internal/db"
)

// devDatabaseURL is docker-compose.yml's database, with its development
// password.
const devDatabaseURL = "postgres://hai_tukang:hai_tukang_dev@127.0.0.1:5434/hai_tukang?sslmode=disable"

func devCommand() *cli.Command {
	return &cli.Command{
		Name:  "dev",
		Usage: "work on Hai Tukang locally",
		Commands: []*cli.Command{{
			Name:  "run",
			Usage: "run the API and the frontend's Vite dev server together; Ctrl+C stops both",
			Flags: []cli.Flag{
				&cli.StringFlag{
					Name:    "database-url",
					Value:   devDatabaseURL,
					Usage:   "the PostgreSQL database (default: docker-compose.yml's; start it with docker compose up -d)",
					Sources: cli.EnvVars("DATABASE_URL"),
				},
				listenFlag, pushContactFlag, googleClientIDFlag, photosDirFlag,
				&cli.StringFlag{Name: "frontend", Usage: "the frontend's folder (default: typescripts/hai-tukang, looked for from the current folder up)"},
			},
			Action: runDev,
		}},
	}
}

func runDev(ctx context.Context, cmd *cli.Command) error {
	dir := cmd.String("frontend")
	if dir == "" {
		var err error
		if dir, err = findFrontend(); err != nil {
			return err
		}
	}
	gdb, err := openMigrated(ctx, cmd.String("database-url"))
	if err != nil {
		return err
	}
	defer db.Close(gdb)
	// Listen first, so a busy port fails before Vite starts.
	ln, err := net.Listen("tcp", cmd.String("listen"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); errors.Is(err, fs.ErrNotExist) {
		log.Printf("installing the frontend's packages in %s", dir)
		npm := exec.CommandContext(ctx, "npm", "ci", "--no-audit", "--no-fund")
		npm.Dir, npm.Stdout, npm.Stderr = dir, os.Stderr, os.Stderr
		if err := npm.Run(); err != nil {
			ln.Close()
			return fmt.Errorf("npm ci in %s: %w", dir, err)
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	log.Print("open the app at Vite's address below; a frontend change reloads by itself, a Go change needs a restart")
	errc := make(chan error, 2)
	go func() {
		errc <- serve(ctx, gdb, ln, serverOptions{
			pushContact: cmd.String("push-contact"), googleClientID: cmd.String("google-client-id"), photosDir: cmd.String("photos-dir"),
		})
	}()
	go func() { errc <- runVite(ctx, dir, "http://"+ln.Addr().String()) }()
	// When either stops, stop the other.
	err = <-errc
	cancel()
	return errors.Join(err, <-errc)
}

// runVite runs the frontend's Vite dev server until ctx ends, with its
// proxy pointed at the API (HAI_TUKANG_API, read in vite.config.ts). Vite
// runs under node directly, not through npm, so stopping it stops the
// server itself instead of leaving it behind npm or cmd.exe.
func runVite(ctx context.Context, dir, apiURL string) error {
	// 127.0.0.1 like the API: "localhost" can resolve to ::1 only.
	c := exec.CommandContext(ctx, "node", filepath.Join("node_modules", "vite", "bin", "vite.js"), "--host", "127.0.0.1")
	c.Dir = dir
	c.Env = append(os.Environ(), "HAI_TUKANG_API="+apiURL)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.WaitDelay = 5 * time.Second
	err := c.Run()
	if ctx.Err() != nil {
		return nil // stopped with the API, or by Ctrl+C
	}
	if err != nil {
		return fmt.Errorf("vite: %w", err)
	}
	return errors.New("vite stopped")
}

// findFrontend is typescripts/hai-tukang in the current folder or above it.
func findFrontend() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, "typescripts", "hai-tukang")
		if _, err := os.Stat(filepath.Join(p, "package.json")); err == nil {
			return p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("typescripts/hai-tukang is not in this folder or above it: run from the repository, or pass --frontend")
		}
		dir = parent
	}
}
