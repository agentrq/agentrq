// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// deletes is a store recording the keys deleted from it, refusing those in
// fail.
type deletes struct {
	storage.Service
	keys []string
	fail map[string]error
}

func (d *deletes) Delete(key string) error { d.keys = append(d.keys, key); return d.fail[key] }

type deletionEnv struct {
	*machineTelemetryEnv
	c                                   *controller
	files, skills, pano, hooks, avatars *deletes
	gitlab                              *fakeGitLabApp
	told                                []int64
	// left are the files still to remove, as the repository holds them.
	left []model.DeletedFile
}

func newDeletionEnv(t *testing.T) *deletionEnv {
	t.Helper()
	e := &deletionEnv{machineTelemetryEnv: newMachineTelemetryEnv(t), files: &deletes{}, skills: &deletes{}, pano: &deletes{}, hooks: &deletes{}, avatars: &deletes{}, gitlab: &fakeGitLabApp{}}
	c := e.controller.(*controller)
	c.storage, c.skillStorage, c.panoStorage, c.hookStorage, c.avatarStorage = e.files, e.skills, e.pano, e.hooks, e.avatars
	c.gitlabApp, c.tokenKey = e.gitlab, testTokenKey
	c.accountDeleted = func(id int64) { e.told = append(e.told, id) }
	c.detach = func(f func()) { f() }
	e.c = c
	e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), deletedFilesPage).DoAndReturn(func(_ context.Context, after model.DeletedFile, _ int) ([]model.DeletedFile, error) {
		// Pages of two, whatever is asked: the caller must go on past each.
		i := slices.Index(e.left, after) + 1
		return slices.Clone(e.left[i:min(i+2, len(e.left))]), nil
	}).AnyTimes()
	return e
}

// forgetting lets files be forgotten, each leaving left at the end, as pages
// are still read by position.
func (e *deletionEnv) forgetting(forgotten *[]model.DeletedFile) {
	e.repo.EXPECT().ForgetDeletedFile(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, f model.DeletedFile) error {
		*forgotten = append(*forgotten, f)
		return nil
	}).AnyTimes()
}

func gitlabRow(t *testing.T) *model.GitLabConnection {
	t.Helper()
	token, nonce, err := security.Encrypt("r1", testTokenKey)
	if err != nil {
		t.Fatal(err)
	}
	return &model.GitLabConnection{Host: "gitlab.example", RefreshToken: token, RefreshNonce: nonce}
}

func oneOfEachFile() []model.DeletedFile {
	return []model.DeletedFile{
		{Store: model.FileStoreAttachments, StorageKey: "w-1/2/f"}, {Store: model.FileStoreAvatars, StorageKey: "a"},
		{Store: model.FileStoreHooks, StorageKey: "h"}, {Store: model.FileStorePano, StorageKey: "p"}, {Store: model.FileStoreSkills, StorageKey: "s"},
	}
}

func TestDeleteAccount(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	e.left = oneOfEachFile()
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	var at time.Time
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(_ context.Context, _ int64, when time.Time) (model.DeletedAccount, error) {
		at = when
		return model.DeletedAccount{Workspaces: 2, MachineIDs: []int64{9}, Sessions: []model.MachineSession{{MachineID: 9, ID: 90}}, GitLab: gitlabRow(t)}, nil
	})
	rs, err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: "DELETE ALL MY DATA"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rs.MachineIDs, []int64{9}) || !slices.Equal(rs.Sessions, []entity.MachineSession{{MachineID: 9, ID: monoflake.ID(90).String()}}) {
		t.Errorf("answered %+v", rs)
	}
	if at.Location() != time.UTC || time.Since(at) > time.Minute {
		t.Errorf("deleted at %v, want now in UTC", at)
	}
	for want, got := range map[string][]string{"w-1/2/f f": {strings.Join(e.files.keys, " ")}, "s": e.skills.keys, "p": e.pano.keys, "h": e.hooks.keys, "a": e.avatars.keys, "r1": e.gitlab.revoked} {
		if !slices.Equal(got, []string{want}) {
			t.Errorf("removed %v, want %s", got, want)
		}
	}
	if !slices.Equal(forgotten, e.left) {
		t.Errorf("forgot %v, want each file once it was removed", forgotten)
	}
	if !slices.Equal(e.told, []int64{testUserID}) {
		t.Errorf("told of %v, want the account, so its tokens stop", e.told)
	}
	l.only(t, audit.AccountDelete, map[string]any{"user_id": monoflake.ID(testUserID).String(), "workspaces": float64(2), "machines": float64(1)})
	if ev := *e.events; len(ev) != 1 || ev[0].Action != entity.ActionAccountDelete || ev[0].UserID != testUserID || ev[0].WorkspaceID != 0 {
		t.Errorf("events %+v", ev)
	}
}

