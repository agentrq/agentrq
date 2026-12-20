// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// tokenAudit posts form to the token endpoint with zlog captured, and
// returns the one audit line it wrote.
func tokenAudit(t *testing.T, mux *http.ServeMux, form url.Values) map[string]any {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)

	req := httptest.NewRequest(http.MethodPost, "/mcp/workspace/oauth2/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mux.ServeHTTP(httptest.NewRecorder(), req)

	var found []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var line map[string]any
		if json.Unmarshal([]byte(l), &line) == nil && line["audit"] == float64(1) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d audit lines, want 1:\n%s", len(found), buf.String())
	}
	if code := form.Get("code"); code != "" && strings.Contains(buf.String(), code) {
		t.Errorf("the code reached the log:\n%s", buf.String())
	}
	return found[0]
}

func TestTheTokenEndpointIsAudited(t *testing.T) {
	mux := pkceRouter()
	code, w := workspaceCode(t, mux, pkceChallenge, "S256")
	if code == "" {
		t.Fatalf("no code: %d %s", w.Code, w.Body.String())
	}
	redeem := func(verifier string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}}
	}

	for _, tc := range []struct {
		name string
		form url.Values
		want map[string]any
	}{
		{"an unknown grant type", url.Values{"grant_type": {"password<script>"}},
			map[string]any{"outcome": "failure", "reason": "unsupported_grant_type", "grant_type": nil}},
		{"a token that is not one", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"junk"}},
			map[string]any{"outcome": "failure", "reason": "invalid_token", "grant_type": "refresh_token"}},
		{"the wrong verifier", redeem(strings.Repeat("a", 43)),
			map[string]any{"outcome": "failure", "reason": "pkce_mismatch", "grant_type": "authorization_code"}},
		{"its verifier", redeem(pkceVerifier),
			map[string]any{"outcome": "success", "grant_type": "authorization_code", "workspace_id": mockWorkspace}},
		{"the code again", redeem(pkceVerifier),
			map[string]any{"outcome": "failure", "reason": "code_reused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := tokenAudit(t, mux, tc.form)
			if line["action"] != "auth.oauth.token.issue" || line["actor"] != "agent" || line["request_source"] != "mcp" {
				t.Errorf("line %v, want an oauth.token by an agent via mcp", line)
			}
			for k, v := range tc.want {
				if line[k] != v {
					t.Errorf("%s = %v, want %v (line %v)", k, line[k], v, line)
				}
			}
		})
	}
}
