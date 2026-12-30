// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	moves []agentlink.CutTurn        // MovableTurns
	taken bool                       // StartCarryOn reports another took it
	carry []string                   // "start|taskID" and "raise|taskID|atLeast"
	chose map[int64]agentlink.Choice // the choice each task was created with, for choiceFor
	// choiceFor is the agent the choices are for: "claude-acp" when empty.
	choiceFor string
	named     map[int64]string // the agent NameTaskAgent recorded on each task
	namedFrom int64            // the agent the last NameTaskAgent moved a task from
	nameErr   error

	running  *agentlink.CutTurn // the turn marked, nil for none
	claimErr error              // TakeOver and EndTurn fail with it
	calls    map[string][]agentlink.TakenCall
	callsErr error
	marked   []agentlink.MarkedTurn
	unkept   bool // no session is kept to mark a turn on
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

func (f *fakeSessions) Get(_ context.Context, taskID int64, agent string) (agentlink.Session, bool, error) {
	f.asked = agent
	k, ok := f.kept[taskID]
	return k, ok, f.fail
}

func (f *fakeSessions) SetTurn(_ context.Context, taskID int64, at time.Time) (bool, error) {
	if f.fail != nil {
		return false, f.fail
	}
	f.turns = append(f.turns, fmt.Sprintf("%d|%v", taskID, !at.IsZero()))
	if at.IsZero() {
		f.running = nil
	}
	return !f.unkept, nil
}

func (f *fakeSessions) Turn(context.Context, int64) (agentlink.CutTurn, bool, error) {
	if f.running == nil {
		return agentlink.CutTurn{}, false, f.fail
	}
	return *f.running, true, f.fail
}

func (f *fakeSessions) MarkedTurns(context.Context) ([]agentlink.MarkedTurn, error) {
	return f.marked, f.fail
}

func (f *fakeSessions) TakeOver(_ context.Context, t agentlink.CutTurn) (bool, error) {
	if f.claimErr != nil {
		return false, f.claimErr
	}
	if f.running == nil || !t.Held(*f.running) {
		return false, nil
	}
	f.running.CarryOns++
	return true, nil
}

func (f *fakeSessions) EndTurn(_ context.Context, t agentlink.CutTurn) (bool, error) {
	if f.claimErr != nil {
		return false, f.claimErr
	}
	if f.running == nil || !t.Held(*f.running) {
		return false, nil
	}
	f.running = nil
	return true, nil
}

func (f *fakeSessions) StartQuestion(_ context.Context, taskID int64, at time.Time) (bool, error) {
	if f.claimErr != nil || f.running != nil {
		return false, f.claimErr
	}
	f.running = &agentlink.CutTurn{TaskID: taskID, StartedAt: at, Asked: true}
	return true, nil
}

func (f *fakeSessions) TurnCalls(context.Context, agentlink.CutTurn) (map[string][]agentlink.TakenCall, error) {
	return f.calls, f.callsErr
}

func (f *fakeSessions) CutTurns(_ context.Context, agent string) ([]agentlink.CutTurn, error) {
	f.asked = agent
	return f.cut, f.fail
}

