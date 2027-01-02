// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/mustafaturan/monoflake"
)

// What keeps an account from being moved now.
const (
	// ErrAccountMoving is an account that is moving, or whose last move has
	// rows still to follow.
	ErrAccountMoving = dataerr.ErrAccountMoving
	// ErrMoveLost is a run whose hold of the account ended: nothing moved.
	ErrMoveLost err = "the move no longer holds the account"
	// ErrImportRunning and ErrExportRunning are the account's own.
	ErrImportRunning err = "an import of the account is running"
	ErrExportRunning err = "an export of the account is running"
	// ErrOlderServer is a server of an older version on this database, which
	// knows of no such move.
	ErrOlderServer err = "a server of an older version is still running"
)

// An account's move takes every table that names an account with user_id: a
// test fails on one that is in none of these groups.
var (
	// accountRows move in the one transaction that gives all to the other
	// account.
	accountRows = []any{
		&model.Workspace{}, &model.Task{}, &model.Memory{}, &model.Preset{}, &model.TaskBlocker{},
		&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{},
		&model.Skill{}, &model.SkillShare{}, &model.WorkspaceSkill{}, &model.PanoDoc{}, &model.PanoDocTask{},
		&model.Hook{}, &model.HookRegistration{}, &model.HookDelivery{},
		&model.GitHubInstallation{}, &model.GitLabConnection{}, &model.WorkspaceGitSync{},
		&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}, &model.PushSubscription{},
		&model.Session{}, &model.ForkFolder{}, &model.FlatAttachment{},
		&model.AccountImport{}, &model.AccountImportFile{}, &model.WorkspaceIDReset{}, &model.MergedWorkspace{},
	}
	// followingRows only repeat the account beside a task or a workspace, and
	// are by far the most. They follow in batches: see FollowAccountMove.
	followingRows = []any{
		&model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.Telemetry{},
		&model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
		&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
	}
	// stayingRows are about the account itself or its person, not about what is
	// in it.
	stayingRows = []any{
		&model.AccountMove{}, &model.AccountDeletion{}, &model.AgentTokenNumber{}, &model.AccountLeaver{},
		&model.AccountExport{}, &model.AccountImportJob{}, &model.MailingDelivery{}, &model.AccountSetting{},
	}
	// ownRows have a step of their own.
	ownRows = []any{&model.Machine{}, &model.EnrolmentCode{}, &model.AgentNote{}, &model.MovedSkill{}}
)

// stopping refuses what would start an agent for an account whose agents are being
// stopped.
func stopping(db *gorm.DB, userID int64) error {
	return refuseMoving(db.Where("moved_at IS NULL AND user_id = ?", userID))
}

// heldForMove refuses to delete an account while the agents of one are stopped for a
// move that takes from it or gives to it: the move would then end in nothing.
func heldForMove(db *gorm.DB, userID int64) error {
	return refuseMoving(db.Where("moved_at IS NULL AND (user_id = ? OR to_user_id = ?)", userID, userID))
}

// settled refuses what reads, writes or empties a whole account, until no move
// takes from it or gives to it any more.
func settled(db *gorm.DB, userID int64) error {
	return refuseMoving(db.Where("(user_id = ? OR to_user_id = ?)", userID, userID))
}

func refuseMoving(moves *gorm.DB) error {
	var n int64
	err := moves.Model(&model.AccountMove{}).Where("(moved_at IS NOT NULL OR held_until > ?)", time.Now().UTC()).Count(&n).Error
	if err == nil && n > 0 {
		err = ErrAccountMoving
	}
	return err
}

// movable refuses a move that something under way would not survive.
func movable(tx *gorm.DB, from, to int64) error {
	now := time.Now().UTC()
	for _, id := range []int64{from, to} {
		var active int64
		if err := tx.Model(&model.AccountImportJob{}).Where("user_id = ? AND status IN ?", id,
			[]int16{model.AccountImportQueued, model.AccountImportRunning}).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return ErrImportRunning
		}
		if err := tx.Model(&model.AccountExport{}).Where("user_id = ? AND busy_until > ?", id, now).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return ErrExportRunning
		}
		// Skills renamed again would mix their names with those still to be written.
		if err := tx.Model(&model.MovedSkill{}).Where("user_id = ?", id).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return ErrAccountMoving
		}
	}
	return knownByAll(tx)
}

