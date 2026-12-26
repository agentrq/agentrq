// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !linux

package hookrunner

import "time"

// wallTimeout bounds a run where no thread's CPU time can be read, wider
// than the CPU limit so a busy machine does not fail a hook that does little.
const wallTimeout = 2 * time.Second

func threadCPUClock() (func() time.Duration, bool) { return nil, false }
