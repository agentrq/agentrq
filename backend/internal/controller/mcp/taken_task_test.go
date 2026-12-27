// Copyright 2026 Contextual, Inc. https://agentrq.com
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

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// takes has task 42 taken from its agent, or what readErr says.
func takes(ps *WorkspaceServer, status string, readErr error) {
	ps.SetTaken(func(_ context.Context, taskID int64) (int64, string, error) {
		if taskID != 42 || status == "" {
			return 0, "", readErr
		}
		return 9, status, readErr
	})
}

func stopsOf(l *fakeLink) []int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.stops)
}

func wantStops(t *testing.T, l *fakeLink, want ...int64) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); len(stopsOf(l)) < len(want) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if got := stopsOf(l); !slices.Equal(got, want) {
		t.Errorf("stopped %v, want %v", got, want)
	}
}

func TestARequestOfATakenTaskIsRefused(t *testing.T) {
	t.Run("no card, no rule, and the turn ends", func(t *testing.T) {
		c := newCards(t, "ls")
		takes(c.ps, "rejected", nil)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		c.want(t, 42, "")
		if got := c.rowStatuses(); got != "" {
			t.Errorf("rows say %q", got)
		}
		wantStops(t, one, 42)
	})
	t.Run("a turn started after the rejection goes on", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "completed", nil)
		one := attachLink(c.ps, "one")
		c.ps.EndTakenTurn(context.Background(), 42)
		wantStops(t, one, 42)
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		time.Sleep(20 * time.Millisecond)
		wantStops(t, one, 42)
	})
	t.Run("this server's own tools are as before", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", nil)
		attachLink(c.ps, "one")
		p := bash("r", `{"action":"updateStatus"}`)
		p.ToolName = "mcp__agentrq-workspace__task"
		c.ask("one", p)
		c.want(t, 42, "pending")
	})
	t.Run("a task that cannot be read is asked for", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", errors.New("away"))
		attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		c.want(t, 42, "pending")
	})
	t.Run("a question is cancelled unasked", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", nil)
		got, err := c.ps.askHuman(context.Background(), 42, "which?", map[string]any{}, time.Minute)
		if err != nil || got.Action != "cancel" || !strings.Contains(got.Reason, "rejected") {
			t.Errorf("answered %+v, %v", got, err)
		}
		c.want(t, 42, "")
	})
}

// Claude Code cannot be cut off: it is told why it was refused.
func TestAnMCPAgentIsToldWhyItsRequestWasRefused(t *testing.T) {
	c := newCards(t)
	takes(c.ps, "rejected", nil)
	session, log := withMCPSession(t, c.ps)
	c.ps.sessionTasks[session] = 42
	c.ask(session, bash("r", "ls"))
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), `"behavior":"deny"`) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	for _, want := range []string{`"behavior":"deny"`, "was rejected by the user", "Stop working on that task"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the agent did not read %q", want)
		}
	}
	c.want(t, 42, "")
}

func TestEndingTurns(t *testing.T) {
	ctx := context.Background()
	t.Run("a task not taken is left alone", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "", nil)
		one := attachLink(c.ps, "one")
		serversOf(c.ps).EndTurn(ctx, 100, 42)
		c.ps.taken = nil
		c.ps.EndTakenTurn(ctx, 42)
		wantStops(t, one)
	})
	t.Run("a card the close refused keeps saying so", func(t *testing.T) {
		c := newClosing(t)
		takes(c.ps, "rejected", nil)
		one := attachLink(c.ps, "one")
		one.hasTask = map[int64]bool{42: true}
		takes(c.ps, "", nil)
		c.ask("one", bash("r", "ls"))
		takes(c.ps, "rejected", nil)
		c.close(42, "rejected")
		serversOf(c.ps).EndTurn(ctx, 100, 42)
		wantSent(t, one, "r=deny")
		wantStops(t, one, 42)
		c.want(t, 42, "deny")
		if got := c.rowStatuses(); got != "denied" {
			t.Errorf("rows say %q", got)
		}
	})
	t.Run("an archived workspace's, held and open", func(t *testing.T) {
		for _, readErr := range []error{nil, errors.New("away")} {
			c := newCards(t)
			c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
				if readErr != nil {
					return nil, readErr
				}
				return []entity.Task{{ID: 43}, {ID: 42}}, nil
			}
			one := attachLink(c.ps, "one")
			one.queued = []int64{50, 42}
			serversOf(c.ps).EndWorkspaceTurns(ctx, 100)
			want := []int64{42, 43, 50}
			if readErr != nil {
				want = []int64{42, 50}
			}
			wantStops(t, one, want...)
		}
	})
	t.Run("no server here", func(t *testing.T) {
		m := serversOf(newCards(t).ps)
		for _, workspace := range []int64{7, 8} {
			m.EndTurn(ctx, workspace, 42)
			m.EndWorkspaceTurns(ctx, workspace)
		}
	})
}
