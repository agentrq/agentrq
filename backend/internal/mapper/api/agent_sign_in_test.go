// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromAgentSignInEntityToHTTPResponse(t *testing.T) {
	got := string(FromAgentSignInEntityToHTTPResponse(&entity.AgentSignIn{Agent: "codex-acp", Ways: []entity.AgentSignInWay{
		{ID: "chat-gpt-device-code", Kind: "link", Name: "ChatGPT account"},
		{ID: "api-key", Kind: "key", Name: "API key", KeyLabel: "OpenAI API key", KeyLink: "https://platform.openai.com/api-keys", Saved: true},
	}}))
	want := `{"agent":"codex-acp","ways":[{"id":"chat-gpt-device-code","kind":"link","name":"ChatGPT account","saved":false},` +
		`{"id":"api-key","kind":"key","name":"API key","keyLabel":"OpenAI API key","keyLink":"https://platform.openai.com/api-keys","saved":true}]}`
	if got != want {
		t.Errorf("body = %s\nwant %s", got, want)
	}
	if got := string(FromAgentSignInEntityToHTTPResponse(nil)); got != `{"agent":"","ways":[]}` {
		t.Errorf("nil = %s", got)
	}
}
