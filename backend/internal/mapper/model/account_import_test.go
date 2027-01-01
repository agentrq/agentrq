// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestAccountImportPlannerWorksOnEntities(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	state := model.AccountImportState{
		Supervisor: model.Workspace{ID: 1},
		Workspaces: []model.Workspace{{ID: 1, Name: "supervisor"}, {ID: 2, Name: "fork", ForkOfID: 3, ArchivedAt: &at, AllowAllCommands: true, AutoAllowedTools: []byte(`["Bash"]`), UpdatedAt: at, ClearContextDefault: true, InputSendDelaySeconds: 5, NotificationSettings: []byte(`{"TaskCreated":true}`)}},
		Starting:   []model.Task{{ID: 5, Title: "Fix", Status: "cron", CronSchedule: "0 9 * * *", WorkspaceID: 2, UpdatedAt: at, WorkflowID: 8}, {ID: 6}},
		Presets:    []model.Preset{{WorkspaceID: 1, Name: "ship", Body: "b", CreatedAt: at}},
		Memories:   []model.Memory{{WorkspaceID: 1, Name: "memory.md", Content: "c", UpdatedAt: at}},
		Settings:   []model.AccountSetting{{Name: "display", Value: `{"timeFormat":"24h"}`}, {Name: "bad", Value: "{"}},
		Tasks:      map[int64]model.AccountImportHeld{5: {Mine: true, WorkspaceID: 2, Status: "cron", CronSchedule: "0 9 * * *"}},
		PanoDocs:   map[int64]model.AccountImportHeld{6: {}},
		Runs:       map[int64][]time.Time{5: {at}},
		Events:     []model.Event{{ID: 7, Name: "deployed", PayloadGuidelines: "g"}},
		Workflows:  []model.Workflow{{ID: 8, Name: "release", StartEventID: 7}},
		Triggers:   []int64{9},
		PersonLeft: true,
		Skills:     []model.Skill{{ID: 10, Name: "ship"}},
		Files: model.AccountImportFilesHere{
			Tasks: map[int64][]string{5: {"a.png"}}, Docs: map[int64][]string{6: nil},
			Messages: map[model.AccountImportMessageKey]model.AccountImportMessageHere{{TaskID: 5, At: 1}: {ID: 11, Files: []string{"b.png"}}},
			Known: map[model.AccountImportFileKey]int16{
				{TaskID: 5, SourceID: "in"}: model.AccountImportFileDone, {TaskID: 5, SourceID: "waits"}: model.AccountImportFileWaiting, {DocID: 6, SourceID: "failed"}: model.AccountImportFileFailed,
			},
		},
		Last: &model.AccountImport{ExportedAt: at, ImportedAt: at, JobID: 9, Sections: `{"teams":"2026-12-07T10:00:00Z"}`, Result: `{"tasks":4}`, Held: `{"files":[{"exportedAt":"2026-12-07T10:00:00Z","ids":[5]}],"workspaces":{"6":7}}`},
	}
	want := entity.AccountImportState{
		SupervisorID: 1,
		Workspaces:   []entity.AccountImportWorkspace{{ID: 1, Name: "supervisor"}, {ID: 2, Name: "fork", ForkOfID: 3, Archived: true, AllowAllCommands: true, AllowedTools: true, UpdatedAt: at, ClearContextDefault: true, InputSendDelaySeconds: 5, Notifications: &entity.NotificationSettings{TaskCreated: true}}},
		Starting:     map[int64]entity.AccountImportStarting{5: {Title: "Fix", Status: "cron", CronSchedule: "0 9 * * *", WorkspaceID: 2, UpdatedAt: at, Starts: true}, 6: {}},
		Presets:      []entity.AccountExportPreset{{WorkspaceID: 1, Name: "ship", Body: "b", CreatedAt: at}},
		Memories:     []entity.AccountExportMemory{{WorkspaceID: 1, Name: "memory.md", Content: "c", UpdatedAt: at}},
		Settings:     entity.AccountSettings{"display": {"timeFormat": "24h"}},
		Tasks:        map[int64]entity.AccountImportHeld{5: {Mine: true, WorkspaceID: 2, Status: "cron", CronSchedule: "0 9 * * *"}},
		PanoDocs:     map[int64]entity.AccountImportHeld{6: {}},
		Runs:         map[int64][]time.Time{5: {at}},
		Events:       []entity.AccountExportEvent{{ID: 7, Name: "deployed", PayloadGuidelines: "g"}},
		Workflows:    []entity.AccountExportWorkflow{{ID: 8, Name: "release", StartEventID: 7}},
		Triggers:     map[int64]bool{9: true},
		PersonLeft:   true,
		Skills:       map[string]int64{"ship": 10},
		Files: entity.AccountImportFilesHere{
			Tasks: map[int64][]string{5: {"a.png"}}, Docs: map[int64][]string{6: nil},
			Messages: map[entity.AccountImportMessageKey]entity.AccountImportMessageHere{{TaskID: 5, At: 1}: {ID: 11, Files: []string{"b.png"}}},
			Known:    map[entity.AccountImportFileKey]bool{{TaskID: 5, SourceID: "in"}: true, {TaskID: 5, SourceID: "waits"}: false},
		},
		Last: &entity.AccountImportLast{ExportedAt: at, ImportedAt: at, JobID: 9, Sections: map[string]time.Time{"teams": at}, Imported: entity.AccountImported{Tasks: 4}, Held: entity.AccountImportHeldBack{Files: []entity.AccountImportHeldFile{{ExportedAt: at, IDs: []int64{5}}}, Workspaces: map[int64]int64{6: 7}}},
	}
	failing := error(errors.New("refused"))
	plan := FromAccountImportPlannerToModel(func(got entity.AccountImportState) (entity.AccountImportPlan, error) {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("planned on\n%+v\nwant\n%+v", got, want)
		}
		return entity.AccountImportPlan{}, failing
	}, nil)
	if _, err := plan(state); !errors.Is(err, failing) {
		t.Errorf("a refused plan: %v", err)
	}
	failing = nil
	if rows, err := plan(state); err != nil || rows.Tasks == nil {
		t.Errorf("a plan: %+v, %v", rows, err)
	}
}

