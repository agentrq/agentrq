// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

func TestClusterMemberListHas(t *testing.T) {
	a, b := ClusterMember{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}, ClusterMember{ID: "b"}
	l := &ClusterMemberList{Members: []ClusterMember{a, b}}
	if !l.Has(a) || !l.Has(b) || l.Has(ClusterMember{ID: "c"}) {
		t.Error("Has misreads the members")
	}
	moved := a
	moved.UpstreamAddr = "a:3"
	if l.Has(moved) {
		t.Error("an instance at a new address is listed at its old one")
	}
	var none *ClusterMemberList
	if none.Has(a) {
		t.Error("no list has a member")
	}
}
