// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A block an add-on reads names it and its licence; the server's own names
// none.
func TestAppConfigurationViews(t *testing.T) {
	notes := &entity.AppConfigurationAddOn{Name: "notes", License: "PolyForm Noncommercial License 1.0.0", LicenseURL: "https://polyformproject.org/licenses/noncommercial/1.0.0", LicenseEmail: "hi@example.com", LicenseSubject: "Commercial License for Notes Add-on"}
	list := FromAppConfigurationEntitiesToHTTPResponse([]entity.AppConfiguration{
		{Key: "smtp", Value: json.RawMessage(`{"host":"mail"}`)},
		{Key: "notes", Value: json.RawMessage(`{"enabled":false}`), AddOn: notes},
	})
	want := `{"configurations":[{"key":"smtp","value":{"host":"mail"}},{"key":"notes","value":{"enabled":false},"addon":{"name":"notes","license":"PolyForm Noncommercial License 1.0.0","licenseUrl":"https://polyformproject.org/licenses/noncommercial/1.0.0","licenseEmail":"hi@example.com","licenseSubject":"Commercial License for Notes Add-on"}}]}`
	if string(list) != want {
		t.Errorf("list = %s", list)
	}
	one := FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "quiet", Value: json.RawMessage(`{}`), AddOn: &entity.AppConfigurationAddOn{Name: "quiet"}})
	if string(one) != `{"key":"quiet","value":{},"addon":{"name":"quiet"}}` {
		t.Errorf("one = %s", one)
	}
}