func TestAccountImportPlanAsRows(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	at := now.Add(-time.Hour)
	id, delay := int64(100), 30
	plan := entity.AccountImportPlan{
		UserID: 7, PersonID: 8, Now: now,
		Workspaces: []entity.Workspace{{ID: 1, UserID: 7, Name: "Site", CreatedAt: at, UpdatedAt: now, ClearContextDefault: true, ForkOfID: 2, WorkingDirectory: "/w"}},
		Tasks: []entity.AccountImportTask{{AccountExportTask: entity.AccountExportTask{
			ID: 3, WorkspaceID: 1, ParentID: 2, Title: "Fix", Body: "b", Status: "cron", CreatedBy: "human", CreatedByName: "Eve", Assignee: "agent", CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at,
			Messages: []entity.AccountExportMessage{{Sender: "human", PersonName: "Eve", Text: "go", CreatedAt: at}, {Sender: "agent", Text: "soon", CreatedAt: now.Add(time.Hour)}, {Sender: "agent"}},
		}, CronDueAt: 99}},
		Memories:   []entity.AccountImportMemory{{ID: 4, AccountExportMemory: entity.AccountExportMemory{WorkspaceID: 1, Name: "memory.md", Content: "c", UpdatedAt: at}}},
		Presets:    []entity.AccountImportPreset{{ID: 5, AccountExportPreset: entity.AccountExportPreset{WorkspaceID: 1, Name: "ship", Body: "b", CreatedAt: at}}},
		PanoDocs:   []entity.AccountImportPanoDoc{{AccountExportPanoDoc: entity.AccountExportPanoDoc{ID: 6, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: "blue", TTLDays: 3}, Excerpt: "p", ChecklistDone: 1, ChecklistTotal: 2, ExpiresAt: now}},
		Settings:   entity.AccountSettings{"display": {"timeFormat": "24h"}},
		TaskStarts: []entity.AccountImportTaskStart{{ID: 11, CompletionTriggerType: 2, EventID: 12, WorkflowID: 13, WorkflowDepth: 1, FromEventID: 14, Status: "cron", UpdatedAt: at}},
		WorkspaceSettings: []entity.AccountImportWorkspaceSettings{
			{ID: 15, UpdatedAt: at, Notifications: &entity.NotificationSettings{TaskCreated: true}, ClearContextDefault: new(bool), InputSendDelaySeconds: &delay}, {ID: 16, UpdatedAt: at},
		},
		Last: func() entity.AccountImportLast {
			return entity.AccountImportLast{ExportedAt: at, JobID: 9, Sections: map[string]time.Time{"teams": at}, Imported: entity.AccountImported{Tasks: 1}, Held: entity.AccountImportHeldBack{Files: []entity.AccountImportHeldFile{{ExportedAt: at, IDs: []int64{5}}}}}
		},
	}
	rows := FromAccountImportPlanEntityToRows(plan, func() int64 { id++; return id })
	if want := []model.Workspace{{ID: 1, UserID: 7, Name: "Site", CreatedAt: at, UpdatedAt: now, ClearContextDefault: true, ForkOfID: 2, WorkingDirectory: "/w"}}; !reflect.DeepEqual(rows.Workspaces, want) {
		t.Errorf("workspaces %+v", rows.Workspaces)
	}
	// The file's names of people go nowhere.
	if got, want := slices.Collect(rows.Tasks), []model.Task{{
		ID: 3, UserID: 7, WorkspaceID: 1, ParentID: 2, Title: "Fix", Body: "b", Status: "cron", CreatedBy: "human", Assignee: "agent", CronSchedule: "0 9 * * *", CronDueAt: 99,
		CreatedAt: at, UpdatedAt: at, SortOrder: float64(at.Unix()), MadeForUserID: 8, ChangedForUserID: 8,
	}}; !reflect.DeepEqual(got, want) {
		t.Errorf("tasks\n%+v\nwant\n%+v", got, want)
	}
	if got, want := slices.Collect(rows.Transitions), []model.TaskStateTransition{{UserID: 7, WorkspaceID: 1, TaskID: 3, FromState: model.TaskStateNone, ToState: model.TaskStateCron, CreatedAt: at}}; !reflect.DeepEqual(got, want) {
		t.Errorf("transitions %+v", got)
	}
	if got, want := slices.Collect(rows.Messages), []model.Message{
		{ID: 101, TaskID: 3, UserID: 7, Sender: "human", Text: "go", CreatedAt: at},
		{ID: 102, TaskID: 3, UserID: 7, Sender: "agent", Text: "soon", CreatedAt: now},
		{ID: 103, TaskID: 3, UserID: 7, Sender: "agent", CreatedAt: now},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("messages %+v, want none later than now", got)
	}
	if got, want := slices.Collect(rows.Memories), []model.Memory{{ID: 4, UserID: 7, WorkspaceID: 1, Name: "memory.md", Content: "c", Version: 1, CreatedAt: at, UpdatedAt: at}}; !reflect.DeepEqual(got, want) {
		t.Errorf("memories %+v", got)
	}
	if got, want := slices.Collect(rows.Presets), []model.Preset{{ID: 5, UserID: 7, WorkspaceID: 1, Name: "ship", Body: "b", CreatedAt: at}}; !reflect.DeepEqual(got, want) {
		t.Errorf("presets %+v", got)
	}
	if got, want := slices.Collect(rows.PanoDocs), []model.PanoDoc{{ID: 6, UserID: 7, Title: "Plan", Markdown: "# p", SizeBytes: 3, Excerpt: "p", ChecklistDone: 1, ChecklistTotal: 2, Color: uint8(entity.PanoColorBlue), TTLDays: 3, ExpiresAt: now, Version: 1, CreatedAt: at, UpdatedAt: at}}; !reflect.DeepEqual(got, want) {
		t.Errorf("docs %+v", got)
	}
	if want := []model.AccountSetting{{UserID: 8, Name: "display", Value: `{"timeFormat":"24h"}`, UpdatedAt: now}}; !reflect.DeepEqual(rows.Settings, want) {
		t.Errorf("settings %+v, want the person's", rows.Settings)
	}
	if want := []model.Task{{ID: 11, UserID: 7, Status: "cron", UpdatedAt: at, ChangedForUserID: 8, CompletionTriggerType: 2, EventID: 12, WorkflowID: 13, WorkflowDepth: 1, TriggerID: 14}}; !reflect.DeepEqual(rows.TaskStarts, want) {
		t.Errorf("task starts %+v", rows.TaskStarts)
	}
	set := rows.WorkspaceSettings
	if len(set) != 2 || !slices.Equal(set[0].Columns, []string{"NotificationSettings", "ClearContextDefault", "InputSendDelaySeconds"}) || set[0].UserID != 7 || !set[0].UpdatedAt.Equal(at) ||
		!strings.Contains(string(set[0].NotificationSettings), `"TaskCreated":true`) || set[0].ClearContextDefault || set[0].InputSendDelaySeconds != 30 || set[1].ID != 16 || len(set[1].Columns) != 0 {
		t.Errorf("workspace settings %+v", set)
	}
	last := rows.Last()
	if last.UserID != 7 || last.JobID != 9 || last.Sections != `{"teams":"2026-12-08T09:00:00Z"}` || last.Held != `{"files":[{"exportedAt":"2026-12-08T09:00:00Z","ids":[5]}]}` || !last.ImportedAt.Equal(now) || !last.ExportedAt.Equal(at) {
		t.Errorf("last %+v", last)
	}
	// Reading stops when the writer does.
	for range rows.Tasks {
		break
	}
	for range rows.Messages {
		break
	}
	if FromAccountImportPlanEntityToRows(entity.AccountImportPlan{}, nil).Last != nil {
		t.Error("a plan that keeps nothing keeps something")
	}
}

