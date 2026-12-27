// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strings"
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
	one := FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "quiet", Value: json.RawMessage(`{}`), AddOn: &entity.AppConfigurationAddOn{Name: "quiet", EnabledEnv: "AGENTRQ_QUIET", OffReason: "not licensed"}})
	if string(one) != `{"key":"quiet","value":{},"addon":{"name":"quiet","enabledEnv":"AGENTRQ_QUIET","offReason":"not licensed"}}` {
		t.Errorf("one = %s", one)
	}
}

// An add-on's block names the setting of its own license key, and says that
// the server's license covers the add-on only when it does.
func TestTheLicenseSettingOfAnAddOnIsNamed(t *testing.T) {
	for want, licensed := range map[string]bool{
		`{"key":"notes","value":{},"addon":{"name":"notes","licenseField":"licenseKey","serverLicensed":true}}`: true,
		`{"key":"notes","value":{},"addon":{"name":"notes","licenseField":"licenseKey"}}`:                       false,
	} {
		got := string(FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "notes", Value: json.RawMessage(`{}`),
			AddOn: &entity.AppConfigurationAddOn{Name: "notes", LicenseField: "licenseKey", ServerLicensed: licensed}}))
		if got != want {
			t.Errorf("sent %s, want %s", got, want)
		}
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

// Which settings wait for a restart: none is said as none, and nothing where
// the server does not know.
func TestWhatWaitsForARestartIsNamed(t *testing.T) {
	for want, names := range map[string][]string{
		`{"key":"smtp","value":{},"waitsForRestart":["host","relay.port"]}`: {"host", "relay.port"},
		`{"key":"smtp","value":{},"waitsForRestart":[]}`:                    {},
		`{"key":"smtp","value":{}}`:                                         nil,
	} {
		if got := string(FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "smtp", Value: json.RawMessage(`{}`), WaitsForRestart: names})); got != want {
			t.Errorf("sent %s, want %s", got, want)
		}
	}
}

// The page is told which secrets the server made anew by their settings'
// names, and nothing where there are none.
func TestSecretsRenewedAreNamed(t *testing.T) {
	got := string(FromAppConfigurationEntitiesToHTTPResponse([]entity.AppConfiguration{
		{Key: "auth", Value: []byte(`{}`), SecretsRenewed: []string{"apiJwtSecret"}}, {Key: "smtp", Value: []byte(`{}`)},
	}))
	if strings.Count(got, "secretsRenewed") != 1 || !strings.Contains(got, `"secretsRenewed":["apiJwtSecret"]`) {
		t.Errorf("sent %s", got)
	}
}
