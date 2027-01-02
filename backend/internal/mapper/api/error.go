// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/mustafaturan/monoflake"
)

type httpError struct {
	Error struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
		// Reason names what a page tells apart from other errors of its status.
		Reason string `json:"reason,omitempty"`
		// Reasons are every problem of a refused import's file.
		Reasons []string `json:"reasons,omitempty"`
		// RetryAt is when a refused export or import may be tried again. Never a
		// Retry-After: the web app stops all its calls on a 429 with one.
		RetryAt *time.Time `json:"retryAt,omitempty"`
		// OngoingTask is the task in the way of a refused start or approval.
		OngoingTask *view.OngoingTask `json:"ongoingTask,omitempty"`
	} `json:"error"`
}

func FromErrorToHTTPResponse(err error) ([]byte, int) {
	code, msg := FromErrorToStatus(err)
	e := httpError{}
	e.Error.Code = code
	e.Error.Message = msg
	if code == http.StatusServiceUnavailable && dberr.Away(err) {
		e.Error.Reason = ReasonDatabaseAway
	}
	if errors.Is(err, entity.ErrLargeFilesBusy) {
		e.Error.Reason = ReasonFilesBusy
	}
	if errors.Is(err, entity.ErrMaintenance) {
		e.Error.Reason = ReasonMaintenance
	}
	var refused *entity.AccountImportRefused
	if errors.As(err, &refused) {
		e.Error.Reasons = refused.Problems
	}
	var later *entity.AccountImportError
	if errors.As(err, &later) && !later.RetryAt.IsZero() {
		e.Error.RetryAt = &later.RetryAt
	}
	var throttled *entity.AccountExportThrottled
	if errors.As(err, &throttled) {
		e.Error.RetryAt = &throttled.RetryAt
	}
	var ongoing *entity.OngoingTaskError
	if errors.As(err, &ongoing) {
		e.Error.OngoingTask = &view.OngoingTask{
			ID:          monoflake.ID(ongoing.TaskID).String(),
			WorkspaceID: monoflake.ID(ongoing.WorkspaceID).String(),
			Title:       ongoing.Title,
			More:        ongoing.More,
		}
	}

	b, _ := json.Marshal(e)
	return b, code
}

// ReasonDatabaseAway is the reason of every 503 for want of the database, by
// which a page tells it from the server's other ones.
const ReasonDatabaseAway = "databaseAway"

// ReasonFilesBusy is the reason of ErrLargeFilesBusy, by which a page tells it
// from the 409 of a doc that changed since.
const ReasonFilesBusy = "filesBusy"

// MsgDatabaseAway is what a person or an agent is told then.
const MsgDatabaseAway = "The server could not reach its database. Try again in a moment."

// FromWaitingMessageToHTTPResponse is a 503 saying message, in the API's
// error shape, for a server that waits for its database.
func FromWaitingMessageToHTTPResponse(message string) []byte {
	e := httpError{}
	e.Error.Code = http.StatusServiceUnavailable
	e.Error.Message = message
	e.Error.Reason = ReasonDatabaseAway
	b, _ := json.Marshal(e)
	return b
}

