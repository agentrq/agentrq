// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	_ "embed"
	"html/template"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

//go:embed unsubscribe.html.tmpl
var unsubscribeHTML string

var unsubscribeTemplate = template.Must(template.New("unsubscribe").Parse(unsubscribeHTML))

type unsubscribePage struct{ Heading, Words, Button string }

var unsubscribePages = map[entity.UnsubscribeState]unsubscribePage{
	entity.UnsubscribeAsk:      {"Unsubscribe from news?", "You will get no more news, tips or questions from the team behind this server. Service emails, about terms and security, still come.", "Unsubscribe"},
	entity.UnsubscribeDone:     {"You are unsubscribed", "You will get no more news, tips or questions from the team behind this server. You can turn it on again in Settings.", ""},
	entity.UnsubscribeFailed:   {"That did not work", "You are still subscribed. Please try again.", "Try again"},
	entity.UnsubscribeTestLink: {"This is a test email", "In the email people get, this link unsubscribes them.", ""},
	entity.UnsubscribeBadLink:  {"This link does not work", "It may have been cut off. Open it again from the email, or turn news off in Settings.", ""},
}

// FromUnsubscribeStateEntityToHTTPResponse is the page of an unsubscribe link.
func FromUnsubscribeStateEntityToHTTPResponse(state entity.UnsubscribeState) []byte {
	var out bytes.Buffer
	// It writes to memory, from data the template always takes.
	_ = unsubscribeTemplate.Execute(&out, unsubscribePages[state])
	return out.Bytes()
}
