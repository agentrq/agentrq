// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// pausedStatus is a schedule, or an agent's task not begun, that waits until
// somebody starts it again. A status of its own, since a server from before it
// starts only "cron" and "notstarted".
const pausedStatus = "paused"

// theirs is a person's work. A task that names nobody it was made for, as a
// server from before that column writes it, goes by who created it.
const theirs = "made_for_user_id = ? OR changed_for_user_id = ? OR (made_for_user_id = 0 AND created_by_user_id = ?)"

// theirWork are account's tasks person made or changed last. A run that names
// nobody, as an older server makes them, goes by its schedule.
func theirWork(tx *gorm.DB, accountID, personID int64) *gorm.DB {
	schedules := tx.Model(&model.Task{}).Select("id").Where("user_id = ? AND cron_schedule <> ''", accountID).Where(theirs, personID, personID, personID)
	return tx.Model(&model.Task{}).Where("user_id = ?", accountID).
		Where(tx.Where(theirs, personID, personID, personID).
			Or("made_for_user_id = 0 AND changed_for_user_id = 0 AND created_by_user_id = 0 AND parent_id IN (?)", schedules))
}

// PauseTasksOf notes in tx that personID no longer works on accountID, and
// pauses what they made or changed last there and waits to be run: schedules,
// and agents' tasks not begun. It answers those. In their own account it does
// nothing.
func PauseTasksOf(tx *gorm.DB, accountID, personID int64, at time.Time) ([]model.Task, error) {
	if personID == 0 || personID == accountID {
		return nil, nil
	}
	tx = tx.Session(&gorm.Session{NewDB: true}) // whatever tx was last asked, none of it applies here
	if err := holdPerson(tx, personID, true); err != nil {
		return nil, err
	}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "member_user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"left_at"})}).
		Create(&model.AccountLeaver{UserID: accountID, MemberUserID: personID, LeftAt: at}).Error; err != nil {
		return nil, err
	}
	var paused []model.Task
	// The schedules first: a run being made holds its schedule, so by the
	// second read it is there to be paused, or was never made.
	for _, waiting := range []*gorm.DB{
		tx.Where("status = ?", "cron"),
		tx.Where("status = ? AND assignee = ?", "notstarted", "agent"),
	} {
		var tasks []model.Task
		if err := theirWork(tx, accountID, personID).Where(waiting).Clauses(clause.Locking{Strength: "UPDATE"}).
			Order("id").Find(&tasks).Error; err != nil {
			return nil, err
		}
		for _, t := range tasks {
			from, err := currentTaskState(tx, t.ID, t.Status)
			if err != nil {
				return nil, err
			}
			t.Status, t.UpdatedAt = pausedStatus, at
			if err := tx.Model(&model.Task{ID: t.ID}).Select("Status", "UpdatedAt").Updates(&t).Error; err != nil {
				return nil, err
			}
			if err := recordTaskStateTransition(tx, t, from, model.TaskStateFromStatus(pausedStatus)); err != nil {
				return nil, err
			}
			paused = append(paused, t)
		}
	}
	return paused, nil
}

// people are whose work something is: who made it and who changed it last; 0
// when nobody is known. gone says one of them no longer works on the account.
type people struct {
	created, changed int64
	gone             bool
}

// peopleBehind are the people behind the request tx's context carries, writing
// in accountID: the person themselves, or those of the task the asking agent
// is on. The own client of the account's person asks for them, unless it is an
// agent at work on a task. Ask before holding a task: PauseTasksOf holds the
// person first.
func peopleBehind(tx *gorm.DB, accountID int64) (people, error) {
	ctx := tx.Statement.Context
	if person := attribution.WorkOf(ctx); person != 0 {
		return withLeft(tx, accountID, people{created: person, changed: person})
	}
	at := attribution.AtOf(ctx)
	own := attribution.ClientOf(ctx)
	if at.WorkspaceID == 0 {
		return withLeft(tx, accountID, people{created: own, changed: own})
	}
	row, err := agentsTask(tx, at)
	if err != nil {
		return people{}, err
	}
	if own != 0 && at.TaskID == 0 && (at.AgentID == 0 || row.AgentID != at.AgentID || row.Status != "ongoing") {
		return withLeft(tx, accountID, people{created: own, changed: own})
	}
	return withLeft(tx, accountID, people{created: row.MadeFor(), changed: row.ChangedForUserID})
}