func TestAccountImportJobKeepsItsStatusAndResult(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for status, stored := range map[entity.AccountImportStatus]int16{
		entity.AccountImportQueued: 1, entity.AccountImportRunning: 2, entity.AccountImportDone: 3, entity.AccountImportFailed: 4,
	} {
		j := entity.AccountImportJob{ID: 1, UserID: 2, PersonID: 3, Status: status, CreatedAt: at, File: entity.AccountImportStored{Key: "k", Secret: []byte("s"), Size: 2, Sum: "abc"}}
		row := FromAccountImportJobEntityToModel(j)
		if row.Status != stored || row.ByUserID != 3 || !row.UpdatedAt.Equal(at) {
			t.Errorf("stored as %+v", row)
		}
		j.Attempts, j.FinishedAt = 2, &at
		j.AccountImportResult = entity.AccountImportResult{Imported: entity.AccountImported{Tasks: 5}, Reasons: []string{"no"}}
		row.Attempts, row.FinishedAt, row.Result = 2, &at, FromAccountImportResultEntityToJSON(j.AccountImportResult)
		if got := FromAccountImportJobModelToEntity(row); !reflect.DeepEqual(got, j) {
			t.Errorf("read as\n%+v\nwant\n%+v", got, j)
		}
	}
	if got := FromAccountImportJobModelToEntity(model.AccountImportJob{Status: 77}); got.Status != entity.AccountImportFailed {
		t.Errorf("an unknown status reads as %v", got.Status)
	}
}

// The files of all skills are one row after another, and end when no more are
// wanted.
func TestImportedSkillFilesAreOneSequence(t *testing.T) {
	rows := FromAccountImportPlanEntityToRows(entity.AccountImportPlan{Skills: []entity.AccountImportSkill{
		{ID: 1, Files: []entity.AccountImportSkillFile{{ID: 10, Path: "SKILL.md"}, {ID: 11, Path: "a.md"}}},
		{ID: 2, Files: []entity.AccountImportSkillFile{{ID: 12, Path: "SKILL.md"}}},
	}}, func() int64 { return 1 })
	var all, two []int64
	for f := range rows.SkillFiles {
		all = append(all, f.SkillID, f.ID)
	}
	for f := range rows.SkillFiles {
		if two = append(two, f.ID); len(two) == 2 {
			break
		}
	}
	if !slices.Equal(all, []int64{1, 10, 1, 11, 2, 12}) || !slices.Equal(two, []int64{10, 11}) {
		t.Errorf("the files are %v, the first two %v", all, two)
	}
}
