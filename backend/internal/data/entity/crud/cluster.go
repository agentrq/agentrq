// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"slices"
	"time"
)

// The kinds of a ClusterNotice.
const (
	// ClusterNoticeEvent is a live event, for the account's open pages.
	ClusterNoticeEvent = "event"
	// ClusterNoticeCRUD is a CRUD event, for the consumers that hold state
	// in the owner's memory.
	ClusterNoticeCRUD = "crud"
	// ClusterNoticeFence is a notice an instance sends itself after joining
	// an account: what it receives after it was committed after the join.
	ClusterNoticeFence = "fence"
)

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

// ClusterNotice is an event one instance made for an account another
// instance owns, sent to every instance through the shared database, and
// applied only by the owner.
type ClusterNotice struct {
	// ID is unique to this notice: a receiver applies an id at most once.
	ID string
	// Origin is the instance that made it.
	Origin string
	// Account is the user it is for.
	Account int64
	// Kind is ClusterNoticeEvent, ClusterNoticeCRUD or ClusterNoticeFence.
	Kind string
	// Row, when not zero, is where the notice's whole body waits, too
	// large to send inline; the rest but the header is then empty.
	Row int64
	// WorkspaceID is the workspace stream an event is also for; zero for
	// none.
	WorkspaceID int64
	// Event is an event's JSON, compact, as the bus sends it.
	Event []byte
	// CRUD is a CRUD event; its UserID is Account.
	CRUD CRUDEvent
}

// ClusterBeat is an instance's heartbeat as its membership judges it.
type ClusterBeat struct {
	// Changed is false when another live instance holds the row.
	Changed bool
	// StartedAt changes when a beat found the instance's row gone.
	StartedAt time.Time
	// SeenAt is the beat's own time, by the database's clock.
	SeenAt time.Time
}

// ClusterMembers is the cluster's live list as the database holds it: its
// clock, the list in force (nil before the first takes effect) and the next
// one published, nil when none is waiting.
type ClusterMembers struct {
	Now     time.Time
	Current *ClusterMemberList
	Next    *ClusterMemberList
	// FormerAccounts are the accounts that got a new id, for the cluster
	// proxy to read a former id as the one now.
	FormerAccounts []FormerAccount
}

// FormerAccount is an id an account had, and the account's id now.
type FormerAccount struct {
	Former  int64
	Account int64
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

// ClusterNodeLease is the idgen node number this instance holds in the
// database, in cluster mode: leased, or registered from idgen.node.
type ClusterNodeLease struct {
	// Node is 1-1023.
	Node uint16
	// Holder names this host: cluster.instanceId, else the host name.
	Holder string
	// Pinned is true for a number idgen.node set, false for a leased one.
	Pinned bool
}

// ClusterInstance is a live instance as its latest beat has it.
type ClusterInstance struct {
	ID           string
	UpstreamAddr string
	StartedAt    time.Time
	LastSeen     time.Time
	// Draining is true once it is shutting down: the next list leaves it out.
	Draining bool
}

// ClusterInstances are the instances that beat within the live window,
// ordered by id, and the database's clock they were read at.
type ClusterInstances struct {
	Now       time.Time
	Instances []ClusterInstance
}

// ClusterStatus is cluster mode as it is in effect on this instance, for
// the admin's read-only view.
type ClusterStatus struct {
	Self ClusterSelf
	// Now is the database's clock, which LastSeen is measured against; zero
	// when the instances could not be read.
	Now       time.Time
	Instances []ClusterInstanceStatus
	Settings  ClusterSettings
}

// ClusterSelf is this instance, as it was set up at start.
type ClusterSelf struct {
	InstanceID   string
	UpstreamAddr string
	InternalAddr string
	StartedAt    time.Time
	// Lease is nil when this instance holds no node in the database.
	Lease *ClusterNodeLease
}

// ClusterInstanceStatus is a live instance, marked when it is this one.
type ClusterInstanceStatus struct {
	ClusterInstance
	Self bool
}

// ClusterSettings are the settings in effect. The secrets are only said
// to be set or not: never their value, length or a mask.
type ClusterSettings struct {
	SecretSet         bool
	SecretPreviousSet bool
	TrustedProxies    []string
	// Stores are the blob stores cluster mode keeps in S3, in order.
	Stores []ClusterStore
}

// ClusterStore is one blob store and the storage it is on.
type ClusterStore struct {
	Name    string
	Storage string
}
