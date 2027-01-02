// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// AccountMaxExportsPerDay is account.maxExportsPerDay: how many times one
// account may download its data in any 24 hours. 0 is no cap.
var AccountMaxExportsPerDay = DefaultAccountMaxExportsPerDay

// DefaultAccountMaxExportsPerDay is the cap a server starts with.
const DefaultAccountMaxExportsPerDay = 2

// exportWindow is the window AccountMaxExportsPerDay counts over.
const exportWindow = 24 * time.Hour

// How much an export reads at a time: tasks with their messages, memories,
// and Pano docs.
const (
	exportTaskPage   = 100
	exportMemoryPage = 100
	exportDocPage    = 10
)

// exportWait is how long an export waits for its turn: with the wait for room
// for its file, a third of the minute a proxy gives a request. A test's is
// shorter.
var exportWait = 10 * time.Second

// AccountExportController gathers everything an account owns, for the person
// to download.
type AccountExportController interface {
	ExportAccountData(ctx context.Context, req entity.ExportAccountDataRequest, write func(part *entity.AccountExport) error) (*entity.AccountExported, error)
}

// ExportAccountData counts the download against AccountMaxExportsPerDay,
// then reads the account's settings, presets, workspaces
// (archived too), memories, Pano docs, events with their triggers and
// workflows, skills with their files, and every task with its conversation.
// Attachments are only listed, each with its link where the server keeps a
// lasting public one.
//
// It hands write a part at a time, in the order of the file, and keeps none:
// a large account would take most of a small server's memory. For the same
// reason a server writes one export at a time, and none while it reads an
// import; who waits too long gets entity.ErrAccountExportBusy. That one, and
// one that fails, is not counted.
func (c *controller) ExportAccountData(ctx context.Context, req entity.ExportAccountDataRequest, write func(part *entity.AccountExport) error) (_ *entity.AccountExported, failed error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid request")
	}
	if entity.ExportsOff.File(addon.AccountFileKind) {
		return nil, entity.ErrExportOff
	}
	ctx = addon.WithExportWithout(ctx, entity.ExportsOff.AddOns())
	person := cmp.Or(monoflake.IDFromBase62(req.PersonID).Int64(), uid)
	// Before its turn, which one past the cap would only take from others.
	counted, err := c.countExport(ctx, base.FileOf{UserID: uid, Kind: addon.AccountFileKind}, AccountMaxExportsPerDay, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	defer func() { failed = c.uncounted(ctx, counted, AccountMaxExportsPerDay, failed) }()
	leave, ok := c.bigWork.Take(ctx, exportWait)
	if !ok {
		return nil, entity.ErrAccountExportBusy
	}
	defer leave()
	defer bigwork.Lighter()()
	now := time.Now().UTC()
	x := &accountExport{c: c, uid: uid, now: now, write: write}
	rows, err := c.repository.ListAccountSettings(ctx, person)
	if err != nil {
		return nil, err
	}
	settings, err := c.settingsOf(ctx, person, rows)
	if err != nil {
		return nil, err
	}
	// The first part, which alone says whose the file is.
	if err := write(&entity.AccountExport{
		Version:          entity.AccountExportVersion,
		ExportedAt:       now,
		Profile:          entity.AccountExportProfile{ID: person, Email: req.Email, Name: req.Name},
		OrganizationName: req.OrganizationName,
		Settings:         settings,
	}); err != nil {
		return nil, err
	}
	for _, step := range []func(context.Context) error{x.presets, x.workspaces, x.memories, x.panoDocs, x.events, x.skills, x.tasks, x.links, x.merged, x.sections} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	if x.linked {
		x.notes = append(x.notes, addon.DataNote{Text: noteLinks})
	}
	for _, s := range c.addOns.ExportNotes {
		if slices.Contains(addon.ExportWithout(ctx), s.Name) {
			// It may name the export that is off.
			continue
		}
		if err := guarded(func() error {
			notes, err := s.Say(ctx, uid, person)
			x.notes = append(x.notes, notes...)
			return err
		}); err != nil {
			return nil, fmt.Errorf("an add-on's notes of the export: %w", err)
		}
	}
	// Who asked, the person, is emailed that the data was taken, from this
	// event.
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionAccountExport,
		UserID:       uid,
		ResourceType: entity.ResourceUser,
		ResourceID:   person,
		Actor:        entity.ActorHuman,
	})
	return &entity.AccountExported{ExportedAt: now, Notes: x.notes}, nil
}

// accountExport is one export under way.
type accountExport struct {
	c     *controller
	uid   int64
	now   time.Time
	write func(part *entity.AccountExport) error
	notes []addon.DataNote
	// linked is whether the file has a link to an attachment.
	linked bool
}

// noteLinks is what the links in a file mean to who has it.
const noteLinks = "The file has links to your attachments and to the files of your Pano docs. They work until this server, or its data, is gone. Keep the export private: whoever has it can open them."

