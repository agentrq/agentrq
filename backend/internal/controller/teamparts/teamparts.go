// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamparts is the add-on parts core's own team code gives, read
// beside the add-ons' until Teams is one.
package teamparts

import (
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Repository is what team parts read.
type Repository interface {
	InvitedEmails(ctx context.Context, now time.Time) ([]string, error)
	ListWorkspaceTeamNames(ctx context.Context, userID int64) ([]base.WorkspaceTeamName, error)
	ListWorkspaceTeamTexts(ctx context.Context, workspaceID int64) ([]base.TeamWorkspaceTexts, error)
	SharedPanoDocOwner(ctx context.Context, userID, docID int64) (base.PanoDocOwner, error)
}

// Parts are core's team parts: open invitations hold their seats, the
// consent page names the teams each workspace is shared with, and a
// workspace's agent may read its team workspace's mission and note, and an
// account may read a Pano doc shared with a team it is in.
func Parts(repo Repository) addon.Parts {
	return addon.Parts{
		ReservedSeats:  repo.InvitedEmails,
		ConsentLabels:  &addon.ConsentLabels{Labels: teamNames(repo), Unnamed: "a team", Find: "team"},
		WorkspaceTexts: teamTexts(repo),
		PanoAccess:     sharedPanoOwner(repo),
	}
}

// sharedPanoOwner is the owner of a Pano doc shared with a team the account
// is in; addon.ErrNotFound when it is not.
func sharedPanoOwner(repo Repository) func(context.Context, int64, int64) (int64, error) {
	return func(ctx context.Context, userID, docID int64) (int64, error) {
		o, err := repo.SharedPanoDocOwner(ctx, userID, docID)
		if errors.Is(err, base.ErrNotFound) {
			return 0, addon.ErrNotFound
		}
		return o.UserID, err
	}
}

// teamNames names the teams each of an account's workspaces is shared with,
// by workspace id.
func teamNames(repo Repository) func(context.Context, int64) (map[int64][]string, error) {
	return func(ctx context.Context, userID int64) (map[int64][]string, error) {
		shares, err := repo.ListWorkspaceTeamNames(ctx, userID)
		if err != nil {
			return nil, err
		}
		names := make(map[int64][]string, len(shares))
		for _, s := range shares {
			names[s.WorkspaceID] = append(names[s.WorkspaceID], s.TeamName)
		}
		return names, nil
	}
}

// teamTexts are the missions and notes of the team workspaces a workspace is
// shared into, each in its team.
func teamTexts(repo Repository) func(context.Context, int64) ([]addon.WorkspaceText, error) {
	return func(ctx context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
		rows, err := repo.ListWorkspaceTeamTexts(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		var out []addon.WorkspaceText
		for _, t := range rows {
			out = append(out, addon.WorkspaceText{
				GroupID: t.TeamID, GroupName: t.TeamName, SourceID: t.TeamWorkspaceID, SourceName: t.Name,
				Mission: t.Mission, SelfLearningLoopNote: t.SelfLearningLoopNote,
				MissionInUse: t.MissionInUse, SelfLearningLoopNoteInUse: t.SelfLearningLoopNoteInUse,
			})
		}
		return out, nil
	}
}
