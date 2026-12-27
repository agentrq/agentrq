// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// closing is cards whose tasks can be closed, as the database closes them.
type closing struct {
	*cards
	closed map[int64]string
}

func newClosing(t *testing.T) *closing {
	return reading(newCards(t), map[int64]string{})
}

// reading has c's tasks read with the statuses in closed.
func reading(c *cards, closed map[int64]string) *closing {
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		t, err := get(ctx, id)
		c.mu.Lock()
		defer c.mu.Unlock()
		if s := closed[id]; s != "" {
			t.Status = s
		}
		return t, err
	}
	return &closing{c, closed}
}

// close closes a task, and the cards of it that waited. It returns the
// metadata of the last one closed.
func (c *closing) close(task int64, status string) (metadata []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed[task] = status
	for i, m := range c.msgs[task] {
		md := map[string]any{}
		_ = json.Unmarshal(m.MetadataJSON, &md)
		if md["status"] != "pending" && md["heldForAgent"] != true {
			continue
		}
		closedAs := "deny"
		if md["type"] == messageTypeElicitation {
			closedAs = "cancel"
		}
		maps.Copy(md, map[string]any{"status": closedAs, "taskClosed": status})
		metadata, _ = json.Marshal(md)
		c.msgs[task][i].MetadataJSON = metadata
	}
	return metadata
}

func serversOf(ps *WorkspaceServer) *Manager {
	return &Manager{servers: map[int64]*WorkspaceServer{100: ps, 7: nil}}
}

func TestAClosedTaskRefusesItsWaitingRequest(t *testing.T) {
	ctx := context.Background()
	for _, status := range []string{"rejected", "completed"} {
		t.Run(status, func(t *testing.T) {
			c := newClosing(t)
			one := attachLink(c.ps, "one")
			c.ask("one", bash("r", "ls"))
			meta := c.close(42, status)
			m := serversOf(c.ps)
			if !m.HoldsCard(701) || m.HoldsCard(702) {
				t.Fatal("the card waited on is not the one held")
			}
			// Metadata that says no task closed it refuses nothing.
			for _, other := range []string{`{`, `{"status":"deny"}`, `{"status":"allow","taskClosed":"rejected"}`} {
				m.RefuseCardRequest(ctx, 701, []byte(other))
			}
			wantSent(t, one)

			m.RefuseCardRequest(ctx, 701, meta)
			m.RefuseCardRequest(ctx, 701, meta)
			wantSent(t, one, "r=deny")
			c.want(t, 42, "deny")
			if got := c.rowStatuses(); got != "denied" {
				t.Errorf("rows say %q", got)
			}
			if m.HoldsCard(701) {
				t.Error("the request is still held")
			}

			// A late allow says why it was not used, and allows nothing.
			for name, v := range map[string]entity.PermissionVerdict{
				"by card": onCard(42, 701, "allow"),
				"by id":   byID(42, "r", "allow_always"),
			} {
				if err := c.ps.SendPermissionVerdict(ctx, v); !errors.Is(err, errTaskClosed(status)) {
					t.Errorf("%s: %v", name, err)
				}
			}
			wantSent(t, one, "r=deny")
			c.want(t, 42, "deny")
		})
	}
	t.Run("an answer for no card is only expired", func(t *testing.T) {
		c := newClosing(t)
		wantExpired(t, c.ps.SendPermissionVerdict(ctx, byID(0, "zz", "allow")))
		if err := c.ps.SendPermissionVerdict(ctx, onCard(99, 5, "allow")); !errors.Is(err, ErrTaskGone) {
			t.Errorf("a task that is not there: %v", err)
		}
		wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")))
	})
}

// The card is closed before the server hears of it: the answer that comes in
// between is refused all the same.
func TestAnAllowAfterItsTaskClosedRefuses(t *testing.T) {
	ctx := context.Background()
	c := newClosing(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.close(42, "completed")

	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, errTaskClosed("completed")) {
		t.Fatalf("err = %v", err)
	}
	wantSent(t, one, "r=deny")
	c.want(t, 42, "deny")
	if got := c.rowStatuses(); got != "denied" || serversOf(c.ps).HoldsCard(701) {
		t.Errorf("rows say %q, held %v", got, serversOf(c.ps).HoldsCard(701))
	}
}

