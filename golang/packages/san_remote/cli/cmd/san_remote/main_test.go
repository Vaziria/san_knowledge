package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// The binary has the bridge's commands and no site's.
func TestRoot(t *testing.T) {
	var out bytes.Buffer
	if err := root(strings.NewReader(""), &out).Run(context.Background(), []string{"san_remote", "--help"}); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	for _, c := range []string{"serve", "browsers", "tabs", "exec", "open", "navigate", "close", "focus", "screenshot", "mcp"} {
		if !strings.Contains(help, "   "+c) {
			t.Errorf("help has no %s:\n%s", c, help)
		}
	}
	for _, c := range []string{"threads", "api", "shopee"} {
		if strings.Contains(help, "   "+c+" ") {
			t.Errorf("help has the site command %s:\n%s", c, help)
		}
	}
}
