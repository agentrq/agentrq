// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

// A team workspace's mission and note are read and set by any member, or
// copied from a workspace shared into it; a share chooses whether its agent
// gets them.
func TestTeamWorkspaceTextRoutes(t *testing.T) {
	app, db := teamServer(t, 10)
	db.Model(&model.Workspace{}).Where("id = 100").Updates(map[string]any{"description": "Alice's mission.", "self_learning_loop_note": "Alice's note."})
	status, body := call(t, app, aliceID, http.MethodPost, "/teams", `{"name":"core"}`)
	expectStatus(t, "creating a team", status, http.StatusCreated, body)
	team, _ := body["id"].(string)
	db.Create(&model.TeamMember{ID: 9001, TeamID: monoflake.IDFromBase62(team).Int64(), UserID: 2})

	status, body = call(t, app, aliceID, http.MethodPut, "/workspaces/"+wsID+"/shares/"+team, `{"version":1,"teamSelfLearningNote":false}`)
	if status != http.StatusOK || body["teamMission"] != true || body["teamSelfLearningNote"] != false {
		t.Fatalf("sharing answered %d %v", status, body)
	}
	var tw model.TeamWorkspace
	db.First(&tw)
	path := "/teams/" + team + "/team-workspaces/" + monoflake.ID(tw.ID).String()

	status, body = call(t, app, bobID, http.MethodGet, path, "")
	if status != http.StatusOK || body["mission"] != "Alice's mission." || body["selfLearningLoopNote"] != "Alice's note." || body["name"] != "backend" ||
		body["teamId"] != team || body["version"] != nil {
		t.Errorf("Bob reading the team workspace answered %d %v", status, body)
	}
	status, body = call(t, app, daveID, http.MethodGet, path, "")
	expectStatus(t, "Dave reading", status, http.StatusNotFound, body)
	status, body = call(t, app, bobID, http.MethodGet, "/teams/"+team+"/team-workspaces/!", "")
	expectStatus(t, "reading an id that is not one", status, http.StatusBadRequest, body)

	status, body = call(t, app, bobID, http.MethodPut, path, `{"version":2,"mission":"Ship.","selfLearningLoopNote":"Learn."}`)
	if status != http.StatusOK || body["mission"] != "Ship." || body["selfLearningLoopNote"] != "Learn." || body["version"] != float64(3) {
		t.Errorf("Bob setting the texts answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPut, path, `{"version":2}`)
	if status != http.StatusConflict || body["version"] != float64(3) {
		t.Errorf("setting from a replaced version answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPut, path, `{"version":3,"fromWorkspaceId":"`+wsID+`"}`)
	if status != http.StatusOK || body["mission"] != "Alice's mission." || body["version"] != float64(4) {
		t.Errorf("copying from Alice's workspace answered %d %v", status, body)
	}
	for what, b := range map[string]string{"not JSON": `{`, "no version": `{}`, "a bad workspace id": `{"version":4,"fromWorkspaceId":"!"}`} {
		status, body = call(t, app, bobID, http.MethodPut, path, b)
		expectStatus(t, "setting with "+what, status, http.StatusBadRequest, body)
	}
}
