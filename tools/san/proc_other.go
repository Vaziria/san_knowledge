//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// prepareTree puts the suite in a process group of its own, so killTree
// stops it and everything it started.
func prepareTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}

	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
