// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package livestream puts the CRUD topic's events on the open pages' streams
// and tells the supervisor's listens of a task's change.
package livestream

import (
	"context"
	"errors"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// ForwardCRUDEvent puts a CRUD event on the open pages' streams, as the event
// the web app reacts to. It is the one way a change made by the supervisor's
// MCP, which has no stream of its own, reaches the screen.
func ForwardCRUDEvent(ctx context.Context, repo base.Repository, agents lastTaskAgents, bus *eventbus.Bus, ev entity.CRUDEvent) {
	if publishWorkspaceListChange(bus, ev) || publishPanoChange(bus, ev) {
		publishOwnerTeamsProjectChange(ctx, repo, bus, ev)
		return
	}
	if publishTeamSkillChange(ctx, repo, bus, ev) || publishTeamProjectChange(ctx, repo, bus, ev) ||
		publishTeamIssueChange(ctx, repo, bus, ev) {
		return
	}
	ws, err := repo.SystemGetWorkspace(ctx, ev.WorkspaceID)
	if err != nil {
		return
	}
	ownerID := monoflake.ID(ws.UserID).String()
	if evt, ok := publishTaskDelete(bus, ev, ownerID); ok {
		publishToTeams(ctx, repo, bus, ev.WorkspaceID, evt)
		return
	}

	var taskID int64
	var eventType string

	switch ev.ResourceType {
	case entity.ResourceTask:
		taskID = ev.ResourceID
		switch ev.Action {
		case entity.ActionTaskCreate:
			eventType = "task.created"
		case entity.ActionTaskComplete:
			eventType = "status.updated"
		default:
			eventType = "task.updated"
		}
	case entity.ResourceMessage:
		if ev.Action == entity.ActionMessageCreate {
			msg, err := repo.SystemGetMessage(ctx, ev.ResourceID)
			if err == nil {
				taskID = msg.TaskID
				eventType = "reply.received"
			}
		}
	}

	if taskID != 0 && eventType != "" {
		t, err := taskEventPayload(ctx, repo, taskID)
		if err == nil {
			v := mapper.FromTaskEntityToEventView(modelMapper.FromTaskModelToTaskEntity(t))
			v.Agent = lastTaskAgent(ctx, agents, taskID)
			agenttask.NameMessages(ctx, agents, t.Messages, v.Messages)
			evt := eventbus.Event{Type: eventType, Payload: v}
			bus.Publish(ev.WorkspaceID, ownerID, evt)
			// The payload is the task as it is now. Moved since the event,
			// as a fork's merge moves one, it is no longer the business of
			// the readers of the workspace the event names.
			if t.WorkspaceID == ev.WorkspaceID {
				publishToTeams(ctx, repo, bus, t.WorkspaceID, evt)
			}
			// The issue it works on followed it, in the change's transaction.
			if t.IssueID != 0 {
				publishIssueUpdates(ctx, repo, bus, []int64{t.IssueID})
			}
		}
	}
}

// lastTaskAgents is the part of the crud controller that names the agent a
// task's card shows, and the one behind each of its replies.
type lastTaskAgents interface {
	LastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]string, error)
	MessageWriters(ctx context.Context, msgs []model.Message) (map[int64]entity.TaskAgent, error)
}

// lastTaskAgent names the agent behind the task's latest change made by one,
// so the card names an agent as soon as one picks the task up. A failed
// lookup leaves it out, and the page keeps the name it already had.
func lastTaskAgent(ctx context.Context, agents lastTaskAgents, taskID int64) string {
	if agents == nil {
		return ""
	}
	names, err := agents.LastTaskAgents(ctx, []int64{taskID})
	if err != nil {
		return ""
	}
	return names[taskID]
}

// workspacesChangedEvent tells the web app to read its workspace list again.
const workspacesChangedEvent = "workspaces.changed"

