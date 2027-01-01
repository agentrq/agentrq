// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

// endedLinks records which of its links a deletion asked to end.
type endedLinks struct {
	links    []entity.SlackLink
	ended    []int64 // their workspaces
	replaced []int64
}

func (e *endedLinks) End(_ context.Context, going func(entity.SlackLink) bool) {
	for _, l := range e.links {
		if going(l) {
			e.ended = append(e.ended, l.WorkspaceID)
		}
	}
}

func (e *endedLinks) EndReplaced(_ context.Context, l entity.SlackLink) {
	e.replaced = append(e.replaced, l.WorkspaceID)
}
func (e *endedLinks) Sweep(context.Context) {}

func linkedWorkspaces(account int64, ids ...int64) *endedLinks {
	e := &endedLinks{links: []entity.SlackLink{{WorkspaceID: 999, UserID: account + 1}}}
	for _, id := range ids {
		e.links = append(e.links, entity.SlackLink{WorkspaceID: id, UserID: account})
	}
	return e
}

func TestDeleteWorkspaceEndsItsSlackTokenFirst(t *testing.T) {
	e := newTestController(t)
	links := linkedWorkspaces(testUserID, 1, 2)
	e.controller.(*controller).slackLinks = links
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().CountForks(gomock.Any(), int64(1), testUserID).Return(int64(0), nil)
	e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), gomock.Any()).Return(nil, nil)
	e.repo.EXPECT().DeleteWorkspace(gomock.Any(), int64(1), testUserID).DoAndReturn(func(context.Context, int64, int64) ([]model.TaskAttachment, error) {
		if !slices.Equal(links.ended, []int64{1}) {
			t.Errorf("ended %v before the workspace was deleted", links.ended)
		}
		return nil, errDBDown
	})
	err := e.controller.DeleteWorkspace(context.Background(), entity.DeleteWorkspaceRequest{ID: 1, UserID: testUserIDStr})
	if !errors.Is(err, errDBDown) {
		t.Errorf("err = %v", err)
	}
}

func TestMergeForkEndsTheForksSlackTokenOnlyWhenItMerges(t *testing.T) {
	req := entity.MergeForkRequest{UserID: testUserIDStr, WorkspaceID: fkFork}
	setup := func(t *testing.T) (*machineTelemetryEnv, *endedLinks) {
		env := newMachineTelemetryEnv(t)
		links := linkedWorkspaces(testUserID, fkFork, fkParent)
		env.controller.(*controller).slackLinks = links
		env.repo.EXPECT().GetWorkspace(gomock.Any(), fkFork, testUserID).Return(forkWorkspace(), nil).Times(2)
		return env, links
	}

	t.Run("merged", func(t *testing.T) {
		env, links := setup(t)
		env.repo.EXPECT().CountUnfinishedTasks(gomock.Any(), []int64{fkFork}).Return(map[int64]int64{}, nil)
		env.repo.EXPECT().MergeForkIntoParent(gomock.Any(), fkFork, fkParent).Return(nil, nil)
		if _, err := env.controller.MergeFork(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(links.ended, []int64{fkFork}) {
			t.Errorf("ended %v", links.ended)
		}
	})
	t.Run("refused", func(t *testing.T) {
		env, links := setup(t)
		env.repo.EXPECT().CountUnfinishedTasks(gomock.Any(), []int64{fkFork}).Return(map[int64]int64{fkFork: 2}, nil)
		_, err := env.controller.MergeFork(context.Background(), req)
		wantForkErr(t, err, entity.ErrForkUnfinished, "2 tasks in this fork are not finished")
		if len(links.ended) != 0 {
			t.Errorf("ended %v", links.ended)
		}
	})
}

func TestClearDeletedAccountEndsItsSlackTokensFirst(t *testing.T) {
	for _, tc := range []struct {
		name    string
		deleted bool
		err     error
		ends    []int64
	}{
		{"deleted", true, nil, []int64{4, 5}},
		{"still there", false, nil, nil},
		{"cannot tell", true, errDBDown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDeletionEnv(t)
			links := linkedWorkspaces(testUserID, 4, 5)
			e.c.slackLinks = links
			e.repo.EXPECT().AccountDeleted(gomock.Any(), testUserID).Return(tc.deleted, tc.err)
			e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(context.Context, int64, any) (model.DeletedAccount, error) {
				if !slices.Equal(links.ended, tc.ends) {
					t.Errorf("ended %v before the rows were cleared, want %v", links.ended, tc.ends)
				}
				return model.DeletedAccount{}, nil
			})
			if err := e.c.ClearDeletedAccount(context.Background(), testUserID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
