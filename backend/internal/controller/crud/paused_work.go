// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// ListPausedWork lists the account's paused event triggers and workflow steps
// with who made each and who changed it last. While several people work in the
// account it lists what an agent made for nobody known too, which runs.
func (c *controller) ListPausedWork(ctx context.Context, req entity.ListPausedWorkRequest) (*entity.ListPausedWorkResponse, error) {
	accountID := monoflake.IDFromBase62(req.UserID).Int64()
	paused, err := c.repository.ListPausedAutomations(ctx, accountID, maxPausedTasks)
	if err != nil {
		return nil, err
	}
	total, err := c.repository.CountPausedAutomations(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var agents base.PausedAutomations
	rs := &entity.ListPausedWorkResponse{Total: total}
	if req.Shared {
		if agents, err = c.repository.ListAgentAutomations(ctx, accountID, maxPausedTasks); err != nil {
			return nil, err
		}
		schedules, err := c.repository.ListAgentSchedules(ctx, accountID, maxPausedTasks)
		if err != nil {
			return nil, err
		}
		for _, t := range schedules {
			rs.AgentMade = append(rs.AgentMade, entity.Automation{ID: t.ID, Kind: entity.AutomationSchedule, Title: t.Title,
				WorkspaceID: t.WorkspaceID, CronSchedule: t.CronSchedule})
		}
	}
	named, err := c.automationNames(ctx, accountID, paused, agents)
	if err != nil {
		return nil, err
	}
	rs.Paused = named(paused)
	rs.AgentMade = append(named(agents), rs.AgentMade...)
	return rs, c.listWhatALeaverMayReach(ctx, accountID, rs)
}

func (c *controller) listWhatALeaverMayReach(ctx context.Context, accountID int64, rs *entity.ListPausedWorkResponse) error {
	left, err := c.repository.ListLeavers(ctx, accountID)
	if err != nil || len(left) == 0 {
		return err
	}
	// 0 is somebody whose account is gone: they left, and nobody can be named.
	rs.LeftUserIDs = slices.DeleteFunc(left, func(id int64) bool { return id == 0 })
	hooks, err := c.repository.ListHookRegistrations(ctx, accountID)
	if err != nil {
		return err
	}
	for _, h := range hooks {
		rs.Hooks = append(rs.Hooks, entity.HookAddress{ID: h.ID, Name: h.Name, Enabled: h.Enabled})
	}
	channels, err := c.repository.ListAccountSlackChannels(ctx, accountID)
	if err != nil {
		return err
	}
	for _, l := range channels {
		rs.SlackChannels = append(rs.SlackChannels, entity.SlackChannel{WorkspaceID: l.WorkspaceID, Name: cmp.Or(l.SlackChannelName, l.SlackChannelID)})
	}
	return nil
}

// automationNames reads the names of the events, workflows and people of all,
// once, and answers how a set of them is told.
func (c *controller) automationNames(ctx context.Context, accountID int64, all ...base.PausedAutomations) (func(base.PausedAutomations) []entity.Automation, error) {
	var ids []int64
	var found, anyStep bool
	for _, a := range all {
		for _, t := range a.Triggers {
			found, ids = true, append(ids, t.MadeForUserID, t.ChangedForUserID)
		}
		for _, s := range a.Steps {
			found, anyStep, ids = true, true, append(ids, s.MadeForUserID, s.ChangedForUserID)
		}
	}
	events, workflows := map[int64]string{}, map[int64]string{}
	people := map[int64]entity.PausedTaskPerson{}
	if found {
		es, err := c.repository.ListEventsByUser(ctx, accountID)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			events[e.ID] = e.Name
		}
		users, err := c.repository.SystemListUsers(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			people[u.ID] = entity.PausedTaskPerson{ID: u.ID, Name: u.Name, Email: u.Email}
		}
	}
	if anyStep {
		ws, err := c.repository.ListWorkflowsByUser(ctx, accountID)
		if err != nil {
			return nil, err
		}
		for _, w := range ws {
			workflows[w.ID] = w.Name
		}
	}
	person := func(id int64) entity.PausedTaskPerson {
		if p, ok := people[id]; ok {
			return p
		}
		return entity.PausedTaskPerson{ID: id}
	}
	return func(a base.PausedAutomations) []entity.Automation {
		var out []entity.Automation
		for _, t := range a.Triggers {
			out = append(out, entity.Automation{ID: t.ID, Kind: entity.AutomationTrigger, Title: t.Title, WorkspaceID: t.WorkspaceID,
				EventID: t.EventID, EventName: events[t.EventID], PausedAt: t.UpdatedAt,
				MadeBy: person(t.MadeForUserID), ChangedBy: person(t.ChangedForUserID)})
		}
		for _, s := range a.Steps {
			out = append(out, entity.Automation{ID: s.ID, Kind: entity.AutomationStep, Title: s.Title, WorkspaceID: s.WorkspaceID,
				EventID: s.EventID, EventName: events[s.EventID], WorkflowID: s.WorkflowID, WorkflowName: workflows[s.WorkflowID],
				PausedAt: s.UpdatedAt, MadeBy: person(s.MadeForUserID), ChangedBy: person(s.ChangedForUserID)})
		}
		return out
	}, nil
}

// StartPausedWork starts the triggers and steps it is given again, or all, as
// req.PersonID's from then on. What an event set off while they were paused is
// not made up for.
func (c *controller) StartPausedWork(ctx context.Context, req entity.StartPausedWorkRequest) (*entity.StartPausedWorkResponse, error) {
	accountID := monoflake.IDFromBase62(req.UserID).Int64()
	triggers, steps, err := c.repository.StartPausedAutomations(ctx, accountID, monoflake.IDFromBase62(req.PersonID).Int64(),
		req.TriggerIDs, req.StepIDs, req.All, time.Now())
	if err != nil {
		return nil, err
	}
	for _, id := range triggers {
		auditOwnedWrite(ctx, audit.WorkspaceEventTriggerUpdate, accountID).Str("event_trigger_id", monoflake.ID(id).String()).
			Msg("paused event trigger started again")
	}
	for _, id := range steps {
		auditOwnedWrite(ctx, audit.AccountWorkflowStepUpdate, accountID).Str("workflow_step_id", monoflake.ID(id).String()).
			Msg("paused workflow step started again")
	}
	return &entity.StartPausedWorkResponse{TriggerIDs: triggers, StepIDs: steps}, nil
}

// CountPausedAutomations is how many triggers and steps wait in the account.
func (c *controller) CountPausedAutomations(ctx context.Context, accountID int64) (int64, error) {
	return c.repository.CountPausedAutomations(ctx, accountID)
}
