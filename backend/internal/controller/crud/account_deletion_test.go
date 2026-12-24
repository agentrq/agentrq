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
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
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

var confirmed = entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: "DELETE ALL MY DATA"}

// The request marks the account and queues the rest, which the worker deletes.
func TestDeleteAccount(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	q := &fakeFQ{}
	e.c.queue = q
	detached := false
	e.c.detach = func(func()) { detached = true }
	e.left = oneOfEachFile()
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	var at time.Time
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(_ context.Context, _ int64, when time.Time) error {
		at = when
		return nil
	})
	if err := e.c.DeleteAccount(context.Background(), confirmed); err != nil {
		t.Fatal(err)
	}
	if at.Location() != time.UTC || time.Since(at) > time.Minute {
		t.Errorf("deleted at %v, want now in UTC", at)
	}
	if !slices.Equal(e.told, []int64{testUserID}) {
		t.Errorf("told of %v, want the account, so its tokens stop", e.told)
	}
	l.only(t, audit.AccountDelete, map[string]any{"user_id": monoflake.ID(testUserID).String()})
	if ev := *e.events; len(ev) != 1 || ev[0].Action != entity.ActionAccountDelete || ev[0].UserID != testUserID || ev[0].WorkspaceID != 0 {
		t.Errorf("events %+v", ev)
	}
	if got := q.queued(); !slices.Equal(got, []int64{testUserID}) || detached || len(e.c.deletionNotify) != 1 {
		t.Errorf("queued %v, deleted beside the queue %v, the worker woken %d times", got, detached, len(e.c.deletionNotify))
	}
	// A second account while the worker is still to wake waits its turn.
	e.c.queueAccountDeletion(context.Background(), 8)
	if got := q.queued(); len(got) != 2 {
		t.Errorf("queued %v", got)
	}

	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{MachineIDs: []int64{9}, GitLab: gitlabRow(t)}, nil)
	e.c.machines = machine.NewRegistry("one")
	q.pops = []fakePop{{data: account(testUserID)}, {err: fq.ErrClosed}}
	e.c.runAccountDeletions(context.Background())
	for want, got := range map[string][]string{"w-1/2/f f": {strings.Join(e.files.keys, " ")}, "s": e.skills.keys, "p": e.pano.keys, "h": e.hooks.keys, "a": e.avatars.keys, "r1": e.gitlab.revoked} {
		if !slices.Equal(got, []string{want}) {
			t.Errorf("removed %v, want %s", got, want)
		}
	}
	if !slices.Equal(forgotten, e.left) {
		t.Errorf("forgot %v, want each file once it was removed", forgotten)
	}
}

// A queue that cannot take the account, or none, does not keep its data: it
// is deleted behind the request, on a context the request's end leaves alone.
func TestDeleteAccount_WithoutAQueue(t *testing.T) {
	for name, q := range map[string]fq.FileQueue{"none": nil, "one that is full": &fakeFQ{pushErr: errDBDown}} {
		t.Run(name, func(t *testing.T) {
			e := newMachineTelemetryEnv(t)
			c := e.controller.(*controller)
			c.queue = q
			done := make(chan error, 1)
			release := make(chan struct{})
			e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(nil)
			e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(ctx context.Context, _ int64, _ time.Time) (model.DeletedAccount, error) {
				<-release
				return model.DeletedAccount{}, nil
			})
			e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ model.DeletedFile, _ int) ([]model.DeletedFile, error) {
				done <- ctx.Err()
				return nil, errDBDown
			})
			ctx, cancel := context.WithCancel(context.Background())
			if err := c.DeleteAccount(ctx, confirmed); err != nil {
				t.Fatal(err)
			}
			cancel()
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("the request's end stopped the deletion: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("the data was never deleted")
			}
		})
	}
}

// The worker skips what is not an account, carries on after a failed read,
// and stops when the queue closes or ctx ends.
func TestAccountDeletionWorker(t *testing.T) {
	e := newDeletionEnv(t)
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{}, nil)
	q := &fakeFQ{pops: []fakePop{
		{data: []byte("bad")},
		{err: errors.New("disk")}, // waits, woken at once
		{data: account(testUserID)},
		{err: fq.ErrEmpty}, // waits a poll
		{err: fq.ErrClosed},
	}}
	e.c.queue = q
	e.c.deletionNotify <- struct{}{}
	e.c.runAccountDeletions(context.Background())
	if len(q.pops) != 0 {
		t.Errorf("stopped with %d left", len(q.pops))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	e.c.runAccountDeletions(ctx)

	// Started, it is the same worker; without a queue there is none.
	done := make(chan struct{})
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), int64(8), gomock.Any()).DoAndReturn(func(context.Context, int64, time.Time) (model.DeletedAccount, error) {
		close(done)
		return model.DeletedAccount{}, entity.ErrNotFound
	})
	started := &fakeFQ{pops: []fakePop{{data: account(8)}, {err: fq.ErrClosed}}}
	e.c.queue = started
	e.c.StartAccountDeletions(context.Background())
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not start")
	}
	e.c.queue = nil
	e.c.StartAccountDeletions(context.Background())
}

// A failure is tried again, then left to the daily job, its files with it.
func TestFinishAccountDeletion_TriesAgain(t *testing.T) {
	for failures, want := range map[int]int{1: 2, deletionAttempts: deletionAttempts} {
		e := newMachineTelemetryEnv(t)
		c := e.controller.(*controller)
		c.deletionRetry = time.Millisecond
		tries := 0
		e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(context.Context, int64, time.Time) (model.DeletedAccount, error) {
			if tries++; tries <= failures {
				return model.DeletedAccount{}, errDBDown
			}
			return model.DeletedAccount{}, nil
		}).AnyTimes()
		listed := 0
		e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, model.DeletedFile, int) ([]model.DeletedFile, error) {
			listed++
			return nil, nil
		}).AnyTimes()
		c.finishAccountDeletion(context.Background(), testUserID)
		if tries != want || (listed == 1) != (failures < deletionAttempts) {
			t.Errorf("%d failures: tried %d times, want %d; files looked at %d times", failures, tries, want, listed)
		}
	}
	// A shutdown does not wait for the next try.
	e := newMachineTelemetryEnv(t)
	c := e.controller.(*controller)
	c.deletionRetry = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(context.Context, int64, time.Time) (model.DeletedAccount, error) {
		cancel()
		return model.DeletedAccount{}, errDBDown
	})
	c.finishAccountDeletion(ctx, testUserID)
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
		err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: typed})
		var refused *entity.AccountDeletionError
		if !errors.As(err, &refused) || refused.Error() != "Type DELETE ALL MY DATA to delete your account" {
			t.Errorf("typed %q: %v", typed, err)
		}
	}
	if err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{Confirmation: entity.AccountDeletionPhrase}); !errors.Is(err, errInvalidAccount) || err.Error() != "invalid account" {
		t.Errorf("no account: %v", err)
	}
	e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(errDBDown)
	if err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: testUserIDStr, Confirmation: entity.AccountDeletionPhrase}); !errors.Is(err, errDBDown) {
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
