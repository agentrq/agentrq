// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import (
	"context"
	"net/http"
	"testing"
)

// A browser shares into the account its person works on; whether it may, and
// whether it stays connected, is asked about the person.
func TestASocketOnAnotherAccountSharesIntoIt(t *testing.T) {
	const person = int64(4)
	mayShare, keptOut := make(chan int64, 8), make(chan int64, 1)
	r := newRig(t, newMemStore(), func(h *Handler) {
		h.Auth = func(*http.Request) (int64, int64, error) { return person, testUser, nil }
		h.MayShare = func(_ context.Context, _ *http.Request, userID, _ int64) error {
			mayShare <- userID
			return nil
		}
		h.KeptOut = func(_ context.Context, userID int64) <-chan struct{} {
			keptOut <- userID
			return nil
		}
	})
	ws, _ := r.dial(t)
	send(t, ws, announce("https://site.example.com", wsID))
	next(t, ws)

	if got := <-mayShare; got != person {
		t.Errorf("may share was asked about %d, want the person", got)
	}
	if got := <-keptOut; got != person {
		t.Errorf("the sign-out watch is on %d, want the person", got)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.shared) != 1 || r.shared[0].userID != testUser {
		t.Errorf("shared %+v, want into the account", r.shared)
	}
	if !r.hub.Online(testUser, "b1") || r.hub.Online(person, "b1") {
		t.Error("an agent finds the browser by the account")
	}
}
