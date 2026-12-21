// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"context"
	"encoding/json"

	"github.com/agentrq/agentrq/backend/addon"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"
)

// Peers is what TeamPeers and MemoryPeers read.
type Peers interface {
	ListTeamPeerWorkspaces(ctx context.Context, workspaceID int64) ([]teamrepo.TeamWorkspacePeer, error)
	ListMemoryExclusions(ctx context.Context, userID, workspaceID int64) ([]int64, error)
}

// TeamPeers is the members' workspaces in a workspace's team workspaces:
// each workspace in the team workspace of one of its shares, once, with
// that team, itself included. None when it is shared with no team.
func TeamPeers(ctx context.Context, repo Peers, workspaceID int64) ([]teamrepo.TeamWorkspacePeer, error) {
	rows, err := repo.ListTeamPeerWorkspaces(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	mine := map[int64]bool{}
	for _, r := range rows {
		if r.WorkspaceID == workspaceID {
			mine[r.TeamWorkspaceID] = true
		}
	}
	seen := map[int64]bool{}
	out := []teamrepo.TeamWorkspacePeer{}
	for _, r := range rows {
		if mine[r.TeamWorkspaceID] && !seen[r.WorkspaceID] {
			seen[r.WorkspaceID] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// MemoryPeers is TeamPeers less the teammates whose memory userID, the
// workspace's owner, left out of its memory index. The owner's own
// workspaces always stay.
func MemoryPeers(ctx context.Context, repo Peers, userID, workspaceID int64) ([]teamrepo.TeamWorkspacePeer, error) {
	peers, err := TeamPeers(ctx, repo, workspaceID)
	if err != nil || len(peers) < 2 {
		return peers, err
	}
	excluded, err := excludedSet(ctx, repo, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	out := peers[:0]
	for _, p := range peers {
		if p.UserID == userID || !excluded[p.UserID] {
			out = append(out, p)
		}
	}
	return out, nil
}

func excludedSet(ctx context.Context, repo Peers, userID, workspaceID int64) (map[int64]bool, error) {
	ids, err := repo.ListMemoryExclusions(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// teammateMemories is the teammates in the team workspace of the user's own
// workspace, one per workspace of theirs, the user's own left out; teamrepo.
// ErrNotFound for a workspace that is not the user's.
func (c *controller) teammateMemories(ctx context.Context, userID, workspaceID int64) ([]teamentity.TeammateMemory, error) {
	if _, err := c.repo.OwnWorkspace(ctx, workspaceID, userID); err != nil {
		return nil, err
	}
	peers, err := TeamPeers(ctx, c.repo, workspaceID)
	if err != nil {
		return nil, err
	}
	excluded, err := excludedSet(ctx, c.repo, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, p := range peers {
		if p.UserID != userID {
			ids = append(ids, p.WorkspaceID)
		}
	}
	updates, err := c.repo.MemoryUpdates(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := []teamentity.TeammateMemory{}
	for _, p := range peers {
		if p.UserID == userID {
			continue
		}
		m := teamentity.TeammateMemory{
			TeamID: p.TeamID, UserID: p.UserID, Name: p.OwnerName, Picture: p.OwnerPicture,
			WorkspaceID: p.WorkspaceID, Included: !excluded[p.UserID],
		}
		if at, ok := updates[p.WorkspaceID]; ok {
			m.UpdatedAt = &at
		}
		out = append(out, m)
	}
	return out, nil
}

func (c *controller) ListTeammateMemories(ctx context.Context, userID, workspaceID int64) ([]teamentity.TeammateMemory, error) {
	return c.teammateMemories(ctx, userID, workspaceID)
}

func (c *controller) SetTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64, included bool) (teamentity.TeammateMemory, error) {
	all, err := c.teammateMemories(ctx, userID, workspaceID)
	if err != nil {
		return teamentity.TeammateMemory{}, err
	}
	var found *teamentity.TeammateMemory
	for i := range all {
		if all[i].UserID == teammateID {
			found = &all[i]
			break
		}
	}
	if found == nil {
		return teamentity.TeammateMemory{}, addon.ErrNotFound
	}
	action := teamentity.CountTeammateMemoryInclude
	if included {
		err = c.repo.IncludeTeammateMemory(ctx, userID, workspaceID, teammateID)
	} else {
		action = teamentity.CountTeammateMemoryExclude
		err = c.repo.ExcludeTeammateMemory(ctx, teammodel.MemoryExclusion{
			WorkspaceID: workspaceID, UserID: userID, ExcludedUserID: teammateID,
		})
	}
	if err != nil {
		return teamentity.TeammateMemory{}, err
	}
	c.emit(ctx, action, userID, workspaceID)
	audit.SuccessFromContext(ctx, teamentity.AuditTeammateMemoryUpdate).Str("team_id", monoflake.ID(found.TeamID).String()).
		Str("workspace_id", monoflake.ID(workspaceID).String()).
		Str("teammate_user_id", monoflake.ID(teammateID).String()).Str("teammate_workspace_id", monoflake.ID(found.WorkspaceID).String()).
		Bool("included", included).Msg("teammate memory included or left out")
	found.Included = included
	return *found, nil
}

// teammateWorkspace is a teammate's workspace in the team workspace of the
// user's own workspace, which the user reads in its team; addon.ErrNotFound
// otherwise.
func (c *controller) teammateWorkspace(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64) (teamrepo.TeamWorkspacePeer, error) {
	if _, err := c.repo.OwnWorkspace(ctx, workspaceID, userID); err != nil {
		return teamrepo.TeamWorkspacePeer{}, err
	}
	peers, err := TeamPeers(ctx, c.repo, workspaceID)
	if err != nil {
		return teamrepo.TeamWorkspacePeer{}, err
	}
	for _, p := range peers {
		if p.WorkspaceID != teammateWorkspaceID || p.UserID == userID {
			continue
		}
		ok, err := c.repo.CanReadWorkspaceInTeam(ctx, userID, p.TeamID, p.WorkspaceID)
		if err != nil {
			return teamrepo.TeamWorkspacePeer{}, err
		}
		if ok {
			return p, nil
		}
	}
	return teamrepo.TeamWorkspacePeer{}, addon.ErrNotFound
}

func (c *controller) ListTeammateMemoryNames(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64) (json.RawMessage, error) {
	p, err := c.teammateWorkspace(ctx, userID, workspaceID, teammateWorkspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := c.reads.Memories(ctx, p.WorkspaceID)
	return rs, fromHost(err)
}

func (c *controller) GetTeammateMemory(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64, name string) (json.RawMessage, error) {
	p, err := c.teammateWorkspace(ctx, userID, workspaceID, teammateWorkspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := c.reads.Memory(ctx, p.WorkspaceID, name)
	if err != nil {
		return nil, fromHost(err)
	}
	var read struct {
		Memory struct {
			ID string `json:"id"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(rs, &read); err != nil {
		return nil, err
	}
	c.emit(ctx, teamentity.CountTeammateMemoryView, userID, workspaceID)
	return rs, nil
}
