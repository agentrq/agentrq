// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package pty

import (
	"syscall"

	xpty "github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

// interrupt has the kernel send SIGINT to what runs in the terminal. Best
// effort: whether the process went is what counts.
func (s *session) interrupt() {
	if p, ok := s.pty.(xpty.UnixPty); ok {
		_ = p.Control(func(fd uintptr) { _ = unix.IoctlSetInt(int(fd), unix.TIOCSIG, int(syscall.SIGINT)) })
	}
}