// knownByAll refuses while a server holds a node number that did not say it
// knows of an account's move. Only servers in cluster mode hold any. Asked in
// SQL, as GORM's HasColumn takes an error for a no.
func knownByAll(tx *gorm.DB) error {
	if tx.Name() != "postgres" {
		return nil
	}
	var leases struct{ Held, Said bool }
	if err := tx.Raw("SELECT to_regclass('cluster_node_leases') IS NOT NULL AS held, " +
		"EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('cluster_node_leases') AND attname = 'moves_token' AND NOT attisdropped) AS said").
		Scan(&leases).Error; err != nil || !leases.Held {
		return err
	}
	older := tx.Raw("SELECT COUNT(*) FROM cluster_node_leases WHERE released_at IS NULL AND expires_at > now()")
	if leases.Said {
		older = tx.Raw("SELECT COUNT(*) FROM cluster_node_leases WHERE released_at IS NULL AND expires_at > now() AND moves_token IS DISTINCT FROM token")
	}
	var n int64
	if err := older.Scan(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return ErrOlderServer
	}
	return nil
}

// HoldAccountMove has the account start no agent until until, for holder alone.
// check is asked first, in the same transaction.
func (r *repository) HoldAccountMove(ctx context.Context, m model.AccountMoveRequest, until time.Time, check AccountCheck) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := r.lockBoth(tx, m.UserID, m.ToUserID); err != nil {
			return err
		}
		if err := check(tx); err != nil {
			return err
		}
		for _, id := range []int64{m.UserID, m.ToUserID} {
			if err := settled(tx, id); err != nil {
				return err
			}
		}
		// Its last one failed, or ended by itself with its server. Another
		// account's still says why.
		if err := tx.Where("user_id = ?", m.UserID).Delete(&model.AccountMove{}).Error; err != nil {
			return err
		}
		if err := movable(tx, m.UserID, m.ToUserID); err != nil {
			return err
		}
		var workspaces []model.Workspace
		if err := tx.Where("user_id IN ?", []int64{m.UserID, m.ToUserID}).Order("id").Find(&workspaces).Error; err != nil {
			return err
		}
		if err := agreedMerges(tx, workspaces, m); err != nil {
			return err
		}
		return tx.Create(&model.AccountMove{UserID: m.UserID, ToUserID: m.ToUserID, StartedAt: time.Now().UTC(), Holder: m.Holder, HeldUntil: until.UTC()}).Error
	})
}

// lockBoth holds both accounts, which have to be there, in one order.
func (r *repository) lockBoth(tx *gorm.DB, a, b int64) error {
	if err := accounts.Share(tx); err != nil {
		return err
	}
	for _, id := range []int64{min(a, b), max(a, b)} {
		if err := r.accounts().Lock(tx, id); err != nil {
			return err
		}
		if _, err := r.accounts().Get(tx, id); err != nil {
			return err
		}
	}
	return nil
}

// KeepAccountMove holds the account for longer, and ReleaseAccountMove no more:
// its row then only says why nothing moved, until the next move.
func (r *repository) KeepAccountMove(ctx context.Context, userID int64, holder string, until time.Time) error {
	res := r.conn(ctx).Model(&model.AccountMove{}).Where("user_id = ? AND holder = ? AND moved_at IS NULL", userID, holder).
		UpdateColumn("held_until", until.UTC())
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrMoveLost
	}
	return res.Error
}

func (r *repository) ReleaseAccountMove(ctx context.Context, userID int64, holder, why string) error {
	return r.conn(ctx).Model(&model.AccountMove{}).Where("user_id = ? AND holder = ? AND moved_at IS NULL", userID, holder).
		UpdateColumns(map[string]any{"held_until": time.Now().UTC(), "failed": why}).Error
}

