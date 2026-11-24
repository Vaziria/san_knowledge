// Command hai-tukang is the Hai Tukang API and its tools:
//
//	hai-tukang serve                    the API (applies pending migrations first)
//	hai-tukang migrate [up|down|status] the database migrations (goose)
//	hai-tukang admin create --name "Full Name" --phone 08...
//	hai-tukang dev run                  the API and the frontend's Vite dev server together
//
// Each takes the database from --database-url or DATABASE_URL; dev run
// defaults to docker-compose.yml's.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/hai-tukang/internal/db"
	"gorm.io/gorm"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := root(os.Stdin, os.Stdout).Run(ctx, os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "hai-tukang: %v\n", err)
		os.Exit(1)
	}
}

func root(in io.Reader, out io.Writer) *cli.Command {
	return &cli.Command{
		Name:     "hai-tukang",
		Usage:    "the Hai Tukang API, its database migrations and its admins",
		Reader:   in,
		Writer:   out,
		Commands: []*cli.Command{serveCommand(), migrateCommand(), adminCommand(), devCommand()},
	}
}

// databaseFlag is the database every command but dev run needs.
var databaseFlag = &cli.StringFlag{
	Name:     "database-url",
	Usage:    "the PostgreSQL database, e.g. postgres://user:password@127.0.0.1:5434/hai_tukang?sslmode=disable",
	Sources:  cli.EnvVars("DATABASE_URL"),
	Required: true,
}

// openDatabase connects within 30 seconds. An empty url is refused: the
// driver would go to a default server instead. (A required flag on a
// parent command, like migrate's, is not checked for its subcommands.)
func openDatabase(ctx context.Context, url string) (*gorm.DB, error) {
	if strings.TrimSpace(url) == "" {
		return nil, errors.New("no database: set --database-url or DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return db.Open(ctx, url)
}
