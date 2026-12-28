// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Emptying an account undoes what its rows held outside the database, tells
// of each workspace gone, and wakes the worker that removes the files.
func TestEmptyAccount(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	e.c.queue = &fakeFQ{}
	e.c.machines = machine.NewRegistry("one")
	links := linkedWorkspaces(testUserID)
	e.c.slackLinks = links
	var gone []int64
	e.c.machineGone = func(id int64) { gone = append(gone, id) }
	var emptied []int64
	e.c.accountEmptied = func(id int64, workspaces []int64) {
		emptied = append(append(emptied, id), workspaces...)
		if len(*e.events) != 0 {
			t.Error("closed after telling of the deletions, which would have removed the servers")
		}
	}
	e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ int64, at time.Time, stillDue base.AccountCheck) (model.DeletedAccount, error) {
		if stillDue(nil) != errDBDown {
			t.Error("the add-on's check was not passed on")
		}
		if at.Location() != time.UTC || time.Since(at) > time.Minute {
			t.Errorf("emptied at %v, want now in UTC", at)
		}
		return model.DeletedAccount{
			MachineIDs: []int64{9}, WorkspaceIDs: []int64{3, 4}, GitLab: gitlabRow(t),
			SlackLinks: []model.SlackWorkspaceLink{{WorkspaceID: 3}},
			Counts:     map[string]int64{"tasks": 5, "files": 1},
		}, nil
	})
	empty := AddOnEmptyAccount(func() AccountDeletionController { return e.c }, "closer")
	if err := empty(context.Background(), testUserID, func(*gorm.DB) error { return errDBDown }); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AccountDataDelete, map[string]any{"user_id": monoflake.ID(testUserID).String(), "addon": "closer",
		"deleted": map[string]any{"tasks": float64(5), "files": float64(1)}})
	if !slices.Equal(links.replaced, []int64{3}) || !slices.Equal(gone, []int64{9}) {
		t.Errorf("ended the Slack tokens of %v and forgot the terminals of %v", links.replaced, gone)
	}
	var told []int64
	for _, ev := range *e.events {
		// Stored, it would be a row under the account just emptied.
		if !ev.NotStored {
			t.Errorf("stored: %+v", ev)
		}
		if ev.Action != entity.ActionWorkspaceDelete || ev.UserID != testUserID || ev.ResourceID != ev.WorkspaceID || ev.ResourceType != entity.ResourceWorkspace {
			t.Errorf("event %+v", ev)
		}
		told = append(told, ev.WorkspaceID)
	}
	if !slices.Equal(told, []int64{3, 4}) || !slices.Equal(emptied, []int64{testUserID, 3, 4}) || len(e.told) != 0 {
		t.Errorf("told of workspaces %v, emptied %v, deleted %v", told, emptied, e.told)
	}
	if !slices.Equal(e.gitlab.revoked, []string{"r1"}) || len(e.c.filesNotify) != 1 {
		t.Errorf("revoked %v, the files' worker woken %d times", e.gitlab.revoked, len(e.c.filesNotify))
	}
	// One woken already is not waited for.
	e.c.accountEmptied = nil
	e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(model.DeletedAccount{}, nil)
	if err := e.c.EmptyAccount(context.Background(), testUserID, "closer", func(*gorm.DB) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// With no queue the files are removed behind the call, whose end leaves that
// alone, and nothing else is needed of a server that holds nothing open.
func TestEmptyAccount_WithoutAQueue(t *testing.T) {
	e := newDeletionEnv(t)
	e.left = oneOfEachFile()
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	ctx, cancel := context.WithCancel(context.Background())
	e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, int64, time.Time, base.AccountCheck) (model.DeletedAccount, error) {
		cancel()
		return model.DeletedAccount{}, nil
	})
	if err := e.c.EmptyAccount(ctx, testUserID, "closer", func(*gorm.DB) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(forgotten, e.left) {
		t.Errorf("forgot %v", forgotten)
	}
}

// What is refused deletes nothing and says so as an add-on reads it.
func TestEmptyAccount_Refused(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	e.c.accountEmptied = func(int64, []int64) { t.Error("closed what an account holds") }
	add := AddOnEmptyAccount(func() AccountDeletionController { return e.c }, "closer")
	empty := func(ctx context.Context, id int64) error { return add(ctx, id, func(*gorm.DB) error { return nil }) }
	if err := add(context.Background(), testUserID, nil); !errors.Is(err, errNoCheck) {
		t.Errorf("no check: %v", err)
	}
	if err := empty(context.Background(), 0); err == nil {
		t.Errorf("no account: %v", err)
	}
	var refusal *addon.Refusal
	if err := empty(context.Background(), rootaccount.ID); !errors.As(err, &refusal) || refusal.Status != 422 {
		t.Errorf("root: %#v", err)
	}
	e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(model.DeletedAccount{}, base.ErrNotFound)
	if err := empty(context.Background(), testUserID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("not there: %v", err)
	}
	e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(model.DeletedAccount{}, errDBDown)
	if err := empty(context.Background(), testUserID); !errors.Is(err, errDBDown) {
		t.Errorf("database down: %v", err)
	}
	if len(*e.events) != 0 {
		t.Errorf("told of %v", *e.events)
	}
	l.none(t)
}

// The look answers the counts, and refuses what emptying refuses.
func TestAccountContents(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	look := AddOnAccountContents(func() AccountDeletionController { return e.c })
	want := map[string]int64{"tasks": 2}
	e.repo.EXPECT().CountAccountData(gomock.Any(), testUserID).Return(want, nil)
	if got, err := look(context.Background(), testUserID); err != nil || !maps.Equal(got, want) {
		t.Errorf("counted %v, %v", got, err)
	}
	var refusal *addon.Refusal
	if _, err := look(context.Background(), rootaccount.ID); !errors.As(err, &refusal) {
		t.Errorf("root: %v", err)
	}
	e.repo.EXPECT().CountAccountData(gomock.Any(), testUserID).Return(nil, base.ErrNotFound)
	if _, err := look(context.Background(), testUserID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("not there: %v", err)
	}
	l.none(t)
}

// The check's own error reaches the add-on as it gave it.
func TestEmptyAccount_ItsChecksOwnError(t *testing.T) {
	for name, own := range map[string]error{
		"a refusal":          &addon.Refusal{Status: 409, Message: "opened again"},
		"one over not found": fmt.Errorf("no pending row: %w", addon.ErrNotFound),
	} {
		t.Run(name, func(t *testing.T) {
			e := newDeletionEnv(t)
			e.repo.EXPECT().EmptyAccount(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ int64, _ time.Time, stillDue base.AccountCheck) (model.DeletedAccount, error) {
					return model.DeletedAccount{}, stillDue(nil)
				})
			empty := AddOnEmptyAccount(func() AccountDeletionController { return e.c }, "closer")
			if err := empty(context.Background(), testUserID, func(*gorm.DB) error { return own }); err != own {
				t.Errorf("answered %#v", err)
			}
		})
	}
}