// StopAccountAgents marks every agent of the account, and of the workspaces also
// names, as one to stop, which its machine is told at its next heartbeat at the
// latest, and answers them.
func (r *repository) StopAccountAgents(ctx context.Context, userID int64, also []int64) ([]model.AccountAgent, error) {
	db := r.conn(ctx)
	if err := db.Model(&model.Session{}).Where("(user_id = ? OR workspace_id IN ?) AND (stop_asked = ? OR restart_at IS NOT NULL)", userID, also, false).
		UpdateColumns(map[string]any{"stop_asked": true, "restart_at": nil}).Error; err != nil {
		return nil, err
	}
	agents := []model.AccountAgent{}
	err := db.Table("sessions AS s").Joins("LEFT JOIN machines AS m ON m.id = s.machine_id").
		Select("s.id AS session_id, s.machine_id, COALESCE(m.name, '') AS machine_name, m.last_seen_at").
		Where("(s.user_id = ? OR s.workspace_id IN ?) AND s.status IN ? AND s.ended_at IS NULL", userID, also, liveSessions).Order("s.id").Scan(&agents).Error
	return agents, err
}

// MoveAccount gives everything of an account to another, under the same ids, in
// one transaction that check is asked in first. What only repeats the account
// beside a task is left to FollowAccountMove. quietSince is when a machine was
// last heard of at the latest to be taken for one that is away: an agent on any
// other is ErrAgentRunning. used is whether an add-on keeps something on a
// supervisor that looks as if nobody had used it.
//
// check is asked last: what it holds, others need too, and it is then held for a
// moment only, and after the workspaces, as an agent's start holds them. A move
// another transaction got in the way of begins again.
func (r *repository) MoveAccount(ctx context.Context, m model.AccountMoveRequest, quietSince time.Time, check AccountCheck, used func(tx Tx, workspaceID int64) (bool, error)) (out model.MovedAccount, err error) {
	for range moveAttempts {
		if out, err = r.moveAccountOnce(ctx, m, quietSince, check, used); !writtenMeanwhile(err) && !heldByAnother(err) {
			break
		}
	}
	return out, err
}

// moveAttempts is how often a move that others get in the way of is begun.
const moveAttempts = 5

func (r *repository) moveAccountOnce(ctx context.Context, m model.AccountMoveRequest, quietSince time.Time, check AccountCheck, used func(tx Tx, workspaceID int64) (bool, error)) (model.MovedAccount, error) {
	var out model.MovedAccount
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := r.lockBoth(tx, m.UserID, m.ToUserID); err != nil {
			return err
		}
		now := time.Now().UTC()
		taken := tx.Model(&model.AccountMove{}).Where("user_id = ? AND to_user_id = ? AND holder = ? AND moved_at IS NULL AND held_until > ?", m.UserID, m.ToUserID, m.Holder, now).
			UpdateColumn("moved_at", now)
		if taken.Error != nil {
			return taken.Error
		}
		if taken.RowsAffected == 0 {
			return ErrMoveLost
		}
		if err := movable(tx, m.UserID, m.ToUserID); err != nil {
			return err
		}
		var err error
		if out, err = moveAccount(tx, m, now, quietSince, used); err != nil {
			return err
		}
		return check(tx)
	})
	if err != nil {
		return model.MovedAccount{}, err
	}
	return out, nil
}

