// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// fakeSessions is an AgentSessionStore over a map, failing saves with fail.
type fakeSessions struct {
	kept  map[int64]agentlink.Session
	fail  error
	asked string   // the agent the last Get or CutTurns asked for
	turns []string // "taskID|running", as SetTurn marked them
	cut   []agentlink.CutTurn
	taken bool                       // StartCarryOn reports another took it
	carry []string                   // "start|taskID" and "raise|taskID|atLeast"
	chose map[int64]agentlink.Choice // the choice each task was created with, for choiceFor
	// choiceFor is the agent the choices are for: "claude-acp" when empty.
	choiceFor string
	named     map[int64]string // the agent NameTaskAgent recorded on each task
	namedFrom int64            // the agent the last NameTaskAgent moved a task from
	nameErr   error
}

// AgentID files a name as the real store does: one id per name, none for
// no name.
func (f *fakeSessions) AgentID(name string) int64 {
	if name == "" {
		return 0
	}
	h := fnv.New64a()
	h.Write([]byte(name))
	return int64(h.Sum64() >> 1)
}

func (f *fakeSessions) NameTaskAgent(_ context.Context, taskID, from int64, agent string) error {
	if f.nameErr != nil {
		return f.nameErr
	}
	if f.named == nil {
		f.named = map[int64]string{}
	}
	f.named[taskID] = agent
	f.namedFrom = from
	return nil
}

func (f *fakeSessions) Choice(_ context.Context, taskID int64, agent string) (agentlink.Choice, bool) {
	f.asked = agent
	c, ok := f.chose[taskID]
	return c, ok && agent == cmp.Or(f.choiceFor, "claude-acp")
}

func (f *fakeSessions) Get(_ context.Context, taskID int64, agent string) (agentlink.Session, bool) {
	f.asked = agent
	k, ok := f.kept[taskID]
	return k, ok
}

func (f *fakeSessions) SetTurn(_ context.Context, taskID int64, at time.Time) error {
	if f.fail != nil {
		return f.fail
	}
	f.turns = append(f.turns, fmt.Sprintf("%d|%v", taskID, !at.IsZero()))
	return nil
}

func (f *fakeSessions) SetHeard(_ context.Context, taskID int64) error {
	f.turns = append(f.turns, fmt.Sprintf("%d|heard", taskID))
	return f.fail
}

func (f *fakeSessions) CutTurns(_ context.Context, agent string) ([]agentlink.CutTurn, error) {
	f.asked = agent
	return f.cut, f.fail
}

func (f *fakeSessions) StartCarryOn(_ context.Context, t agentlink.CutTurn, _ time.Time) (bool, error) {
	f.carry = append(f.carry, fmt.Sprintf("start|%d", t.TaskID))
	return !f.taken, f.fail
}

func (f *fakeSessions) RaiseCarryOns(_ context.Context, taskID int64, atLeast int) error {
	f.carry = append(f.carry, fmt.Sprintf("raise|%d|%d", taskID, atLeast))
	return f.fail
}

// cutTasks is one cut turn per task.
func cutTasks(ids ...int64) []agentlink.CutTurn {
	var cut []agentlink.CutTurn
	for _, id := range ids {
		cut = append(cut, agentlink.CutTurn{TaskID: id})
	}
	return cut
}

func (f *fakeSessions) Save(_ context.Context, taskID int64, s agentlink.Session) error {
	if f.fail != nil {
		return f.fail
	}
	f.kept[taskID] = s
	return nil
}

