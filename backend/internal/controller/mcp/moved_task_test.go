// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// movedOut has task 42 moved to another workspace: not found here, and taken.
func movedOut(c *cards) {
	takes(c.ps, entity.TakenMoved, nil)
	row, get := c.ps.getTaskRow, c.ps.getTask
	if row == nil {
		row = get
	}
	c.ps.getTaskRow = func(ctx context.Context, id int64) (entity.Task, error) {
		if id == 42 {
			return entity.Task{}, entity.ErrNotFound
		}
		return row(ctx, id)
	}
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if id == 42 {
			return entity.Task{}, entity.ErrNotFound
		}
		return get(ctx, id)
	}
}

func said(t *testing.T, log *syncBuffer, words ...string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), words[0]) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	for _, want := range words {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the agent did not read %q", want)
		}
	}
}

// What a session on a moved task asks is refused, not asked on another task.
func TestARequestOfAMovedTaskIsRefused(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(map[bool]string{false: "by its session", true: "by name"}[named], func(t *testing.T) {
			c := newCards(t, "Bash")
			session, log := withMCPSession(t, c.ps)
			movedOut(c)
			p := bash("r", "ls")
			if named {
				p.TaskID = monoflake.ID(42).String()
				c.ps.sessionTasks[session] = 43
			} else {
				c.ps.sessionTasks[session] = 42
			}
			c.ask(session, p)
			said(t, log, `"behavior":"deny"`, "is no longer in this workspace")
			c.want(t, 42, "")
			c.want(t, 43, "")
		})
	}
	t.Run("a question", func(t *testing.T) {
		c := newCards(t)
		movedOut(c)
		got, err := c.ps.askHuman(context.Background(), 42, "which?", map[string]any{}, time.Minute)
		if err != nil || got.Action != "cancel" || !strings.Contains(got.Reason, "moved") {
			t.Errorf("answered %+v, %v", got, err)
		}
		c.want(t, 42, "")
	})
}

// A moved task's turn is ended every time, as it may come back and leave again,
// and the move says when the agent may still be on it.
func TestEndingAMovedTasksTurn(t *testing.T) {
	ctx := context.Background()
	t.Run("an agent that stops", func(t *testing.T) {
		c := newCards(t)
		movedOut(c)
		one := attachLink(c.ps, "one")
		one.hasTask = map[int64]bool{42: true}
		for range 2 {
			if serversOf(c.ps).EndMovedTurn(ctx, 100, c.ps.userID, 42) {
				t.Error("the agent was stopped, not left on the task")
			}
		}
		wantStops(t, one, 42, 42)
		one.mu.Lock()
		defer one.mu.Unlock()
		if !slices.Equal(one.released, []int64{42, 42}) {
			t.Errorf("released %v", one.released)
		}
	})
	t.Run("one that cannot be stopped", func(t *testing.T) {
		c := newCards(t)
		movedOut(c)
		withMCPSession(t, c.ps)
		c.ps.agentConnections.Store(1)
		if !serversOf(c.ps).EndMovedTurn(ctx, 100, c.ps.userID, 42) {
			t.Error("its turn goes on, and nothing said so")
		}
	})
	t.Run("nobody connected", func(t *testing.T) {
		c := newCards(t)
		movedOut(c)
		if serversOf(c.ps).EndMovedTurn(ctx, 100, c.ps.userID, 42) {
			t.Error("nobody is on the task")
		}
	})
	t.Run("no server", func(t *testing.T) {
		if NewManager(func(int64, string) *WorkspaceServer { return nil }).EndMovedTurn(ctx, 1, "", 42) {
			t.Error("nobody is on the task")
		}
	})
}