func moveAccount(tx *gorm.DB, m model.AccountMoveRequest, now, quietSince time.Time, used func(Tx, int64) (bool, error)) (model.MovedAccount, error) {
	out := model.MovedAccount{WorkspaceIDs: []int64{}, MachineIDs: []int64{}}
	from, to := m.UserID, m.ToUserID
	// Held first, as all that writes into a workspace asks whose it is.
	var workspaces []model.Workspace
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id IN ?", []int64{from, to}).Order("id").Find(&workspaces).Error; err != nil {
		return out, err
	}
	if err := agreedMerges(tx, workspaces, m); err != nil {
		return out, err
	}
	var takenIn []int64
	for _, w := range m.Merges {
		takenIn = append(takenIn, w.OtherID)
	}
	for _, w := range workspaces {
		if w.UserID == from {
			out.WorkspaceIDs = append(out.WorkspaceIDs, w.ID)
		}
	}
	var running int64
	if err := tx.Table("sessions AS s").Joins("JOIN machines AS m ON m.id = s.machine_id").
		Where("(s.user_id = ? OR s.workspace_id IN ?) AND s.status IN ? AND s.ended_at IS NULL AND m.last_seen_at > ?", from, takenIn, liveSessions, quietSince.UTC()).
		Count(&running).Error; err != nil {
		return out, err
	}
	if running > 0 {
		return out, ErrAgentRunning
	}
	if err := settleSupervisors(tx, &out, workspaces, m, used); err != nil {
		return out, err
	}
	if err := leaveGitLab(tx, &out, from, to); err != nil {
		return out, err
	}
	for _, k := range takenKeys {
		if !holds(accountRows, k.model) {
			continue
		}
		// The names of the account it goes to stay as its agents know them.
		k.last = false
		renamed, err := k.free(tx, from, to)
		if err != nil {
			return out, inTable(tx, k.model, err)
		}
		out.Renamed = append(out.Renamed, renamed...)
	}
	if err := renameInTasks(tx, m, out.Renamed); err != nil {
		return out, err
	}
	if err := renameMovedSkills(tx, from, to, out, workspaces); err != nil {
		return out, err
	}
	if err := moveMachines(tx, &out, from, to); err != nil {
		return out, err
	}
	if err := rekeyMovedNotes(tx, from, to); err != nil {
		return out, err
	}
	// A browser's row does not say whose it is.
	if !m.OnePerson {
		if err := tx.Where("user_id = ?", from).Delete(&model.PushSubscription{}).Error; err != nil {
			return out, err
		}
	}
	// The last push wrote under the name of the account it was then.
	if err := tx.Model(&model.WorkspaceGitSync{}).Where("user_id = ? AND former_user_id = 0", from).UpdateColumn("former_user_id", from).Error; err != nil {
		return out, err
	}
	for _, row := range accountRows {
		if err := tx.Unscoped().Model(freshModel(row)).Where("user_id = ?", from).UpdateColumn("user_id", to).Error; err != nil {
			return out, inTable(tx, row, err)
		}
	}
	if len(out.WorkspaceIDs) > 0 {
		if err := tx.Model(&model.Workspace{}).Where("user_id = ? AND id IN ?", to, out.WorkspaceIDs).UpdateColumn("moved_at", now).Error; err != nil {
			return out, err
		}
	}
	if err := Hooks().AccountMoved(tx, from, to); err != nil {
		return out, err
	}
	return out, mergeWorkspaces(tx, &out, workspaces, m, now)
}

func holds(tables []any, m any) bool {
	return slices.ContainsFunc(tables, func(t any) bool { return fmt.Sprintf("%T", t) == fmt.Sprintf("%T", m) })
}

// settleSupervisors leaves the account it goes to one supervisor where the two
// are not merged: the one that comes along. Its own goes if nobody ever used
// it, and is an ordinary workspace otherwise.
func settleSupervisors(tx *gorm.DB, out *model.MovedAccount, workspaces []model.Workspace, m model.AccountMoveRequest, used func(Tx, int64) (bool, error)) error {
	of := func(userID int64) int {
		return slices.IndexFunc(workspaces, func(w model.Workspace) bool { return w.UserID == userID && w.IsSupervisor() })
	}
	if of(m.UserID) < 0 {
		return nil
	}
	for _, w := range workspaces {
		if w.UserID != m.ToUserID || !w.IsSupervisor() ||
			slices.ContainsFunc(m.Merges, func(p model.WorkspaceMerge) bool { return p.OtherID == w.ID }) {
			continue
		}
		unused, err := neverUsed(tx, w, workspaces)
		if err == nil && unused {
			var kept bool
			kept, err = used(tx, w.ID)
			unused = !kept
		}
		if err != nil {
			return err
		}
		// Its agents' launch tokens reach the whole account.
		if err := revokeSupervisorID(tx, w.ID, m.ToUserID); err != nil {
			return err
		}
		if unused {
			if _, err := deleteWorkspaceRows(tx, w.ID, m.ToUserID); err != nil {
				return err
			}
			out.DeletedWorkspaceID = w.ID
			continue
		}
		if err := tx.Model(&model.Workspace{}).Where("id = ?", w.ID).UpdateColumn("name", m.SupervisorName).Error; err != nil {
			return err
		}
		out.RenamedWorkspaceID = w.ID
	}
	return nil
}

