// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	slackapi "github.com/slack-go/slack"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
)

// Every button posted before buttons named their card answers its request,
// whatever the agent's request id looks like.
func TestHandleMCPPermissionAnswersTheRequestOfItsButton(t *testing.T) {
	for _, requestID := range []string{
		"R1",
		"acp1:0oFgwmnbqvy:5b0c7a52-6d5e-4a7e-9a51-0c1f7f0e2b11:toolu_01A",
		"acp1:0oFgwmnbqvy:session:with:colons:call:allow",
		"acp1:0oFgwmnbqvy:s:",
	} {
		for behavior, label := range map[string]string{"allow": "✅ Allowed", "deny": "❌ Denied"} {
			t.Run(requestID+" "+behavior, func(t *testing.T) {
				f := newFlowFixture(t)
				f.expectPermissionLookups(t)
				mcp := &mockMCP{}
				c := f.controller()
				c.mcp = mcp

				action := permissionAction(42, behavior)
				action.ActionID, action.Value = "task_permission:"+monoflake.ID(42).String()+":"+monoflake.ID(9).String()+":"+requestID+":"+behavior, behavior
				if err := c.HandleMCPPermission(context.Background(), action); err != nil {
					t.Fatalf("HandleMCPPermission: %v", err)
				}
				if got := mcp.capturedVerdict; got == nil || got.RequestID != requestID || got.Behavior != behavior || got.TaskID != 9 {
					t.Errorf("verdict = %+v, want %s on %s", got, behavior, requestID)
				}
				if want := "C1/5.5 " + label + " by <@U_REVIEWER>"; len(f.slack.updates) != 1 || f.slack.updates[0] != want {
					t.Errorf("updates = %v, want %q", f.slack.updates, want)
				}
			})
		}
	}
}

// A button names the card it was posted for. Slack takes 255 characters of it.
func TestHandleMCPPermissionAnswersTheCardOfItsButton(t *testing.T) {
	for _, behavior := range []string{"allow", "deny"} {
		f := newFlowFixture(t)
		f.expectPermissionLookups(t)
		mcp := &mockMCP{}
		c := f.controller()
		c.mcp = mcp
		action := permissionAction(42, behavior)
		action.ActionID, action.Value = postedButton(t, math.MaxInt64, behavior)
		if len(action.ActionID) > 255 {
			t.Errorf("%q is too long for Slack", action.ActionID)
		}
		if err := c.HandleMCPPermission(context.Background(), action); err != nil {
			t.Fatalf("HandleMCPPermission: %v", err)
		}
		want := entity.PermissionVerdict{TaskID: 9, CardID: math.MaxInt64, Behavior: behavior, SlackUserID: "U_REVIEWER", SlackUserName: "ada"}
		if got := mcp.capturedVerdict; got == nil || got.PermissionVerdict != want {
			t.Errorf("verdict = %+v, want %+v", got, want)
		}
	}
}

// postedButton is the action id and value of the button the server posts under a
// card for an answer.
func postedButton(t *testing.T, card int64, behavior string) (id, value string) {
	t.Helper()
	b, err := json.Marshal(slacksvc.BuildPermissionRequestBlocks(monoflake.ID(42).String(), monoflake.ID(9).String(), monoflake.ID(card).String(), "bash"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []struct {
		Elements []struct {
			ActionID string `json:"action_id"`
			Value    string `json:"value"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(b, &blocks); err != nil {
		t.Fatal(err)
	}
	for _, block := range blocks {
		for _, e := range block.Elements {
			if strings.HasSuffix(e.ActionID, ":"+behavior) {
				return e.ActionID, e.Value
			}
		}
	}
	t.Fatalf("no %s button in %s", behavior, b)
	return "", ""
}

func TestHandleMCPPermissionRefusesAShortActionID(t *testing.T) {
	for _, id := range []string{"", "task_permission", "task_permission:W:T:allow"} {
		err := (&controller{}).HandleMCPPermission(context.Background(), SlackBlockAction{ActionID: id})
		if err == nil || !strings.Contains(err.Error(), "invalid task_permission action_id") {
			t.Errorf("%q: err = %v", id, err)
		}
	}
}

// slowSlack posts a task's first message once told to.
type slowSlack struct {
	*fakeSlack
	post chan struct{}
}

func (s *slowSlack) PostMessage(ctx context.Context, token, channelID string, blocks []slackapi.Block) (string, error) {
	<-s.post
	return s.fakeSlack.PostMessage(ctx, token, channelID, blocks)
}

// An agent may ask before its task's thread is posted: the request waits for the
// thread, or its buttons would be posted nowhere.
func TestARequestAskedAsItsTaskIsPostedGetsItsButtons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		f := newFlowFixture(t)
		slack := &slowSlack{f.slack, make(chan struct{})}
		f.params.SlackSvc = slack
		c := f.controller()
		var thread *model.SlackTaskThread
		f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9, WorkspaceID: 42}, nil).Times(2)
		f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(model.Message{ID: 5, TaskID: 9, Sender: "agent",
			Metadata: metaJSON(map[string]any{"type": "permission_request", "status": "pending", "requestId": "R1"})}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil).AnyTimes()
		f.repo.EXPECT().UpsertSlackTaskThread(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, saved model.SlackTaskThread) error {
			thread = &saved
			return nil
		})
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).DoAndReturn(func(context.Context, int64) (model.SlackTaskThread, error) {
			if thread == nil {
				return model.SlackTaskThread{}, errNotFound
			}
			return *thread, nil
		})
		f.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(9), int64(5), gomock.Any()).Return(model.Message{}, nil).AnyTimes()

		c.processEvent(ctx, entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 9})
		synctest.Wait()
		c.processEvent(ctx, entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: 5})
		synctest.Wait()
		close(slack.post)
		synctest.Wait()
		if got := strings.Join(f.slack.replies, "\n"); !strings.Contains(got, ":"+monoflake.ID(5).String()+":allow") {
			t.Errorf("replies = %q, want the buttons among them", got)
		}
		if _, waits := c.threads.Load(int64(9)); waits {
			t.Error("the posted task is still waited for")
		}
	})
}

// An allow that a Stop took back is nobody's denial.
func TestSettledLabelOfAStoppedAllow(t *testing.T) {
	card := map[string]any{"status": "deny", "taskClosed": "stopped", "decided_in_slack": true, "slack_user_id": "U1"}
	if got := settledLabel(card); got != "❌ Denied: the task was stopped." {
		t.Errorf("says %q", got)
	}
}

// An allow that the agent is yet to have leaves the buttons alone: it may be
// taken back. A no does not.
func TestOnMessageUpdatedOfAHeldAnswer(t *testing.T) {
	for status, updates := range map[string]int{"allow": 0, "allow_always": 0, "deny": 1} {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil).AnyTimes()
		msg := entity.Message{ID: 1, Metadata: map[string]any{"type": "permission_request", "status": status, "heldForAgent": true, "slack_channel_id": "C1", "slack_message_ts": "2.2"}}
		if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatal(err)
		}
		if len(f.slack.updates) != updates {
			t.Errorf("%s: updated %q", status, f.slack.updates)
		}
	}
}

// An answer that could not be saved leaves the message as it is when its card
// cannot be read either.
func TestRefusedBlocksOfAnUnsavedAnswer(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(nil, errors.New("no database"))
	if blocks := f.controller().refusedBlocks(context.Background(), entity.PermissionVerdict{TaskID: 9, CardID: 5}, "2.2", "w", "t", entity.ErrAnswerNotSaved); blocks != nil {
		t.Errorf("says %v", blocks)
	}
}
