// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// The account the server names is kept, and the daemon connects again naming it,
// with the token it has. One it cannot keep, or read, changes nothing.
func TestAccountMoved(t *testing.T) {
	b := newBackend(t)
	var mu sync.Mutex
	var kept []string
	h := start(t, b, func(l *Link) {
		l.After = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
		l.KeepAccount = func(userID string) error {
			mu.Lock()
			defer mu.Unlock()
			kept = append(kept, userID)
			if userID == "lost" {
				return errors.New("the disk is full")
			}
			return nil
		}
	})
	if !slices.Contains(h.link.capabilities(), wire.CapabilityAccountMoved) {
		t.Fatal("a daemon that keeps its account does not say so")
	}
	header := func(name string) string {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.headers.Get(name)
	}
	token := header("Authorization")
	for _, body := range []string{`{}`, `{"userId":"no\\nheader"}`, `{"userId":"` + header("X-AgentRQ-User-Id") + `"}`, `{"userId":"lost"}`, `{"userId":"b2"}`} {
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpAccountMoved, Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		b.send(t, f)
	}
	waitFor(t, func() bool { return header("X-AgentRQ-User-Id") == "b2" }, "never connected naming the new account")
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(kept, []string{"lost", "b2"}) || b.connections() != 2 || header("Authorization") != token {
		t.Errorf("kept %v, connected %d times, the same token: %v", kept, b.connections(), header("Authorization") == token)
	}
}