// neverUsed is whether a workspace is as it was made: nothing was ever saved on
// it, and no row names it but the statistics. When in doubt it was used.
func neverUsed(tx *gorm.DB, w model.Workspace, all []model.Workspace) (bool, error) {
	if !w.UpdatedAt.Equal(w.CreatedAt) || w.ArchivedAt != nil || w.UnarchivedAt != nil || w.MovedAt != nil ||
		slices.ContainsFunc(all, func(f model.Workspace) bool { return f.ForkOfID == w.ID }) {
		return false, nil
	}
	for _, m := range workspaceIDTables {
		if holds(followingRows, m) {
			continue
		}
		var n int64
		if err := tx.Unscoped().Model(freshModel(m)).Where("workspace_id = ?", w.ID).Limit(1).Count(&n).Error; err != nil || n > 0 {
			return false, err
		}
	}
	return true, nil
}

// leaveGitLab keeps the connection the other account has: it can have one.
func leaveGitLab(tx *gorm.DB, out *model.MovedAccount, from, to int64) error {
	var theirs int64
	if err := tx.Model(&model.GitLabConnection{}).Where("user_id = ?", to).Count(&theirs).Error; err != nil || theirs == 0 {
		return err
	}
	var left []model.GitLabConnection
	if err := tx.Where("user_id = ?", from).Find(&left).Error; err != nil || len(left) == 0 {
		return err
	}
	out.GitLab = &left[0]
	return nil
}

