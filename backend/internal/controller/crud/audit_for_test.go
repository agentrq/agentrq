// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// auditLog captures the audit lines written while a test runs.
type auditLog struct{ buf bytes.Buffer }

func captureAudit(t *testing.T) *auditLog {
	t.Helper()
	l := &auditLog{}
	old := log.Logger
	log.Logger = zerolog.New(&l.buf)
	t.Cleanup(func() { log.Logger = old })
	return l
}

// only is the one audit line written, which must be of action a and carry
// every field of want.
func (l *auditLog) only(t *testing.T, a audit.Action, want map[string]any) {
	t.Helper()
	var lines []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m["audit"] == float64(1) {
			lines = append(lines, m)
		}
	}
	l.buf.Reset()
	if len(lines) != 1 {
		t.Fatalf("wrote %d audit lines, want one %s: %v", len(lines), a, lines)
	}
	got := lines[0]
	if got["action"] != string(a) || got["outcome"] != "success" {
		t.Errorf("wrote %v, want a %s success", got, a)
	}
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s is %v, want %v", a, k, got[k], v)
		}
	}
}

// userCtx is a person's request through the REST API.
func userCtx(userID string) context.Context {
	return audit.ContextWithClient(context.Background(), audit.Client{
		Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: userID, IP: "203.0.113.7",
	})
}

func byUser(userID string, more map[string]any) map[string]any {
	out := map[string]any{"actor": audit.ActorUser, "request_source": audit.RequestSourceAPI, "user_id": userID, "ip": "203.0.113.7"}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func TestAudit_Workspaces(t *testing.T) {
	returnIt := func(_ context.Context, w model.Workspace) (model.Workspace, error) { return w, nil }

	t.Run("create", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.idgen.EXPECT().NextID().Return(int64(77))
		e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(returnIt)
		if _, err := e.controller.CreateWorkspace(userCtx(testUserIDStr), entity.CreateWorkspaceRequest{
			UserID: testUserIDStr, Workspace: entity.Workspace{Name: "secret name"},
		}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.WorkspaceCreate, byUser(testUserIDStr, map[string]any{"workspace_id": b62(77), "name": nil}))
	})

	t.Run("update", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(returnIt)
		e.repo.EXPECT().ListForks(gomock.Any(), int64(1), testUserID).Return(nil, nil)
		if _, err := e.controller.UpdateWorkspace(userCtx(testUserIDStr), entity.UpdateWorkspaceRequest{
			UserID: testUserIDStr, Workspace: entity.Workspace{ID: 1, Name: "renamed"},
		}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.WorkspaceUpdate, byUser(testUserIDStr, map[string]any{"workspace_id": b62(1), "allow_all": nil}))
	})

	// Its default for running commands without asking, when it changed.
	t.Run("update, allow-all switched on", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(returnIt)
		e.repo.EXPECT().ListForks(gomock.Any(), int64(1), testUserID).Return(nil, nil)
		if _, err := e.controller.UpdateWorkspace(userCtx(testUserIDStr), entity.UpdateWorkspaceRequest{
			UserID: testUserIDStr, Workspace: entity.Workspace{ID: 1, Name: "ws", AllowAllCommands: true},
		}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.WorkspaceUpdate, byUser(testUserIDStr, map[string]any{"workspace_id": b62(1), "allow_all": true}))
	})

	t.Run("fork", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.idgen.EXPECT().NextID().Return(int64(78))
		e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(returnIt)
		if _, err := e.controller.ForkWorkspace(userCtx(testUserIDStr), entity.ForkWorkspaceRequest{UserID: testUserIDStr, WorkspaceID: 1}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.WorkspaceFork, byUser(testUserIDStr, map[string]any{"workspace_id": b62(78), "parent_workspace_id": b62(1)}))
	})

	// No client: made at signup, or for the Pano's chat by the server itself.
	// The account is named all the same.
	t.Run("supervisor, created with no client", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return(nil, nil)
		e.idgen.EXPECT().NextID().Return(int64(79))
		e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(returnIt)
		if _, err := e.controller.EnsureSupervisorWorkspace(context.Background(), entity.EnsureSupervisorWorkspaceRequest{UserID: testUserIDStr}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.SupervisorWorkspaceCreate, map[string]any{"user_id": b62(testUserID), "workspace_id": b62(79)})
	})
}

