// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package supervisor

import "os/exec"

// ownGroup does nothing here: no login shell is read on Windows.
func ownGroup(*exec.Cmd) {}
