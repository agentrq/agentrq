// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// MergesApart is an add-on's say in which workspaces are not merged.
type MergesApart = model.MergesApart

const (
	// ErrMergesChanged is a move whose merges are not those the person saw.
	ErrMergesChanged err = "the workspaces to merge have changed"
	// ErrMergeNotKnown is a merge that an add-on with rows on workspaces knows
	// nothing of.
	ErrMergeNotKnown err = "an add-on with rows on workspaces cannot merge them"
)

// AccountMerges are the workspaces that moving the account from to the account
// to would merge now, each before its forks.
func (r *repository) AccountMerges(ctx context.Context, from, to int64, apart model.MergesApart) ([]model.WorkspaceMerge, error) {
	var out []model.WorkspaceMerge
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range []int64{from, to} {
			if _, err := r.accounts().Get(tx, id); err != nil {
				return err
			}
		}
		var workspaces []model.Workspace
		if err := tx.Where("user_id IN ?", []int64{from, to}).Order("id").Find(&workspaces).Error; err != nil {
			return err
		}
		var err error
		out, err = mergesOf(tx, workspaces, from, to, apart)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// mergesOf pairs the workspaces of from with those of to, without what apart
// leaves as two.
func mergesOf(tx *gorm.DB, workspaces []model.Workspace, from, to int64, apart model.MergesApart) ([]model.WorkspaceMerge, error) {
	all := sameNamed(workspaces, from, to)
	if len(all) == 0 {
		return []model.WorkspaceMerge{}, nil
	}
	if apart != nil {
		// A copy, as it is the add-on's to keep.
		ids, err := apart(tx, slices.Clone(all))
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(m model.WorkspaceMerge) bool {
			return slices.Contains(ids, m.WorkspaceID) || m.ForkOfID != 0 && slices.Contains(ids, m.ForkOfID)
		})
	}
	if len(all) > 0 && hooks.keepsApart {
		return nil, ErrMergeNotKnown
	}
	return all, nil
}

// agreedMerges refuses a move that would merge other workspaces than the person
// agreed to, or under other terms.
func agreedMerges(tx *gorm.DB, workspaces []model.Workspace, m model.AccountMoveRequest) error {
	now, err := mergesOf(tx, workspaces, m.UserID, m.ToUserID, m.Apart)
	if err != nil {
		return err
	}
	byID := func(a, b model.WorkspaceMerge) int { return cmp.Compare(a.WorkspaceID, b.WorkspaceID) }
	agreed := slices.SortedFunc(slices.Values(m.Merges), byID)
	if !slices.Equal(slices.SortedFunc(slices.Values(now), byID), agreed) {
		return ErrMergesChanged
	}
	return nil
}

// sameNamed is every two workspaces of one name, one of each account, and of
// each two their forks of one name. Of several in one account the first is
// taken: one that is not archived, then the oldest. Two supervisors have one
// name too, by which they are ones.
func sameNamed(workspaces []model.Workspace, from, to int64) []model.WorkspaceMerge {
	pair := func(parent, otherParent int64) (out []model.WorkspaceMerge) {
		of := func(userID, forkOfID int64) []model.Workspace {
			some := slices.DeleteFunc(slices.Clone(workspaces), func(w model.Workspace) bool { return w.UserID != userID || w.ForkOfID != forkOfID })
			slices.SortFunc(some, func(a, b model.Workspace) int {
				return cmp.Or(cmp.Compare(archived(a), archived(b)), cmp.Compare(a.ID, b.ID))
			})
			return some
		}
		others := map[string]model.Workspace{}
		for _, w := range of(to, otherParent) {
			if _, ok := others[w.Name]; !ok {
				others[w.Name] = w
			}
		}
		for _, w := range of(from, parent) {
			other, ok := others[w.Name]
			if !ok {
				continue
			}
			delete(others, w.Name)
			out = append(out, model.WorkspaceMerge{
				WorkspaceID: w.ID, OtherID: other.ID, Name: w.Name, ForkOfID: parent, AllowsAll: allowsMore(w, other),
			})
		}
		return out
	}
	var out []model.WorkspaceMerge
	for _, m := range pair(0, 0) {
		out = append(append(out, m), pair(m.WorkspaceID, m.OtherID)...)
	}
	return out
}

// allowsMore is whether w's agent runs something without asking that other's
// asks for.
func allowsMore(w, other model.Workspace) bool {
	if w.AllowAllCommands || other.AllowAllCommands {
		return !other.AllowAllCommands
	}
	var mine, theirs []string
	// One that can't be read allows nothing.
	_ = json.Unmarshal(w.AutoAllowedTools, &mine)
	_ = json.Unmarshal(other.AutoAllowedTools, &theirs)
	return slices.ContainsFunc(mine, func(tool string) bool { return !slices.Contains(theirs, tool) })
}

