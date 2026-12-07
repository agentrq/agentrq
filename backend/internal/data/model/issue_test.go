// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "testing"

// Every stored status and history action has a name of its own; an issue
// follows each status of a task but a cron's, and a task is open while it
// is not started, ongoing or blocked.
func TestIssueEnums(t *testing.T) {
	seen := map[string]bool{}
	for s := IssueStatusUnknown + 1; s <= IssueStatusRejected; s++ {
		if name := s.String(); name == "unknown" || seen[name] {
			t.Errorf("status %d is named %q", s, name)
		} else {
			seen[name] = true
		}
	}
	for a := IssueActionUnknown + 1; a <= IssueActionBlocksRemoved; a++ {
		if name := a.String(); name == "unknown" || seen[name] {
			t.Errorf("action %d is named %q", a, name)
		} else {
			seen[name] = true
		}
	}
	if (IssueStatusRejected+1).String() != "unknown" || (IssueActionBlocksRemoved+1).String() != "unknown" {
		t.Error("an unknown value has a name")
	}
	for src, want := range map[IssueLinkSource]string{IssueLinkSourceUnknown: "unknown", IssueLinkSourceManual: "manual", IssueLinkSourceAuto: "auto"} {
		if src.String() != want {
			t.Errorf("source %d is %q, want %q", src, src.String(), want)
		}
	}
	for task, want := range map[string]IssueStatus{"notstarted": IssueStatusNotStarted, "ongoing": IssueStatusOngoing, "blocked": IssueStatusBlocked,
		"completed": IssueStatusCompleted, "done": IssueStatusCompleted, "rejected": IssueStatusRejected, "cron": IssueStatusUnknown} {
		if got := IssueStatusOfTask(task); got != want {
			t.Errorf("a %s task gives its issue %v, want %v", task, got, want)
		}
		if open := OpenTaskStatus(task); open != (want == IssueStatusNotStarted || want == IssueStatusOngoing || want == IssueStatusBlocked) {
			t.Errorf("a %s task is open: %v", task, open)
		}
	}
}
