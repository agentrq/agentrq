// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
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
	imports                             *deletes
	gitlab                              *fakeGitLabApp
	told                                []int64
	// left are the files still to remove, as the repository holds them.
	left []model.DeletedFile
}

func newDeletionEnv(t *testing.T) *deletionEnv {
	t.Helper()
	e := &deletionEnv{machineTelemetryEnv: newMachineTelemetryEnv(t), files: &deletes{}, skills: &deletes{}, pano: &deletes{}, hooks: &deletes{}, avatars: &deletes{}, imports: &deletes{}, gitlab: &fakeGitLabApp{}}
	c := e.controller.(*controller)
	c.storage, c.skillStorage, c.panoStorage, c.hookStorage, c.avatarStorage, c.importStorage = e.files, e.skills, e.pano, e.hooks, e.avatars, e.imports
	c.gitlabApp, c.tokenKey = e.gitlab, testTokenKey
	c.accountDeleted = func(id int64) { e.told = append(e.told, id) }
	c.detach = func(f func()) { f() }
	e.c = c
	e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any(), deletedFilesPage).DoAndReturn(func(_ context.Context, store, after string, _ int) ([]model.DeletedFile, error) {
		// Pages of two, whatever is asked: the caller must go on past each.
		var page []model.DeletedFile
		for _, f := range e.left {
			if f.Store == store && f.StorageKey > after && len(page) < 2 {
				page = append(page, f)
			}
		}
		return page, nil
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
		{Store: model.FileStoreAttachments, StorageKey: "w-1/2/f"}, {Store: model.FileStoreSkills, StorageKey: "s"},
		{Store: model.FileStorePano, StorageKey: "p"}, {Store: model.FileStoreHooks, StorageKey: "h"}, {Store: model.FileStoreAvatars, StorageKey: "a"},
		{Store: model.FileStoreImports, StorageKey: "i"},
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
	if len(e.files.keys) != 0 || len(e.c.filesNotify) != 1 {
		t.Errorf("the worker removed %v itself, and woke the files' %d times: the next account waits for them", e.files.keys, len(e.c.filesNotify))
	}
	e.c.removeDeletedFiles(context.Background())
	for want, got := range map[string][]string{"w-1/2/f": e.files.keys, "s": e.skills.keys, "p": e.pano.keys, "h": e.hooks.keys, "a": e.avatars.keys, "r1": e.gitlab.revoked} {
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
			done := make(chan error, len(model.FileStores))
			release := make(chan struct{})
			e.repo.EXPECT().DeleteAccount(gomock.Any(), testUserID, gomock.Any()).Return(nil)
			e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).DoAndReturn(func(ctx context.Context, _ int64, _ time.Time) (model.DeletedAccount, error) {
				<-release
				return model.DeletedAccount{}, nil
			})
			e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _, _ string, _ int) ([]model.DeletedFile, error) {
				done <- ctx.Err()
				return nil, errDBDown
			}).Times(len(model.FileStores))
			ctx, cancel := context.WithCancel(context.Background())
			if err := c.DeleteAccount(ctx, confirmed); err != nil {
				t.Fatal(err)
			}
			cancel()
			close(release)
			// Every store's: the test must not end with the deletion under way.
			for range model.FileStores {
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("the request's end stopped the deletion: %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the data was never deleted")
				}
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
	e.c.reconnectGrace = time.Millisecond
	e.c.deletionNotify <- struct{}{}
	e.c.filesNotify <- struct{}{} // a wake already waiting is enough
	e.c.runAccountDeletions(context.Background())
	if len(q.pops) != 0 {
		t.Errorf("stopped with %d left", len(q.pops))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	e.c.runAccountDeletions(ctx)

	// Started, it is the same worker, and removes the files behind it;
	// without a queue there is none.
	e.left = oneOfEachFile()[:1]
	done := make(chan struct{})
	e.repo.EXPECT().ForgetDeletedFile(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, model.DeletedFile) error {
		close(done)
		return nil
	})
	e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), int64(8), gomock.Any()).Return(model.DeletedAccount{}, entity.ErrNotFound)
	<-e.c.filesNotify
	e.c.queue = &fakeFQ{pops: []fakePop{{data: account(8)}, {err: fq.ErrClosed}}}
	started, stop := context.WithCancel(context.Background())
	e.c.StartAccountDeletions(started)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the workers did not start")
	}
	stop()
	newDeletionEnv(t).c.StartAccountDeletions(context.Background())
}

