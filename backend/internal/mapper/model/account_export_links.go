// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromLinkModelsToAccountExport(blockers []model.TaskBlocker, docs []model.PanoDocTask) entity.AccountExport {
	var out entity.AccountExport
	for _, l := range blockers {
		out.TaskBlockers = append(out.TaskBlockers, entity.AccountExportTaskBlocker{TaskID: l.TaskID, BlockerID: l.BlockerID})
	}
	for _, l := range docs {
		out.PanoDocTasks = append(out.PanoDocTasks, entity.AccountExportPanoDocTask{DocID: l.DocID, TaskID: l.TaskID, Unticked: l.Unticked})
	}
	return out
}

func addImportedLinks(rows *model.AccountImportRows, p entity.AccountImportPlan) {
	rows.TaskBlockers = each(p.TaskBlockers, func(l entity.AccountExportTaskBlocker) model.TaskBlocker {
		return model.TaskBlocker{TaskID: l.TaskID, BlockerID: l.BlockerID, UserID: p.UserID, CreatedAt: p.Now}
	})
	rows.PanoDocTasks = each(p.PanoDocTasks, func(l entity.AccountImportPanoDocTask) model.PanoDocTask {
		return model.PanoDocTask{ID: l.ID, CreatedAt: p.Now, UserID: p.UserID, DocID: l.DocID, TaskID: l.TaskID, WorkspaceID: l.WorkspaceID, Unticked: l.Unticked}
	})
}
