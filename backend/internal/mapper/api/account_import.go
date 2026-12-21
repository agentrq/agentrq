// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// accountImportIDs reads the ids of an account's data export, as the server
// that made it wrote them, and keeps every problem: up to
// entity.AccountImportMaxProblems of them, the rest counted.
type accountImportIDs struct {
	problems []string
	dropped  int
}

// id is s as an id, 0 for ""; one the server could not have written is a
// problem with what, and 0.
func (r *accountImportIDs) id(s, what string) int64 {
	if s == "" {
		return 0
	}
	id := monoflake.IDFromBase62(s).Int64()
	if id > 0 && monoflake.ID(id).String() == s {
		return id
	}
	if len(r.problems) == entity.AccountImportMaxProblems {
		r.dropped++
	} else {
		r.problems = append(r.problems, fmt.Sprintf("%s has an id that is not one: %q", what, s))
	}
	return 0
}

// FromAccountImportFileToEntity reads file, an account's data export as
// FromAccountExportResponseEntityToHTTPResponse writes it, keeping its ids
// as numbers to tell its rows apart. A file that is not one, or has an id
// that is not one, is an *entity.AccountImportRefused.
func FromAccountImportFileToEntity(file []byte) (entity.AccountExport, error) {
	var in view.AccountExport
	if err := json.Unmarshal(file, &in); err != nil || in.Version == 0 {
		return entity.AccountExport{}, &entity.AccountImportRefused{Problems: []string{"it is not an AgentRQ data export"}}
	}
	ids := &accountImportIDs{}
	out := entity.AccountExport{
		Version:    in.Version,
		ExportedAt: in.ExportedAt,
		Settings:   entity.AccountSettings{},
		Presets:    make([]entity.AccountExportPreset, len(in.Presets)),
		Workspaces: make([]entity.AccountExportWorkspace, len(in.Workspaces)),
		Memories:   make([]entity.AccountExportMemory, len(in.Memories)),
		PanoDocs:   make([]entity.AccountExportPanoDoc, len(in.PanoDocs)),
		Tasks:      make([]entity.AccountExportTask, len(in.Tasks)),
	}
	if in.Settings.Display.TimeFormat != "" {
		out.Settings[entity.SettingsDisplay] = map[string]string{entity.SettingTimeFormat: in.Settings.Display.TimeFormat}
	}
	for i, w := range in.Workspaces {
		what := fmt.Sprintf("workspace %q", w.Name)
		out.Workspaces[i] = entity.AccountExportWorkspace{
			ID: ids.id(w.ID, what), Name: w.Name, Description: w.Description, Icon: w.Icon,
			WorkingDirectory: w.WorkingDirectory, SelfLearningLoopNote: w.SelfLearningLoopNote,
			ForkOfID: ids.id(w.ForkOfID, what), CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt,
		}
	}
	for i, p := range in.Presets {
		out.Presets[i] = entity.AccountExportPreset{WorkspaceID: ids.id(p.WorkspaceID, fmt.Sprintf("preset %q", p.Name)), Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt}
	}
	for i, m := range in.Memories {
		out.Memories[i] = entity.AccountExportMemory{WorkspaceID: ids.id(m.WorkspaceID, fmt.Sprintf("memory %q", m.Name)), Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt}
	}
	for i, d := range in.PanoDocs {
		out.PanoDocs[i] = entity.AccountExportPanoDoc{ID: ids.id(d.ID, fmt.Sprintf("Pano doc %q", d.Title)), Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	}
	for i, t := range in.Tasks {
		what := fmt.Sprintf("task %q", t.Title)
		msgs := make([]entity.AccountExportMessage, len(t.Messages))
		for j, m := range t.Messages {
			msgs[j] = entity.AccountExportMessage{Sender: m.Sender, Text: m.Text, CreatedAt: m.CreatedAt}
		}
		out.Tasks[i] = entity.AccountExportTask{
			ID: ids.id(t.ID, what), WorkspaceID: ids.id(t.WorkspaceID, what), ParentID: ids.id(t.ParentID, what),
			Title: t.Title, Body: t.Body, Status: t.Status, CreatedBy: t.CreatedBy, Assignee: t.Assignee,
			CronSchedule: t.CronSchedule, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Messages: msgs,
		}
	}
	if len(ids.problems) > 0 {
		if ids.dropped > 0 {
			ids.problems = append(ids.problems, fmt.Sprintf("and %d more problems", ids.dropped))
		}
		return entity.AccountExport{}, &entity.AccountImportRefused{Problems: ids.problems}
	}
	return out, nil
}
