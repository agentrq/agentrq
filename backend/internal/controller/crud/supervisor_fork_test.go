// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

// The supervisor is forked as any workspace is.
func TestForkWorkspace_ForksTheSupervisor(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	parent := parentWorkspace()
	parent.Name = model.SupervisorWorkspaceName
	env.repo.EXPECT().GetWorkspace(gomock.Any(), fkParent, testUserID).Return(parent, nil)
	env.idgen.EXPECT().NextID().Return(fkFork)
	env.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, m model.Workspace) (model.Workspace, error) { return m, nil })
	res, err := env.controller.ForkWorkspace(context.Background(), entity.ForkWorkspaceRequest{UserID: testUserIDStr, WorkspaceID: fkParent})
	if err != nil {
		t.Fatal(err)
	}
	if w := res.Workspace; w.Name != "supervisor-fork" || w.ForkOfID != fkParent || w.IsSupervisor() {
		t.Errorf("the fork is %+v, want supervisor-fork of %d", w, fkParent)
	}
}

// The account's supervisor is the workspace itself, never a fork that took its
// name, though the newest is listed first.
func TestEnsureSupervisorWorkspace_IsNeverAFork(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, gomock.Any()).Return([]model.Workspace{
		{ID: 30, Name: "supervisor", ForkOfID: 8}, {ID: 9, Name: "supervisor"}, {ID: 8, Name: "app"},
	}, nil)
	res, err := e.controller.EnsureSupervisorWorkspace(context.Background(), entity.EnsureSupervisorWorkspaceRequest{UserID: testUserIDStr})
	if err != nil || res.Workspace.ID != 9 {
		t.Errorf("the supervisor is %+v, %v; want workspace 9", res, err)
	}
}

// What a supervisor's fork writes is put down to the fork its token names, with
// no lookup of the account's supervisor.
func TestSupervisorWrites_OfAForkArePutDownToTheFork(t *testing.T) {
	c := &controller{}
	for by, want := range map[bool]int64{true: fkFork, false: 0} {
		ctx, id, err := c.asSupervisor(entity.WithCallingSupervisor(context.Background(), fkFork), by, testUserID)
		if err != nil || id != want || entity.GetAgentWorkspace(ctx) != want {
			t.Errorf("bySupervisor %v: %d, %v; want %d", by, id, err, want)
		}
	}
}

func TestIsSupervisorWorkspace_AsksForTheUser(t *testing.T) {
	e := newTestController(t)
	boom := errors.New("database unavailable")
	e.repo.EXPECT().IsSupervisorWorkspace(gomock.Any(), fkFork, testUserID).Return(true, nil)
	e.repo.EXPECT().IsSupervisorWorkspace(gomock.Any(), fkParent, testUserID).Return(false, boom)
	if ok, err := e.controller.IsSupervisorWorkspace(context.Background(), fkFork, testUserIDStr); !ok || err != nil {
		t.Errorf("the fork: %v, %v", ok, err)
	}
	if ok, err := e.controller.IsSupervisorWorkspace(context.Background(), fkParent, testUserIDStr); ok || !errors.Is(err, boom) {
		t.Errorf("a failed lookup: %v, %v", ok, err)
	}
}
