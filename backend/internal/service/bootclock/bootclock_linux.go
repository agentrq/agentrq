// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package bootclock reads the time since the machine started, the time it
// was suspended included, which Go's monotonic clock leaves out.
package bootclock

import (
	"time"

	"golang.org/x/sys/unix"
)

// Since is the time since the machine started, suspended time included.
func Since() time.Duration {
	var ts unix.Timespec
	// It fails only for a clock the kernel lacks, and leaves 0: the other
	// clocks a caller reads then stand alone.
	_ = unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts)
	return time.Duration(ts.Nano())
}
