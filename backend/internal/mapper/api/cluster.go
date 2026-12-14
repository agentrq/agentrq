// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strconv"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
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

// FromClusterConnectionsToHTTPResponse answers GET /internal/v1/connections
// with byUser, the streams by base62 user id, keyed by the account's decimal
// id as protocol 1 writes every account key.
func FromClusterConnectionsToHTTPResponse(instanceID string, byUser map[string]int) []byte {
	out := view.ClusterConnections{Instance: instanceID, ByAccount: make(map[string]int, len(byUser))}
	for userID, n := range byUser {
		out.ByAccount[strconv.FormatInt(monoflake.IDFromBase62(userID).Int64(), 10)] += n
	}
	b, _ := json.Marshal(out)
	return b
}

// FromClusterFanoutHTTPResponseToClusterConnectionsEntity reads
// the cluster proxy's fan-out answer, its decimal account keys back to base62 user
// ids. Nil if the answer cannot be read, or names an account that is not a
// positive decimal id. Partial is set when it names a missing instance.
func FromClusterFanoutHTTPResponseToClusterConnectionsEntity(body []byte) *entity.ClusterConnections {
	var in view.ClusterFanoutConnections
	if err := json.Unmarshal(body, &in); err != nil {
		return nil
	}
	out := &entity.ClusterConnections{
		ByUser:    make(map[string]int, len(in.ByAccount)),
		Instances: in.Instances,
		Missing:   in.Missing,
		Partial:   len(in.Missing) > 0,
	}
	for key, n := range in.ByAccount {
		account, err := strconv.ParseInt(key, 10, 64)
		if err != nil || account <= 0 {
			return nil
		}
		out.ByUser[monoflake.ID(account).String()] += n
	}
	if out.Instances == nil {
		out.Instances = []string{}
	}
	if out.Missing == nil {
		out.Missing = []string{}
	}
	return out
}
