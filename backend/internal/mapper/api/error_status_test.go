// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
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
		{"a workspace whose agent runs, moved", fmt.Errorf("move: %w", entity.ErrMoveAgentRunning), http.StatusConflict, entity.ErrMoveAgentRunning.Message},
		{"any other fork refusal", entity.NewForkError(errors.New("other"), "never"), http.StatusUnprocessableEntity, "never"},
		{"any other launch refusal", entity.NewLaunchError(errors.New("other"), "no"), http.StatusUnprocessableEntity, "no"},
		{"a file too large", fmt.Errorf("reply: %w", &entity.AttachmentTooLargeError{Name: "a.pdf", Size: 5 << 20}), http.StatusRequestEntityTooLarge, (&entity.AttachmentTooLargeError{Name: "a.pdf", Size: 5 << 20}).Error()},
		{"files too large together", entity.ErrFilesTooLarge, http.StatusRequestEntityTooLarge, entity.ErrFilesTooLarge.Error()},
		{"files cut short", entity.ErrRequestCutShort, http.StatusRequestTimeout, entity.ErrRequestCutShort.Error()},
		{"a file not stored", entity.ErrAttachmentNotStored, http.StatusInternalServerError, entity.ErrAttachmentNotStored.Error()},
		{"a file that is no base64", entity.ErrAttachmentNotBase64, http.StatusUnprocessableEntity, entity.ErrAttachmentNotBase64.Error()},
		{"others' large files first", entity.ErrLargeFilesBusy, http.StatusConflict, entity.ErrLargeFilesBusy.Error()},
		{"an unknown assignee", entity.ErrInvalidAssignee, http.StatusUnprocessableEntity, entity.ErrInvalidAssignee.Error()},
		{"a stats window outside real dates", entity.ErrStatsWindow, http.StatusUnprocessableEntity, entity.ErrStatsWindow.Error()},
		{"a locked title", fmt.Errorf("rename: %w", entity.ErrTaskTitleLocked), http.StatusConflict, "rename: " + entity.ErrTaskTitleLocked.Error()},
		{"another task ongoing", entity.ErrAnotherTaskOngoing, http.StatusConflict, entity.ErrAnotherTaskOngoing.Error()},
		{"a person's task", entity.ErrTaskWithPerson, http.StatusConflict, entity.ErrTaskWithPerson.Error()},
		{"a task changed while sending", entity.ErrTaskChanged, http.StatusConflict, entity.ErrTaskChanged.Error()},
		{"a task past editing", entity.ErrTaskNotEditable, http.StatusConflict, entity.ErrTaskNotEditable.Error()},
		{"a closed task", fmt.Errorf("respond: %w", &entity.TaskClosedError{Status: "rejected"}), http.StatusConflict, "This task is already rejected, so nothing was changed. Reopen it first."},
		{"allow-all, the person's", entity.ErrPersonSetsAllowAll, http.StatusForbidden, entity.ErrPersonSetsAllowAll.Error()},
		{"the supervisor's name, the person's", entity.ErrPersonNamesSupervisor, http.StatusForbidden, entity.ErrPersonNamesSupervisor.Error()},
		{"Slack link used", entity.ErrSlackConnectUsed, http.StatusConflict, entity.ErrSlackConnectUsed.Error()},
		{"Slack switched off", entity.ErrSlackConnectOff, http.StatusConflict, entity.ErrSlackConnectOff.Error()},
		{"Slack link expired", fmt.Errorf("%w: token is expired", entity.ErrSlackConnectExpired), http.StatusUnprocessableEntity, entity.ErrSlackConnectExpired.Error()},
		{"Slack link of another account", entity.ErrSlackConnectAccount, http.StatusUnprocessableEntity, entity.ErrSlackConnectAccount.Error()},
		{"Slack refuses", fmt.Errorf("%w: invalid_code", entity.ErrSlackConnectFailed), http.StatusBadGateway, entity.ErrSlackConnectFailed.Error()},
		{"Slack channel taken", entity.ErrSlackChannelTaken, http.StatusConflict, entity.ErrSlackChannelTaken.Error()},
		{"Slack added to another team", fmt.Errorf("%w: channel_not_found", entity.ErrSlackConnectOtherTeam), http.StatusConflict, entity.ErrSlackConnectOtherTeam.Error()},
		{"Slack added with another bot", fmt.Errorf("%w: channel_not_found", entity.ErrSlackConnectOtherBot), http.StatusConflict, entity.ErrSlackConnectOtherBot.Error()},
		{"Slack not authorized", entity.ErrSlackNotAuthorized, http.StatusConflict, entity.ErrSlackNotAuthorized.Error()},
		// The cause is the storage's own, and stays in the log.
		{"files not copied", fmt.Errorf("%w: %w", entity.ErrFilesNotCopied, errors.New("s3: access denied")), http.StatusConflict, entity.ErrFilesNotCopied.Error()},
		{"rate limited", errors.New("rate limit exceeded"), http.StatusTooManyRequests, "rate limit exceeded"},
		// An add-on host read answers as the server's own error would have.
		{"an add-on host's not found", fmt.Errorf("read: %w", addon.ErrNotFound), http.StatusNotFound, "not found"},
		{"a hook's refusal without a status", &addon.Refusal{Message: "no more agents"}, http.StatusForbidden, "no more agents"},
		{"a hook's refusal with a success's status", &addon.Refusal{Status: http.StatusOK, Message: "no more agents"}, http.StatusForbidden, "no more agents"},
		{"a hook's refusal with no HTTP status", &addon.Refusal{Status: 600, Message: "no more agents"}, http.StatusForbidden, "no more agents"},
		{"an add-on host's refusal", &addon.Refusal{Status: http.StatusUnprocessableEntity, Message: entity.ErrStatsWindow.Error()}, http.StatusUnprocessableEntity, entity.ErrStatsWindow.Error()},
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

func TestFromMessageToHTTPResponse(t *testing.T) {
	// The message is the point here, so it is sent as it is.
	raw := FromMessageToHTTPResponse("a -> b makes a cycle", http.StatusUnprocessableEntity)
	if got := decodeResponse[httpError](t, raw); got.Error.Code != http.StatusUnprocessableEntity || got.Error.Message != "a -> b makes a cycle" {
		t.Errorf("got %s", raw)
	}
}
