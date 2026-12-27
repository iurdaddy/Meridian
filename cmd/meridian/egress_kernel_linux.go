//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

// The kernel must not outlive Meridian: if the panel dies, its per-node
// xray processes die with it instead of holding loopback ports forever.
func applyKernelPdeathsig(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
