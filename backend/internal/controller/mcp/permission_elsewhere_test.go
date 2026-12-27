// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// secondServer is another server on the same database as first: it reads and
// writes the same cards, and holds none of first's requests.
func secondServer(t *testing.T, first *cards) *cards {
	c := newCards(t)
	c.msgs, c.rows = first.msgs, first.rows
	c.ps.routed = false
	return c
}

// An answer given at a server that does not hold the request reaches no agent,
// so it leaves the card as it is, for the server that does.
func TestAnAnswerAtAServerWithoutTheRequestLeavesItsCardOpen(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		id string
		// turn is what the database says of the agent's turn.
		turn *fakeSessions
	}{
		"an MCP agent":   {id: "r", turn: &fakeSessions{}},
		"a native agent": {id: "acp1:one:s:c", turn: &fakeSessions{running: &agentlink.CutTurn{TaskID: 42}}},
	} {
		t.Run(name, func(t *testing.T) {
			first := newCards(t)
			first.ps.routed = false
			one := attachLink(first.ps, "one")
			first.ask("one", bash(tc.id, "ls"))
			other := secondServer(t, first)
			other.ps.agentSessions = tc.turn

			for _, behavior := range []string{"allow", "deny"} {
				err := other.ps.SendPermissionVerdict(ctx, onCard(42, 701, behavior))
				var refusal entity.AnswerRefusal
				if !errors.As(err, &refusal) {
					t.Errorf("answering %s returned %v, want the person told why", behavior, err)
				}
				first.want(t, 42, "pending")
			}
			wantSent(t, one)

			if err := first.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, one, tc.id+"=allow")
			first.want(t, 42, "allow")
		})
	}
}

// A request whose task is no longer in its workspace is not allowed, however
// the answer comes.
func TestARequestOfAMovedTaskIsNotAllowed(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		return entity.Task{}, entity.ErrNotFound
	}
	err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow"))
	var refusal entity.AnswerRefusal
	if !errors.As(err, &refusal) {
		t.Errorf("the answer returned %v, want the person told why", err)
	}
	wantSent(t, one, "r=deny")
	c.ps.getTask = get
}

// moved marks a task's waiting cards as moving it does, and takes the task out
// of the workspace c's server is for. It returns the last card's metadata.
func (c *cards) moved(task int64) (metadata []byte) {
	c.mu.Lock()
	for i, m := range c.msgs[task] {
		md := map[string]any{}
		_ = json.Unmarshal(m.MetadataJSON, &md)
		if md["status"] != "pending" {
			continue
		}
		maps.Copy(md, map[string]any{"status": "cancelled", "taskClosed": "moved"})
		metadata, _ = json.Marshal(md)
		c.msgs[task][i].MetadataJSON = metadata
	}
	c.mu.Unlock()
	read := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if id == task {
			return entity.Task{}, entity.ErrNotFound
		}
		return read(ctx, id)
	}
	return metadata
}

// A move is told to the waiting agent at once, and both the workspace the task
// left and the one it went to say the same to a late answer.
func TestAMoveStopsAWaitingRequest(t *testing.T) {
	ctx := context.Background()
	for _, routed := range []bool{false, true} {
		t.Run(fmt.Sprintf("routed %v", routed), func(t *testing.T) {
			from, to := newCards(t), newCards(t)
			from.ps.routed, to.ps.routed = routed, routed
			to.msgs = from.msgs
			one := attachLink(from.ps, "one")
			from.ask("one", bash("r", "ls"))
			metadata := from.moved(42)

			serversOf(from.ps).RefuseCardRequest(ctx, 701, metadata)
			wantSent(t, one, "r=deny")
			from.want(t, 42, "cancelled")
			if got := from.rowStatuses(); got != "cancelled" {
				t.Errorf("rows say %q", got)
			}
			for name, ps := range map[string]*WorkspaceServer{"the old workspace": from.ps, "the new one": to.ps} {
				for _, v := range []entity.PermissionVerdict{onCard(42, 701, "allow"), byID(42, "r", "allow")} {
					if err := ps.SendPermissionVerdict(ctx, v); !errors.Is(err, ErrTaskGone) {
						t.Errorf("%s: %v", name, err)
					}
				}
			}
			wantSent(t, one, "r=deny")
			from.want(t, 42, "cancelled")
		})
	}
}

// A request whose task moved as its card was posted is refused at once.
func TestATaskMovedAsItsCardIsPosted(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.posting = func() {
		c.posting = nil
		c.ps.SetTaskRow(func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound })
		read := c.ps.getTask
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := read(ctx, id)
			if len(task.Messages) > 0 {
				return entity.Task{}, entity.ErrNotFound
			}
			return task, err
		}
	}
	c.ask("one", bash("r", "ls"))
	wantSent(t, one, "r=deny")
	c.want(t, 42, "cancelled") // no button on it where the task is now
}

