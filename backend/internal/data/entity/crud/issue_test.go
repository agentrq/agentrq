// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

// Every status reads back from its name, every history action has a name of
// its own, and anything else is unknown.
func TestIssueEnumNames(t *testing.T) {
	seen := map[string]bool{}
	for s := IssueStatusUnknown + 1; s <= IssueStatusRejected; s++ {
		if name := s.String(); name == "unknown" || seen[name] || ParseIssueStatus(name) != s {
			t.Errorf("status %d is named %q, which reads back as %d", s, name, ParseIssueStatus(name))
		} else {
			seen[name] = true
		}
	}
	if IssueStatusUnknown.String() != "unknown" || (IssueStatusRejected+1).String() != "unknown" || ParseIssueStatus("done") != IssueStatusUnknown {
		t.Error("an unknown status has a name, or a name an unknown status")
	}
	for a := IssueActionUnknown + 1; a <= IssueActionBlocksRemoved; a++ {
		if name := a.String(); name == "unknown" || seen[name] {
			t.Errorf("action %d is named %q", a, name)
		} else {
			seen[name] = true
		}
	}
	if (IssueActionBlocksRemoved + 1).String() != "unknown" {
		t.Error("an unknown action has a name")
	}
	for a, want := range map[Action]string{ActionIssueCreate: "issue_create", ActionIssueUpdate: "issue_update", ActionIssueDelete: "issue_delete",
		ActionIssueWorkOn: "issue_work_on", ActionIssueTaskUnlink: "issue_task_unlink", ActionIssueSync: "issue_sync",
		ActionIssueLinkAdd: "issue_link_add", ActionIssueLinkRemove: "issue_link_remove", ActionIssueLinkCopy: "issue_link_copy",
		ActionIssueBlockerAdd: "issue_blocker_add", ActionIssueBlockerRemove: "issue_blocker_remove"} {
		if a.String() != want {
			t.Errorf("action %d is %q, want %q", a, a.String(), want)
		}
	}
	for src, want := range map[IssueLinkSource]string{IssueLinkSourceUnknown: "unknown", IssueLinkSourceManual: "manual", IssueLinkSourceAuto: "auto"} {
		if src.String() != want {
			t.Errorf("source %d is %q, want %q", src, src.String(), want)
		}
	}
}
