// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"
	"time"
)

// While a fork is made for a task, neither a message on it nor the hand-over of
// what waits reaches the workspace's agent, which is on another.
func TestHoldTask(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	time.Sleep(60 * time.Millisecond) // the stream's own hand-over is over
	first, second := r.ps.HoldTask(waitedTask), r.ps.HoldTask(waitedTask)

	r.rows.add(waitedTask, 1)
	r.push(1)
	r.ps.HandOver(context.Background(), r.rows.tasks)
	first()
	first() // once, however often it is called
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.quiet(t, 0)

	second()
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.waitPushes(t, 1)
	if len(r.ps.leaving.tasks) != 0 {
		t.Error("the task is kept")
	}
}