func TestAgentSessions(t *testing.T) {
	ctx := context.Background()

	t.Run("with no store, nothing is kept and nothing is found", func(t *testing.T) {
		ps := &WorkspaceServer{}
		ps.SaveAgentSession(ctx, 1, agentlink.Session{SessionID: "s-1"})
		if _, ok := ps.AgentSession(ctx, 1, "claude-acp"); ok {
			t.Fatal("a server with no store found a session")
		}
	})

	t.Run("a session is kept in the store, and read back for its agent", func(t *testing.T) {
		store := &fakeSessions{kept: map[int64]agentlink.Session{}}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		want := agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}
		ps.SaveAgentSession(ctx, 1, want)
		if got, ok := ps.AgentSession(ctx, 1, "claude-acp"); !ok || got != want || store.asked != "claude-acp" {
			t.Fatalf("AgentSession = %+v, %v for %q; want %+v for claude-acp", got, ok, store.asked, want)
		}
	})

	t.Run("a task's choice is read from the store for its agent", func(t *testing.T) {
		ps := &WorkspaceServer{}
		if _, ok := ps.AgentChoice(ctx, 1, "claude-acp"); ok {
			t.Fatal("a server with no store found a choice")
		}
		want := agentlink.Choice{Model: "opus", Effort: "high"}
		store := &fakeSessions{chose: map[int64]agentlink.Choice{1: want}}
		ps.SetAgentSessions(store)
		if got, ok := ps.AgentChoice(ctx, 1, "claude-acp"); !ok || got != want || store.asked != "claude-acp" {
			t.Fatalf("AgentChoice = %+v, %v for %q; want %+v for claude-acp", got, ok, store.asked, want)
		}
		if _, ok := ps.AgentChoice(ctx, 1, "gemini"); ok {
			t.Fatal("another agent was handed the choice")
		}
		// By the id it was started as, when the task names it so.
		if got, ok := ps.AgentChoice(ctx, 1, "claude", "", "claude-acp"); !ok || got != want {
			t.Fatalf("AgentChoice by its id = %+v, %v; want %+v", got, ok, want)
		}
	})

	t.Run("a session the store cannot keep is only logged", func(t *testing.T) {
		store := &fakeSessions{kept: map[int64]agentlink.Session{}, fail: errors.New("database unavailable")}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.SaveAgentSession(ctx, 1, agentlink.Session{SessionID: "s-1"})
		if len(store.kept) != 0 {
			t.Fatalf("kept %+v, want nothing", store.kept)
		}
	})
}

func TestAgentSessionStateIsPublished(t *testing.T) {
	ps, sub := newLinkServer(t)
	ps.HandleAgentSessionState(context.Background(), "acp1:A", 42, agentlink.SessionResuming)
	evt := readEvent(t, sub)
	if evt.Type != "agent.session" || evt.Payload["taskId"] != monoflake.ID(42).String() ||
		evt.Payload["workspaceId"] != monoflake.ID(100).String() || evt.Payload["state"] != "resuming" {
		t.Fatalf("published %+v, want task 42's session resuming", evt)
	}
}

