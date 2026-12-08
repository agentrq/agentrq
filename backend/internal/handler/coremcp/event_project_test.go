// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A trigger into a team's project (the commercial edition's), through the supervisor: it names the
// project on create and on update, so an update never turns it back into a
// trigger into a workspace, and listTasks shows the issues it created.

const testProjectID int64 = 777

// fakeEventIssues answers an extension's EventIssues with its issues, or
// err.
type fakeEventIssues struct {
	issues          []map[string]string
	err             error
	userID, eventID int64
}

func (f *fakeEventIssues) list(_ context.Context, userID, eventID int64) (any, error) {
	f.userID, f.eventID = userID, eventID
	return f.issues, f.err
}

func TestCreateEventTrigger_NamesAProject(t *testing.T) {
	var got entity.CreateEventTriggerRequest
	ctrl := &mockEventCrud{createTrigger: func(_ context.Context, req entity.CreateEventTriggerRequest) (*entity.CreateEventTriggerResponse, error) {
		got = req
		return &entity.CreateEventTriggerResponse{EventTrigger: entity.EventTrigger{ID: 1, ProjectID: req.ProjectID}}, nil
	}}
	body := textOf(t, toolResult(eventServer(ctrl).handleCreateProjectEventTrigger(authedContext(), nil, CreateProjectEventTriggerParams{
		EventID: base62(testEventID), ProjectID: base62(testProjectID), Title: "Triage",
	})))
	if got.ProjectID != testProjectID || got.WorkspaceID != 0 {
		t.Fatalf("request = %+v", got)
	}
	if !strings.Contains(body, `"projectId":"`+base62(testProjectID)+`"`) || strings.Contains(body, "workspaceId") {
		t.Errorf("body = %s", body)
	}
}

func TestUpdateEventTrigger_KeepsItsProject(t *testing.T) {
	var got entity.UpdateEventTriggerRequest
	ctrl := &mockEventCrud{updateTrigger: func(_ context.Context, req entity.UpdateEventTriggerRequest) (*entity.UpdateEventTriggerResponse, error) {
		got = req
		return &entity.UpdateEventTriggerResponse{EventTrigger: entity.EventTrigger{ID: req.ID, ProjectID: req.ProjectID}}, nil
	}}
	textOf(t, toolResult(eventServer(ctrl).handleUpdateProjectEventTrigger(authedContext(), nil, UpdateProjectEventTriggerParams{
		TriggerID: base62(testTriggerID), ProjectID: base62(testProjectID), Title: "Triage again",
	})))
	if got.ProjectID != testProjectID || got.WorkspaceID != 0 || got.ID != testTriggerID {
		t.Fatalf("request = %+v", got)
	}
}

func TestListEventTasks_ListsTheIssuesToo(t *testing.T) {
	ctrl := &mockEventCrud{listTasksFromEvent: func(context.Context, entity.ListTasksFromEventRequest) (*entity.ListTasksFromEventResponse, error) {
		return &entity.ListTasksFromEventResponse{Tasks: []entity.Task{{ID: 500, Title: "Review the deploy"}}}, nil
	}}
	issues := &fakeEventIssues{issues: []map[string]string{{"title": "Card declined"}}}
	srv := eventServer(ctrl)
	srv.extension.EventIssues = issues.list

	body := textOf(t, toolResult(srv.handleListEventTasks(authedContext(), nil, ListEventTasksParams{EventID: base62(testEventID)})))
	if issues.userID != parseID(testUserID) || issues.userID == 0 || issues.eventID != testEventID {
		t.Fatalf("asked for user %d, event %d", issues.userID, issues.eventID)
	}
	if !strings.Contains(body, "Review the deploy") || !strings.Contains(body, "Card declined") {
		t.Errorf("body = %s", body)
	}

	issues.err = errors.New("db down")
	if result := toolResult(srv.handleListEventTasks(authedContext(), nil, ListEventTasksParams{EventID: base62(testEventID)})); !result.isError {
		t.Error("a failure reading the issues was not reported")
	}
}

// New builds the extension on the server it makes, before the server
// describes itself.
func TestNew_BuildsTheExtension(t *testing.T) {
	var host Host
	h, err := New(Params{Mux: http.NewServeMux(), Extension: func(h Host) Extension {
		host = h
		return Extension{Instructions: "- `extra`: more.\n"}
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv := h.(*handler).coremcpServer
	if host != Host(srv) || srv.extension.Instructions == "" || h.(*handler).extension.Instructions == "" {
		t.Errorf("host %v, extension %+v", host, srv.extension)
	}
}

// Without the project tool a trigger's payload has no projectId: one sent
// is refused by name, and the help offers only a workspace.
func TestTriggerActions_TakeAProjectOnlyBesideTheProjectTool(t *testing.T) {
	payload := map[string]any{"eventId": base62(testEventID), "projectId": base62(testProjectID), "title": "Triage"}
	without := eventServer(&mockEventCrud{})
	with := eventServer(&mockEventCrud{})
	with.extension = fakeProjects(nil)
	for _, name := range []string{"createTrigger", "updateTrigger"} {
		p := map[string]any{}
		for k, v := range payload {
			p[k] = v
		}
		if name == "updateTrigger" {
			delete(p, "eventId")
			p["triggerId"] = base62(testTriggerID)
		}
		var plain, projects mcpevent.ToolAction
		for _, a := range without.eventsActions() {
			if a.Name == name {
				plain = a
			}
		}
		for _, a := range with.eventsActions() {
			if a.Name == name {
				projects = a
			}
		}
		if err := plain.Accepts(p); err == nil || !strings.Contains(err.Error(), "projectId") {
			t.Errorf("%s without the project tool accepts projectId: %v", name, err)
		}
		if err := projects.Accepts(p); err != nil {
			t.Errorf("%s beside the project tool refuses projectId: %v", name, err)
		}
	}
	if got := without.eventsDescription(); strings.Contains(got, "project") {
		t.Errorf("the events tool without the project tool says %q", got)
	}
	if got := with.eventsDescription(); !strings.Contains(got, eventProjectsText) || strings.Contains(got, eventIssuesText) {
		t.Errorf("the events tool beside the project tool, listing no issues, says %q", got)
	}
	issues := func(context.Context, int64, int64) (any, error) { return nil, nil }
	with.extension.EventIssues = issues
	if got := with.eventsDescription(); !strings.Contains(got, eventProjectsText) || !strings.Contains(got, eventIssuesText) {
		t.Errorf("the events tool beside the project tool says %q", got)
	}
	// Projects turned off: no trigger names one, but an event still lists
	// the issues its triggers created before, and the tool says so.
	off := eventServer(&mockEventCrud{})
	off.extension.EventIssues = issues
	if got := off.eventsDescription(); strings.Contains(got, eventProjectsText) || !strings.Contains(got, "listTasks (eventId): the tasks it has spawned"+eventIssuesText+",") {
		t.Errorf("the events tool with projects off says %q", got)
	}
}
