// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package pty

import (
	"errors"
	"fmt"
	"os"
)

// Terminate ends the process: Windows has no hang-up that leaves the console
// open, so asking and forcing are the same.
func (s *session) Terminate(bool) error {
	if err := s.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("kill: %w", err)
	}
	return nil
}
