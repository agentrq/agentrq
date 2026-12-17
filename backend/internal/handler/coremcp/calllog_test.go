// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// A browser that opens the URL sends its session cookie: neither it nor the
// bearer token may reach the log.
func TestCallLogLeavesCredentialsOut(t *testing.T) {
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })

	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	r.Header.Set("Cookie", "at=cookie-secret")
	r.Header.Set("Authorization", "Bearer bearer-secret")
	r.Header.Set("Accept", "application/json")
	(&handler{tokenSvc: auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})}).streamableHandler().ServeHTTP(httptest.NewRecorder(), r)

	log := buf.String()
	if strings.Contains(log, "cookie-secret") || strings.Contains(log, "bearer-secret") {
		t.Errorf("the log holds a credential: %s", log)
	}
	if !strings.Contains(log, `"h_accept":"application/json"`) {
		t.Errorf("the log lost the other headers: %s", log)
	}
}