// agentsTask is the task an agent at at is on, or was last: the one its session
// names, else one of its own, else one its workspace has under way or, of an
// agent not known, had last. One the session names that is not under way gives
// way to its agent's that is, or what it does for somebody else would be the
// earlier person's. The zero value when there is none.
func agentsTask(tx *gorm.DB, at attribution.At) (model.Task, error) {
	q := tx.Select("id", "status", "agent_id", "made_for_user_id", "changed_for_user_id", "created_by_user_id").Where("workspace_id = ?", at.WorkspaceID)
	if at.TaskID != 0 && at.AgentID != 0 {
		q = q.Where(tx.Where("id = ?", at.TaskID).Or("assignee = ? AND status = ? AND agent_id = ?", "agent", "ongoing", at.AgentID)).
			Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN id = ? AND status = 'ongoing' THEN 0 WHEN id <> ? THEN 1 ELSE 2 END, updated_at DESC, id DESC",
				Vars: []any{at.TaskID, at.TaskID}, WithoutParentheses: true}})
	} else if at.TaskID != 0 {
		q = q.Where("id = ?", at.TaskID)
	} else {
		had := tx.Where("status IN ?", []string{"blocked", "completed", "rejected"})
		if at.AgentID != 0 {
			had = had.Where("agent_id = ?", at.AgentID)
		}
		q = q.Where("assignee = ?", "agent").Where(tx.Where("status = ?", "ongoing").Or(had)).
			Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN agent_id = ? AND agent_id <> 0 THEN 0 ELSE 1 END, CASE WHEN status = 'ongoing' THEN 0 ELSE 1 END, updated_at DESC, id DESC", Vars: []any{at.AgentID}, WithoutParentheses: true}})
	}
	var rows []model.Task
	if err := q.Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return model.Task{}, err
	}
	return rows[0], nil
}

// withLeft holds by's people and says whether one of them no longer works on
// accountID.
func withLeft(tx *gorm.DB, accountID int64, by people) (people, error) {
	for _, id := range slices.Compact(slices.Sorted(slices.Values([]int64{by.created, by.changed}))) {
		if id == 0 || id == accountID || by.gone {
			continue
		}
		if err := holdPerson(tx, id, false); err != nil {
			return by, err
		}
		var err error
		if by.gone, err = hasLeft(tx, accountID, id); err != nil {
			return by, err
		}
	}
	return by, nil
}

// personLockClass is the first key of the Postgres advisory lock holdPerson
// takes, "who" in ASCII; the second is the person's id, hashed.
const personLockClass = 0x77686f

// holdPerson has whoever notes that a person left, alone, wait for the writes
// made for them, and those for it: a task saved in between would be neither
// seen nor paused. SQLite has one writer.
func holdPerson(tx *gorm.DB, personID int64, alone bool) error {
	if tx.Name() != "postgres" {
		return nil
	}
	if alone {
		return tx.Exec("SELECT pg_advisory_xact_lock(CAST(? AS int), hashint8(?))", personLockClass, personID).Error
	}
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(CAST(? AS int), hashint8(?))", personLockClass, personID).Error
}

// hasLeft reports whether personID no longer works on accountID, not theirs.
func hasLeft(tx *gorm.DB, accountID, personID int64) (bool, error) {
	var n int64
	if err := tx.Model(&model.AccountLeaver{}).Where("user_id = ? AND member_user_id = ?", accountID, personID).Count(&n).Error; err != nil || n > 0 {
		return n > 0, err
	}
	err := tx.Model(&model.AccountDeletion{}).Where("user_id = ?", personID).Count(&n).Error
	return n > 0, err
}

// inherit is whose something of was's is once by saved it: by's altogether when
// one of was has left, or the tasks it makes would be paused for good.
func inherit(tx *gorm.DB, accountID int64, was, by people) (people, error) {
	if by.changed == 0 || by.gone {
		return was, nil
	}
	if by.created == 0 {
		by.created = by.changed
	}
	for _, id := range []int64{was.created, was.changed} {
		if id == 0 || id == accountID {
			continue
		}
		if left, err := hasLeft(tx, accountID, id); err != nil || left {
			return by, err
		}
	}
	return was, nil
}

