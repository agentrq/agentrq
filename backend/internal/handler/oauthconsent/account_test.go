// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

func TestConsentNamesTheSelectedOrganization(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	if body := showPage(t, newTokens(), req).Body.String(); strings.Contains(body, "consent-organization") {
		t.Error("organization shown without one")
	}
	req.OrganizationName = "North & West"
	for _, account := range []string{req.PersonID, "second"} {
		req.AccountID = account
		body := showPage(t, newTokens(), req).Body.String()
		for _, want := range []string{`data-test="consent-organization">North &amp; West<`, `data-test="consent-account">ada@example.com<`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", account, want)
			}
		}
	}
	for _, name := range []string{"", "North\u202eWest", strings.Repeat("n", auth.DisplayNameMaxRunes+1)} {
		req.OrganizationName = name
		// Their own account needs no name, so one that cannot be shown is left out.
		req.AccountID = req.PersonID
		if body := showPage(t, newTokens(), req).Body.String(); strings.Contains(body, "consent-organization") {
			t.Errorf("%q is shown", name)
		}
		req.AccountID = "second"
		w := httptest.NewRecorder()
		Serve(w, authorizeGET(), newTokens(), req)
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "name=\"consent\"") {
			t.Errorf("consent for %q: %d", name, w.Code)
		}
	}
}
