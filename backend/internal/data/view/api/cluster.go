// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

type (
	// ClusterPing answers the cluster proxy's GET /internal/v1/ping: which instance
	// it reached, and the protocol it speaks.
	ClusterPing struct {
		InstanceID string `json:"instanceId"`
		Protocol   string `json:"protocol"`
	}

	// ClusterRelease answers the cluster proxy's POST
	// /internal/v1/accounts/{id}/release: the account, in the protocol's
	// decimal, and what releasing it ended here. Both are 0 for an account
	// that held nothing.
	ClusterRelease struct {
		Account    string `json:"account"`
		ACPLinks   int    `json:"acpLinks"`
		MCPServers int    `json:"mcpServers"`
	}

	// ClusterError is the one refusal of an internal call that says why: a
	// protocol this instance does not speak.
	ClusterError struct {
		Error string `json:"error"`
	}

	// ClusterConnections answers GET /internal/v1/connections: the agent
	// streams open on this instance, by decimal account key.
	ClusterConnections struct {
		Instance  string         `json:"instance"`
		ByAccount map[string]int `json:"byAccount"`
	}

	// ClusterFanoutConnections is the cluster proxy's answer to GET
	// /internal/v1/fanout/connections: every answering instance's streams,
	// summed by account, and the instances that did not answer.
	ClusterFanoutConnections struct {
		ByAccount map[string]int `json:"byAccount"`
		Instances []string       `json:"instances"`
		Missing   []string       `json:"missing"`
	}
)
