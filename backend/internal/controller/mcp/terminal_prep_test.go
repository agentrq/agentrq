// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"reflect"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/golang/mock/gomock"
)

// Claude Code in a terminal is one session for every task, so a task's model
// and level reach it only typed in before the task is handed over: once per
// task, only for a task naming Claude Code, and only when it names one.
func TestATaskNamingClaudeCodeIsHandedOverOnItsModelAndEffort(t *testing.T) {
	ctx := context.Background()
	var got []TerminalPrep
	ps := serverWithClear(func(_ context.Context, p TerminalPrep) error {
		got = append(got, p)
		return nil
	})
	close(ps.done) // no settle wait
	store := &fakeSessions{choiceFor: "claude-code", chose: map[int64]agentlink.Choice{
		2: {Model: "opus", Effort: "high"},
		3: {},
		4: {Model: "gpt-5"},
	}}
	namingTasks(ps, store, map[int64]string{2: "claude-code", 3: "claude-code", 4: "codex"})

	ps.PrepareTerminalForTask(ctx, 2, false)
	ps.PrepareTerminalForTask(ctx, 2, false) // offered again: typed once
	ps.PrepareTerminalForTask(ctx, 3, false) // names Claude Code, on its defaults
	ps.PrepareTerminalForTask(ctx, 4, false) // another agent's task
	ps.PrepareTerminalForTask(ctx, 5, true)  // names none, asks for a clean context

	want := []TerminalPrep{{Model: "opus", Effort: "high"}, {Clear: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("typed %+v, want %+v", got, want)
	}
}

// Only a /clear is counted as one: a switch alone is not a cleared context.
func TestASwitchAloneIsNotCountedAsAClear(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPS := mock_pubsub.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Times(0)
	ps := serverWithClear(func(context.Context, TerminalPrep) error { return nil })
	ps.pubsub = mockPS
	close(ps.done)
	store := &fakeSessions{choiceFor: "claude-code", chose: map[int64]agentlink.Choice{2: {Effort: "max"}}}
	namingTasks(ps, store, map[int64]string{2: "claude-code"})

	ps.PrepareTerminalForTask(context.Background(), 2, false)

	if !ps.wasPrepared(2) {
		t.Error("the switch went out but is not remembered: the next offer would type it again")
	}
}
