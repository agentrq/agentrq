// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

func storedMemory(name, content string) model.Memory {
	now := time.Now()
	return model.Memory{
		ID: 900, CreatedAt: now, UpdatedAt: now,
		UserID: testUserID, WorkspaceID: 1, Name: name, Content: content,
	}
}

func TestListMemories_ReportsSizeWithoutTheContent(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(true, nil)
	expectOwnWorkspace(e, 1)
	e.repo.EXPECT().ListMemoriesByWorkspace(gomock.Any(), testUserID, int64(1)).Return([]model.Memory{
		storedMemory("MEMORY.md", "# Index"),
		storedMemory("deploys.md", "how we ship"),
	}, nil)

	rs, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{
		WorkspaceID: 1, UserID: testUserIDStr,
	})

	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if len(rs.Memories) != 2 {
		t.Fatalf("expected 2 memories, got %d", len(rs.Memories))
	}
	for _, m := range rs.Memories {
		// A workspace's memories run to 16 KiB each; shipping them all to draw
		// a list of names would send the whole store to render an index.
		if m.Content != "" {
			t.Errorf("%s: the list must not carry content", m.Name)
		}
	}
	if rs.Memories[0].SizeBytes != len("# Index") {
		t.Errorf("size: got %d, want %d", rs.Memories[0].SizeBytes, len("# Index"))
	}
}

func TestGetMemory_ReturnsTheContent(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(true, nil)
	expectOwnWorkspace(e, 1)
	e.repo.EXPECT().GetMemory(gomock.Any(), testUserID, int64(1), "MEMORY.md").Return(storedMemory("MEMORY.md", "# Index"), nil)

	rs, err := e.controller.GetMemory(context.Background(), entity.GetMemoryRequest{
		WorkspaceID: 1, UserID: testUserIDStr, Name: "MEMORY.md",
	})

	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	if rs.Memory.Content != "# Index" {
		t.Errorf("content: got %q", rs.Memory.Content)
	}
	if rs.Memory.SizeBytes != len("# Index") {
		t.Errorf("size: got %d", rs.Memory.SizeBytes)
	}
}

// A memory is an agent's working notes about somebody's private workspace, so a
// caller who does not own it must not be able to read one — and must not learn
// that it exists either, which is why this is not-found rather than forbidden.
func TestMemories_NotReadableByAnotherAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*testEnv) error
	}{
		{"list", func(e *testEnv) error {
			_, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{WorkspaceID: 1, UserID: testUserIDStr})
			return err
		}},
		{"get", func(e *testEnv) error {
			_, err := e.controller.GetMemory(context.Background(), entity.GetMemoryRequest{WorkspaceID: 1, UserID: testUserIDStr, Name: "MEMORY.md"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(false, nil)
			// The repository must never be reached for a workspace the caller
			// does not own.

			err := tc.call(e)

			if !errors.Is(err, base.ErrNotFound) {
				t.Errorf("got %v, want ErrNotFound", err)
			}
		})
	}
}

func TestMemories_AccessCheckFailureIsReported(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(false, errors.New("database unavailable"))

	_, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{WorkspaceID: 1, UserID: testUserIDStr})

	// A database that cannot answer must not read as "you may not see this".
	if err == nil || errors.Is(err, base.ErrNotFound) {
		t.Errorf("got %v, want the underlying failure", err)
	}
}

func TestMemories_RejectIncompleteRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*testEnv) error
	}{
		{"list with no workspace", func(e *testEnv) error {
			_, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{UserID: testUserIDStr})
			return err
		}},
		{"list with no user", func(e *testEnv) error {
			_, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{WorkspaceID: 1})
			return err
		}},
		{"get with no name", func(e *testEnv) error {
			_, err := e.controller.GetMemory(context.Background(), entity.GetMemoryRequest{WorkspaceID: 1, UserID: testUserIDStr})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			if tc.name == "get with no name" {
				e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(true, nil)
				expectOwnWorkspace(e, 1)
			}

			if err := tc.call(e); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

func TestMemories_ReportStorageFailures(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		e := newTestController(t)
		e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(true, nil)
		expectOwnWorkspace(e, 1)
		e.repo.EXPECT().ListMemoriesByWorkspace(gomock.Any(), testUserID, int64(1)).Return(nil, errors.New("database unavailable"))

		if _, err := e.controller.ListMemories(context.Background(), entity.ListMemoriesRequest{WorkspaceID: 1, UserID: testUserIDStr}); err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("get", func(t *testing.T) {
		e := newTestController(t)
		e.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(1), testUserID).Return(true, nil)
		expectOwnWorkspace(e, 1)
		e.repo.EXPECT().GetMemory(gomock.Any(), testUserID, int64(1), "gone.md").Return(model.Memory{}, base.ErrNotFound)

		_, err := e.controller.GetMemory(context.Background(), entity.GetMemoryRequest{WorkspaceID: 1, UserID: testUserIDStr, Name: "gone.md"})

		// A name that was never written is a clean not-found, not an empty
		// success that would render as a memory with nothing in it.
		if !errors.Is(err, base.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})
}

// The sweep goes on until a batch is not full, says how many went even when it
// fails half way, and leaves a line of the trail for each.
func TestDeleteOrphanedMemories(t *testing.T) {
	batch := func(n int) []model.Memory {
		out := make([]model.Memory, n)
		for i := range out {
			out[i] = model.Memory{ID: int64(i + 1), UserID: testUserID, WorkspaceID: 9, Name: "gone.md"}
		}
		return out
	}
	away := errors.New("away")
	for name, tc := range map[string]struct {
		batches []int
		err     error
		want    int
	}{
		"none":        {batches: []int{0}},
		"a few":       {batches: []int{3}, want: 3},
		"two batches": {batches: []int{orphanedMemoryBatch, 1}, want: orphanedMemoryBatch + 1},
		"a fault":     {batches: []int{orphanedMemoryBatch}, err: away, want: orphanedMemoryBatch},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			trail := auditLines(t)
			var calls []*gomock.Call
			for _, n := range tc.batches {
				calls = append(calls, e.repo.EXPECT().SystemDeleteOrphanedMemories(gomock.Any(), orphanedMemoryBatch).Return(batch(n), nil))
			}
			if tc.err != nil {
				calls = append(calls, e.repo.EXPECT().SystemDeleteOrphanedMemories(gomock.Any(), orphanedMemoryBatch).Return(nil, tc.err))
			}
			gomock.InOrder(calls...)

			n, err := e.controller.DeleteOrphanedMemories(context.Background())
			if n != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("deleted %d, %v, want %d, %v", n, err, tc.want, tc.err)
			}
			lines := trail()
			if len(lines) != tc.want {
				t.Fatalf("%d lines of the trail, want %d", len(lines), tc.want)
			}
			for _, l := range lines {
				checkAuditLine(t, []map[string]any{l}, map[string]any{"action": "workspace.memory.sweep", "actor": "system", "memory_name": "gone.md",
					"user_id": monoflake.ID(testUserID).String(), "workspace_id": monoflake.ID(9).String()})
			}
		})
	}
}