func TestAudit_Presets(t *testing.T) {
	t.Run("create, in a fork", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		expectPresetAccess(e, presetFork)
		e.repo.EXPECT().ListPresets(gomock.Any(), testUserID, presetWorkspace).Return(nil, nil)
		e.idgen.EXPECT().NextID().Return(int64(900))
		e.repo.EXPECT().CreatePreset(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p model.Preset) (model.Preset, error) { return p, nil })
		if _, err := e.controller.CreatePreset(userCtx(testUserIDStr), entity.CreatePresetRequest{
			WorkspaceID: presetFork, UserID: testUserIDStr, Name: "deploy", Body: "the body",
		}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.PresetCreate, byUser(testUserIDStr, map[string]any{"workspace_id": b62(presetFork), "preset_id": b62(900), "name": nil}))
	})

	t.Run("create, the account's own", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().ListPresets(gomock.Any(), testUserID, int64(0)).Return(nil, nil)
		e.idgen.EXPECT().NextID().Return(int64(901))
		e.repo.EXPECT().CreatePreset(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p model.Preset) (model.Preset, error) { return p, nil })
		if _, err := e.controller.CreatePreset(userCtx(testUserIDStr), entity.CreatePresetRequest{UserID: testUserIDStr, Name: "deploy", Body: "the body"}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.PresetCreate, byUser(testUserIDStr, map[string]any{"workspace_id": nil, "preset_id": b62(901)}))
	})

	t.Run("update", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		expectPresetAccess(e, presetWorkspace)
		e.repo.EXPECT().UpdatePreset(gomock.Any(), testUserID, presetWorkspace, "deploy", gomock.Any()).Return(storedPreset("deploy", "new"), nil)
		if _, err := e.controller.UpdatePreset(userCtx(testUserIDStr), entity.UpdatePresetRequest{
			WorkspaceID: presetWorkspace, UserID: testUserIDStr, Name: "deploy", Body: "new",
		}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.PresetUpdate, byUser(testUserIDStr, map[string]any{"workspace_id": b62(presetWorkspace), "preset_id": b62(900)}))
	})

	t.Run("delete", func(t *testing.T) {
		l := captureAudit(t)
		e := newMachineTelemetryEnv(t)
		expectPresetAccess(e, presetWorkspace)
		e.repo.EXPECT().DeletePreset(gomock.Any(), testUserID, presetWorkspace, "deploy").Return(nil)
		if err := e.controller.DeletePreset(userCtx(testUserIDStr), entity.DeletePresetRequest{WorkspaceID: presetWorkspace, UserID: testUserIDStr, Name: "deploy"}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.PresetDelete, byUser(testUserIDStr, map[string]any{"workspace_id": b62(presetWorkspace), "preset_id": nil}))
	})
}

func TestAudit_GitSync(t *testing.T) {
	l := captureAudit(t)
	e := newGitSyncEnv(t)
	e.ctx = userCtx(skUserStr)

	if _, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "github", Repo: "acme/notes"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.GitSyncSave, byUser(skUserStr, map[string]any{"workspace_id": b62(skWS), "provider": "github", "repo": nil}))
	if err := e.c.DeleteGitSync(e.ctx, e.syncReq()); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.GitSyncDelete, byUser(skUserStr, map[string]any{"workspace_id": b62(skWS)}))

	if _, err := e.c.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, "acme/skills")); err != nil {
		t.Fatal(err)
	}
	team := map[string]any{"team_id": b62(tkTeam), "team_workspace_id": b62(tkBackend)}
	l.only(t, audit.TeamGitSyncSave, byUser(skUserStr, map[string]any{"team_id": team["team_id"], "team_workspace_id": team["team_workspace_id"], "provider": "github"}))
	if _, err := e.c.DeleteTeamGitSync(e.ctx, teamSyncReq(skUser, 2)); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.TeamGitSyncDelete, byUser(skUserStr, team))
}

func TestAudit_AccountSettings(t *testing.T) {
	l := captureAudit(t)
	e := newMachineTelemetryEnv(t)
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().SaveAccountSetting(gomock.Any(), gomock.Any()).Return(nil)
	if _, err := e.controller.UpdateAccountSettings(userCtx(testUserIDStr), displayUpdate(entity.TimeFormat24h)); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AccountSettingsUpdate, byUser(testUserIDStr, map[string]any{"groups": []any{displayGroup}}))
}

func TestAudit_MachineSettings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit *int
		want  any
	}{
		{"with a cap", intPtr(3), float64(3)},
		{"with none", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := captureAudit(t)
			e := newMachineTelemetryEnv(t)
			e.repo.EXPECT().GetMachine(gomock.Any(), int64(9), testUserID).Return(model.Machine{ID: 9, UserID: testUserID, Enabled: true}, nil)
			e.repo.EXPECT().UpdateMachine(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Machine) (model.Machine, error) { return m, nil })
			if _, err := e.controller.UpdateMachine(userCtx(testUserIDStr), entity.UpdateMachineRequest{
				UserID: testUserIDStr, MachineID: b62(9), Name: strPtr("kitchen pi"), SetMaxSessions: true, MaxSessions: tc.limit,
			}); err != nil {
				t.Fatal(err)
			}
			l.only(t, audit.MachineSettingsUpdate, byUser(testUserIDStr, map[string]any{
				"machine_id": b62(9), "enabled": true, "renamed": true, "max_sessions": tc.want, "name": nil,
			}))
		})
	}
}
