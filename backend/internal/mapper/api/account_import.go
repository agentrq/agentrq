// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// importID is s as an id: 0 for "", and -1 for one the server could not
// have written, which the controller refuses.
func importID(s string) int64 {
	if s == "" {
		return 0
	}
	id := monoflake.IDFromBase62(s).Int64()
	if id > 0 && monoflake.ID(id).String() == s {
		return id
	}
	return -1
}

// FromAccountImportFileToEntity reads file, an account's data export as
// FromAccountExportResponseEntityToHTTPResponse writes it, keeping its ids
// as numbers to tell its rows apart (-1 for one that is not an id); nil when
// it is not JSON of that shape.
func FromAccountImportFileToEntity(file []byte) *entity.AccountExport {
	var in view.AccountExport
	if err := json.Unmarshal(file, &in); err != nil {
		return nil
	}
	out := &entity.AccountExport{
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
		out.Workspaces[i] = entity.AccountExportWorkspace{
			ID: importID(w.ID), Name: w.Name, Description: w.Description, Icon: w.Icon,
			WorkingDirectory: w.WorkingDirectory, SelfLearningLoopNote: w.SelfLearningLoopNote,
			ForkOfID: importID(w.ForkOfID), CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt,
		}
	}
	for i, p := range in.Presets {
		out.Presets[i] = entity.AccountExportPreset{WorkspaceID: importID(p.WorkspaceID), Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt}
	}
	for i, m := range in.Memories {
		out.Memories[i] = entity.AccountExportMemory{WorkspaceID: importID(m.WorkspaceID), Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt}
	}
	for i, d := range in.PanoDocs {
		out.PanoDocs[i] = entity.AccountExportPanoDoc{ID: importID(d.ID), Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	}
	for i, t := range in.Tasks {
		msgs := make([]entity.AccountExportMessage, len(t.Messages))
		for j, m := range t.Messages {
			msgs[j] = entity.AccountExportMessage{Sender: m.Sender, Text: m.Text, CreatedAt: m.CreatedAt}
		}
		out.Tasks[i] = entity.AccountExportTask{
			ID: importID(t.ID), WorkspaceID: importID(t.WorkspaceID), ParentID: importID(t.ParentID),
			Title: t.Title, Body: t.Body, Status: t.Status, CreatedBy: t.CreatedBy, Assignee: t.Assignee,
			CronSchedule: t.CronSchedule, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Messages: msgs,
		}
	}
	return out
}
