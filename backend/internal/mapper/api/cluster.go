// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strconv"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromClusterPingToHTTPResponse is the answer to an internal ping.
func FromClusterPingToHTTPResponse(instanceID, protocol string) []byte {
	b, _ := json.Marshal(view.ClusterPing{InstanceID: instanceID, Protocol: protocol})
	return b
}

// FromClusterReleaseToHTTPResponse is the answer to an account's release.
func FromClusterReleaseToHTTPResponse(account int64, acpLinks, mcpServers int) []byte {
	b, _ := json.Marshal(view.ClusterRelease{Account: strconv.FormatInt(account, 10), ACPLinks: acpLinks, MCPServers: mcpServers})
	return b
}

// FromClusterErrorToHTTPResponse is the body of an internal call's refusal.
func FromClusterErrorToHTTPResponse(code string) []byte {
	b, _ := json.Marshal(view.ClusterError{Error: code})
	return b
}
