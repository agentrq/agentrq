// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// formerIDs has the account now had the id former.
type formerIDs struct{ former, now int64 }

func (f formerIDs) Current(id int64) int64 {
	if id == f.former {
		return f.now
	}
	return id
}

func (f formerIDs) Former(id int64) []int64 {
	if id == f.now {
		return []int64{f.former}
	}
	return nil
}

func TestTheRootAccountCannotBeDeleted(t *testing.T) {
	e := newDeletionEnv(t)
	err := e.c.DeleteAccount(context.Background(), entity.DeleteAccountRequest{UserID: monoflake.ID(rootaccount.ID).String(), Confirmation: entity.AccountDeletionPhrase})
	var refused *entity.AccountDeletionError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v", err)
	}
}

// A picture copied while the account had another id is under that id: it is
// removed with the rest, and stays while it is the one kept.
func TestAReplacedPictureUnderAFormerIDIsRemoved(t *testing.T) {
	const former = int64(482467435371298817)
	link := func(id int64, name string) string { return "https://cdn/avatars/" + storage.AvatarPrefix(id) + name }
	const a, b = "0000000000000001.png", "0000000000000002.png"
	for name, tc := range map[string]struct {
		gone, kept string
		remove     []string
	}{
		"replaced":             {link(former, a), link(1, b), []string{storage.AvatarPrefix(1) + a, storage.AvatarPrefix(former) + a}},
		"the same picture now": {link(former, a), link(1, a), []string{storage.AvatarPrefix(former) + a}},
		"kept as it is":        {link(former, a), link(former, a), nil},
		"a refused new one":    {link(1, a), link(former, a), []string{storage.AvatarPrefix(1) + a}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newDeletionEnv(t)
			e.c.accountIDs = formerIDs{former: former, now: 1}
			e.c.forgetPicture(1, tc.gone, tc.kept)
			if !slices.Equal(e.avatars.keys, tc.remove) {
				t.Errorf("removed %v, want %v", e.avatars.keys, tc.remove)
			}
		})
	}
}

// A push queued under the former id, before the restart that changed it, is
// the account's now.
func TestGitSyncQueuedUnderAFormerIDIsPushed(t *testing.T) {
	e := newGitSyncEnv(t)
	const former = int64(482467435371298817)
	e.c.accountIDs = formerIDs{former: former, now: skUser}
	e.c.queue, e.c.gitSyncNotify = &fakeFQ{pops: []fakePop{{data: account(former)}, {err: fq.ErrClosed}}}, make(chan struct{}, 1)
	e.c.gitSyncPending.Store(skUser, struct{}{})
	e.c.runGitSync(e.ctx)
	if _, waits := e.c.gitSyncPending.Load(skUser); waits {
		t.Error("the account's push still waits")
	}
}

// A provider that says a person has root's address signs nobody in, whether
// root has an account yet or not: nothing is read or made.
func TestAProviderCannotSignAnyoneInAsRoot(t *testing.T) {
	e := newTestController(t)
	for _, email := range []string{rootaccount.Email, " Root@AgentRQ.local"} {
		res, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: email, Name: "Mallory"})
		if res != nil || !errors.Is(err, entity.ErrRootAccountEmail) {
			t.Errorf("%q signed in as %+v, %v", email, res, err)
		}
	}
}

// A machine is told the first id its account had, and any other account's
// its own: agentrqd takes another id for another account.
func TestAnEnrolmentIsToldTheAccountsFirstID(t *testing.T) {
	const former = int64(482467435371298817)
	c := &controller{}
	if got := c.firstAccountID(1); got != 1 {
		t.Errorf("with no record: %d", got)
	}
	c.accountIDs = formerIDs{former: former, now: 1}
	for id, want := range map[int64]int64{1: former, 7: 7} {
		if got := c.firstAccountID(id); got != want {
			t.Errorf("account %d is told %d, want %d", id, got, want)
		}
	}
}

// A push after the account's id changed is the last one's to the letter: the
// same folders, so nothing of the last is left beside it, and no new commit.
func TestGitSyncFoldersOutliveAnIDChange(t *testing.T) {
	e := newGitSyncEnv(t)
	e.save(t, skWS, "lint", "SKILL.md", "---\nname: lint\ndescription: Lints.\n---\nsteps")
	e.remember(t, "memory.md", "kept", 0)
	snapshot := func(userID int64) (gitsync.Snapshot, string) {
		t.Helper()
		snap, digest, err := e.c.gitSnapshot(e.ctx, model.WorkspaceGitSync{UserID: userID, WorkspaceID: skWS, Provider: "github", Repo: "o/r", Branch: "b"}, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return snap, digest
	}
	before, digest := snapshot(skUser)
	if len(before.Memory) != 1 || len(before.Skills) != 1 {
		t.Fatalf("pushed %+v", before)
	}
	for _, m := range []any{&model.Workspace{}, &model.Skill{}, &model.Memory{}, &model.WorkspaceSkill{}} {
		if err := e.db.Model(m).Where("user_id = ?", skUser).UpdateColumn("user_id", rootaccount.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	e.c.accountIDs = formerIDs{former: skUser, now: rootaccount.ID}
	if after, now := snapshot(rootaccount.ID); now != digest || !reflect.DeepEqual(after, before) {
		t.Errorf("pushed\n%+v\nafter the move, want\n%+v", after, before)
	}
}

// New servers' roots all have one id, and may push to one branch: each has
// folders of its own there, the same ones every time.
func TestGitSyncFoldersOfTwoServersRootsDiffer(t *testing.T) {
	folder := func(made time.Time) string {
		t.Helper()
		e := newGitSyncEnv(t)
		if err := e.db.AutoMigrate(&model.User{}); err != nil {
			t.Fatal(err)
		}
		if err := e.db.Create(&model.User{ID: rootaccount.ID, Email: rootaccount.Email, CreatedAt: made}).Error; err != nil {
			t.Fatal(err)
		}
		snap, _, err := e.c.gitSnapshot(e.ctx, model.WorkspaceGitSync{UserID: rootaccount.ID, WorkspaceID: skWS}, func(string) bool { return true })
		if err != nil || len(snap.Own) != 2 {
			t.Fatalf("%+v, %v", snap, err)
		}
		return snap.Own[0]
	}
	made := time.Date(2026, 12, 25, 1, 2, 3, 4000, time.UTC)
	a, again, b := folder(made), folder(made), folder(made.Add(time.Microsecond))
	if a != again || a == b || strings.HasSuffix(a, monoflake.ID(rootaccount.ID).String()) || len(a) != len(".agentrq/skills/00000000001") {
		t.Errorf("folders %q, %q and %q", a, again, b)
	}
}

// Without root's row there is no folder to push to: its own push fails, and
// one its memory is read in.
func TestGitSyncNeedsRootsRow(t *testing.T) {
	e := newGitSyncEnv(t)
	if err := e.db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	push := func(userID int64) error {
		_, _, err := e.c.gitSnapshot(e.ctx, model.WorkspaceGitSync{UserID: userID, WorkspaceID: skWS}, func(string) bool { return true })
		return err
	}
	if err := push(rootaccount.ID); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("root's own: %v", err)
	}
	e.c.memoryPeers = func(context.Context, int64, int64) ([]addon.MemoryPeer, error) {
		return []addon.MemoryPeer{{UserID: rootaccount.ID, WorkspaceID: skWS2}}, nil
	}
	if err := push(skUser); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a peer's: %v", err)
	}
}
