// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
)

// elicitModeSecret is the elicit mode whose question is a single-use link to
// an AgentRQ page where the human saves a secret. The agent gets back only
// the secret's name.
const elicitModeSecret = "secret"

// SecretAsker opens a request for a secret and returns its link;
// secret.Controller is one.
type SecretAsker interface {
	Ask(ctx context.Context, ask entity.SecretAsk) (string, error)
}

// SetSecrets gives the server where an agent's requests for a secret are
// kept. Called before the server is handed out, never after; without it,
// mode 'secret' is refused.
func (ps *WorkspaceServer) SetSecrets(s SecretAsker) {
	ps.secrets = s
}

// askForSecret makes the link a secret's question carries, bound to the
// workspace's owner and expiring with the question, and puts it and the
// question's id in metadata. It returns the refusal to answer with, if any.
func (ps *WorkspaceServer) askForSecret(ctx context.Context, taskID int64, params ElicitParams, metadata map[string]any, timeout time.Duration) *mcp.CallToolResult {
	requestID := monoflake.ID(ps.idgen.NextID()).String()
	url, err := ps.secrets.Ask(ctx, entity.SecretAsk{
		UserID: monoflake.IDFromBase62(ps.userID).Int64(), WorkspaceID: ps.workspaceID, TaskID: taskID,
		Name: params.SecretName, Message: params.Message, ElicitationID: requestID, ExpiresAt: time.Now().Add(timeout),
	})
	if err != nil {
		text := "failed to ask for the secret"
		var refused *entity.SecretError
		if errors.As(err, &refused) {
			text = refused.Message
		}
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	}
	metadata["requestId"] = requestID
	metadata["url"] = url
	return nil
}