// publishWorkspaceListChange puts a workspace being added, changed or removed
// on its owner's stream, and reports whether ev was a workspace
// event at all. Without it a workspace created, forked or merged anywhere but
// the open tab — by the supervisor's MCP, say — shows only after a reload.
//
// The owner comes from the event, not the row: a deleted workspace has none.
// A fork emits a create as well as its fork create, so only the create is sent.
func publishWorkspaceListChange(bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceWorkspace {
		return false
	}
	switch ev.Action {
	// An update can archive or rename, which moves or removes the row too.
	case entity.ActionWorkspaceCreate, entity.ActionWorkspaceUpdate, entity.ActionWorkspaceDelete, entity.ActionWorkspaceForkMerge, entity.ActionWorkspaceResetID:
		bus.Publish(0, monoflake.ID(ev.UserID).String(), eventbus.Event{
			Type:    workspacesChangedEvent,
			Payload: map[string]string{"workspaceId": monoflake.ID(ev.ResourceID).String()},
		})
	}
	return true
}

// publishTaskDelete puts a deleted task on the stream, and returns the event
// when ev was a delete. It is sent from here, not by the REST handler, so a
// delete by the supervisor's MCP removes the task from open pages too. The
// task row is gone, so the event carries only its id.
func publishTaskDelete(bus *eventbus.Bus, ev entity.CRUDEvent, ownerID string) (eventbus.Event, bool) {
	if ev.ResourceType != entity.ResourceTask || ev.Action != entity.ActionTaskDelete {
		return eventbus.Event{}, false
	}
	evt := eventbus.Event{
		Type:    "task.deleted",
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String()},
	}
	bus.Publish(ev.WorkspaceID, ownerID, evt)
	return evt, true
}

// teamEventPrefix starts the type of a task event a team member is sent for
// a workspace shared with the team: "team.task.created" and so on. A type of
// its own keeps it out of the pages that list the account's own tasks.
const teamEventPrefix = "team."

// teamReaders is what publishToTeams reads.
type teamReaders interface {
	ListTeamReaders(ctx context.Context, workspaceID int64) ([]base.TeamReader, error)
	TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (base.TeamWorkspaceRow, error)
}

// publishToTeams sends a task event of the workspace to every member of a
// team who reads it there and has their account stream open, tagged with the
// team. Who reads it is asked at every event, so a share withdrawn, a member
// gone or a workspace archived stops the events at once. A task is sent as
// the team's task list shows it, with its owner and shared name, the same
// in every team.
func publishToTeams(ctx context.Context, repo teamReaders, bus *eventbus.Bus, workspaceID int64, evt eventbus.Event) {
	if !bus.AnyUserSubscribed() {
		return
	}
	readers, err := repo.ListTeamReaders(ctx, workspaceID)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspace", workspaceID).Msg("[teams] failed to list a workspace's team readers")
		return
	}
	var shown *entity.TeamWorkspace
	for _, rd := range readers {
		userID := monoflake.ID(rd.UserID).String()
		if !bus.UserSubscribed(userID) {
			continue
		}
		payload := evt.Payload
		if task, ok := payload.(view.Task); ok {
			if shown == nil {
				row, err := repo.TeamWorkspaceInfo(ctx, workspaceID)
				if err != nil {
					zlog.Warn().Err(err).Int64("workspace", workspaceID).Msg("[teams] failed to read a shared workspace")
					return
				}
				shown = &entity.TeamWorkspace{ID: row.ID, Name: row.Name, ForkOfID: row.ForkOfID, SharedName: row.SharedName,
					OwnerID: row.UserID, OwnerName: row.OwnerName, OwnerPicture: row.OwnerPicture}
			}
			payload = mapper.FromTaskViewToTeamTaskView(task, *shown, rd.TeamID)
		}
		bus.Publish(0, userID, eventbus.Event{Type: teamEventPrefix + evt.Type, Payload: payload, TeamID: monoflake.ID(rd.TeamID).String()})
	}
}

