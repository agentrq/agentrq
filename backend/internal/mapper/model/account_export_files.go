// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromAttachmentsToAccountExport lists a row's attachments for an export, link
// answering where each can be read by its id and the link saved with it.
func FromAttachmentsToAccountExport(raw datatypes.JSON, link func(id, saved string) string) []entity.AccountExportFile {
	var atts []entity.Attachment
	if len(raw) == 0 || json.Unmarshal(raw, &atts) != nil {
		return nil
	}
	out := make([]entity.AccountExportFile, len(atts))
	for i, a := range atts {
		out[i] = entity.AccountExportFile{ID: a.ID, Name: a.Filename, Type: a.MimeType, Size: a.Size, URL: link(a.ID, a.URL)}
	}
	return out
}

// FromPanoFileModelToAccountExport is a doc's file in an export, read at url.
func FromPanoFileModelToAccountExport(f model.PanoFile, url string) entity.AccountExportFile {
	return entity.AccountExportFile{ID: monoflake.ID(f.ID).String(), Name: f.Filename, Type: f.MimeType, Size: int64(f.SizeBytes), URL: url, Linked: f.Linked}
}
