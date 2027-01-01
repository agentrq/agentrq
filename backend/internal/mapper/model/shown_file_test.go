// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestFromDocsStampModelToEntity(t *testing.T) {
	if got := FromDocsStampModelToEntity(model.DocsStamp{Docs: 1, Versions: 2, Ids: 3, Comments: 4, LastComment: 5}); got != (entity.DocsStamp{Docs: 1, Versions: 2, Ids: 3, Comments: 4, LastComment: 5}) {
		t.Errorf("got %+v", got)
	}
}

func TestFromDocsStampEntityToModel(t *testing.T) {
	if got := FromDocsStampEntityToModel(entity.DocsStamp{Docs: 1, Versions: 2, Ids: 3, Comments: 4, LastComment: 5}); got != (model.DocsStamp{Docs: 1, Versions: 2, Ids: 3, Comments: 4, LastComment: 5}) {
		t.Errorf("got %+v", got)
	}
}

func TestFromDocVersionModelsToEntities(t *testing.T) {
	if got := FromDocVersionModelsToEntities([]model.DocVersion{{ID: 1, Version: 2, Comments: 3}, {ID: 4}}); !slices.Equal(got, []entity.DocVersion{{ID: 1, Version: 2, Comments: 3}, {ID: 4}}) {
		t.Errorf("got %+v", got)
	}
}

func TestFromShownFileModelsToEntities(t *testing.T) {
	if got := FromShownFileModelsToEntities([]model.ShownFile{{DocID: 1, TaskID: 2, ID: "a"}, {DocID: 3}}); !slices.Equal(got, []entity.ShownFile{{DocID: 1, TaskID: 2, ID: "a"}, {DocID: 3}}) {
		t.Errorf("got %+v", got)
	}
}
