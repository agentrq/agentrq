// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

// orphanedMemoryBatch is how many memories one step of the sweep deletes.
const orphanedMemoryBatch = 100

// MemoryController reads a workspace's memories.
//
// Read-only on purpose, but for those of a workspace that is gone. Agents own the writing, through the MCP memory tools;
// there is no endpoint here that writes one, because an agent reading back a
// memory a human had quietly rewritten is a confusing failure to debug from
// either side.
type MemoryController interface {
	ListMemories(ctx context.Context, req entity.ListMemoriesRequest) (*entity.ListMemoriesResponse, error)
	GetMemory(ctx context.Context, req entity.GetMemoryRequest) (*entity.GetMemoryResponse, error)
	// DeleteOrphanedMemories deletes every memory, of any account, whose
	// workspace is gone, and returns how many it deleted.
	DeleteOrphanedMemories(ctx context.Context) (int, error)
}

// memoryOwner resolves the account a workspace's memories are filed under, and
// refuses a caller who does not own the workspace. It also returns the
// workspace they are filed under, which for a fork is its parent: a fork
// shares its parent's memories and skills rather than keeping its own.
//
// Memories are keyed to the workspace's owner, so this is also what stops one
// account reading another's notes by guessing a workspace ID.
func (c *controller) memoryOwner(ctx context.Context, workspaceID int64, userID string) (int64, int64, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	if uid == 0 || workspaceID == 0 {
		return 0, 0, fmt.Errorf("invalid request")
	}
	ok, err := c.CheckWorkspaceAccess(ctx, workspaceID, userID)
	if err != nil {
		return 0, 0, fmt.Errorf("check workspace access: %w", err)
	}
	if !ok {
		// Not found rather than forbidden, matching every other route under
		// /workspaces/:id: those scope their query by user, so a workspace you
		// do not own simply is not there. Answering "forbidden" here would
		// confirm the workspace exists to someone who cannot see it.
		return 0, 0, base.ErrNotFound
	}
	contentID, err := c.ContentWorkspaceID(ctx, workspaceID, uid)
	if err != nil {
		return 0, 0, fmt.Errorf("resolve workspace: %w", err)
	}
	return uid, contentID, nil
}

func (c *controller) ListMemories(ctx context.Context, req entity.ListMemoriesRequest) (*entity.ListMemoriesResponse, error) {
	uid, workspaceID, err := c.memoryOwner(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}

	models, err := c.repository.ListMemoriesByWorkspace(ctx, uid, workspaceID)
	if err != nil {
		return nil, err
	}

	memories := make([]entity.Memory, len(models))
	for i, m := range models {
		e := fromModelMemory(m)
		// The list says how big each memory is without carrying it: that is
		// what the settings screen needs to draw an index.
		e.Content = ""
		memories[i] = e
	}
	return &entity.ListMemoriesResponse{Memories: memories}, nil
}

func (c *controller) GetMemory(ctx context.Context, req entity.GetMemoryRequest) (*entity.GetMemoryResponse, error) {
	uid, workspaceID, err := c.memoryOwner(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	if req.Name == "" {
		return nil, fmt.Errorf("invalid request")
	}

	m, err := c.repository.GetMemory(ctx, uid, workspaceID, req.Name)
	if err != nil {
		return nil, err
	}
	return &entity.GetMemoryResponse{Memory: fromModelMemory(m)}, nil
}

// DeleteOrphanedMemories deletes a batch at a time, until none is left. Every
// backend instance may run it at once: each takes what the others have not.
func (c *controller) DeleteOrphanedMemories(ctx context.Context) (int, error) {
	deleted := 0
	for {
		gone, err := c.repository.SystemDeleteOrphanedMemories(ctx, orphanedMemoryBatch)
		if err != nil {
			return deleted, err
		}
		for _, m := range gone {
			// The server's own sweep: the owner is named, as no one acts.
			audit.SuccessFromContext(ctx, audit.WorkspaceMemorySweep).Str("user_id", monoflake.ID(m.UserID).String()).
				Str("workspace_id", monoflake.ID(m.WorkspaceID).String()).Str("memory_name", m.Name).Msg("memory of a deleted workspace deleted")
		}
		deleted += len(gone)
		if len(gone) < orphanedMemoryBatch {
			return deleted, nil
		}
	}
}

func fromModelMemory(m model.Memory) entity.Memory {
	return entity.Memory{
		ID:          m.ID,
		CreatedAt:   m.CreatedAt,
		UpdatedAt:   m.UpdatedAt,
		WorkspaceID: m.WorkspaceID,
		Name:        m.Name,
		Content:     m.Content,
		SizeBytes:   len(m.Content),
	}
}
