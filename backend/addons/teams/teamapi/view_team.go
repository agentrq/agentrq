// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamapi is the Teams add-on's REST views and the mappers to and
// from them: the JSON its routes answer and take, the same as the server's
// own team routes answer and take. A body the server gives the add-on, such
// as a task or a Pano doc, is changed as JSON, never read into a view of the
// server's, so every field the server sends reaches the team as it sent it.
package teamapi

import (
	"encoding/json"
	"time"
)

// Team is a team the signed-in account is in. version counts its changes:
// every change sends the version it was made from.
type Team struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     int64     `json:"version"`
	MemberCount int64     `json:"memberCount"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ListTeamsResponse is the account's teams.
type ListTeamsResponse struct {
	Teams []Team `json:"teams"`
}

// TeamNameRequest creates or renames a team; a rename sends the version it
// was made from.
type TeamNameRequest struct {
	Name    string `json:"name"`
	Version int64  `json:"version"`
}

// TeamVersionRequest is a team change that sends only the version it was
// made from.
type TeamVersionRequest struct {
	Version int64 `json:"version"`
}

// ShareWorkspaceRequest shares a workspace with a team, or sets what an
// existing share lets the team read: its tasks and memory, each
// shared unless sent false.
type ShareWorkspaceRequest struct {
	Version int64 `json:"version"`
	Tasks   *bool `json:"tasks,omitempty"`
	Memory  *bool `json:"memory,omitempty"`
	// AutoOptInSkills opts the workspace into every skill of its team
	// workspace it has made no choice about, later ones included; on unless
	// sent false.
	AutoOptInSkills *bool `json:"autoOptInSkills,omitempty"`
	// TeamMission and TeamSelfLearningNote give the workspace's agent its
	// team workspace's mission and self-learning note in place of its own;
	// on unless sent false.
	TeamMission          *bool `json:"teamMission,omitempty"`
	TeamSelfLearningNote *bool `json:"teamSelfLearningNote,omitempty"`
}

// SetTeamWorkspaceRequest sets a team workspace's mission and self-learning
// note from the team's version; with fromWorkspaceId, copies both from that
// workspace, shared into it, instead.
type SetTeamWorkspaceRequest struct {
	Version              int64  `json:"version"`
	Mission              string `json:"mission"`
	SelfLearningLoopNote string `json:"selfLearningLoopNote"`
	FromWorkspaceID      string `json:"fromWorkspaceId,omitempty"`
}

// TeamWorkspaceDetail is a team workspace's mission and self-learning note,
// which the agents of the workspaces shared into it get in place of their
// own. version, the team's after a change, is set when one was just made.
type TeamWorkspaceDetail struct {
	ID                   string    `json:"id"`
	TeamID               string    `json:"teamId"`
	Name                 string    `json:"name"`
	Mission              string    `json:"mission"`
	SelfLearningLoopNote string    `json:"selfLearningLoopNote"`
	UpdatedAt            time.Time `json:"updatedAt"`
	Version              int64     `json:"version,omitempty"`
}

// TeamVersionResponse is the team's version after a change.
type TeamVersionResponse struct {
	Version int64 `json:"version"`
}

// TeamConflictResponse refuses a change made from a version another change
// replaced; version is the team's now.
type TeamConflictResponse struct {
	Error struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
	Conflict bool  `json:"conflict"`
	Version  int64 `json:"version"`
}

// TeamMember is an account in a team.
type TeamMember struct {
	UserID   string    `json:"userId"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	Picture  string    `json:"picture"`
	JoinedAt time.Time `json:"joinedAt"`
}

// ListTeamMembersResponse is a team's members, at the team's version.
type ListTeamMembersResponse struct {
	Members []TeamMember `json:"members"`
	Version int64        `json:"version"`
}

