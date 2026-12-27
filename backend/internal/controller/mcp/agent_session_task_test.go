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

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

func TestBlockEndedTask(t *testing.T) {
	ctx := context.Background()

	setup := func(t *testing.T, status map[int64]string) (*entryRecorder, *[]string) {
		rec := newEntryServer(t)
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: status[taskID]}, nil
		}
		updates := &[]string{}
		rec.ps.updateStatus = func(ctx context.Context, taskID int64, s string) (entity.Task, error) {
			*updates = append(*updates, monoflake.ID(taskID).String()+"="+s)
			return entity.Task{ID: taskID, Status: s}, nil
		}
		return rec, updates
	}

	t.Run("an ongoing task is blocked; one the agent moved on is left alone", func(t *testing.T) {
		rec, updates := setup(t, map[int64]string{1: "ongoing", 2: "completed", 3: "blocked", 4: "rejected"})
		attachLink(rec.ps, "acp1:a")
		var blocked []int64
		for _, id := range []int64{1, 2, 3, 4} {
			ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", id)
			if err != nil {
				t.Fatalf("BlockEndedTask(%d) returned %v", id, err)
			}
			if ok {
				blocked = append(blocked, id)
			}
		}
		if !slices.Equal(blocked, []int64{1}) || !slices.Equal(*updates, []string{monoflake.ID(1).String() + "=blocked"}) {
			t.Fatalf("blocked %v with updates %v, want only task 1", blocked, *updates)
		}
	})

	t.Run("a task another link holds is still worked on there", func(t *testing.T) {
		rec, updates := setup(t, map[int64]string{1: "ongoing"})
		attachLink(rec.ps, "acp1:a")
		other := &fakeLink{id: "acp1:b", owns: map[int64]bool{1: true}}
		rec.ps.AttachAgentLink(other)
		if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); ok || err != nil || len(*updates) != 0 {
			t.Fatalf("BlockEndedTask returned %v, %v with updates %v, want the task left alone", ok, err, *updates)
		}
	})

	// A relaunched agent comes back on a new link: the task is its again.
	t.Run("a task whose agent came back on another link stays ongoing; another agent's link does not keep it", func(t *testing.T) {
		store := &fakeSessions{}
		rec, updates := setup(t, map[int64]string{1: "ongoing"})
		rec.ps.SetAgentSessions(store)
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: "ongoing", ChosenAgentID: store.AgentID("codex-acp")}, nil
		}
		rec.ps.AttachAgentLink(&fakeLink{id: "acp1:b"})
		rec.ps.HandleAgentIdentity(ctx, "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
		if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); !ok || err != nil {
			t.Fatalf("BlockEndedTask returned %v, %v with another agent attached, want the task blocked", ok, err)
		}
		*updates = nil
		rec.ps.AttachAgentLink(&fakeLink{id: "acp1:c"})
		rec.ps.HandleAgentIdentity(ctx, "acp1:c", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
		for range 2 {
			if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); ok || err != nil || len(*updates) != 0 {
				t.Fatalf("BlockEndedTask returned %v, %v with updates %v, want the task left to its agent", ok, err, *updates)
			}
		}
		// The task is acp1:c's to settle as it ends, once.
		rec.ps.DetachAgentLink(ctx, "acp1:c")
		if left := rec.ps.TasksLeftTo("acp1:c"); !slices.Equal(left, []int64{1}) {
			t.Fatalf("TasksLeftTo gave %v, want [1]", left)
		}
		if left := rec.ps.TasksLeftTo("acp1:c"); left != nil {
			t.Fatalf("TasksLeftTo gave %v a second time, want nothing", left)
		}
	})

	t.Run("a link already gone keeps nothing for its agent", func(t *testing.T) {
		store := &fakeSessions{}
		rec, updates := setup(t, map[int64]string{1: "ongoing"})
		rec.ps.SetAgentSessions(store)
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: "ongoing"}, nil
		}
		if rec.ps.leaveTo("acp1:gone", 1) {
			t.Fatal("leaveTo filed a task for a link not attached")
		}
		if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); !ok || err != nil || len(*updates) != 1 {
			t.Fatalf("BlockEndedTask returned %v, %v with updates %v, want the task blocked", ok, err, *updates)
		}
		if got := rec.ps.TaskAgentContext(ctx, "acp1:gone"); got != ctx {
			t.Fatal("TaskAgentContext changed the context of a link that named no agent")
		}
	})

	t.Run("a read or a write that fails is reported", func(t *testing.T) {
		errDown := errors.New("database unavailable")
		rec, _ := setup(t, nil)
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) { return entity.Task{}, errDown }
		if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); ok || !errors.Is(err, errDown) {
			t.Fatalf("BlockEndedTask returned %v, %v, want the read error", ok, err)
		}
		rec, _ = setup(t, map[int64]string{1: "ongoing"})
		rec.ps.updateStatus = func(ctx context.Context, taskID int64, s string) (entity.Task, error) { return entity.Task{}, errDown }
		if ok, err := rec.ps.BlockEndedTask(ctx, "acp1:a", 1); ok || !errors.Is(err, errDown) {
			t.Fatalf("BlockEndedTask returned %v, %v, want the write error", ok, err)
		}
		if err := rec.ps.MarkTaskBlocked(ctx, "acp1:a", 1); !errors.Is(err, errDown) {
			t.Fatalf("MarkTaskBlocked returned %v, want the write error", err)
		}
	})
}

