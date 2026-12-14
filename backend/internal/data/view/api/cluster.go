// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "encoding/json"

type (
	// ClusterPing answers the cluster proxy's GET /internal/v1/ping: which instance
	// it reached, and the protocol it speaks.
	ClusterPing struct {
		InstanceID string `json:"instanceId"`
		Protocol   string `json:"protocol"`
	}

	// ClusterDeliver is the body of POST /internal/v1/deliver: a live event
	// for Account, in decimal, which must be the signed X-AgentRQ-Account.
	// WorkspaceID, in decimal, is the workspace stream it is also for; empty
	// for none.
	ClusterDeliver struct {
		Account     string          `json:"account"`
		WorkspaceID string          `json:"workspaceId,omitempty"`
		Event       json.RawMessage `json:"event"`
	}

	// ClusterCRUD is the body of POST /internal/v1/crud: a CRUD event for
	// Account, in decimal, which must be the signed X-AgentRQ-Account. Origin
	// is the instance that made it. Ids are decimal; action and resourceType
	// are the event's own codes.
	ClusterCRUD struct {
		Account      string `json:"account"`
		Origin       string `json:"origin"`
		Action       int    `json:"action"`
		WorkspaceID  string `json:"workspaceId,omitempty"`
		ResourceType int    `json:"resourceType"`
		ResourceID   string `json:"resourceId"`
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

	// ClusterMembers answers GET /internal/v1/members: the database's clock,
	// the live list in force and the one published to take its place, null
	// when there is none. Times are RFC 3339 with nanoseconds, in UTC.
	ClusterMembers struct {
		Now     string             `json:"now"`
		Current *ClusterMemberList `json:"current"`
		Next    *ClusterMemberList `json:"next"`
	}

	// ClusterMemberList is one numbered list of live instances, in force
	// from EffectiveAt.
	ClusterMemberList struct {
		Epoch       int64           `json:"epoch"`
		EffectiveAt string          `json:"effectiveAt"`
		Members     []ClusterMember `json:"members"`
	}

	// ClusterMember is one instance in a list: its id, the address public
	// traffic reaches it on, and its internal listener's.
	ClusterMember struct {
		ID           string `json:"id"`
		UpstreamAddr string `json:"upstreamAddr"`
		InternalAddr string `json:"internalAddr"`
	}
)
