// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// ClusterInstanceRow is what an instance's beat writes to its row of
// cluster_instances. Not in Migrated: membership creates its tables itself,
// in cluster mode only.
type ClusterInstanceRow struct {
	InstanceID   string
	UpstreamAddr string
	InternalAddr string
	// Draining leaves the instance out of the next list.
	Draining bool
}

// ClusterStoredMember is a member as a list's jsonb holds it. The json
// names are stored: they must never change.
type ClusterStoredMember struct {
	ID           string `json:"id"`
	UpstreamAddr string `json:"upstreamAddr"`
	InternalAddr string `json:"internalAddr"`
}

// ClusterMemberListRow is one row of cluster_member_lists, its members
// decoded.
type ClusterMemberListRow struct {
	Epoch       int64
	EffectiveAt time.Time
	Members     []ClusterStoredMember
}

// ClusterMemberLists is one read of the lists: the database's clock, the
// list in force and the one waiting, each nil when there is none.
type ClusterMemberLists struct {
	Now     time.Time
	Current *ClusterMemberListRow
	Next    *ClusterMemberListRow
}

// ClusterInstanceSeen is one instance's latest beat, as the read of the
// live instances decodes it.
type ClusterInstanceSeen struct {
	InstanceID   string    `json:"id"`
	UpstreamAddr string    `json:"upstreamAddr"`
	StartedAt    time.Time `json:"startedAt"`
	LastSeen     time.Time `json:"lastSeen"`
	Draining     bool      `json:"draining"`
}

// ClusterInstancesSeen is one read of the live instances: the database's
// clock, and the instances ordered by id.
type ClusterInstancesSeen struct {
	Now       time.Time
	Instances []ClusterInstanceSeen
}
