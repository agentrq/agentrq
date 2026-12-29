// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/mustafaturan/monoflake"
)

// AccountMaxExportsPerDay is account.maxExportsPerDay: how many times one
// account may download its data in any 24 hours. 0 is no cap.
var AccountMaxExportsPerDay = DefaultAccountMaxExportsPerDay

// DefaultAccountMaxExportsPerDay is the cap a server starts with.
const DefaultAccountMaxExportsPerDay = 2

// exportWindow is the window AccountMaxExportsPerDay counts over.
const exportWindow = 24 * time.Hour

// exportTaskPage is how many tasks, with their messages, an export reads at
// a time.
const exportTaskPage = 500

// AccountExportController gathers everything an account owns, for the person
// to download.
type AccountExportController interface {
	ExportAccountData(ctx context.Context, req entity.ExportAccountDataRequest) (*entity.AccountExport, error)
}

// ExportAccountData counts the download against AccountMaxExportsPerDay,
// then reads the account's settings, presets, workspaces
// (archived too), memories, Pano docs, events with their triggers and
// workflows, skills with their files, and every task with its conversation.
// Attachments are left out: they are downloaded where they are shown.
func (c *controller) ExportAccountData(ctx context.Context, req entity.ExportAccountDataRequest) (*entity.AccountExport, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid request")
	}
	person := cmp.Or(monoflake.IDFromBase62(req.PersonID).Int64(), uid)
	now := time.Now().UTC()
	if err := c.countAccountExport(ctx, uid, now); err != nil {
		return nil, err
	}
	out := &entity.AccountExport{
		Version:    entity.AccountExportVersion,
		ExportedAt: now,
		Profile:    entity.AccountExportProfile{ID: person, Email: req.Email, Name: req.Name},
		Presets:    []entity.AccountExportPreset{},
		Workspaces: []entity.AccountExportWorkspace{},
		Memories:   []entity.AccountExportMemory{},
		PanoDocs:   []entity.AccountExportPanoDoc{},
		Tasks:      []entity.AccountExportTask{},

		OrganizationName: req.OrganizationName,
	}

	settings, err := c.repository.ListAccountSettings(ctx, person)
	if err != nil {
		return nil, err
	}
	out.Settings = accountSettingsOf(settings)

	presets, err := c.repository.ExportPresets(ctx, uid)
	if err != nil {
		return nil, err
	}
	for _, p := range presets {
		out.Presets = append(out.Presets, entity.AccountExportPreset{WorkspaceID: p.WorkspaceID, Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt})
	}

	workspaces, err := c.repository.ListWorkspaces(ctx, uid, true)
	if err != nil {
		return nil, err
	}
	for _, w := range workspaces {
		out.Workspaces = append(out.Workspaces, mapper.FromWorkspaceEntityToAccountExport(mapper.FromWorkspaceModelToWorkspaceEntity(w)))
	}

	memories, err := c.repository.ExportMemories(ctx, uid)
	if err != nil {
		return nil, err
	}
	for _, m := range memories {
		out.Memories = append(out.Memories, entity.AccountExportMemory{WorkspaceID: m.WorkspaceID, Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt})
	}

	docs, err := c.repository.ExportPanoDocs(ctx, uid, now)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		out.PanoDocs = append(out.PanoDocs, entity.AccountExportPanoDoc{ID: d.ID, Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt})
	}

	if err := c.exportEvents(ctx, uid, out); err != nil {
		return nil, err
	}
	if err := c.exportSkills(ctx, uid, out); err != nil {
		return nil, err
	}

	for after := int64(0); ; {
		tasks, err := c.repository.ExportTasks(ctx, uid, after, exportTaskPage)
		if err != nil {
			return nil, err
		}
		if len(tasks) == 0 {
			break
		}
		if err := c.appendExportTasks(ctx, out, tasks); err != nil {
			return nil, err
		}
		if len(tasks) < exportTaskPage {
			break
		}
		after = tasks[len(tasks)-1].ID
	}
	if out.Sections, err = c.exportSections(ctx, uid); err != nil {
		return nil, err
	}
	dropLater(out)
	// Who asked, the person, is emailed that the data was taken, from this
	// event.
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionAccountExport,
		UserID:       uid,
		ResourceType: entity.ResourceUser,
		ResourceID:   person,
		Actor:        entity.ActorHuman,
	})
	return out, nil
}

// exportEvents adds the account's events, their triggers and its workflows.
func (c *controller) exportEvents(ctx context.Context, uid int64, out *entity.AccountExport) error {
	out.HasEvents = true
	events, err := c.repository.ListEventsByUser(ctx, uid)
	if err != nil {
		return err
	}
	for _, e := range events {
		out.Events = append(out.Events, mapper.FromEventModelToAccountExport(e))
	}
	triggers, err := c.repository.ExportEventTriggers(ctx, uid)
	if err != nil {
		return err
	}
	for _, t := range triggers {
		out.Triggers = append(out.Triggers, mapper.FromEventTriggerModelToAccountExport(t))
	}
	workflows, err := c.repository.ListWorkflowsByUser(ctx, uid)
	if err != nil {
		return err
	}
	for _, w := range workflows {
		out.Workflows = append(out.Workflows, mapper.FromWorkflowModelToAccountExport(w))
	}
	steps, err := c.repository.ExportWorkflowSteps(ctx, uid)
	if err != nil {
		return err
	}
	for _, s := range steps {
		out.WorkflowSteps = append(out.WorkflowSteps, mapper.FromWorkflowStepModelToAccountExport(s))
	}
	return nil
}

