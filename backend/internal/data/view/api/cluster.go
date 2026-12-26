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
	// FormerAccounts name the accounts that got a new id, left out when none
	// did.
	ClusterMembers struct {
		Now            string                 `json:"now"`
		Current        *ClusterMemberList     `json:"current"`
		Next           *ClusterMemberList     `json:"next"`
		FormerAccounts []ClusterFormerAccount `json:"formerAccounts,omitempty"`
	}

	// ClusterFormerAccount is an id an account had, and its id now, both in
	// decimal.
	ClusterFormerAccount struct {
		Former  string `json:"former"`
		Account string `json:"account"`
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

// AdminCluster answers GET /admin/v1/cluster: cluster mode as it is in
// effect on the instance that answers. Times are RFC 3339 in UTC.
type AdminCluster struct {
	Self AdminClusterSelf `json:"self"`
	// Now is the database's clock, which lastSeen is measured against;
	// empty when there is no live list.
	Now       string                 `json:"now"`
	Instances []AdminClusterInstance `json:"instances"`
	Settings  AdminClusterSettings   `json:"settings"`
}

// AdminClusterSelf is the instance that answers.
type AdminClusterSelf struct {
	InstanceID   string `json:"instanceId"`
	UpstreamAddr string `json:"upstreamAddr"`
	InternalAddr string `json:"internalAddr"`
	StartedAt    string `json:"startedAt"`
	// Node is null when the instance holds no node in the database.
	Node *AdminClusterNode `json:"node"`
}

// AdminClusterNode is the id-generator node the instance holds.
type AdminClusterNode struct {
	Number uint16 `json:"number"`
	Holder string `json:"holder"`
	// Pinned is true for a node idgen.node set, false for a leased one.
	Pinned bool `json:"pinned"`
}

// AdminClusterInstance is one live instance.
type AdminClusterInstance struct {
	ID           string `json:"id"`
	UpstreamAddr string `json:"upstreamAddr"`
	StartedAt    string `json:"startedAt"`
	LastSeen     string `json:"lastSeen"`
	Draining     bool   `json:"draining"`
	// Self marks the instance that answers.
	Self bool `json:"self"`
}

// AdminClusterSettings are the settings in effect. A secret is only said
// to be set: never its value, length or a mask.
type AdminClusterSettings struct {
	SecretSet         bool                `json:"secretSet"`
	SecretPreviousSet bool                `json:"secretPreviousSet"`
	TrustedProxies    []string            `json:"trustedProxies"`
	Stores            []AdminClusterStore `json:"stores"`
}

// AdminClusterStore is one blob store and the storage it is on.
type AdminClusterStore struct {
	Name    string `json:"name"`
	Storage string `json:"storage"`
}
