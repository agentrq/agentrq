// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// The token the server sends is kept, and the daemon connects again with it.
// One it cannot keep leaves it on the old one.
func TestRenewToken(t *testing.T) {
	b := newBackend(t)
	var mu sync.Mutex
	var kept []string
	var fail error
	h := start(t, b, func(l *Link) {
		l.After = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
		l.KeepToken = func(token string) error {
			mu.Lock()
			defer mu.Unlock()
			kept = append(kept, token)
			return fail
		}
	})
	if !slices.Contains(h.link.capabilities(), wire.CapabilityRenewToken) {
		t.Fatal("a daemon that keeps tokens does not say so")
	}
	send := func(body string) {
		t.Helper()
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpRenewToken, Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		b.send(t, f)
	}
	asked := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(kept)
	}
	authorization := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.headers.Get("Authorization")
	}

	mu.Lock()
	fail = errors.New("the disk is full")
	mu.Unlock()
	send(`{"token":""}`)
	send(`{"token":"lost"}`)
	waitFor(t, func() bool { return asked() == 1 }, "never asked to keep it")

	said := func() int { return len(b.controls(t, wire.OpTokenNotKept)) }
	waitFor(t, func() bool { return said() == 1 }, "the failure was not said")
	// Where it may be stored after all, the server is not told to give it up.
	mu.Lock()
	fail = fmt.Errorf("%w: who knows", ErrKeptUnknown)
	mu.Unlock()
	send(`{"token":"maybe"}`)
	waitFor(t, func() bool { return asked() == 2 }, "never asked again")

	mu.Lock()
	fail = nil
	mu.Unlock()
	send(`{"token":"fresh"}`)
	waitFor(t, func() bool { return authorization() == "Bearer fresh" }, "never connected with the new token")
	if said() != 1 {
		t.Errorf("said %d times", said())
	}
	if b.connections() != 2 || !slices.Equal(kept, []string{"lost", "maybe", "fresh"}) {
		t.Errorf("connected %d times, kept %v", b.connections(), kept)
	}
}

// A daemon with nowhere to keep one is not sent one, and takes none.
func TestRenewTokenWithNowhereToKeepIt(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	if slices.Contains(h.link.capabilities(), wire.CapabilityRenewToken) {
		t.Error("it says it keeps tokens")
	}
	h.link.renewToken(nil, wire.Control{Op: wire.OpRenewToken, Body: []byte(`{"token":"fresh"}`)})
	if h.link.Identity.Token != "tkn" {
		t.Errorf("it took %q", h.link.Identity.Token)
	}
}
