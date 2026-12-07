// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

const testWorkspaceID int64 = 42

// The allowlist is the security boundary for the ingest route, so it is
// spelled out here in full: a name added to the switch without a line here is
// a name nobody decided to accept.
var clientReportable = map[string]entity.Action{
	"local_ai_title_generate":     entity.ActionLocalAITitleGenerate,
	"local_ai_recording_end":      entity.ActionLocalAIRecordingEnd,
	"ui_shortcut_use":             entity.ActionUIShortcutUse,
	"ui_search":                   entity.ActionUISearch,
	"ui_search_open":              entity.ActionUISearchOpen,
	"ui_copy_link":                entity.ActionUICopyLink,
	"ui_copy_markdown":            entity.ActionUICopyMarkdown,
	"ui_trajectory_view":          entity.ActionUITrajectoryView,
	"ui_copy_code":                entity.ActionUICopyCode,
	"ui_dictation_end":            entity.ActionUIDictationEnd,
	"ui_spin_up":                  entity.ActionUISpinUp,
	"ui_side_panel_open":          entity.ActionUISidePanelOpen,
	"ui_side_panel_link":          entity.ActionUISidePanelLink,
	"ui_message_react":            entity.ActionUIMessageReact,
	"ui_acp_agent_pick":           entity.ActionUIAcpAgentPick,
	"ui_plan_comment":             entity.ActionUIPlanComment,
	"ui_task_link_open":           entity.ActionUITaskLinkOpen,
	"ui_overview_task_open":       entity.ActionUIOverviewTaskOpen,
	"ui_preset_insert":            entity.ActionUIPresetInsert,
	"ui_autoscroll_pause":         entity.ActionUIAutoscrollPause,
	"ui_selection_quote":          entity.ActionUISelectionQuote,
	"ui_selection_copy":           entity.ActionUISelectionCopy,
	"ui_session_restart":          entity.ActionUISessionRestart,
	"ui_tool_activity_inspect":    entity.ActionUIToolActivityInspect,
	"ui_tool_activity_visibility": entity.ActionUIToolActivityVisibility,
	"ui_issue_report":             entity.ActionUIIssueReport,
}

func TestClientReportableActionAllowsOnlyTheNamedActions(t *testing.T) {
	for name, want := range clientReportable {
		got, ok := entity.ClientReportableAction(name)
		if !ok || got != want {
			t.Errorf("%s: got (%v, %v), want (%v, true)", name, got, ok, want)
		}
	}

	// A client that could name any action could mint the events the backend
	// emits for real work, so everything outside the allowlist must be refused
	// — including actions that genuinely exist.
	for _, name := range []string{
		"task_create",
		"message_create",
		"mcp_tool_call",
		"event_published",
		"user_create",
		"",
		"unknown",
		"LOCAL_AI_TITLE_GENERATE",
		"UI_SEARCH",
		"ui_",
		"task_allow_all_commands_toggle",
		// Machines and the agents run on them. Every one is emitted by the
		// backend right after it does the work, so a browser has no business
		// claiming any of them — a client that could would be able to invent
		// enrolments and agent runs that never happened.
		"machine_add",
		"machine_remove",
		"machine_disable",
		"machine_enable",
		"machine_session_create",
		"machine_session_open",
		"machine_session_close",
		"machine_session_kill",
		"machine_session_resume",
		"machine_session_refuse",
		"machine_terminal_open",
		"machine_terminal_close",
		"machine_enrol_code_create",
		// Skills: the server observes every import, read and search itself.
		"skill_import",
		"skill_view",
		"skill_search",
		// Site shares: the server sees every announce and withdraw itself.
		"site_share",
		"site_unshare",
		// Native ACP: the server sees every connection and turn itself.
		"acp_v1_connect",
		"acp_v1_turn",
		// Sessions: the server issues and clears every one itself.
		"user_signin",
		"user_signout",
		// Presets: the server sees every save and removal itself.
		"preset_create",
		"preset_delete",
		// Cards: the server validates and stores every one itself.
		"a2ui_reply",
		// A click on a card is checked and stored by the server.
		"a2ui_action",
		// An update to a card is merged and stored by the server.
		"a2ui_update",
		// A card posted to Slack is posted by the server.
		"a2ui_slack",
		// A card that came as an embedded resource is stored by the server.
		"a2ui_resource",
		// A card that draws a chart is stored by the server.
		"a2ui_chart",
		// A card that draws a progress bar is stored by the server.
		"a2ui_progress",
	} {
		if _, ok := entity.ClientReportableAction(name); ok {
			t.Errorf("%q must not be client-reportable", name)
		}
	}
}

// Every client-reportable action has to stringify back to the name it was
// reported under, or it lands in telemetry as "unknown" and the counts cannot
// be told apart when they are read back.
func TestClientReportableActionsStringify(t *testing.T) {
	for name, action := range clientReportable {
		if got := action.String(); got != name {
			t.Errorf("%v: got %q, want %q", action, got, name)
		}
	}
}

