// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type blockersCrud struct {
	crud.Controller
	update entity.UpdateBlockerTaskIDsRequest
	create entity.CreateTaskRequest
	err    error
}

func (m *blockersCrud) UpdateBlockerTaskIDs(_ context.Context, rq entity.UpdateBlockerTaskIDsRequest) (*entity.UpdateBlockerTaskIDsResponse, error) {
	m.update = rq
	return &entity.UpdateBlockerTaskIDsResponse{Task: entity.Task{ID: rq.TaskID, Status: "notstarted"}, BlockedBy: []entity.TaskBlocker{{TaskID: 5, Title: "First", Status: "ongoing"}}}, m.err
}

func (m *blockersCrud) CreateTask(_ context.Context, rq entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	m.create = rq
	return &entity.CreateTaskResponse{Task: rq.Task}, m.err
}

func TestTheSupervisorHasATaskWaitOnOthers(t *testing.T) {
	ws, task := base62(testWorkspace), base62(42)
	call := func(c *blockersCrud, action string, payload map[string]any) callResult {
		payload["workspaceId"] = ws
		return toolResult((&WorkspaceServer{crud: c}).handleTask(authedContext(), nil, TaskParams{Action: action, Payload: payload}))
	}

	c := &blockersCrud{}
	res := call(c, "updateBlockerTaskIds", map[string]any{"taskId": task, "addTaskIds": []string{base62(5)}, "removeTaskIds": []string{base62(6)}, "verbose": true})
	want := entity.UpdateBlockerTaskIDsRequest{WorkspaceID: testWorkspace, TaskID: 42, UserID: testUserID, AddTaskIDs: []int64{5}, RemoveTaskIDs: []int64{6}}
	if !reflect.DeepEqual(c.update, want) || res.isError || !strings.Contains(res.text, `"blockedBy":[{"id":"`+base62(5)+`"`) {
		t.Errorf("asked for %+v and answered %q", c.update, res.text)
	}
	if res := call(c, "updateBlockerTaskIds", map[string]any{"taskId": task, "addTaskIds": []string{base62(5)}}); res.isError || strings.Contains(res.text, "blockedBy") {
		t.Errorf("not verbose, it answered %q", res.text)
	}
	if res := call(c, "create", map[string]any{"title": "t", "blockerTaskIds": []string{base62(5)}}); res.isError || !reflect.DeepEqual(c.create.Task.BlockerTaskIDs, []int64{5}) {
		t.Errorf("created %+v and answered %q", c.create.Task, res.text)
	}

	for name, tc := range map[string]struct {
		action  string
		payload map[string]any
		want    string
	}{
		"a bad addition": {"updateBlockerTaskIds", map[string]any{"taskId": task, "addTaskIds": []string{"!"}}, string(errInvalidBlockerID)},
		"a bad removal":  {"updateBlockerTaskIds", map[string]any{"taskId": task, "removeTaskIds": []string{"!"}}, string(errInvalidBlockerID)},
		"a bad blocker":  {"create", map[string]any{"title": "t", "blockerTaskIds": []string{"!"}}, string(errInvalidBlockerID)},
		"a refusal":      {"updateBlockerTaskIds", map[string]any{"taskId": task, "addTaskIds": []string{base62(5)}}, "the reason"},
	} {
		c := &blockersCrud{err: &entity.TaskBlockerError{Message: "the reason"}}
		if res := call(c, tc.action, tc.payload); !res.isError || res.text != tc.want {
			t.Errorf("%s answered %q (error %v), want %q", name, res.text, res.isError, tc.want)
		}
	}
}

func TestTheBlockerLimitIsStated(t *testing.T) {
	s := &WorkspaceServer{}
	for action, want := range map[string]string{"create": "at most %d. Not for a repeating", "updateBlockerTaskIds": "at most %d in all"} {
		res := toolResult(s.handleTask(authedContext(), nil, TaskParams{Action: "help", Payload: map[string]any{"topic": action}}))
		if want := fmt.Sprintf(want, agenttask.MaxBlockers); !strings.Contains(res.text, want) {
			t.Errorf("help on %s does not say %q: %s", action, want, res.text)
		}
	}
}
