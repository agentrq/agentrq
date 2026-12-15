// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// ClusterNodeLease is one idgen node number's holder, in cluster mode. Not
// in Migrated: the table is created only in cluster mode, by its own DDL.
type ClusterNodeLease struct {
	// Node is 1-1023: the table refuses any other.
	Node int64
	// Holder names the host: cluster.instanceId, else the host name.
	Holder string
	// Token is the holding process's own random token.
	Token string
	// ExpiresAt is the database's clock.
	ExpiresAt  time.Time
	ReleasedAt *time.Time
	// Pinned marks a number a configured idgen.node registered: leasing
	// never picks it.
	Pinned bool
}

// TableName is the lease table.
func (ClusterNodeLease) TableName() string { return "cluster_node_leases" }

// ClusterNodeLeaseCandidates are the numbers a claim may take: a holder's
// own number, and a free one. Either may be absent.
type ClusterNodeLeaseCandidates struct {
	// Own is the holder's own unpinned number, nil when it has none: one
	// that lapsed first, then the most recent.
	Own *int64
	// OwnLive is whether Own is still live, under any token.
	OwnLive bool
	// Free is one never held, else the one lapsed longest past the
	// quarantine, never a pinned one; nil when none is.
	Free *int64
}

// ClusterNodeLeaseState is who holds a number, as one claim reads it.
type ClusterNodeLeaseState struct {
	Holder string
	Live   bool
	// FreeAt is when another holder may take it: its expiry plus the
	// quarantine, by the database's clock.
	FreeAt time.Time
}
