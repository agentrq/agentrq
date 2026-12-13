// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gorm.io/gorm"
)

// What a change queues runs once it commits, in order, never when it rolls
// back; outside a change, or once it is done, at once; and a change inside
// another hands what it queued to the outer one, or drops it when it rolls
// back to its savepoint.
func TestAfterCommit(t *testing.T) {
	var ran []string
	queue := func(ctx context.Context, name string) {
		AfterCommit(&gorm.DB{Statement: &gorm.Statement{Context: ctx}}, func(context.Context) { ran = append(ran, name) })
	}

	ctx, done := WithAfterCommit(context.Background())
	queue(ctx, "a")
	inner, innerDone := WithAfterCommit(ctx)
	queue(inner, "b")
	innerDone(nil)
	// Its change done, the inner context's work waits for the outer one.
	queue(inner, "c")
	failed, failedDone := WithAfterCommit(ctx)
	queue(failed, "never")
	deeper, deeperDone := WithAfterCommit(failed)
	queue(deeper, "never either")
	deeperDone(nil)
	failedDone(errors.New("rolled back to its savepoint"))
	if len(ran) != 0 {
		t.Fatalf("ran %v before the outer change committed", ran)
	}
	done(nil)
	if !reflect.DeepEqual(ran, []string{"a", "b", "c"}) {
		t.Fatalf("ran %v", ran)
	}
	// Done: what comes later runs at once, and a new change inside collects again.
	queue(ctx, "d")
	again, againDone := WithAfterCommit(ctx)
	queue(again, "e")
	if !reflect.DeepEqual(ran, []string{"a", "b", "c", "d"}) {
		t.Fatalf("ran %v", ran)
	}
	againDone(nil)
	if !reflect.DeepEqual(ran, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("ran %v", ran)
	}

	rolled, rollback := WithAfterCommit(context.Background())
	queue(rolled, "never")
	rollback(errors.New("rolled back"))
	AfterCommit(nil, func(context.Context) { ran = append(ran, "outside") })
	if !reflect.DeepEqual(ran, []string{"a", "b", "c", "d", "e", "outside"}) {
		t.Fatalf("ran %v", ran)
	}
}

// An action decodes into its payload type, and runs with it.
func TestNewToolAction(t *testing.T) {
	type payload struct{ Name string }
	a := NewToolAction("get", "Gets it.", func(_ context.Context, call ToolCall, p payload) (string, error) {
		return p.Name + " for " + string(rune('0'+call.UserID)), nil
	})
	if a.Name != "get" || a.Summary != "Gets it." || a.Payload() != reflect.TypeFor[payload]() {
		t.Fatalf("the action is %+v", a)
	}
	if out, err := a.Run(context.Background(), ToolCall{UserID: 7}, payload{Name: "ENG-1"}); err != nil || out != "ENG-1 for 7" {
		t.Errorf("ran %q, %v", out, err)
	}
}

// A change is an agent's when it came over MCP or names one.
func TestCallerFromAgent(t *testing.T) {
	for c, want := range map[Caller]bool{{Origin: "mcp"}: true, {Origin: "api", AgentID: 3}: true, {Origin: "api"}: false} {
		if c.FromAgent() != want {
			t.Errorf("%+v from an agent: %v", c, !want)
		}
	}
}