func TestAllowOutstandingRequests(t *testing.T) {
	ctx := context.Background()
	task := monoflake.ID(42).String()

	// A request asked while the task did not allow everything yet, then the
	// switch: the card is answered as the setting would have answered it.
	setup := func(t *testing.T) (*entryRecorder, *fakeLink, *bool, *[]string) {
		rec := newEntryServer(t)
		link := attachLink(rec.ps, "acp1:a")
		allowAll := new(bool)
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: "ongoing", AllowAllCommands: *allowAll}, nil
		}
		cards := &[]string{}
		rec.ps.updateMessageMetadata = func(ctx context.Context, taskID, messageID int64, metadata any) error {
			if m, ok := metadata.(map[string]any); ok {
				*cards = append(*cards, m["status"].(string))
			}
			return nil
		}
		rec.ps.HandlePermissionRequest(ctx, "acp1:a", agentlink.PermissionRequest{
			RequestID: "acp1:a:s1:t1", TaskID: task, ToolName: "task", Description: "task", InputPreview: "{}",
		})
		if posted := rec.postedMessages(); len(posted) != 1 || posted[0].metadata["status"] != "pending" {
			t.Fatalf("posted %v, want one pending card", posted)
		}
		return rec, link, allowAll, cards
	}

	t.Run("turning allow-all on allows what the task waits on", func(t *testing.T) {
		rec, link, allowAll, cards := setup(t)
		*allowAll = true
		if n := rec.ps.AllowOutstandingRequests(ctx, 42); n != 1 {
			t.Fatalf("allowed %d requests, want 1", n)
		}
		if _, _, verdicts := link.recorded(); !slices.Equal(verdicts, []string{"acp1:a:s1:t1=allow"}) {
			t.Fatalf("the link got %v, want the request allowed", verdicts)
		}
		if !slices.Equal(*cards, []string{"allow"}) {
			t.Fatalf("the card moved to %v, want allow", *cards)
		}
		if n := rec.ps.AllowOutstandingRequests(ctx, 42); n != 0 {
			t.Fatalf("allowed %d requests again, want none left", n)
		}
	})

	t.Run("turning it off, or a task that cannot be read, allows nothing", func(t *testing.T) {
		rec, link, _, _ := setup(t)
		if n := rec.ps.AllowOutstandingRequests(ctx, 42); n != 0 {
			t.Fatalf("allowed %d with allow-all off, want 0", n)
		}
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{}, errors.New("database unavailable")
		}
		if n := rec.ps.AllowOutstandingRequests(ctx, 42); n != 0 {
			t.Fatalf("allowed %d for a task it could not read, want 0", n)
		}
		if _, _, verdicts := link.recorded(); len(verdicts) != 0 {
			t.Fatalf("the link got %v, want nothing", verdicts)
		}
	})

	t.Run("a verdict that cannot be delivered is not counted", func(t *testing.T) {
		rec, _, allowAll, _ := setup(t)
		*allowAll = true
		rec.ps.DetachAgentLink(ctx, "acp1:a")
		if n := rec.ps.AllowOutstandingRequests(ctx, 42); n != 0 {
			t.Fatalf("allowed %d with the asking link gone, want 0", n)
		}
	})

	t.Run("the manager reaches only a server this instance runs", func(t *testing.T) {
		rec, link, allowAll, _ := setup(t)
		*allowAll = true
		m := NewManager(func(int64, string) *WorkspaceServer { t.Fatal("a server was created"); return nil })
		if n := m.AllowOutstandingRequests(ctx, 100, 42); n != 0 {
			t.Fatalf("allowed %d with no server, want 0", n)
		}
		m.servers[100] = rec.ps
		if n := m.AllowOutstandingRequests(ctx, 100, 42); n != 1 {
			t.Fatalf("allowed %d through the manager, want 1", n)
		}
		if _, _, verdicts := link.recorded(); len(verdicts) != 1 {
			t.Fatalf("the link got %v, want one verdict", verdicts)
		}
	})

	t.Run("a switch made while the card was being posted still answers it", func(t *testing.T) {
		rec := newEntryServer(t)
		link := attachLink(rec.ps, "acp1:a")
		reads := 0
		// Status reads are apart: only reads of the thread are counted.
		rec.ps.getTaskRow = func(_ context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: "ongoing"}, nil
		}
		rec.ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) {
			reads++ // the third read is the check after the card is posted
			return entity.Task{ID: taskID, Status: "ongoing", AllowAllCommands: reads >= 3}, nil
		}
		var cards []string
		rec.ps.updateMessageMetadata = func(ctx context.Context, taskID, messageID int64, metadata any) error {
			cards = append(cards, metadata.(map[string]any)["status"].(string))
			return nil
		}
		rec.ps.HandlePermissionRequest(ctx, "acp1:a", agentlink.PermissionRequest{
			RequestID: "acp1:a:s1:t2", TaskID: task, ToolName: "task", Description: "task", InputPreview: "{}",
		})
		if _, _, verdicts := link.recorded(); !slices.Equal(verdicts, []string{"acp1:a:s1:t2=allow"}) {
			t.Fatalf("the link got %v, want the request allowed", verdicts)
		}
		if !slices.Equal(cards, []string{"allow"}) {
			t.Fatalf("the card moved to %v, want allow", cards)
		}
	})

	t.Run("a second verdict while one is being delivered is refused", func(t *testing.T) {
		rec, link, _, _ := setup(t)
		call := callNamed(rec.ps, "acp1:a:s1:t1")
		if err := rec.ps.SendPermissionVerdict(ctx, byID(42, "acp1:a:s1:t1", "deny")); err != nil {
			t.Fatalf("SendPermissionVerdict returned %v, want it delivered", err)
		}
		// It found the call open, and had to wait for the first one.
		err := rec.ps.answerCall(ctx, call, byID(42, "acp1:a:s1:t1", "allow"), verdictFromHuman)
		if err == nil || !strings.Contains(err.Error(), "(expired)") {
			t.Fatalf("the second verdict returned %v, want it refused as expired", err)
		}
		if _, _, verdicts := link.recorded(); !slices.Equal(verdicts, []string{"acp1:a:s1:t1=deny"}) {
			t.Fatalf("the link got %v, want one deny", verdicts)
		}
	})
}
