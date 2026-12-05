// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// updateBodyCrud keeps the UpdateTaskBody request, and refuses it with err.
type updateBodyCrud struct {
	mockServerCrud
	req entity.UpdateTaskBodyRequest
	err error
}

func (m *updateBodyCrud) UpdateTaskBody(_ context.Context, req entity.UpdateTaskBodyRequest) (*entity.UpdateTaskBodyResponse, error) {
	m.req = req
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateTaskBodyResponse{Task: entity.Task{ID: req.TaskID, WorkspaceID: req.WorkspaceID, Status: "notstarted", Body: req.Body}}, nil
}

func callUpdateBody(srv *WorkspaceServer, body string) callResult {
	payload := map[string]any{"workspaceId": base62(testWorkspace), "taskId": base62(42), "body": body}
	return toolResult(srv.handleTask(authedContext(), nil, TaskParams{Action: "updateBody", Payload: payload}))
}

// The supervisor's new body reaches the controller for the task it names.
func TestTaskUpdateBody_HandsTheBodyOver(t *testing.T) {
	fake := &updateBodyCrud{}
	textOf(t, callUpdateBody(&WorkspaceServer{crud: fake}, "Also update the changelog."))
	want := entity.UpdateTaskBodyRequest{WorkspaceID: testWorkspace, TaskID: 42, Body: "Also update the changelog.", UserID: testUserID}
	if fake.req != want {
		t.Errorf("request = %+v, want %+v", fake.req, want)
	}
}

// A blank body is refused before the controller; the controller's refusal of
// a started task is answered as it is.
func TestTaskUpdateBody_Refusals(t *testing.T) {
	fake := &updateBodyCrud{}
	if res := callUpdateBody(&WorkspaceServer{crud: fake}, ""); !res.isError || res.text != "body is required" || fake.req.TaskID != 0 {
		t.Errorf("a blank body answered %q (error %v), and reached the controller: %v", res.text, res.isError, fake.req.TaskID != 0)
	}

	started := fmt.Errorf("%w; this one is ongoing", entity.ErrTaskStarted)
	res := callUpdateBody(&WorkspaceServer{crud: &updateBodyCrud{err: started}}, "b")
	if !res.isError || !strings.HasPrefix(res.text, "only a not started task's body can be changed; this one is ongoing") {
		t.Errorf("a started task answered %q (error %v)", res.text, res.isError)
	}
}
