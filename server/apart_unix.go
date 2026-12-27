//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// apart: a session of its own, so signals to this server don't reach it.
func apart(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
