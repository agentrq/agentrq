// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromMailStatusEntityToHTTPResponse is how sending email stands.
func FromMailStatusEntityToHTTPResponse(s entity.MailStatus) []byte {
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	b, _ := json.Marshal(view.AdminMailStatus{
		SetUp: s.SetUp, FailingSince: at(s.FailingSince), LastFailedAt: at(s.LastFailedAt), Reason: s.Reason, TestAddress: s.TestAddress,
	})
	return b
}

// FromHTTPRequestToSendTestEmailRequestEntity reads a test email's request,
// which may have no body; nil for one that is not JSON.
func FromHTTPRequestToSendTestEmailRequestEntity(c fiber.Ctx) *entity.SendTestEmailRequest {
	var rq view.SendTestEmailRequest
	if body := c.BodyRaw(); len(body) > 0 {
		if err := json.Unmarshal(body, &rq); err != nil {
			return nil
		}
	}
	return &entity.SendTestEmailRequest{To: rq.To}
}

// FromSentTestEmailToHTTPResponse says where the test email went.
func FromSentTestEmailToHTTPResponse(to string) []byte {
	b, _ := json.Marshal(view.SendTestEmailResponse{SentTo: to})
	return b
}
