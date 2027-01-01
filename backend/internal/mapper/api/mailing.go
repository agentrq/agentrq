// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func mailingText(v view.AdminMailingText) entity.MailingText {
	return entity.MailingText{Kind: v.Kind, Subject: v.Subject, Body: v.Body}
}

// FromHTTPRequestToMailingTextEntity reads what an admin wrote; nil for a body
// that is not JSON.
func FromHTTPRequestToMailingTextEntity(c fiber.Ctx) *entity.MailingText {
	var rq view.AdminMailingText
	if json.Unmarshal(c.BodyRaw(), &rq) != nil {
		return nil
	}
	out := mailingText(rq)
	return &out
}

// FromHTTPRequestToTestMailingRequestEntity reads a mailing's test; nil for a
// body that is not JSON.
func FromHTTPRequestToTestMailingRequestEntity(c fiber.Ctx) *entity.TestMailingRequest {
	var rq view.AdminMailingTestRequest
	if json.Unmarshal(c.BodyRaw(), &rq) != nil {
		return nil
	}
	return &entity.TestMailingRequest{To: rq.To, Mail: mailingText(rq.AdminMailingText)}
}

// FromHTTPRequestToMailingRateEntity reads a new pace; false for a body that
// is not JSON.
func FromHTTPRequestToMailingRateEntity(c fiber.Ctx) (int, bool) {
	var rq view.AdminMailingRate
	err := json.Unmarshal(c.BodyRaw(), &rq)
	return rq.PerMinute, err == nil
}

// FromMailingPreviewEntityToHTTPResponse is the email as it goes out.
func FromMailingPreviewEntityToHTTPResponse(p entity.MailingPreview) []byte {
	out := view.AdminMailingPreview{Subject: p.Subject, Text: p.Text, HTML: p.HTML, Name: p.Name}
	if w := p.WithoutName; w != nil {
		out.WithoutName = &view.AdminMailingPreview{Subject: w.Subject, Text: w.Text, HTML: w.HTML}
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTestedMailingEntityToHTTPResponse says where a mailing's test went.
func FromTestedMailingEntityToHTTPResponse(t entity.TestedMailing) []byte {
	b, _ := json.Marshal(view.AdminMailingTested{ID: monoflake.ID(t.ID).String(), SentTo: t.SentTo, Recipients: t.Recipients, WithoutName: t.WithoutName})
	return b
}

func mailingView(m entity.Mailing) view.AdminMailing {
	out := view.AdminMailing{
		ID: monoflake.ID(m.ID).String(), Kind: m.Kind, Subject: m.Subject, StartedAt: m.StartedAt,
		Recipients: m.Recipients, Sent: m.Sent, Open: m.Open, Sending: m.Sending, Failed: m.Failed, Unsure: m.Unsure,
	}
	if !m.StoppedAt.IsZero() {
		out.StoppedAt = &m.StoppedAt
	}
	return out
}

// FromMailingEntityToHTTPResponse is one mailing.
func FromMailingEntityToHTTPResponse(m entity.Mailing) []byte {
	b, _ := json.Marshal(mailingView(m))
	return b
}

// FromMailingOverviewEntityToHTTPResponse is the admin page of the mailings.
func FromMailingOverviewEntityToHTTPResponse(o entity.MailingOverview) []byte {
	out := view.AdminMailings{
		SetUp: o.SetUp, TestAddress: o.TestAddress, Recipients: o.Recipients, NewsRecipients: o.NewsRecipients, NewsToAll: o.NewsToAll, NewsLacks: o.NewsLacks, PerMinute: o.PerMinute,
		Mailings: make([]view.AdminMailing, len(o.Mailings)),
	}
	for i, m := range o.Mailings {
		out.Mailings[i] = mailingView(m)
	}
	b, _ := json.Marshal(out)
	return b
}