// Another server took the task away, unheard here: nothing of it is allowed.
// Only a moved one still has its card.
func TestAnAllowForATaskThatLeftTheWorkspace(t *testing.T) {
	for name, gone := range map[string]bool{"moved": false, "deleted": true} {
		t.Run(name, func(t *testing.T) {
			c := newClosing(t)
			one := attachLink(c.ps, "one")
			saved := 0
			c.ps.allowTool = func(context.Context, string) ([]string, error) {
				saved++
				return nil, nil
			}
			c.ask("one", bash("r", "ls"))
			c.mu.Lock()
			c.readErr = entity.ErrNotFound
			c.mu.Unlock()
			if gone {
				c.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return entity.ErrNotFound }
			}

			err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow_always"))
			want, row := error(ErrTaskGone), "cancelled"
			if gone {
				want, row = errTaskClosed("deleted"), "denied"
			}
			if !errors.Is(err, want) || saved != 0 {
				t.Fatalf("err = %v, rules saved %d", err, saved)
			}
			wantSent(t, one, "r=deny")
			if got := c.rowStatuses(); got != row || serversOf(c.ps).HoldsCard(701) {
				t.Errorf("rows say %q, held %v", got, serversOf(c.ps).HoldsCard(701))
			}
		})
	}
}

// The task closes as the card is posted, before the request knows its card:
// the event of the close finds nothing to refuse.
func TestARequestWhoseTaskClosesAsItIsAskedIsRefused(t *testing.T) {
	c := newClosing(t)
	one := attachLink(c.ps, "one")
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chatID, text string, atts []entity.Attachment, metadata any) (int64, error) {
		id, err := post(ctx, chatID, text, atts, metadata)
		c.close(42, "rejected")
		return id, err
	}
	c.ask("one", bash("r", "ls"))
	wantSent(t, one, "r=deny")
	c.want(t, 42, "deny")
	if got := c.rowStatuses(); got != "denied" || serversOf(c.ps).HoldsCard(701) {
		t.Errorf("rows say %q, held %v", got, serversOf(c.ps).HoldsCard(701))
	}
}

// One asked on a task already closed is the person's to decide.
func TestARequestAskedOnAClosedTaskIsAsked(t *testing.T) {
	c := newClosing(t)
	one := attachLink(c.ps, "one")
	c.close(42, "completed")
	c.ask("one", bash("r", "ls"))
	wantSent(t, one)
	c.want(t, 42, "pending")
}

// An allow the agent had not got yet becomes a refusal.
func TestAHeldAllowIsNotDeliveredOnceItsTaskCloses(t *testing.T) {
	ctx := context.Background()
	c := newClosing(t)
	away := true
	one := &fakeLink{id: "one"}
	c.ps.AttachAgentLink(&raceLink{fakeLink: one, during: func() bool { return !away }})
	c.ask("one", bash("r", "ls"))
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
		t.Fatalf("err = %v", err)
	}
	meta := c.close(42, "rejected")
	away = false
	serversOf(c.ps).RefuseCardRequest(ctx, 701, meta)
	wantSent(t, one, "r=allow", "r=deny") // the first is the one that failed
	c.want(t, 42, "deny")
}

