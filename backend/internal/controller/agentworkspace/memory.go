// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/teamview"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Memory is the workspace's memory, for its agent. Scoped to the
// workspace and its owner here, so the tools themselves only ever name a
// memory — an agent cannot reach another workspace's notes by asking for them.
//
// The one exception is a workspace shared with a team. There, memory.md is
// an index built at each load, one line per member of its team workspace
// (the shared workspaces of its name, in every team it is shared with) the
// owner has not left out, and "<workspaceId>/<name>" reads such a member's
// memory, read-only, after CanReadWorkspaceInTeam allows it. The agent's own memory is still saved
// under a plain name, or under its own workspace's id.
type Memory struct{ c Controller }

// Memory is the memory of the workspace whose content this one uses: its
// parent's, for a fork.
func (c Controller) Memory() Memory { return Memory{c: c} }

// errTeammateMemoryReadOnly refuses a write to another member's memory.
const errTeammateMemoryReadOnly err = "a teammate's memory is read-only: save to your own memory instead"

// errNotTeammate is a workspace id no team of this workspace lets it read.
const errNotTeammate err = "no team this workspace is shared with has that workspace: load memory.md for the ones it has"

// teamIndexHeader starts a team workspace's memory index.
const teamIndexHeader = "This is a shared team memory for this workspace, each user's agent built its own memory:"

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

// teamPeers is the members of this workspace's team workspace whose memory
// its owner reads: each workspace of its name shared with a team it is
// shared with, once, with that team, less the teammates the owner left out.
// None when it is shared with no team.
func (m Memory) teamPeers(ctx context.Context) ([]base.TeamWorkspacePeer, error) {
	return teamview.MemoryPeers(ctx, m.c.Repo, m.uid(), m.c.contentID)
}

// teamIndex is the memory index of a team workspace, a line per member's
// workspace, by owner, the agent's own marked.
func (m Memory) teamIndex(peers []base.TeamWorkspacePeer) string {
	sort.SliceStable(peers, func(i, j int) bool {
		a, b := strings.ToLower(peers[i].OwnerName), strings.ToLower(peers[j].OwnerName)
		if a != b {
			return a < b
		}
		return peers[i].WorkspaceID < peers[j].WorkspaceID
	})
	var b strings.Builder
	b.WriteString(teamIndexHeader)
	for _, p := range peers {
		owner := p.OwnerName
		if owner == "" {
			owner = "A member"
		}
		fmt.Fprintf(&b, "\n%s: %s/%s", owner, monoflake.ID(p.WorkspaceID).String(), entity.DefaultMemoryName)
		if p.WorkspaceID == m.c.contentID {
			b.WriteString(" (your actual memory that you can update)")
		}
	}
	return b.String() + "\n"
}

// peer is the member's workspace the agent may read, by id: one of this
// workspace's team peers, which CanReadWorkspaceInTeam allows its owner to
// read in that team. errNotTeammate otherwise.
func (m Memory) peer(ctx context.Context, workspaceID int64) (base.TeamWorkspacePeer, error) {
	peers, err := m.teamPeers(ctx)
	if err != nil {
		return base.TeamWorkspacePeer{}, err
	}
	for _, p := range peers {
		if p.WorkspaceID != workspaceID {
			continue
		}
		ok, err := m.c.Repo.CanReadWorkspaceInTeam(ctx, m.uid(), p.TeamID, p.WorkspaceID)
		if err != nil {
			return base.TeamWorkspacePeer{}, err
		}
		if ok {
			return p, nil
		}
	}
	return base.TeamWorkspacePeer{}, errNotTeammate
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
		peers, err := m.teamPeers(ctx)
		if err != nil {
			return "", 0, false, err
		}
		if len(peers) > 0 {
			return m.teamIndex(peers), entity.BuiltMemoryVersion, true, nil
		}
	}
	return m.read(ctx, m.uid(), m.c.contentID, rest)
}

// Save writes a memory if it is still at version, the one its writer read
// (0 creates it), and returns its new version.
func (m Memory) Save(ctx context.Context, name string, content string, version int64) (int64, error) {
	workspaceID, rest, prefixed := m.split(name)
	if workspaceID != m.c.contentID {
		return 0, errTeammateMemoryReadOnly
	}
	if !prefixed && rest == entity.DefaultMemoryName {
		// Plain memory.md loads the team's index here, so no version load
		// shows is this memory's: refuse, rather than a conflict whose "load
		// it again" only shows the index again.
		peers, err := m.teamPeers(ctx)
		if err != nil {
			return 0, err
		}
		if len(peers) > 0 {
			return 0, fmt.Errorf("memory.md here is the team's index, built at each load: load %s/%s, your own, and save under that name with the version it shows", monoflake.ID(m.c.contentID).String(), entity.DefaultMemoryName)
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
	workspaceID, rest, _ := m.split(name)
	if workspaceID != m.c.contentID {
		return false, errTeammateMemoryReadOnly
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
