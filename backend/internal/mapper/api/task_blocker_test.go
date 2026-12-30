// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func TestTheIDsOfBlockersInRequests(t *testing.T) {
	var update *entity.UpdateBlockerTaskIDsRequest
	var create *entity.CreateTaskRequest
	app := fiber.New()
	app.Patch("/w/:id/t/:taskID", func(c fiber.Ctx) error {
		update = FromHTTPRequestToUpdateBlockerTaskIDsRequestEntity(c)
		return nil
	})
	app.Post("/w/:id", func(c fiber.Ctx) error { create = FromHTTPRequestToCreateTaskRequestEntity(c); return nil })
	send := func(method, path, body string) {
		t.Helper()
		update, create = nil, nil
		if _, err := app.Test(httptest.NewRequest(method, path, strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
	}
	const one, two = "00000000001", "00000000002"

	send(http.MethodPatch, "/w/"+one+"/t/"+two, `{"addTaskIds":["`+one+`"],"removeTaskIds":["`+two+`"]}`)
	if want := (&entity.UpdateBlockerTaskIDsRequest{WorkspaceID: 1, TaskID: 2, AddTaskIDs: []int64{1}, RemoveTaskIDs: []int64{2}}); !reflect.DeepEqual(update, want) {
		t.Errorf("got %+v, want %+v", update, want)
	}
	// Neither is the controller's to refuse, with a sentence.
	if send(http.MethodPatch, "/w/"+one+"/t/"+two, `{}`); update == nil {
		t.Error("an empty change was refused as unreadable")
	}
	for path, body := range map[string]string{
		"/w/" + one + "/t/" + two:        `{"addTaskIds":["-"]}`,
		"/w/" + one + "/t/" + two + "?a": `{"removeTaskIds":[""]}`,
		"/w/" + one + "/t/" + two + "?b": `{"addTaskIds":"` + one + `"}`,
		"/w/0/t/" + two:                  `{"addTaskIds":["` + one + `"]}`,
		"/w/" + one + "/t/0":             `{"addTaskIds":["` + one + `"]}`,
	} {
		if send(http.MethodPatch, path, body); update != nil {
			t.Errorf("%s %s was read as %+v", path, body, update)
		}
	}

	send(http.MethodPost, "/w/"+one, `{"task":{"createdBy":"human"},"blockerTaskIds":["`+two+`"]}`)
	if create == nil || !reflect.DeepEqual(create.Task.BlockerTaskIDs, []int64{2}) {
		t.Errorf("a create reads %+v, want it waiting on 2", create)
	}
	if send(http.MethodPost, "/w/"+one, `{"task":{"createdBy":"human"},"blockerTaskIds":["-"]}`); create != nil {
		t.Errorf("an unreadable id was read as %+v", create)
	}
}

func TestBlockersInResponses(t *testing.T) {
	by := []entity.TaskBlocker{{TaskID: 1, WorkspaceID: 2, Title: "One", Status: "ongoing"}}
	byView := []view.TaskBlocker{{ID: "00000000001", WorkspaceID: "00000000002", Title: "One", Status: "ongoing"}}
	n := 1
	got := decodeResponse[view.UpdateBlockerTaskIDsResponse](t, FromUpdateBlockerTaskIDsResponseEntityToHTTPResponse(
		&entity.UpdateBlockerTaskIDsResponse{Task: entity.Task{ID: 3, WaitingOn: &n}, BlockedBy: by}))
	if !reflect.DeepEqual(got.BlockedBy, byView) || got.Blocks == nil || got.Task.WaitingOn == nil || *got.Task.WaitingOn != 1 {
		t.Errorf("an edit answers %+v", got)
	}

	// The titles stand beside the task: its own copies reach lists, the live
	// stream and teammates.
	raw := decodeResponse[map[string]any](t, FromGetTaskResponseEntityToHTTPResponse(&entity.GetTaskResponse{Task: entity.Task{ID: 3, WaitingOn: &n}, BlockedBy: by, Blocks: by}))
	task := raw["task"].(map[string]any)
	if len(raw["blockedBy"].([]any)) != 1 || len(raw["blocks"].([]any)) != 1 || task["blockedBy"] != nil || task["blocks"] != nil || task["waitingOn"] != 1.0 {
		t.Errorf("a read answers %v", raw)
	}

	none := 0
	for want, waits := range map[string]*int{`"waitingOn":0`: &none, "": nil} {
		b := string(FromCreateTaskResponseEntityToHTTPResponse(&entity.CreateTaskResponse{Task: entity.Task{WaitingOn: waits}}))
		if strings.Contains(b, "waitingOn") != (want != "") || !strings.Contains(b, want) {
			t.Errorf("waiting on %v: %s, want %q", waits, b, want)
		}
	}
}

func TestARefusedBlockerNamesItsReason(t *testing.T) {
	for conflict, want := range map[bool]int{true: http.StatusConflict, false: http.StatusUnprocessableEntity} {
		body, status := FromErrorToHTTPResponse(&entity.TaskBlockerError{Message: "no", Conflict: conflict})
		if status != want || !strings.Contains(string(body), `"message":"no"`) {
			t.Errorf("conflict %v: %d %s, want %d", conflict, status, body, want)
		}
	}
}
