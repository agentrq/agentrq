// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// teamErrorStatus is the answer to each way a team request is refused.
var teamErrorStatus = map[entity.TeamErrorKind]int{
	entity.TeamInvalid:   http.StatusUnprocessableEntity,
	entity.TeamForbidden: http.StatusForbidden,
	entity.TeamConflict:  http.StatusConflict,
	entity.TeamGone:      http.StatusGone,
	entity.TeamThrottled: http.StatusTooManyRequests,
}

type httpError struct {
	Error struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
		// Reason tells a screen one refusal from others with its status.
		Reason string `json:"reason,omitempty"`
	} `json:"error"`
}

func FromErrorToHTTPResponse(err error) ([]byte, int) {
	code, msg := FromErrorToStatus(err)
	e := httpError{}
	e.Error.Code = code
	e.Error.Message = msg
	var teamErr *entity.TeamError
	if errors.As(err, &teamErr) {
		e.Error.Reason = teamErr.Reason
	}

	b, _ := json.Marshal(e)
	return b, code
}

// FromErrorToStatus is the status and message the REST API answers err
// with: 500 and a message that says nothing for an error it does not know.
func FromErrorToStatus(err error) (int, string) {
	code := http.StatusInternalServerError
	msg := "internal server error"

	var forkErr *entity.ForkError
	var launchErr *entity.LaunchError
	var panoErr *entity.PanoError
	var hookErr *entity.HookError
	var teamErr *entity.TeamError
	var presetErr *entity.PresetError
	var settingsErr *entity.AccountSettingsError
	var a2uiErr *entity.A2uiActionError
	var handOffErr *entity.HandOffError
	var exportErr *entity.AccountExportThrottled
	var triggerErr *entity.TriggerError
	if errors.Is(err, entity.ErrLicenseUserLimit) {
		return http.StatusForbidden, err.Error()
	}
	// An add-on host's read answers as the REST API would have: not found,
	// or the status and message the server's own error had.
	if errors.Is(err, addon.ErrNotFound) {
		return http.StatusNotFound, "not found"
	}
	var refusal *addon.Refusal
	if errors.As(err, &refusal) {
		return refusal.Status, refusal.Message
	}
	if errors.Is(err, entity.ErrNotFound) {
		code = http.StatusNotFound
		msg = "not found"
	} else if errors.As(err, &forkErr) {
		code = forkErrorStatus(forkErr.Kind)
		msg = forkErr.Message
	} else if errors.As(err, &launchErr) {
		code = launchErrorStatus(launchErr.Kind)
		msg = launchErr.Message
	} else if errors.As(err, &panoErr) {
		code = http.StatusUnprocessableEntity
		if panoErr.Conflict {
			code = http.StatusConflict
		}
		msg = panoErr.Message
	} else if errors.As(err, &hookErr) {
		switch hookErr.Kind {
		case entity.HookConflict:
			code = http.StatusConflict
		case entity.HookTooLarge:
			code = http.StatusRequestEntityTooLarge
		case entity.HookThrottled:
			code = http.StatusTooManyRequests
		case entity.HookForbidden:
			code = http.StatusForbidden
		default:
			code = http.StatusUnprocessableEntity
		}
		msg = hookErr.Message
	} else if errors.As(err, &presetErr) {
		code = http.StatusUnprocessableEntity
		if presetErr.Conflict {
			code = http.StatusConflict
		}
		msg = presetErr.Message
	} else if errors.As(err, &settingsErr) {
		code = http.StatusUnprocessableEntity
		msg = settingsErr.Message
	} else if errors.As(err, &a2uiErr) {
		code = http.StatusUnprocessableEntity
		if a2uiErr.Conflict {
			code = http.StatusConflict
		}
		msg = a2uiErr.Message
	} else if errors.As(err, &handOffErr) {
		code = http.StatusUnprocessableEntity
		if handOffErr.Conflict {
			code = http.StatusConflict
		}
		msg = handOffErr.Message
	} else if errors.As(err, &exportErr) {
		code = http.StatusTooManyRequests
		msg = exportErr.Error()
	} else if errors.As(err, &triggerErr) {
		code = http.StatusUnprocessableEntity
		msg = triggerErr.Message
	} else if errors.As(err, &teamErr) {
		code = teamErrorStatus[teamErr.Kind]
		msg = teamErr.Message
	} else if errors.Is(err, entity.ErrInvalidAssignee) || errors.Is(err, entity.ErrStatsWindow) {
		code = http.StatusUnprocessableEntity
		msg = err.Error()
	} else if errors.Is(err, entity.ErrTaskTitleLocked) || errors.Is(err, entity.ErrAnotherTaskOngoing) ||
		errors.Is(err, entity.ErrTaskNotEditable) || errors.Is(err, entity.ErrSlackNotAuthorized) {
		code = http.StatusConflict
		msg = err.Error()
	} else if err.Error() == "rate limit exceeded" {
		code = http.StatusTooManyRequests
		msg = "rate limit exceeded"
	}
	return code, msg
}

// FromMessageToHTTPResponse renders an error whose text is meant for the user.
//
// FromErrorToHTTPResponse deliberately replaces unrecognized errors with a
// generic message so internals never leak; this is the opt-in for the cases
// where the message *is* the point — a rejected workflow cycle has to say which
// connection was refused, or the editor can only report that something failed.
func FromMessageToHTTPResponse(message string, code int) []byte {
	e := httpError{}
	e.Error.Code = code
	e.Error.Message = message
	b, _ := json.Marshal(e)
	return b
}

// forkErrorStatus answers a refused fork or merge: 409 when the workspace is
// fine and its state is what stands in the way, 422 when the request can never
// succeed as asked.
func forkErrorStatus(kind error) int {
	switch kind {
	case entity.ErrHasForks, entity.ErrForkUnfinished, entity.ErrForkNoDelete, entity.ErrForkAgentRunning:
		return http.StatusConflict
	}
	return http.StatusUnprocessableEntity
}

// launchErrorStatus answers a refused agent launch.
func launchErrorStatus(kind error) int {
	switch kind {
	case entity.ErrLaunchBusy:
		return http.StatusConflict
	case entity.ErrLaunchNoFolder:
		return http.StatusPreconditionRequired
	case entity.ErrLaunchUnavailable:
		return http.StatusServiceUnavailable
	case entity.ErrLaunchUnreachable:
		return http.StatusBadGateway
	}
	return http.StatusUnprocessableEntity
}
