// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package authzanswer

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

func TestAnswer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	workspace := authz.Object{Type: addon.ObjectWorkspace, ID: 1}
	for _, tc := range []struct {
		o    authz.Object
		err  error
		code int
		body string
	}{
		{authz.Object{}, authz.ErrForbidden, http.StatusForbidden, authz.ErrForbidden.Error()},
		{workspace, authz.ErrForbidden, http.StatusNotFound, "not found"},
		{workspace, authz.ErrUnavailable, http.StatusServiceUnavailable, authz.ErrUnavailable.Error()},
	} {
		w := httptest.NewRecorder()
		Answer(w, r, audit.RequestSourceAPI, "u", "u", "a:read", tc.o, tc.err)
		if w.Code != tc.code || w.Body.String() != tc.body+"\n" {
			t.Errorf("%v about %v: %d %s", tc.err, tc.o, w.Code, w.Body)
		}
	}
}
