// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// errBadRequest is a request refused before any controller reads it.
var errBadRequest = fiber.ErrBadRequest

// teamErrorStatus is the answer to each way a team request is refused.
var teamErrorStatus = map[teamentity.TeamErrorKind]int{
	teamentity.TeamInvalid:   http.StatusUnprocessableEntity,
	teamentity.TeamForbidden: http.StatusForbidden,
	teamentity.TeamConflict:  http.StatusConflict,
	teamentity.TeamGone:      http.StatusGone,
	teamentity.TeamThrottled: http.StatusTooManyRequests,
}

// httpError is the body of a refused request.
type httpError struct {
	Error struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
		// Reason tells a screen one refusal from others with its status.
		Reason string `json:"reason,omitempty"`
	} `json:"error"`
}

// teamError answers a refused team request.
func teamError(c fiber.Ctx, err error) error {
	b, status := teamErrorBody(err)
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}

// teamErrorBody is the body and status a team error is answered with, as
// the server answers its own: a refusal with its status and message, a
// change made from a replaced version 409 with the team's version, a team
// or row the caller cannot see 404, and anything else 500 with a message
// that says nothing, logged.
func teamErrorBody(err error) ([]byte, int) {
	var rf *addon.Refusal
	if errors.As(err, &rf) {
		return errorBody(rf.Message, rf.Status, ""), rf.Status
	}
	var ve *teamentity.TeamVersionError
	if errors.As(err, &ve) {
		return FromTeamVersionErrorToHTTPResponse(ve), fiber.StatusConflict
	}
	var te *teamentity.TeamError
	isTeamError := errors.As(err, &te)
	reason := ""
	if isTeamError {
		reason = te.Reason
	}
	switch {
	case errors.Is(err, addon.ErrNotFound):
		return errorBody("not found", http.StatusNotFound, reason), http.StatusNotFound
	case isTeamError:
		status := teamErrorStatus[te.Kind]
		return errorBody(te.Message, status, reason), status
	}
	zlog.Error().Err(err).Msg("teams")
	return errorBody("internal server error", http.StatusInternalServerError, ""), http.StatusInternalServerError
}

// errorBody is the body of a refusal with message, code and reason.
func errorBody(message string, code int, reason string) []byte {
	e := httpError{}
	e.Error.Message, e.Error.Code, e.Error.Reason = message, code, reason
	b, _ := json.Marshal(e)
	return b
}
