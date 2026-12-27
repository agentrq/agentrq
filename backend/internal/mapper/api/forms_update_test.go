// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func TestUpdateWorkflowStepRequest(t *testing.T) {
	const route = "/workflows/:id/steps/:stepID"
	target := "/workflows/" + b62(5) + "/steps/" + b62(7)
	title, body, assignee, off := "Ship", "", "human", false
	workspace, emit, none := int64(20), int64(11), int64(0)
	only := func(change func(*entity.UpdateWorkflowStepRequest)) *entity.UpdateWorkflowStepRequest {
		rq := &entity.UpdateWorkflowStepRequest{ID: 7, WorkflowID: 5}
		change(rq)
		return rq
	}
	checkRequest(t, route, FromHTTPRequestToUpdateWorkflowStepRequestEntity, []requestCase[entity.UpdateWorkflowStepRequest]{
		{"nothing named", target, `{}`, only(func(*entity.UpdateWorkflowStepRequest) {})},
		{"every field", target, `{"title":"Ship","body":"","assignee":"human","allowAllCommands":false,"workspaceId":"` + b62(20) + `","emitEventId":"` + b62(11) + `"}`,
			only(func(r *entity.UpdateWorkflowStepRequest) {
				r.Title, r.Body, r.Assignee, r.AllowAllCommands, r.WorkspaceID, r.EmitEventID = &title, &body, &assignee, &off, &workspace, &emit
			})},
		{"no event to fire", target, `{"emitEventId":""}`, only(func(r *entity.UpdateWorkflowStepRequest) { r.EmitEventID = &none })},
		{"a workspace that is no id", target, `{"workspaceId":"0"}`, nil},
		{"an event that is no id", target, `{"emitEventId":"0"}`, nil},
		{"an empty title", target, `{"title":""}`, nil},
		{"an empty assignee", target, `{"assignee":""}`, nil},
		{"not JSON", target, `{`, nil},
		{"step 0", "/workflows/" + b62(5) + "/steps/0", `{}`, nil},
	})
}

func TestTriggerUpdateThatKeepsWhatItLeavesOut(t *testing.T) {
	const route = "/events/:id/triggers/:triggerID"
	target := "/events/" + b62(10) + "/triggers/" + b62(30)
	all := entity.KeptTriggerFields{Place: true, Title: true, Body: true, Assignee: true, CronSchedule: true, EmitEventID: true, AllowAllCommands: true}
	titled := all
	titled.Title = false
	checkRequest(t, route, FromHTTPRequestToUpdateEventTriggerRequestEntity, []requestCase[entity.UpdateEventTriggerRequest]{
		{"a title alone", target, `{"keepOmitted":true,"title":"Ship"}`, &entity.UpdateEventTriggerRequest{ID: 30, Title: "Ship", Keep: titled}},
		{"nothing named", target, `{"keepOmitted":true}`, &entity.UpdateEventTriggerRequest{ID: 30, Keep: all}},
		{"an empty title", target, `{"keepOmitted":true,"title":""}`, nil},
		{"a workspace that is no id", target, `{"keepOmitted":true,"workspaceId":"0"}`, nil},
		{"a target that is no id", target, `{"keepOmitted":true,"targetKind":"box","targetId":"0"}`, nil},
		{"an event that is no id", target, `{"keepOmitted":true,"emitEventId":"0"}`, nil},
	})
}

func TestWorkflowStepAndTextResponses(t *testing.T) {
	step := entity.WorkflowStep{ID: 7, WorkflowID: 5, EventID: 10, WorkspaceID: 20, Title: "Ship"}
	raw := FromUpdateWorkflowStepResponseEntityToHTTPResponse(&entity.UpdateWorkflowStepResponse{WorkflowStep: step})
	if got := decodeResponse[view.UpdateWorkflowStepResponse](t, raw); got.WorkflowStep.ID != b62(7) || got.WorkflowStep.Title != "Ship" {
		t.Errorf("updated step = %s", raw)
	}
	// Only the person's server says a step is changed in place.
	list := &entity.ListWorkflowStepsResponse{WorkflowSteps: []entity.WorkflowStep{step}}
	if got := decodeResponse[view.ListWorkflowStepsResponse](t, FromListWorkflowStepsResponseEntityToHTTPResponse(list)); !got.UpdatesKeepOmitted {
		t.Error("the page's list does not say updates keep what they leave out")
	}
	if got := decodeResponse[view.ListWorkflowStepsResponse](t, FromListWorkflowStepsResponseEntityToMCPResponse(list)); got.UpdatesKeepOmitted || len(got.WorkflowSteps) != 1 {
		t.Errorf("an agent's list = %+v", got)
	}
	if got := string(FromWorkflowChangedToHTTPResponse("changed", "workflow: a", "v2")); got != `{"error":{"message":"changed"},"text":"workflow: a","version":"v2"}` {
		t.Errorf("a refused text = %s", got)
	}
}
