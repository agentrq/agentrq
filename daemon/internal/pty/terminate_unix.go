// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package pty

import (
	"errors"
	"fmt"
	"syscall"
)

// kill is syscall.Kill, a variable so a test can refuse it.
var kill = syscall.Kill

// Terminate signals the process group: the process leads a session of its own,
// so its pid names the group of what it started too.
func (s *session) Terminate(force bool) error {
	sig := syscall.SIGHUP
	if force {
		sig = syscall.SIGKILL
	}
	err := kill(-s.cmd.Process.Pid, sig)
	if err == nil || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	// Some hosts refuse a signal to another process. The terminal's own
	// interrupt comes from the kernel, so it is not refused, and it leaves the
	// terminal open.
	if force {
		s.interrupt()
	}
	return fmt.Errorf("kill: %w", err)
}
