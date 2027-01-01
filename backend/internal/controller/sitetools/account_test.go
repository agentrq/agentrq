// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

const socketPerson = int64(4)

// accountStore fails a test that asks the store about anybody but the account,
// and counts what was asked.
type accountStore struct {
	*memStore
	t     *testing.T
	mu    sync.Mutex
	asked map[string]int
}

func (a *accountStore) saw(method string, userID int64) {
	if userID != testUser {
		a.t.Errorf("%s was asked about %d, want the account", method, userID)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked[method]++
}

func (a *accountStore) times(method string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked[method]
}

func (a *accountStore) Connect(ctx context.Context, userID int64, browserID string) (Browser, error) {
	a.saw("Connect", userID)
	return a.memStore.Connect(ctx, userID, browserID)
}

func (a *accountStore) Upsert(ctx context.Context, s Share, connectionID int64, made bool) (int64, bool, error) {
	a.saw("Upsert", s.UserID)
	return a.memStore.Upsert(ctx, s, connectionID, made)
}

func (a *accountStore) Delete(ctx context.Context, by Browser, origin string) (int64, bool, error) {
	a.saw("Delete", by.UserID)
	return a.memStore.Delete(ctx, by, origin)
}

func (a *accountStore) Forget(ctx context.Context, by Browser, origin string) error {
	a.saw("Forget", by.UserID)
	return a.memStore.Forget(ctx, by, origin)
}

func (a *accountStore) Revoke(ctx context.Context, by Browser, s Share) (bool, error) {
	a.saw("Revoke", by.UserID)
	return a.memStore.Revoke(ctx, by, s)
}

func (a *accountStore) ListForUser(ctx context.Context, userID int64) ([]Share, error) {
	a.saw("ListForUser", userID)
	return a.memStore.ListForUser(ctx, userID)
}

// A browser shares into the account its person works on; whether it may, and
// whether it stays connected, is asked about the person.
func TestASocketOnAnotherAccountSharesIntoIt(t *testing.T) {
	const origin = "https://site.example.com"
	store := &accountStore{memStore: newMemStore(), t: t, asked: map[string]int{}}
	mayShare, keptOut := make(chan int64, 8), make(chan int64, 1)
	r := newRig(t, store.memStore, func(h *Handler) {
		h.Store = store
		h.Auth = func(*http.Request) (int64, int64, error) { return socketPerson, testUser, nil }
		h.MayShare = func(_ context.Context, _ *http.Request, userID, _ int64) error {
			mayShare <- userID
			return nil
		}
		h.KeptOut = func(_ context.Context, userID, _ int64) <-chan struct{} {
			keptOut <- userID
			return nil
		}
	})
	ws, _ := r.dial(t)
	send(t, ws, announce(origin, wsID))
	next(t, ws)

	if got := <-mayShare; got != socketPerson {
		t.Errorf("may share was asked about %d, want the person", got)
	}
	if got := <-keptOut; got != socketPerson {
		t.Errorf("the sign-out watch is on %d, want the person", got)
	}
	if !r.hub.Online(testUser, "b1") || r.hub.Online(socketPerson, "b1") {
		t.Error("an agent finds the browser by the account")
	}

	send(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
	barrier(t, ws)
	shared, unshared := r.hooks()
	if len(shared) != 1 || shared[0].userID != testUser || len(unshared) != 1 || unshared[0].userID != testUser {
		t.Errorf("shared %+v and unshared %+v, want one each for the account", shared, unshared)
	}
	_ = ws.Close()
	eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
	for _, method := range []string{"Connect", "ListForUser", "Upsert", "Delete"} {
		if store.times(method) == 0 {
			t.Errorf("%s was not asked", method)
		}
	}
}

// What a socket does between frames asks the same way: the store and the
// counts by the account, the add-on by the person.
func TestASocketRechecksForThePersonInTheAccount(t *testing.T) {
	const origin = "https://site.example.com"
	store := &accountStore{memStore: newMemStore(), t: t, asked: map[string]int{}}
	var unshared []int64
	s := &socket{h: &Handler{
		Hub: NewHub("", nil), Store: store,
		MayShare: func(_ context.Context, _ *http.Request, userID, _ int64) error {
			if userID != socketPerson {
				t.Errorf("may share was asked about %d, want the person", userID)
			}
			return authz.ErrForbidden
		},
		OnUnshare: func(userID, _ int64, _ string) { unshared = append(unshared, userID) },
	}, conn: &wsConn{closed: true}, personID: socketPerson, accountID: testUser, browserID: "b1"}
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}

	if !s.made(t.Context(), testWorkspace, origin) {
		t.Error("the account's share is not seen")
	}
	s.forget(t.Context(), "https://other.example.com")
	s.revoke(t.Context())
	if len(unshared) != 1 || unshared[0] != testUser {
		t.Errorf("unshared for %v, want once for the account", unshared)
	}
	for _, method := range []string{"ListForUser", "Forget", "Revoke"} {
		if store.times(method) == 0 {
			t.Errorf("%s was not asked", method)
		}
	}
}