// waits reports whether t runs by itself later: a schedule, or an agent's task
// not begun.
func waits(t model.Task) bool {
	return t.Status == "cron" || t.Status == "notstarted" && t.Assignee == "agent"
}

// namePeople writes on the new task t, its row in, whose work it is, and pauses
// it when they have left. One an event made brings its trigger's people.
func namePeople(tx *gorm.DB, t *model.Task) (err error) {
	by := people{created: t.MadeForUserID, changed: t.ChangedForUserID}
	if by == (people{}) {
		by, err = peopleBehind(tx, t.UserID)
	} else {
		by, err = withLeft(tx, t.UserID, by)
	}
	if err != nil || by.created == 0 && by.changed == 0 {
		return err
	}
	t.MadeForUserID, t.ChangedForUserID = by.created, by.changed
	if by.gone && waits(*t) {
		t.Status = pausedStatus
	}
	return tx.Model(&model.Task{ID: t.ID}).Select("MadeForUserID", "ChangedForUserID", "Status").UpdateColumns(t).Error
}

// theirsStill are the people of a write to t: whoever changes it, but for an
// agent moving it along, which leaves it whose it was.
func theirsStill(tx *gorm.DB, t model.Task, columns []string) (by people, moved bool, err error) {
	var now []model.Task
	if err := tx.Select("id", "user_id", "workspace_id", "made_for_user_id", "changed_for_user_id", "created_by_user_id").
		Where("id = ?", t.ID).Limit(1).Find(&now).Error; err != nil || len(now) == 0 {
		return people{}, false, err
	}
	ctx := tx.Statement.Context
	// The supervisor's agent, or a client of the account's, is not at work on a
	// task of another workspace: it changes that for somebody.
	at := attribution.AtOf(ctx).WorkspaceID
	if at != now[0].WorkspaceID {
		if by, err = peopleBehind(tx, now[0].UserID); err != nil || by != (people{}) || at == 0 {
			return by, false, err
		}
	}
	if attribution.WorkOf(ctx) == 0 && !slices.ContainsFunc(columns, func(c string) bool { return c != "Status" && c != "UpdatedAt" }) {
		by, err = withLeft(tx, now[0].UserID, people{created: now[0].MadeFor(), changed: now[0].ChangedForUserID})
		return by, true, err
	}
	by, err = peopleBehind(tx, now[0].UserID)
	return by, false, err
}

// MemberAdded notes in tx that personID works on accountID again. What was
// paused as they left stays so.
func MemberAdded(tx *gorm.DB, accountID, personID int64) error {
	return tx.Session(&gorm.Session{NewDB: true}).Where("user_id = ? AND member_user_id = ?", accountID, personID).Delete(&model.AccountLeaver{}).Error
}

// changesTask reports whether a write of columns changes a task itself, and
// not only its place in a list.
func changesTask(columns []string) bool {
	for _, c := range columns {
		if c != "UpdatedAt" && c != "SortOrder" {
			return true
		}
	}
	return false
}

// pausedOf are the account's paused tasks that can be started again: those of an
// archived workspace wait until it is in use again.
func pausedOf(db *gorm.DB, accountID int64) *gorm.DB {
	return db.Where("user_id = ? AND status = ? AND workspace_id NOT IN (?)", accountID, pausedStatus,
		db.Model(&model.Workspace{}).Select("id").Where("user_id = ? AND archived_at IS NOT NULL", accountID))
}

// PausedTask is a paused task and since when it is.
type PausedTask struct {
	model.Task
	PausedAt time.Time
}

// ListPausedTasks are the account's paused tasks, the longest paused first.
func (r *repository) ListPausedTasks(ctx context.Context, accountID int64, limit int) ([]PausedTask, error) {
	var tasks []model.Task
	if err := pausedOf(r.conn(ctx), accountID).Order(clause.OrderBy{Expression: clause.Expr{
		SQL:  "COALESCE((SELECT MAX(h.created_at) FROM task_state_transitions h WHERE h.task_id = tasks.id AND h.to_state = ?), tasks.updated_at), tasks.id",
		Vars: []any{model.TaskStatePaused}, WithoutParentheses: true}}).Limit(limit).Find(&tasks).Error; err != nil || len(tasks) == 0 {
		return nil, err
	}
	return withPausedAt(r.conn(ctx), tasks)
}

