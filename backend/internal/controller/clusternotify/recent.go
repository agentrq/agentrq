// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

// recentIDs is a bounded set of the ids applied last: past size, the oldest
// is forgotten. Not safe for concurrent use.
type recentIDs struct {
	ids   map[string]struct{}
	slots []string
	next  int
}

func newRecentIDs(size int) *recentIDs {
	return &recentIDs{ids: make(map[string]struct{}, size), slots: make([]string, size)}
}

// add records id, and reports whether it was new.
func (r *recentIDs) add(id string) bool {
	if _, ok := r.ids[id]; ok {
		return false
	}
	if old := r.slots[r.next]; old != "" {
		delete(r.ids, old)
	}
	r.slots[r.next] = id
	r.ids[id] = struct{}{}
	r.next = (r.next + 1) % len(r.slots)
	return true
}