func archived(w model.Workspace) int {
	if w.ArchivedAt != nil {
		return 1
	}
	return 0
}

// mergeWorkspaces makes one of each two workspaces of m.Merges, inside the
// account's move, once all of both is the other account's. What only repeats a
// workspace beside a task is left to followMerges.
func mergeWorkspaces(tx *gorm.DB, out *model.MovedAccount, workspaces []model.Workspace, m model.AccountMoveRequest, now time.Time) error {
	by := make(map[int64]model.Workspace, len(workspaces))
	for _, w := range workspaces {
		w.UserID = m.ToUserID
		by[w.ID] = w
	}
	for _, p := range m.Merges {
		if err := mergeWorkspace(tx, out, by[p.WorkspaceID], by[p.OtherID], m, now); err != nil {
			return err
		}
		out.Merged = append(out.Merged, p)
	}
	return nil
}

// mergedLater are the tables whose rows follow a merge: they only repeat the
// workspace beside a task, and are by far the most.
var mergedLater = []any{
	&model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.Telemetry{},
	&model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
	&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
}

// mergeWorkspace gives all that is in other to w, whose settings stay, and
// deletes other. Its forks are w's then, with w's settings.
func mergeWorkspace(tx *gorm.DB, out *model.MovedAccount, w, other model.Workspace, m model.AccountMoveRequest, now time.Time) error {
	record := model.MergedWorkspace{
		OtherID: other.ID, WorkspaceID: w.ID, UserID: w.UserID, FromUserID: m.UserID, Following: true, MergedAt: now,
		Name: w.Name, Description: w.Description, OtherDescription: other.Description,
	}
	taken := model.MergedContents{Tasks: []string{}, EndedSchedules: []string{}, Skills: []model.MergedName{}, Memories: []model.MergedName{}}
	// What waits in an archived one doesn't start because the other is in use.
	inUse := w.ArchivedAt == nil || other.ArchivedAt == nil
	if inUse && w.ArchivedAt != nil {
		if err := pauseWaiting(tx, w.ID, now); err != nil {
			return err
		}
	}
	// While what its agent was at is still ongoing: that is not ended.
	ended, err := endSchedulesAlike(tx, w.ID, other.ID, now)
	if err != nil {
		return err
	}
	for _, id := range ended {
		taken.EndedSchedules = append(taken.EndedSchedules, monoflake.ID(id).String())
	}
	// Its agent is stopped, and w's works in another folder.
	if err := restartTasks(tx, []int64{other.ID}); err != nil {
		return err
	}
	if inUse && other.ArchivedAt != nil {
		if err := pauseWaiting(tx, other.ID, now); err != nil {
			return err
		}
	}
	var tasks []int64
	if err := tx.Model(&model.Task{}).Where("workspace_id = ?", other.ID).Order("id").Pluck("id", &tasks).Error; err != nil {
		return err
	}
	for _, id := range tasks {
		taken.Tasks = append(taken.Tasks, monoflake.ID(id).String())
	}
	if err := tx.Where("id IN (?)", tx.Model(&model.Task{}).Select("id").Where("workspace_id = ?", other.ID)).Delete(&model.TaskAgentSession{}).Error; err != nil {
		return err
	}
	if err := keepOneConnection(tx, out, w.ID, other.ID); err != nil {
		return err
	}
	for _, same := range onceInWorkspace {
		if err := tx.Exec(same, other.ID, w.ID).Error; err != nil {
			return err
		}
	}
	renamed := renames{memories: map[string]string{}, skills: map[string]string{}}
	for _, k := range takenKeys {
		to := map[string]string{}
		switch k.model.(type) {
		case *model.Preset:
		case *model.Skill:
			to = renamed.skills
		default:
			continue
		}
		if err := k.freeInWorkspace(tx, w.ID, other.ID, to); err != nil {
			return inTable(tx, k.model, err)
		}
	}
	for _, from := range slices.Sorted(maps.Keys(renamed.skills)) {
		taken.Skills = append(taken.Skills, model.MergedName{From: from, To: renamed.skills[from]})
	}
	if taken.Memories, err = mergeMemories(tx, w, other, renamed, m.NextID, now); err != nil {
		return err
	}
	var ids []int64
	if err := tx.Model(&model.Workspace{}).Where("fork_of_id = ?", other.ID).Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	out.Forks = append(out.Forks, ids...)
	// Its forks go by its memories and skills too, and are merged after it.
	if err := renamed.inTasks(tx, append(ids, other.ID)); err != nil {
		return err
	}
	for _, t := range workspaceIDTables {
		if holds(mergedLater, t) {
			continue
		}
		if err := tx.Model(freshModel(t)).Where("workspace_id = ?", other.ID).UpdateColumn("workspace_id", w.ID).Error; err != nil {
			return inTable(tx, t, err)
		}
	}
	if err := moveWorkspaceID(tx, w.UserID, other.ID, w.ID); err != nil {
		return err
	}
	// A fork goes by its parent's settings, but what it has of the other's folder
	// is on that one's machine.
	if err := tx.Model(&model.Workspace{}).Where("fork_of_id = ? AND made_from_directory = ''", other.ID).UpdateColumn("made_from_directory", other.WorkingDirectory).Error; err != nil {
		return err
	}
	forks := w.ForkSettings()
	forks["fork_of_id"] = w.ID
	if err := tx.Model(&model.Workspace{}).Where("fork_of_id = ?", other.ID).UpdateColumns(forks).Error; err != nil {
		return err
	}
	if w.ArchivedAt != nil && other.ArchivedAt == nil {
		if err := tx.Model(&model.Workspace{}).Where("id = ?", w.ID).UpdateColumns(map[string]any{"archived_at": nil, "unarchived_at": now}).Error; err != nil {
			return err
		}
	}
	b, _ := json.Marshal(taken) // names and ids: it cannot fail
	record.Taken = string(b)
	if err := tx.Create(&record).Error; err != nil {
		return err
	}
	if err := Hooks().WorkspaceMerged(tx, w.UserID, w.ID, other.ID); err != nil {
		return err
	}
	// Nothing is left in it, so there is no file to remove.
	_, err = deleteWorkspaceRows(tx, other.ID, other.UserID)
	return err
}

