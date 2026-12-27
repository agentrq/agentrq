// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"strings"
	"testing"
)

// A setting of the wrong type is refused and named. Taken as not sent, the call
// reports a success that changed nothing.
func TestAWorkspaceToolRefusesANotificationSettingOfTheWrongType(t *testing.T) {
	name := "made"
	for field, settings := range map[string]map[string]any{
		"taskCreated":     {"taskCreated": "true", "channels": []string{"email"}},
		"agentNeedsInput": {"agentNeedsInput": 1},
		"channels":        {"channels": "email"},
		"channelSwitches": {"channelSwitches": map[string]any{"email": "on"}},
	} {
		t.Run(field, func(t *testing.T) {
			rec := &workspaceRecorder{}
			srv := &WorkspaceServer{crud: rec}
			created, _, _ := srv.handleCreateWorkspace(authedContext(), nil, CreateWorkspaceParams{Name: name, NotificationSettings: settings})
			updated, _, _ := srv.handleUpdateWorkspace(authedContext(), nil, UpdateWorkspaceParams{
				ID: base62(testWorkspace), Name: &name, NotificationSettings: settings,
			})
			for tool, res := range map[string]string{"createWorkspace": toolText(created), "updateWorkspace": toolText(updated)} {
				if !strings.Contains(res, "notificationSettings."+field) {
					t.Errorf("%s answered %q, which does not name %s", tool, res, field)
				}
			}
			if !created.IsError || !updated.IsError {
				t.Error("the call was reported as a success")
			}
			if rec.created.Name != "" || rec.updated.Name != "" {
				t.Errorf("something was written: %+v, %+v", rec.created, rec.updated)
			}
		})
	}
}
