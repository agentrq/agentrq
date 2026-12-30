// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// planLinks makes the links of the tasks and docs that come in, p's tasks
// settled. None changes what a task or a doc the account had waits on or is
// linked to by itself: a person may have taken that away.
func (a *accountImport) planLinks(p *taskPlan) {
	a.planBlockers(p)
	workspaces := make(map[int64]int64, len(a.rows.Tasks))
	for _, t := range a.rows.Tasks {
		workspaces[t.ID] = t.WorkspaceID
	}
	docs := make(map[int64]bool, len(a.rows.PanoDocs))
	for _, d := range a.rows.PanoDocs {
		docs[d.ID] = true
	}
	seen := map[[2]int64]bool{}
	for _, l := range a.file.PanoDocTasks {
		workspace, coming := workspaces[l.TaskID]
		if !coming && a.state.Tasks[l.TaskID].Mine {
			workspace = a.state.Tasks[l.TaskID].WorkspaceID
		}
		pair := [2]int64{l.DocID, l.TaskID}
		if workspace == 0 || seen[pair] || !docs[l.DocID] && !(coming && a.state.PanoDocs[l.DocID].Mine) {
			continue
		}
		seen[pair] = true
		a.rows.PanoDocTasks = append(a.rows.PanoDocTasks, entity.AccountImportPanoDocTask{AccountExportPanoDocTask: l, ID: a.c.idgen.NextID(), WorkspaceID: workspace})
	}
}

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
		here := p.fates[l.BlockerID] == taskNew || p.fates[l.BlockerID] == taskHere
		if !here || schedule.Repeats(p.byID[l.BlockerID].CronSchedule) || len(waits[l.TaskID]) == agenttask.MaxBlockers {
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