// onceInWorkspace deletes what the first workspace has of what there is once
// in each, and the second has already.
var onceInWorkspace = []string{
	"DELETE FROM workspace_skills WHERE workspace_id = ? AND skill_id IN (SELECT skill_id FROM workspace_skills WHERE workspace_id = ?)",
	"DELETE FROM push_subscriptions WHERE workspace_id = ? AND endpoint IN (SELECT endpoint FROM push_subscriptions WHERE workspace_id = ?)",
	"DELETE FROM fork_folders WHERE workspace_id = ? AND machine_id IN (SELECT machine_id FROM fork_folders WHERE workspace_id = ?)",
	"DELETE FROM skill_shares WHERE target_workspace_id = ? AND skill_id IN (SELECT skill_id FROM skill_shares WHERE target_workspace_id = ?)",
	"DELETE FROM site_share_ends WHERE workspace_id = ? AND EXISTS (SELECT 1 FROM site_share_ends AS s WHERE s.workspace_id = ? AND " +
		"s.user_id = site_share_ends.user_id AND s.origin = site_share_ends.origin AND s.browser_id = site_share_ends.browser_id)",
}

// pauseWaiting pauses a workspace's schedules and its agent's tasks not begun.
func pauseWaiting(tx *gorm.DB, workspaceID int64, now time.Time) error {
	var tasks []model.Task
	if err := tx.Where("workspace_id = ?", workspaceID).Where(tx.Where("status = ?", "cron").Or("status = ? AND assignee = ?", "notstarted", "agent")).
		Order("id").Find(&tasks).Error; err != nil {
		return err
	}
	for _, t := range tasks {
		if err := pauseTask(tx, &t, now); err != nil {
			return err
		}
	}
	return nil
}

// freeInWorkspace renames the rows of other whose name one of w's has, and says
// in renamed what each is called now.
func (k takenKey) freeInWorkspace(tx *gorm.DB, w, other int64, renamed map[string]string) error {
	var rows []struct {
		ID, WorkspaceID int64
		Name            string
	}
	if err := tx.Model(freshModel(k.model)).Select("id", "workspace_id", "name").Where("workspace_id IN ?", []int64{w, other}).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	names, theirs := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		names[row.Name] = true
		theirs[row.Name] = theirs[row.Name] || row.WorkspaceID == w
	}
	for _, row := range rows {
		if row.WorkspaceID == w || !theirs[row.Name] {
			continue
		}
		to := row.Name
		for n := 2; names[to]; n++ {
			to = k.numbered(row.Name, n)
		}
		names[to], renamed[row.Name] = true, to
		if err := tx.Model(freshModel(k.model)).Where("id = ?", row.ID).UpdateColumn("name", to).Error; err != nil {
			return err
		}
		tellRenamed(tx, k.model, row.ID, row.Name, to)
	}
	return nil
}

