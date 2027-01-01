// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
	"github.com/golang/mock/gomock"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicInBackgroundWorkIsRecovered(t *testing.T) {
	c := &controller{}
	recoverytest.Want(t, "git sync: pushing for an account", func() {
		if err := c.handleGitSync(context.Background(), 1); !errors.Is(err, recovery.ErrPanicked) {
			t.Errorf("handleGitSync = %v", err)
		}
	})
	recoverytest.Want(t, "git sync: queueing after a wait", func() {
		c.gitSyncStarted.Store(true)
		c.tripGitBreaker(model.WorkspaceGitSync{UserID: 1}, time.Millisecond)
	})
	recoverytest.Want(t, "accounts: deleting an account's data", func() {
		if c.finishAccountDeletion(context.Background(), 1) {
			t.Error("a deletion that panicked was taken for finished")
		}
	})
	recoverytest.Want(t, "accounts: removing a deleted account's files", func() { c.removeDeletedFiles(context.Background()) })
	recoverytest.Want(t, "crud: background work", func() {
		New(Params{}).(*controller).detach(func() { panic("boom") })
	})
}

func TestAPanicPushingOneWorkspaceLeavesTheNext(t *testing.T) {
	pushed := false
	recoverytest.Want(t, "git sync: pushing a workspace", func() {
		pushEach(func() { panic("boom") })
		pushEach(func() { pushed = true })
	})
	if !pushed {
		t.Error("the next workspace was not pushed")
	}
}

// An account whose check a panic cut short is checked again at its next join,
// as one whose check failed is.
func TestAPanicCheckingAnAccountOnJoinLeavesItUnchecked(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().HasFailedGitSync(gomock.Any(), int64(7)).Return(false, nil).Times(2)
	asked := 0
	c := New(Params{Repository: repo, GitSyncAddOns: []GitSyncAddOn{{Name: "kit", GitSync: &addon.GitSync{
		HasFailed: func(context.Context, int64) (bool, error) {
			if asked++; asked == 1 {
				panic("boom")
			}
			return false, nil
		},
	}}}}).(*controller)
	c.gitSyncStarted.Store(true)
	recoverytest.Want(t, "test", func() {
		defer recovery.Log("test")
		_, _ = c.GitSyncJoined(context.Background(), 7)
	})
	if _, err := c.GitSyncJoined(context.Background(), 7); err != nil || asked != 2 {
		t.Errorf("asked %d times, err %v", asked, err)
	}
}

type panickingPusher struct{}

func (panickingPusher) Push(context.Context, gitsync.Target, gitsync.Snapshot, string) (gitsync.Result, error) {
	panic("boom")
}

// A push a panic cuts short is recorded as failed, a workspace's and an
// add-on's: the page would go on showing the one before as good, and no join
// would try it again.
func TestAPanicPushingRecordsThePushAsFailed(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.groupTarget()
	e.saveGitHub(t)
	before, err := e.c.repository.GetWorkspaceGitSync(e.ctx, skUser, skWS)
	if err != nil {
		t.Fatal(err)
	}
	// A change for both to push.
	e.remember(t, "new.md", "x", 0)
	e.group.targetSkills[1] = []addon.GitSkill{groupSkill("g50", "deploy", 1, time.Unix(1700000000, 0))}
	e.c.gitSync = panickingPusher{}
	recoverytest.Want(t, "git sync: pushing a workspace", func() {
		if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
			t.Error(err)
		}
	})
	got, err := e.c.repository.GetWorkspaceGitSync(e.ctx, skUser, skWS)
	if err != nil || got.LastError != recovery.ErrPanicked.Error() || got.LastSyncedAt == nil || got.Digest != before.Digest {
		t.Errorf("the workspace's sync records %+v, %v", got, err)
	}
	if got := e.group.target(1); got.LastError != recovery.ErrPanicked.Error() {
		t.Errorf("the add-on's sync records %+v", got)
	}
}
