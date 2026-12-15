// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "testing"

// The lease table's name is fixed: its DDL and every statement name it.
func TestClusterNodeLeaseTableName(t *testing.T) {
	if got := (ClusterNodeLease{}).TableName(); got != "cluster_node_leases" {
		t.Errorf("table = %q", got)
	}
}
