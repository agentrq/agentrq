// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
)

// FromHTTPRequestToTeamRequestView reads a team request's JSON body into v;
// false when it is not JSON.
func FromHTTPRequestToTeamRequestView(body []byte, v any) bool {
	return json.Unmarshal(body, v) == nil
}

func id62(id int64) string { return monoflake.ID(id).String() }

func fromTeamEntity(e entity.Team) view.Team {
	return view.Team{ID: id62(e.ID), Name: e.Name, Version: e.Version, MemberCount: e.MemberCount, CreatedAt: e.CreatedAt}
}

// FromTeamEntityToHTTPResponse renders a team.
func FromTeamEntityToHTTPResponse(e entity.Team) []byte {
	b, _ := json.Marshal(fromTeamEntity(e))
	return b
}

// FromTeamEntitiesToHTTPResponse renders the account's teams; none is an
// empty list.
func FromTeamEntitiesToHTTPResponse(es []entity.Team) []byte {
	out := view.ListTeamsResponse{Teams: make([]view.Team, len(es))}
	for i, e := range es {
		out.Teams[i] = fromTeamEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamMembersEntityToHTTPResponse renders a team's members.
func FromTeamMembersEntityToHTTPResponse(e entity.TeamMembers) []byte {
	out := view.ListTeamMembersResponse{Members: make([]view.TeamMember, len(e.Members)), Version: e.Version}
	for i, m := range e.Members {
		out.Members[i] = view.TeamMember{UserID: id62(m.UserID), Name: m.Name, Email: m.Email, Picture: storage.StoredLink(m.Picture), JoinedAt: m.JoinedAt}
	}
	b, _ := json.Marshal(out)
	return b
}

func fromTeamInvitationEntity(e entity.TeamInvitation) view.TeamInvitation {
	return view.TeamInvitation{
		ID: id62(e.ID), TeamID: id62(e.TeamID), TeamName: e.TeamName, Email: e.Email,
		InvitedBy: id62(e.InvitedBy), InvitedByName: e.InvitedByName, CreatedAt: e.CreatedAt, ExpiresAt: e.ExpiresAt,
	}
}

// FromTeamInvitationEntitiesToHTTPResponse renders a list of invitations.
func FromTeamInvitationEntitiesToHTTPResponse(es []entity.TeamInvitation) []byte {
	out := view.ListTeamInvitationsResponse{Invitations: make([]view.TeamInvitation, len(es))}
	for i, e := range es {
		out.Invitations[i] = fromTeamInvitationEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamInvitationsEntityToHTTPResponse renders a team's invitations.
func FromTeamInvitationsEntityToHTTPResponse(e entity.TeamInvitations) []byte {
	out := view.TeamInvitationsResponse{Invitations: make([]view.TeamInvitation, len(e.Invitations)), Version: e.Version}
	for i, inv := range e.Invitations {
		out.Invitations[i] = fromTeamInvitationEntity(inv)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromCreateTeamInvitationEntityToHTTPResponse renders a new invitation.
func FromCreateTeamInvitationEntityToHTTPResponse(e entity.CreateTeamInvitationResponse) []byte {
	b, _ := json.Marshal(view.CreateTeamInvitationResponse{
		Invitation: fromTeamInvitationEntity(e.Invitation), EmailSent: e.EmailSent, Link: e.Link, Version: e.Version,
	})
	return b
}

// FromTeamVersionToHTTPResponse renders the team's version after a change.
func FromTeamVersionToHTTPResponse(version int64) []byte {
	b, _ := json.Marshal(view.TeamVersionResponse{Version: version})
	return b
}

// FromTeamVersionErrorToHTTPResponse renders a change refused because the
// team changed first: the error, and the version to reload at.
func FromTeamVersionErrorToHTTPResponse(e *entity.TeamVersionError) []byte {
	v := view.TeamConflictResponse{Conflict: true, Version: e.Version}
	v.Error.Message, v.Error.Code = e.Error(), http.StatusConflict
	b, _ := json.Marshal(v)
	return b
}

// FromTeamActivitiesEntityToHTTPResponse renders a page of a team's
// activities.
func FromTeamActivitiesEntityToHTTPResponse(e entity.TeamActivities) []byte {
	out := view.ListTeamActivitiesResponse{Activities: make([]view.TeamActivity, len(e.Activities)), Version: e.Version}
	for i, a := range e.Activities {
		v := view.TeamActivity{
			ID: id62(a.ID), Action: a.Action, Actor: fromTeamOwner(a.Actor.UserID, a.Actor.Name, a.Actor.Picture),
			TargetEmail: a.TargetEmail, Details: a.Details, CreatedAt: a.CreatedAt,
		}
		if a.Target.UserID != 0 {
			t := fromTeamOwner(a.Target.UserID, a.Target.Name, a.Target.Picture)
			v.TargetUser = &t
		}
		if a.TargetWorkspaceID != 0 {
			v.TargetWorkspaceID = id62(a.TargetWorkspaceID)
		}
		out.Activities[i] = v
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamInvitationPreviewEntityToHTTPResponse renders an invitation link's
// preview.
func FromTeamInvitationPreviewEntityToHTTPResponse(e entity.TeamInvitationPreview) []byte {
	b, _ := json.Marshal(view.TeamInvitationPreview{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, InvitedByName: e.InvitedByName,
		Email: e.Email, EmailMatches: e.EmailMatches, ExpiresAt: e.ExpiresAt,
	})
	return b
}

func fromWorkspaceShareEntity(e entity.WorkspaceShare) view.WorkspaceShare {
	return view.WorkspaceShare{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, WorkspaceID: id62(e.WorkspaceID),
		Tasks: e.Tasks, Memory: e.Memory, AutoOptInSkills: e.AutoOptInSkills,
		TeamMission: e.TeamMission, TeamSelfLearningNote: e.TeamSelfLearningNote,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, Version: e.Version,
	}
}

// FromShareWorkspaceRequestViewToSharedPartsEntity is what a share request
// lets the team read; a part not sent is shared. The team texts not sent
// stay as they are on an existing share.
func FromShareWorkspaceRequestViewToSharedPartsEntity(rq view.ShareWorkspaceRequest) entity.SharedParts {
	on := func(b *bool) bool { return b == nil || *b }
	return entity.SharedParts{
		Tasks: on(rq.Tasks), Memory: on(rq.Memory), AutoOptInSkills: on(rq.AutoOptInSkills),
		TeamMission: on(rq.TeamMission), TeamSelfLearningNote: on(rq.TeamSelfLearningNote),
		KeepTeamMission: rq.TeamMission == nil, KeepTeamSelfLearningNote: rq.TeamSelfLearningNote == nil,
	}
}

// FromWorkspaceShareEntityToHTTPResponse renders a share.
func FromWorkspaceShareEntityToHTTPResponse(e entity.WorkspaceShare) []byte {
	b, _ := json.Marshal(fromWorkspaceShareEntity(e))
	return b
}

// FromWorkspaceShareEntitiesToHTTPResponse renders a workspace's shares.
func FromWorkspaceShareEntitiesToHTTPResponse(es []entity.WorkspaceShare) []byte {
	out := view.ListWorkspaceSharesResponse{Shares: make([]view.WorkspaceShare, len(es))}
	for i, e := range es {
		out.Shares[i] = fromWorkspaceShareEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

func fromPanoDocShareEntity(e entity.PanoDocShare) view.PanoDocShare {
	return view.PanoDocShare{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, DocID: id62(e.DocID), CreatedAt: e.CreatedAt, Version: e.Version,
	}
}

// FromPanoDocShareEntityToHTTPResponse renders a Pano doc's share.
func FromPanoDocShareEntityToHTTPResponse(e entity.PanoDocShare) []byte {
	b, _ := json.Marshal(fromPanoDocShareEntity(e))
	return b
}

// FromPanoDocShareEntitiesToHTTPResponse renders a Pano doc's shares.
func FromPanoDocShareEntitiesToHTTPResponse(es []entity.PanoDocShare) []byte {
	out := view.ListPanoDocSharesResponse{Shares: make([]view.PanoDocShare, len(es))}
	for i, e := range es {
		out.Shares[i] = fromPanoDocShareEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

func fromTeamPanoDocEntity(e entity.TeamPanoDoc) view.TeamPanoDoc {
	return view.TeamPanoDoc{
		PanoDoc: fromEntityPanoDocToView(entity.PanoDoc{
			ID: e.ID, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, Title: e.Title, Excerpt: e.Excerpt,
			TTLDays: e.TTLDays, ExpiresAt: e.ExpiresAt, Color: entity.PanoColor(e.Color),
			ChecklistDone: e.ChecklistDone, ChecklistTotal: e.ChecklistTotal, Version: e.Version,
		}), OwnerID: id62(e.OwnerID), OwnerName: e.OwnerName, OwnerPicture: storage.StoredLink(e.OwnerPicture),
	}
}

// FromTeamPanoDocEntitiesToHTTPResponse renders the Pano docs shared with a
// team.
func FromTeamPanoDocEntitiesToHTTPResponse(es []entity.TeamPanoDoc) []byte {
	out := view.ListTeamPanoDocsResponse{Docs: make([]view.TeamPanoDoc, len(es))}
	for i, e := range es {
		out.Docs[i] = fromTeamPanoDocEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamPanoDocBodyToHTTPResponse renders one Pano doc shared with a
// team, from its owner's body, as the team reads it: without its comments,
// linked tasks or the workspaces that wrote it, and with each file linked
// through the team's route.
func FromTeamPanoDocBodyToHTTPResponse(e entity.TeamPanoDocBody) []byte {
	// The owner's own body, read back into the view it was encoded from.
	var rs view.PanoDocResponse
	_ = json.Unmarshal(e.Doc, &rs)
	d := rs.Doc
	d.Comments, d.Tasks = nil, nil
	d.CreatedByWorkspaceID, d.UpdatedByWorkspaceID = "", ""
	d.Files = teamPanoFiles(d.Files, e.TeamID, d.ID)
	d.Attachments = teamPanoFiles(d.Attachments, e.TeamID, d.ID)
	b, _ := json.Marshal(view.TeamPanoDocResponse{Doc: view.TeamPanoDoc{
		PanoDoc: d, OwnerID: id62(e.OwnerID), OwnerName: e.OwnerName, OwnerPicture: e.OwnerPicture,
	}})
	return b
}

// teamPanoFiles are a shared doc's files, each linked by team teamID's route
// to it and naming no workspace. The public link has no session, so it
// would outlive the share.
func teamPanoFiles(fs []view.PanoFile, teamID int64, docID string) []view.PanoFile {
	if len(fs) == 0 {
		return fs
	}
	out := make([]view.PanoFile, len(fs))
	for i, f := range fs {
		f.URL = "/api/v1/teams/" + id62(teamID) + "/pano/" + docID + "/files/" + f.ID
		f.WorkspaceID = ""
		out[i] = f
	}
	return out
}

// FromSetTeamWorkspaceRequestViewToEntity is what a request sets on the team
// workspace; ok is false when fromWorkspaceId is sent and is not an id.
func FromSetTeamWorkspaceRequestViewToEntity(teamWorkspaceID int64, rq view.SetTeamWorkspaceRequest) (entity.SetTeamWorkspaceTexts, bool) {
	out := entity.SetTeamWorkspaceTexts{TeamWorkspaceID: teamWorkspaceID, Mission: rq.Mission, SelfLearningLoopNote: rq.SelfLearningLoopNote}
	if rq.FromWorkspaceID != "" {
		if out.FromWorkspaceID = monoflake.IDFromBase62(rq.FromWorkspaceID).Int64(); out.FromWorkspaceID == 0 {
			return entity.SetTeamWorkspaceTexts{}, false
		}
	}
	return out, true
}

// FromTeamWorkspaceTextsEntityToHTTPResponse renders a team workspace's
// mission and self-learning note.
func FromTeamWorkspaceTextsEntityToHTTPResponse(e entity.TeamWorkspaceTexts) []byte {
	b, _ := json.Marshal(view.TeamWorkspaceDetail{
		ID: id62(e.TeamWorkspaceID), TeamID: id62(e.TeamID), Name: e.Name, Mission: e.Mission,
		SelfLearningLoopNote: e.SelfLearningLoopNote, UpdatedAt: e.UpdatedAt, Version: e.Version,
	})
	return b
}
