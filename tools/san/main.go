// Command san is San Knowledge's repo-level tool: the heavy browser e2e
// suites, run on this machine or wholly on another PC over SSH as the
// gitignored development.yaml at the repo root says, and San Tower's
// releases, built and published from this computer. The design is
// docs/readme.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/urfave/cli/v3"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args, os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}

// codeError carries an exit code out of a command's action.
type codeError struct {
	code int
	err  error
}

func (e *codeError) Error() string {
	if e.err == nil {
		return ""
	}

	return e.err.Error()
}

// run is the CLI, returning the exit code: 0 all good, 1 a suite failed, a
// run stopped or a release failed, 2 usage, configuration or a release that
// must not start, 69 the e2e PC is unreachable.
func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	app := &cli.Command{
		Name:            "san",
		Usage:           "San Knowledge's repo tool",
		Writer:          out,
		ErrWriter:       errOut,
		HideHelpCommand: true,
		ExitErrHandler:  func(context.Context, *cli.Command, error) {},
		Commands: []*cli.Command{{
			Name:            "test",
			Usage:           "run tests",
			HideHelpCommand: true,
			Commands: []*cli.Command{{
				Name: "e2e",
				Usage: "the heavy browser e2e suites, on this machine or on the e2e PC " +
					"(development.yaml at the repo root)",
				HideHelpCommand: true,
				Commands: []*cli.Command{
					{
						Name:  "list",
						Usage: "the suites, and where a run goes",
						Action: func(_ context.Context, _ *cli.Command) error {
							_, cfg, err := setup()
							if err != nil {
								return err
							}

							printList(out, cfg)

							return nil
						},
					},
					{
						Name:      "run",
						Usage:     "run the suites (all, or the ones named); the report lands in .san/e2e_report/<run>/",
						ArgsUsage: "[suite ...]",
						Flags: []cli.Flag{
							&cli.BoolFlag{Name: "local", Usage: "run here this time, whatever development.yaml says"},
							&cli.BoolFlag{Name: "dry-run", Usage: "say what would run, where, and what would be sent; run nothing"},
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							root, cfg, err := setup()
							if err != nil {
								return err
							}

							code, err := runE2E(ctx, root, cfg, runOptions{
								Local:  cmd.Bool("local"),
								DryRun: cmd.Bool("dry-run"),
								Names:  cmd.Args().Slice(),
							}, out)
							if code != 0 || err != nil {
								return &codeError{code: code, err: err}
							}

							return nil
						},
					},
					{
						Name: "follow",
						Usage: "pick up a run on the e2e PC that san here no longer follows: its log until it ends, " +
							"then its report (Ctrl+C detaches)",
						ArgsUsage: "<run>",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							if cmd.Args().Len() != 1 {
								return &codeError{code: 2, err: errors.New("follow takes one run id, as run printed it")}
							}

							root, cfg, err := setup()
							if err != nil {
								return err
							}

							code, err := followRun(ctx, root, cfg, cmd.Args().First(), out)
							if code != 0 || err != nil {
								return &codeError{code: code, err: err}
							}

							return nil
						},
					},
				},
			}},
		}, {
			Name: "release",
			Usage: "build San Tower and the San Remote extension for a new version tag from GitHub's main, " +
				"package and check them into .san/release/<tag>/ and tag the commit here; --publish then " +
				"pushes the tag and makes the GitHub release from those files",
			ArgsUsage: "<tag>",
			Flags: []cli.Flag{
				&cli.BoolFlag{Name: "publish", Usage: "push the tag and make the GitHub release from the files a build left"},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.Args().Len() != 1 {
					return &codeError{code: 2, err: errors.New("release takes one tag, such as v1.10.0")}
				}

				root, err := findRoot()
				if err != nil {
					return &codeError{code: 2, err: err}
				}

				r, err := newReleaser(root, out)
				if err != nil {
					return &codeError{code: 2, err: err}
				}

				if cmd.Bool("publish") {
					err = r.publish(ctx, cmd.Args().First())
				} else {
					err = r.build(ctx, cmd.Args().First())
				}

				if err != nil {
					return &codeError{code: releaseCode(err), err: err}
				}

				return nil
			},
		}},
	}

	err := app.Run(ctx, args)
	if err == nil {
		return 0
	}

	var ce *codeError
	if errors.As(err, &ce) {
		if ce.err != nil {
			fmt.Fprintf(errOut, "san: %v\n", ce.err)
		}

		if ce.code == 0 {
			return 1
		}

		return ce.code
	}

	fmt.Fprintf(errOut, "san: %v\n", err)

	return 2
}

// setup finds the repo and reads development.yaml. Its errors exit 2.
func setup() (string, devConfig, error) {
	root, err := findRoot()
	if err != nil {
		return "", devConfig{}, &codeError{code: 2, err: err}
	}

	cfg, err := loadConfig(root)
	if err != nil {
		return "", devConfig{}, &codeError{code: 2, err: err}
	}

	return root, cfg, nil
}

// findRoot is the San Knowledge checkout: $SAN_KNOWLEDGE_ROOT when set, else
// the nearest folder from the working directory up that holds
// tools/san/go.mod, else the one above the executable's folder (bin/san.exe).
func findRoot() (string, error) {
	if r := os.Getenv("SAN_KNOWLEDGE_ROOT"); r != "" {
		return filepath.Abs(r)
	}

	isRoot := func(d string) bool {
		_, err := os.Stat(filepath.Join(d, "tools", "san", "go.mod"))

		return err == nil
	}

	wd, err := os.Getwd()
	if err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			if isRoot(d) {
				return d, nil
			}

			if filepath.Dir(d) == d {
				break
			}
		}
	}

	exe, err := os.Executable()
	if err == nil {
		d := filepath.Dir(filepath.Dir(exe))
		if isRoot(d) {
			return d, nil
		}
	}

	return "", errors.New("not in a San Knowledge checkout (no tools/san/go.mod here or above); " +
		"run from the repo, or set SAN_KNOWLEDGE_ROOT")
}
