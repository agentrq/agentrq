// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"
	"iter"
	"maps"
	"slices"

	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromAccountImportStateModelToEntity is what of the account an import is
// planned on.
func FromAccountImportStateModelToEntity(m model.AccountImportState) entity.AccountImportState {
	out := entity.AccountImportState{
		SupervisorID: m.Supervisor.ID,
		PersonLeft:   m.PersonLeft,
		Settings:     entity.AccountSettings{},
		Tasks:        fromHeldModelsToEntities(m.Tasks),
		Runs:         m.Runs,
		Skills:       make(map[string]int64, len(m.Skills)),
		PanoDocs:     fromHeldModelsToEntities(m.PanoDocs),
		Triggers:     make(map[int64]bool, len(m.Triggers)),
		Starting:     make(map[int64]entity.AccountImportStarting, len(m.Starting)),
	}
	if m.Last != nil {
		out.Last = &entity.AccountImportLast{ExportedAt: m.Last.ExportedAt, ImportedAt: m.Last.ImportedAt, JobID: m.Last.JobID}
		// The server's own JSON: it reads.
		_ = json.Unmarshal([]byte(m.Last.Sections), &out.Last.Sections)
		_ = json.Unmarshal([]byte(m.Last.Result), &out.Last.Imported)
		_ = json.Unmarshal([]byte(m.Last.Held), &out.Last.Held)
	}
	for _, w := range m.Workspaces {
		here := FromWorkspaceModelToWorkspaceEntity(w)
		out.Workspaces = append(out.Workspaces, entity.AccountImportWorkspace{
			ID: w.ID, Name: w.Name, ForkOfID: w.ForkOfID, Archived: w.ArchivedAt != nil, UpdatedAt: w.UpdatedAt,
			AllowAllCommands: w.AllowAllCommands, AllowedTools: len(here.AutoAllowedTools) > 0,
			Notifications: here.NotificationSettings, ClearContextDefault: w.ClearContextDefault, InputSendDelaySeconds: w.InputSendDelaySeconds,
		})
	}
	for _, t := range m.Starting {
		out.Starting[t.ID] = entity.AccountImportStarting{
			Title: t.Title, Status: t.Status, CronSchedule: t.CronSchedule, WorkspaceID: t.WorkspaceID, UpdatedAt: t.UpdatedAt, Starts: t.EventID != 0 || t.WorkflowID != 0,
		}
	}
	for _, e := range m.Events {
		out.Events = append(out.Events, FromEventModelToAccountExport(e))
	}
	for _, w := range m.Workflows {
		out.Workflows = append(out.Workflows, entity.AccountExportWorkflow{ID: w.ID, Name: w.Name, StartEventID: w.StartEventID})
	}
	for _, s := range m.Skills {
		out.Skills[s.Name] = s.ID
	}
	out.Files = fromFilesHereModelToEntity(m.Files)
	for _, id := range m.Triggers {
		out.Triggers[id] = true
	}
	for _, p := range m.Presets {
		out.Presets = append(out.Presets, entity.AccountExportPreset{WorkspaceID: p.WorkspaceID, Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt})
	}
	for _, r := range m.Memories {
		out.Memories = append(out.Memories, entity.AccountExportMemory{WorkspaceID: r.WorkspaceID, Name: r.Name, Content: r.Content, UpdatedAt: r.UpdatedAt})
	}
	for _, r := range m.Settings {
		fields := map[string]string{}
		if json.Unmarshal([]byte(r.Value), &fields) == nil {
			out.Settings[r.Name] = fields
		}
	}
	return out
}

func fromHeldModelsToEntities(m map[int64]model.AccountImportHeld) map[int64]entity.AccountImportHeld {
	out := make(map[int64]entity.AccountImportHeld, len(m))
	for id, h := range m {
		out[id] = entity.AccountImportHeld(h)
	}
	return out
}

