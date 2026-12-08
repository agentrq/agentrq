// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

func TestFromHookCatalogEntityToHTTPResponse(t *testing.T) {
	got := string(FromHookCatalogEntityToHTTPResponse(entity.HookCatalog{Enabled: true, Reachable: true, Entries: []entity.HookCatalogEntry{{
		Name: "pagerduty", Version: "1.0.0", Description: "Incidents.", Group: "software", Category: "developer-tools", Icon: "data:x",
		Inputs:  []entity.HookInput{{Name: "secret", Label: "Secret", Type: "string", Secret: true, FromProvider: true, Required: true}},
		Events:  []entity.HookEvent{{Name: "incident.triggered", Description: "Triggered"}},
		Setup:   &entity.HookSetup{Vendor: "PagerDuty", Docs: "https://d", Steps: []entity.HookSetupStep{{Text: "Tick.", Events: []string{"a"}, Input: "secret", Template: "{}", Language: "json"}}},
		DocsURL: "https://g", ReleaseTag: "pagerduty-v1.0.0", ReleaseURL: "https://r",
		Installed: &entity.HookInstalled{HookID: 7, Version: "0.9.0", FromCatalog: true},
	}}}))
	want := `{"enabled":true,"reachable":true,"hooks":[{"name":"pagerduty","version":"1.0.0","description":"Incidents.","group":"software",` +
		`"category":"developer-tools","icon":"data:x","inputs":[{"name":"secret","label":"Secret","type":"string","secret":true,"fromProvider":true,"required":true}],` +
		`"events":[{"name":"incident.triggered","description":"Triggered"}],` +
		`"setup":{"vendor":"PagerDuty","docs":"https://d","steps":[{"text":"Tick.","events":["a"],"input":"secret","template":"{}","language":"json"}]},` +
		`"docsUrl":"https://g","release":{"tag":"pagerduty-v1.0.0","url":"https://r"},"installed":{"hookId":"` + monoflake.ID(7).String() + `","version":"0.9.0","builtIn":false,"fromCatalog":true}}]}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := string(FromHookCatalogEntityToHTTPResponse(entity.HookCatalog{})); got != `{"enabled":false,"reachable":false,"hooks":[]}` {
		t.Errorf("off = %s", got)
	}
}
