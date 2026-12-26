// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
)

// The repository writes only what it is told changed, so each controller has to
// name exactly that: a name too many puts back what somebody else changed.

func TestChangedSettingsNamesOnlyWhatDiffers(t *testing.T) {
	before := model.Workspace{
		Name: "a", AllowAllCommands: true,
		AutoAllowedTools:     datatypes.JSON(`["Bash"]`),
		NotificationSettings: datatypes.JSON(`{"taskCreated":true}`),
	}
	same := before
	// The same settings, written another way: Postgres reorders and pads
	// JSON, and a key left out reads as false.
	same.AutoAllowedTools = datatypes.JSON(`[ "Bash" ]`)
	same.NotificationSettings = datatypes.JSON(`{"taskCreated": true, "taskCompleted": false}`)
	if got := changedSettings(before, same); len(got) != 0 {
		t.Errorf("changed = %v, want nothing", got)
	}

	all := model.Workspace{
		Name: "b", Description: "d", ClearContextDefault: true, SelfLearningLoopNote: "n", InputSendDelaySeconds: 5,
		WorkingDirectory: "/tmp", Icon: "i",
	}
	want := []string{"Name", "Description", "AllowAllCommands", "ClearContextDefault", "SelfLearningLoopNote",
		"InputSendDelaySeconds", "WorkingDirectory", "NotificationSettings", "AutoAllowedTools", "Icon"}
	if got := changedSettings(before, all); !slices.Equal(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
}

func TestChangedTriggerNamesOnlyWhatDiffers(t *testing.T) {
	stored := model.EventTrigger{WorkspaceID: 1, Title: "t", Body: "b", Assignee: "agent", EmitEventID: 9}
	if got := changedTrigger(stored, stored); len(got) != 0 {
		t.Errorf("changed = %v, want nothing", got)
	}
	// Where it makes its work is written whole.
	moved := stored
	moved.WorkspaceID, moved.TargetKind, moved.TargetID = 0, "box", 3
	if got, want := changedTrigger(stored, moved), []string{"WorkspaceID", "TargetKind", "TargetID", "Assignee", "CronSchedule", "AllowAllCommands"}; !slices.Equal(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
	// A move to a target clears how it ran there, whatever was read: another
	// edit may have turned it on since.
	gone := stored
	gone.WorkspaceID, gone.TargetKind, gone.TargetID, gone.Assignee = 0, "box", 3, ""
	all := []string{"WorkspaceID", "TargetKind", "TargetID", "Assignee", "CronSchedule", "AllowAllCommands"}
	if got := changedTrigger(stored, gone); !slices.Equal(got, all) {
		t.Errorf("changed = %v, want %v", got, all)
	}
	// And how it runs is written with where, so that it never lands on a
	// target the trigger was moved to meanwhile.
	allowed := stored
	allowed.AllowAllCommands = true
	if got, want := changedTrigger(stored, allowed), []string{"WorkspaceID", "TargetKind", "TargetID", "AllowAllCommands"}; !slices.Equal(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}

	edited := stored
	edited.Title, edited.Body, edited.Assignee, edited.CronSchedule, edited.AllowAllCommands, edited.EmitEventID = "u", "c", "human", "0 * * * *", true, 0
	if got, want := changedTrigger(stored, edited), []string{"WorkspaceID", "TargetKind", "TargetID", "Title", "Body", "Assignee", "CronSchedule", "AllowAllCommands", "EmitEventID"}; !slices.Equal(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
}

// The row that comes back is as it now stands, so it can show what another
// request switched. A rename must not be counted or sent on as that switch.
func TestAMachineRenameReportsNoSwitchSomebodyElseMade(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(9), testUserID).
		Return(model.Machine{ID: 9, UserID: testUserID, Enabled: true}, nil)
	var columns []string
	four := 4
	env.repo.EXPECT().UpdateMachine(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, m model.Machine, named ...string) (model.Machine, error) {
			columns = named
			m.Enabled, m.MaxSessions = false, &four
			return m, nil
		})

	name := "new"
	if _, err := env.controller.UpdateMachine(t.Context(), entity.UpdateMachineRequest{
		UserID: testUserIDStr, MachineID: monoflake.ID(9).String(), Name: &name,
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(columns, []string{"Name"}) {
		t.Errorf("columns = %v, want the name alone", columns)
	}
	if got := env.actions(); len(got) != 0 {
		t.Errorf("actions = %v, want none", got)
	}
}

// A patch changes what it holds on the row as it stands, and writes no more.
func TestAWorkspacePatchWritesWhatItHolds(t *testing.T) {
	e := newTestController(t)
	stored := activeWorkspace()
	stored.Name, stored.Description, stored.InputSendDelaySeconds, stored.Icon = "old", "kept", 10, "icon"
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(stored, nil).Times(2)
	e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any(), "Name").
		DoAndReturn(func(_ context.Context, w model.Workspace, _ ...string) (model.Workspace, error) { return w, nil })
	e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any(), "Description", "SelfLearningLoopNote", "NotificationSettings").
		DoAndReturn(func(_ context.Context, w model.Workspace, _ ...string) (model.Workspace, error) { return w, nil })
	e.repo.EXPECT().ListForks(gomock.Any(), int64(1), testUserID).Return(nil, nil).Times(2)

	name, description, note := "new", "d", "n"
	for _, patch := range []entity.WorkspacePatch{
		{Name: &name},
		{Description: &description, SelfLearningLoopNote: &note, NotificationSettings: &entity.NotificationSettings{TaskCreated: true}},
	} {
		if _, err := e.controller.UpdateWorkspace(context.Background(), entity.UpdateWorkspaceRequest{
			UserID: testUserIDStr, Workspace: entity.Workspace{ID: 1}, Patch: &patch,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// Keeping the run settings writes none of them, and still names the choice the
// task has.
func TestUpdateScheduledTaskKeepingItsRunSettings(t *testing.T) {
	e := newTestController(t)
	want := choiceOf(withTaskAgents(e), "gemini", "pro", "low")
	row := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", Assignee: "agent", AllowAllCommands: true,
		AgentID: want.ChosenAgentID, AgentModelID: want.ChosenModelID, AgentEffortID: want.ChosenEffortID}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(row, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status", "CronSchedule", "Title", "Body").
		DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) { return m, nil })

	resp, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "t", CronSchedule: "0 9 * * 1", UserID: testUserIDStr, KeepRunSettings: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Task; got.ChosenAgent != "gemini" || got.ChosenModel != "pro" || got.ChosenEffort != "low" || !got.AllowAllCommands {
		t.Errorf("answered %+v", got)
	}
}
