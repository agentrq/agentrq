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
	"slices"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// fakeSessions is an AgentSessionStore over a map, failing saves with fail.
type fakeSessions struct {
	kept  map[int64]agentlink.Session
	fail  error
	asked string   // the agent the last Get or CutTurns asked for
	turns []string // "taskID|running", as SetTurn marked them
	cut   []int64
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

func (f *fakeSessions) SetTurn(_ context.Context, taskID int64, running bool) error {
	if f.fail != nil {
		return f.fail
	}
	f.turns = append(f.turns, fmt.Sprintf("%d|%v", taskID, running))
	return nil
}

func (f *fakeSessions) CutTurns(_ context.Context, agent string) ([]int64, error) {
	f.asked = agent
	return f.cut, f.fail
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
		ps.MarkAgentTurn(ctx, 1, true)
		if ids := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); ids != nil {
			t.Fatalf("CutAgentTurns = %v, want none", ids)
		}
	})

	t.Run("turns are marked in the store, and its cut ones listed for the agent", func(t *testing.T) {
		store := &fakeSessions{cut: []int64{7, 9}}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.MarkAgentTurn(ctx, 1, true)
		ps.MarkAgentTurn(ctx, 1, false)
		if !slices.Equal(store.turns, []string{"1|true", "1|false"}) {
			t.Fatalf("marked %q, want started then ended", store.turns)
		}
		if ids := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); !slices.Equal(ids, []int64{7, 9}) || store.asked != "claude-acp" {
			t.Fatalf("CutAgentTurns = %v for %q, want [7 9] for claude-acp", ids, store.asked)
		}
	})

	t.Run("a store that fails is only logged", func(t *testing.T) {
		store := &fakeSessions{fail: errors.New("database unavailable")}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.MarkAgentTurn(ctx, 1, true)
		if ids := ps.CutAgentTurns(ctx, "acp1:A", "claude-acp"); len(ids) != 0 {
			t.Fatalf("CutAgentTurns = %v, want none", ids)
		}
	})
}

// A task another attached link is running is not cut, nor handed to a second
// link; the asking link's own tasks are.
func TestCutAgentTurnsSkipsOtherLinksTasks(t *testing.T) {
	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(&fakeSessions{cut: []int64{7, 9, 11}})
	other, asking := &fakeLink{id: "acp1:OLD", owns: map[int64]bool{9: true}}, &fakeLink{id: "acp1:NEW", owns: map[int64]bool{11: true}}
	ps.AttachAgentLink(other)
	ps.AttachAgentLink(asking)
	if ids := ps.CutAgentTurns(context.Background(), "acp1:NEW", "claude-acp"); !slices.Equal(ids, []int64{7, 11}) {
		t.Fatalf("CutAgentTurns = %v, want [7 11]: 9 runs on the other link", ids)
	}
}
