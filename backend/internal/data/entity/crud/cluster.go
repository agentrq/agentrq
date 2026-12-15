// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"slices"
	"time"
)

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

// ClusterMembers is the cluster's live list as the database holds it: its
// clock, the list in force (nil before the first takes effect) and the next
// one published, nil when none is waiting.
type ClusterMembers struct {
	Now     time.Time
	Current *ClusterMemberList
	Next    *ClusterMemberList
}

// ClusterMemberList is one numbered list of live instances, in force from
// EffectiveAt until the next one's. A published list never changes.
type ClusterMemberList struct {
	Epoch       int64
	EffectiveAt time.Time
	Members     []ClusterMember
}

// Has reports whether the list names m at m's addresses: an instance back
// under its id at a new address is not in a list that sends its traffic to
// the old one. False for no list.
func (l *ClusterMemberList) Has(m ClusterMember) bool {
	return l != nil && slices.Contains(l.Members, m)
}

// ClusterMember is one live instance: the address the cluster proxy sends
// public traffic to, and its internal listener's.
type ClusterMember struct {
	ID           string
	UpstreamAddr string
	InternalAddr string
}
