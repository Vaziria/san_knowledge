//go:build windows

package main

import (
	"os/exec"
	"strconv"
)

// prepareTree lets killTree stop a suite and everything it started.
func prepareTree(*exec.Cmd) {}

// killTree stops the process and its children (bash leaves node, go and the
// browser behind when only it is killed).
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}

	return exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
}
