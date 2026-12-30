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

func TestFromAttachmentsToAccountExport(t *testing.T) {
	link := func(id, saved string) string { return id + "@" + saved }
	for _, none := range []string{"", "null", "no json"} {
		if got := FromAttachmentsToAccountExport([]byte(none), link); len(got) != 0 {
			t.Errorf("%q lists %+v", none, got)
		}
	}
	got := FromAttachmentsToAccountExport([]byte(`[{"id":"a","filename":"a.png","mimeType":"image/png","url":"u"}]`), link)
	if want := []entity.AccountExportFile{{ID: "a", Name: "a.png", Type: "image/png", URL: "a@u"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("lists %+v, want %+v", got, want)
	}
}

func TestFromPanoFileModelToAccountExport(t *testing.T) {
	got := FromPanoFileModelToAccountExport(model.PanoFile{ID: 9, Filename: "c.pdf", MimeType: "application/pdf", SizeBytes: 3, Linked: true}, "u")
	if want := (entity.AccountExportFile{ID: "00000000009", Name: "c.pdf", Type: "application/pdf", Size: 3, URL: "u", Linked: true}); got != want {
		t.Errorf("is %+v, want %+v", got, want)
	}
}
