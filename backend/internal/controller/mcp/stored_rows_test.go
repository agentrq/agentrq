// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"gorm.io/datatypes"
)

// storedMessages is a task's messages as the app hands them to the server:
// the rows the database keeps, mapped to entities.
func storedMessages(rows []model.Message) []entity.Message {
	out := make([]entity.Message, len(rows))
	for i, m := range rows {
		out[i] = modelMapper.FromMessageModelToMessageEntity(m)
	}
	return out
}

// storedAttachments is a task's attachments as the app hands them to the
// server: the JSON the database keeps, mapped to entities.
func storedAttachments(raw string) []entity.Attachment {
	return modelMapper.FromTaskModelToTaskEntity(model.Task{Attachments: datatypes.JSON(raw)}).Attachments
}
