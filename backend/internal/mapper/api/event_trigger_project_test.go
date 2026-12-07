// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// A trigger names a workspace or a project, never both, never neither.
func TestEventTriggerRequestsNameAWorkspaceOrAProject(t *testing.T) {
	create := "/events/" + b62(10) + "/triggers"
	checkRequest(t, "/events/:id/triggers", FromHTTPRequestToCreateEventTriggerRequestEntity, []requestCase[entity.CreateEventTriggerRequest]{
		{"a project", create, `{"projectId":"` + b62(70) + `","title":"Ship","body":"b"}`,
			&entity.CreateEventTriggerRequest{EventID: 10, ProjectID: 70, Title: "Ship", Body: "b", Assignee: "agent"}},
		{"both", create, `{"workspaceId":"` + b62(20) + `","projectId":"` + b62(70) + `","title":"Ship"}`, nil},
		{"a project id that overflows", create, `{"projectId":"zzzzzzzzzzzzzzzzzzzzzz","title":"Ship"}`, nil},
	})
	update := "/events/" + b62(10) + "/triggers/" + b62(30)
	checkRequest(t, "/events/:id/triggers/:triggerID", FromHTTPRequestToUpdateEventTriggerRequestEntity, []requestCase[entity.UpdateEventTriggerRequest]{
		{"a project", update, `{"projectId":"` + b62(70) + `","title":"Ship"}`,
			&entity.UpdateEventTriggerRequest{ID: 30, ProjectID: 70, Title: "Ship", Assignee: "agent"}},
		{"both", update, `{"workspaceId":"` + b62(20) + `","projectId":"` + b62(70) + `","title":"Ship"}`, nil},
		{"a workspace id that overflows", update, `{"workspaceId":"zzzzzzzzzzzzzzzzzzzzzz","title":"Ship"}`, nil},
	})
}

func TestEventTriggerIntoAProjectResponse(t *testing.T) {
	tr := entity.EventTrigger{ID: 30, CreatedAt: at, EventID: 10, ProjectID: 70, UserID: 9, Title: "Ship"}
	checkResponse(t, FromGetEventTriggerResponseEntityToHTTPResponse(&entity.GetEventTriggerResponse{EventTrigger: tr}),
		view.GetEventTriggerResponse{EventTrigger: view.EventTrigger{ID: b62(30), CreatedAt: at, EventID: b62(10), ProjectID: b62(70), Title: "Ship"}})
	if got := string(FromGetEventTriggerResponseEntityToHTTPResponse(&entity.GetEventTriggerResponse{EventTrigger: tr})); contains(got, "workspaceId") {
		t.Errorf("a trigger into a project names a workspace: %s", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
