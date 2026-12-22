// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// textsOf is an add-on's WorkspaceTexts: those it gives for workspace 5,
// counting each read, or err; any other workspace is a test failure.
func textsOf(t *testing.T, reads *int, texts []addon.WorkspaceText, err error) func(context.Context, int64) ([]addon.WorkspaceText, error) {
	return func(_ context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
		if workspaceID != 5 {
			t.Errorf("texts read for workspace %d, want 5, the content's", workspaceID)
		}
		*reads++
		return texts, err
	}
}

// The notes the agent is handed are the workspace's as they are now, so an
// edit reaches tasks already queued. An add-on's texts are read beside it,
// as the server wires them.
func TestWorkspaceNotesReadTheWorkspaceFresh(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetWorkspace(ctx, int64(5)).Return(model.Workspace{ID: 5, SelfLearningLoopNote: "Edited."}, nil)
	reads := 0

	if got := New(Deps{Repo: repo, Texts: textsOf(t, &reads, nil, nil)}, 5, 5, "", model.Workspace{ID: 5, SelfLearningLoopNote: "Startup."}).Notes(ctx); got != "Edited." || reads != 1 {
		t.Errorf("Notes = %q after %d texts reads, want the current notes after 1", got, reads)
	}
}

// An add-on's mission and note in use replace the workspace's own, read
// through a fork's parent; a failed read leaves the workspace's own.
func TestWorkspaceTextsTakeAnAddOns(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()
	fork := model.Workspace{ID: 6, ForkOfID: 5, Description: "Own mission.", SelfLearningLoopNote: "Own note."}
	reads := 0

	repo.EXPECT().SystemGetWorkspace(ctx, int64(6)).Return(fork, nil).Times(3)
	texts := textsOf(t, &reads, []addon.WorkspaceText{
		{Mission: "Old team's.", SelfLearningLoopNote: "Old team's note."},
		{Mission: "Team mission.", SelfLearningLoopNote: "Team note.", MissionInUse: true, SelfLearningLoopNoteInUse: true},
	}, nil)
	if got := New(Deps{Repo: repo, Texts: texts}, 6, 6, "", fork).Mission(ctx); got != "Team mission." {
		t.Errorf("Mission = %q, want the add-on's", got)
	}
	if got := New(Deps{Repo: repo, Texts: texts}, 6, 6, "", fork).Notes(ctx); got != "Team note." {
		t.Errorf("Notes = %q, want the add-on's", got)
	}
	failed := textsOf(t, &reads, nil, errors.New("database unavailable"))
	if got := New(Deps{Repo: repo, Texts: failed}, 6, 6, "", fork).Mission(ctx); got != "" {
		t.Errorf("after a failed read Mission = %q, want none, leaving the server's own", got)
	}
	repo.EXPECT().SystemGetWorkspace(ctx, int64(6)).Return(fork, nil)
	unused := textsOf(t, &reads, []addon.WorkspaceText{{Mission: "Team mission."}}, nil)
	if got := New(Deps{Repo: repo, Texts: unused}, 6, 6, "", fork).Mission(ctx); got != "" {
		t.Errorf("with no mission in use Mission = %q, want none", got)
	}
	if reads != 4 {
		t.Errorf("the texts were read %d times, want 4", reads)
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
	reads := 0

	if got := New(Deps{Repo: repo, Texts: textsOf(t, &reads, nil, nil)}, 5, 5, "", model.Workspace{ID: 5, SelfLearningLoopNote: "Startup."}).Notes(ctx); got != "Startup." {
		t.Errorf("Notes = %q, want the startup copy's notes", got)
	}
}