// hasLinks reports whether e has a file with a link.
func hasLinks(e *entity.AccountExport) bool {
	linked := func(files []entity.AccountExportFile) bool {
		return slices.ContainsFunc(files, func(f entity.AccountExportFile) bool { return f.URL != "" })
	}
	return slices.ContainsFunc(e.PanoDocs, func(d entity.AccountExportPanoDoc) bool { return linked(d.Files) }) ||
		slices.ContainsFunc(e.Tasks, func(t entity.AccountExportTask) bool {
			return linked(t.Files) || slices.ContainsFunc(t.Messages, func(m entity.AccountExportMessage) bool { return linked(m.Files) })
		})
}

// part writes e without what was made after the export began.
func (x *accountExport) part(e entity.AccountExport) error {
	e.ExportedAt = x.now
	dropLater(&e)
	x.linked = x.linked || hasLinks(&e)
	return x.write(&e)
}

func (x *accountExport) presets(ctx context.Context) error {
	presets, err := x.c.repository.ExportPresets(ctx, x.uid)
	if err != nil {
		return err
	}
	var out entity.AccountExport
	for _, p := range presets {
		out.Presets = append(out.Presets, entity.AccountExportPreset{WorkspaceID: p.WorkspaceID, Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt})
	}
	return x.part(out)
}

func (x *accountExport) workspaces(ctx context.Context) error {
	workspaces, err := x.c.repository.ListWorkspaces(ctx, x.uid, true)
	if err != nil {
		return err
	}
	var out entity.AccountExport
	for _, w := range workspaces {
		out.Workspaces = append(out.Workspaces, mapper.FromWorkspaceEntityToAccountExport(mapper.FromWorkspaceModelToWorkspaceEntity(w)))
	}
	return x.part(out)
}

// pages writes what read answers for the row before it, nil at first, until a
// page is not full.
func pages[M any](full int, read func(last *M) ([]M, error), write func([]M) error) error {
	for last := (*M)(nil); ; {
		page, err := read(last)
		if err != nil || len(page) == 0 {
			return err
		}
		if err := write(page); err != nil || len(page) < full {
			return err
		}
		last = &page[len(page)-1]
	}
}

func (x *accountExport) memories(ctx context.Context) error {
	return pages(exportMemoryPage, func(last *model.Memory) ([]model.Memory, error) {
		if last == nil {
			last = &model.Memory{}
		}
		return x.c.repository.ExportMemories(ctx, x.uid, last.WorkspaceID, last.Name, exportMemoryPage)
	}, func(memories []model.Memory) error {
		var out entity.AccountExport
		for _, m := range memories {
			out.Memories = append(out.Memories, entity.AccountExportMemory{WorkspaceID: m.WorkspaceID, Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt})
		}
		return x.part(out)
	})
}

func (x *accountExport) panoDocs(ctx context.Context) error {
	return pages(exportDocPage, func(last *model.PanoDoc) ([]model.PanoDoc, error) {
		if last == nil {
			last = &model.PanoDoc{}
		}
		return x.c.repository.ExportPanoDocs(ctx, x.uid, x.now, last.ID, exportDocPage)
	}, func(docs []model.PanoDoc) error {
		ids := make([]int64, len(docs))
		for i, d := range docs {
			ids[i] = d.ID
		}
		files, err := x.c.repository.ExportPanoFiles(ctx, ids)
		if err != nil {
			return err
		}
		of := map[int64][]entity.AccountExportFile{}
		for _, f := range files {
			of[f.DocID] = append(of[f.DocID], mapper.FromPanoFileModelToAccountExport(f, storage.ShareURL(x.c.panoStorage, f.StorageID, "")))
		}
		var out entity.AccountExport
		for _, d := range docs {
			out.PanoDocs = append(out.PanoDocs, entity.AccountExportPanoDoc{ID: d.ID, Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, Color: entity.PanoColor(d.Color).String(), TTLDays: d.TTLDays, Files: of[d.ID]})
		}
		return x.part(out)
	})
}

func (x *accountExport) events(ctx context.Context) error {
	var out entity.AccountExport
	if err := x.c.exportEvents(ctx, x.uid, &out); err != nil {
		return err
	}
	return x.part(out)
}

func (x *accountExport) tasks(ctx context.Context) error {
	return pages(exportTaskPage, func(last *model.Task) ([]model.Task, error) {
		if last == nil {
			last = &model.Task{}
		}
		return x.c.repository.ExportTasks(ctx, x.uid, last.ID, exportTaskPage)
	}, func(tasks []model.Task) error {
		var out entity.AccountExport
		if err := x.c.appendExportTasks(ctx, &out, tasks); err != nil {
			return err
		}
		return x.part(out)
	})
}

