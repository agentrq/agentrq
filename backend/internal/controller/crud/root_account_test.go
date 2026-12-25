// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	if got := c.enrolledAccount(1); got != 1 {
		t.Errorf("with no record: %d", got)
	}
	c.accountIDs = formerIDs{former: former, now: 1}
	for id, want := range map[int64]int64{1: former, 7: 7} {
		if got := c.enrolledAccount(id); got != want {
			t.Errorf("account %d is told %d, want %d", id, got, want)
		}
	}
}
