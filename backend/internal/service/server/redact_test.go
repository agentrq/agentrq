// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

func TestRedactPath(t *testing.T) {
	for in, want := range map[string]string{
		"/secrets/request/ABC234":                "/secrets/request/:token",
		"/base/secrets/request/ABC234":           "/base/secrets/request/:token",
		"/api/v1/secret-requests/ABC234":         "/api/v1/secret-requests/:token",
		"/api/v1/secret-requests/ABC234/decline": "/api/v1/secret-requests/:token/decline",
		"/secrets/request/":                      "/secrets/request/",
		"/api/v1/secrets/s1":                     "/api/v1/secrets/s1",
		"/api/v1/workspaces/w1/tasks":            "/api/v1/workspaces/w1/tasks",
	} {
		if got := RedactPath(in); got != want {
			t.Errorf("RedactPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// The access log names a secret request's path without its token.
func TestServeHTTPLogsNoToken(t *testing.T) {
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(zerolog.SyncWriter(&buf))
	t.Cleanup(func() { zlog.Logger = old })

	s, _ := New(Params{Router: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})})
	for _, p := range []string{"/secrets/request/TOKEN234XYZ", "/api/v1/secret-requests/TOKEN234XYZ/decline"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Host = "localhost"
		s.(http.Handler).ServeHTTP(httptest.NewRecorder(), req)
	}
	logged := buf.String()
	if strings.Contains(logged, "TOKEN234XYZ") {
		t.Fatalf("the token was logged: %s", logged)
	}
	if !strings.Contains(logged, `"path":"/api/v1/secret-requests/:token/decline"`) {
		t.Fatalf("the path was not logged: %s", logged)
	}
}
