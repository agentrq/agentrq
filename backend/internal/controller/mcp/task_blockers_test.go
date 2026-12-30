// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// No push reaches an agent on a not started task that waits on another, nor
// is an agent's context cleared for one; a task already started is nobody's
// to hold. One that cannot be read waits for the next look.
func TestAPushOnATaskThatWaitsReachesNoAgent(t *testing.T) {
	ps := pushServer(t)
	ps.SetAgentSessions(&fakeSessions{})
	tasks := map[int64]entity.Task{
		1: {ID: 1, Status: "notstarted", Assignee: "agent"},
		2: {ID: 2, Status: "notstarted", Assignee: "agent"},
		3: {ID: 3, Status: "ongoing", Assignee: "agent"},
		4: {ID: 4, Status: "notstarted", Assignee: "agent"},
	}
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) { return tasks[id], nil }
	ps.SetOpenBlockers(func(_ context.Context, id int64) (bool, error) {
		if id == 4 {
			return false, errors.New("database unavailable")
		}
		return id != 2, nil
	})
	l := attachLink(ps, "acp1:a")
	clears, cleared := countingClear(ps, nil), map[int64]bool{}

	for id := int64(1); id <= 4; id++ {
		before := *clears
		ps.PrepareTerminalForTask(context.Background(), id, true)
		cleared[id] = *clears > before
		ps.SendChannelNotification(context.Background(), id, "reply")
	}
	if got, _, _ := l.recorded(); len(got) != 2 || got[0] != fmtTask(2, "reply") || got[1] != fmtTask(3, "reply") {
		t.Errorf("the agent got %v, want tasks 2 and 3 alone", got)
	}
	if cleared[1] || !cleared[2] || !cleared[3] || cleared[4] {
		t.Errorf("cleared for %v, want 2 and 3 alone", cleared)
	}
}

// The queue asks for the tasks that wait on none, and one linked to another
// since it was listed is not sent.
func TestPollOnceOffersOnlyWhatWaitsOnNothing(t *testing.T) {
	ps := pushServer(t)
	ps.SetAgentSessions(&fakeSessions{})
	next := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}
	ps.getTask = func(context.Context, int64) (entity.Task, error) { return next, nil }
	l := attachLink(ps, "acp1:a")
	waits := true
	ps.SetOpenBlockers(func(context.Context, int64) (bool, error) { return waits, nil })

	repo, asked := recordingTaskRepo(next)
	ps.pollOnce(repo)
	if got, _, _ := l.recorded(); len(got) != 0 {
		t.Errorf("sent %v, linked since it was listed", got)
	}
	for _, rq := range *asked {
		if rq.Ready != (rq.Status[0] == "notstarted") {
			t.Errorf("asked for %+v, want only the ready ones of the queue", rq)
		}
	}
	waits = false
	ps.pollOnce(repo)
	if got, _, _ := l.recorded(); len(got) != 1 {
		t.Errorf("sent %v once it waits on nothing, want it", got)
	}
}