func TestADeletedTaskRefusesItsWaitingRequests(t *testing.T) {
	ctx := context.Background()
	c := newClosing(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.ask("one", bash("q", "make"))
	m := serversOf(c.ps)
	m.RefuseTaskRequests(ctx, 43)
	wantSent(t, one)
	delete(c.msgs, 42)
	m.RefuseTaskRequests(ctx, 42)
	wantSent(t, one, "r=deny", "q=deny")
	if m.HoldsCard(701) || m.HoldsCard(702) {
		t.Error("a request of the deleted task is still held")
	}
}

// A call answered or closed meanwhile is left alone.
func TestRefusingAnEndedCallDoesNothing(t *testing.T) {
	c := newClosing(t)
	one := attachLink(c.ps, "one")
	call := fileAsked(c.ps, "one", 42, 701, bash("r", "ls"))
	c.ps.endCall(call, callClosed)
	c.ps.refuseIfOpen(context.Background(), call, false)
	wantSent(t, one)
}

// A server that has just started refuses what closing the task refused before
// it, asking nobody again.
func TestAskedAgainAfterItsTaskClosed(t *testing.T) {
	before := newClosing(t)
	before.ask("one", bash("r", "ls"))
	before.close(42, "rejected")

	restarted := func(t *testing.T) (*closing, *fakeLink) {
		c := newCards(t)
		c.msgs = map[int64][]entity.Message{42: append([]entity.Message(nil), before.msgs[42]...)}
		again := reading(c, maps.Clone(before.closed))
		three := attachLink(c.ps, "three")
		c.ps.sessionTasks["three"] = 42
		return again, three
	}

	t.Run("still closed", func(t *testing.T) {
		c, three := restarted(t)
		c.ask("three", bash("r", "ls"))
		wantSent(t, three, "r=deny")
		c.want(t, 42, "deny") // and no new card
	})
	t.Run("reopened", func(t *testing.T) {
		c, three := restarted(t)
		delete(c.closed, 42)
		c.ask("three", bash("r", "ls"))
		wantSent(t, three)
		c.want(t, 42, "deny pending")
	})
	t.Run("another call", func(t *testing.T) {
		c, three := restarted(t)
		c.ask("three", bash("r", "make"))
		wantSent(t, three)
		c.want(t, 42, "deny pending")
	})
	t.Run("the card was answered by the person", func(t *testing.T) {
		c, three := restarted(t)
		_ = c.ps.updateMessageMetadata(context.Background(), 42, 701, map[string]any{"taskClosed": ""})
		c.ask("three", bash("r", "ls"))
		wantSent(t, three)
		c.want(t, 42, "deny pending")
	})
	t.Run("the thread cannot be read", func(t *testing.T) {
		c, _ := restarted(t)
		c.ps.getTaskRow = func(context.Context, int64) (entity.Task, error) {
			return entity.Task{ID: 42, Status: "rejected"}, nil
		}
		c.ps.getTask = func(context.Context, int64) (entity.Task, error) {
			return entity.Task{}, errNoDatabase
		}
		if got, _ := c.ps.refusedCard(context.Background(), 42, bash("r", "ls")); got != 0 {
			t.Errorf("card %d", got)
		}
	})
}

// A turn taken over is handed the refusal, held allow or not.
func TestATakenRequestOfAClosedTaskIsRefused(t *testing.T) {
	ctx := context.Background()
	for name, metadata := range map[string]string{
		"waiting":      `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"deny","taskClosed":"rejected"}`,
		"allowed held": `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"deny","taskClosed":"completed","heldForAgent":true}`,
		// The allow read the card just before the task closed, and wrote after.
		"allowed as it closed": `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow","taskClosed":"rejected","heldForAgent":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			m := newMoving(t)
			m.says(5, 1, "agent", metadata)
			attachLink(m.ps, "acp1:new")
			id, behavior := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {})
			if id != "acp1:old:s1:c1" || behavior != "deny" {
				t.Errorf("TakenRequest = %q, %q", id, behavior)
			}
			if held := m.card(t, 5)["heldForAgent"]; held != nil {
				t.Errorf("still held: %v", held)
			}
			if status := m.card(t, 5)["status"]; status != "deny" {
				t.Errorf("the card says %v", status)
			}
		})
	}
}

// The turn is taken over before this server hears that the task closed: an
// allow it still keeps for the agent is not handed out.
func TestATakenRequestKeptHereIsRefusedOnceItsTaskCloses(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`)
	attachLink(m.ps, "acp1:new")
	call := fileAsked(m.ps, "acp1:old", 42, 5, agentlink.PermissionRequest{RequestID: "acp1:old:s1:c1", ToolName: "Bash", Description: "ls", InputPreview: "{}"})
	call.answer, call.row = entity.PermissionVerdict{Behavior: "allow"}, 9
	_ = m.ps.updateMessageMetadata(ctx, 42, 5, map[string]any{"status": "deny", "taskClosed": "rejected"})

	id, behavior := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {})
	if id != "acp1:old:s1:c1" || behavior != "deny" {
		t.Errorf("TakenRequest = %q, %q", id, behavior)
	}
	if status := m.card(t, 5)["status"]; status != "deny" {
		t.Errorf("the card says %v", status)
	}
	if len(m.statuses) == 0 || m.statuses[len(m.statuses)-1] != "9|denied" {
		t.Errorf("rows say %q", m.statuses)
	}
	if m.ps.callsWhere(func(c *permissionCall) bool { return c == call }) != nil {
		t.Error("the request is still held")
	}
}

// After a restart a request goes on on the card it had: a task that closes
// just then finds no request on it.
func TestARequestWhoseTaskClosesAsItIsAskedAgainIsRefused(t *testing.T) {
	c := newClosing(t)
	c.ask("one", bash("r", "ls"))
	c.ps.calls = nil // the restart
	three := attachLink(c.ps, "three")
	c.ps.sessionTasks["three"] = 42
	read := c.ps.getTask
	c.ps.getTaskRow = read
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		task, err := read(ctx, id)
		if err == nil && openCard(task, bash("r", "ls")) != 0 {
			c.close(42, "rejected")
		}
		return task, err
	}
	c.ask("three", bash("r", "ls"))
	wantSent(t, three, "r=deny")
	c.want(t, 42, "deny")
	if serversOf(c.ps).HoldsCard(701) {
		t.Error("the request is still held")
	}
}