// teamSkillEvents name the event a team skill change is sent as, after the
// team prefix: "team.skill.created" and so on.
var teamSkillEvents = map[entity.Action]string{
	entity.ActionTeamSkillCreate: "skill.created",
	entity.ActionTeamSkillDelete: "skill.deleted",
	entity.ActionTeamSkillGive:   "skill.given",
	entity.ActionTeamSkillOptIn:  "skill.optedIn",
	entity.ActionTeamSkillOptOut: "skill.optedOut",
}

// teamMembers is the part of the repository that lists a team.
type teamMembers interface {
	ListTeamMembers(ctx context.Context, teamID int64) ([]base.TeamMemberWithUser, error)
}

// publishTeamSkillChange tells every member of the team with their account
// stream open that one of the team's skills changed, so an open team page
// or Skills tab reads them again.
func publishTeamSkillChange(ctx context.Context, repo teamMembers, bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceTeamSkill {
		return false
	}
	if !bus.AnyUserSubscribed() {
		return true
	}
	members, err := repo.ListTeamMembers(ctx, ev.TeamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", ev.TeamID).Msg("[teams] failed to list a team's members for a skill change")
		return true
	}
	evt := eventbus.Event{Type: teamEventPrefix + teamSkillEvents[ev.Action], TeamID: monoflake.ID(ev.TeamID).String(),
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String()}}
	for _, m := range members {
		if userID := monoflake.ID(m.UserID).String(); bus.UserSubscribed(userID) {
			bus.Publish(0, userID, evt)
		}
	}
	return true
}

// teamProjectEvents name the event a project change is sent as, after the
// team prefix; any other change to a project, its milestones, links or
// workspaces, is "project.updated".
var teamProjectEvents = map[entity.Action]string{
	entity.ActionProjectCreate: "project.created",
	entity.ActionProjectDelete: "project.deleted",
}

// publishTeamProjectChange tells every member of the team with their
// account stream open that one of its projects changed, so an open
// Projects page or project page reads it again. A change naming no project,
// one that may have taken parts off any of them, is sent without an id, which
// every open project page of the team reads again for.
func publishTeamProjectChange(ctx context.Context, repo teamMembers, bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceTeamProject {
		return false
	}
	name, ok := teamProjectEvents[ev.Action]
	if !ok {
		name = "project.updated"
	}
	payload := map[string]string{"action": ev.Action.String()}
	if ev.ResourceID != 0 {
		payload["id"] = monoflake.ID(ev.ResourceID).String()
	}
	sendToTeam(ctx, repo, bus, ev.TeamID, eventbus.Event{Type: teamEventPrefix + name, TeamID: monoflake.ID(ev.TeamID).String(), Payload: payload})
	return true
}

// sendToTeam puts evt on the stream of every member of the team with theirs
// open, reading the team only when someone has one open.
func sendToTeam(ctx context.Context, repo teamMembers, bus *eventbus.Bus, teamID int64, evt eventbus.Event) {
	if !bus.AnyUserSubscribed() {
		return
	}
	members, err := repo.ListTeamMembers(ctx, teamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", teamID).Msg("[teams] failed to list a team's members for a project change")
		return
	}
	for _, m := range members {
		if userID := monoflake.ID(m.UserID).String(); bus.UserSubscribed(userID) {
			bus.Publish(0, userID, evt)
		}
	}
}

// ownerTeams is the part of the repository that lists an account's teams
// and their members.
type ownerTeams interface {
	teamMembers
	ListTeamsForUser(ctx context.Context, userID int64) ([]base.TeamWithCount, error)
}

