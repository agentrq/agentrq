// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromTerminalTextEntityToView maps what a workspace's terminals showed.
func FromTerminalTextEntityToView(t entity.TerminalText) view.TerminalText {
	var v view.TerminalText
	if t.Question != "" {
		v.Question, v.QuestionSessionID = t.Question, monoflake.ID(t.QuestionSessionID).String()
	}
	if t.Screen != "" {
		at := t.ScreenAt
		v.Screen, v.ScreenSessionID, v.ScreenAt = t.Screen, monoflake.ID(t.ScreenSessionID).String(), &at
	}
	return v
}

// FromTerminalTextEntityToHTTPResponse is that as a response body.
func FromTerminalTextEntityToHTTPResponse(t entity.TerminalText) []byte {
	b, _ := json.Marshal(FromTerminalTextEntityToView(t))
	return b
}
