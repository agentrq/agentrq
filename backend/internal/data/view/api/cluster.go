// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "encoding/json"

type (
	// ClusterPing answers agentrq-rp's GET /internal/v1/ping: which instance
	// it reached, and the protocol it speaks.
	ClusterPing struct {
		InstanceID string `json:"instanceId"`
		Protocol   string `json:"protocol"`
	}

	// ClusterDeliver is the body of POST /internal/v1/deliver: a live event
	// for the account X-AgentRQ-Account names. WorkspaceID, in decimal, is
	// the workspace stream it is also for; empty for none.
	ClusterDeliver struct {
		WorkspaceID string          `json:"workspaceId,omitempty"`
		Event       json.RawMessage `json:"event"`
	}

	// ClusterError is the one refusal of an internal call that says why: a
	// protocol this instance does not speak.
	ClusterError struct {
		Error string `json:"error"`
	}
)
