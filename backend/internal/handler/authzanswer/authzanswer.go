// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package authzanswer answers over HTTP a request the access check did not say yes
// to, on the doors the REST middleware does not see.
package authzanswer

import (
	"errors"
	"net/http"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// Answer answers a request authz's Allow did not say yes to: for a no its
// audit line, and NotFound about an object or a 403 about none; else a 503.
func Answer(w http.ResponseWriter, r *http.Request, source, userID, accountID, scope string, o authz.Object, err error) {
	if errors.Is(err, authz.ErrForbidden) {
		authz.Refused(r, source, userID, accountID, scope, o)
		if o.Type != "" {
			NotFound(w)
			return
		}
		http.Error(w, authz.ErrForbidden.Error(), http.StatusForbidden)
		return
	}
	zlog.Error().Err(err).Str("scope", scope).Msg("the add-on that decides what a person may do did not answer")
	http.Error(w, authz.ErrUnavailable.Error(), http.StatusServiceUnavailable)
}

// NotFound answers, on the doors Answer does, for an object that is not there
// and for one the add-on refuses alike.
func NotFound(w http.ResponseWriter) {
	http.Error(w, "not found", http.StatusNotFound)
}