func TestAgentTurnMarks(t *testing.T) {
	ctx := context.Background()

	t.Run("with no store, nothing is marked and nothing was cut", func(t *testing.T) {
		ps := &WorkspaceServer{}
		ps.MarkAgentTurn(ctx, 1, time.Now())
		ps.MarkAgentHeard(ctx, 1)
		if ids, _ := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); ids != nil {
			t.Fatalf("CutAgentTurns = %v, want none", ids)
		}
		if ps.StartCarryOn(ctx, agentlink.CutTurn{TaskID: 1}, time.Now()) {
			t.Fatal("a carry-on started with nowhere to count it")
		}
		ps.RaiseCarryOns(ctx, 1, 5)
	})

	t.Run("a carry-on is the caller's only when the store counted it", func(t *testing.T) {
		store := &fakeSessions{}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		if !ps.StartCarryOn(ctx, agentlink.CutTurn{TaskID: 1}, time.Now()) {
			t.Fatal("a counted carry-on was refused")
		}
		store.taken = true
		if ps.StartCarryOn(ctx, agentlink.CutTurn{TaskID: 2}, time.Now()) {
			t.Fatal("a carry-on another took was started")
		}
		store.taken, store.fail = false, errors.New("database unavailable")
		if ps.StartCarryOn(ctx, agentlink.CutTurn{TaskID: 3}, time.Now()) {
			t.Fatal("a carry-on that could not be counted was started")
		}
		ps.RaiseCarryOns(ctx, 3, 5)
		if !slices.Equal(store.carry, []string{"start|1", "start|2", "start|3", "raise|3|5"}) {
			t.Fatalf("asked the store %q", store.carry)
		}
	})

	t.Run("turns are marked in the store, and its cut ones listed for the agent", func(t *testing.T) {
		store := &fakeSessions{cut: cutTasks(7, 9)}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.MarkAgentTurn(ctx, 1, time.Now())
		ps.MarkAgentHeard(ctx, 1)
		ps.MarkAgentTurn(ctx, 1, time.Time{})
		if !slices.Equal(store.turns, []string{"1|true", "1|heard", "1|false"}) {
			t.Fatalf("marked %q, want started then ended", store.turns)
		}
		if ids, _ := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); !slices.Equal(ids, cutTasks(7, 9)) || store.asked != "claude-acp" {
			t.Fatalf("CutAgentTurns = %v for %q, want [7 9] for claude-acp", ids, store.asked)
		}
	})

	t.Run("a store that fails is only logged", func(t *testing.T) {
		store := &fakeSessions{fail: errors.New("database unavailable")}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.MarkAgentTurn(ctx, 1, time.Now())
		ps.MarkAgentHeard(ctx, 1)
		if ids, _ := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); len(ids) != 0 {
			t.Fatalf("CutAgentTurns = %v, want none", ids)
		}
	})
}

// A task another attached link is running is not cut, nor handed to a second
// link; the asking link's own tasks are.
func TestCutAgentTurnsSkipsOtherLinksTasks(t *testing.T) {
	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(&fakeSessions{cut: cutTasks(7, 9, 11)})
	other, asking := &fakeLink{id: "acp1:OLD", owns: map[int64]bool{9: true}}, &fakeLink{id: "acp1:NEW", owns: map[int64]bool{11: true}}
	ps.AttachAgentLink(other)
	ps.AttachAgentLink(asking)
	if ids, _ := ps.CutAgentTurns(context.Background(), "acp1:NEW", "claude-acp"); !slices.Equal(ids, cutTasks(7, 11)) {
		t.Fatalf("CutAgentTurns = %v, want [7 11]: 9 runs on the other link", ids)
	}
}

// A task stopped while its cut turn waits to be carried on is not started
// again once its agent is back, even with no agent connected to stop.
func TestStopEndsACutTurn(t *testing.T) {
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	ps.SendCancelNotification(context.Background(), 5)
	if !slices.Equal(store.turns, []string{"5|false"}) {
		t.Fatalf("marked %q, want the turn ended", store.turns)
	}
}

// A cut turn waiting to be carried on is not asked for an update: the answer
// would end it. Any other ongoing task still is.
func TestStatusCheckLeavesACutTurnToItsCarryOn(t *testing.T) {
	for name, c := range map[string]struct {
		cut   []agentlink.CutTurn
		holds bool
		agent string
		want  int
	}{
		"waiting to be carried on":    {cut: cutTasks(5), agent: "codex", want: 0},
		"being carried on":            {cut: cutTasks(5), agent: "codex", holds: true, want: 1},
		"another task's turn was cut": {cut: cutTasks(6), agent: "codex", want: 1},
		"an agent that gave no name":  {cut: cutTasks(5), want: 1},
		"nothing was cut":             {agent: "codex", want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ps := pushServer(t)
			ps.agentIdentities = make(map[string]agentlink.ClientInfo)
			ps.SetAgentSessions(&fakeSessions{cut: c.cut})
			l := &fakeLink{id: "acp1:a", free: 1, holds: map[int64]bool{5: c.holds}}
			ps.AttachAgentLink(l)
			ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Name: c.agent})
			ps.pollOnce(pendingTaskRepo(entity.Task{ID: 5, Status: "ongoing", Assignee: "agent"}))
			if len(l.tasks) != c.want {
				t.Fatalf("sent %q, want %d status checks", l.tasks, c.want)
			}
		})
	}
}

