package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// The binary has the bridge's commands and every site's, and api.
func TestRoot(t *testing.T) {
	var out bytes.Buffer
	if err := root(strings.NewReader(""), &out).Run(context.Background(), []string{"san_remote_apps", "--help"}); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	for _, c := range []string{
		"serve", "browsers", "tabs", "exec", "open", "navigate", "close", "focus", "screenshot", "mcp",
		"threads", "vidara", "facebook", "x", "medium", "linkedin", "tiktok", "youtube", "instagram", "telegram",
		"shopee", "gmaps", "trends", "chatgpt", "gemini", "grok", "claude", "api",
	} {
		if !strings.Contains(help, "   "+c+" ") && !strings.Contains(help, "   "+c+"\n") && !strings.Contains(help, "   "+c+",") {
			t.Errorf("help has no %s:\n%s", c, help)
		}
	}
}

func TestNotRunning(t *testing.T) {
	var out bytes.Buffer
	err := root(strings.NewReader(""), &out).Run(context.Background(), []string{"san_remote_apps", "--server", "http://127.0.0.1:1", "threads", "status"})
	if err == nil || !strings.Contains(err.Error(), "san_remote serve") {
		t.Errorf("err = %v", err)
	}
}
