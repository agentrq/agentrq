// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package supervisor

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a session of its own, and has a cancel kill its
// whole process group: what a hanging profile was waiting on (a passphrase
// prompt, a network call) would otherwise outlive the shell, once per start.
// A session, not only a group: an interactive shell in a background group of
// the daemon's terminal (`serve --foreground`) is stopped by it, and the read
// timed out every time.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
