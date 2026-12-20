// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"
	"net/url"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// FromHTTPRequestToWorkspaceTeamSkillsRequestEntity reads the workspace and
// ?q=.
func FromHTTPRequestToWorkspaceTeamSkillsRequestEntity(c fiber.Ctx) *teamentity.WorkspaceTeamSkillsRequest {
	workspaceID, _, ok := skillParams(c, false)
	if !ok || workspaceID == 0 {
		return nil
	}
	return &teamentity.WorkspaceTeamSkillsRequest{WorkspaceID: workspaceID, Query: c.Query("q")}
}

// FromHTTPRequestToSetWorkspaceTeamSkillRequestEntity reads {"on": bool},
// which must be given.
func FromHTTPRequestToSetWorkspaceTeamSkillRequestEntity(c fiber.Ctx) *teamentity.SetWorkspaceTeamSkillRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	skillID := monoflake.IDFromBase62(c.Params("skillId")).Int64()
	var rq SetWorkspaceTeamSkillRequest
	if workspaceID == 0 || skillID == 0 || c.Bind().Body(&rq) != nil || rq.On == nil {
		return nil
	}
	return &teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: workspaceID, SkillID: skillID, On: *rq.On}
}

// FromHTTPRequestToGiveSkillToTeamRequestEntity reads the skill from the
// path and the team workspace from the body.
func FromHTTPRequestToGiveSkillToTeamRequestEntity(c fiber.Ctx) *teamentity.GiveSkillToTeamRequest {
	workspaceID, name, ok := skillParams(c, true)
	var rq GiveSkillToTeamRequest
	if !ok || workspaceID == 0 || c.Bind().Body(&rq) != nil {
		return nil
	}
	tw := monoflake.IDFromBase62(rq.TeamWorkspaceID).Int64()
	if tw == 0 {
		return nil
	}
	return &teamentity.GiveSkillToTeamRequest{WorkspaceID: workspaceID, Name: name, TeamWorkspaceID: tw}
}

// FromHTTPRequestToTeamSkillsRequestEntity reads the team and team workspace
// from the path, and the skill and file path where the route has them.
func FromHTTPRequestToTeamSkillsRequestEntity(c fiber.Ctx) *teamentity.TeamSkillsRequest {
	rq := &teamentity.TeamSkillsRequest{
		TeamID:          monoflake.IDFromBase62(c.Params("teamId")).Int64(),
		TeamWorkspaceID: monoflake.IDFromBase62(c.Params("teamWorkspaceId")).Int64(),
	}
	if rq.TeamID == 0 || rq.TeamWorkspaceID == 0 {
		return nil
	}
	if raw := c.Params("skillId"); raw != "" {
		if rq.SkillID = monoflake.IDFromBase62(raw).Int64(); rq.SkillID == 0 {
			return nil
		}
	}
	p, err := url.PathUnescape(c.Params("*"))
	if err != nil {
		return nil
	}
	rq.Path = p
	return rq
}

// FromHTTPRequestToSaveTeamSkillFileRequestEntity reads the skill and file
// from the path, and the content and version from the body.
func FromHTTPRequestToSaveTeamSkillFileRequestEntity(c fiber.Ctx) *teamentity.SaveTeamSkillFileRequest {
	at := FromHTTPRequestToTeamSkillsRequestEntity(c)
	var rq SaveTeamSkillFileRequest
	if at == nil || c.Bind().Body(&rq) != nil {
		return nil
	}
	return &teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: *at, Content: rq.Content, Version: rq.Version}
}

// FromHTTPRequestToImportTeamSkillsRequestEntity reads the team workspace
// from the path and the import from the body; a url must be given.
func FromHTTPRequestToImportTeamSkillsRequestEntity(c fiber.Ctx) *teamentity.ImportTeamSkillsRequest {
	at := FromHTTPRequestToTeamSkillsRequestEntity(c)
	var rq ImportTeamSkillsRequest
	if at == nil || c.Bind().Body(&rq) != nil || rq.URL == "" {
		return nil
	}
	return &teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: *at, URL: rq.URL, Overwrite: rq.Overwrite, Skills: rq.Skills, List: rq.List}
}

func fromTeamSkillEntityToView(t teamentity.TeamSkill) TeamWorkspaceSkill {
	v := TeamWorkspaceSkill{Skill: fromSkillEntity(t.Skill), TeamID: id62(t.TeamID), TeamWorkspaceID: id62(t.TeamWorkspaceID),
		TeamWorkspaceName: t.TeamWorkspaceName, On: t.On, Clash: t.Clash}
	for i, f := range t.Files {
		v.Files[i].Version = f.Version
	}
	return v
}