// publishOwnerTeamsProjectChange tells the teams of a workspace's or a doc's
// owner that their projects may have changed: an archive or delete takes the
// workspace or the doc off every project, a rename shows on them, and the
// shares that named the teams may already be gone with it.
func publishOwnerTeamsProjectChange(ctx context.Context, repo ownerTeams, bus *eventbus.Bus, ev entity.CRUDEvent) {
	switch {
	case ev.ResourceType == entity.ResourceWorkspace && (ev.Action == entity.ActionWorkspaceUpdate || ev.Action == entity.ActionWorkspaceDelete):
	case ev.ResourceType == entity.ResourcePano && ev.Action == entity.ActionPanoDelete:
	default:
		return
	}
	if !bus.AnyUserSubscribed() {
		return
	}
	teams, err := repo.ListTeamsForUser(ctx, ev.UserID)
	if err != nil {
		zlog.Warn().Err(err).Int64("user", ev.UserID).Msg("[teams] failed to list an owner's teams for a project change")
		return
	}
	for _, t := range teams {
		teamID := monoflake.ID(t.ID).String()
		sendToTeam(ctx, repo, bus, t.ID, eventbus.Event{Type: teamEventPrefix + "project.updated", TeamID: teamID,
			Payload: map[string]string{"action": ev.Action.String()}})
	}
}

// teamIssueEvents name the event an issue change is sent as, after the team
// prefix; any other change to an issue is "issue.updated".
var teamIssueEvents = map[entity.Action]string{
	entity.ActionIssueCreate:    "issue.created",
	entity.ActionIssueTriggered: "issue.created",
	entity.ActionIssueDelete:    "issue.deleted",
}

// publishTeamIssueChange tells every member of the team with their account
// stream open that one of its issues changed, so an open board, list or
// issue page reads it again. A clean-up's event that names no team is sent
// to the issue's, by publishIssueUpdates.
func publishTeamIssueChange(ctx context.Context, repo issueTeams, bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceTeamIssue {
		return false
	}
	if ev.ResourceID == 0 || !bus.AnyUserSubscribed() {
		return true
	}
	if ev.TeamID == 0 {
		publishIssueUpdates(ctx, repo, bus, []int64{ev.ResourceID})
		return true
	}
	members, err := repo.ListTeamMembers(ctx, ev.TeamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", ev.TeamID).Msg("[teams] failed to list a team's members for an issue change")
		return true
	}
	name, ok := teamIssueEvents[ev.Action]
	if !ok {
		name = "issue.updated"
	}
	publishToMembers(bus, members, eventbus.Event{Type: teamEventPrefix + name, TeamID: monoflake.ID(ev.TeamID).String(),
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String(), "action": ev.Action.String()}})
	return true
}

// issueTeams is the part of the repository that names issues' teams.
type issueTeams interface {
	teamMembers
	ListIssueTeams(ctx context.Context, issueIDs []int64) ([]model.Issue, error)
}

// publishIssueUpdates sends team.issue.updated for each issue to every
// member of its team with their account stream open: an issue that moved
// with its task, or that a clean-up worked out again. An issue gone since is
// left out.
func publishIssueUpdates(ctx context.Context, repo issueTeams, bus *eventbus.Bus, issueIDs []int64) {
	if len(issueIDs) == 0 || !bus.AnyUserSubscribed() {
		return
	}
	rows, err := repo.ListIssueTeams(ctx, issueIDs)
	if err != nil {
		zlog.Warn().Err(err).Msg("[teams] failed to read the teams of changed issues")
		return
	}
	members := map[int64][]base.TeamMemberWithUser{}
	for _, iss := range rows {
		ms, ok := members[iss.TeamID]
		if !ok {
			if ms, err = repo.ListTeamMembers(ctx, iss.TeamID); err != nil {
				zlog.Warn().Err(err).Int64("team", iss.TeamID).Msg("[teams] failed to list a team's members for an issue change")
				continue
			}
			members[iss.TeamID] = ms
		}
		publishToMembers(bus, ms, eventbus.Event{Type: teamEventPrefix + "issue.updated", TeamID: monoflake.ID(iss.TeamID).String(),
			Payload: map[string]string{"id": monoflake.ID(iss.ID).String(), "action": entity.ActionIssueUpdate.String()}})
	}
}

// publishToMembers puts evt on the stream of each member who has one open.
func publishToMembers(bus *eventbus.Bus, members []base.TeamMemberWithUser, evt eventbus.Event) {
	for _, m := range members {
		if userID := monoflake.ID(m.UserID).String(); bus.UserSubscribed(userID) {
			bus.Publish(0, userID, evt)
		}
	}
}

