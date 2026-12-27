// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"testing"
	"testing/synctest"
)

type closing struct{ shut chan struct{} }

func (c closing) Closed(userID int64) bool {
	select {
	case <-c.shut:
		return userID == 2
	default:
		return false
	}
}

func (c closing) Watch(context.Context, int64) <-chan struct{} { return c.shut }

// A connection ends when its account is kept out or closed, whichever is first.
func TestOrClosed(t *testing.T) {
	for name, end := range map[string]func(out, shut chan struct{}){
		"kept out": func(out, _ chan struct{}) { close(out) },
		"closed":   func(_, shut chan struct{}) { close(shut) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out, shut := make(chan struct{}), make(chan struct{})
				ended := OrClosed(func(context.Context, int64) <-chan struct{} { return out }, closing{shut})(t.Context(), 2)
				synctest.Wait()
				select {
				case <-ended:
					t.Fatal("ended at once")
				default:
				}
				end(out, shut)
				<-ended
			})
		})
	}
	// One of the two watched alone is answered as it is.
	only := make(chan struct{})
	none := func(context.Context, int64) <-chan struct{} { return nil }
	some := func(context.Context, int64) <-chan struct{} { return only }
	if got := OrClosed(some, closing{})(context.Background(), 2); got != (<-chan struct{})(only) {
		t.Error("nothing to close it: not the kept out channel")
	}
	if got := OrClosed(none, closing{only})(context.Background(), 2); got != (<-chan struct{})(only) {
		t.Error("nothing keeps it out: not the closed channel")
	}
	// A connection over takes its watch with it.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		out, shut := make(chan struct{}), make(chan struct{})
		OrClosed(func(context.Context, int64) <-chan struct{} { return out }, closing{shut})(ctx, 2)
		cancel()
		synctest.Wait()
	})
}

func TestSentNothingToAClosedAccount(t *testing.T) {
	c := closing{make(chan struct{})}
	sent := SentNothing(func(_ context.Context, userID int64) bool { return userID == 3 }, c)
	if sent(context.Background(), 2) || !sent(context.Background(), 3) {
		t.Error("open: only who is kept out is sent nothing")
	}
	close(c.shut)
	if !sent(context.Background(), 2) {
		t.Error("closed, and sent to")
	}
}
