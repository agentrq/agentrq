// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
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
