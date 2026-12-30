// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestFromLinkModelsToAccountExport(t *testing.T) {
	got := FromLinkModelsToAccountExport([]model.TaskBlocker{{TaskID: 1, BlockerID: 2, UserID: 3}}, []model.PanoDocTask{{ID: 4, DocID: 5, TaskID: 1, WorkspaceID: 6, Unticked: true}})
	want := entity.AccountExport{TaskBlockers: []entity.AccountExportTaskBlocker{{TaskID: 1, BlockerID: 2}}, PanoDocTasks: []entity.AccountExportPanoDocTask{{DocID: 5, TaskID: 1, Unticked: true}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("exported %+v", got)
	}
}
