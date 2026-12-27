//go:build !linux

package main

import "os/exec"

func applyKernelPdeathsig(cmd *exec.Cmd) {}
