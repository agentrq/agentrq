// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// respondCrud holds one task and notes what respond changed about it.
type respondCrud struct {
	mockServerCrud
	messages   []entity.Message
	supervisor bool
	allowAll   bool
	responded  []entity.RespondToTaskRequest

	getErr, ownErr, allowAllErr, respondErr error
}

func (c *respondCrud) GetTask(_ context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	return &entity.GetTaskResponse{Task: entity.Task{ID: req.TaskID, WorkspaceID: req.WorkspaceID, Title: "read", Messages: c.messages}}, nil
}

func (c *respondCrud) IsSupervisorWorkspace(context.Context, int64, string) (bool, error) {
	return c.supervisor, c.ownErr
}

func (c *respondCrud) UpdateTaskAllowAllCommands(_ context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	c.allowAll = req.AllowAllCommands
	return &entity.UpdateTaskAllowAllCommandsResponse{}, c.allowAllErr
}

func (c *respondCrud) RespondToTask(_ context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	c.responded = append(c.responded, req)
	return &entity.RespondToTaskResponse{Task: entity.Task{ID: req.TaskID, Title: "responded"}}, c.respondErr
}

type fakeAnswerer struct {
	got []entity.PermissionVerdict
	err error
}

func (a *fakeAnswerer) SendPermissionVerdict(_ context.Context, workspaceID int64, userID string, v entity.PermissionVerdict) error {
	if workspaceID != testWorkspace || userID != getUserID(authedContext()) {
		return errWrongCaller
	}
	a.got = append(a.got, v)
	return a.err
}

const (
	errWrongCaller err = "answered for another workspace or person"
	errRespondTest err = "it broke"
)

func card(id int64, kind, status string) entity.Message {
	return entity.Message{ID: id, Metadata: map[string]any{"type": kind, "status": status, "requestId": "r1", "toolName": "Bash"}}
}

func respond(t *testing.T, c *respondCrud, a *fakeAnswerer, payload map[string]any) callResult {
	t.Helper()
	p := map[string]any{"workspaceId": base62(testWorkspace), "taskId": base62(42)}
	for k, v := range payload {
		p[k] = v
	}
	return toolResult((&WorkspaceServer{crud: c, permissions: a}).handleTask(authedContext(), nil, TaskParams{Action: "respond", Payload: p}))
}

func verdictOn(cardID int64, behavior string) []entity.PermissionVerdict {
	return []entity.PermissionVerdict{{TaskID: 42, CardID: cardID, Behavior: behavior, DecidedBy: "supervisor"}}
}

func TestRespond_AnswersTheRequestThatWaits(t *testing.T) {
	one := []entity.Message{card(8, "permission_request", "pending"), card(7, "permission_request", "allow"), card(9, "elicitation_request", "pending"), {ID: 10, Text: "hi"}}
	two := []entity.Message{card(9, "permission_request", "pending"), card(8, "permission_request", "pending")}
	for name, tc := range map[string]struct {
		messages []entity.Message
		payload  map[string]any
		want     []entity.PermissionVerdict
	}{
		"allow":                {one, map[string]any{"action": "allow"}, verdictOn(8, "allow")},
		"reject":               {one, map[string]any{"action": "reject", "messageId": base62(8)}, verdictOn(8, "deny")},
		"the one that is said": {two, map[string]any{"action": "allow", "messageId": base62(9)}, verdictOn(9, "allow")},
	} {
		t.Run(name, func(t *testing.T) {
			c, a := &respondCrud{messages: tc.messages}, &fakeAnswerer{}
			res := respond(t, c, a, tc.payload)
			if res.isError || !strings.Contains(res.text, `"title":"read"`) {
				t.Fatalf("answered %q", res.text)
			}
			if !reflect.DeepEqual(a.got, tc.want) {
				t.Errorf("verdicts = %+v, want %+v", a.got, tc.want)
			}
			// The task itself is neither started nor rejected.
			if len(c.responded) != 0 || c.allowAll {
				t.Errorf("responded %+v, allow-all %v", c.responded, c.allowAll)
			}
		})
	}
}

func TestRespond_AllowAllTurnsTheSwitchOn(t *testing.T) {
	c, a := &respondCrud{messages: []entity.Message{card(8, "permission_request", "pending"), card(9, "permission_request", "pending")}}, &fakeAnswerer{}
	if res := respond(t, c, a, map[string]any{"action": "allow_all"}); res.isError {
		t.Fatal(res.text)
	}
	if !c.allowAll || len(a.got) != 0 || len(c.responded) != 0 {
		t.Errorf("allow-all %v, verdicts %+v, responded %+v; want only the switch", c.allowAll, a.got, c.responded)
	}
}

