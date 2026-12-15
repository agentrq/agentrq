// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ClusterConnections are the agent streams open across the cluster, by
// base62 user id as mcp.Manager.ConnectionsByUser keys them, and the
// instances they were counted on.
type ClusterConnections struct {
	ByUser    map[string]int
	Instances []string
	Missing   []string
	// Partial is true when an instance's count is stale, or the counts
	// could not be read: ByUser then leaves out what they hold.
	Partial bool
}

// ClusterSlackAccountRequest is a request Slack signed, which the cluster
// proxy asks this instance the account of before it routes it.
type ClusterSlackAccountRequest struct {
	// Path is the public path Slack sent it to.
	Path        string
	ContentType string
	// Timestamp and Signature are Slack's X-Slack-Request-Timestamp and
	// X-Slack-Signature.
	Timestamp string
	Signature string
	// Body is Slack's raw body.
	Body []byte
}

// ClusterDeliverRequest is a live event one instance forwards, through the
// cluster proxy, to the instance that owns the account.
type ClusterDeliverRequest struct {
	// Account is the user whose account stream it is for.
	Account int64
	// WorkspaceID is the workspace stream it is also for; zero for none.
	WorkspaceID int64
	// Event is the event's JSON, compact, as the bus sends it.
	Event []byte
}

// ClusterCRUDRequest is a CRUD event one instance sends, through the cluster
// proxy, to the instance that owns its account, so the consumers that hold
// state in memory run there.
type ClusterCRUDRequest struct {
	// Origin is the instance the event was made on.
	Origin string
	// Event is the event; its UserID is the account it is for.
	Event CRUDEvent
}
