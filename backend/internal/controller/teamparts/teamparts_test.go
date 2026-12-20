// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

type repo struct {
	err error
}

func (r repo) InvitedEmails(context.Context, time.Time) ([]string, error) {
	return []string{"new@example.com"}, r.err
}

func (r repo) ListWorkspaceTeamNames(context.Context, int64) ([]base.WorkspaceTeamName, error) {
	return []base.WorkspaceTeamName{{WorkspaceID: 1, TeamName: "Acme"}, {WorkspaceID: 2, TeamName: "Ops"}, {WorkspaceID: 1, TeamName: "Beta"}}, r.err
}

func (r repo) ListWorkspaceTeamTexts(_ context.Context, workspaceID int64) ([]base.TeamWorkspaceTexts, error) {
	if workspaceID != 7 {
		return nil, errors.New("asked for another workspace")
	}
	return []base.TeamWorkspaceTexts{
		{TeamWorkspaceID: 5, TeamID: 3, TeamName: "core", Name: "api", Mission: "m", SelfLearningLoopNote: "n", OwnMission: true, MissionInUse: true},
		{TeamWorkspaceID: 6, TeamID: 4, TeamName: "web", Name: "site", SelfLearningLoopNoteInUse: true},
	}, r.err
}

// Each team workspace's texts in its team, as the workspace page names
// them; invitations' addresses and team names as the repository has them.
func TestParts(t *testing.T) {
	ctx := context.Background()
	p := Parts(repo{})
	texts, err := p.WorkspaceTexts(ctx, 7)
	want := []addon.WorkspaceText{
		{GroupID: 3, GroupName: "core", SourceID: 5, SourceName: "api", Mission: "m", SelfLearningLoopNote: "n", MissionInUse: true},
		{GroupID: 4, GroupName: "web", SourceID: 6, SourceName: "site", SelfLearningLoopNoteInUse: true},
	}
	if err != nil || !reflect.DeepEqual(texts, want) {
		t.Errorf("texts %+v, %v", texts, err)
	}
	if seats, err := p.ReservedSeats(ctx, time.Now()); err != nil || !reflect.DeepEqual(seats, []string{"new@example.com"}) {
		t.Errorf("seats %v, %v", seats, err)
	}
	names, err := p.ConsentLabels.Labels(ctx, 42)
	if err != nil || !reflect.DeepEqual(names, map[int64][]string{1: {"Acme", "Beta"}, 2: {"Ops"}}) || p.ConsentLabels.Unnamed != "a team" || p.ConsentLabels.Find != "team" {
		t.Errorf("labels %v, %v, %+v", names, err, p.ConsentLabels)
	}
	boom := errors.New("boom")
	p = Parts(repo{err: boom})
	if _, err := p.WorkspaceTexts(ctx, 7); !errors.Is(err, boom) {
		t.Errorf("a failed texts read: %v", err)
	}
	if _, err := p.ConsentLabels.Labels(ctx, 42); !errors.Is(err, boom) {
		t.Errorf("a failed names read: %v", err)
	}
}
