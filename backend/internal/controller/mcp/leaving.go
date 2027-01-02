// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import "sync"

// leaving is the tasks that may be on their way to another workspace, by how
// many say so.
type leaving struct {
	mu    sync.Mutex
	tasks map[int64]int
}

func (l *leaving) has(taskID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tasks[taskID] > 0
}

// HoldTask has nothing of the task pushed or handed over until it is released:
// its agent here is on another, and its messages go where it goes.
func (ps *WorkspaceServer) HoldTask(taskID int64) (release func()) {
	ps.offerOver(taskID)
	l := &ps.leaving
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tasks == nil {
		l.tasks = map[int64]int{}
	}
	l.tasks[taskID]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.tasks[taskID]--; l.tasks[taskID] == 0 {
			delete(l.tasks, taskID)
		}
	})
}
