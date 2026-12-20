// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// captureEventAudit sends zlog to a buffer and reads back its audit lines.
func captureEventAudit(t *testing.T) func() []map[string]any {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	return func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}
}

// Every write to an event, a trigger, a workflow or a step is audited once
// it is made, naming what it wrote and the account; a refused one is not.
func TestEventAndWorkflowWritesAreAudited(t *testing.T) {
	owner := monoflake.ID(testUserID).String()
	for _, tc := range []struct {
		name   string
		run    func(*testing.T)
		action audit.Action
		ids    []string
	}{
		{"event create", TestCreateEvent_Success, audit.AccountEventCreate, []string{"event_id"}},
		{"event update", TestUpdateEvent, audit.AccountEventUpdate, []string{"event_id"}},
		{"event delete", TestDeleteEvent_Success, audit.AccountEventDelete, []string{"event_id"}},
		{"trigger create", TestCreateEventTrigger_Success, audit.WorkspaceEventTriggerCreate, []string{"event_trigger_id", "event_id"}},
		{"trigger update", TestUpdateEventTrigger_Success, audit.WorkspaceEventTriggerUpdate, []string{"event_trigger_id"}},
		{"trigger delete", TestDeleteEventTrigger_Success, audit.WorkspaceEventTriggerDelete, []string{"event_trigger_id"}},
		{"workflow create", TestCreateWorkflow_Success, audit.AccountWorkflowCreate, []string{"workflow_id"}},
		{"workflow update", TestUpdateWorkflow_AllFields, audit.AccountWorkflowUpdate, []string{"workflow_id"}},
		{"workflow delete", deleteWorkflowSucceeds, audit.AccountWorkflowDelete, []string{"workflow_id"}},
		{"step create", TestCreateWorkflowStep_Success, audit.AccountWorkflowStepCreate, []string{"workflow_step_id", "workflow_id"}},
		{"step delete", TestDeleteWorkflowStep, audit.AccountWorkflowStepDelete, []string{"workflow_step_id"}},
		{"workflow replace", TestReplaceWorkflowFromText_ReplacesStepsAndRenames, audit.AccountWorkflowReplace, []string{"workflow_id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := captureEventAudit(t)
			tc.run(t)
			var got []map[string]any
			for _, l := range lines() {
				if l["action"] == string(tc.action) {
					got = append(got, l)
				}
			}
			if len(got) != 1 {
				t.Fatalf("%d %s lines", len(got), tc.action)
			}
			l := got[0]
			// No client in the test's ctx: the server's own work, for the owner.
			if l["outcome"] != "success" || l["actor"] != "system" || l["request_source"] != "internal" || l["user_id"] != owner {
				t.Errorf("line %v", l)
			}
			for _, k := range tc.ids {
				if s, _ := l[k].(string); len(s) != 11 {
					t.Errorf("%s = %v, want a base62 id", k, l[k])
				}
			}
		})
	}

	// A refused write writes nothing.
	for name, run := range map[string]func(*testing.T){
		"event delete":    TestDeleteEvent_NotFound,
		"trigger delete":  TestDeleteEventTrigger_NotFound,
		"workflow":        TestUpdateWorkflow_NotFound,
		"workflow delete": TestDeleteWorkflow,
		"step delete":     deleteWorkflowStepFails,
	} {
		t.Run("refused "+name, func(t *testing.T) {
			lines := captureEventAudit(t)
			run(t)
			if got := lines(); len(got) != 0 {
				t.Errorf("a refused write was audited: %v", got)
			}
		})
	}
}

// A write a client makes is the client's: its actor and source, and its
// user_id named once.
func TestAnEventWriteIsTheClients(t *testing.T) {
	lines := captureEventAudit(t)
	e := newTestController(t)
	e.repo.EXPECT().DeleteEvent(gomock.Any(), int64(100), testUserID).Return(nil)
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceCoreMCP, UserID: "0client", IP: "192.0.2.1"})
	if err := e.controller.DeleteEvent(ctx, entity.DeleteEventRequest{ID: 100, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
	got := lines()
	if len(got) != 1 || got[0]["actor"] != "agent" || got[0]["request_source"] != "coremcp" || got[0]["user_id"] != "0client" || got[0]["ip"] != "192.0.2.1" {
		t.Fatalf("lines %v", got)
	}
}

func deleteWorkflowSucceeds(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteWorkflow(gomock.Any(), int64(5), testUserID).Return(nil)
	if err := e.controller.DeleteWorkflow(context.Background(), entity.DeleteWorkflowRequest{ID: 5, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
}

func deleteWorkflowStepFails(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteWorkflowStep(gomock.Any(), int64(3), testUserID).Return(errWorkflowRepo)
	if err := e.controller.DeleteWorkflowStep(context.Background(), entity.DeleteWorkflowStepRequest{ID: 3, UserID: testUserIDStr}); err != errWorkflowRepo {
		t.Errorf("err = %v", err)
	}
}