// What was missed is what a person wrote since the turn's own message, as the
// agent is told of it live.
func TestMissedMessages(t *testing.T) {
	ctx := context.Background()
	at := time.Now()
	person := func(id int64, text string, d time.Duration) entity.Message {
		return entity.Message{ID: id, Sender: "human", Text: text, CreatedAt: at.Add(d)}
	}
	agent := func(id int64, d time.Duration) entity.Message {
		return entity.Message{ID: id, Sender: "agent", Text: "working", CreatedAt: at.Add(d)}
	}
	files := entity.Message{ID: 9, Sender: "slack", CreatedAt: at.Add(time.Minute), Attachments: []entity.Attachment{
		{ID: "f1", Filename: "a.png", MimeType: "image/png", URL: "https://files/a.png"}, {ID: "f2", Filename: "b.txt", MimeType: "text/plain"}}}
	click := person(9, "Submit", time.Minute)
	click.MetadataJSON = []byte(`{"a2uiAction":{"name":"send","context":{"env":"prod"}}}`)

	for name, c := range map[string]struct {
		msgs []entity.Message
		want []agentlink.Message
	}{
		"nothing but the turn's own message":        {msgs: []entity.Message{person(1, "older", -time.Hour), agent(2, -time.Minute), person(3, "go", -time.Millisecond), agent(4, time.Second)}},
		"nothing in a turn the task itself started": {msgs: []entity.Message{agent(1, time.Second)}},
		"what came later, but not what is handed over after": {
			msgs: []entity.Message{person(9, "queued behind", 3*time.Minute), person(4, "stop using X", time.Minute), agent(3, time.Second), person(2, "go", -time.Millisecond)},
			want: []agentlink.Message{{Text: "stop using X"}},
		},
		"what came later in a turn the task itself started": {
			msgs: []entity.Message{agent(1, time.Second), person(2, "stop using X", time.Minute)},
			want: []agentlink.Message{{Text: "stop using X"}},
		},
		"one written while the turn's own was handed over, with it": {
			msgs: []entity.Message{agent(1, -time.Minute), person(2, "go", -60*time.Millisecond), person(3, "not X", -30*time.Millisecond), agent(4, time.Second)},
			want: []agentlink.Message{{Text: "go"}, {Text: "not X"}},
		},
		"files": {
			msgs: []entity.Message{files},
			want: []agentlink.Message{{Text: "\nAttachments:\n  - id=f1 name=a.png type=image/png url=https://files/a.png\n  - id=f2 name=b.txt type=text/plain",
				Attachments: []agentlink.Attachment{{Name: "a.png", MimeType: "image/png", URL: "https://files/a.png"}}}},
		},
		"a click on a card, with what was entered": {
			msgs: []entity.Message{click},
			want: []agentlink.Message{{Text: "Submit\n[A2UI action] {\"name\":\"send\",\"context\":{\"env\":\"prod\"}}"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ps := &WorkspaceServer{getTask: func(_ context.Context, id int64) (entity.Task, error) {
				return entity.Task{ID: id, Messages: c.msgs}, nil
			}}
			if got, err := ps.MissedMessages(ctx, 42, at, at.Add(2*time.Minute)); err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("MissedMessages = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}

	ps := &WorkspaceServer{getTask: func(context.Context, int64) (entity.Task, error) {
		return entity.Task{}, errors.New("database unavailable")
	}}
	if _, err := ps.MissedMessages(ctx, 42, at, at); err == nil {
		t.Fatal("an unreadable task was taken for nothing missed")
	}
}