// An answer a server alone could not deliver is kept here and not on the card,
// which closes once the agent has it.
func TestAnAnswerKeptForANativeAgentLeavesItsCardOpen(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:one:s:c"
	held := func(t *testing.T) *cards {
		c := newCards(t)
		c.ps.routed = false
		c.ps.agentSessions = &fakeSessions{running: &agentlink.CutTurn{TaskID: 42}}
		c.ask("one", bash(id, "ls")) // no link for "one": the agent is away
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
			t.Fatalf("got %v, want the answer kept", err)
		}
		c.want(t, 42, "pending")
		return c
	}
	turn := agentlink.CutTurn{TaskID: 42}

	t.Run("its turn is taken over", func(t *testing.T) {
		c := held(t)
		if _, got := c.ps.TakenRequest(ctx, "acp1:new", turn, "s:c", bash("", "ls"), noWait); got != "allow" {
			t.Errorf("the link that took the turn over got %q", got)
		}
		c.want(t, 42, "allow")
	})
	t.Run("answered at another server meanwhile", func(t *testing.T) {
		c := held(t)
		c.ps.patchMessage(ctx, 42, 701, map[string]any{"status": "deny"})
		if _, got := c.ps.TakenRequest(ctx, "acp1:new", turn, "s:c", bash("", "ls"), noWait); got != "" {
			t.Errorf("the answer kept here was given, %q, on a card answered since", got)
		}
		c.want(t, 42, "deny")
	})
}

// After a restart a server alone holds no request: an answer leaves the card as
// it is, and the card closes when its agent asks something new.
func TestAnAnswerAfterARestartLeavesTheCardOpen(t *testing.T) {
	ctx := context.Background()
	c := leftCards(t, bash("r", "ls"), bash("acp1:one:s:c", "ls"))
	c.ps.routed = false
	one := attachLink(c.ps, "one")
	for _, v := range []entity.PermissionVerdict{onCard(42, 701, "allow"), byID(42, "r", "allow"), onCard(42, 702, "allow"), byID(42, "acp1:one:s:c", "allow")} {
		if err := c.ps.SendPermissionVerdict(ctx, v); !errors.Is(err, ErrNotHeld) {
			t.Errorf("%+v: %v", v, err)
		}
	}
	c.want(t, 42, "pending pending")
	wantExpired(t, c.ps.SendPermissionVerdict(ctx, byID(0, "r", "allow")))
	c.ask("one", bash("n", "make"))
	c.want(t, 42, "cancelled pending pending")
	wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")))
	wantSent(t, one)

	c.readErr = errNotTheRealThing
	c.ps.SetTaskRow(func(context.Context, int64) (entity.Task, error) { return entity.Task{ID: 42}, nil })
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 702, "allow")); !errors.Is(err, errNotTheRealThing) {
		t.Errorf("got %v, want the failure to read the card", err)
	}
}

// Only cluster mode routes every answer to the server holding its request.
func TestManagerSetRouted(t *testing.T) {
	for _, routed := range []bool{false, true} {
		m := NewManager(func(int64, string) *WorkspaceServer { return &WorkspaceServer{} })
		if routed {
			m.SetRouted()
		}
		if got := m.Get(1, "u").routed; got != routed {
			t.Errorf("routed %v, want %v", got, routed)
		}
	}
}

// A card that cannot be read leaves the answer to what the server holds.
func TestAnAnswerWhenItsCardCannotBeRead(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.mu.Lock()
	c.readErr = errNoDatabase
	c.mu.Unlock()
	if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=allow")
}

// A request whose task left before its card could be posted is refused: no card
// would ever ask for it.
func TestATaskMovedBeforeItsCardIsPosted(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	gone := func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
	c.ps.getTask, c.postErr = gone, entity.ErrNotFound
	c.ps.SetTaskRow(gone)
	c.ask("one", bash("r", "ls"))
	wantSent(t, one, "r=deny")
	if len(c.rows) != 1 || c.rows[0].Status != "cancelled" {
		t.Errorf("tool calls %+v", c.rows)
	}
}

// A call a move stopped is not later written as denied by the person.
func TestACallAMoveStoppedStaysStopped(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	c.ask("one", bash("r", "ls")) // no connection: it stays open
	all := func(*permissionCall) bool { return true }
	c.ps.refuse(ctx, true, all)
	c.ps.refuse(ctx, false, all)
	if len(c.rows) != 1 || c.rows[0].Status != "cancelled" {
		t.Errorf("tool calls %+v", c.rows)
	}
}

// A question at a server alone that does not hold it stays open, a native
// agent's too: its agent may wait on another server, which reads no kept answer.
func TestAQuestionAtAServerAloneStaysOpen(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.ps.routed = false
	m.says(6, 1, "agent", whichOne)
	held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil)
	if held || !errors.Is(err, ErrNotHeld) || m.card(t, 6)["status"] != "pending" {
		t.Errorf("held %v, %v, card %v", held, err, m.card(t, 6))
	}
	// Past its deadline it waits nowhere.
	m.msgs[0].MetadataJSON = []byte(`{"type":"elicitation_request","requestId":"q1","status":"pending","expiresAt":"2020-01-01T00:00:00Z"}`)
	if held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil); held || err != nil {
		t.Errorf("past its deadline: %v, %v", held, err)
	}
}