// TeamInvitation is a pending invitation to a team.
type TeamInvitation struct {
	ID            string    `json:"id"`
	TeamID        string    `json:"teamId"`
	TeamName      string    `json:"teamName"`
	Email         string    `json:"email"`
	InvitedBy     string    `json:"invitedBy"`
	InvitedByName string    `json:"invitedByName"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// ListTeamInvitationsResponse is a list of invitations.
type ListTeamInvitationsResponse struct {
	Invitations []TeamInvitation `json:"invitations"`
}

// TeamInvitationsResponse is a team's open invitations, at its version.
type TeamInvitationsResponse struct {
	Invitations []TeamInvitation `json:"invitations"`
	Version     int64            `json:"version"`
}

// CreateTeamInvitationRequest invites an address, from the team's version.
type CreateTeamInvitationRequest struct {
	Email   string `json:"email"`
	Version int64  `json:"version"`
}

// CreateTeamInvitationResponse is a new invitation and the team's version
// after it. Link, the only time the token is shown, is always set, so the
// inviter can share it; it is the only way in when no email was sent.
type CreateTeamInvitationResponse struct {
	Invitation TeamInvitation `json:"invitation"`
	EmailSent  bool           `json:"emailSent"`
	Link       string         `json:"link,omitempty"`
	Version    int64          `json:"version"`
}

// TeamInvitationTokenRequest names an invitation by its link's token.
type TeamInvitationTokenRequest struct {
	Token string `json:"token"`
}

// TeamInvitationPreview is what an invitation link's page shows; email is
// the invited address, masked.
type TeamInvitationPreview struct {
	TeamID        string    `json:"teamId"`
	TeamName      string    `json:"teamName"`
	InvitedByName string    `json:"invitedByName"`
	Email         string    `json:"email"`
	EmailMatches  bool      `json:"emailMatches"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// WorkspaceShare is a workspace shared with a team, and whether the team
// reads its tasks and memory. version, the team's after the share,
// is set when the share was just made.
type WorkspaceShare struct {
	TeamID      string `json:"teamId"`
	TeamName    string `json:"teamName"`
	WorkspaceID string `json:"workspaceId"`
	Tasks       bool   `json:"tasks"`
	Memory      bool   `json:"memory"`
	// AutoOptInSkills is whether the workspace is opted into each skill of
	// its team workspace it has made no choice about.
	AutoOptInSkills bool `json:"autoOptInSkills"`
	// TeamMission and TeamSelfLearningNote are whether the workspace's agent
	// gets its team workspace's mission and self-learning note.
	TeamMission          bool      `json:"teamMission"`
	TeamSelfLearningNote bool      `json:"teamSelfLearningNote"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
	Version              int64     `json:"version,omitempty"`
}

// PanoDocShare is a Pano doc shared with a team.
type PanoDocShare struct {
	TeamID    string    `json:"teamId"`
	TeamName  string    `json:"teamName"`
	DocID     string    `json:"docId"`
	CreatedAt time.Time `json:"createdAt"`
	Version   int64     `json:"version,omitempty"`
}

// ListPanoDocSharesResponse is a Pano doc's shares.
type ListPanoDocSharesResponse struct {
	Shares []PanoDocShare `json:"shares"`
}

// TeamPanoDoc is a Pano doc shared with a team, with its owner.
type TeamPanoDoc struct {
	PanoDoc
	OwnerID      string `json:"ownerId"`
	OwnerName    string `json:"ownerName,omitempty"`
	OwnerPicture string `json:"ownerPicture,omitempty"`
}

// ListTeamPanoDocsResponse is the Pano docs shared with a team.
type ListTeamPanoDocsResponse struct {
	Docs []TeamPanoDoc `json:"docs"`
}

// TeamPanoDocResponse is one Pano doc shared with a team: its owner's doc,
// as JSON, as the team reads it, with whose it is.
type TeamPanoDocResponse struct {
	Doc map[string]json.RawMessage `json:"doc"`
}

// ListWorkspaceSharesResponse is a workspace's shares.
type ListWorkspaceSharesResponse struct {
	Shares []WorkspaceShare `json:"shares"`
}

// TeamActivity is one change to a team. targetUser, targetEmail and
// targetWorkspaceId are set when the change has one; details is a small
// object, such as a rename's from and to.
type TeamActivity struct {
	ID                string            `json:"id"`
	Action            string            `json:"action"`
	Actor             TeamOwner         `json:"actor"`
	TargetUser        *TeamOwner        `json:"targetUser,omitempty"`
	TargetEmail       string            `json:"targetEmail,omitempty"`
	TargetWorkspaceID string            `json:"targetWorkspaceId,omitempty"`
	Details           map[string]string `json:"details"`
	CreatedAt         time.Time         `json:"createdAt"`
}

// ListTeamActivitiesResponse is a page of a team's activities, newest
// first, at the team's version.
type ListTeamActivitiesResponse struct {
	Activities []TeamActivity `json:"activities"`
	Version    int64          `json:"version"`
}

// PanoDoc is a Pano doc as a team lists it: without its markdown, files,
// comments, linked tasks or the workspaces that wrote it, which a teammate
// reads from its owner's doc.
type PanoDoc struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Excerpt        string    `json:"excerpt"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
	TTLDays        int       `json:"ttlDays"`
	ExpiresAt      time.Time `json:"expiresAt"`
	Color          string    `json:"color"`
	ChecklistDone  int       `json:"checklistDone"`
	ChecklistTotal int       `json:"checklistTotal"`
	Version        int64     `json:"version"`
}
