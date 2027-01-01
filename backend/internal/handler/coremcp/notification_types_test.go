// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"maps"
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

// A new workspace takes its channels as a list. Switches taken and not read
// would leave it sending nothing, with the call reported as a success.
func TestCreatingAWorkspaceRefusesChannelSwitches(t *testing.T) {
	rec := &workspaceRecorder{}
	srv := &WorkspaceServer{crud: rec}
	res, _, _ := srv.handleCreateWorkspace(authedContext(), nil, CreateWorkspaceParams{
		Name: "made", NotificationSettings: map[string]any{"channelSwitches": map[string]any{"email": true}},
	})
	if !res.IsError || !strings.Contains(toolText(res), "notificationSettings.channelSwitches") {
		t.Errorf("answered %q", toolText(res))
	}
	if rec.created.Name != "" {
		t.Errorf("a workspace was made: %+v", rec.created)
	}
}

// The workspace tool passes on the channels it switches, and a null one is
// left out rather than turned off.
func TestAWorkspaceToolPassesOnChannelSwitches(t *testing.T) {
	rec := &workspaceRecorder{}
	srv := &WorkspaceServer{crud: rec}
	res, _, _ := srv.handleUpdateWorkspace(authedContext(), nil, UpdateWorkspaceParams{
		ID:                   base62(testWorkspace),
		NotificationSettings: map[string]any{"channelSwitches": map[string]any{"email": false, "sms": true, "push": nil}},
	})
	if res.IsError {
		t.Fatalf("answered %q", toolText(res))
	}
	if want := map[string]bool{"email": false, "sms": true}; !maps.Equal(rec.switches, want) {
		t.Errorf("switched %v, want %v", rec.switches, want)
	}
}
