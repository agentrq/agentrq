// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A block an add-on reads names it and its license; the server's own names
// none.
func TestAppConfigurationViews(t *testing.T) {
	notes := &entity.AppConfigurationAddOn{Name: "notes", License: "PolyForm Noncommercial License 1.0.0", LicenseURL: "https://polyformproject.org/licenses/noncommercial/1.0.0", LicenseEmail: "hi@example.com", LicenseSubject: "Commercial License for Notes Add-on"}
	list := FromAppConfigurationEntitiesToHTTPResponse([]entity.AppConfiguration{
		{Key: "smtp", Value: json.RawMessage(`{"host":"mail"}`), AppURL: "https://app.example", SignInURLs: []string{"https://app.example", "https://us.app.example"}, DefaultBaseURL: "https://us.app.example"},
		{Key: "notes", Value: json.RawMessage(`{"enabled":false}`), AddOn: notes},
	})
	want := `{"configurations":[{"key":"smtp","value":{"host":"mail"},"appUrl":"https://app.example","signInUrls":["https://app.example","https://us.app.example"],"defaultBaseUrl":"https://us.app.example"},{"key":"notes","value":{"enabled":false},"addon":{"name":"notes","license":"PolyForm Noncommercial License 1.0.0","licenseUrl":"https://polyformproject.org/licenses/noncommercial/1.0.0","licenseEmail":"hi@example.com","licenseSubject":"Commercial License for Notes Add-on"}}]}`
	if string(list) != want {
		t.Errorf("list = %s", list)
	}
	one := FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "quiet", Value: json.RawMessage(`{}`), AddOn: &entity.AppConfigurationAddOn{Name: "quiet", EnabledEnv: "AGENTRQ_QUIET", OffReason: "not licensed", TookOver: []string{"auth.google"}}})
	if string(one) != `{"key":"quiet","value":{},"addon":{"name":"quiet","enabledEnv":"AGENTRQ_QUIET","offReason":"not licensed","tookOver":["auth.google"]}}` {
		t.Errorf("one = %s", one)
	}
}

func TestAppConfigurationEnvIsSentOnlyWhereSet(t *testing.T) {
	got := string(FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "regions", Value: json.RawMessage(`{}`), Env: map[string]any{"current": "us"}}))
	if want := `{"key":"regions","value":{},"env":{"current":"us"}}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got := string(FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "smtp", Value: json.RawMessage(`{}`)})); got != `{"key":"smtp","value":{}}` {
		t.Fatalf("a block with none: %s", got)
	}
}
