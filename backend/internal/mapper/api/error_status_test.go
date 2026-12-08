// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

func TestFromErrorToHTTPResponse(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		wantCode int
		wantMsg  string
	}{
		{"not found, however wrapped", fmt.Errorf("get: %w", entity.ErrNotFound), http.StatusNotFound, "not found"},
		// What a controller passes on as the repository returned it is the
		// same error, so it answers the same.
		{"the repository's not found, as it came", base.ErrNotFound, http.StatusNotFound, "not found"},
		{"a fork with forks", entity.NewForkError(entity.ErrHasForks, "it has forks"), http.StatusConflict, "it has forks"},
		{"an unfinished fork", entity.NewForkError(entity.ErrForkUnfinished, "tasks are open"), http.StatusConflict, "tasks are open"},
		{"a fork that cannot be deleted", entity.NewForkError(entity.ErrForkNoDelete, "merge it"), http.StatusConflict, "merge it"},
		{"a fork whose agent runs", entity.NewForkError(entity.ErrForkAgentRunning, "stop it"), http.StatusConflict, "stop it"},
		{"any other fork refusal", entity.NewForkError(errors.New("other"), "never"), http.StatusUnprocessableEntity, "never"},
		{"any other launch refusal", entity.NewLaunchError(errors.New("other"), "no"), http.StatusUnprocessableEntity, "no"},
		{"an unknown assignee", entity.ErrInvalidAssignee, http.StatusUnprocessableEntity, entity.ErrInvalidAssignee.Error()},
		{"a locked title", fmt.Errorf("rename: %w", entity.ErrTaskTitleLocked), http.StatusConflict, "rename: " + entity.ErrTaskTitleLocked.Error()},
		{"another task ongoing", entity.ErrAnotherTaskOngoing, http.StatusConflict, entity.ErrAnotherTaskOngoing.Error()},
		{"a task past editing", entity.ErrTaskNotEditable, http.StatusConflict, entity.ErrTaskNotEditable.Error()},
		{"Slack not authorized", entity.ErrSlackNotAuthorized, http.StatusConflict, entity.ErrSlackNotAuthorized.Error()},
		{"a refused move", &entity.MoveTaskError{Message: "only a not started task moves: this one is ongoing"}, http.StatusConflict, "only a not started task moves: this one is ongoing"},
		{"rate limited", errors.New("rate limit exceeded"), http.StatusTooManyRequests, "rate limit exceeded"},
		// Anything else never leaks its text.
		{"anything else", errors.New("dial tcp 10.0.0.1: refused"), http.StatusInternalServerError, "internal server error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, code := FromErrorToHTTPResponse(tc.err)
			if code != tc.wantCode {
				t.Errorf("status %d, want %d", code, tc.wantCode)
			}
			got := decodeResponse[httpError](t, body)
			if got.Error.Code != tc.wantCode || got.Error.Message != tc.wantMsg {
				t.Errorf("body %s, want code %d and %q", body, tc.wantCode, tc.wantMsg)
			}
		})
	}
}

// A task asked for under a workspace it left is a not found that says where
// it is, so the page can follow it there; no other error names a workspace.
func TestFromErrorToHTTPResponse_AMovedTaskNamesItsWorkspace(t *testing.T) {
	body, code := FromErrorToHTTPResponse(&entity.TaskMovedError{WorkspaceID: 482467435371298817})
	got := decodeResponse[httpError](t, body)
	if code != http.StatusNotFound || got.Error.Message != "the task moved to another workspace" || got.Error.WorkspaceID != "0Zdhll2UkRl" {
		t.Errorf("status %d, body %s; want 404 naming workspace 0Zdhll2UkRl", code, body)
	}
	if body, _ := FromErrorToHTTPResponse(entity.ErrNotFound); strings.Contains(string(body), "workspaceId") {
		t.Errorf("a plain not found reads %s, want no workspace", body)
	}
}

func TestFromMessageToHTTPResponse(t *testing.T) {
	// The message is the point here, so it is sent as it is.
	raw := FromMessageToHTTPResponse("a -> b makes a cycle", http.StatusUnprocessableEntity)
	if got := decodeResponse[httpError](t, raw); got.Error.Code != http.StatusUnprocessableEntity || got.Error.Message != "a -> b makes a cycle" {
		t.Errorf("got %s", raw)
	}
}
