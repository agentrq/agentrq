// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// FromHTTPRequestToSendPermissionVerdictRequestEntity reads the task from the path and the
// answer from the body; nil when the body cannot be read, or names a card by
// something that is no id.
func FromHTTPRequestToSendPermissionVerdictRequestEntity(c fiber.Ctx) *entity.PermissionVerdict {
	var rq view.SendPermissionVerdictRequest
	if err := c.Bind().Body(&rq); err != nil {
		return nil
	}
	cardID := monoflake.IDFromBase62(rq.MessageID).Int64()
	if rq.MessageID != "" && cardID == 0 {
		return nil
	}
	return &entity.PermissionVerdict{
		TaskID:    monoflake.IDFromBase62(c.Params("taskID")).Int64(),
		CardID:    cardID,
		RequestID: rq.RequestID,
		Behavior:  rq.Behavior,
		DecidedBy: rq.DecidedBy,
	}
}
