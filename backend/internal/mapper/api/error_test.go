// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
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
	retry := time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC)
	body, status := FromErrorToHTTPResponse(&entity.AccountExportThrottled{Limit: 2, RetryAt: retry})
	var e httpError
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusTooManyRequests || e.Error.Code != http.StatusTooManyRequests || e.Error.Message != "Your data can be exported 2 times a day" ||
		e.Error.RetryAt == nil || !e.Error.RetryAt.Equal(retry) {
		t.Errorf("status %d, body %s; want 429 with the cap and when", status, body)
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

func TestFromErrorToHTTPResponse_SignUpsOff(t *testing.T) {
	if code, msg := FromErrorToStatus(entity.ErrSignUpsOff); code != http.StatusForbidden || msg != "this server takes no new accounts" {
		t.Fatalf("= %d %s", code, msg)
	}
}

func TestFromErrorToHTTPResponse_ARefusedAccountDeletion(t *testing.T) {
	body, status := FromErrorToHTTPResponse(fmt.Errorf("delete: %w", &entity.AccountDeletionError{Message: "type the sentence"}))
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(body), "type the sentence") {
		t.Errorf("answered %d %s, want 422 with the sentence", status, body)
	}
}

// The refusal says why, rather than an internal error: the person sees it.
func TestFromErrorToHTTPResponse_RootAccountEmail(t *testing.T) {
	body, code := FromErrorToHTTPResponse(fmt.Errorf("sign in: %w", entity.ErrRootAccountEmail))
	if code != http.StatusForbidden || !strings.Contains(string(body), "root access token") {
		t.Errorf("%d %s", code, body)
	}
}

func TestFromWaitingMessageToHTTPResponse(t *testing.T) {
	want := `{"error":{"message":"wait","code":503,"reason":"databaseAway"}}`
	if got := string(FromWaitingMessageToHTTPResponse("wait")); got != want {
		t.Errorf("got %s", got)
	}
}

// A change in an archived workspace is refused with the reason, not a 500.
func TestFromErrorToStatus_AnArchivedWorkspace(t *testing.T) {
	if code, msg := FromErrorToStatus(entity.ErrWorkspaceArchived); code != http.StatusConflict || msg != "workspace is archived and read-only" {
		t.Fatalf("= %d %q", code, msg)
	}
}

// A refused schedule is 400, with why it was refused.
func TestFromErrorToStatus_ARefusedSchedule(t *testing.T) {
	for _, err := range []error{schedule.ValidateCronSyntax("TZ="), schedule.ValidateCronGranularity("* * * * *"), schedule.ErrMissing} {
		if code, msg := FromErrorToStatus(fmt.Errorf("create: %w", err)); code != http.StatusBadRequest || msg != "create: "+err.Error() {
			t.Errorf("%v: %d %q, want 400 with its text", err, code, msg)
		}
	}
}

// One that found no turn, or another of the account's under way, says so. Never
// as a 503, which would have the web app stop all its calls.
func TestFromErrorToHTTPResponse_AnExportThatFoundNoTurn(t *testing.T) {
	for err, says := range map[error]string{
		errors.Join(entity.ErrAccountExportBusy, errors.New("secret")): "try again in a minute", entity.ErrAccountExportRunning: "being exported already",
	} {
		body, status := FromErrorToHTTPResponse(err)
		if status != http.StatusConflict || !strings.Contains(string(body), says) || strings.Contains(string(body), "secret") {
			t.Errorf("answered %d %s", status, body)
		}
	}
}