// An account queued before a restart waits for its machines to come back, as
// none can be told to stop its agents before; one queued since does not.
func TestAccountDeletionWorker_WaitsForMachinesAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newDeletionEnv(t)
		start := time.Now()
		cleared := map[int64]time.Duration{}
		e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id int64, _ time.Time) (model.DeletedAccount, error) {
			cleared[id] = time.Since(start)
			return model.DeletedAccount{}, nil
		}).AnyTimes()
		q := &fakeFQ{}
		e.c.queue = q
		e.c.queueAccountDeletion(context.Background(), 1)
		q.pops = []fakePop{{data: account(1)}, {data: account(2)}, {data: account(3)}, {err: fq.ErrClosed}}
		e.c.runAccountDeletions(context.Background())
		if want := map[int64]time.Duration{1: 0, 2: reconnectGrace, 3: reconnectGrace}; !maps.Equal(cleared, want) {
			t.Errorf("cleared after %v, want %v", cleared, want)
		}
		// A shutdown does not wait: the daily job finds the account.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		q.pops = []fakePop{{data: account(4)}}
		e.c.runAccountDeletions(ctx)
		if _, ok := cleared[4]; ok {
			t.Error("cleared before its machines were back")
		}
	})
}

// oneRound begins once, and counts the rounds that run.
type oneRound struct{ began, running int }

func (r *oneRound) Begin(context.Context) (func(), bool) {
	if r.began++; r.began > 1 {
		return nil, false
	}
	r.running++
	return func() { r.running-- }, true
}

// The wait for the machines is in no round, which maintenance would wait for
// too; a server stopped in maintenance then leaves the account to the daily job.
func TestAccountDeletionWorker_WaitsInNoRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newDeletionEnv(t)
		e.c.queue = &fakeFQ{pops: []fakePop{{data: account(5)}}}
		r := &oneRound{}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			e.c.runAccountDeletions(writepass.WithRounds(context.Background(), r))
		}()
		time.Sleep(reconnectGrace / 2)
		if r.began != 1 || r.running != 0 {
			t.Errorf("%d rounds begun, %d running while it waits", r.began, r.running)
		}
		<-ended
	})
}

// A failure is tried again, then left to the daily job.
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
		done := c.finishAccountDeletion(context.Background(), testUserID)
		if tries != want || done != (failures < deletionAttempts) {
			t.Errorf("%d failures: tried %d times, want %d; done %v", failures, tries, want, done)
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
	if c.finishAccountDeletion(ctx, testUserID) {
		t.Error("a deletion cut short counts as done")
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
	if err := e.c.RemoveDeletedFiles(context.Background()); !errors.Is(err, errNoFileStore) {
		t.Errorf("err = %v, want the first failure", err)
	}
	if want := []model.DeletedFile{e.left[0], e.left[1], e.left[4], e.left[5]}; !slices.Equal(forgotten, want) {
		t.Errorf("forgot %v, want %v: a file still there keeps its row", forgotten, want)
	}
	if errNoFileStore.Error() == "" {
		t.Error("a missing store says nothing")
	}
}

func TestRemoveDeletedFiles_StopsWhenTheStoreIsDown(t *testing.T) {
	e := newDeletionEnv(t)
	down := errors.New("bucket down")
	e.skills.fail = map[string]error{removalProbeKey: down}
	for i := range 2 * deletedFilesGiveUp {
		key := fmt.Sprintf("s%03d", i)
		e.left = append(e.left, model.DeletedFile{Store: model.FileStoreSkills, StorageKey: key})
		e.skills.fail[key] = down
	}
	// The other stores' files go all the same.
	pano := model.DeletedFile{Store: model.FileStorePano, StorageKey: "p"}
	e.left = append(e.left, pano)
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	err := e.c.RemoveDeletedFiles(context.Background())
	if !errors.Is(err, down) || len(e.skills.keys) != deletedFilesGiveUp+1 || e.skills.keys[deletedFilesGiveUp] != removalProbeKey {
		t.Errorf("tried %v, %v; want it to stop after %d and one probe", e.skills.keys, err, deletedFilesGiveUp)
	}
	if !slices.Equal(forgotten, []model.DeletedFile{pano}) {
		t.Errorf("forgot %v, want the pano file: only one store is down", forgotten)
	}
}

// Files the store refuses for good, however many in a row, hold up none after
// them, stay listed, and are counted in what is logged.
func TestRemoveDeletedFiles_GoesPastRefusedFiles(t *testing.T) {
	e := newDeletionEnv(t)
	refused := errors.New("object name refused")
	// The key is the file's public link: not even a bucket's error, which
	// names the object's address, tells it.
	onDisk := &url.Error{Op: "Delete", URL: "https://bucket.example/skills/s000", Err: refused}
	e.skills.fail = map[string]error{}
	for i := range 2*deletedFilesGiveUp + 1 {
		key := fmt.Sprintf("s%03d", i)
		e.left = append(e.left, model.DeletedFile{Store: model.FileStoreSkills, StorageKey: key})
		e.skills.fail[key] = onDisk
	}
	good := model.DeletedFile{Store: model.FileStoreSkills, StorageKey: "z"}
	pano := model.DeletedFile{Store: model.FileStorePano, StorageKey: "p"}
	e.pano.fail = map[string]error{"p": errDBDown}
	e.left = append(e.left, good, pano)
	var forgotten []model.DeletedFile
	e.forgetting(&forgotten)
	err := e.c.RemoveDeletedFiles(context.Background())
	if !slices.Equal(forgotten, []model.DeletedFile{good}) {
		t.Errorf("forgot %v, want only the file that was removed", forgotten)
	}
	// Every store's failures are told, not only the first's.
	want := fmt.Sprintf("%d skills removals failed, listed in deleted_files", 2*deletedFilesGiveUp+1)
	if !errors.Is(err, refused) || !errors.Is(err, errDBDown) || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s000") {
		t.Errorf("err = %v, want it to say %q and the pano failure", err, want)
	}
}

