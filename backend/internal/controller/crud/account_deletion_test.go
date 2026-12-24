// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/avatar"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// deletes is a store recording the keys deleted from it.
type deletes struct {
	storage.Service
	keys []string
}

func (d *deletes) Delete(key string) error { d.keys = append(d.keys, key); return nil }

type removedAvatars struct {
	avatar.Service
	links []string
	err   error
}

func (a *removedAvatars) Remove(_ context.Context, _ int64, link string) error {
	a.links = append(a.links, link)
	return a.err
}

type deletionEnv struct {
	*machineTelemetryEnv
	c                          *controller
	files, skills, pano, hooks *deletes
	avatars                    *removedAvatars
	gitlab                     *fakeGitLabApp
	told                       []int64
}

func newDeletionEnv(t *testing.T) *deletionEnv {
	t.Helper()
	e := &deletionEnv{machineTelemetryEnv: newMachineTelemetryEnv(t), files: &deletes{}, skills: &deletes{}, pano: &deletes{}, hooks: &deletes{},
		avatars: &removedAvatars{}, gitlab: &fakeGitLabApp{}}
	c := e.controller.(*controller)
	c.storage, c.skillStorage, c.panoStorage, c.hookStorage = e.files, e.skills, e.pano, e.hooks
	c.avatars, c.gitlabApp, c.tokenKey = e.avatars, e.gitlab, testTokenKey
	c.accountDeleted = func(id int64) { e.told = append(e.told, id) }
	c.detach = func(f func()) { f() }
	e.c = c
	return e
}

// leftovers is what the repository answers for an account that had one of
// each thing kept outside the database.
func leftovers(t *testing.T) model.DeletedAccount {
	t.Helper()
	token, nonce, err := security.Encrypt("r1", testTokenKey)
	if err != nil {
		t.Fatal(err)
	}
	return model.DeletedAccount{
		WorkspaceIDs: []int64{7, 8}, MachineIDs: []int64{9},
		Attachments: map[int64][]model.TaskAttachment{7: {{TaskID: 70, ID: "f1"}}},
		SkillFiles:  []string{"skill-1"}, PanoFiles: []string{"pano-1"}, HookModules: []string{"u-1/hook-2/x.wasm"},
		Picture: "https://cdn/avatars/u-1/0123456789abcdef.png",
		GitLab:  &model.GitLabConnection{Host: e2eGitLabHost, RefreshToken: token, RefreshNonce: nonce},
	}
}

const e2eGitLabHost = "gitlab.example"

func (e *deletionEnv) wantPurged(t *testing.T) {
	t.Helper()
	for name, got := range map[string][]string{
		storage.AttachmentKey(7, 70, "f1"): e.files.keys, "skill-1": e.skills.keys, "pano-1": e.pano.keys, "u-1/hook-2/x.wasm": e.hooks.keys,
		"https://cdn/avatars/u-1/0123456789abcdef.png": e.avatars.links, "r1": e.gitlab.revoked,
	} {
		if !slices.Equal(got, []string{name}) {
			t.Errorf("removed %v, want %s", got, name)
		}
	}
}

func TestDeleteAccount(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	var at time.Time
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(_ context.Context, _ int64, when time.Time) (model.DeletedAccount, error) {
		at = when
		return leftovers(t), nil
	})
	rs, err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: "DELETE ALL MY DATA"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rs.WorkspaceIDs, []int64{7, 8}) || !slices.Equal(rs.MachineIDs, []int64{9}) {
		t.Errorf("answered %+v", rs)
	}
	if at.Location() != time.UTC || time.Since(at) > time.Minute {
		t.Errorf("deleted at %v, want now in UTC", at)
	}
	e.wantPurged(t)
	if !slices.Equal(e.told, []int64{testUserID}) {
		t.Errorf("told of %v, want the account, so its tokens stop", e.told)
	}
	l.only(t, audit.AccountDelete, map[string]any{"user_id": monoflake.ID(testUserID).String(), "workspaces": float64(2), "machines": float64(1)})
	if ev := *e.events; len(ev) != 1 || ev[0].Action != entity.ActionAccountDelete || ev[0].UserID != testUserID || ev[0].WorkspaceID != 0 {
		t.Errorf("events %+v", ev)
	}
}

// The files go after the answer, on a context the request's end leaves alone.
func TestDeleteAccount_RemovesFilesBehindTheRequest(t *testing.T) {
	e := newDeletionEnv(t)
	e.c.detach = New(Params{}).(*controller).detach
	done := make(chan error, 1)
	e.c.avatars = avatarFunc(func(ctx context.Context) error { done <- ctx.Err(); return nil })
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{Picture: "x"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := e.c.DeleteAccount(ctx, entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: entity.AccountDeletionPhrase}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the request's end stopped the clean-up: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the files were never removed")
	}
}

type avatarFunc func(ctx context.Context) error

func (f avatarFunc) Mirror(context.Context, int64, string, string) (string, error) { return "", nil }
func (f avatarFunc) Remove(ctx context.Context, _ int64, _ string) error           { return f(ctx) }

func TestDeleteAccount_Refusals(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	for _, typed := range []string{"", "delete all my data", "DELETE ALL MY DATA ", "DELETE"} {
		_, err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: typed})
		var refused *entity.AccountDeletionError
		if !errors.As(err, &refused) || refused.Error() != "Type DELETE ALL MY DATA to delete your account" {
			t.Errorf("typed %q: %v", typed, err)
		}
	}
	if _, err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{Confirmation: entity.AccountDeletionPhrase}); !errors.Is(err, errInvalidAccount) || err.Error() != "invalid account" {
		t.Errorf("no account: %v", err)
	}
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{}, errDBDown)
	if _, err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: entity.AccountDeletionPhrase}); !errors.Is(err, errDBDown) {
		t.Errorf("a failed deletion: %v", err)
	}
	l.none(t)
	if len(e.told) != 0 || len(*e.events) != 0 || len(e.files.keys) != 0 {
		t.Errorf("a refused deletion told %v, emitted %v, removed %v", e.told, *e.events, e.files.keys)
	}
}

func TestClearDeletedAccount(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	ctx := context.Background()
	e.avatars.err = errDBDown // logged, and the rest still goes
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(leftovers(t), nil)
	if err := e.c.ClearDeletedAccount(ctx, testUserID); err != nil {
		t.Fatal(err)
	}
	e.wantPurged(t)
	l.none(t)
	for _, tc := range []struct{ err, want error }{{entity.ErrNotFound, nil}, {errDBDown, errDBDown}} {
		e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{}, tc.err)
		if err := e.c.ClearDeletedAccount(ctx, testUserID); !errors.Is(err, tc.want) {
			t.Errorf("the repository's %v came back as %v", tc.err, err)
		}
	}

	// A server with no store of its own for hooks and pictures, and an
	// account that had nothing, has nothing to remove.
	e.c.hookStorage, e.c.avatars, e.c.accountDeleted = nil, nil, nil
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{Picture: "x", HookModules: []string{"y"}}, nil)
	if _, err := e.c.DeleteAccount(ctx, entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: entity.AccountDeletionPhrase}); err != nil {
		t.Errorf("with nothing to remove: %v", err)
	}
}
