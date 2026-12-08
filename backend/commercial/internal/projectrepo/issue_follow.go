// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// An issue follows its tasks (docs/agents/projects.md): its status, current
// task, worker and agent are worked out from the tasks whose issue_id names
// it, in the transaction that changed one of them. The lock order is one
// everywhere: task rows, then the project row, then issue rows.

// TouchedIssues collects the issues a repository call changed on the way:
// a clean-up unlinking tasks, a task moved off its issue. A transaction
// publishes no event, so the controller that put it on the context sends
// each issue's change once the call has succeeded.
type TouchedIssues struct {
	mu  sync.Mutex
	ids map[int64]struct{}
}

type touchedIssuesKey struct{}

// WithTouchedIssues is ctx collecting the issues the repository calls made
// with it change.
func WithTouchedIssues(ctx context.Context) (context.Context, *TouchedIssues) {
	t := &TouchedIssues{ids: map[int64]struct{}{}}
	return context.WithValue(ctx, touchedIssuesKey{}, t), t
}

// IDs are the issues touched, in order; none for a nil collector.
func (t *TouchedIssues) IDs() []int64 {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]int64, 0, len(t.ids))
	for id := range t.ids {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// TouchIssue puts the issue in the context's collector, if it has one.
func TouchIssue(ctx context.Context, id int64) {
	if ctx == nil {
		return
	}
	t, ok := ctx.Value(touchedIssuesKey{}).(*TouchedIssues)
	if !ok {
		return
	}
	t.mu.Lock()
	t.ids[id] = struct{}{}
	t.mu.Unlock()
}

// issueActor is who an issue's change is put down to: a member, and the
// workspace and agent when an agent made it.
type issueActor struct {
	UserID      int64
	WorkspaceID int64
	AgentID     int64
	At          time.Time
}

// issueTask is a task working on an issue, as the issue follows it.
type issueTask struct {
	ID        int64
	UserID    int64
	Status    string
	UpdatedAt time.Time
}

// lockIssue holds the issue's row until the transaction ends.
func lockIssue(tx *gorm.DB, issueID int64) (projectmodel.Issue, error) {
	return base.First[projectmodel.Issue](tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", issueID))
}

// lockTasks holds the rows of the tasks q selects, in id order, and returns
// their ids and issues.
func lockTasks(q *gorm.DB) ([]model.Task, error) {
	var rows []model.Task
	err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id, issue_id").Order("id").Find(&rows).Error
	return rows, err
}

// issueTasks are the tasks working on the issue.
func issueTasks(tx *gorm.DB, issueID int64) ([]issueTask, error) {
	rows := []issueTask{}
	err := tx.Model(&model.Task{}).Select("id, user_id, status, updated_at").Where("issue_id <> 0 AND issue_id = ?", issueID).Scan(&rows).Error
	return rows, err
}

// currentIssueTask is the task an issue follows: the open one, else the
// most recent; of two, the one changed last.
func currentIssueTask(ts []issueTask) (issueTask, bool) {
	var cur issueTask
	found := false
	for _, t := range ts {
		if !found || laterIssueTask(t, cur) {
			cur, found = t, true
		}
	}
	return cur, found
}

func laterIssueTask(a, b issueTask) bool {
	if ao, bo := projectmodel.OpenTaskStatus(a.Status), projectmodel.OpenTaskStatus(b.Status); ao != bo {
		return ao
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return a.ID > b.ID
}

// setIssueStatus puts the columns of a move to status to in set, with when
// it started and completed; false when it is the status the issue has.
func setIssueStatus(set map[string]any, iss projectmodel.Issue, to projectmodel.IssueStatus, at time.Time) bool {
	if to == iss.Status || to == projectmodel.IssueStatusUnknown {
		return false
	}
	set["status"] = to
	if to == projectmodel.IssueStatusOngoing && iss.StartedAt == nil {
		set["started_at"] = at
	}
	switch {
	case to == projectmodel.IssueStatusCompleted:
		set["completed_at"] = at
	case iss.CompletedAt != nil:
		set["completed_at"] = (*time.Time)(nil)
	}
	return true
}

// writeIssueActivity adds a row to the issue's history.
func writeIssueActivity(tx *gorm.DB, iss projectmodel.Issue, who issueActor, action projectmodel.IssueAction, from, to int64) error {
	return tx.Create(&projectmodel.IssueActivity{
		TeamID: iss.TeamID, IssueID: iss.ID, ActorUserID: who.UserID, ByWorkspaceID: who.WorkspaceID, AgentID: who.AgentID,
		Action: action, FromValue: from, ToValue: to, CreatedAt: who.At,
	}).Error
}

// updateIssue writes set on the issue, its version one up, and puts it in
// the context's collector.
func updateIssue(tx *gorm.DB, issueID int64, set map[string]any, at time.Time) error {
	set["version"], set["updated_at"] = gorm.Expr("version + 1"), at
	if err := tx.Model(&projectmodel.Issue{}).Where("id = ?", issueID).Updates(set).Error; err != nil {
		return err
	}
	TouchIssue(tx.Statement.Context, issueID)
	return nil
}

// followTasks works the locked issue out from its tasks: status, current
// task and worker from the current task, the agent when it is the one that
// changed (changed is that task's id). With no task left, it keeps its
// status, worker and agent, and only loses its current task. A status that
// moves is written to its history.
func followTasks(tx *gorm.DB, iss projectmodel.Issue, who issueActor, changed int64) error {
	ts, err := issueTasks(tx, iss.ID)
	if err != nil {
		return err
	}
	set := map[string]any{}
	cur, ok := currentIssueTask(ts)
	moved := false
	if !ok {
		if iss.TaskID != 0 {
			set["task_id"] = int64(0)
		}
	} else {
		if cur.ID != iss.TaskID {
			set["task_id"] = cur.ID
		}
		if cur.UserID != iss.WorkerUserID {
			set["worker_user_id"] = cur.UserID
		}
		if who.AgentID != 0 && changed == cur.ID && who.AgentID != iss.AgentID {
			set["agent_id"] = who.AgentID
		}
		moved = setIssueStatus(set, iss, projectmodel.IssueStatusOfTask(cur.Status), who.At)
	}
	if len(set) == 0 {
		return nil
	}
	if err := updateIssue(tx, iss.ID, set, who.At); err != nil {
		return err
	}
	if !moved {
		return nil
	}
	return writeIssueActivity(tx, iss, who, projectmodel.IssueActionStatusChanged, int64(iss.Status), int64(set["status"].(projectmodel.IssueStatus)))
}

// followTaskChange works the task's issue out again after the task changed,
// put down to its owner and, when an agent made the change, the agent. A
// task working on no issue costs nothing: no statement is sent.
func followTaskChange(tx *gorm.DB, t model.Task) error {
	if t.IssueID == 0 {
		return nil
	}
	ctx := tx.Statement.Context
	iss, err := lockIssue(tx, t.IssueID)
	if errors.Is(err, base.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	who := issueActor{UserID: t.UserID, WorkspaceID: attribution.Workspace(ctx), AgentID: attribution.AgentOf(ctx).ID, At: time.Now().UTC()}
	return followTasks(tx, iss, who, t.ID)
}

// unlinkTasks takes the tasks q selects off their issues: their rows first,
// then each issue's, which records the unlink and works the issue out
// again. It returns the issues, in order.
func unlinkTasks(tx *gorm.DB, q *gorm.DB, who issueActor) ([]int64, error) {
	rows, err := lockTasks(q.Where("issue_id <> 0"))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	byIssue := map[int64][]int64{}
	taskIDs := make([]int64, len(rows))
	for i, t := range rows {
		taskIDs[i] = t.ID
		byIssue[t.IssueID] = append(byIssue[t.IssueID], t.ID)
	}
	if err := tx.Model(&model.Task{}).Where("id IN ?", taskIDs).UpdateColumn("issue_id", 0).Error; err != nil {
		return nil, err
	}
	issues := make([]int64, 0, len(byIssue))
	for id := range byIssue {
		issues = append(issues, id)
	}
	slices.Sort(issues)
	for _, id := range issues {
		iss, err := lockIssue(tx, id)
		if errors.Is(err, base.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, taskID := range byIssue[id] {
			if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionTaskUnlinked, taskID, 0); err != nil {
				return nil, err
			}
		}
		if err := followTasks(tx, iss, who, 0); err != nil {
			return nil, err
		}
		TouchIssue(tx.Statement.Context, id)
	}
	return issues, nil
}

// teamIssues selects the ids of a team's issues, for a subquery.
func teamIssues(tx *gorm.DB, teamID int64) *gorm.DB {
	return tx.Model(&projectmodel.Issue{}).Select("id").Where("team_id = ?", teamID)
}

// workspaceAndForks selects a workspace's id and its forks', for a subquery.
func workspaceAndForks(tx *gorm.DB, workspaceID int64) *gorm.DB {
	return tx.Model(&model.Workspace{}).Select("id").Where("id = ? OR fork_of_id = ?", workspaceID, workspaceID)
}

// unlinkWorkspaceTasks takes the tasks of a workspace and its forks off
// the issues of a team, or of every team when teamID is 0.
func unlinkWorkspaceTasks(tx *gorm.DB, workspaceID, teamID int64, who issueActor) error {
	q := tx.Model(&model.Task{}).Where("workspace_id IN (?)", workspaceAndForks(tx, workspaceID))
	if teamID != 0 {
		q = q.Where("issue_id IN (?)", teamIssues(tx, teamID))
	}
	_, err := unlinkTasks(tx, q, who)
	return err
}

// taskStaysOnIssue reports whether a workspace is still working on the
// issue's project: it, or its parent for a fork, is on the project.
func taskStaysOnIssue(tx *gorm.DB, issueID, workspaceID int64) (bool, error) {
	ws, err := base.First[model.Workspace](tx.Select("id, fork_of_id").Where("id = ?", workspaceID))
	if err != nil {
		return false, err
	}
	if ws.ForkOfID != 0 {
		workspaceID = ws.ForkOfID
	}
	var n int64
	err = tx.Model(&projectmodel.ProjectWorkspace{}).
		Where("workspace_id = ? AND project_id IN (?)", workspaceID, tx.Model(&projectmodel.Issue{}).Select("project_id").Where("id = ?", issueID)).
		Count(&n).Error
	return n > 0, err
}

// leaveIssueOnMove takes a moved task, its row held, off its issue when its
// new workspace is not on the issue's project.
func leaveIssueOnMove(tx *gorm.DB, t *model.Task) error {
	if t.IssueID == 0 {
		return nil
	}
	stays, err := taskStaysOnIssue(tx, t.IssueID, t.WorkspaceID)
	if err != nil || stays {
		return err
	}
	if _, err := unlinkTasks(tx, tx.Model(&model.Task{}).Where("id = ?", t.ID), issueActor{UserID: t.UserID, At: t.UpdatedAt}); err != nil {
		return err
	}
	t.IssueID = 0
	return nil
}