// keepOneConnection ends the Slack link and the Git Sync of other where w has
// one. A conversation in the channel that is left ends with it.
func keepOneConnection(tx *gorm.DB, out *model.MovedAccount, w, other int64) error {
	var links []model.SlackWorkspaceLink
	if err := tx.Where("workspace_id IN ?", []int64{w, other}).Find(&links).Error; err != nil {
		return err
	}
	if len(links) == 2 {
		ended := links[slices.IndexFunc(links, func(l model.SlackWorkspaceLink) bool { return l.WorkspaceID == other })]
		for _, m := range []any{&model.SlackWorkspaceLink{}, &model.SlackTaskThread{}} {
			if err := tx.Where("workspace_id = ?", other).Delete(m).Error; err != nil {
				return err
			}
		}
		out.SlackLinks = append(out.SlackLinks, ended)
	}
	return tx.Exec("DELETE FROM workspace_git_syncs WHERE workspace_id = ? AND EXISTS (SELECT 1 FROM workspace_git_syncs AS s WHERE s.workspace_id = ?)", other, w).Error
}

// scheduleKey is all that a schedule's runs are made of, but for files, which
// no two have alike.
type scheduleKey struct {
	title, body, cron, assignee               string
	allowAll, clear                           bool
	trigger, event, workflow                  int64
	agent, agentModel, agentEffort, agentMode int64
	completion                                int16
}

// endSchedulesAlike ends each schedule of other that w has exactly alike, and a
// run of it that waits beside one of w's: nothing runs twice. They stay as
// closed tasks, so what ran by them still says so.
func endSchedulesAlike(tx *gorm.DB, w, other int64, now time.Time) ([]int64, error) {
	var schedules []model.Task
	if err := tx.Where("workspace_id IN ? AND status = ?", []int64{w, other}, "cron").Order("id").Find(&schedules).Error; err != nil {
		return nil, err
	}
	key := func(t model.Task) (scheduleKey, bool) {
		files := string(t.Attachments)
		return scheduleKey{t.Title, t.Body, t.CronSchedule, t.Assignee, t.AllowAllCommands, t.ClearContext, t.TriggerID, t.EventID, t.WorkflowID,
			t.AgentID, t.AgentModelID, t.AgentEffortID, t.AgentModeID, t.CompletionTriggerType}, files == "" || files == "null" || files == "[]"
	}
	kept := map[scheduleKey]int64{}
	for _, t := range schedules {
		if k, ok := key(t); ok && t.WorkspaceID == w {
			kept[k] = t.ID
		}
	}
	var ended []int64
	for _, t := range schedules {
		k, ok := key(t)
		if !ok || t.WorkspaceID != other || kept[k] == 0 {
			continue
		}
		if err := closeTask(tx, t, "completed", now); err != nil {
			return nil, err
		}
		ended = append(ended, t.ID)
		var waiting int64
		if err := tx.Model(&model.Task{}).Where("parent_id = ? AND status IN ?", kept[k], []string{"notstarted", "ongoing"}).Count(&waiting).Error; err != nil {
			return nil, err
		}
		if waiting == 0 {
			continue
		}
		var runs []model.Task
		if err := tx.Where("parent_id = ? AND status = ?", t.ID, "notstarted").Order("id").Find(&runs).Error; err != nil {
			return nil, err
		}
		for _, run := range runs {
			if err := closeTask(tx, run, "rejected", now); err != nil {
				return nil, err
			}
		}
	}
	return ended, nil
}

// closeTask ends a task that is not to run, with no schedule.
func closeTask(tx *gorm.DB, t model.Task, status string, now time.Time) error {
	from, err := currentTaskState(tx, t.ID, t.Status)
	if err != nil {
		return err
	}
	t.Status, t.UpdatedAt = status, now
	if err := tx.Model(&model.Task{}).Where("id = ?", t.ID).UpdateColumns(map[string]any{"status": status, "cron_schedule": "", "cron_due_at": 0, "updated_at": now}).Error; err != nil {
		return err
	}
	return recordTaskStateTransition(tx, t, from, model.TaskStateFromStatus(status))
}

