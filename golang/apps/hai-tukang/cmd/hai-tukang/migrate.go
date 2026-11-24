package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/pressly/goose/v3"
	"github.com/urfave/cli/v3"
	"github.com/wargasipil/hai-tukang/internal/db"
)

func migrateCommand() *cli.Command {
	return &cli.Command{
		Name:   "migrate",
		Usage:  "apply the database migrations (goose; alone, the same as migrate up)",
		Flags:  []cli.Flag{databaseFlag},
		Action: migrateUp,
		Commands: []*cli.Command{
			{Name: "up", Usage: "apply every pending migration", Action: migrateUp},
			{
				Name:  "down",
				Usage: "undo the last migration, or every one after --to; it drops what they made, data included",
				Flags: []cli.Flag{
					&cli.Int64Flag{Name: "to", Value: -1, Usage: "undo down to this version (0: all of them)"},
					&cli.BoolFlag{Name: "yes", Usage: "really undo: without it, only lists what would be undone"},
				},
				Action: migrateDown,
			},
			{Name: "status", Usage: "list the migrations and whether each is applied", Action: migrateStatus},
		},
	}
}

// withMigrations runs f with goose over the command's database.
func withMigrations(ctx context.Context, cmd *cli.Command, f func(*goose.Provider) error) error {
	gdb, err := openDatabase(ctx, cmd.String("database-url"))
	if err != nil {
		return err
	}
	defer db.Close(gdb)
	p, err := db.Migrations(gdb)
	if err != nil {
		return err
	}
	return f(p)
}

func migrateUp(ctx context.Context, cmd *cli.Command) error {
	return withMigrations(ctx, cmd, func(p *goose.Provider) error {
		results, err := p.Up(ctx)
		printResults(cmd.Root().Writer, results)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			version, err := p.GetDBVersion(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.Root().Writer, "nothing to apply: the database is at version %d\n", version)
		}
		return nil
	})
}

func migrateDown(ctx context.Context, cmd *cli.Command) error {
	out := cmd.Root().Writer
	return withMigrations(ctx, cmd, func(p *goose.Provider) error {
		current, err := p.GetDBVersion(ctx)
		if err != nil {
			return err
		}
		to := cmd.Int64("to")
		if to < 0 {
			// One step: down to the applied migration before the current one.
			to = 0
			for _, s := range p.ListSources() {
				if s.Version < current {
					to = s.Version
				}
			}
		}
		var undo []string
		for _, s := range slices.Backward(p.ListSources()) {
			if s.Version > to && s.Version <= current {
				undo = append(undo, s.Path)
			}
		}
		if len(undo) == 0 {
			fmt.Fprintf(out, "nothing to undo: the database is at version %d\n", current)
			return nil
		}
		if !cmd.Bool("yes") {
			fmt.Fprintln(out, "would undo, dropping what they made (data included):")
			for _, path := range undo {
				fmt.Fprintln(out, "  "+path)
			}
			return errors.New("nothing undone: run again with --yes")
		}
		results, err := p.DownTo(ctx, to)
		printResults(out, results)
		return err
	})
}

func migrateStatus(ctx context.Context, cmd *cli.Command) error {
	out := cmd.Root().Writer
	return withMigrations(ctx, cmd, func(p *goose.Provider) error {
		statuses, err := p.Status(ctx)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			when := "pending         "
			if s.State == goose.StateApplied {
				when = s.AppliedAt.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(out, "%s  %s\n", when, s.Source.Path)
		}
		return nil
	})
}

func printResults(out io.Writer, results []*goose.MigrationResult) {
	for _, r := range results {
		state := "applied"
		if r.Direction == "down" {
			state = "undone "
		}
		if r.Error != nil {
			state = "FAILED "
		}
		fmt.Fprintf(out, "%s  %s (%s)\n", state, r.Source.Path, r.Duration.Round(1e6))
	}
}