// withPausedAt says since when tasks are paused.
func withPausedAt(tx *gorm.DB, tasks []model.Task) ([]PausedTask, error) {
	out, place := make([]PausedTask, len(tasks)), map[int64]int{}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		// A comment since moves UpdatedAt, which stands in for no history.
		out[i], place[t.ID], ids[i] = PausedTask{Task: t, PausedAt: t.UpdatedAt}, i, t.ID
	}
	var history []model.TaskStateTransition
	if err := tx.Select("task_id", "created_at").Where("task_id IN ? AND to_state = ?", ids, model.TaskStatePaused).
		Order("created_at, id").Find(&history).Error; err != nil {
		return nil, err
	}
	for _, h := range history {
		out[place[h.TaskID]].PausedAt = h.CreatedAt
	}
	return out, nil
}

func (r *repository) CountPausedTasks(ctx context.Context, accountID int64) (int64, error) {
	var n int64
	err := pausedOf(r.conn(ctx), accountID).Model(&model.Task{}).Count(&n).Error
	return n, err
}

// CountTasksToPause is how many tasks PauseTasksOf would pause now.
func CountTasksToPause(tx *gorm.DB, accountID, personID int64) (int64, error) {
	if personID == 0 || personID == accountID {
		return 0, nil
	}
	var n int64
	err := theirWork(tx, accountID, personID).
		Where(tx.Where("status = ?", "cron").Or("status = ? AND assignee = ?", "notstarted", "agent")).Count(&n).Error
	return n, err
}

// StartPausedTasks starts the account's paused tasks ids again, as personID's
// from then on, and answers those it started. again is a schedule and when it
// is due, given what they were and when it was paused. Somebody who left
// meanwhile starts none: it is ErrTaskPaused.
func (r *repository) StartPausedTasks(ctx context.Context, accountID, personID int64, ids []int64, at time.Time, again func(cronSchedule string, dueAt int64, paused time.Time) (string, int64)) ([]model.Task, error) {
	var started []model.Task
	err := r.change(ctx, func(tx *gorm.DB) error {
		started = nil
		if by, err := withLeft(tx, accountID, people{created: personID}); err != nil || by.gone {
			return cmp.Or(err, error(ErrTaskPaused))
		}
		var tasks []model.Task
		if err := pausedOf(tx, accountID).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", ids).Order("id").Find(&tasks).Error; err != nil {
			return err
		}
		paused, err := withPausedAt(tx, tasks)
		if err != nil {
			return err
		}
		for _, p := range paused {
			t := p.Task
			t.Status, t.UpdatedAt = "notstarted", at
			t.MadeForUserID, t.ChangedForUserID = personID, personID
			if t.CronSchedule != "" {
				t.Status = "cron"
				t.CronSchedule, t.CronDueAt = again(t.CronSchedule, t.CronDueAt, p.PausedAt)
			}
			if err := tx.Model(&model.Task{ID: t.ID}).
				Select("Status", "UpdatedAt", "MadeForUserID", "ChangedForUserID", "CronSchedule", "CronDueAt").Updates(&t).Error; err != nil {
				return err
			}
			if err := recordTaskStateTransition(tx, t, model.TaskStatePaused, model.TaskStateFromStatus(t.Status)); err != nil {
				return err
			}
			started = append(started, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return started, nil
}

// pauseEverywhere pauses in tx what personID has waiting in the accounts of
// others, and that no add-on paused as it ended their memberships. No page is
// told.
func pauseEverywhere(tx *gorm.DB, personID int64, at time.Time) error {
	if err := holdPerson(tx, personID, true); err != nil {
		return err
	}
	var accounts []int64
	if err := tx.Model(&model.Task{}).Distinct("user_id").
		Where("status IN ? AND user_id <> ?", []string{"cron", "notstarted"}, personID).
		Where(theirs, personID, personID, personID).
		Order("user_id").Pluck("user_id", &accounts).Error; err != nil {
		return err
	}
	for _, id := range accounts {
		if _, err := PauseTasksOf(tx, id, personID, at); err != nil {
			return err
		}
	}
	return nil
}
