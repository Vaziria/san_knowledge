package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeVite is a frontend folder whose "Vite" is the given script.
func fakeVite(t *testing.T, script string) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "node_modules", "vite", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "vite.js"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// When the API stops (dev run cancels the context), Vite is stopped too,
// even one that would never exit by itself.
func TestViteStopsWithTheContext(t *testing.T) {
	dir := fakeVite(t, "require('fs').writeFileSync('started', ''); setInterval(() => {}, 1000)\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runVite(ctx, dir, "http://127.0.0.1:1") }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stand-in Vite did not start")
		}
	}
	cancel()
	select {
	case err := <-done:
		// runVite returns once the process has exited (exec's Wait).
		if err != nil {
			t.Fatalf("runVite after cancel = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Vite still running 10s after the context ended")
	}
}

// Vite stopping by itself is an error, so dev run stops the API too.
func TestViteStoppingByItselfIsAnError(t *testing.T) {
	for script, want := range map[string]string{
		"process.exit(0)\n": "vite stopped",
		"process.exit(3)\n": "exit status 3",
	} {
		err := runVite(context.Background(), fakeVite(t, script), "http://127.0.0.1:1")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Vite running %q: error %v, want %q", script, err, want)
		}
	}
}

// The API's address reaches Vite's proxy (vite.config.ts reads HAI_TUKANG_API).
func TestViteGetsTheAPIAddress(t *testing.T) {
	dir := fakeVite(t, "require('fs').writeFileSync('api', process.env.HAI_TUKANG_API || ''); process.exit(0)\n")
	runVite(context.Background(), dir, "http://127.0.0.1:8123")
	got, err := os.ReadFile(filepath.Join(dir, "api"))
	if err != nil || string(got) != "http://127.0.0.1:8123" {
		t.Fatalf("HAI_TUKANG_API in Vite = %q (%v), want the API's address", got, err)
	}
}
