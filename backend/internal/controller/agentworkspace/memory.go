// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Memory is the workspace's memory, for its agent. Scoped to the
// workspace and its owner here, so the tools themselves only ever name a
// memory — an agent cannot reach another workspace's notes by asking for them.
//
// The one exception is an add-on's WorkspaceMemory, such as a team
// workspace's. There, memory.md is an index built at each load, one line per
// peer the add-on gives (in a team workspace, each member's workspace the
// owner has not left out), and "<workspaceId>/<name>" reads such a peer's
// memory, read-only, after the add-on's Readable allows it. The agent's own
// memory is still saved under a plain name, or under its own workspace's id.
type Memory struct{ c Controller }

// Memory is the memory of the workspace whose content this one uses: its
// parent's, for a fork.
func (c Controller) Memory() Memory { return Memory{c: c} }

// Refusals when no add-on lets the agent read another workspace's memory.
const (
	errOtherMemory         err = "that is another workspace's memory, which this workspace's agent cannot read: load memory.md"
	errOtherMemoryReadOnly err = "only this workspace's own memory can be changed here"
)

func (m Memory) uid() int64 { return m.c.uid() }

// split is a name's workspace and the name within it: this workspace for a
// plain name (prefixed false), or for its own id.
func (m Memory) split(name string) (workspaceID int64, rest string, prefixed bool) {
	id, rest, ok := strings.Cut(name, "/")
	if !ok {
		return m.c.contentID, name, false
	}
	return monoflake.IDFromBase62(id).Int64(), rest, true
}

// peers are the workspaces whose memory the agent reads beside its own, as
// an add-on gives them, such as its team workspace's members; none when no
// add-on gives any.
func (m Memory) peers(ctx context.Context) ([]addon.MemoryPeer, error) {
	if m.c.SharedMemory == nil {
		return nil, nil
	}
	return m.c.SharedMemory.Peers(ctx, m.uid(), m.c.contentID)
}

// peer is the workspace whose memory the agent may read, by id, as an add-on
// allows it; its refusal otherwise.
func (m Memory) peer(ctx context.Context, workspaceID int64) (addon.MemoryPeer, error) {
	if m.c.SharedMemory == nil {
		return addon.MemoryPeer{}, errOtherMemory
	}
	p, rerr := m.c.SharedMemory.Readable(ctx, m.uid(), m.c.contentID, workspaceID)
	if errors.Is(rerr, addon.ErrNotFound) {
		return addon.MemoryPeer{}, err(m.c.SharedMemory.NotPeer)
	}
	return p, rerr
}

// readOnly is the refusal of a write to another workspace's memory.
func (m Memory) readOnly() error {
	if m.c.SharedMemory == nil {
		return errOtherMemoryReadOnly
	}
	return err(m.c.SharedMemory.ReadOnly)
}

// read is a memory of a workspace, as its owner reads it.
func (m Memory) read(ctx context.Context, userID, workspaceID int64, name string) (string, int64, bool, error) {
	mem, err := m.c.Repo.GetMemory(ctx, userID, workspaceID, name)
	if errors.Is(err, base.ErrNotFound) {
		// A memory nobody has written yet: the ordinary state of a
		// fresh workspace, and not a failure to report.
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return mem.Content, mem.Version, true, nil
}

// Load reads a memory by name.
func (m Memory) Load(ctx context.Context, name string) (string, int64, bool, error) {
	workspaceID, rest, prefixed := m.split(name)
	if workspaceID != m.c.contentID {
		p, err := m.peer(ctx, workspaceID)
		if err != nil {
			return "", 0, false, err
		}
		return m.read(ctx, p.UserID, p.WorkspaceID, rest)
	}
	if !prefixed && rest == entity.DefaultMemoryName {
		peers, err := m.peers(ctx)
		if err != nil {
			return "", 0, false, err
		}
		if len(peers) > 0 {
			return m.c.SharedMemory.Index(peers, m.c.contentID), entity.BuiltMemoryVersion, true, nil
		}
	}
	return m.read(ctx, m.uid(), m.c.contentID, rest)
}

// Save writes a memory if it is still at version, the one its writer read
// (0 creates it), and returns its new version.
func (m Memory) Save(ctx context.Context, name string, content string, version int64) (int64, error) {
	if err := m.c.Writable(ctx, false); err != nil && !errors.Is(err, entity.ErrWorkspaceUnread) {
		return 0, err
	}
	workspaceID, rest, prefixed := m.split(name)
	if workspaceID != m.c.contentID {
		return 0, m.readOnly()
	}
	if !prefixed && rest == entity.DefaultMemoryName {
		// Plain memory.md loads an add-on's index here, such as the team's,
		// so no version load shows is this memory's: refuse, rather than a
		// conflict whose "load it again" only shows the index again.
		peers, perr := m.peers(ctx)
		if perr != nil {
			return 0, perr
		}
		if len(peers) > 0 {
			return 0, err(m.c.SharedMemory.IndexBuilt(monoflake.ID(m.c.contentID).String() + "/" + entity.DefaultMemoryName))
		}
	}
	now := time.Now()
	mem, err := m.c.Repo.SaveMemory(ctx, model.Memory{
		ID:          m.c.IDs.NextID(),
		CreatedAt:   now,
		UpdatedAt:   now,
		UserID:      m.uid(),
		WorkspaceID: m.c.contentID,
		Name:        rest,
		Content:     content,
		Version:     version,
	})
	if err == nil {
		m.audited(ctx, audit.WorkspaceMemorySave, rest).Int64("version", mem.Version).Msg("memory saved")
		m.notify(ctx)
	}
	return mem.Version, err
}

// audited starts the audit line of a write to memory name: the workspace it
// is the memory of, the one whose agent wrote it (a fork's, writing to its
// parent's), and the name, its key. Memory is what every later run of the
// workspace's agents starts from, so a write changes how they behave. Its
// text never goes in the trail.
func (m Memory) audited(ctx context.Context, action audit.Action, name string) *zerolog.Event {
	return audit.SuccessFromContext(ctx, action).Str("workspace_id", monoflake.ID(m.c.contentID).String()).
		Str("by_workspace_id", monoflake.ID(m.c.workspaceID).String()).Str("memory_name", name)
}

// notify tells Changed a memory of this workspace changed.
func (m Memory) notify(ctx context.Context) {
	if m.c.Changed != nil {
		m.c.Changed(ctx, m.uid())
	}
}

// Delete removes a memory; false when there was none.
func (m Memory) Delete(ctx context.Context, name string) (bool, error) {
	if err := m.c.Writable(ctx, false); err != nil && !errors.Is(err, entity.ErrWorkspaceUnread) {
		return false, err
	}
	workspaceID, rest, _ := m.split(name)
	if workspaceID != m.c.contentID {
		return false, m.readOnly()
	}
	err := m.c.Repo.DeleteMemory(ctx, m.uid(), m.c.contentID, rest)
	if errors.Is(err, base.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m.audited(ctx, audit.WorkspaceMemoryDelete, rest).Msg("memory deleted")
	m.notify(ctx)
	return true, nil
}