// FromErrorToStatus is the status and message the REST API answers err
// with: 503 while the database cannot be reached, 500 and a message that says
// nothing for any other error it does not know.
func FromErrorToStatus(err error) (int, string) {
	code := http.StatusInternalServerError
	msg := "internal server error"

	var forkErr *entity.ForkError
	var moveErr *entity.MoveError
	var launchErr *entity.LaunchError
	var panoErr *entity.PanoError
	var hookErr *entity.HookError
	var presetErr *entity.PresetError
	var blockerErr *entity.TaskBlockerError
	var settingsErr *entity.AccountSettingsError
	var a2uiErr *entity.A2uiActionError
	var handOffErr *entity.HandOffError
	var exportErr *entity.AccountExportThrottled
	var deletionErr *entity.AccountDeletionError
	var triggerErr *entity.TriggerError
	var adminErr *entity.AppAdminError
	var ongoingErr *entity.OngoingTaskError
	var mailErr *entity.TestEmailError
	var mailingErr *entity.MailingError
	var closedErr *entity.TaskClosedError
	var importErr *entity.AccountImportError
	var importRefused *entity.AccountImportRefused
	var fileErr *entity.AttachmentTooLargeError
	if errors.As(err, &fileErr) {
		return http.StatusRequestEntityTooLarge, fileErr.Error()
	}
	if errors.Is(err, entity.ErrFilesTooLarge) {
		return http.StatusRequestEntityTooLarge, err.Error()
	}
	if errors.Is(err, entity.ErrMaintenance) {
		return http.StatusServiceUnavailable, err.Error()
	}
	var maintenanceErr *entity.MaintenanceError
	if errors.As(err, &maintenanceErr) {
		return http.StatusConflict, maintenanceErr.Message
	}
	if errors.Is(err, entity.ErrLargeFilesBusy) {
		// Not a 503, which has the web app take the server for overloaded and
		// stop its calls.
		return http.StatusConflict, err.Error()
	}
	if errors.Is(err, entity.ErrRequestCutShort) {
		// Not a 400, after which the web app never sends the message again.
		return http.StatusRequestTimeout, err.Error()
	}
	if errors.Is(err, entity.ErrAttachmentNotStored) {
		return http.StatusInternalServerError, err.Error()
	}
	if errors.Is(err, entity.ErrAttachmentNotBase64) {
		return http.StatusUnprocessableEntity, err.Error()
	}
	if errors.Is(err, entity.ErrLicenseUserLimit) || errors.Is(err, entity.ErrSignUpsOff) || errors.Is(err, entity.ErrRootAccountEmail) || errors.Is(err, entity.ErrNoSignUp) ||
		errors.Is(err, entity.ErrPersonSetsAllowAll) || errors.Is(err, entity.ErrPersonNamesSupervisor) {
		return http.StatusForbidden, err.Error()
	}
	// An add-on host's read answers as the REST API would have: not found,
	// or the status and message the server's own error had.
	if errors.Is(err, addon.ErrNotFound) {
		return http.StatusNotFound, "not found"
	}
	var refusal *addon.Refusal
	if errors.As(err, &refusal) {
		// One that names no error status would be sent as a success.
		if refusal.Status < 400 || refusal.Status > 599 {
			return http.StatusForbidden, refusal.Message
		}
		return refusal.Status, refusal.Message
	}
	if errors.Is(err, entity.ErrNotFound) {
		code = http.StatusNotFound
		msg = "not found"
	} else if errors.As(err, &mailErr) {
		code = http.StatusUnprocessableEntity
		msg = mailErr.Message
	} else if errors.As(err, &mailingErr) {
		code = http.StatusUnprocessableEntity
		msg = mailingErr.Message
	} else if errors.As(err, &importErr) {
		code = importErr.Status
		msg = importErr.Message
	} else if errors.As(err, &importRefused) {
		code = http.StatusUnprocessableEntity
		msg = importRefused.Error()
	} else if errors.As(err, &closedErr) {
		code = http.StatusConflict
		msg = closedErr.Error()
	} else if errors.As(err, &forkErr) {
		code = forkErrorStatus(forkErr.Kind)
		msg = forkErr.Message
	} else if errors.As(err, &moveErr) {
		code = http.StatusConflict
		msg = moveErr.Message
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
	} else if errors.As(err, &blockerErr) {
		code = http.StatusUnprocessableEntity
		if blockerErr.Conflict {
			code = http.StatusConflict
		}
		msg = blockerErr.Message
	} else if errors.As(err, &adminErr) {
		code = http.StatusUnprocessableEntity
		if adminErr.Conflict {
			code = http.StatusConflict
		}
		msg = adminErr.Message
	} else if errors.As(err, &settingsErr) {
		code = http.StatusUnprocessableEntity
		msg = settingsErr.Message
	} else if errors.As(err, &deletionErr) {
		code = http.StatusUnprocessableEntity
		msg = deletionErr.Message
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
	} else if errors.Is(err, entity.ErrAccountExportBusy) {
		// Not a 503, which has the web app take the server for overloaded and
		// stop its calls.
		code = http.StatusConflict
		msg = entity.ErrAccountExportBusy.Error()
	} else if errors.Is(err, entity.ErrExportOff) {
		code = http.StatusForbidden
		msg = entity.ErrExportOff.Error()
	} else if errors.Is(err, entity.ErrAccountExportRunning) {
		code = http.StatusConflict
		msg = entity.ErrAccountExportRunning.Error()
	} else if errors.As(err, &exportErr) {
		code = http.StatusTooManyRequests
		msg = exportErr.Error()
	} else if errors.As(err, &triggerErr) {
		code = http.StatusUnprocessableEntity
		msg = triggerErr.Message
	} else if errors.Is(err, schedule.ErrInvalid) {
		code = http.StatusBadRequest
		msg = err.Error()
	} else if errors.Is(err, entity.ErrInvalidAssignee) || errors.Is(err, entity.ErrStatsWindow) || errors.Is(err, entity.ErrTitleRequired) ||
		errors.Is(err, entity.ErrInvalidTaskStatus) || errors.Is(err, entity.ErrPushEndpoint) || errors.Is(err, entity.ErrChannelSwitches) {
		code = http.StatusUnprocessableEntity
		msg = err.Error()
	} else if errors.As(err, &ongoingErr) {
		code = http.StatusConflict
		msg = ongoingErr.Sentence(ongoingErr.Name())
	} else if errors.Is(err, entity.ErrTaskTitleLocked) || errors.Is(err, entity.ErrAnotherTaskOngoing) || errors.Is(err, entity.ErrTaskWithPerson) || errors.Is(err, entity.ErrTaskChanged) ||
		errors.Is(err, entity.ErrTaskNotEditable) || errors.Is(err, entity.ErrSlackNotAuthorized) ||
		errors.Is(err, entity.ErrSlackChannelTaken) || errors.Is(err, entity.ErrSlackConnectUsed) ||
		errors.Is(err, entity.ErrSlackConnectOff) || errors.Is(err, entity.ErrTaskScheduled) || errors.Is(err, entity.ErrTaskPaused) ||
		errors.Is(err, entity.ErrAccountMoving) || errors.Is(err, entity.ErrWorkspaceArchived) {
		code = http.StatusConflict
		msg = err.Error()
	} else if errors.Is(err, entity.ErrSlackConnectOtherTeam) {
		// Without the cause, which is Slack's own.
		code = http.StatusConflict
		msg = entity.ErrSlackConnectOtherTeam.Error()
	} else if errors.Is(err, entity.ErrSlackConnectOtherBot) {
		code = http.StatusConflict
		msg = entity.ErrSlackConnectOtherBot.Error()
	} else if errors.Is(err, entity.ErrSlackConnectExpired) {
		// Without the cause, which is the token's own.
		code = http.StatusUnprocessableEntity
		msg = entity.ErrSlackConnectExpired.Error()
	} else if errors.Is(err, entity.ErrSlackConnectAccount) {
		code = http.StatusUnprocessableEntity
		msg = err.Error()
	} else if errors.Is(err, entity.ErrSlackConnectFailed) {
		// Without the cause, which is Slack's own.
		code = http.StatusBadGateway
		msg = entity.ErrSlackConnectFailed.Error()
	} else if errors.Is(err, entity.ErrFilesNotCopied) {
		// Without the cause, which is the storage's own.
		code = http.StatusConflict
		msg = entity.ErrFilesNotCopied.Error()
	} else if err.Error() == "rate limit exceeded" {
		code = http.StatusTooManyRequests
		msg = "rate limit exceeded"
	} else if dberr.Away(err) {
		code = http.StatusServiceUnavailable
		msg = MsgDatabaseAway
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
	case entity.ErrLaunchBusy, entity.ErrLaunchStillRunning:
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
