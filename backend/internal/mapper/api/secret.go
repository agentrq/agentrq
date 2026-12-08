// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// FromHTTPBodyToSecretValueRequest reads a secret's name and value, or nil
// when the body is not one.
func FromHTTPBodyToSecretValueRequest(body []byte) *view.SecretValueRequest {
	var v view.SecretValueRequest
	if err := json.Unmarshal(body, &v); err != nil {
		return nil
	}
	return &v
}

func fromSecretUses(uses []entity.SecretUse) []view.SecretUse {
	out := make([]view.SecretUse, len(uses))
	for i, u := range uses {
		out[i] = view.SecretUse{Kind: u.Kind, ID: monoflake.ID(u.ID).String(), Name: u.Name}
	}
	return out
}

// FromSecretEntityToSecretView renders a secret, never with a value.
func FromSecretEntityToSecretView(e entity.Secret) view.Secret {
	return view.Secret{
		ID: monoflake.ID(e.ID).String(), Name: e.Name, UsedBy: fromSecretUses(e.UsedBy),
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// FromSecretEntityToHTTPResponse renders one secret as a response body.
func FromSecretEntityToHTTPResponse(e entity.Secret) []byte {
	b, _ := json.Marshal(FromSecretEntityToSecretView(e))
	return b
}

// FromSecretEntitiesToHTTPResponse renders the account's secrets.
func FromSecretEntitiesToHTTPResponse(es []entity.Secret) []byte {
	v := view.ListSecretsResponse{Secrets: make([]view.Secret, len(es))}
	for i, e := range es {
		v.Secrets[i] = FromSecretEntityToSecretView(e)
	}
	b, _ := json.Marshal(v)
	return b
}

// FromSecretRequestEntityToHTTPResponse renders a request for a secret.
func FromSecretRequestEntityToHTTPResponse(e entity.SecretRequest) []byte {
	b, _ := json.Marshal(view.SecretRequest{
		Name: e.Name, Message: e.Message, WorkspaceID: monoflake.ID(e.WorkspaceID).String(),
		TaskID: monoflake.ID(e.TaskID).String(), ExpiresAt: e.ExpiresAt, Exists: e.Exists, UsedBy: fromSecretUses(e.UsedBy),
	})
	return b
}

// FromSecretRequestAnswerToHTTPResponse renders a request answered.
func FromSecretRequestAnswerToHTTPResponse(e entity.SecretRequest, agentWaiting bool) []byte {
	b, _ := json.Marshal(view.SecretRequestAnswer{
		Name: e.Name, AgentWaiting: agentWaiting,
		WorkspaceID: monoflake.ID(e.WorkspaceID).String(), TaskID: monoflake.ID(e.TaskID).String(),
	})
	return b
}