// Distinct values, because they are stored as the action column: two actions
// sharing a number would be indistinguishable rows forever after.
func TestClientReportableActionsAreDistinct(t *testing.T) {
	seen := map[entity.Action]string{}
	for name, action := range clientReportable {
		if other, clash := seen[action]; clash {
			t.Errorf("%s and %s are both %v", name, other, action)
		}
		seen[action] = name
	}
}

type stubLimiter struct{ allowed int }

func (s *stubLimiter) AllowWorkspace(int64) bool   { return true }
func (s *stubLimiter) AllowTask(int64) bool        { return true }
func (s *stubLimiter) AllowMessage(int64) bool     { return true }
func (s *stubLimiter) AllowSkillImport(int64) bool { return s.allowed > 0 }
func (s *stubLimiter) AllowProject(int64) bool     { return s.allowed > 0 }
func (s *stubLimiter) AllowIssue(int64) bool       { return s.allowed > 0 }
func (s *stubLimiter) AllowTelemetry(int64) bool {
	if s.allowed <= 0 {
		return false
	}
	s.allowed--
	return true
}

type telemetryEnv struct {
	controller *controller
	repo       *mock_repo.MockRepository
	pubsub     *mock_pubsub.MockService
	limiter    *stubLimiter
}

func newTelemetryController(t *testing.T, allowed int) *telemetryEnv {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	psSvc := mock_pubsub.NewMockService(ctrl)
	lim := &stubLimiter{allowed: allowed}

	return &telemetryEnv{
		controller: &controller{
			repository: repo,
			pubsub:     psSvc,
			idgen:      mock_idgen.NewMockService(ctrl),
			limiter:    lim,
		},
		repo:    repo,
		pubsub:  psSvc,
		limiter: lim,
	}
}

func telemetryRequest(action entity.Action) entity.RecordTelemetryRequest {
	return entity.RecordTelemetryRequest{
		Action:      action,
		WorkspaceID: testWorkspaceID,
		UserID:      testUserIDStr,
	}
}

func TestRecordTelemetryPublishesTheActionScopedToUserAndWorkspace(t *testing.T) {
	env := newTelemetryController(t, 1)
	env.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), testWorkspaceID, testUserID).Return(true, nil)

	var published entity.CRUDEvent
	env.pubsub.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
			if req.PubSubID != entity.PubSubTopicCRUD {
				t.Errorf("expected the CRUD topic, got %d", req.PubSubID)
			}
			published, _ = req.Event.(entity.CRUDEvent)
			return &pubsub.PublishResponse{}, nil
		})

	if err := env.controller.RecordTelemetry(context.Background(), telemetryRequest(entity.ActionLocalAIRecordingEnd)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if published.Action != entity.ActionLocalAIRecordingEnd {
		t.Errorf("action: got %v", published.Action)
	}
	// The whole point of the metric is that it can be attributed, so both
	// scopes have to survive to the event.
	if published.WorkspaceID != testWorkspaceID {
		t.Errorf("workspaceID: got %d, want %d", published.WorkspaceID, testWorkspaceID)
	}
	if published.UserID != testUserID {
		t.Errorf("userID: got %d, want %d", published.UserID, testUserID)
	}
	// A person clicked a button; recording it as agent activity would put it
	// in the wrong half of every actor breakdown.
	if published.Actor != entity.ActorHuman {
		t.Errorf("actor: got %v, want human", published.Actor)
	}
}

// Without this a caller could attribute its own clicks to a workspace it does
// not own, corrupting that workspace's metrics.
func TestRecordTelemetryRefusesAWorkspaceTheUserDoesNotOwn(t *testing.T) {
	env := newTelemetryController(t, 1)
	env.repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), testWorkspaceID, testUserID).Return(false, nil)
	// No Publish expectation: reaching pubsub would fail the mock controller.

	err := env.controller.RecordTelemetry(context.Background(), telemetryRequest(entity.ActionLocalAITitleGenerate))
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

// The limiter is consulted before the workspace lookup, so a flood costs no
// database work and cannot be used to probe which workspaces exist.
func TestRecordTelemetryRateLimitsBeforeTouchingTheWorkspace(t *testing.T) {
	env := newTelemetryController(t, 0)
	// No CheckWorkspaceAccess or Publish expectations: either call would fail.

	err := env.controller.RecordTelemetry(context.Background(), telemetryRequest(entity.ActionLocalAITitleGenerate))
	if err == nil || err.Error() != "rate limit exceeded" {
		t.Fatalf("expected a rate limit error, got %v", err)
	}
}

func TestRecordTelemetryRejectsMissingIdentifiers(t *testing.T) {
	// Both cases return before the limiter, so no repo or pubsub calls happen.
	env := newTelemetryController(t, 5)

	if err := env.controller.RecordTelemetry(context.Background(), entity.RecordTelemetryRequest{
		Action: entity.ActionLocalAITitleGenerate,
		UserID: testUserIDStr,
	}); err == nil {
		t.Error("expected an error when workspaceID is zero")
	}

	if err := env.controller.RecordTelemetry(context.Background(), entity.RecordTelemetryRequest{
		Action:      entity.ActionLocalAITitleGenerate,
		WorkspaceID: testWorkspaceID,
	}); err == nil {
		t.Error("expected an error when userID is empty")
	}
}