// renameInTasks has the tasks that publish an event which goes by another name
// now say that one.
func renameInTasks(tx *gorm.DB, m model.AccountMoveRequest, renamed []model.RenamedRow) error {
	for _, e := range renamed {
		if e.Table != "events" {
			continue
		}
		var event model.Event
		if err := tx.Where("id = ?", e.ID).Take(&event).Error; err != nil {
			return err
		}
		var tasks []model.Task
		if err := tx.Select("id", "body").Where("user_id = ? AND event_id = ?", m.UserID, e.ID).Find(&tasks).Error; err != nil {
			return err
		}
		for _, t := range tasks {
			body := m.EventRenamed(t.Body, monoflake.ID(t.ID).String(), e.To, event.PayloadGuidelines)
			if body == t.Body {
				continue
			}
			if err := tx.Model(&model.Task{}).Where("id = ?", t.ID).UpdateColumn("body", body).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// moveMachines gives the machines to the other account with the token each has,
// which names no account. One that waited for its person's yes is turned off:
// the other account's number may be one its token is good for.
func moveMachines(tx *gorm.DB, out *model.MovedAccount, from, to int64) error {
	if err := tx.Model(&model.Machine{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", from).Order("id").Pluck("id", &out.MachineIDs).Error; err != nil {
		return err
	}
	number := func(userID int64) (n int64, err error) {
		var row model.AgentTokenNumber
		err = tx.Where("user_id = ?", userID).Limit(1).Find(&row).Error
		return row.Number, err
	}
	was, err := number(from)
	if err != nil {
		return err
	}
	now, err := number(to)
	if err != nil {
		return err
	}
	if was > 0 {
		if err := tx.Model(&model.Machine{}).Where("user_id = ? AND token_number < ? AND NOT (renew_number = ? AND renew_from = connected_from)", from, was, was).
			UpdateColumn("enabled", false).Error; err != nil {
			return err
		}
	}
	if err := tx.Model(&model.Machine{}).Where("user_id = ?", from).UpdateColumns(map[string]any{
		"user_id": to, "former_user_id": from, "token_number": now, "next_token_number": now, "renew_number": 0, "renew_from": "", "instance_id": "",
	}).Error; err != nil {
		return err
	}
	// A code shown to add a machine was for the account it was made in.
	return tx.Where("user_id = ? AND used_at IS NULL", from).Delete(&model.EnrolmentCode{}).Error
}

// rekeyMovedNotes files the notes the account's tasks were handed with under the
// other account, whose id is part of a note's own. Those tasks move with it, so
// that each is written once: it is most of what the move's transaction takes.
func rekeyMovedNotes(tx *gorm.DB, from, to int64) error {
	var notes []model.AgentNote
	if err := tx.Where("user_id = ?", from).Order("id").Find(&notes).Error; err != nil || len(notes) == 0 {
		return err
	}
	now := make(map[int64]int64, len(notes))
	for i, n := range notes {
		now[n.ID] = model.AgentNoteID(to, n.Text)
		notes[i].ID, notes[i].UserID = now[n.ID], to
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(notes, 500).Error; err != nil {
		return err
	}
	var tasks []model.Task
	if err := tx.Unscoped().Select("id", "agent_note_id").Where("user_id = ? AND agent_note_id <> 0", from).Order("id").Find(&tasks).Error; err != nil {
		return err
	}
	tasks = slices.DeleteFunc(tasks, func(t model.Task) bool { return now[t.AgentNoteID] == 0 })
	// By the tasks' ids: SQLite has no index for the notes' here, and would read
	// all of them for each task. Larger statements take longer in all.
	for some := range slices.Chunk(tasks, 500) {
		pairs := make([]any, 0, 2*len(some)+1)
		for _, t := range some {
			pairs = append(pairs, t.ID, now[t.AgentNoteID])
		}
		values := strings.Repeat(", (CAST(? AS BIGINT), CAST(? AS BIGINT))", len(some))[2:]
		if err := tx.Exec("WITH has(task, note) AS (VALUES "+values+") UPDATE tasks SET user_id = ?, agent_note_id = has.note FROM has WHERE tasks.id = has.task",
			append(pairs, to)...).Error; err != nil {
			return err
		}
	}
	return tx.Where("user_id = ?", from).Delete(&model.AgentNote{}).Error
}

// followBatch is how many rows follow in one transaction.
var followBatch = 5000

// FollowAccountMove has the rows that did not go with an account that moved
// follow it, in short transactions, until none is left: done is then true. Any
// server may go on with it, and two at once do no harm. The account may have
// work of its own again, so what follows is what names nothing it has: each event
// before the sums it is in, as those may be made anew from it meanwhile.
func (r *repository) FollowAccountMove(ctx context.Context, userID int64) (done bool, err error) {
	db := r.conn(ctx)
	var found []model.AccountMove
	if err := db.Where("user_id = ? AND moved_at IS NOT NULL", userID).Find(&found).Error; err != nil || len(found) == 0 {
		return err == nil, err
	}
	m := found[0]
	moved := m.MovedAt.Unix()
	workspaces := db.Model(&model.Workspace{}).Select("id").Where("user_id = ?", userID)
	tasks := db.Model(&model.Task{}).Select("id").Where("user_id = ?", userID)
	if err := errors.Join(
		r.followRows(ctx, &model.Message{}, m, "task_id NOT IN (?)", tasks),
		r.followRows(ctx, &model.TaskStateTransition{}, m, "workspace_id NOT IN (?)", workspaces),
		r.followRows(ctx, &model.TaskLatency{}, m, "workspace_id NOT IN (?)", workspaces),
		// Workspace 0 is the account itself: what it did since is its own.
		r.followRows(ctx, &model.Telemetry{}, m, "workspace_id NOT IN (?) AND (workspace_id <> 0 OR occurred_at <= ?)", workspaces, moved),
	); err != nil {
		return false, err
	}
	for _, table := range append(slices.Clone(telemetryRollupTables), hourlyTaskLatencies, dailyTaskLatencies, monthlyTaskLatencies) {
		var left []int64
		if err := db.Table(table).Where("user_id = ? AND workspace_id NOT IN (?) AND (workspace_id <> 0 OR period_start <= ?)", userID, workspaces, moved).
			Distinct().Pluck("workspace_id", &left).Error; err != nil {
			return false, err
		}
		for _, id := range left {
			if err := db.Transaction(func(tx *gorm.DB) error { return joinRollups(tx, table, id, m.UserID, m.ToUserID) }); err != nil {
				return false, err
			}
		}
	}
	if err := r.followMerges(ctx, userID); err != nil {
		return false, err
	}
	err = db.Where("user_id = ? AND moved_at IS NOT NULL", userID).Delete(&model.AccountMove{}).Error
	return err == nil, err
}

// rowID names a row of a table without a key.
func rowID(db *gorm.DB) string {
	if db.Name() == "postgres" {
		return "ctid"
	}
	return "rowid"
}

// followRows gives the other account the rows of m's table that where picks, a
// batch at a time.
func (r *repository) followRows(ctx context.Context, row any, m model.AccountMove, where string, args ...any) error {
	for {
		db := r.conn(ctx)
		id := rowID(db)
		some := db.Model(freshModel(row)).Select(id).Where("user_id = ?", m.UserID).Where(where, args...).Limit(followBatch)
		res := db.Model(freshModel(row)).Where(id+" IN (?)", some).UpdateColumn("user_id", m.ToUserID)
		if res.Error != nil {
			return inTable(db, row, res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
	}
}

// joinRollups adds what table counts for from in a workspace, 0 for none, to
// what it counts for to.
func joinRollups(tx *gorm.DB, table string, workspaceID, from, to int64) error {
	if strings.HasSuffix(table, "_telemetries") {
		if err := tx.Exec("INSERT INTO "+table+" (period_start, user_id, workspace_id, action, sub_action_id, actor, count) "+
			"SELECT period_start, ?, workspace_id, action, sub_action_id, actor, count FROM "+table+" WHERE user_id = ? AND workspace_id = ? "+
			"ON CONFLICT (period_start, user_id, workspace_id, action, sub_action_id, actor) "+
			"DO UPDATE SET count = "+table+".count + excluded.count", to, from, workspaceID).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM "+table+" WHERE user_id = ? AND workspace_id = ?", from, workspaceID).Error
	}
	var rows []model.TaskLatencyRollup
	if err := tx.Table(table).Where("workspace_id = ? AND user_id = ?", workspaceID, from).Find(&rows).Error; err != nil {
		return err
	}
	if err := tx.Exec("DELETE FROM "+table+" WHERE user_id = ? AND workspace_id = ?", from, workspaceID).Error; err != nil {
		return err
	}
	return addTaskLatencyRollups(tx, table, rows, to)
}

// ListFollowing are the accounts whose moves have rows still to follow.
func (r *repository) ListFollowing(ctx context.Context) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Model(&model.AccountMove{}).Where("moved_at IS NOT NULL").Order("started_at").Pluck("user_id", &ids).Error
	return ids, err
}

// GetAccountMove is the account's latest move; ErrNotFound with none, or once
// every row has followed.
func (r *repository) GetAccountMove(ctx context.Context, userID int64) (model.AccountMove, error) {
	var m model.AccountMove
	err := r.conn(ctx).Where("user_id = ?", userID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, ErrNotFound
	}
	return m, err
}

// namesOf are the accounts that rows of userID's may name: it, and one whose
// rows are still following a move to it.
func namesOf(db *gorm.DB, userID int64) ([]int64, error) {
	var from []int64
	err := db.Model(&model.AccountMove{}).Where("to_user_id = ? AND moved_at IS NOT NULL", userID).Pluck("user_id", &from).Error
	return append(from, userID), err
}

// settleMoves has what is to be deleted with an account be its own first: a
// row that has not followed yet names the account it left.
func (r *repository) settleMoves(ctx context.Context, userID int64) error {
	if err := heldForMove(r.conn(ctx), userID); err != nil {
		return err
	}
	var from []int64
	if err := r.conn(ctx).Model(&model.AccountMove{}).Where("(user_id = ? OR to_user_id = ?) AND moved_at IS NOT NULL", userID, userID).Pluck("user_id", &from).Error; err != nil {
		return err
	}
	for _, id := range from {
		if _, err := r.FollowAccountMove(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