// links are what waits for what, and the tasks of each doc.
func (x *accountExport) links(ctx context.Context) error {
	blockers, err := x.c.repository.ExportTaskBlockers(ctx, x.uid)
	if err != nil {
		return err
	}
	docs, err := x.c.repository.ExportPanoDocTasks(ctx, x.uid)
	if err != nil {
		return err
	}
	return x.part(mapper.FromLinkModelsToAccountExport(blockers, docs))
}

// merged are the workspaces merged into the account's.
func (x *accountExport) merged(ctx context.Context) error {
	merged, err := x.c.repository.ListMergedWorkspaces(ctx, x.uid)
	if err != nil {
		return err
	}
	return x.part(entity.AccountExport{MergedWorkspaces: mapper.FromMergedWorkspaceModelsToAccountExport(merged)})
}

// exportEvents adds the account's events, their triggers and its workflows.
func (c *controller) exportEvents(ctx context.Context, uid int64, out *entity.AccountExport) error {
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
		if entity.ExportsOff.File(t.TargetKind) {
			// A target's kind is that of its file.
			continue
		}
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
	e.TaskBlockers = slices.DeleteFunc(e.TaskBlockers, func(l entity.AccountExportTaskBlocker) bool { return later(l.TaskID) || later(l.BlockerID) })
	e.PanoDocTasks = slices.DeleteFunc(e.PanoDocTasks, func(l entity.AccountExportPanoDocTask) bool { return later(l.DocID) || later(l.TaskID) })
}

// exportBusy is how long an account is not moved for an export whose server
// died at it.
const exportBusy = time.Hour

// uncounted ends a download countExport kept, of a file whose cap is limit: one
// that failed counts only if the person left it, and none does without a cap.
func (c *controller) uncounted(ctx context.Context, counted int64, limit int, failed error) error {
	left := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx)
	end := c.repository.EndAccountExport
	if limit <= 0 || (failed != nil && !left) {
		end = c.repository.ForgetAccountExport
	}
	if err := end(ctx, counted); err != nil {
		// The file is as it is: the account is only held for longer.
		zlog.Warn().Err(err).Msg("Could not record that an export ended")
	}
	return failed
}

// countExport keeps this download of a file, for a move of the account to wait
// for, and refuses it when it is past limit, the most in
// exportWindow; 0 is no cap. Kept first and counted after, so two downloads at
// once cannot both slip under it; a refused one is forgotten again. It answers
// its id.
func (c *controller) countExport(ctx context.Context, of base.FileOf, limit int, now time.Time) (int64, error) {
	id, until := c.idgen.NextID(), now.Add(exportBusy)
	if err := c.repository.RecordAccountExport(ctx, model.AccountExport{ID: id, UserID: of.UserID, Kind: of.Kind, ThingID: of.ThingID, CreatedAt: now, BusyUntil: &until}); err != nil {
		return 0, err
	}
	if limit <= 0 {
		return id, nil
	}
	times, err := c.repository.ListAccountExportsSince(ctx, of, now.Add(-exportWindow))
	if err == nil && len(times) <= limit {
		return id, nil
	}
	// Even when the person has left: no move of the account would begin while it
	// is there.
	if err := errors.Join(err, c.repository.ForgetAccountExport(context.WithoutCancel(ctx), id)); err != nil {
		return 0, err
	}
	// This one is the newest. Of the others, a slot frees when all but
	// limit-1 of them have aged out.
	others := times[:len(times)-1]
	return 0, &entity.AccountExportThrottled{Kind: of.Kind, Limit: limit, RetryAt: others[len(others)-limit].Add(exportWindow)}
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
		byTask[m.TaskID] = append(byTask[m.TaskID], entity.AccountExportMessage{Sender: m.Sender, PersonName: name(m.ByUserID), Text: m.Text, CreatedAt: m.CreatedAt, Files: mapper.FromAttachmentsToAccountExport(m.Attachments, c.attachmentURL)})
	}
	for _, t := range tasks {
		msgs := byTask[t.ID]
		if msgs == nil {
			msgs = []entity.AccountExportMessage{}
		}
		out.Tasks = append(out.Tasks, entity.AccountExportTask{
			ID: t.ID, WorkspaceID: t.WorkspaceID, ParentID: t.ParentID, Title: t.Title, Body: t.Body,
			Status: t.Status, CreatedBy: t.CreatedBy, CreatedByName: name(t.CreatedByUserID), Assignee: t.Assignee, CronSchedule: t.CronSchedule,
			CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Messages: msgs, Files: mapper.FromAttachmentsToAccountExport(t.Attachments, c.attachmentURL),
			CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, FromEventID: t.TriggerID,
		})
	}
	return nil
}

// attachmentURL is where anybody can read the attachment id, saved being the link saved with it; "" when nobody can.
func (c *controller) attachmentURL(id, saved string) string {
	// One from before the links was kept flat, and never got one.
	key := storage.LinkedKey(saved, id)
	if key == "" {
		return ""
	}
	return storage.ShareURL(c.storage, key, saved)
}
