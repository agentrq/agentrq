// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

func TestClusterMemberListHas(t *testing.T) {
	l := &ClusterMemberList{Members: []ClusterMember{{ID: "a"}, {ID: "b"}}}
	if !l.Has("a") || !l.Has("b") || l.Has("c") {
		t.Error("Has misreads the members")
	}
	var none *ClusterMemberList
	if none.Has("a") {
		t.Error("no list has a member")
	}
}
