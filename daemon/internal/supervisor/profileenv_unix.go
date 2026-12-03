// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package supervisor

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a process group of its own, and has a cancel kill
// that whole group: what a hanging profile was waiting on (a passphrase
// prompt, a network call) would otherwise outlive the shell, once per start.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
