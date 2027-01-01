// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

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

	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// auditLine runs serve with zlog captured, and returns its only audit line.
func auditLine(t *testing.T, serve func()) map[string]any {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	serve()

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
	if strings.Contains(buf.String(), "ada@example.com") {
		t.Errorf("the person's email reached the log:\n%s", buf.String())
	}
	return found[0]
}

func checkLine(t *testing.T, got, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (line %v)", k, got[k], v, got)
		}
	}
}

func TestTheDecisionIsAudited(t *testing.T) {
	for name, tc := range map[string]struct {
		post    func(http.Handler, *http.Request) *httptest.ResponseRecorder
		allowed bool
	}{
		"allow": {oauthconsenttest.Allow, true},
		"deny":  {oauthconsenttest.Deny, false},
	} {
		t.Run(name, func(t *testing.T) {
			var o outcome
			line := auditLine(t, func() { tc.post(handlerFor(newTokens(), newRequest(&o)), authorizeGET()) })
			checkLine(t, line, map[string]any{
				"action": "auth.oauth.consent.decide", "outcome": "success", "allowed": tc.allowed, "actor": "user", "request_source": "mcp",
				"user_id": "user-1", "client_id": "client-1", "resource": "ws1", "ip": "192.0.2.1",
			})
		})
	}
}

// The supervisor's consent is on CoreMCP, every other on a workspace's.
func TestTheSupervisorsConsentIsViaCoreMCP(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Resource = auth.SupervisorResource
	line := auditLine(t, func() { oauthconsenttest.Deny(handlerFor(newTokens(), req), authorizeGET()) })
	checkLine(t, line, map[string]any{"action": "auth.oauth.consent.decide", "request_source": "coremcp", "resource": "coremcp"})
}

func TestAForgedConsentIsAudited(t *testing.T) {
	var o outcome
	line := auditLine(t, func() {
		oauthconsenttest.Post(handlerFor(newTokens(), newRequest(&o)), authorizeGET(), url.Values{"consent": {"not-a-token"}, "decision": {DecisionAllow}})
	})
	checkLine(t, line, map[string]any{
		"action": "auth.oauth.consent.decide", "outcome": "failure", "reason": "invalid_consent_token", "actor": "user", "request_source": "mcp",
		"user_id": "user-1", "client_id": "client-1",
	})
}

// A decision is the person's, whichever account it allows the app into.
func TestAConsentOnAnotherAccountIsAuditedAsThePersons(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.AccountID = "account-2"
	req.OrganizationName = "Northwind"
	decided := auditLine(t, func() { oauthconsenttest.Deny(handlerFor(newTokens(), req), authorizeGET()) })
	forged := auditLine(t, func() {
		oauthconsenttest.Post(handlerFor(newTokens(), req), authorizeGET(), url.Values{"consent": {"forged"}, "decision": {DecisionAllow}})
	})
	for _, line := range []map[string]any{decided, forged} {
		if line["user_id"] != req.PersonID || line["account_id"] != req.AccountID {
			t.Errorf("audited as %v, want the person and the selected account", line["user_id"])
		}
	}
}
