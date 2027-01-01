// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromMailingModelToEntity is a mailing with none of its emails counted.
func FromMailingModelToEntity(m model.Mailing) entity.Mailing {
	out := entity.Mailing{ID: m.ID, Kind: m.Kind, Subject: m.Subject, Recipients: m.Recipients}
	if m.StartedAt != nil {
		out.StartedAt = *m.StartedAt
	}
	if m.StoppedAt != nil {
		out.StoppedAt = *m.StoppedAt
	}
	return out
}

// FromMailingCountsModelsToEntities are mailings and how their emails stand.
func FromMailingCountsModelsToEntities(rows []model.MailingCounts) []entity.Mailing {
	out := make([]entity.Mailing, len(rows))
	for i, r := range rows {
		out[i] = FromMailingModelToEntity(r.Mailing)
		out[i].Sent, out[i].Open, out[i].Sending, out[i].Failed, out[i].Unsure = r.Sent, r.Open, r.Sending, r.Failed, r.Unsure
	}
	return out
}

// FromMailingModelToTextEntity is what a mailing says.
func FromMailingModelToTextEntity(m model.Mailing) entity.MailingText {
	return entity.MailingText{Kind: m.Kind, Subject: m.Subject, Body: m.Body}
}

// FromMailingTextEntityToDraftModel is the draft of a tested text.
func FromMailingTextEntityToDraftModel(id, adminID int64, t entity.MailingText) model.Mailing {
	return model.Mailing{ID: id, AdminID: adminID, Kind: t.Kind, Subject: t.Subject, Body: t.Body}
}

// FromMailingClaimModelToEntity is a claimed email; nil where none is.
func FromMailingClaimModelToEntity(c *model.MailingClaim) *entity.MailingClaim {
	if c == nil {
		return nil
	}
	return &entity.MailingClaim{MailingID: c.MailingID, UserID: c.UserID, Tries: c.Tries, Held: c.Held}
}

// FromMailingClaimEntityToModel is the claim as the repository takes it.
func FromMailingClaimEntityToModel(c entity.MailingClaim) model.MailingClaim {
	return model.MailingClaim{MailingID: c.MailingID, UserID: c.UserID, Tries: c.Tries, Held: c.Held}
}

// FromEmailStateEntityToModel is what became of an email, as a row says it.
func FromEmailStateEntityToModel(s entity.EmailState) string {
	switch s {
	case entity.EmailSent:
		return model.DeliverySent
	case entity.EmailFailed:
		return model.DeliveryFailed
	case entity.EmailUnsure:
		return model.DeliveryUnsure
	}
	return model.DeliveryOpen
}