// followMerges has the rows that still name a workspace which the move of the
// account from merged name the one that took it in, in short transactions.
// Each reads where that is as it writes: it may be given a new id meanwhile,
// and once it is deleted nothing follows.
func (r *repository) followMerges(ctx context.Context, from int64) error {
	db := r.conn(ctx)
	var others []int64
	if err := db.Model(&model.MergedWorkspace{}).Where("from_user_id = ? AND following = ?", from, true).Order("other_id").Pluck("other_id", &others).Error; err != nil || len(others) == 0 {
		return err
	}
	if err := r.followAuthors(ctx, &model.Message{}, others); err != nil {
		return err
	}
	if err := r.followAuthors(ctx, &model.TaskStateTransition{}, others); err != nil {
		return err
	}
	for _, other := range others {
		// Each event before the sums it is in, as in FollowAccountMove.
		for _, m := range []any{&model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.Telemetry{}} {
			if err := r.followMerge(ctx, m, other); err != nil {
				return err
			}
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			var merged []model.MergedWorkspace
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("other_id", "workspace_id", "following").Where("other_id = ? AND following = ?", other, true).Find(&merged).Error; err != nil || len(merged) == 0 {
				return err
			}
			if err := moveStatistics(tx, other, merged[0].WorkspaceID); err != nil {
				return err
			}
			return tx.Model(&model.MergedWorkspace{}).Where("other_id = ?", other).UpdateColumn("following", false).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

// whereMerged is the workspace that took in the one a ? names, or that one
// itself when there is none any more.
const whereMerged = "COALESCE((SELECT m.workspace_id FROM merged_workspaces AS m WHERE m.other_id = ?), ?)"

// followMerge gives the rows of m's table that name other to the workspace
// that took it in, a batch at a time.
func (r *repository) followMerge(ctx context.Context, m any, other int64) error {
	for {
		db := r.conn(ctx)
		var there int64
		if err := db.Model(&model.MergedWorkspace{}).Where("other_id = ?", other).Count(&there).Error; err != nil || there == 0 {
			return err
		}
		id := rowID(db)
		some := db.Model(freshModel(m)).Select(id).Where("workspace_id = ?", other).Limit(followBatch)
		res := db.Model(freshModel(m)).Where(id+" IN (?)", some).UpdateColumn("workspace_id", gorm.Expr(whereMerged, other, other))
		if res.Error != nil {
			return inTable(db, m, res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
	}
}

// followAuthors has what the agents of others wrote, in any workspace of the
// account's, be of the workspaces that took those in. No index has the author,
// so the rows are found in one read.
func (r *repository) followAuthors(ctx context.Context, m any, others []int64) error {
	db := r.conn(ctx)
	var rows []struct{ ID, ByWorkspaceID int64 }
	owner := db.Model(&model.MergedWorkspace{}).Select("user_id").Where("other_id IN ?", others)
	if err := db.Model(freshModel(m)).Select("id", "by_workspace_id").Where("user_id IN (?) AND by_workspace_id IN ?", owner, others).Find(&rows).Error; err != nil {
		return inTable(db, m, err)
	}
	by := map[int64][]int64{}
	for _, row := range rows {
		by[row.ByWorkspaceID] = append(by[row.ByWorkspaceID], row.ID)
	}
	for _, other := range others {
		for some := range slices.Chunk(by[other], followBatch) {
			if err := db.Model(freshModel(m)).Where("id IN ?", some).UpdateColumn("by_workspace_id", gorm.Expr(whereMerged, other, other)).Error; err != nil {
				return inTable(db, m, err)
			}
		}
	}
	return nil
}

// MergedInto is the workspace of userID's that took the workspace id in, or
// ErrNotFound.
func (r *repository) MergedInto(ctx context.Context, id, userID int64) (int64, error) {
	var into []int64
	if err := r.conn(ctx).Model(&model.MergedWorkspace{}).Where("other_id = ? AND user_id = ?", id, userID).Pluck("workspace_id", &into).Error; err != nil {
		return 0, err
	}
	if len(into) == 0 {
		return 0, ErrNotFound
	}
	return into[0], nil
}

// ListMergedWorkspaces are the workspaces merged into one of the account's.
func (r *repository) ListMergedWorkspaces(ctx context.Context, userID int64) ([]model.MergedWorkspace, error) {
	out := []model.MergedWorkspace{}
	err := r.conn(ctx).Where("user_id = ?", userID).Order("merged_at, other_id").Find(&out).Error
	return out, err
}

// MergedWorkspaceIDs are the ids of those merged into the workspace, under which
// a file of theirs is kept.
func (r *repository) MergedWorkspaceIDs(ctx context.Context, workspaceID int64) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Model(&model.MergedWorkspace{}).Where("workspace_id = ?", workspaceID).Order("other_id").Pluck("other_id", &ids).Error
	return ids, err
}
