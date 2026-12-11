package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// configName is the machine's own settings file at the repo root. It is
// gitignored (it holds the e2e PC's password); development.example.yaml is
// the committed template.
const configName = "development.yaml"

// The defaults of development.yaml's e2e_test section.
const (
	defaultPort       = 22
	defaultDisplay    = ":0"
	defaultDir        = "san_knowledge_e2e"
	defaultSharedLock = "warehouse_revamp_e2e/run.lock"
)

// secret is the e2e PC's password. It prints as *** in every fmt verb and in
// JSON, so no log line, error or dump can show it; only the SSH login reads
// the string itself.
type secret string

func (secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "***") }

func (secret) MarshalJSON() ([]byte, error) { return []byte(`"***"`), nil }

// devConfig is development.yaml. A missing file is the zero devConfig: every
// suite runs on this machine.
type devConfig struct {
	E2E e2eConfig `yaml:"e2e_test"`

	// file is the path it was read from; "" when there is no file.
	file string
}

type e2eConfig struct {
	// Type is "ssh" (the suites run on the e2e PC) or "local" (here).
	Type string `yaml:"type"`
	// Headless false opens the browsers on the screen of the machine that
	// runs them (the e2e PC's desktop for ssh). Default true.
	Headless *bool `yaml:"headless"`

	SSH sshPlace `yaml:"ssh"`
	// Local holds nothing yet; it is allowed so the file can mirror
	// warehouse_revamp's shape.
	Local map[string]any `yaml:"local"`
}

// sshPlace is the e2e PC.
type sshPlace struct {
	Host     string `yaml:"host"`
	User     string `yaml:"user"`
	Password secret `yaml:"password"`
	Port     int    `yaml:"port"`
	// Display is the PC's X display for headless: false.
	Display string `yaml:"display"`
	// Dir is the folder under the user's home that San Knowledge's runs use.
	Dir string `yaml:"dir"`
	// SharedLock is the flock file, under the user's home, that every e2e
	// run on that PC holds: warehouse_revamp's, so the two never overlap.
	SharedLock string `yaml:"shared_lock"`
}

// Addr is host:port.
func (p sshPlace) Addr() string {
	return fmt.Sprintf("%s:%d", p.Host, p.Port)
}

// String is user@host:port, the way messages name the PC.
func (p sshPlace) String() string {
	return p.User + "@" + p.Addr()
}

// Remote reports whether the suites go to the e2e PC.
func (c devConfig) Remote() bool {
	return c.E2E.Type == "ssh"
}

// Headed reports whether the browsers should show (headless: false).
func (c devConfig) Headed() bool {
	return c.E2E.Headless != nil && !*c.E2E.Headless
}

// Where names where a run goes, for list and --dry-run.
func (c devConfig) Where() string {
	if c.Remote() {
		return "the e2e PC " + c.E2E.SSH.String()
	}

	return "this machine"
}

// configError is a development.yaml that cannot be used. Its text names keys
// and line numbers, never a value from the file: one of them is the password,
// and it may sit under the wrong key.
type configError struct {
	File string
	What string
}

func (e *configError) Error() string {
	return e.File + ": " + e.What
}

// loadConfig reads root/development.yaml, or $SAN_DEVCONFIG when set (a test
// or a second configuration). No file means everything runs here.
func loadConfig(root string) (devConfig, error) {
	path := os.Getenv("SAN_DEVCONFIG")
	if path == "" {
		path = filepath.Join(root, configName)
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && os.Getenv("SAN_DEVCONFIG") == "" {
		cfg := devConfig{}
		cfg.E2E.Type = "local"

		return cfg, nil
	}

	if err != nil {
		return devConfig{}, &configError{File: path, What: "cannot read it: " + plainErr(err)}
	}

	return parseConfig(path, data)
}

// parseConfig decodes and checks the file. Unknown keys are refused, so a
// typo does not silently fall back to a default.
func parseConfig(path string, data []byte) (devConfig, error) {
	var cfg devConfig

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	err := dec.Decode(&cfg)
	if err != nil && !errors.Is(err, io.EOF) {
		return devConfig{}, &configError{File: path, What: yamlProblem(err)}
	}

	cfg.file = path

	err = cfg.check()
	if err != nil {
		return devConfig{}, &configError{File: path, What: err.Error()}
	}

	return cfg, nil
}

var safeRel = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

var displayRe = regexp.MustCompile(`^:[0-9]+$`)

// check fills the defaults and refuses what cannot work.
func (c *devConfig) check() error {
	e := &c.E2E

	switch e.Type {
	case "":
		e.Type = "local"
	case "local", "ssh":
	default:
		return errors.New("e2e_test.type: want ssh or local")
	}

	if e.Headless == nil {
		t := true
		e.Headless = &t
	}

	p := &e.SSH
	if p.Port == 0 {
		p.Port = defaultPort
	}

	if p.Display == "" {
		p.Display = defaultDisplay
	}

	if p.Dir == "" {
		p.Dir = defaultDir
	}

	if p.SharedLock == "" {
		p.SharedLock = defaultSharedLock
	}

	if p.Port < 1 || p.Port > 65535 {
		return errors.New("e2e_test.ssh.port: want 1 to 65535")
	}

	if !displayRe.MatchString(p.Display) {
		return errors.New(`e2e_test.ssh.display: want an X display such as ":0"`)
	}

	for key, v := range map[string]string{"dir": p.Dir, "shared_lock": p.SharedLock} {
		if !safeRel.MatchString(v) || strings.Contains("/"+v+"/", "/../") {
			return fmt.Errorf("e2e_test.ssh.%s: want a plain path under the user's home (letters, digits, . _ - and /)",
				key)
		}
	}

	if e.Type != "ssh" {
		return nil
	}

	for _, k := range []struct {
		name  string
		empty bool
	}{
		{"host", p.Host == ""},
		{"user", p.User == ""},
		{"password", p.Password == ""},
	} {
		if k.empty {
			return fmt.Errorf("e2e_test.ssh.%s is empty: type ssh needs host, user and password", k.name)
		}
	}

	return nil
}

var (
	backquoted = regexp.MustCompile("`[^`]*`")
	fieldRe    = regexp.MustCompile(`field (\S+) not found in type \S+`)
	keyLike    = regexp.MustCompile(`^[a-z_]{1,24}$`)
)

// yamlProblem is a YAML error without any value from the file: yaml.v3 quotes
// a scalar it cannot convert (`cannot unmarshal !!str `+"`x`"+` into int`),
// and that scalar could be the password.
func yamlProblem(err error) string {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	msg = strings.TrimPrefix(msg, "unmarshal errors:\n")
	msg = backquoted.ReplaceAllString(msg, "(a value)")
	msg = fieldRe.ReplaceAllStringFunc(msg, func(m string) string {
		// A key is named only when it looks like one (a typo such as
		// "pasword"); anything else could be the password itself.
		k := fieldRe.FindStringSubmatch(m)[1]
		if keyLike.MatchString(k) {
			return "unknown key " + k
		}

		return "an unknown key"
	})

	var lines []string

	for _, l := range strings.Split(msg, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}

	return "not valid: " + strings.Join(lines, "; ")
}

// plainErr is an OS error without the Go wrapping noise.
func plainErr(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}

	return err.Error()
}
