// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package attribution

import (
	"context"
	"testing"
)

func TestPersonAndAnswer(t *testing.T) {
	//lint:ignore SA1012 a nil context names nobody
	var none context.Context
	if Person(none) != 0 || Person(context.Background()) != 0 {
		t.Error("a context with no person names one")
	}
	if _, is := Answer(none); is {
		t.Error("a nil context is an answer")
	}
	if _, is := Answer(context.Background()); is {
		t.Error("a plain context is an answer")
	}
	ctx := WithPerson(context.Background(), 7)
	if Person(ctx) != 7 {
		t.Errorf("Person = %d, want 7", Person(ctx))
	}
	if _, is := Answer(ctx); is {
		t.Error("a person's request is an answer")
	}
	// What a workspace's agent does under a person's request is the agent's.
	if got := Person(WithWorkspace(ctx, 3)); got != 0 {
		t.Errorf("an agent's write names person %d", got)
	}
	// A kept answer is written on the agent's connection, and still says who.
	if by, is := Answer(WithWorkspace(WithAnswer(context.Background(), 7), 3)); !is || by != 7 {
		t.Errorf("Answer = %d, %v; want 7", by, is)
	}
	// An answer no person gave is one still, and names nobody.
	auto := WithAnswer(ctx, 0)
	if by, is := Answer(auto); !is || by != 0 || Person(auto) != 0 {
		t.Errorf("an automatic answer is %d, %v by %d", by, is, Person(auto))
	}
}
