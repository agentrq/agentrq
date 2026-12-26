// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
)

// Every button the server posts answers the very request it was posted for,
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
				f.expectPermissionLookups(t, []model.Message{
					{ID: 3, Metadata: metaJSON(map[string]any{"type": "permission_request", "requestId": "acp1"})},
					{ID: 4, Metadata: metaJSON(map[string]any{"type": "permission_request", "requestId": requestID})},
				}, nil)
				f.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(9), int64(4), gomock.Any()).Return(model.Message{}, nil)
				mcp := &mockMCP{}
				c := f.controller()
				c.mcp = mcp

				action := permissionAction(42, behavior)
				action.ActionID = postedButton(t, requestID, behavior)
				if err := c.HandleMCPPermission(context.Background(), action); err != nil {
					t.Fatalf("HandleMCPPermission: %v", err)
				}
				if got := mcp.capturedVerdict; got == nil || got.requestID != requestID || got.behavior != behavior || got.taskID != 9 {
					t.Errorf("verdict = %+v, want %s on %s", got, behavior, requestID)
				}
				if want := "C1/5.5 " + label + " by <@U_REVIEWER>"; len(f.slack.updates) != 1 || f.slack.updates[0] != want {
					t.Errorf("updates = %v, want %q", f.slack.updates, want)
				}
			})
		}
	}
}

// postedButton is the action id of the button the server posts for an answer.
func postedButton(t *testing.T, requestID, behavior string) string {
	t.Helper()
	b, err := json.Marshal(slacksvc.BuildPermissionRequestBlocks(monoflake.ID(42).String(), monoflake.ID(9).String(), requestID, "bash"))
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
			if e.Value == behavior {
				return e.ActionID
			}
		}
	}
	t.Fatalf("no %s button in %s", behavior, b)
	return ""
}

func TestHandleMCPPermissionRefusesAShortActionID(t *testing.T) {
	for _, id := range []string{"", "task_permission", "task_permission:W:T:allow"} {
		err := (&controller{}).HandleMCPPermission(context.Background(), SlackBlockAction{ActionID: id})
		if err == nil || !strings.Contains(err.Error(), "invalid task_permission action_id") {
			t.Errorf("%q: err = %v", id, err)
		}
	}
}
