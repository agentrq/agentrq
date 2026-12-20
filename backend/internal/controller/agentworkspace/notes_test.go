// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// The notes the agent is handed are the workspace's as they are now, so an
// edit reaches tasks already queued. The Teams add-on's parts give the team
// texts, as the server wires them with it on.
func TestWorkspaceNotesReadTheWorkspaceFresh(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetWorkspace(ctx, int64(5)).Return(model.Workspace{ID: 5, SelfLearningLoopNote: "Edited."}, nil)
	repo.EXPECT().ListWorkspaceTeamTexts(ctx, int64(5)).Return(nil, nil)

	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 5, 5, "", model.Workspace{ID: 5, SelfLearningLoopNote: "Startup."}).Notes(ctx); got != "Edited." {
		t.Errorf("Notes = %q, want the current notes", got)
	}
}

// A team workspace's mission and note its share uses replace the
// workspace's own, read through a fork's parent; a failed team read leaves
// the workspace's own.
func TestWorkspaceTextsTakeTheTeams(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()
	fork := model.Workspace{ID: 6, ForkOfID: 5, Description: "Own mission.", SelfLearningLoopNote: "Own note."}

	repo.EXPECT().SystemGetWorkspace(ctx, int64(6)).Return(fork, nil).Times(3)
	repo.EXPECT().ListWorkspaceTeamTexts(ctx, int64(5)).Return([]base.TeamWorkspaceTexts{
		{Mission: "Old team's.", SelfLearningLoopNote: "Old team's note.", OwnMission: true},
		{Mission: "Team mission.", SelfLearningLoopNote: "Team note.", MissionInUse: true, SelfLearningLoopNoteInUse: true},
	}, nil).Times(2)
	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 6, 6, "", fork).Mission(ctx); got != "Team mission." {
		t.Errorf("Mission = %q, want the team's", got)
	}
	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 6, 6, "", fork).Notes(ctx); got != "Team note." {
		t.Errorf("Notes = %q, want the team's", got)
	}
	repo.EXPECT().ListWorkspaceTeamTexts(ctx, int64(5)).Return(nil, errors.New("database unavailable"))
	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 6, 6, "", fork).Mission(ctx); got != "" {
		t.Errorf("after a failed team read Mission = %q, want none, leaving the server's own", got)
	}
	repo.EXPECT().SystemGetWorkspace(ctx, int64(6)).Return(fork, nil)
	repo.EXPECT().ListWorkspaceTeamTexts(ctx, int64(5)).Return([]base.TeamWorkspaceTexts{{Mission: "Team mission."}}, nil)
	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 6, 6, "", fork).Mission(ctx); got != "" {
		t.Errorf("with no team mission in use Mission = %q, want none", got)
	}
}

// A failed read hands the agent the notes read when the server started rather
// than none.
func TestWorkspaceNotesWithNoAddOnTexts(t *testing.T) {
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	ctx := context.Background()
	repo.EXPECT().SystemGetWorkspace(ctx, int64(5)).Return(model.Workspace{ID: 5, Description: "Own.", SelfLearningLoopNote: "Own note."}, nil).Times(2)
	c := New(Deps{Repo: repo}, 5, 5, "", model.Workspace{})
	if c.Mission(ctx) != "" || c.Notes(ctx) != "Own note." {
		t.Error("with no add-on texts the agent reads the workspace's own")
	}
}

func TestWorkspaceNotesFallBackWhenTheWorkspaceCannotBeRead(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetWorkspace(ctx, int64(5)).Return(model.Workspace{}, errors.New("database unavailable"))
	repo.EXPECT().ListWorkspaceTeamTexts(ctx, int64(5)).Return(nil, nil)

	if got := New(Deps{Repo: repo, Texts: teamparts.Parts(repo).WorkspaceTexts}, 5, 5, "", model.Workspace{ID: 5, SelfLearningLoopNote: "Startup."}).Notes(ctx); got != "Startup." {
		t.Errorf("Notes = %q, want the startup copy's notes", got)
	}
}
