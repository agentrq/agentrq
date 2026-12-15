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

	// ClusterNotice is a notification instances send each other through
	// the shared database: an event for Account, in decimal, made on Origin
	// and applied only by the account's owner. ID is unique to it. Kind is
	// "event", with Event and WorkspaceID, or "crud", with the CRUD event's
	// codes and decimal ids. Row, in decimal, says the whole notice waits in
	// that row instead, too large to send inline.
	ClusterNotice struct {
		ID           string          `json:"id"`
		Origin       string          `json:"origin"`
		Account      string          `json:"account"`
		Kind         string          `json:"kind"`
		Row          string          `json:"row,omitempty"`
		WorkspaceID  string          `json:"workspaceId,omitempty"`
		Event        json.RawMessage `json:"event,omitempty"`
		Action       int             `json:"action,omitempty"`
		ResourceType int             `json:"resourceType,omitempty"`
		ResourceID   string          `json:"resourceId,omitempty"`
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

	// ClusterSlackAccount is the body of POST /internal/v1/slack/account: a
	// request Slack signed to path, its Content-Type, X-Slack-Request-Timestamp
	// and X-Slack-Signature, and its raw body in standard base64.
	ClusterSlackAccount struct {
		Path        string `json:"path"`
		ContentType string `json:"contentType"`
		Timestamp   string `json:"timestamp"`
		Signature   string `json:"signature"`
		Body        string `json:"body"`
	}

	// ClusterSlackAccountAnswer answers it: the account the request acts
	// for, in decimal; empty when it acts for none.
	ClusterSlackAccountAnswer struct {
		Account string `json:"account"`
	}

	// ClusterError is the one refusal of an internal call that says why: a
	// protocol this instance does not speak.
	ClusterError struct {
		Error string `json:"error"`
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
