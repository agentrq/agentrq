// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

func fromTeamOwner(userID int64, name, picture string) TeamOwner {
	return TeamOwner{UserID: id62(userID), Name: name, Picture: storage.StoredLink(picture)}
}

// FromTeamWorkspaceEntityToOwnerView is the owner of a team's workspace.
func FromTeamWorkspaceEntityToOwnerView(w teamentity.TeamWorkspace) TeamOwner {
	return fromTeamOwner(w.OwnerID, w.OwnerName, w.OwnerPicture)
}

// FromTeamWorkspaceEntityToView is a workspace as a team sees it.
func FromTeamWorkspaceEntityToView(w teamentity.TeamWorkspace) TeamWorkspace {
	v := TeamWorkspace{ID: id62(w.ID), Name: w.Name, SharedName: w.SharedName, Owner: FromTeamWorkspaceEntityToOwnerView(w), Tasks: w.Tasks}
	if w.TeamWorkspaceID != 0 {
		v.TeamWorkspaceID = id62(w.TeamWorkspaceID)
	}
	if w.ForkOfID != 0 {
		v.ForkOfID = id62(w.ForkOfID)
	}
	return v
}

// FromTeamWorkspaceEntitiesToHTTPResponse renders a team's workspaces.
func FromTeamWorkspaceEntitiesToHTTPResponse(ws []teamentity.TeamWorkspace) []byte {
	out := make([]TeamWorkspace, len(ws))
	for i, w := range ws {
		out[i] = FromTeamWorkspaceEntityToView(w)
	}
	b, _ := json.Marshal(ListTeamWorkspacesResponse{Workspaces: out})
	return b
}

// FromTaskViewToTeamTaskView is task, a task's JSON as the server sends
// it, as team teamID sees it in w: with its owner and the name it is shared
// under, and each file linked through the team's route. task itself is left
// as it is: one event's task is sent to several teams. Every other field is
// the server's, as it sent it.
func FromTaskViewToTeamTaskView(task map[string]json.RawMessage, w teamentity.TeamWorkspace, teamID int64) (TeamTask, error) {
	out, err := teamTaskFiles(task, teamID)
	if err != nil {
		return nil, err
	}
	if out["owner"], err = json.Marshal(FromTeamWorkspaceEntityToOwnerView(w)); err != nil {
		return nil, err
	}
	out["sharedName"], err = json.Marshal(w.SharedName)
	return out, err
}

// FromTeamTaskEntitiesToHTTPResponse renders a page of team teamID's tasks.
// A task whose files cannot be read is sent without them.
func FromTeamTaskEntitiesToHTTPResponse(ts []teamentity.TeamTask, teamID int64) []byte {
	out := ListTeamTasksResponse{Tasks: make([]TeamTask, len(ts))}
	for i, t := range ts {
		var task map[string]json.RawMessage
		_ = json.Unmarshal(t.Task, &task)
		v, err := FromTaskViewToTeamTaskView(task, t.Workspace, teamID)
		if err != nil {
			v, _ = FromTaskViewToTeamTaskView(withoutFiles(task), t.Workspace, teamID)
		}
		out.Tasks[i] = v
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamTaskDetailEntityToHTTPResponse renders a teammate's task, as team
// teamID reads it: the owner's task page, field for field, its task's
// files linked through the team's route, with the workspace, its owner and
// the plan, null when it has none. A task whose files cannot be read is sent
// without them.
func FromTeamTaskDetailEntityToHTTPResponse(d teamentity.TeamTaskDetail, teamID int64) []byte {
	v := GetTeamTaskResponse{}
	_ = json.Unmarshal(d.Detail, &v)
	if v == nil {
		v = GetTeamTaskResponse{}
	}
	if _, ok := v["stateTransitions"]; !ok {
		v["stateTransitions"] = jsonNull
	}
	if raw, ok := v["task"]; ok {
		var task map[string]json.RawMessage
		_ = json.Unmarshal(raw, &task)
		t, err := teamTaskFiles(task, teamID)
		if err != nil {
			t = withoutFiles(task)
		}
		v["task"], _ = json.Marshal(t)
	}
	v["workspace"], _ = json.Marshal(FromTeamWorkspaceEntityToView(d.Workspace))
	v["owner"], _ = json.Marshal(FromTeamWorkspaceEntityToOwnerView(d.Workspace))
	v["plan"] = jsonNull
	if d.Plan != nil {
		var p map[string]json.RawMessage
		if json.Unmarshal(d.Plan, &p) == nil && len(p["plan"]) > 0 {
			v["plan"] = p["plan"]
		}
	}
	b, _ := json.Marshal(v)
	return b
}

func fromTeammateMemoryEntity(m teamentity.TeammateMemory) TeammateMemory {
	return TeammateMemory{
		UserID: id62(m.UserID), Name: m.Name, Picture: storage.StoredLink(m.Picture),
		WorkspaceID: id62(m.WorkspaceID), UpdatedAt: m.UpdatedAt, Included: m.Included,
	}
}

// FromTeammateMemoryEntitiesToHTTPResponse renders the teammates of a
// workspace of the caller's.
func FromTeammateMemoryEntitiesToHTTPResponse(ms []teamentity.TeammateMemory) []byte {
	out := make([]TeammateMemory, len(ms))
	for i, m := range ms {
		out[i] = fromTeammateMemoryEntity(m)
	}
	b, _ := json.Marshal(ListTeammateMemoriesResponse{Teammates: out})
	return b
}

// FromTeammateMemoryEntityToHTTPResponse renders one teammate, as now set.
func FromTeammateMemoryEntityToHTTPResponse(m teamentity.TeammateMemory) []byte {
	b, _ := json.Marshal(SetTeammateMemoryResponse{Teammate: fromTeammateMemoryEntity(m)})
	return b
}