// This server's own tools are not refused for a moved task: by them the agent
// takes up its next one.
func TestAMovedTasksAgentMayStillUseThisServersTools(t *testing.T) {
	ownCall := func() agentlink.PermissionRequest {
		p := bash("r", `{"action":"updateStatus"}`)
		p.ToolName = "mcp__agentrq__task"
		return p
	}
	open := func(tasks ...entity.Task) ListTasksFunc {
		return func(_ context.Context, f ListTasksFilter) ([]entity.Task, error) {
			if f.Assignee != "agent" {
				return nil, nil
			}
			return tasks, nil
		}
	}
	t.Run("by a rule", func(t *testing.T) {
		c := newCards(t, "mcp__agentrq__task")
		session, log := withMCPSession(t, c.ps)
		movedOut(c)
		c.ps.listTasks = open()
		c.ps.sessionTasks[session] = 42
		c.ask(session, ownCall())
		said(t, log, `"behavior":"allow"`)
	})
	t.Run("asked on the task it is on now", func(t *testing.T) {
		c := newCards(t)
		session, _ := withMCPSession(t, c.ps)
		movedOut(c)
		c.ps.listTasks = open(entity.Task{ID: 43, Status: "ongoing", Assignee: "agent"})
		c.ps.sessionTasks[session] = 42
		c.ask(session, ownCall())
		c.want(t, 43, "pending")
	})
}

// Elsewhere a task that is not here is passed over, as one deleted is: it says
// nothing of a workflow run or of what an add-on's call is for.
func TestAMovedTaskIsNotTheSessionsElsewhere(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	movedOut(c)
	c.ps.sessionTasks["mine"] = 43
	if got, _ := c.ps.resolveTaskID(ctx, "mine", monoflake.ID(42).String()); got != 43 {
		t.Errorf("a call naming the moved task is on %d, want 43", got)
	}
}

// A report of a moved task is dropped: on another task, its footer would end
// that one's turn.
func TestAReportOfAMovedTaskIsDropped(t *testing.T) {
	c := newCards(t)
	movedOut(c)
	c.ps.sessionTasks["mine"] = 43
	c.ps.HandleAgentTelemetry(context.Background(), "mine", agentlink.TelemetryReport{
		Kind: agentTelemetryKindThought, Text: "thinking", TaskID: monoflake.ID(42).String(),
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := len(c.msgs[43]); n != 0 {
		t.Errorf("task 43 has %d messages of it", n)
	}
}

// A moved task that cannot be said to be one is not passed over for another.
func TestARequestOfATaskThatMayHaveMovedIsNotPutOnAnother(t *testing.T) {
	c := newCards(t)
	session, log := withMCPSession(t, c.ps)
	movedOut(c)
	takes(c.ps, "", errors.New("away"))
	c.postErr = entity.ErrNotFound
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 43, Status: "ongoing", Assignee: "agent"}}, nil
	}
	c.ps.sessionTasks[session] = 42
	c.ask(session, bash("r", "ls"))
	said(t, log, `"behavior":"deny"`)
	c.want(t, 43, "")
}

// The move is known to have happened, so its turn is ended whatever a read says.
func TestAMovedTurnIsEndedThoughItsTaskCannotBeRead(t *testing.T) {
	c := newCards(t)
	takes(c.ps, "rejected", errors.New("away"))
	one := attachLink(c.ps, "one")
	one.hasTask = map[int64]bool{42: true}
	if serversOf(c.ps).EndMovedTurn(context.Background(), 100, c.ps.userID, 42) {
		t.Error("the agent was stopped, not left on the task")
	}
	wantStops(t, one, 42)
}

// A session whose agent completed its task, then moved by a person, is one on
// no task: what names none is asked as ever, and what names it is still no.
func TestAMovedTaskItsAgentCompletedHoldsNothing(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(map[bool]string{false: "by its session", true: "by name"}[named], func(t *testing.T) {
			c := newCards(t)
			session, log := withMCPSession(t, c.ps)
			movedOut(c)
			c.ps.SetTaken(func(_ context.Context, id int64) (int64, string, error) {
				if id != 42 {
					return 0, "", nil
				}
				return 0, entity.TakenMoved, nil
			})
			c.postErr = nil
			c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
				return []entity.Task{{ID: 43, Status: "ongoing", Assignee: "agent"}}, nil
			}
			c.ps.sessionTasks[session] = 42
			p := bash("r", "ls")
			if !named {
				c.ask(session, p)
				c.want(t, 43, "pending")
				return
			}
			c.postErr = entity.ErrNotFound
			p.TaskID = monoflake.ID(42).String()
			c.ask(session, p)
			said(t, log, `"behavior":"deny"`)
			c.want(t, 43, "")
		})
	}
}