// FromWorkspaceTeamSkillsResponseEntityToHTTPResponse renders the team
// skills a workspace reaches and the team workspaces it is shared into.
func FromWorkspaceTeamSkillsResponseEntityToHTTPResponse(rs *teamentity.WorkspaceTeamSkillsResponse) []byte {
	out := WorkspaceTeamSkillsResponse{Skills: make([]TeamWorkspaceSkill, len(rs.Skills)), TeamWorkspaces: make([]TeamWorkspaceRef, len(rs.TeamWorkspaces))}
	for i, s := range rs.Skills {
		out.Skills[i] = fromTeamSkillEntityToView(s)
	}
	for i, t := range rs.TeamWorkspaces {
		out.TeamWorkspaces[i] = TeamWorkspaceRef{ID: id62(t.ID), Name: t.Name, TeamID: id62(t.TeamID), TeamName: t.TeamName}
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamSkillEntityToHTTPResponse renders a team skill.
func FromTeamSkillEntityToHTTPResponse(t *teamentity.TeamSkill) []byte {
	b, _ := json.Marshal(TeamWorkspaceSkillResponse{Skill: fromTeamSkillEntityToView(*t)})
	return b
}

// FromTeamSkillEntitiesToHTTPResponse renders a team workspace's skills.
func FromTeamSkillEntitiesToHTTPResponse(ts []teamentity.TeamSkill) []byte {
	out := TeamWorkspaceSkillsResponse{Skills: make([]TeamWorkspaceSkill, len(ts))}
	for i, t := range ts {
		out.Skills[i] = fromTeamSkillEntityToView(t)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamSkillFileResponseEntityToHTTPResponse renders a file of a team
// skill, with its version, and the skill.
func FromTeamSkillFileResponseEntityToHTTPResponse(rs *teamentity.TeamSkillFileResponse) []byte {
	f := fromSkillFileEntity(rs.File)
	f.Version = rs.File.Version
	b, _ := json.Marshal(TeamWorkspaceSkillFileResponse{Skill: fromTeamSkillEntityToView(rs.Skill), File: f})
	return b
}

// FromImportTeamSkillsResponseEntityToHTTPResponse renders an import into a
// team workspace.
func FromImportTeamSkillsResponseEntityToHTTPResponse(rs *teamentity.ImportTeamSkillsResponse) []byte {
	out := ImportTeamSkillsResponse{
		Imported: make([]TeamWorkspaceSkill, len(rs.Imported)), Skipped: make([]SkippedSkillEntry, len(rs.Skipped)),
		SourceRepo: rs.SourceRepo, SourceRef: rs.SourceRef, SourceCommit: rs.SourceCommit, TooLarge: rs.TooLarge,
	}
	for i, s := range rs.Imported {
		out.Imported[i] = fromTeamSkillEntityToView(s)
	}
	for i, s := range rs.Skipped {
		out.Skipped[i] = SkippedSkillEntry{Name: s.Name, Path: s.Path, Reason: s.Reason}
	}
	for _, s := range rs.Candidates {
		out.Candidates = append(out.Candidates, SkillImportCandidate{Name: s.Name, Path: s.Path, SizeBytes: s.SkillBytes, Reason: s.Reason})
	}
	b, _ := json.Marshal(out)
	return b
}

// skillParams reads the workspace, when the route is under one, and the
// percent-decoded skill name from the path; a name is required only when the
// route has one. A route with no workspace is the account's, workspace 0.
func skillParams(c fiber.Ctx, wantName bool) (int64, string, bool) {
	var workspaceID int64
	if raw := c.Params("id"); raw != "" {
		if workspaceID = monoflake.IDFromBase62(raw).Int64(); workspaceID == 0 {
			return 0, "", false
		}
	}
	if !wantName {
		return workspaceID, "", true
	}
	name, err := url.PathUnescape(c.Params("name"))
	if err != nil {
		return 0, "", false
	}
	return workspaceID, name, true
}

// fromSkillEntity is a team skill as the server's skill routes render a
// skill; each file's version is the caller's to add.
func fromSkillEntity(s teamentity.Skill) Skill {
	v := Skill{
		ID:               id62(s.ID),
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
		Name:             s.Name,
		Description:      s.Description,
		SourceType:       s.SourceType,
		SourceRepo:       s.SourceRepo,
		SourceRef:        s.SourceRef,
		SourceCommit:     s.SourceCommit,
		SourcePath:       s.SourcePath,
		LocallyModified:  s.LocallyModified,
		FileCount:        s.FileCount,
		TotalBytes:       s.TotalBytes,
		Enabled:          s.Enabled,
		WorkspaceIDs:     make([]string, len(s.WorkspaceIDs)),
		WorkspaceEnabled: s.WorkspaceEnabled,
	}
	for i, id := range s.WorkspaceIDs {
		v.WorkspaceIDs[i] = id62(id)
	}
	for _, f := range s.Files {
		v.Files = append(v.Files, fromSkillFileEntity(f))
	}
	return v
}

// fromSkillFileEntity is a skill's file without its version, as the
// server's skill routes render it.
func fromSkillFileEntity(f teamentity.SkillFile) SkillFile {
	return SkillFile{Path: f.Path, SizeBytes: f.SizeBytes, UpdatedAt: f.UpdatedAt, Content: f.Content, URL: f.URL}
}
