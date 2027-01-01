// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"
)

// panicsDetaching is a workspace that panics letting go of a link, as a
// refused id makes it while the node lease is lapsed.
type panicsDetaching struct{ *recorder }

func (panicsDetaching) DetachAgentLink(context.Context, string) { panic("refused") }

func TestAPanicDetachingStillStopsTheEngine(t *testing.T) {
	stopped := false
	e := &engineV1{c: newConnection("c", 1, "u", bridgeMeta{}), ctx: context.Background(), stop: func() { stopped = true },
		sessions: newSessionSet(), ws: panicsDetaching{&recorder{}}, attached: true}
	e.endOnce.Do(func() {}) // no peer to close
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		e.teardown()
	}()
	if !stopped {
		t.Error("the engine goes on")
	}
}