func (f *fakeSessions) MovableTurns(_ context.Context, agent string) ([]agentlink.CutTurn, error) {
	f.asked = agent
	return f.moves, f.fail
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
		if _, ok, _ := ps.AgentSession(ctx, 1, "claude-acp"); ok {
			t.Fatal("a server with no store found a session")
		}
	})

	t.Run("a session is kept in the store, and read back for its agent", func(t *testing.T) {
		store := &fakeSessions{kept: map[int64]agentlink.Session{}}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		want := agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}
		ps.SaveAgentSession(ctx, 1, want)
		if got, ok, _ := ps.AgentSession(ctx, 1, "claude-acp"); !ok || got != want || store.asked != "claude-acp" {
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
		if ids, _ := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); ids != nil {
			t.Fatalf("CutAgentTurns = %v, want none", ids)
		}
		if ids, _ := ps.MovableAgentTurns(ctx, "acp1:A", "claude-acp"); ids != nil {
			t.Fatalf("MovableAgentTurns = %v, want none", ids)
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
		ps.MarkAgentTurn(ctx, 1, time.Time{})
		if !slices.Equal(store.turns, []string{"1|true", "1|false"}) {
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
	ps.SetAgentSessions(&fakeSessions{moves: cutTasks(9, 12)})
	if ids, _ := ps.MovableAgentTurns(context.Background(), "acp1:NEW", "claude-acp"); !slices.Equal(ids, cutTasks(12)) {
		t.Fatalf("MovableAgentTurns = %v, want [12]: 9 runs on the other link", ids)
	}
}

// No cut turn is carried on in an archived workspace, which would refuse the
// agent's answer, nor counted; it is once the workspace is taken out again.
func TestStartCarryOnWaitsWhileArchived(t *testing.T) {
	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(&fakeSessions{cut: cutTasks(7)})
	archived := true // as another server left it
	ps.checkWritable = func(context.Context, bool) error {
		if archived {
			return ErrWorkspaceArchived
		}
		return nil
	}
	if ps.StartCarryOn(context.Background(), agentlink.CutTurn{TaskID: 7}, time.Now()) {
		t.Fatal("carried on in an archived workspace")
	}
	archived = false
	if !ps.StartCarryOn(context.Background(), agentlink.CutTurn{TaskID: 7}, time.Now()) {
		t.Fatal("not carried on once the workspace was taken out of the archive")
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

// An agent carrying a task on is given the task and its newest messages, the
// person's from further back, and none of what a turn reports of itself.
func TestCarryOnTask(t *testing.T) {
	ctx := context.Background()
	var msgs []entity.Message
	add := func(sender, text, metadata string) {
		msgs = append(msgs, entity.Message{ID: int64(len(msgs) + 1), Sender: sender, Text: text, MetadataJSON: []byte(metadata)})
	}
	for i := range 12 {
		add("human", fmt.Sprintf("person %d", i), "")
	}
	for i := range 12 {
		add("agent", fmt.Sprintf("progress %d", i), "")
		for _, typ := range []string{"permission_request", MessageTypeAgentThought, MessageTypeAgentUsage, MessageTypeAgentNotice} {
			add("agent", "not to be read", `{"type":"`+typ+`"}`)
		}
	}
	for range 10 {
		add("agent", "⚠️ The agent stopped: its process exited.", "")
	}
	add("agent", "Which region?", `{"type":"elicitation_request","status":"accept","content":{"region":"eu-west-1"}}`)
	add("human", "Submit", `{"a2uiAction":{"name":"send","context":{"env":"prod"}}}`)
	msgs = append(msgs, entity.Message{ID: 999, Sender: "slack", Text: "stop using X", Attachments: []entity.Attachment{{ID: "f1", Filename: "a.png"}}})
	slices.Reverse(msgs) // in no order to rely on

	ps := &WorkspaceServer{getTask: func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Status: "ongoing", Body: "Build it", Messages: msgs}, nil
	}}
	got, err := ps.CarryOnTask(ctx, 42)
	if err != nil {
		t.Fatal(err)
	}
	task, list, _ := strings.Cut(got, "\n\nNewest messages (9 older ones are left out: read them if you do not remember them):\n")
	if want := taskIDLine(entity.Task{ID: 42}) + "\nStatus: ongoing\nDetails: Build it"; task != want {
		t.Errorf("the task is %q, want %q", task, want)
	}
	var items []struct{ Text, Metadata string }
	if err := json.Unmarshal([]byte(list), &items); err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, i := range items {
		texts = append(texts, i.Text)
	}
	var want []string
	for i := 4; i < 12; i++ {
		want = append(want, fmt.Sprintf("person %d", i))
	}
	for i := 5; i < 12; i++ {
		want = append(want, fmt.Sprintf("progress %d", i))
	}
	want = append(want, "Which region?", "Submit", "stop using X")
	if !slices.Equal(texts, want) {
		t.Fatalf("given %q, want %q", texts, want)
	}
	for _, s := range []string{"eu-west-1", "prod", "a.png"} {
		if !strings.Contains(list, s) {
			t.Errorf("%q is missing from %s", s, list)
		}
	}

	ps.getTask = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{}, errors.New("database unavailable")
	}
	if _, err := ps.CarryOnTask(ctx, 42); err == nil {
		t.Fatal("an unreadable task was handed over")
	}
}

// Nothing is left out unsaid: what is too long is cut, with how much is gone.
func TestCarryOnTaskIsBounded(t *testing.T) {
	long := strings.Repeat("é", carryOnBodyRunes+7)
	ps := &WorkspaceServer{getTask: func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Body: long, Messages: []entity.Message{
			{ID: 1, Sender: "human", Text: long, MetadataJSON: []byte(`{"a2uiAction":{"context":"` + long + `"}}`)},
			{ID: 2, Sender: "human", Text: strings.Repeat("é", carryOnMessageRunes)}}}, nil
	}}
	got, err := ps.CarryOnTask(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(got); n > carryOnBodyRunes+3*carryOnMessageRunes+1000 {
		t.Errorf("the prompt is %d characters", n)
	}
	for _, s := range []string{
		"\nDetails: " + strings.Repeat("é", carryOnBodyRunes) + "… [7 more characters left out]\n",
		`"text":"` + strings.Repeat("é", carryOnMessageRunes) + fmt.Sprintf(`… [%d more characters left out]"`, carryOnBodyRunes+7-carryOnMessageRunes),
		`"text":"` + strings.Repeat("é", carryOnMessageRunes) + `"`,
		"\n\nNewest messages:\n",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %.60q… of %d bytes", s, len(s))
		}
	}
}