// panoChangedEvent tells an open Pano board to read the Pano again.
const panoChangedEvent = "pano.changed"

// publishPanoChange puts a Pano doc written, deleted, commented on or given
// attachments on its owner's stream, and reports whether ev was a Pano event.
// Agents write the Pano from other workspaces, so without it the board shows
// their docs only after a reload.
func publishPanoChange(bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourcePano {
		return false
	}
	bus.Publish(0, monoflake.ID(ev.UserID).String(), eventbus.Event{
		Type:    panoChangedEvent,
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String(), "action": ev.Action.String()},
	})
	return true
}

// panoTaskSyncer keeps the checklist items assigned to a task in step with it.
type panoTaskSyncer interface {
	SyncPanoTask(ctx context.Context, taskID int64) (int64, []int64, error)
}

// SyncPanoAssignees recounts the checklists of the Pano docs linked to a task
// when its status changes — by the person, the agent or the supervisor — and
// tells open boards, which read the new status from the task. The pubsub is in-process, so
// only the instance that changed the task writes the docs.
func SyncPanoAssignees(ctx context.Context, pano panoTaskSyncer, bus *eventbus.Bus, ev entity.CRUDEvent) {
	if ev.ResourceType != entity.ResourceTask || (ev.Action != entity.ActionTaskUpdate && ev.Action != entity.ActionTaskComplete) {
		return
	}
	uid, ids, err := pano.SyncPanoTask(ctx, ev.ResourceID)
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		zlog.Warn().Err(err).Int64("task", ev.ResourceID).Msg("[pano] failed to sync an assigned task's status")
	}
	for _, id := range ids {
		bus.Publish(0, monoflake.ID(uid).String(), eventbus.Event{
			Type:    panoChangedEvent,
			Payload: map[string]string{"id": monoflake.ID(id).String(), "action": entity.ActionPanoUpdate.String()},
		})
	}
}

// taskListeners are the supervisor's listens to tasks (coremcp.TaskListeners).
type taskListeners interface {
	Listening() bool
	TaskChanged(workspaceID, taskID, delegatedByWorkspaceID int64)
}

// NotifyTaskListeners tells the supervisor's listens that a task changed: the
// task itself, or a message in it, a question or permission request of its
// agent included. It reads nothing while nobody listens.
func NotifyTaskListeners(ctx context.Context, repo base.Repository, listeners taskListeners, ev entity.CRUDEvent) {
	if !listeners.Listening() {
		return
	}
	var taskID int64
	switch ev.ResourceType {
	case entity.ResourceTask:
		taskID = ev.ResourceID
	case entity.ResourceMessage:
		msg, err := repo.SystemGetMessage(ctx, ev.ResourceID)
		if err != nil {
			return
		}
		taskID = msg.TaskID
	default:
		return
	}
	// A deleted task is gone: its workspace comes from the event, and the
	// workspace that delegated it is no longer known.
	workspaceID, delegatedBy := ev.WorkspaceID, int64(0)
	if t, err := repo.SystemGetTask(ctx, taskID); err == nil {
		workspaceID, delegatedBy = t.WorkspaceID, t.CreatedByWorkspaceID
	}
	listeners.TaskChanged(workspaceID, taskID, delegatedBy)
}

// taskEventPayload loads the task an SSE event is about, with its messages.
//
// Tool calls are left out: they arrive one at a time as toolCall.updated, and
// a client keeps the relations a payload does not carry (mergeTaskUpdate).
// Reloading every call on each event grew as N² over a long run (#921).
//
// A relation that fails to load is left as it is instead of failing the
// publish: an event that reports a status change late-but-complete is worth
// more than no event at all.
func taskEventPayload(ctx context.Context, repo base.Repository, taskID int64) (model.Task, error) {
	t, err := repo.SystemGetTask(ctx, taskID)
	if err != nil {
		return model.Task{}, err
	}
	if messages, err := repo.ListMessages(ctx, t.ID); err == nil {
		t.Messages = messages
	}
	return t, nil
}