// FromAccountImportPlannerToModel is plan as the repository calls it, on
// models. nextID makes the messages' ids.
func FromAccountImportPlannerToModel(plan func(entity.AccountImportState) (entity.AccountImportPlan, error), nextID func() int64) func(model.AccountImportState) (model.AccountImportRows, error) {
	return func(state model.AccountImportState) (model.AccountImportRows, error) {
		p, err := plan(FromAccountImportStateModelToEntity(state))
		if err != nil {
			return model.AccountImportRows{}, err
		}
		return FromAccountImportPlanEntityToRows(p, nextID), nil
	}
}

// FromAccountImportPlanEntityToRows are the rows of p, all but the workspaces
// and settings made as they are read.
func FromAccountImportPlanEntityToRows(p entity.AccountImportPlan, nextID func() int64) model.AccountImportRows {
	rows := model.AccountImportRows{
		Tasks: each(p.Tasks, func(t entity.AccountImportTask) model.Task {
			return model.Task{
				ID: t.ID, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, UserID: p.UserID, WorkspaceID: t.WorkspaceID, ParentID: t.ParentID,
				CreatedBy: t.CreatedBy, Assignee: t.Assignee, Status: t.Status, Title: t.Title, Body: t.Body,
				CronSchedule: t.CronSchedule, CronDueAt: t.CronDueAt, SortOrder: float64(t.CreatedAt.UnixMilli()) / 1000.0,
				// Whoever brings it in is who its schedule runs for: with them
				// gone from the account, it pauses.
				MadeForUserID: p.PersonID, ChangedForUserID: p.PersonID,
				CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, TriggerID: t.FromEventID,
			}
		}),
		Triggers:      each(p.Triggers, func(t entity.AccountExportTrigger) model.EventTrigger { return fromImportedTriggerToModel(p, t) }),
		WorkflowSteps: each(p.WorkflowSteps, func(s entity.AccountExportWorkflowStep) model.WorkflowStep { return fromImportedStepToModel(p, s) }),
		// A task's history starts where the file leaves it, as of its last
		// change.
		Transitions: each(p.Tasks, func(t entity.AccountImportTask) model.TaskStateTransition {
			return model.TaskStateTransition{
				UserID: p.UserID, WorkspaceID: t.WorkspaceID, TaskID: t.ID,
				FromState: model.TaskStateNone, ToState: model.TaskStateFromStatus(t.Status), CreatedAt: t.UpdatedAt,
			}
		}),
		Messages: func(yield func(model.Message) bool) {
			for _, t := range p.Tasks {
				for _, m := range t.Messages {
					at := m.CreatedAt
					if at.IsZero() || at.After(p.Now) {
						at = p.Now
					}
					if !yield(model.Message{ID: messageID(m, nextID), CreatedAt: at, TaskID: t.ID, UserID: p.UserID, Sender: m.Sender, Text: m.Text}) {
						return
					}
				}
			}
		},
		Memories: each(p.Memories, func(m entity.AccountImportMemory) model.Memory {
			return model.Memory{ID: m.ID, CreatedAt: m.UpdatedAt, UpdatedAt: m.UpdatedAt, UserID: p.UserID, WorkspaceID: m.WorkspaceID, Name: m.Name, Content: m.Content, Version: 1}
		}),
		Presets: each(p.Presets, func(r entity.AccountImportPreset) model.Preset {
			return model.Preset{ID: r.ID, CreatedAt: r.CreatedAt, UserID: p.UserID, WorkspaceID: r.WorkspaceID, Name: r.Name, Body: r.Body}
		}),
		PanoDocs: each(p.PanoDocs, func(d entity.AccountImportPanoDoc) model.PanoDoc {
			color, _ := entity.ParsePanoColor(d.Color) // the first for one unknown
			return model.PanoDoc{
				ID: d.ID, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, UserID: p.UserID,
				Title: d.Title, Excerpt: d.Excerpt, Markdown: d.Markdown, SizeBytes: len(d.Markdown),
				Color: uint8(color), TTLDays: d.TTLDays, ExpiresAt: d.ExpiresAt, ChecklistDone: d.ChecklistDone, ChecklistTotal: d.ChecklistTotal, Version: 1,
			}
		}),
	}
	addImportedSkills(&rows, p)
	addImportedLinks(&rows, p)
	rows.Files = each(p.Files, func(f entity.AccountImportFile) model.AccountImportFile { return fromImportedFileToModel(p.Now, f) })
	for _, e := range p.Events {
		rows.Events = append(rows.Events, model.Event{ID: e.ID, CreatedAt: p.Now, UpdatedAt: p.Now, UserID: p.UserID, Name: e.Name, PayloadGuidelines: e.PayloadGuidelines})
	}
	for _, w := range p.Workflows {
		rows.Workflows = append(rows.Workflows, model.Workflow{
			ID: w.ID, CreatedAt: p.Now, UpdatedAt: p.Now, UserID: p.UserID, Name: w.Name, Description: w.Description, StartEventID: w.StartEventID, Layout: datatypes.JSON(w.Layout),
		})
	}
	for _, t := range p.TaskStarts {
		rows.TaskStarts = append(rows.TaskStarts, model.Task{
			ID: t.ID, UserID: p.UserID, Status: t.Status, UpdatedAt: t.UpdatedAt, ChangedForUserID: p.PersonID,
			CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, TriggerID: t.FromEventID,
		})
	}
	for _, s := range p.WorkspaceSettings {
		rows.WorkspaceSettings = append(rows.WorkspaceSettings, fromImportedSettingsToModel(p.UserID, s))
	}
	for _, w := range p.Workspaces {
		rows.Workspaces = append(rows.Workspaces, model.Workspace{
			ID: w.ID, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt, UserID: w.UserID, Name: w.Name, Description: w.Description, Icon: w.Icon,
			ArchivedAt: w.ArchivedAt, ClearContextDefault: w.ClearContextDefault, SelfLearningLoopNote: w.SelfLearningLoopNote,
			InputSendDelaySeconds: w.InputSendDelaySeconds, WorkingDirectory: w.WorkingDirectory, ForkOfID: w.ForkOfID,
			NotificationSettings: notificationsJSON(w.NotificationSettings),
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Settings)) {
		value, _ := json.Marshal(p.Settings[name]) // strings only: it cannot fail
		rows.Settings = append(rows.Settings, model.AccountSetting{UserID: p.PersonID, Name: name, Value: string(value), UpdatedAt: p.Now})
	}
	if p.TargetTriggers != nil {
		rows.TargetTriggers = func() (out []model.EventTrigger) {
			for _, t := range p.TargetTriggers() {
				out = append(out, fromImportedTriggerToModel(p, t))
			}
			return out
		}
	}
	if p.Last != nil {
		rows.Last = func() model.AccountImport {
			last := p.Last()
			// Counts, strings and times: neither can fail.
			result, _ := json.Marshal(last.Imported)
			sections, _ := json.Marshal(last.Sections)
			held, _ := json.Marshal(last.Held)
			return model.AccountImport{UserID: p.UserID, ExportedAt: last.ExportedAt, Sections: string(sections), JobID: last.JobID, Result: string(result), Held: string(held), ImportedAt: p.Now}
		}
	}
	return rows
}

// notificationsJSON is s as a workspace's row has it, nil for none.
func notificationsJSON(s *entity.NotificationSettings) datatypes.JSON {
	if s == nil {
		return nil
	}
	b, _ := json.Marshal(s) // switches and strings: it cannot fail
	return b
}

// fromImportedSettingsToModel is the workspace s changes, and its columns.
func fromImportedSettingsToModel(userID int64, s entity.AccountImportWorkspaceSettings) model.AccountImportSettings {
	out := model.AccountImportSettings{Workspace: model.Workspace{ID: s.ID, UserID: userID, UpdatedAt: s.UpdatedAt}}
	if s.Notifications != nil {
		out.NotificationSettings, out.Columns = notificationsJSON(s.Notifications), append(out.Columns, "NotificationSettings")
	}
	if s.ClearContextDefault != nil {
		out.ClearContextDefault, out.Columns = *s.ClearContextDefault, append(out.Columns, "ClearContextDefault")
	}
	if s.InputSendDelaySeconds != nil {
		out.InputSendDelaySeconds, out.Columns = *s.InputSendDelaySeconds, append(out.Columns, "InputSendDelaySeconds")
	}
	return out
}

// each is what row makes of each of es, one at a time.
func each[E, M any](es []E, row func(E) M) iter.Seq[M] {
	return func(yield func(M) bool) {
		for _, e := range es {
			if !yield(row(e)) {
				return
			}
		}
	}
}

// FromAccountImportJobEntityToModel is a job as it is stored.
func FromAccountImportJobEntityToModel(j entity.AccountImportJob) model.AccountImportJob {
	return model.AccountImportJob{
		ID: j.ID, Kind: j.Kind, ThingID: j.Of, UserID: j.UserID, ByUserID: j.PersonID, CreatedAt: j.CreatedAt, UpdatedAt: j.CreatedAt,
		Status: FromAccountImportStatusEntityToModel(j.Status), FileKey: j.File.Key, FileSecret: j.File.Secret, FileSize: j.File.Size, FileSum: j.File.Sum, Approved: j.Approved,
	}
}

// FromImportFileKeyToDeletedFileModel is an import's file, by its key, among
// those to delete.
func FromImportFileKeyToDeletedFileModel(key string) model.DeletedFile {
	return model.DeletedFile{Store: model.FileStoreImports, StorageKey: key}
}

// FromAccountImportStatusEntityToModel is a job's status as it is stored.
func FromAccountImportStatusEntityToModel(s entity.AccountImportStatus) int16 {
	switch s {
	case entity.AccountImportQueued:
		return model.AccountImportQueued
	case entity.AccountImportRunning:
		return model.AccountImportRunning
	case entity.AccountImportDone:
		return model.AccountImportDone
	}
	return model.AccountImportFailed
}

// FromAccountImportJobModelToEntity is a stored job. A status this release
// does not know reads as failed: the job is over for it.
func FromAccountImportJobModelToEntity(m model.AccountImportJob) entity.AccountImportJob {
	j := entity.AccountImportJob{
		ID: m.ID, Kind: m.Kind, Of: m.ThingID, UserID: m.UserID, PersonID: m.ByUserID, Status: entity.AccountImportFailed,
		CreatedAt: m.CreatedAt, FinishedAt: m.FinishedAt, File: entity.AccountImportStored{Key: m.FileKey, Secret: m.FileSecret, Size: m.FileSize, Sum: m.FileSum}, Attempts: m.Attempts, Approved: m.Approved,
	}
	switch m.Status {
	case model.AccountImportQueued:
		j.Status = entity.AccountImportQueued
	case model.AccountImportRunning:
		j.Status = entity.AccountImportRunning
	case model.AccountImportDone:
		j.Status = entity.AccountImportDone
	}
	j.AccountImportResult = FromJSONToAccountImportResultEntity(m.Result)
	return j
}

// FromJSONToAccountImportResultEntity is a job's stored result: the server's own
// JSON, or empty until the job ended.
func FromJSONToAccountImportResultEntity(result string) (r entity.AccountImportResult) {
	_ = json.Unmarshal([]byte(result), &r)
	return r
}

// FromAccountImportResultEntityToJSON is how a job ended, as it is stored.
func FromAccountImportResultEntityToJSON(r entity.AccountImportResult) string {
	b, _ := json.Marshal(r) // numbers and strings: it cannot fail
	return string(b)
}
