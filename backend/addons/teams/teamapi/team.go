// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"
	"net/http"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// FromHTTPRequestToTeamRequestView reads a team request's JSON body into v;
// false when it is not JSON.
func FromHTTPRequestToTeamRequestView(body []byte, v any) bool {
	return json.Unmarshal(body, v) == nil
}

func id62(id int64) string { return monoflake.ID(id).String() }

func fromTeamEntity(e teamentity.Team) Team {
	return Team{ID: id62(e.ID), Name: e.Name, Version: e.Version, MemberCount: e.MemberCount, CreatedAt: e.CreatedAt}
}

// FromTeamEntityToHTTPResponse renders a team.
func FromTeamEntityToHTTPResponse(e teamentity.Team) []byte {
	b, _ := json.Marshal(fromTeamEntity(e))
	return b
}

// FromTeamEntitiesToHTTPResponse renders the account's teams; none is an
// empty list.
func FromTeamEntitiesToHTTPResponse(es []teamentity.Team) []byte {
	out := ListTeamsResponse{Teams: make([]Team, len(es))}
	for i, e := range es {
		out.Teams[i] = fromTeamEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamMembersEntityToHTTPResponse renders a team's members.
func FromTeamMembersEntityToHTTPResponse(e teamentity.TeamMembers) []byte {
	out := ListTeamMembersResponse{Members: make([]TeamMember, len(e.Members)), Version: e.Version}
	for i, m := range e.Members {
		out.Members[i] = TeamMember{UserID: id62(m.UserID), Name: m.Name, Email: m.Email, Picture: storage.StoredLink(m.Picture), JoinedAt: m.JoinedAt}
	}
	b, _ := json.Marshal(out)
	return b
}

func fromTeamInvitationEntity(e teamentity.TeamInvitation) TeamInvitation {
	return TeamInvitation{
		ID: id62(e.ID), TeamID: id62(e.TeamID), TeamName: e.TeamName, Email: e.Email,
		InvitedBy: id62(e.InvitedBy), InvitedByName: e.InvitedByName, CreatedAt: e.CreatedAt, ExpiresAt: e.ExpiresAt,
	}
}

// FromTeamInvitationEntitiesToHTTPResponse renders a list of invitations.
func FromTeamInvitationEntitiesToHTTPResponse(es []teamentity.TeamInvitation) []byte {
	out := ListTeamInvitationsResponse{Invitations: make([]TeamInvitation, len(es))}
	for i, e := range es {
		out.Invitations[i] = fromTeamInvitationEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamInvitationsEntityToHTTPResponse renders a team's invitations.
func FromTeamInvitationsEntityToHTTPResponse(e teamentity.TeamInvitations) []byte {
	out := TeamInvitationsResponse{Invitations: make([]TeamInvitation, len(e.Invitations)), Version: e.Version}
	for i, inv := range e.Invitations {
		out.Invitations[i] = fromTeamInvitationEntity(inv)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromCreateTeamInvitationEntityToHTTPResponse renders a new invitation.
func FromCreateTeamInvitationEntityToHTTPResponse(e teamentity.CreateTeamInvitationResponse) []byte {
	b, _ := json.Marshal(CreateTeamInvitationResponse{
		Invitation: fromTeamInvitationEntity(e.Invitation), EmailSent: e.EmailSent, Link: e.Link, Version: e.Version,
	})
	return b
}

// FromTeamVersionToHTTPResponse renders the team's version after a change.
func FromTeamVersionToHTTPResponse(version int64) []byte {
	b, _ := json.Marshal(TeamVersionResponse{Version: version})
	return b
}

// FromTeamVersionErrorToHTTPResponse renders a change refused because the
// team changed first: the error, and the version to reload at.
func FromTeamVersionErrorToHTTPResponse(e *teamentity.TeamVersionError) []byte {
	v := TeamConflictResponse{Conflict: true, Version: e.Version}
	v.Error.Message, v.Error.Code = e.Error(), http.StatusConflict
	b, _ := json.Marshal(v)
	return b
}

// FromTeamActivitiesEntityToHTTPResponse renders a page of a team's
// activities.
func FromTeamActivitiesEntityToHTTPResponse(e teamentity.TeamActivities) []byte {
	out := ListTeamActivitiesResponse{Activities: make([]TeamActivity, len(e.Activities)), Version: e.Version}
	for i, a := range e.Activities {
		v := TeamActivity{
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
// pre
func FromTeamInvitationPreviewEntityToHTTPResponse(e teamentity.TeamInvitationPreview) []byte {
	b, _ := json.Marshal(TeamInvitationPreview{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, InvitedByName: e.InvitedByName,
		Email: e.Email, EmailMatches: e.EmailMatches, ExpiresAt: e.ExpiresAt,
	})
	return b
}

func fromWorkspaceShareEntity(e teamentity.WorkspaceShare) WorkspaceShare {
	return WorkspaceShare{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, WorkspaceID: id62(e.WorkspaceID),
		Tasks: e.Tasks, Memory: e.Memory, AutoOptInSkills: e.AutoOptInSkills,
		TeamMission: e.TeamMission, TeamSelfLearningNote: e.TeamSelfLearningNote,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, Version: e.Version,
	}
}

// FromShareWorkspaceRequestViewToSharedPartsEntity is what a share request
// lets the team read; a part not sent is shared. The team texts not sent
// stay as they are on an existing share.
func FromShareWorkspaceRequestViewToSharedPartsEntity(rq ShareWorkspaceRequest) teamentity.SharedParts {
	on := func(b *bool) bool { return b == nil || *b }
	return teamentity.SharedParts{
		Tasks: on(rq.Tasks), Memory: on(rq.Memory), AutoOptInSkills: on(rq.AutoOptInSkills),
		TeamMission: on(rq.TeamMission), TeamSelfLearningNote: on(rq.TeamSelfLearningNote),
		KeepTeamMission: rq.TeamMission == nil, KeepTeamSelfLearningNote: rq.TeamSelfLearningNote == nil,
	}
}

// FromWorkspaceShareEntityToHTTPResponse renders a share.
func FromWorkspaceShareEntityToHTTPResponse(e teamentity.WorkspaceShare) []byte {
	b, _ := json.Marshal(fromWorkspaceShareEntity(e))
	return b
}

// FromWorkspaceShareEntitiesToHTTPResponse renders a workspace's shares.
func FromWorkspaceShareEntitiesToHTTPResponse(es []teamentity.WorkspaceShare) []byte {
	out := ListWorkspaceSharesResponse{Shares: make([]WorkspaceShare, len(es))}
	for i, e := range es {
		out.Shares[i] = fromWorkspaceShareEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

func fromPanoDocShareEntity(e teamentity.PanoDocShare) PanoDocShare {
	return PanoDocShare{
		TeamID: id62(e.TeamID), TeamName: e.TeamName, DocID: id62(e.DocID), CreatedAt: e.CreatedAt, Version: e.Version,
	}
}

// FromPanoDocShareEntityToHTTPResponse renders a Pano doc's share.
func FromPanoDocShareEntityToHTTPResponse(e teamentity.PanoDocShare) []byte {
	b, _ := json.Marshal(fromPanoDocShareEntity(e))
	return b
}

// FromPanoDocShareEntitiesToHTTPResponse renders a Pano doc's shares.
func FromPanoDocShareEntitiesToHTTPResponse(es []teamentity.PanoDocShare) []byte {
	out := ListPanoDocSharesResponse{Shares: make([]PanoDocShare, len(es))}
	for i, e := range es {
		out.Shares[i] = fromPanoDocShareEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

func fromTeamPanoDocEntity(e teamentity.TeamPanoDoc) TeamPanoDoc {
	return TeamPanoDoc{
		PanoDoc: PanoDoc{
			ID: id62(e.ID), Title: e.Title, Excerpt: e.Excerpt, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
			TTLDays: e.TTLDays, ExpiresAt: e.ExpiresAt, Color: panoColor(e.Color),
			ChecklistDone: e.ChecklistDone, ChecklistTotal: e.ChecklistTotal, Version: e.Version,
		}, OwnerID: id62(e.OwnerID), OwnerName: e.OwnerName, OwnerPicture: storage.StoredLink(e.OwnerPicture),
	}
}

// panoColors are the names of a Pano doc's colors, by the number it is
// stored as; a number past them is yellow, the first.
var panoColors = []string{"yellow", "pink", "green", "blue", "orange", "purple", "amber"}

func panoColor(c uint8) string {
	if int(c) < len(panoColors) {
		return panoColors[c]
	}
	return panoColors[0]
}

// FromTeamPanoDocEntitiesToHTTPResponse renders the Pano docs shared with a
// team.
func FromTeamPanoDocEntitiesToHTTPResponse(es []teamentity.TeamPanoDoc) []byte {
	out := ListTeamPanoDocsResponse{Docs: make([]TeamPanoDoc, len(es))}
	for i, e := range es {
		out.Docs[i] = fromTeamPanoDocEntity(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromTeamPanoDocBodyToHTTPResponse renders one Pano doc shared with a
// team, from its owner's body, as the team reads it: without its comments,
// linked tasks or the workspaces that wrote it, and with each file linked
// through the team's route. Every other field is the owner's, as the
// server sent it.
func FromTeamPanoDocBodyToHTTPResponse(e teamentity.TeamPanoDocBody) []byte {
	var rs struct {
		Doc map[string]json.RawMessage `json:"doc"`
	}
	_ = json.Unmarshal(e.Doc, &rs)
	d := teamPanoDoc(rs.Doc, e.TeamID)
	d["ownerId"], _ = json.Marshal(id62(e.OwnerID))
	setOrDrop(d, "ownerName", e.OwnerName)
	setOrDrop(d, "ownerPicture", storage.StoredLink(e.OwnerPicture))
	b, _ := json.Marshal(TeamPanoDocResponse{Doc: d})
	return b
}

// FromSetTeamWorkspaceRequestViewToEntity is what a request sets on the team
// workspace; ok is false when fromWorkspaceId is sent and is not an id.
func FromSetTeamWorkspaceRequestViewToEntity(teamWorkspaceID int64, rq SetTeamWorkspaceRequest) (teamentity.SetTeamWorkspaceTexts, bool) {
	out := teamentity.SetTeamWorkspaceTexts{TeamWorkspaceID: teamWorkspaceID, Mission: rq.Mission, SelfLearningLoopNote: rq.SelfLearningLoopNote}
	if rq.FromWorkspaceID != "" {
		if out.FromWorkspaceID = monoflake.IDFromBase62(rq.FromWorkspaceID).Int64(); out.FromWorkspaceID == 0 {
			return teamentity.SetTeamWorkspaceTexts{}, false
		}
	}
	return out, true
}

// FromTeamWorkspaceTextsEntityToHTTPResponse renders a team workspace's
// mission and self-learning note.
func FromTeamWorkspaceTextsEntityToHTTPResponse(e teamentity.TeamWorkspaceTexts) []byte {
	b, _ := json.Marshal(TeamWorkspaceDetail{
		ID: id62(e.TeamWorkspaceID), TeamID: id62(e.TeamID), Name: e.Name, Mission: e.Mission,
		SelfLearningLoopNote: e.SelfLearningLoopNote, UpdatedAt: e.UpdatedAt, Version: e.Version,
	})
	return b
}