func TestRespond_PostsTheTextOfAnAnswer(t *testing.T) {
	c, a := &respondCrud{messages: []entity.Message{card(8, "permission_request", "pending")}}, &fakeAnswerer{}
	res := respond(t, c, a, map[string]any{"action": "reject", "text": "not on main", "verbose": true})
	if res.isError || !strings.Contains(res.text, `"title":"responded"`) {
		t.Fatalf("answered %q", res.text)
	}
	if len(c.responded) != 1 || c.responded[0].Action != "text" || c.responded[0].Text != "not on main" || !c.responded[0].BySupervisor {
		t.Errorf("posted %+v", c.responded)
	}
	c.respondErr = errRespondTest
	if res := respond(t, c, a, map[string]any{"action": "allow", "text": "go"}); !res.isError || !strings.Contains(res.text, "the request was answered, but the text was not posted") {
		t.Errorf("a text that was not posted: %q", res.text)
	}
}

// With no request waiting it is about the task, and text always is.
func TestRespond_WithNoRequestIsAboutTheTask(t *testing.T) {
	question, waiting := card(8, "elicitation_request", "pending"), card(8, "permission_request", "pending")
	for _, tc := range []struct {
		action  string
		message entity.Message
	}{{"allow", question}, {"allow_all", question}, {"reject", card(8, "permission_request", "deny")}, {"text", waiting}} {
		c, a := &respondCrud{messages: []entity.Message{tc.message}, supervisor: true}, &fakeAnswerer{}
		if res := respond(t, c, a, map[string]any{"action": tc.action}); res.isError {
			t.Fatal(res.text)
		}
		if len(a.got) != 0 || c.allowAll || len(c.responded) != 1 || c.responded[0].Action != tc.action {
			t.Errorf("%s: verdicts %+v, allow-all %v, responded %+v", tc.action, a.got, c.allowAll, c.responded)
		}
	}
}

func TestRespond_Refuses(t *testing.T) {
	waiting := []entity.Message{card(8, "permission_request", "pending")}
	for name, tc := range map[string]struct {
		crud    respondCrud
		payload map[string]any
		sendErr error
		want    string
	}{
		"two waiting": {respondCrud{messages: append([]entity.Message{card(9, "permission_request", "pending")}, waiting...)}, map[string]any{"action": "allow"}, nil,
			"2 permission requests wait on this task; name one with messageId: " + base62(8) + " (Bash), " + base62(9) + " (Bash)"},
		"a request that was answered":  {respondCrud{messages: []entity.Message{card(8, "permission_request", "allow")}}, map[string]any{"action": "reject", "messageId": base62(8)}, nil, errRequestNotWaiting.Error()},
		"another message's id":         {respondCrud{messages: waiting}, map[string]any{"action": "allow_all", "messageId": base62(9)}, nil, errRequestNotWaiting.Error()},
		"the supervisor's own request": {respondCrud{messages: waiting, supervisor: true}, map[string]any{"action": "allow"}, nil, errOwnRequest.Error()},
		"its own, by allow_all":        {respondCrud{messages: waiting, supervisor: true}, map[string]any{"action": "allow_all"}, nil, errOwnRequest.Error()},
		"no task":                      {respondCrud{getErr: errRespondTest}, map[string]any{"action": "allow"}, nil, "it broke"},
		"a failed look-up":             {respondCrud{messages: waiting, ownErr: errRespondTest}, map[string]any{"action": "allow"}, nil, "it broke"},
		"a failed switch":              {respondCrud{messages: waiting, allowAllErr: errRespondTest}, map[string]any{"action": "allow_all"}, nil, "it broke"},
		"an agent out of reach":        {respondCrud{messages: waiting}, map[string]any{"action": "allow"}, errRespondTest, "it broke"},
	} {
		t.Run(name, func(t *testing.T) {
			a := &fakeAnswerer{err: tc.sendErr}
			res := respond(t, &tc.crud, a, tc.payload)
			if !res.isError || res.text != tc.want {
				t.Errorf("answered %q, want the error %q", res.text, tc.want)
			}
			if tc.sendErr == nil && len(a.got) != 0 || len(tc.crud.responded) != 0 {
				t.Errorf("verdicts %+v, responded %+v; want none", a.got, tc.crud.responded)
			}
		})
	}
}

// New hands the server the MCP manager app.go passes to answer requests with.
func TestNew_WiresThePermissions(t *testing.T) {
	a := &fakeAnswerer{}
	h, err := New(Params{Mux: http.NewServeMux(), Permissions: a})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.(*handler).coremcpServer.permissions; got != a {
		t.Errorf("permissions = %v", got)
	}
}