// dropLater takes out of e what was made while it was read, after its export
// time: the next file has it. In this one, an import would bring it in and
// then again from the next, as it is newer than the cutoff this one leaves.
func dropLater(e *entity.AccountExport) {
	later := func(id int64) bool { return idgen.Time(id).After(e.ExportedAt) }
	e.Workspaces = slices.DeleteFunc(e.Workspaces, func(w entity.AccountExportWorkspace) bool { return later(w.ID) })
	e.Presets = slices.DeleteFunc(e.Presets, func(p entity.AccountExportPreset) bool { return later(p.WorkspaceID) })
	e.Memories = slices.DeleteFunc(e.Memories, func(m entity.AccountExportMemory) bool { return later(m.WorkspaceID) })
	e.PanoDocs = slices.DeleteFunc(e.PanoDocs, func(d entity.AccountExportPanoDoc) bool { return later(d.ID) })
	e.Events = slices.DeleteFunc(e.Events, func(v entity.AccountExportEvent) bool { return later(v.ID) })
	e.Triggers = slices.DeleteFunc(e.Triggers, func(t entity.AccountExportTrigger) bool { return later(t.ID) })
	e.Workflows = slices.DeleteFunc(e.Workflows, func(w entity.AccountExportWorkflow) bool { return later(w.ID) })
	e.WorkflowSteps = slices.DeleteFunc(e.WorkflowSteps, func(s entity.AccountExportWorkflowStep) bool { return later(s.ID) || later(s.WorkflowID) })
	e.Skills = slices.DeleteFunc(e.Skills, func(s entity.AccountExportSkill) bool { return later(s.ID) })
	e.SkillFiles = slices.DeleteFunc(e.SkillFiles, func(f entity.AccountExportSkillFile) bool { return later(f.SkillID) })
	e.SkillWorkspaces = slices.DeleteFunc(e.SkillWorkspaces, func(w entity.AccountExportSkillWorkspace) bool { return later(w.SkillID) || later(w.WorkspaceID) })
	e.Tasks = slices.DeleteFunc(e.Tasks, func(t entity.AccountExportTask) bool { return later(t.ID) })
}

// countAccountExport keeps this download and refuses it when it is past the
// cap. Kept first and counted after, so two downloads at once cannot both
// slip under it; a refused one is forgotten again.
func (c *controller) countAccountExport(ctx context.Context, uid int64, now time.Time) error {
	limit := AccountMaxExportsPerDay
	if limit <= 0 {
		return nil
	}
	id := c.idgen.NextID()
	if err := c.repository.RecordAccountExport(ctx, model.AccountExport{ID: id, UserID: uid, CreatedAt: now}); err != nil {
		return err
	}
	times, err := c.repository.ListAccountExportsSince(ctx, uid, now.Add(-exportWindow))
	if err != nil {
		return err
	}
	if len(times) <= limit {
		return nil
	}
	if err := c.repository.ForgetAccountExport(ctx, id); err != nil {
		return err
	}
	// This one is the newest. Of the others, a slot frees when all but
	// limit-1 of them have aged out.
	others := times[:len(times)-1]
	return &entity.AccountExportThrottled{Limit: limit, RetryAt: others[len(others)-limit].Add(exportWindow)}
}

// appendExportTasks adds a page of tasks to out, each with its messages.
func (c *controller) appendExportTasks(ctx context.Context, out *entity.AccountExport, tasks []model.Task) error {
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	messages, err := c.repository.ExportMessages(ctx, ids)
	if err != nil {
		return err
	}
	// The ids are from the account's own rows, so whoever is named worked on
	// this account.
	var people []int64
	for _, t := range tasks {
		people = append(people, t.CreatedByUserID)
	}
	for _, m := range messages {
		people = append(people, m.ByUserID)
	}
	slices.Sort(people)
	people = slices.DeleteFunc(slices.Compact(people), func(id int64) bool { return id == 0 })
	var named map[int64]entity.User
	if len(people) > 0 {
		if named, err = c.peopleByID(ctx, people); err != nil {
			return err
		}
	}
	name := func(id int64) string {
		if id == 0 {
			return ""
		}
		if u, ok := named[id]; ok {
			return u.Name
		}
		return entity.FormerMember
	}
	byTask := make(map[int64][]entity.AccountExportMessage, len(tasks))
	for _, m := range messages {
		byTask[m.TaskID] = append(byTask[m.TaskID], entity.AccountExportMessage{Sender: m.Sender, PersonName: name(m.ByUserID), Text: m.Text, CreatedAt: m.CreatedAt})
	}
	for _, t := range tasks {
		msgs := byTask[t.ID]
		if msgs == nil {
			msgs = []entity.AccountExportMessage{}
		}
		out.Tasks = append(out.Tasks, entity.AccountExportTask{
			ID: t.ID, WorkspaceID: t.WorkspaceID, ParentID: t.ParentID, Title: t.Title, Body: t.Body,
			Status: t.Status, CreatedBy: t.CreatedBy, CreatedByName: name(t.CreatedByUserID), Assignee: t.Assignee, CronSchedule: t.CronSchedule,
			CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Messages: msgs,
			CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, FromEventID: t.TriggerID,
		})
	}
	return nil
}
