// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A refused launch answers with its own sentence, at the status the web
// launch form has always had for it.
func TestFromErrorToHTTPResponse_ARefusedLaunch(t *testing.T) {
	cases := []struct {
		kind error
		want int
	}{
		{entity.ErrLaunchInvalid, http.StatusUnprocessableEntity},
		{entity.ErrLaunchBusy, http.StatusConflict},
		{entity.ErrLaunchNoFolder, http.StatusPreconditionRequired},
		{entity.ErrLaunchUnavailable, http.StatusServiceUnavailable},
		{entity.ErrLaunchUnreachable, http.StatusBadGateway},
	}
	for _, tc := range cases {
		body, status := FromErrorToHTTPResponse(entity.NewLaunchError(tc.kind, "said to the person"))
		var e httpError
		if err := json.Unmarshal(body, &e); err != nil {
			t.Fatal(err)
		}
		if status != tc.want || e.Error.Code != tc.want || e.Error.Message != "said to the person" {
			t.Errorf("%v: status %d, body %s; want %d", tc.kind, status, body, tc.want)
		}
	}
}

// An export past the daily cap is 429 with the cap in the sentence.
func TestFromErrorToHTTPResponse_AnExportPastTheCap(t *testing.T) {
	body, status := FromErrorToHTTPResponse(&entity.AccountExportThrottled{Limit: 2})
	var e httpError
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusTooManyRequests || e.Error.Code != http.StatusTooManyRequests || e.Error.Message != "Your data can be exported 2 times a day" {
		t.Errorf("status %d, body %s; want 429 with the cap", status, body)
	}
}

// A trigger refused for what it names is 422, with the refusal.
func TestFromErrorToHTTPResponse_ARefusedTrigger(t *testing.T) {
	body, status := FromErrorToHTTPResponse(fmt.Errorf("create: %w", &entity.TriggerError{Message: "that box is full"}))
	var e httpError
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusUnprocessableEntity || e.Error.Message != "that box is full" {
		t.Errorf("status %d, body %s", status, body)
	}
}

func TestFromErrorToHTTPResponse_AFullLicense(t *testing.T) {
	body, code := FromErrorToHTTPResponse(fmt.Errorf("sign in: %w", entity.ErrLicenseUserLimit))
	if want := `{"error":{"message":"sign in: this server's license has no room for another account","code":403}}`; code != http.StatusForbidden || string(body) != want {
		t.Fatalf("= %d %s", code, body)
	}
}

// A team refusal a screen tells apart carries its reason; others carry none.
func TestFromErrorToHTTPResponse_ATeamRefusalsReason(t *testing.T) {
	body, code := FromErrorToHTTPResponse(&entity.TeamError{Kind: entity.TeamForbidden, Reason: entity.TeamLimitReason, Message: "full"})
	if want := `{"error":{"message":"full","code":403,"reason":"teamLimit"}}`; code != http.StatusForbidden || string(body) != want {
		t.Errorf("= %d %s, want 403 %s", code, body, want)
	}
	body, _ = FromErrorToHTTPResponse(&entity.TeamError{Kind: entity.TeamForbidden, Message: "another address"})
	if want := `{"error":{"message":"another address","code":403}}`; string(body) != want {
		t.Errorf("= %s, want %s", body, want)
	}
}