// The files go after the answer, on a context the request's end leaves
// alone, and one that fails does not fail the deletion.
func TestDeleteAccount_RemovesFilesBehindTheRequest(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	done := make(chan error, 1)
	e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ model.DeletedFile, _ int) ([]model.DeletedFile, error) {
		done <- ctx.Err()
		return nil, errDBDown
	})
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := e.controller.DeleteAccount(ctx, entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: entity.AccountDeletionPhrase}); err != nil {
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

func TestRemoveDeletedFiles_KeepsWhatFails(t *testing.T) {
	e := newDeletionEnv(t)
	e.left = oneOfEachFile()
	down := errors.New("bucket down")
	e.hooks.fail = map[string]error{"h": down}
	e.c.panoStorage = nil // not on this server
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	if err := e.c.RemoveDeletedFiles(context.Background()); !errors.Is(err, down) {
		t.Errorf("err = %v, want the first failure", err)
	}
	if want := []model.DeletedFile{e.left[0], e.left[1], e.left[4]}; !slices.Equal(forgotten, want) {
		t.Errorf("forgot %v, want %v: a file still there keeps its row", forgotten, want)
	}
	if errNoFileStore.Error() == "" {
		t.Error("a missing store says nothing")
	}
}

func TestRemoveDeletedFiles_StopsWhenTheStoreIsDown(t *testing.T) {
	e := newDeletionEnv(t)
	down := errors.New("bucket down")
	e.skills.fail = map[string]error{}
	for i := range 2 * deletedFilesGiveUp {
		key := fmt.Sprintf("s%03d", i)
		e.left = append(e.left, model.DeletedFile{Store: model.FileStoreSkills, StorageKey: key})
		e.skills.fail[key] = down
	}
	if err := e.c.RemoveDeletedFiles(context.Background()); !errors.Is(err, down) || len(e.skills.keys) != deletedFilesGiveUp {
		t.Errorf("tried %d files, %v; want it to stop at %d", len(e.skills.keys), err, deletedFilesGiveUp)
	}
}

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
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{GitLab: gitlabRow(t)}, nil)
	if err := e.c.ClearDeletedAccount(ctx, testUserID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.gitlab.revoked, []string{"r1"}) {
		t.Errorf("revoked %v", e.gitlab.revoked)
	}
	l.none(t)
	for _, tc := range []struct{ err, want error }{{entity.ErrNotFound, nil}, {errDBDown, errDBDown}} {
		e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{}, tc.err)
		if err := e.c.ClearDeletedAccount(ctx, testUserID); !errors.Is(err, tc.want) {
			t.Errorf("the repository's %v came back as %v", tc.err, err)
		}
	}
}

// swapped mirrors every picture to link.
type swapped struct{ link string }

func (s swapped) Mirror(context.Context, int64, string, string) (string, error) { return s.link, nil }

// A picture a sign-in replaces is removed, or it would outlive the account;
// a sign-in whose save fails, as when the account is just deleted, removes
// the new one instead.
func TestASignInRemovesThePictureItReplaces(t *testing.T) {
	const old, now = "https://cdn/u/0000000000000001.png", "https://cdn/u/0000000000000002.png"
	key := func(link string) string { return storage.AvatarKey(testUserID, link) }
	for name, tc := range map[string]struct {
		had    string
		saved  error
		remove []string
		fail   error
	}{
		"replaced":           {had: old, remove: []string{key(old)}},
		"could not remove":   {had: old, remove: []string{key(old)}, fail: errDBDown},
		"the same":           {had: now},
		"the provider's own": {had: "https://lh3/photo"},
		"account deleted":    {had: old, saved: entity.ErrNotFound, remove: []string{key(now)}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newDeletionEnv(t)
			e.c.avatars = swapped{now}
			e.avatars.fail = map[string]error{key(old): tc.fail}
			e.repo.EXPECT().FindUserByEmail(gomock.Any(), "a@x").Return(model.User{ID: testUserID, Email: "a@x", Picture: tc.had}, nil)
			e.repo.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, u model.User) (model.User, error) {
				if tc.saved != nil {
					return model.User{}, tc.saved
				}
				return u, nil
			})
			_, err := e.c.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: "a@x", Name: "New name", Picture: "https://p/x"})
			if !errors.Is(err, tc.saved) || !slices.Equal(e.avatars.keys, tc.remove) {
				t.Errorf("%v, removed %v, want %v", err, e.avatars.keys, tc.remove)
			}
		})
	}
}
