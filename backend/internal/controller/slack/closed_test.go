// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// closedFixture is a flow fixture whose workspace 42 is of a closed account,
// 100. Its CRUD and MCP fakes answer nothing, so a call of them fails.
func closedFixture(t *testing.T) *flowFixture {
	f := newFlowFixture(t)
	f.params.Closed = func(userID int64) *entity.AccountClosed {
		if userID != 100 {
			return nil
		}
		return &entity.AccountClosed{Message: "closed here"}
	}
	return f
}

// Nothing is taken from a closed account's channel: the person is told, and a
// card keeps its buttons for when the account is open.
func TestAClosedAccountTakesNothingFromSlack(t *testing.T) {
	ctx := context.Background()

	f := closedFixture(t)
	f.expectSlashWorkspace()
	msg, ephemeral, err := f.controller().HandleSlashCommand(ctx, SlackCommand{ChannelID: "C1", TeamID: "T1", Text: "do it"})
	if err != nil || !ephemeral || msg != "⚠️ closed here" {
		t.Errorf("a command: %q, %v, %v", msg, ephemeral, err)
	}

	f = closedFixture(t)
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(ctx, mention("carry on", "1.1")); err != nil {
		t.Errorf("a mention: %v", err)
	}
	if want := []string{"C1/1.1 ⚠️ closed here"}; !slices.Equal(f.slack.replies, want) {
		t.Errorf("a mention was answered %v", f.slack.replies)
	}

	ids := monoflake.ID(42).String() + ":" + monoflake.ID(9).String()
	for _, press := range []struct {
		name string
		id   string
		do   func(*controller, SlackBlockAction) error
	}{
		{"an approval", "task_respond:" + ids + ":allow", func(c *controller, a SlackBlockAction) error { return c.HandleTaskApproval(ctx, a) }},
		{"a permission", "task_permission:" + ids + ":req-1:allow", func(c *controller, a SlackBlockAction) error { return c.HandleMCPPermission(ctx, a) }},
	} {
		f = closedFixture(t)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		if err := press.do(f.controller(), SlackBlockAction{ActionID: press.id, ResponseURL: "https://hooks.example/r", ThreadTS: "1.1"}); err != nil {
			t.Errorf("%s: %v", press.name, err)
		}
		if want := []string{"https://hooks.example/r 1.1 ⚠️ closed here"}; !slices.Equal(f.slack.responds, want) {
			t.Errorf("%s was answered %v", press.name, f.slack.responds)
		}
	}
}

func TestAClosedAccountsChannelIsSentNothing(t *testing.T) {
	ctx := context.Background()
	// No read is expected of it either.
	f := closedFixture(t)
	c := f.controller()
	task := entity.Task{ID: 9, WorkspaceID: 42, UserID: 100}
	msg := entity.Message{ID: 1, TaskID: 9, Text: "done"}
	for _, err := range []error{c.OnTaskCreated(ctx, task), c.OnMessageCreated(ctx, msg, task), c.OnMessageUpdated(ctx, msg, task)} {
		if err != nil {
			t.Error(err)
		}
	}
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	c.onAgentAsking(ctx, 42)
}
