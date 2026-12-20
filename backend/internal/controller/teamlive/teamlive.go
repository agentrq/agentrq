// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamlive tells teammates' open pages of their teams' changes, on
// the add-on API, as Teams does once it is an add-on: a task change of a
// shared workspace reaches it through Host.Events, the task through
// Host.LiveTask, and each teammate's pages through Host.Live.
package teamlive

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Repository is what the fan-out reads.
type Repository interface {
	ListTeamReaders(ctx context.Context, workspaceID int64) ([]base.TeamReader, error)
	TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (base.TeamWorkspaceRow, error)
	ListTeamMembers(ctx context.Context, teamID int64) ([]base.TeamMemberWithUser, error)
}

// Live is the add-on API the fan-out tells pages through, as a Host gives
// it.
type Live struct {
	Live         func(userID int64, e addon.LiveEvent)
	Listening    func(userID int64) bool
	AnyListening func() bool
	LiveTask     func(ctx context.Context, e addon.Event) (addon.LiveTask, error)
}

// eventPrefix starts the type of an event a team member is sent for a
// team's change: "team.task.created" and so on. A type of its own keeps it
// out of the pages that list the account's own tasks.
const eventPrefix = "team."

// Run tells teammates of each task change events carries, one after
// another, until events closes: its own queue, so a slow read holds up no
// other reader of the server's events.
func Run(ctx context.Context, repo Repository, live Live, events <-chan addon.Event) {
	for e := range events {
		TaskChanged(ctx, repo, live, e)
	}
}

// TaskChanged sends a task event of a workspace to every member of a team
// who reads it there and has their account stream open, tagged with the
// team. Who reads it is asked at every event, so a share withdrawn, a member
// gone or a workspace archived stops the events at once. A task is sent as
// the team's task list shows it, with its owner and shared name, the same in
// every team; one moved out of the workspace since the event is no longer
// its readers' business. Nothing is read while no page at all is open.
func TaskChanged(ctx context.Context, repo Repository, live Live, e addon.Event) {
	if (e.Resource != "task" && e.Resource != "message") || !live.AnyListening() {
		return
	}
	readers, err := repo.ListTeamReaders(ctx, e.WorkspaceID)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspace", e.WorkspaceID).Msg("[teams] failed to list a workspace's team readers")
		return
	}
	var listening []base.TeamReader
	for _, rd := range readers {
		if live.Listening(rd.UserID) {
			listening = append(listening, rd)
		}
	}
	if len(listening) == 0 {
		return
	}
	lt, err := live.LiveTask(ctx, e)
	if err != nil && !errors.Is(err, addon.ErrNotFound) {
		zlog.Warn().Err(err).Int64("workspace", e.WorkspaceID).Msg("[teams] failed to read a shared task")
	}
	if err != nil || lt.Type == "" || lt.WorkspaceID != e.WorkspaceID {
		return
	}
	var task *view.Task
	var shown *entity.TeamWorkspace
	if lt.Type != "task.deleted" {
		task = &view.Task{}
		if err := json.Unmarshal(lt.Payload, task); err != nil {
			zlog.Warn().Err(err).Int64("workspace", e.WorkspaceID).Msg("[teams] failed to read a shared task")
			return
		}
		row, err := repo.TeamWorkspaceInfo(ctx, e.WorkspaceID)
		if err != nil {
			zlog.Warn().Err(err).Int64("workspace", e.WorkspaceID).Msg("[teams] failed to read a shared workspace")
			return
		}
		shown = &entity.TeamWorkspace{ID: row.ID, Name: row.Name, ForkOfID: row.ForkOfID, SharedName: row.SharedName,
			OwnerID: row.UserID, OwnerName: row.OwnerName, OwnerPicture: row.OwnerPicture}
	}
	for _, rd := range listening {
		var payload any = lt.Payload
		if task != nil {
			payload = mapper.FromTaskViewToTeamTaskView(*task, *shown, rd.TeamID)
		}
		live.Live(rd.UserID, addon.LiveEvent{Type: eventPrefix + lt.Type, Scope: rd.TeamID, Payload: payload})
	}
}

// skillEvents name the event a team skill change is sent as, after the team
// prefix: "team.skill.created" and so on.
var skillEvents = map[entity.Action]string{
	entity.ActionTeamSkillCreate: "skill.created",
	entity.ActionTeamSkillDelete: "skill.deleted",
	entity.ActionTeamSkillGive:   "skill.given",
	entity.ActionTeamSkillOptIn:  "skill.optedIn",
	entity.ActionTeamSkillOptOut: "skill.optedOut",
}

// SkillChanged tells every member of the team with their account stream
// open that one of the team's skills changed, so an open team page or
// Skills tab reads them again; any other event it leaves alone.
func SkillChanged(ctx context.Context, repo Repository, live Live, ev entity.CRUDEvent) {
	if ev.ResourceType != entity.ResourceTeamSkill || !live.AnyListening() {
		return
	}
	members, err := repo.ListTeamMembers(ctx, ev.TeamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", ev.TeamID).Msg("[teams] failed to list a team's members for a skill change")
		return
	}
	e := addon.LiveEvent{Type: eventPrefix + skillEvents[ev.Action], Scope: ev.TeamID,
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String()}}
	for _, m := range members {
		if live.Listening(m.UserID) {
			live.Live(m.UserID, e)
		}
	}
}
