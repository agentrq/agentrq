// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

func TestTaskFiles(t *testing.T) {
	got := FromTaskAttachmentModelsToTaskFileEntities([]model.TaskAttachment{{TaskID: 1, ParentID: 2, ID: "a", MimeType: "text/plain", URL: "u"}})
	want := entity.TaskFile{TaskID: 1, ParentID: 2, ID: "a", URL: "u"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
	if ref := FromTaskFileEntityToStorageAttachmentRef(want); ref != (storage.AttachmentRef{TaskID: 1, ParentID: 2, ID: "a", Link: "u"}) {
		t.Errorf("ref %+v", ref)
	}
}
