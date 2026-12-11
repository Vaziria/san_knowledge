package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPassword = "TopSecret-123"

func TestSecretNeverPrints(t *testing.T) {
	p := sshPlace{Host: "h", User: "u", Password: testPassword, Port: 22}
	cfg := devConfig{E2E: e2eConfig{Type: "ssh", SSH: p}}

	for _, s := range []string{
		fmt.Sprint(p.Password), fmt.Sprintf("%v %s %q %x %+v %#v", p.Password, p.Password, p.Password, p.Password, p, p),
		fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg), p.String(), cfg.Where(),
	} {
		if strings.Contains(s, testPassword) {
			t.Fatalf("the password printed: %s", s)
		}
	}

	b, err := json.Marshal(cfg.E2E)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(b), testPassword) {
		t.Fatalf("the password in JSON: %s", b)
	}

	if string(p.Password) != testPassword {
		t.Fatal("the string itself must still be the password, for the login")
	}
}

func TestParseConfigDefaults(t *testing.T) {
	cfg, err := parseConfig("development.yaml", []byte(`
e2e_test:
  type: ssh
  ssh:
    host: 192.168.1.100
    user: pdc
    password: "`+testPassword+`"
`))
	if err != nil {
		t.Fatal(err)
	}

	p := cfg.E2E.SSH
	if !cfg.Remote() || cfg.Headed() || p.Port != 22 || p.Display != ":0" || p.Dir != "san_knowledge_e2e" ||
		p.SharedLock != "warehouse_revamp_e2e/run.lock" || string(p.Password) != testPassword {
		t.Fatalf("defaults: %+v headed=%v", cfg, cfg.Headed())
	}

	if got := cfg.Where(); got != "the e2e PC pdc@192.168.1.100:22" {
		t.Fatalf("Where = %q", got)
	}
}

func TestParseConfigLocalAndEmpty(t *testing.T) {
	for _, text := range []string{"", "e2e_test:\n  type: local\n  headless: false\n", "e2e_test:\n  headless: true\n"} {
		cfg, err := parseConfig("development.yaml", []byte(text))
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}

		if cfg.Remote() {
			t.Fatalf("%q: remote", text)
		}
	}

	cfg, _ := parseConfig("development.yaml", []byte("e2e_test:\n  type: local\n  headless: false\n"))
	if !cfg.Headed() {
		t.Fatal("headless: false must be headed")
	}
}

func TestParseConfigRefusals(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"e2e_test:\n  type: remote\n", "e2e_test.type: want ssh or local"},
		{"e2e_test:\n  type: ssh\n  ssh:\n    host: h\n    user: u\n", "e2e_test.ssh.password is empty"},
		{"e2e_test:\n  type: ssh\n  ssh:\n    user: u\n    password: p\n", "e2e_test.ssh.host is empty"},
		{"e2e_test:\n  type: ssh\n  ssh:\n    host: h\n    password: p\n", "e2e_test.ssh.user is empty"},
		{"e2e_test:\n  ssh:\n    port: 70000\n", "e2e_test.ssh.port: want 1 to 65535"},
		{"e2e_test:\n  ssh:\n    display: \"1\"\n", "e2e_test.ssh.display"},
		{"e2e_test:\n  ssh:\n    dir: ../x\n", "e2e_test.ssh.dir"},
		{"e2e_test:\n  ssh:\n    shared_lock: /etc/x\n", "e2e_test.ssh.shared_lock"},
		{"e2e_test:\n  ssh:\n    pasword: x\n", "unknown key pasword"},
		{"storybook:\n  headless: false\n", "unknown key storybook"},
	} {
		_, err := parseConfig("development.yaml", []byte(c.text))

		var ce *configError
		if !errors.As(err, &ce) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.text, err, c.want)
		}
	}
}

// A YAML error must not quote the file: the value it could not read may be
// the password, written under the wrong key or with the wrong type.
func TestParseConfigErrorHidesValues(t *testing.T) {
	for _, text := range []string{
		"e2e_test:\n  ssh:\n    port: " + testPassword + "\n",
		"e2e_test:\n  headless: " + testPassword + "\n",
		"e2e_test:\n  ssh:\n    password: [" + testPassword + "]\n",
		"e2e_test:\n  ssh:\n    password: " + testPassword + "\n   bad: [\n",
		"e2e_test: {ssh: {password: \"" + testPassword + "\"}, type: " + testPassword + "}\n",
		"e2e_test:\n  ssh:\n    display: " + testPassword + "\n",
		"e2e_test:\n  ssh:\n    dir: ../" + testPassword + "\n",
		"e2e_test:\n  ssh:\n    " + testPassword + ": x\n",
	} {
		_, err := parseConfig("development.yaml", []byte(text))
		if err == nil {
			t.Fatalf("%q: no error", text)
		}

		if strings.Contains(err.Error(), testPassword) || strings.Contains(err.Error(), "TopSecret") {
			t.Fatalf("the error quotes the file: %v", err)
		}
	}
}

func TestLoadConfigMissingFileIsLocal(t *testing.T) {
	t.Setenv("SAN_DEVCONFIG", "")

	cfg, err := loadConfig(t.TempDir())
	if err != nil || cfg.Remote() || cfg.file != "" {
		t.Fatalf("cfg %+v err %v", cfg, err)
	}
}

func TestLoadConfigFromRoot(t *testing.T) {
	t.Setenv("SAN_DEVCONFIG", "")

	root := t.TempDir()
	err := os.WriteFile(filepath.Join(root, configName), []byte("e2e_test:\n  type: ssh\n  ssh:\n    host: h\n    user: u\n    password: p\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := loadConfig(root)
	if err != nil || !cfg.Remote() {
		t.Fatalf("cfg %+v err %v", cfg, err)
	}
}

// The committed example must parse, and as type ssh it must ask for the
// password rather than carry one.
func TestExampleFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "development.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = parseConfig("development.example.yaml", data)
	if err == nil || !strings.Contains(err.Error(), "e2e_test.ssh.password is empty") {
		t.Fatalf("the example should parse and want a password: %v", err)
	}
}
