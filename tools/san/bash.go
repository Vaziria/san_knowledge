package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// findBash is the bash the suites run with here. On Windows that is Git
// Bash, never C:\Windows\System32\bash.exe (WSL, a different machine):
// $SAN_BASH, else bin\bash.exe next to git's cmd folder, else a bash on PATH
// outside System32.
func findBash() (string, error) {
	if b := os.Getenv("SAN_BASH"); b != "" {
		return b, nil
	}

	if runtime.GOOS != "windows" {
		return exec.LookPath("bash")
	}

	if git, err := exec.LookPath("git"); err == nil {
		// <Git>\cmd\git.exe or <Git>\mingw64\bin\git.exe -> <Git>\bin\bash.exe
		for _, up := range []string{"..", filepath.Join("..", "..")} {
			b := filepath.Join(filepath.Dir(git), up, "bin", "bash.exe")
			if _, err := os.Stat(b); err == nil {
				return filepath.Clean(b), nil
			}
		}
	}

	if b, err := exec.LookPath("bash"); err == nil && !strings.Contains(strings.ToLower(b), `\system32\`) {
		return b, nil
	}

	return "", errors.New("no Git Bash found: install Git for Windows, or set SAN_BASH to its bash.exe")
}

// exeSuffix is what the suites append to a binary's name here.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}

	return ""
}
