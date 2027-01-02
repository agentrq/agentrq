// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"math"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func exportLinksView(out *view.AccountExport, rs *entity.AccountExport) {
	out.TaskBlockers = make([]view.AccountExportTaskBlocker, len(rs.TaskBlockers))
	out.PanoDocTasks = make([]view.AccountExportPanoDocTask, len(rs.PanoDocTasks))
	for i, l := range rs.TaskBlockers {
		out.TaskBlockers[i] = view.AccountExportTaskBlocker{TaskID: exportID(l.TaskID), BlockerID: exportID(l.BlockerID)}
	}
	for i, l := range rs.PanoDocTasks {
		out.PanoDocTasks[i] = view.AccountExportPanoDocTask{DocID: exportID(l.DocID), TaskID: exportID(l.TaskID), Unticked: l.Unticked}
	}
	out.MergedWorkspaces = make([]view.AccountExportMergedWorkspace, len(rs.MergedWorkspaces))
	for i, m := range rs.MergedWorkspaces {
		out.MergedWorkspaces[i] = view.AccountExportMergedWorkspace{
			ID: exportID(m.ID), WorkspaceID: exportID(m.WorkspaceID), Name: m.Name, MergedAt: m.MergedAt,
			Description: m.Description, OtherDescription: m.OtherDescription, Taken: json.RawMessage(m.Taken),
		}
	}
}

// linkField reads the lists of links; known is false for any other field.
func (f *importFile) linkField(key string, out *entity.AccountExport) (known bool, err error) {
	switch key {
	case "taskBlockers":
		out.HasLinks = true
		return true, f.items(&f.links, math.MaxInt, func() error {
			var l view.AccountExportTaskBlocker
			if err := f.value(&l); err != nil || !f.keepsLink(out) {
				return err
			}
			out.TaskBlockers = append(out.TaskBlockers, entity.AccountExportTaskBlocker{TaskID: importID(l.TaskID), BlockerID: importID(l.BlockerID)})
			return nil
		})
	case "panoDocTasks":
		return true, f.items(&f.links, math.MaxInt, func() error {
			var l view.AccountExportPanoDocTask
			if err := f.value(&l); err != nil || !f.keepsLink(out) {
				return err
			}
			out.PanoDocTasks = append(out.PanoDocTasks, entity.AccountExportPanoDocTask{DocID: importID(l.DocID), TaskID: importID(l.TaskID), Unticked: l.Unticked})
			return nil
		})
	}
	return false, nil
}

// keepsLink is whether the link just read is one of those an import takes; any
// other is counted.
func (f *importFile) keepsLink(out *entity.AccountExport) bool {
	if f.links < entity.AccountImportMaxLinks {
		return true
	}
	out.LinksDropped++
	return false
}
