// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestRecordACPV1(t *testing.T) {
	for _, tc := range []struct {
		kind entity.RecordACPV1Request
		want entity.Action
	}{
		{entity.RecordACPV1Request{}, entity.ActionACPV1Connect},
		{entity.RecordACPV1Request{Turn: true}, entity.ActionACPV1Turn},
		{entity.RecordACPV1Request{Logout: true}, entity.ActionACPV1Logout},
		{entity.RecordACPV1Request{Restore: true}, entity.ActionACPV1SessionRestore},
		{entity.RecordACPV1Request{RestoreFail: true}, entity.ActionACPV1SessionRestoreFail},
		{entity.RecordACPV1Request{TakeOver: true}, entity.ActionACPV1TurnTakeOver},
		{entity.RecordACPV1Request{Restart: true}, entity.ActionACPV1SessionRestart},
		{entity.RecordACPV1Request{Streamed: true}, entity.ActionACPV1TurnStreamed},
	} {
		env := newMachineTelemetryEnv(t)
		req := tc.kind
		req.UserID, req.WorkspaceID = 7, 70
		env.controller.RecordACPV1(context.Background(), req)
		e := env.only(t)
		if e.Action != tc.want || e.UserID != 7 || e.WorkspaceID != 70 || e.ResourceType != entity.ResourceWorkspace || e.ResourceID != 70 || e.Actor != entity.ActorAgent {
			t.Errorf("%+v: the event was %+v, want %v for user 7 in workspace 70, by the agent", tc.kind, e, tc.want)
		}
	}
}

// No user is no one to count for, as with RecordSiteShare.
func TestRecordACPV1WithoutUser(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.controller.RecordACPV1(context.Background(), entity.RecordACPV1Request{WorkspaceID: 70})
	if len(*env.events) != 0 {
		t.Fatalf("published %+v, want nothing for no user", *env.events)
	}
}
