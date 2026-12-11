package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// exitUnreachable is san's exit code when the e2e PC cannot be used (its SSH
// dial, its login or its docker failed) and nothing ran, there or here: a run
// never falls back to this machine. 69 is sysexits.h's EX_UNAVAILABLE.
const exitUnreachable = 69

// dialTimeout bounds the TCP dial, and again the SSH handshake with its login.
var dialTimeout = 10 * time.Second

// unreachable is the e2e PC that could not be used: one line, exit 69.
type unreachable struct {
	Where  string
	Reason string
}

func (e *unreachable) Error() string {
	return fmt.Sprintf("the e2e PC %s is not reachable: %s. Nothing ran; --local runs here", e.Where, e.Reason)
}

// remote is one SSH connection to the e2e PC.
type remote struct {
	addr string
	conf *ssh.ClientConfig
	c    *ssh.Client
}

// dialRemote logs in with the password from development.yaml and checks the
// host key (knownKeys).
func dialRemote(root string, p sshPlace, out io.Writer) (*remote, error) {
	cb, err := knownKeys(root, p.Addr(), out)
	if err != nil {
		return nil, err
	}

	r := &remote{addr: p.Addr(), conf: &ssh.ClientConfig{
		User:            p.User,
		Auth:            []ssh.AuthMethod{ssh.Password(string(p.Password))},
		HostKeyCallback: cb,
		Timeout:         dialTimeout,
	}}

	err = r.dial()
	if err != nil {
		return nil, &unreachable{Where: p.String(), Reason: dialReason(err)}
	}

	return r, nil
}

func (r *remote) dial() error {
	conn, err := net.DialTimeout("tcp", r.addr, dialTimeout)
	if err != nil {
		return err
	}

	// The handshake and the login get the same bound; ssh.Dial bounds only
	// the TCP dial.
	err = conn.SetDeadline(time.Now().Add(dialTimeout))
	if err != nil {
		_ = conn.Close()

		return err
	}

	cc, chans, reqs, err := ssh.NewClientConn(conn, r.addr, r.conf)
	if err != nil {
		_ = conn.Close()

		return err
	}

	err = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = cc.Close()

		return err
	}

	r.c = ssh.NewClient(cc, chans, reqs)

	return nil
}

// redial replaces a dropped connection.
func (r *remote) redial() error {
	r.close()

	return r.dial()
}

// dialReason is a failed dial or login in a few words.
func dialReason(err error) string {
	msg := err.Error()

	var ne net.Error

	timeout := errors.As(err, &ne) && ne.Timeout() || strings.Contains(msg, "i/o timeout")

	switch {
	case strings.Contains(msg, "unable to authenticate"):
		return "the login was refused (e2e_test.ssh.user and password in development.yaml)"
	case strings.Contains(msg, "the host key of"):
		_, rest, _ := strings.Cut(msg, "the host key of")

		return "the host key of" + rest
	case timeout && strings.Contains(msg, "handshake"):
		return fmt.Sprintf("it took the connection but its SSH did not answer within %s", dialTimeout)
	case timeout:
		return fmt.Sprintf("no answer within %s", dialTimeout)
	}

	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		msg = oe.Err.Error()
	}

	msg = strings.TrimPrefix(strings.TrimPrefix(msg, "connectex: "), "connect: ")
	if strings.Contains(msg, "actively refused") || strings.Contains(strings.ToLower(msg), "connection refused") {
		msg = "connection refused (nothing answers SSH on that port)"
	}

	return clip(strings.TrimSuffix(msg, "."), 200)
}

func (r *remote) close() {
	if r.c != nil {
		_ = r.c.Close()
		r.c = nil
	}
}

// run runs one shell command there; its stderr comes back in the error.
func (r *remote) run(cmd string, stdin io.Reader, stdout io.Writer) error {
	if r.c == nil {
		return errors.New("not connected")
	}

	s, err := r.c.NewSession()
	if err != nil {
		return err
	}

	defer func() { _ = s.Close() }()

	var stderr bytes.Buffer

	s.Stdin = stdin
	s.Stdout = stdout
	s.Stderr = &stderr

	err = s.Run(cmd)
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%w: %s", err, clip(msg, 600))
		}

		return err
	}

	return nil
}

// output runs one command and returns its stdout.
func (r *remote) output(cmd string) (string, error) {
	var b bytes.Buffer

	err := r.run(cmd, nil, &b)

	return b.String(), err
}

// dockerCheck asks the PC's docker for its server version, before anything
// is sent.
const dockerCheck = "timeout 20 docker info --format '{{.ServerVersion}}'"

func dockerReason(user string, err error) string {
	if err == nil {
		return fmt.Sprintf("docker there answered %s with no server version", user)
	}

	line := strings.Split(err.Error(), "\n")[0]

	for _, l := range strings.Split(err.Error(), "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "permission") || strings.Contains(low, "denied") ||
			strings.Contains(low, "cannot") || strings.Contains(low, "not found") {
			line = l

			break
		}
	}

	why := fmt.Sprintf("docker does not answer there for %s (%s)", user, clip(strings.TrimSpace(line), 200))
	if strings.Contains(strings.ToLower(line), "permission denied") {
		why += "; the one-time step there: sudo usermod -aG docker " + user
	}

	return why
}

// knownKeys checks the PC's host key against ~/.ssh/known_hosts and
// .san/known_hosts in the repo (gitignored). An unknown host is trusted on
// first contact and written to .san/known_hosts; a key that CHANGED is
// refused.
func knownKeys(root, addr string, out io.Writer) (ssh.HostKeyCallback, error) {
	own := filepath.Join(root, ".san", "known_hosts")

	var files []string

	home, err := os.UserHomeDir()
	if err == nil {
		files = append(files, filepath.Join(home, ".ssh", "known_hosts"))
	}

	files = append(files, own)

	var existing []string

	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			existing = append(existing, f)
		}
	}

	if len(existing) == 0 {
		err = os.MkdirAll(filepath.Dir(own), 0o755)
		if err != nil {
			return nil, err
		}

		err = os.WriteFile(own, nil, 0o600)
		if err != nil {
			return nil, err
		}

		existing = []string{own}
	}

	known, err := knownhosts.New(existing...)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", strings.Join(existing, ", "), err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := known(hostname, remote, key)
		if err == nil {
			return nil
		}

		var ke *knownhosts.KeyError
		if !errors.As(err, &ke) {
			return err
		}

		if len(ke.Want) > 0 {
			return fmt.Errorf("the host key of %s CHANGED (now %s %s), refusing; if the PC was reinstalled, "+
				"remove its old line from %s", addr, key.Type(), ssh.FingerprintSHA256(key), ke.Want[0].Filename)
		}

		err = appendLine(own, knownhosts.Line([]string{knownhosts.Normalize(addr)}, key))
		if err != nil {
			return err
		}

		fmt.Fprintf(out, "→ first contact with %s: trusting its key %s %s (kept in .san/known_hosts)\n",
			addr, key.Type(), ssh.FingerprintSHA256(key))

		return nil
	}, nil
}

func appendLine(path, line string) error {
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintln(f, line)
	if err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

// clip shortens s to n bytes.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "…"
}
