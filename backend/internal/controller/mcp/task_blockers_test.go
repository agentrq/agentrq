// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// fakeBlockers answers for the links between tasks; update is told what was
// asked of it.
type fakeBlockers struct {
	held   func(id int64) (bool, error)
	by     []entity.TaskBlocker
	err    error
	update *[3][]int64
}

func (f fakeBlockers) IsHeld(_ context.Context, id int64) (bool, error) { return f.held(id) }

func (f fakeBlockers) BlockedBy(context.Context, int64) ([]entity.TaskBlocker, error) {
	return f.by, f.err
}

func (f fakeBlockers) UpdateBlockerTaskIDs(_ context.Context, id int64, add, remove []int64) ([]entity.TaskBlocker, error) {
	*f.update = [3][]int64{{id}, add, remove}
	return f.by, f.err
}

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
	ps.SetTaskBlockers(fakeBlockers{held: func(id int64) (bool, error) {
		if id == 4 {
			return false, errors.New("database unavailable")
		}
		return id != 2, nil
	}})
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
	ps.SetTaskBlockers(fakeBlockers{held: func(int64) (bool, error) { return waits, nil }})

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

func TestTaskTool_UpdateBlockerTaskIDs(t *testing.T) {
	archived := time.Now()
	const one, two, task = "00000000001", "00000000002", "0kGogHmaqvZ"
	by := []entity.TaskBlocker{{TaskID: 1, Title: "secret", Status: "ongoing"}, {TaskID: 2, Status: "completed"}}
	for _, tc := range []struct {
		name    string
		ps      *WorkspaceServer
		links   *fakeBlockers
		payload map[string]any
		want    string
		refused bool
	}{
		{"waits", &WorkspaceServer{}, &fakeBlockers{by: by}, map[string]any{"taskId": task, "addTaskIds": []string{one}, "removeTaskIds": []string{two}}, "task " + task + " waits on: " + one + " (ongoing), " + two + " (completed)", false},
		{"waits no more", &WorkspaceServer{}, &fakeBlockers{}, map[string]any{"taskId": task, "addTaskIds": []string{one}, "removeTaskIds": []string{two}}, "task " + task + " waits on no task", false},
		{"refused", &WorkspaceServer{}, &fakeBlockers{err: errors.New("the reason")}, map[string]any{"taskId": task, "addTaskIds": []string{one}, "removeTaskIds": []string{two}}, "failed to update blockerTaskIds: the reason", true},
		{"archived", &WorkspaceServer{archivedAt: &archived}, nil, map[string]any{"taskId": task}, "workspace is archived and read-only", true},
		{"bad task", &WorkspaceServer{}, nil, map[string]any{"taskId": "!"}, "invalid taskId format", true},
		{"bad blocker", &WorkspaceServer{}, nil, map[string]any{"taskId": task, "addTaskIds": []string{"!"}}, "invalid id in addTaskIds or removeTaskIds", true},
		{"bad removal", &WorkspaceServer{}, nil, map[string]any{"taskId": task, "removeTaskIds": []string{""}}, "invalid id in addTaskIds or removeTaskIds", true},
		{"no links", &WorkspaceServer{}, nil, map[string]any{"taskId": task, "addTaskIds": []string{one}}, "this server cannot have a task wait on others", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked [3][]int64
			if tc.links != nil {
				tc.links.update = &asked
				tc.ps.SetTaskBlockers(*tc.links)
			}
			res, _, err := tc.ps.handleTask(context.Background(), nil, TaskParams{Action: "updateBlockerTaskIds", Payload: tc.payload})
			if err != nil {
				t.Fatal(err)
			}
			if text, isErr := taskResult(t, res); isErr != tc.refused || text != tc.want {
				t.Errorf("answered %q (error %v), want %q", text, isErr, tc.want)
			}
			if tc.links != nil && !reflect.DeepEqual(asked, [3][]int64{{monoflake.IDFromBase62(task).Int64()}, {1}, {2}}) {
				t.Errorf("asked for %v", asked)
			}
		})
	}
}

// A task's details name what it waits on by id and status, never by title.
func TestTheDetailsOfATaskSayWhatItWaitsOn(t *testing.T) {
	for want, ps := range map[string]*WorkspaceServer{
		"\nWaiting on: 00000000001 (ongoing)": {blockers: fakeBlockers{by: []entity.TaskBlocker{{TaskID: 1, Title: "secret", Status: "ongoing"}}}},
		"":                                    {},
	} {
		if got := ps.waitingOnLine(context.Background(), 7); got != want {
			t.Errorf("says %q, want %q", got, want)
		}
	}
	ps := &WorkspaceServer{blockers: fakeBlockers{err: errors.New("boom")}}
	if got := ps.waitingOnLine(context.Background(), 7); got != "" {
		t.Errorf("unread, it says %q", got)
	}
}
