// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// planLinks makes the links of the tasks and docs that come in, p's tasks
// settled. None changes what a task or a doc the account had waits on or is
// linked to by itself: a person may have taken that away.
func (a *accountImport) planLinks(p *taskPlan) {
	a.planBlockers(p)
	coming := make(map[int64]base.PanoTaskStatus, len(a.rows.Tasks))
	for _, t := range a.rows.Tasks {
		coming[t.ID] = base.PanoTaskStatus{TaskID: t.ID, WorkspaceID: t.WorkspaceID, Status: t.Status}
	}
	docs := make(map[int64]bool, len(a.rows.PanoDocs))
	links := a.file.PanoDocTasks
	for _, d := range a.rows.PanoDocs {
		docs[d.ID] = true
		if !a.file.HasLinks {
			// An older file's docs still name the tasks of their items.
			for _, id := range panoAssignedTaskIDs(d.Markdown) {
				links = append(links, entity.AccountExportPanoDocTask{DocID: d.ID, TaskID: id})
			}
		}
	}
	// find is a task of the file as it is here once it is in.
	find := func(id int64) (t base.PanoTaskStatus, isNew, ok bool) {
		if t, isNew = coming[id]; isNew {
			return t, true, true
		}
		h := a.state.Tasks[id]
		return base.PanoTaskStatus{TaskID: id, WorkspaceID: h.WorkspaceID, Status: h.Status}, false, h.Mine
	}
	of := map[int64][]base.PanoTaskStatus{}
	seen := map[[2]int64]bool{}
	for _, l := range links {
		task, isNew, ok := find(l.TaskID)
		pair := [2]int64{l.DocID, l.TaskID}
		if !ok || seen[pair] || !docs[l.DocID] && !(isNew && a.state.PanoDocs[l.DocID].Mine) {
			continue
		}
		seen[pair] = true
		task.Unticked = l.Unticked
		of[l.DocID] = append(of[l.DocID], task)
		a.rows.PanoDocTasks = append(a.rows.PanoDocTasks, entity.AccountImportPanoDocTask{AccountExportPanoDocTask: l, ID: a.c.idgen.NextID(), WorkspaceID: task.WorkspaceID})
	}
	for i := range a.rows.PanoDocs {
		d := &a.rows.PanoDocs[i]
		moved := panoTaskTarget.ReplaceAllStringFunc(d.Markdown, func(link string) string {
			id := monoflake.IDFromBase62(link[strings.LastIndexByte(link, '/')+1:]).Int64()
			if t, _, ok := find(id); ok {
				return "](" + panoTaskPath(t.WorkspaceID, id)
			}
			return link
		})
		if len(moved) <= PanoMaxMarkdownBytes {
			d.Markdown, d.Excerpt = moved, panoExcerpt(moved)
		}
		d.ChecklistDone, _ = panoChecklist(panoOverlay(d.Markdown, of[d.ID]))
	}
	if n := a.file.LinksDropped; n > 0 {
		a.skip("%d links of tasks to each other and to Pano docs are left out, as an import takes up to %d", n, entity.AccountImportMaxLinks)
	}
}

// panoTaskTarget is a link to a task in a doc's markdown, up to its id's end: an
// item is its task's only by the whole path, with the workspace's id here.
var panoTaskTarget = regexp.MustCompile(`\]\(/workspaces/[0-9A-Za-z]+/tasks/[0-9A-Za-z]+`)

// planBlockers has each task that comes in wait on what it waited on, as far
// as that is here, held to the rules of agenttask.CheckBlockers. As only tasks
// that come in wait, a loop can be among them alone.
func (a *accountImport) planBlockers(p *taskPlan) {
	waits := map[int64][]int64{}
	var order []int64
	short := map[int64]bool{}
	seen := map[[2]int64]bool{}
	for _, l := range a.file.TaskBlockers {
		pair := [2]int64{l.TaskID, l.BlockerID}
		if p.fates[l.TaskID] != taskNew || seen[pair] || schedule.Repeats(p.byID[l.TaskID].CronSchedule) {
			continue
		}
		seen[pair] = true
		cron, here := p.byID[l.BlockerID].CronSchedule, p.fates[l.BlockerID] == taskNew
		if p.fates[l.BlockerID] == taskHere {
			// It may have been set to repeat here since.
			cron, here = a.state.Tasks[l.BlockerID].CronSchedule, true
		}
		if !here || schedule.Repeats(cron) || len(waits[l.TaskID]) == agenttask.MaxBlockers {
			short[l.TaskID] = true
			continue
		}
		if waits[l.TaskID] == nil {
			order = append(order, l.TaskID)
		}
		waits[l.TaskID] = append(waits[l.TaskID], l.BlockerID)
	}
	looped := inLoops(waits)
	var names []string
	for _, id := range order {
		for _, blocker := range waits[id] {
			if looped[id] && looped[blocker] {
				short[id] = true
				continue
			}
			a.rows.TaskBlockers = append(a.rows.TaskBlockers, entity.AccountExportTaskBlocker{TaskID: id, BlockerID: blocker})
		}
	}
	for _, t := range a.rows.Tasks {
		if short[t.ID] && !isOver(t.Status) {
			names = append(names, fmt.Sprintf("%q", t.Title))
		}
	}
	if len(names) > 0 {
		a.skip("not all that these tasks waited for is here, so they no longer wait for it: %s", listed(names))
	}
}

// inLoops are the tasks of waits that wait on each other in a loop, and those
// that wait on such a one: what is left once every task that waits on nothing
// is taken away, again and again.
func inLoops(waits map[int64][]int64) map[int64]bool {
	left := make(map[int64]int, len(waits))
	blocks := map[int64][]int64{}
	var free []int64
	for id, on := range waits {
		left[id] = len(on)
		for _, blocker := range on {
			if blocks[blocker] = append(blocks[blocker], id); waits[blocker] == nil && len(blocks[blocker]) == 1 {
				free = append(free, blocker)
			}
		}
	}
	for ; len(free) > 0; free = free[1:] {
		for _, id := range blocks[free[0]] {
			if left[id]--; left[id] == 0 {
				delete(left, id)
				free = append(free, id)
			}
		}
	}
	looped := make(map[int64]bool, len(left))
	for id := range left {
		looped[id] = true
	}
	return looped
}
