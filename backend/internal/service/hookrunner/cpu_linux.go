// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"time"

	"golang.org/x/sys/unix"
)

// wallTimeout only ends a run the machine gives next to no CPU; it is well
// inside a delivery's lease.
const wallTimeout = 10 * time.Second

// threadCPUClock starts a clock of the calling thread's CPU time, which any
// thread may read.
func threadCPUClock() (func() time.Duration, bool) {
	// The kernel's clock id of one thread's CPU time, as
	// pthread_getcpuclockid builds it: MAKE_THREAD_CPUCLOCK(tid,
	// CPUCLOCK_SCHED).
	id := int32(^unix.Gettid()<<3 | 6)
	start, ok := clockTime(id)
	return func() time.Duration {
		now, _ := clockTime(id)
		return now - start
	}, ok
}

// clockTime reads a clock, false when there is none of that id.
func clockTime(id int32) (time.Duration, bool) {
	var ts unix.Timespec
	if err := unix.ClockGettime(id, &ts); err != nil {
		return 0, false
	}
	return time.Duration(ts.Nano()), true
}
