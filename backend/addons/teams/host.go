// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamlive"
)

// hostReads are the host's reads as the team code takes them: accounts and
// the license's seats, a workspace's tasks, memory and Pano docs as their
// owner reads them, and a task made as a person makes one.
type hostReads struct{ h addon.Host }

func (r hostReads) Users(ctx context.Context, ids []int64) (map[int64]addon.User, error) {
	return r.h.Users(ctx, ids)
}

func (r hostReads) UserByEmail(ctx context.Context, email string) (addon.User, error) {
	return r.h.UserByEmail(ctx, email)
}

func (r hostReads) Seats(ctx context.Context) (addon.Seats, error) { return r.h.Seats(ctx) }

func (r hostReads) PostTask(ctx context.Context, t addon.NewTask) (addon.PostedTask, error) {
	return r.h.PostTask(ctx, t)
}

func (r hostReads) Tasks(ctx context.Context, q addon.TaskQuery) ([]json.RawMessage, error) {
	return r.h.Tasks(ctx, q)
}

func (r hostReads) Task(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	return r.h.Task(ctx, workspaceID, taskID)
}

func (r hostReads) TaskPlan(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	return r.h.TaskPlan(ctx, workspaceID, taskID)
}

func (r hostReads) Attachment(ctx context.Context, workspaceID, taskID int64, attachmentID string) (addon.File, error) {
	return r.h.Attachment(ctx, workspaceID, taskID, attachmentID)
}

func (r hostReads) TaskStats(ctx context.Context, q addon.StatsQuery) (json.RawMessage, error) {
	return r.h.TaskStats(ctx, q)
}

func (r hostReads) Memories(ctx context.Context, workspaceID int64) (json.RawMessage, error) {
	return r.h.Memories(ctx, workspaceID)
}

func (r hostReads) Memory(ctx context.Context, workspaceID int64, name string) (json.RawMessage, error) {
	return r.h.Memory(ctx, workspaceID, name)
}

func (r hostReads) PanoDoc(ctx context.Context, userID, docID int64) (json.RawMessage, error) {
	return r.h.PanoDoc(ctx, userID, docID)
}

func (r hostReads) PanoFile(ctx context.Context, userID, docID, fileID int64) (addon.File, error) {
	return r.h.PanoFile(ctx, userID, docID, fileID)
}

// nextID is the host's NextID as the team controller takes it.
type nextID func() int64

func (f nextID) NextID() int64 { return f() }

// constError is an error that is a constant.
type constError string

func (e constError) Error() string { return string(e) }

// errInvalidRequest refuses a workspace request that names no account or no
// workspace.
const errInvalidRequest constError = "invalid request"

// skillOwner resolves a workspace request for its team skills, as the
// server's own skill routes resolve one: the account, by the check the
// server's routes make, and the workspace whose skills it uses, its parent
// for a fork. A workspace the caller does not own is addon.ErrNotFound, not
// a refusal: answering otherwise would tell them it is there.
func skillOwner(h addon.Host) func(ctx context.Context, workspaceID int64, userID string) (int64, int64, error) {
	return func(ctx context.Context, workspaceID int64, userID string) (int64, int64, error) {
		uid := monoflake.IDFromBase62(userID).Int64()
		if uid == 0 || workspaceID == 0 {
			return 0, 0, errInvalidRequest
		}
		if err := h.CanOpenWorkspace(ctx, userID, workspaceID); err != nil {
			if errors.Is(err, addon.ErrNotFound) {
				return 0, 0, addon.ErrNotFound
			}
			return 0, 0, fmt.Errorf("check workspace access: %w", err)
		}
		w, err := h.Workspace(ctx, workspaceID)
		if err != nil {
			return 0, 0, fmt.Errorf("resolve workspace: %w", err)
		}
		if w.UserID != uid {
			return 0, 0, fmt.Errorf("resolve workspace: %w", addon.ErrNotFound)
		}
		if w.ForkOfID != 0 {
			return uid, w.ForkOfID, nil
		}
		return uid, w.ID, nil
	}
}

// mcpOrigin is the Caller origin of a change an agent makes over MCP.
const mcpOrigin = "mcp"

// skillChanged tells of a change to a team skill: it counts action, one of
// the team skill counts, by the person who made it, and tells the team's
// open pages, in the background so a slow read never holds up the change.
// An agent's change, over MCP, is not counted: the skills tool call that
// made it is counted already. An action it does not name is not told.
func skillChanged(h addon.Host, store teamlive.Repository, live teamlive.Live) func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64) {
	return func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64) {
		if !slices.Contains(teamentity.Telemetry, action) {
			return
		}
		if h.Caller(ctx).Origin != mcpOrigin {
			h.Count(ctx, addon.Count{Action: action, UserID: userID, WorkspaceID: workspaceID, Actor: "human"})
		}
		go teamlive.SkillChanged(context.Background(), store, live, action, teamID, skillID)
	}
}

// gitSyncPushed counts a push of a team workspace's own Git Sync, by the
// member who set the sync, as an agent, under its outcome: a failed one on
// Prometheus only, so a stored push is always one that happened.
func gitSyncPushed(h addon.Host) func(ctx context.Context, userID, teamID int64, outcome string) {
	return func(ctx context.Context, userID, _ int64, outcome string) {
		if outcome != addon.GitPushFailed {
			outcome = addon.GitPushSuccess
		}
		h.Count(ctx, addon.Count{Action: teamentity.CountTeamGitSyncPush, UserID: userID, Actor: "agent",
			Outcome: outcome, NotStored: outcome == addon.GitPushFailed})
	}
}