// Rows that cannot be forgotten are the database failing, whatever the store
// says: the run stops, and leaves the store alone.
func TestRemoveDeletedFiles_StopsWhenTheDatabaseIsDown(t *testing.T) {
	e := newDeletionEnv(t)
	for i := range 2 * deletedFilesGiveUp {
		e.left = append(e.left, model.DeletedFile{Store: model.FileStoreSkills, StorageKey: fmt.Sprintf("s%03d", i)})
	}
	e.repo.EXPECT().ForgetDeletedFile(gomock.Any(), gomock.Any()).Return(errDBDown).Times(deletedFilesGiveUp)
	if err := e.c.RemoveDeletedFiles(context.Background()); !errors.Is(err, errDBDown) || len(e.skills.keys) != deletedFilesGiveUp {
		t.Errorf("tried %v, %v; want it to stop after %d, with no probe", e.skills.keys, err, deletedFilesGiveUp)
	}
}

// A list that cannot be read does not lose what had failed before it.
func TestRemoveDeletedFiles_TellsFailuresAndAListError(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	c := e.controller.(*controller)
	refused := errors.New("object name refused")
	c.skillStorage = &deletes{fail: map[string]error{"s": refused}}
	e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, store, after string, _ int) ([]model.DeletedFile, error) {
		switch {
		case store != model.FileStoreSkills:
			return nil, nil
		case after == "":
			return []model.DeletedFile{{Store: store, StorageKey: "s"}}, nil
		}
		return nil, errDBDown
	}).AnyTimes()
	if err := c.RemoveDeletedFiles(context.Background()); !errors.Is(err, refused) || !errors.Is(err, errDBDown) {
		t.Errorf("err = %v, want both failures", err)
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
	for _, tc := range []struct {
		job  model.AccountImportJob
		a    audit.Action
		want map[string]any
	}{
		{model.AccountImportJob{ID: 5, UserID: testUserID, ByUserID: 3, Kind: "account", FileSum: "s"}, audit.AccountImport,
			map[string]any{"job_id": monoflake.ID(5).String(), "sha256": "s", "reason": "account_deleted", "user_id": monoflake.ID(3).String(), "account_id": monoflake.ID(testUserID).String()}},
		{model.AccountImportJob{ID: 5, UserID: testUserID, Kind: "team", ThingID: 9}, audit.AccountDataFileImport,
			map[string]any{"kind": "team", "of": monoflake.ID(9).String(), "reason": "account_deleted"}},
	} {
		e.repo.EXPECT().ClearDeletedAccount(gomock.Any(), testUserID, gomock.Any()).Return(model.DeletedAccount{Imports: []model.AccountImportJob{tc.job}}, nil)
		if err := e.c.ClearDeletedAccount(ctx, testUserID); err != nil {
			t.Fatal(err)
		}
		l.only(t, tc.a, tc.want)
	}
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

// An upload of an import that the clean-up deletes is audited, by its mark; an
// attachment is not.
func TestRemoveDeletedFiles_AuditsAnImportsUpload(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	c := e.controller.(*controller)
	c.importStorage, c.storage = &deletes{}, &deletes{}
	e.repo.EXPECT().ListDeletedFiles(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, store, after string, _ int) ([]model.DeletedFile, error) {
		if after != "" || store != model.FileStoreImports && store != model.FileStoreAttachments {
			return nil, nil
		}
		return []model.DeletedFile{{Store: store, StorageKey: "the key"}}, nil
	}).AnyTimes()
	e.repo.EXPECT().ForgetDeletedFile(gomock.Any(), gomock.Any()).Return(nil).Times(2)
	l := captureAudit(t)
	if err := c.RemoveDeletedFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AccountImportFileDelete, map[string]any{"file": svclog.Mark("the key"), "actor": "system"})
}
