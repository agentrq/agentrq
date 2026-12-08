// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

// Secret is one of the account's secrets. A value is never sent back.
type Secret struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	UsedBy    []SecretUse `json:"usedBy"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

// SecretUse is what reads a secret: kind "hookRegistration", its id and name.
type SecretUse struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListSecretsResponse is the account's secrets, by name.
type ListSecretsResponse struct {
	Secrets []Secret `json:"secrets"`
}

// SecretValueRequest adds a secret (name and value) or gives one a new
// value (value only).
type SecretValueRequest struct {
	Name  string `json:"name,omitempty"`
	Value string `json:"value"`
}

// SecretRequest is an agent's open request for a secret, as its page shows
// it.
type SecretRequest struct {
	Name        string      `json:"name"`
	Message     string      `json:"message"`
	WorkspaceID string      `json:"workspaceId"`
	TaskID      string      `json:"taskId"`
	ExpiresAt   time.Time   `json:"expiresAt"`
	Exists      bool        `json:"exists"`
	UsedBy      []SecretUse `json:"usedBy"`
}

// SecretRequestAnswer is the request answered: the secret's name, and
// whether the agent was still waiting to be told it.
type SecretRequestAnswer struct {
	Name         string `json:"name"`
	AgentWaiting bool   `json:"agentWaiting"`
	WorkspaceID  string `json:"workspaceId"`
	TaskID       string `json:"taskId"`
}
