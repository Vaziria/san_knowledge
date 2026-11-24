package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/hai-tukang/internal/accounts"
	"github.com/wargasipil/hai-tukang/internal/db"
	"golang.org/x/term"
)

func adminCommand() *cli.Command {
	return &cli.Command{
		Name:  "admin",
		Usage: "admin accounts",
		Commands: []*cli.Command{{
			Name:  "create",
			Usage: "make an admin, the only way there is; asks for the password twice",
			Flags: []cli.Flag{
				databaseFlag,
				&cli.StringFlag{Name: "name", Usage: "full name, 2 to 80 characters", Required: true},
				&cli.StringFlag{Name: "phone", Usage: "Indonesian phone number on WhatsApp (08... or +62...)", Required: true},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				gdb, err := openDatabase(ctx, cmd.String("database-url"))
				if err != nil {
					return err
				}
				defer db.Close(gdb)
				p, err := db.Migrations(gdb)
				if err != nil {
					return err
				}
				if pending, err := p.HasPending(ctx); err != nil || pending {
					return errors.Join(err, errors.New("the database has migrations to apply: run hai-tukang migrate first"))
				}
				// Making an admin needs no codes: the command line is trusted.
				admins := accounts.NewService(accounts.NewPostgresStore(gdb), nil)
				return createAdmin(ctx, admins, cmd.String("name"), cmd.String("phone"), cmd.Root().Reader, cmd.Root().Writer)
			},
		}},
	}
}

type adminCreator interface {
	CreateAdmin(ctx context.Context, fullName, phone, password string) (accounts.Account, error)
}

// createAdmin makes an admin. The password is asked for twice: hidden when
// typed at a terminal, else read as two lines from in.
func createAdmin(ctx context.Context, admins adminCreator, name, phone string, in io.Reader, out io.Writer) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(phone) == "" {
		return errors.New("an admin needs --name and --phone")
	}
	passwords := passwordReader{in: in, out: out, lines: bufio.NewReader(in)}
	password, err := passwords.read("Password (at least 8 characters): ")
	if err != nil {
		return err
	}
	again, err := passwords.read("Password again: ")
	if err != nil {
		return err
	}
	if password != again {
		return errors.New("the passwords differ; nothing was made")
	}
	admin, err := admins.CreateAdmin(ctx, name, phone, password)
	if err != nil {
		return fmt.Errorf("create admin: %w", err)
	}
	fmt.Fprintf(out, "Admin %s (%s) made. Sign in on the usual page; each sign-in needs a WhatsApp code.\n", admin.FullName, admin.Phone)
	return nil
}

type passwordReader struct {
	in    io.Reader
	out   io.Writer
	lines *bufio.Reader
}

func (r passwordReader) read(prompt string) (string, error) {
	fmt.Fprint(r.out, prompt)
	if f, ok := r.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		password, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(r.out)
		return string(password), err
	}
	line, err := r.lines.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", errors.New("no password given")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
