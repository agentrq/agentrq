// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// CreateEnrolmentCode stores a new, unused enrolment code.
func (r *repository) CreateEnrolmentCode(ctx context.Context, c model.EnrolmentCode) (model.EnrolmentCode, error) {
	if err := r.conn(ctx).Create(&c).Error; err != nil {
		return model.EnrolmentCode{}, err
	}
	return c, nil
}

// GetEnrolmentCode finds a code by its hash.
//
// Looked up by hash rather than by value because the plain code is never
// stored: the row is the only record, and it holds a hash. A miss returns
// gorm.ErrRecordNotFound and the caller answers "rejected" without saying
// whether the code was wrong, expired or already used — the difference is not
// something a caller should be able to probe.
func (r *repository) GetEnrolmentCode(ctx context.Context, codeHash string) (model.EnrolmentCode, error) {
	var c model.EnrolmentCode
	if err := r.conn(ctx).Where("code_hash = ?", codeHash).First(&c).Error; err != nil {
		return model.EnrolmentCode{}, err
	}
	return c, nil
}

// ConsumeEnrolmentCode marks a code used, and does so **only if it is still
// unused**.
//
// The `used_at IS NULL` in the WHERE clause is what makes the code single-use
// under concurrency. Reading the row, checking it in Go and then writing would
// let two requests arriving together both pass the check and both enrol — a
// race that is rare, silent, and produces two machines sharing one code.
//
// A zero RowsAffected means somebody else got there first, and the caller must
// treat that as a rejection rather than retrying.
func (r *repository) ConsumeEnrolmentCode(ctx context.Context, id, machineID int64, at time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.EnrolmentCode{}).
		Where("id = ? AND used_at IS NULL", id).
		Updates(map[string]any{"used_at": at, "machine_id": machineID})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// CreateMachine stores a newly enrolled machine.
func (r *repository) CreateMachine(ctx context.Context, m model.Machine) (model.Machine, error) {
	err := r.create(ctx, &m, func() addon.Object { return addon.Object{Type: addon.ObjectMachine, ID: m.ID, UserID: m.UserID} })
	if err != nil {
		return model.Machine{}, err
	}
	return m, nil
}

// GetMachineByTokenHash is how every daemon request identifies itself.
//
// The lookup is by hash because that is all that is stored. Disabled machines
// are returned rather than hidden: the caller needs to tell "this token is
// unknown" from "this machine was turned off", and only the second of those
// deserves an explanation.
func (r *repository) GetMachineByTokenHash(ctx context.Context, tokenHash string) (model.Machine, error) {
	var m model.Machine
	if err := r.conn(ctx).Where("token_hash = ? OR next_token_hash = ?", tokenHash, tokenHash).First(&m).Error; err != nil {
		return model.Machine{}, err
	}
	return m, nil
}

// MachineRenewal is what a decision about a machine's next token was made on:
// its current token, the account's number, and the address and yes it was let
// renew by. A write made with it holds only while all of it still does.
type MachineRenewal struct {
	MachineID   int64
	TokenHash   string
	Number      int64
	From        string
	ConfirmedAt *time.Time
}

// standing is the machine's row while renewal still holds of it.
func (r *repository) standing(ctx context.Context, renewal MachineRenewal) *gorm.DB {
	q := r.conn(ctx).Model(&model.Machine{}).
		Where("id = ? AND enabled = ? AND token_hash = ? AND token_number < ?", renewal.MachineID, true, renewal.TokenHash, renewal.Number).
		Where("renew_number = ? AND renew_from = ?", renewal.Number, renewal.From).
		Where("? = (SELECT number FROM agent_token_numbers WHERE user_id = machines.user_id)", renewal.Number)
	if renewal.ConfirmedAt == nil {
		return q.Where("confirmed_at IS NULL")
	}
	return q.Where("confirmed_at = ?", renewal.ConfirmedAt.UTC())
}

// SetNextMachineToken keeps the token a machine is to be sent, and says whether
// it was kept: not once renewal no longer holds, nor while one made under its
// number waits to be used, or another connection's would take the place of the
// one the machine saved. The one it connects with stays.
func (r *repository) SetNextMachineToken(ctx context.Context, renewal MachineRenewal, tokenHash string) (bool, error) {
	res := r.standing(ctx, renewal).
		Where("COALESCE(next_token_hash, '') = '' OR next_token_number <> ?", renewal.Number).
		UpdateColumns(map[string]any{"next_token_hash": tokenHash, "next_token_number": renewal.Number})
	return res.RowsAffected == 1, res.Error
}

// MachineTokenNotKept gives up the token sent, which the machine could not
// store, so that it waits for the account's person again, and says whether that
// one was still waiting.
func (r *repository) MachineTokenNotKept(ctx context.Context, id, userID int64, sentHash string) (bool, error) {
	res := r.conn(ctx).Model(&model.Machine{}).
		Where("id = ? AND user_id = ? AND next_token_hash = ?", id, userID, sentHash).
		UpdateColumns(map[string]any{"next_token_hash": "", "next_token_number": 0, "renew_number": 0, "confirmed_at": nil,
			"token_not_kept_at": time.Now().UTC()})
	return res.RowsAffected == 1, res.Error
}

// RecordMachineConnection keeps where and since when a machine is connected,
// and by which server: in one statement, so a raise sees all of it or none. A
// machine another connection held and was heard from since heardSince is
// contested. A renewal let to an earlier connection ends, unless the account's
// person let it in since confirmedSince and this is not a second connection
// from that address once a token was made for it.
func (r *repository) RecordMachineConnection(ctx context.Context, id int64, from, instanceID string, at, heardSince, confirmedSince time.Time) error {
	now := at.UTC()
	const stands = "confirmed_at >= ? AND NOT (renew_from = ? AND COALESCE(next_token_hash, '') <> '' AND next_token_number = renew_number)"
	res := r.conn(ctx).Model(&model.Machine{}).Where("id = ? AND enabled = ?", id, true).
		UpdateColumns(map[string]any{"connected_from": from, "connected_at": now,
			"instance_id": instanceID, "last_seen_at": time.Now(),
			// No instance is named: whoever held it is another connection.
			"contested_at": contestedElsewhere("", heardSince, now),
			// Said of the connection the token went to: another one gets the
			// whole question.
			"token_not_kept_at": nil,
			"renew_number":      gorm.Expr("CASE WHEN "+stands+" THEN renew_number ELSE 0 END", confirmedSince, from),
			"confirmed_at":      gorm.Expr("CASE WHEN "+stands+" THEN confirmed_at ELSE NULL END", confirmedSince, from),
		})
	return connectionResult(res)
}

// A zero-row write means the machine was disabled or removed since authentication.
func connectionResult(res *gorm.DB) error {
	if res.Error == nil && res.RowsAffected != 1 {
		return ErrNotFound
	}
	return res.Error
}

// EndMachineRenewal takes back what a machine was let renew, so that it waits
// again for the account's person: only while renewal holds and a token was
// already made under it. It says whether it did.
func (r *repository) EndMachineRenewal(ctx context.Context, renewal MachineRenewal) (bool, error) {
	res := r.standing(ctx, renewal).
		Where("COALESCE(next_token_hash, '') <> '' AND next_token_number = ?", renewal.Number).
		UpdateColumns(map[string]any{"renew_number": 0, "confirmed_at": nil})
	return res.RowsAffected == 1, res.Error
}

// contestedElsewhere is contested_at of a row being written: at, when a server
// other than instanceID holds the machine and heard from it since heardSince,
// as two then present its token.
func contestedElsewhere(instanceID string, heardSince, at time.Time) clause.Expr {
	return gorm.Expr("CASE WHEN instance_id <> '' AND instance_id <> ? AND last_seen_at >= ? THEN ? ELSE contested_at END",
		instanceID, heardSince, at.UTC())
}

// RecordMachineContested keeps when one socket took a machine from another.
func (r *repository) RecordMachineContested(ctx context.Context, id int64, at time.Time) error {
	return r.conn(ctx).Model(&model.Machine{}).Where("id = ?", id).UpdateColumn("contested_at", at.UTC()).Error
}

// ConfirmMachine lets a connected machine renew its token for number from the
// address the account's person was shown, and says whether that is still where
// it connects from.
func (r *repository) ConfirmMachine(ctx context.Context, id, userID int64, from string, number int64, confirmedSince time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.Machine{}).
		Where("id = ? AND user_id = ? AND connected_from = ? AND instance_id <> ''", id, userID, from).
		// A yes read before somebody else left is not one for what came after.
		Where("? = COALESCE((SELECT number FROM agent_token_numbers WHERE user_id = machines.user_id), 0)", number).
		UpdateColumns(map[string]any{"renew_number": number, "renew_from": from, "contested_at": nil, "confirmed_at": time.Now().UTC(),
			"token_not_kept_at": nil,
			// A token sent and never used is given up, so another may be
			// sent. Not by the same yes given twice: the machine may still be
			// saving the one the first brought.
			"next_token_hash":   gorm.Expr("CASE WHEN confirmed_at >= ? AND renew_from = ? THEN next_token_hash ELSE '' END", confirmedSince, from),
			"next_token_number": gorm.Expr("CASE WHEN confirmed_at >= ? AND renew_from = ? THEN next_token_number ELSE 0 END", confirmedSince, from)})
	return res.RowsAffected == 1, res.Error
}

// PromoteMachineToken makes the token a machine was sent its only one, once it
// has connected with it, and says whether it did: not unless current is still
// the token it replaces and next still the one waiting. The account's number is
// not asked: a newer one leaves the machine held, with the token it saved.
func (r *repository) PromoteMachineToken(ctx context.Context, id int64, current, next string) (bool, error) {
	res := r.conn(ctx).Model(&model.Machine{}).Where("id = ? AND token_hash = ? AND next_token_hash = ?", id, current, next).
		UpdateColumns(map[string]any{
			"token_hash": gorm.Expr("next_token_hash"), "token_number": gorm.Expr("next_token_number"),
			"next_token_hash": "", "next_token_number": 0, "token_not_kept_at": nil,
		})
	return res.RowsAffected == 1, res.Error
}

// GetMachine reads one machine belonging to a user.
//
// Scoped by user id in the query rather than checked afterwards: a read that
// fetches first and compares later is one early return away from leaking
// another account's row.
// GetMachine reads one machine belonging to a user.
//
// A miss is translated to [ErrNotFound] rather than passed on as gorm's own
// error, which the HTTP mapper does not recognise and therefore renders as a
// 500. "Not found" and "the server is broken" are different answers, and only
// one of them is true when somebody follows a stale link.
func (r *repository) GetMachine(ctx context.Context, id, userID int64) (model.Machine, error) {
	var m model.Machine
	if err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Machine{}, ErrNotFound
		}
		return model.Machine{}, err
	}
	return m, nil
}

// ListMachines returns a user's machines, newest first.
func (r *repository) ListMachines(ctx context.Context, userID int64) ([]model.Machine, error) {
	var out []model.Machine
	err := r.conn(ctx).Where("user_id = ?", userID).Order("created_at DESC").Find(&out).Error
	return out, err
}

// UpdateMachine writes the fields of m it names over the machine that is still
// there, and returns it as it now stands.
func (r *repository) UpdateMachine(ctx context.Context, m model.Machine, columns ...string) (model.Machine, error) {
	return updateRow(r.conn(ctx), m, owned(m.ID, m.UserID), machineColumns, columns)
}

// DeleteMachine deletes a machine, which is how a token is revoked, and with
// it its sessions and the record of the fork folders it holds: nothing can
// reach them any more. ErrNotFound when the account has no such machine.
func (r *repository) DeleteMachine(ctx context.Context, id, userID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("machine_id = ? AND user_id = ?", id, userID).Delete(&model.ForkFolder{}).Error; err != nil {
			return err
		}
		// Its sessions go too: nothing could reach them to stop them, and a
		// workspace with one left "running" can never be merged.
		if err := tx.Where("machine_id = ? AND user_id = ?", id, userID).Delete(&model.Session{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&model.Machine{})
		if res.Error == nil && res.RowsAffected == 0 {
			return ErrNotFound
		}
		return res.Error
	})
}

// TouchMachine records a heartbeat and which backend instance holds the socket.
//
// A narrow update rather than a full Save: a heartbeat arrives every few
// seconds per machine, and writing every column each time would overwrite a
// rename or a disable that landed in between.
//
// A beat writes its server, address and time together, so the row always names
// one connection and a raise never renews one by what was shown of another. A
// held connection's does so only where the row names no other server heard
// from since heardSince: its address is what the account's person is asked to
// confirm, and another's must not be replaced by it.
func (r *repository) TouchMachine(ctx context.Context, id int64, from string, since time.Time, held bool, at, heardSince time.Time, instanceID string) error {
	beat := map[string]any{"instance_id": instanceID, "connected_from": from, "connected_at": since.UTC(), "last_seen_at": at,
		// As a connect does, for the connection the row comes to name.
		"token_not_kept_at": gorm.Expr("CASE WHEN connected_at = ? THEN token_not_kept_at ELSE NULL END", since.UTC())}
	if held {
		// Left alone, last_seen_at too, or a copy keeps a silent machine online.
		const takes = "CASE WHEN instance_id IN ('', ?) OR last_seen_at IS NULL OR last_seen_at < ? THEN ? ELSE "
		beat = map[string]any{
			"instance_id":    gorm.Expr(takes+"instance_id END", instanceID, heardSince, instanceID),
			"connected_from": gorm.Expr(takes+"connected_from END", instanceID, heardSince, from),
			"connected_at":   gorm.Expr(takes+"connected_at END", instanceID, heardSince, since.UTC()),
			"last_seen_at":   gorm.Expr(takes+"last_seen_at END", instanceID, heardSince, at),
			// Kept where the row is left, and where it already names this one.
			"token_not_kept_at": gorm.Expr("CASE WHEN connected_at = ? OR NOT (instance_id IN ('', ?) OR last_seen_at IS NULL OR last_seen_at < ?) "+
				"THEN token_not_kept_at ELSE NULL END", since.UTC(), instanceID, heardSince),
		}
	}
	beat["contested_at"] = contestedElsewhere(instanceID, heardSince, at)
	res := r.conn(ctx).Model(&model.Machine{}).
		Where("id = ? AND enabled = ?", id, true).
		Updates(beat)
	return connectionResult(res)
}

// ReleaseMachine clears the instance pairing when a socket closes.
//
// Conditional on the row still naming the connection that closed, made at
// since: a slow disconnect must not clear what a reconnect wrote, to another
// instance or to this one, which would leave a connected machine unrouted or
// with no time it has been connected since.
func (r *repository) ReleaseMachine(ctx context.Context, id int64, instanceID string, since time.Time) error {
	return r.conn(ctx).Model(&model.Machine{}).
		Where("id = ? AND instance_id = ? AND connected_at = ?", id, instanceID, since.UTC()).
		Updates(map[string]any{"instance_id": "", "connected_at": nil}).Error
}

// CreateSession records a session the daemon is about to be asked to start,
// and runs the AgentStarting hooks. again is an agent started again after it
// ended, which, like a sign-in, runs none.
func (r *repository) CreateSession(ctx context.Context, s model.Session, again bool) (model.Session, error) {
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := ownedStill(tx, s.UserID, s.WorkspaceID); err != nil {
			return err
		}
		if err := stopping(tx, s.UserID); err != nil {
			return err
		}
		if err := tx.Create(&s).Error; err != nil || again || s.Kind == model.SessionKindACPLogin {
			return err
		}
		return Hooks().AgentStarting(tx, addon.AgentSession{ID: s.ID, UserID: s.UserID, WorkspaceID: s.WorkspaceID, MachineID: s.MachineID})
	})
	if err != nil {
		return model.Session{}, err
	}
	return s, nil
}

// A restart marks the session it replaces, in the columns a claim to start one
// again is in: restart_until, with no restart_at. The row stays as it is, and
// keeps its place, until the restart takes it or the mark runs out.

// MarkSessionRestarting marks a session as being restarted by holder until
// until, and says whether it did. One write, so of two callers one does: it
// must be its account's, starting or running, not ended, and under no mark
// that has yet to run out. stopAsked is what the caller read: the mark takes
// that earlier wish off, the restart being asked after it, and a stop asked
// since the read keeps the row from being marked.
func (r *repository) MarkSessionRestarting(ctx context.Context, id, userID int64, holder string, stopAsked bool, now, until time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.Session{}).
		Where("id = ? AND user_id = ? AND status IN ? AND stop_asked = ?", id, userID, []string{"starting", "running"}, stopAsked).
		Where("ended_at IS NULL AND restart_at IS NULL AND (restart_until IS NULL OR restart_until <= ?)", now).
		UpdateColumns(map[string]any{"restart_claim": holder, "restart_until": until, "stop_asked": false})
	// On Postgres at REPEATABLE READ, the one who came second is told so.
	if writtenMeanwhile(res.Error) {
		return false, nil
	}
	return res.RowsAffected == 1, res.Error
}

// holdEnded records that a session being restarted has ended, without ending
// its row, and says whether it was one: the place is the new agent's to take.
// One somebody asked to stop is not held.
func (r *repository) holdEnded(ctx context.Context, id, machineID int64, exitCode *int, endedAt time.Time) (bool, error) {
	// Ended, it is not an agent that does not answer, though its row stays.
	fields := map[string]any{"ended_at": endedAt.UTC(), "updated_at": time.Now(), "quiet_since": nil}
	if exitCode != nil {
		fields["exit_code"] = *exitCode
	}
	res := r.conn(ctx).Model(&model.Session{}).
		Where("id = ? AND machine_id = ? AND stop_asked = ? AND restart_at IS NULL AND restart_until > ?", id, machineID, false, time.Now().UTC()).
		Updates(fields)
	return res.RowsAffected == 1, res.Error
}

// ReplaceSession puts s where the ended session old was, which holder marked,
// and says whether it did: not once somebody asked old to stop, or its row is
// gone or another's. It runs no AgentStarting hook: the agent keeps its place,
// and no reader sees two rows of it, or none.
func (r *repository) ReplaceSession(ctx context.Context, old int64, holder string, s model.Session) (model.Session, bool, error) {
	var replaced bool
	var err error
	// Tried again when another write came between: the old one's end may be
	// reported while it is taken, and what the delete asks is then asked anew.
	for range 3 {
		replaced = false
		err = r.conn(ctx).Transaction(func(tx *gorm.DB) error {
			if err := stopping(tx, s.UserID); err != nil {
				return err
			}
			// Still ended under this mark, not yet run out, and in the workspace
			// the new one is made for.
			res := tx.Where("id = ? AND user_id = ? AND workspace_id = ? AND restart_claim = ? AND stop_asked = ? AND ended_at IS NOT NULL AND restart_at IS NULL AND restart_until > ?",
				old, s.UserID, s.WorkspaceID, holder, false, time.Now().UTC()).
				Delete(&model.Session{})
			if res.Error != nil || res.RowsAffected == 0 {
				return res.Error
			}
			replaced = true
			return tx.Create(&s).Error
		})
		if !writtenMeanwhile(err) {
			break
		}
	}
	if writtenMeanwhile(err) {
		return model.Session{}, false, nil
	}
	if err != nil || !replaced {
		return model.Session{}, false, err
	}
	return s, true, nil
}

// AbandonSessionRestart takes holder's mark off a session that was not
// restarted. One that has ended meanwhile goes with it.
func (r *repository) AbandonSessionRestart(ctx context.Context, id int64, holder string) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		// The mark first: a report of its end from here on ends it as any.
		res := tx.Model(&model.Session{}).Where("id = ? AND restart_claim = ? AND restart_at IS NULL", id, holder).
			UpdateColumns(map[string]any{"restart_claim": "", "restart_until": nil})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		return tx.Where("id = ? AND ended_at IS NOT NULL", id).Delete(&model.Session{}).Error
	})
}

// GetSession reads one session belonging to a user.
//
// Scoped by the query rather than by a check after it, so a session belonging
// to somebody else is simply not found — which is both the right answer and
// the one that says least.
func (r *repository) GetSession(ctx context.Context, id, userID int64) (model.Session, error) {
	var s model.Session
	if err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&s).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Session{}, ErrNotFound
		}
		return model.Session{}, err
	}
	return s, nil
}

// ListSessionsByMachine returns a machine's sessions, newest first.
func (r *repository) ListSessionsByMachine(ctx context.Context, machineID, userID int64) ([]model.Session, error) {
	var out []model.Session
	// An away session is left out: the page answers "what is running here",
	// and the machine has not said so for half an hour. A sign-in is the
	// dialog's that started it, and is no agent running here.
	err := r.conn(ctx).Where("machine_id = ? AND user_id = ? AND status <> ? AND kind <> ?", machineID, userID, "away", model.SessionKindACPLogin).
		Order("created_at DESC").Find(&out).Error
	return out, err
}

// WorkspaceNamesByID resolves a set of workspace ids to their names.
//
// One query for the whole set rather than one per session: a machine's list is
// mostly sessions for a handful of workspaces, and asking per row is how a
// page with ten sessions becomes eleven queries.
//
// Scoped to the user, like every other read here. A name is not a secret worth
// much, but a query that would return somebody else's is a query that will be
// reused somewhere it matters.
func (r *repository) WorkspaceNamesByID(ctx context.Context, ids []int64, userID int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   int64
		Name string
	}
	err := r.conn(ctx).Model(&model.Workspace{}).
		Select("id, name").
		Where("id IN ? AND user_id = ?", ids, userID).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, nil
}

// ActiveSessionForWorkspace finds a session that has not finished.
//
// Used to answer "does this workspace already have an agent?" from the
// database, which is the half of that question that survives a backend
// restart. The live socket answers the other half. A sign-in is no agent,
// and is left out.
func (r *repository) ActiveSessionForWorkspace(ctx context.Context, workspaceID, userID int64) (model.Session, error) {
	var s model.Session
	err := r.conn(ctx).
		Where("workspace_id = ? AND user_id = ? AND status IN ? AND kind <> ?", workspaceID, userID,
			[]string{"starting", "running"}, model.SessionKindACPLogin).
		Order("created_at DESC").First(&s).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Session{}, ErrNotFound
		}
		return model.Session{}, err
	}
	return s, nil
}

// ActiveSessionsForWorkspace lists every agent session of a workspace that
// has not finished, the newest first: a workspace may run one of each agent.
// A sign-in is left out, as in ActiveSessionForWorkspace.
func (r *repository) ActiveSessionsForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.Session, error) {
	var out []model.Session
	err := r.conn(ctx).
		Where("workspace_id = ? AND user_id = ? AND status IN ? AND kind <> ?", workspaceID, userID,
			[]string{"starting", "running"}, model.SessionKindACPLogin).
		Order("created_at DESC").Find(&out).Error
	return out, err
}

// RecordForkFolder records that a machine holds a fork's folder. Recording
// it again is a no-op.
func (r *repository) RecordForkFolder(ctx context.Context, workspaceID, machineID, userID int64) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ForkFolder{
		WorkspaceID: workspaceID, MachineID: machineID, UserID: userID, CreatedAt: time.Now(),
	}).Error
}

// ForkFolderMachines lists the machines holding a fork's folder: those
// recorded, and any whose session of it is still running, since a session
// reports its folder only once it is up.
func (r *repository) ForkFolderMachines(ctx context.Context, workspaceID, userID int64) ([]int64, error) {
	var recorded, running []int64
	if err := r.conn(ctx).Model(&model.ForkFolder{}).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Pluck("machine_id", &recorded).Error; err != nil {
		return nil, err
	}
	if err := r.conn(ctx).Model(&model.Session{}).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Distinct().Pluck("machine_id", &running).Error; err != nil {
		return nil, err
	}
	ids := append(recorded, running...)
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// RecordSessionActivity stores what a heartbeat said of each session's
// terminal, scoped to the machine that sent it.
func (r *repository) RecordSessionActivity(ctx context.Context, machineID int64, sessions []model.SessionActivity) error {
	for _, a := range sessions {
		var quietSince any
		if a.Quiet {
			// The first of an unbroken run is the one kept.
			quietSince = gorm.Expr("COALESCE(quiet_since, ?)", a.At)
			if a.Anew {
				quietSince = a.At
			}
		}
		err := r.conn(ctx).Model(&model.Session{}).
			Where("id = ? AND machine_id = ?", a.SessionID, machineID).
			Updates(map[string]any{
				"last_output_at":  a.LastOutputAt,
				"usage_limited":   a.UsageLimited,
				"usage_resets_at": a.UsageResetsAt,
				"quiet_since":     quietSince,
				"heard_at":        a.At,
			}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

// ListOngoingAgentTasks is the ongoing tasks of the agent's in the given
// workspaces, each with the agent it names, the one updated last first.
func (r *repository) ListOngoingAgentTasks(ctx context.Context, userID int64, workspaceIDs []int64) ([]model.Task, error) {
	var out []model.Task
	err := r.conn(ctx).Model(&model.Task{}).Select("id, workspace_id, agent_id").
		Where("user_id = ? AND workspace_id IN ? AND status = ? AND assignee = ?", userID, workspaceIDs, "ongoing", "agent").
		Order("updated_at DESC, id DESC").Find(&out).Error
	return out, err
}

// TasksAwaitingAPerson is those of the given tasks with a request still to be
// answered: their agent waits for us then.
func (r *repository) TasksAwaitingAPerson(ctx context.Context, userID int64, taskIDs []int64) ([]int64, error) {
	db := r.conn(ctx)
	mine := db.Model(&model.Task{}).Select("id").Where("user_id = ? AND id IN ?", userID, taskIDs)
	var out []int64
	err := r.conn(ctx).Model(&model.Message{}).Where("task_id IN (?)", mine).Where(pendingRequestClause(db)).
		Distinct().Pluck("task_id", &out).Error
	return out, err
}

// RecordSessionOptions keeps the model or effort last asked of a running
// session's agent; a blank one is left as it was.
func (r *repository) RecordSessionOptions(ctx context.Context, id, userID int64, modelID, effort string) error {
	fields := map[string]any{"updated_at": time.Now()}
	if modelID != "" {
		fields["model"] = modelID
	}
	if effort != "" {
		fields["effort"] = effort
	}
	return r.conn(ctx).Model(&model.Session{}).Where("id = ? AND user_id = ?", id, userID).Updates(fields).Error
}

// RecordSessionAsking keeps whether a session's agent has a question waiting,
// as the machine running it said, and answers the session and whether that
// changed it: agentrqd says it again on each connection.
func (r *repository) RecordSessionAsking(ctx context.Context, id, machineID int64, asking bool) (model.Session, bool, error) {
	var s model.Session
	q := r.conn(ctx).Model(&model.Session{}).Where("id = ? AND machine_id = ? AND asking <> ?", id, machineID, asking)
	res := q.Update("asking", asking)
	if res.Error != nil {
		return s, false, res.Error
	}
	err := r.conn(ctx).Where("id = ? AND machine_id = ?", id, machineID).First(&s).Error
	return s, res.RowsAffected > 0, err
}

// ListLiveSessionsByUser returns the agent sessions still starting or running
// on any of a user's machines: a sign-in is none.
func (r *repository) ListLiveSessionsByUser(ctx context.Context, userID int64) ([]model.Session, error) {
	var out []model.Session
	err := r.conn(ctx).Where("user_id = ? AND status IN ? AND kind <> ?", userID, []string{"starting", "running"}, model.SessionKindACPLogin).
		Order("created_at DESC").Find(&out).Error
	return out, err
}

// LatestOngoingAgentTasks maps each of a user's workspaces with an ongoing
// task assigned to its agent to the one updated last.
func (r *repository) LatestOngoingAgentTasks(ctx context.Context, userID int64) (map[int64]int64, error) {
	var rows []struct {
		ID          int64
		WorkspaceID int64
	}
	err := r.conn(ctx).Model(&model.Task{}).Select("id, workspace_id").
		Where("user_id = ? AND status = ? AND assignee = ?", userID, "ongoing", "agent").
		Order("updated_at DESC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, row := range rows {
		if _, ok := out[row.WorkspaceID]; !ok {
			out[row.WorkspaceID] = row.ID
		}
	}
	return out, nil
}

// UpdateSessionState records what the daemon reported.
//
// A narrow update rather than a full save: state reports arrive while a person
// may be renaming things, and writing every column would overwrite whatever
// landed in between.
//
// Scoped to the machine that reports it, so a daemon can only ever change its
// own sessions. An away session takes only an end: making it live again is
// ResumeSession's, after the server's own checks, never a daemon's report.
//
// The end of one being restarted leaves its status as it was, so it goes on
// filling its place until the restart takes it.
func (r *repository) UpdateSessionState(ctx context.Context, id, machineID int64, status string, exitCode *int, endedAt *time.Time, restored bool) error {
	terminal := slices.Contains([]string{"exited", "killed", "failed"}, status)
	if terminal && endedAt != nil {
		if held, err := r.holdEnded(ctx, id, machineID, exitCode, *endedAt); held || err != nil {
			return err
		}
	}
	fields := map[string]any{"status": status, "updated_at": time.Now()}
	if exitCode != nil {
		fields["exit_code"] = *exitCode
	}
	if endedAt != nil {
		fields["ended_at"] = *endedAt
	}
	// Set, never cleared. A restored session goes on to report running and
	// then exiting like any other, and those later reports say nothing about
	// how it started — writing false would erase the one fact that explains
	// why somebody's scrollback is empty.
	if restored {
		fields["restored"] = true
	}
	q := r.conn(ctx).Model(&model.Session{}).Where("id = ? AND machine_id = ?", id, machineID)
	if !terminal {
		q = q.Where("status <> ?", "away")
	}
	return q.Updates(fields).Error
}

// RecordMachineVersion stores what a daemon says it is running, and clears an
// offer it has caught up with.
//
// Called from the hello, which is the only message that says what version is
// actually running. Without it a machine that has just updated keeps showing
// the version it replaced and an offer it has already taken.
func (r *repository) RecordMachineVersion(ctx context.Context, id int64, version string) error {
	if version == "" {
		return nil
	}
	return r.conn(ctx).Model(&model.Session{}).Session(&gorm.Session{}).
		Table("machines").
		Where("id = ?", id).
		Updates(map[string]any{
			"version": version,
			// Cleared only when it is the version now running: a machine that
			// is still behind must keep showing what it could update to.
			"available_version": gorm.Expr("CASE WHEN available_version = ? THEN '' ELSE available_version END", version),
		}).Error
}

// RecordMachineMetrics stores the latest snapshot and nothing historical.
//
// Latest only, deliberately: writing every heartbeat to a table would grow
// forever to power a widget nobody has asked for. If a graph is wanted later,
// a bounded in-memory ring is the right trade — it empties on restart, which
// is fine for something that is only ever about right now.
//
// A narrow update for the same reason TouchMachine is one: these arrive every
// few seconds, and writing every column would overwrite a rename or a disable
// that landed in between.
func (r *repository) RecordMachineMetrics(ctx context.Context, m model.Machine) error {
	return r.conn(ctx).Model(&model.Machine{}).
		Where("id = ?", m.ID).
		Updates(map[string]any{
			"mem_total":         m.MemTotal,
			"mem_available":     m.MemAvailable,
			"cpu_percent":       m.CPUPercent,
			"load_avg":          m.LoadAvg,
			"uptime_sec":        m.UptimeSec,
			"disks":             m.Disks,
			"metrics_at":        m.MetricsAt,
			"daemon_limit":      m.DaemonLimit,
			"daemon_limit_from": m.DaemonLimitFrom,
		}).Error
}

// DeleteFinishedSession removes a session that has ended.
//
// A session row is operational state — "what is running here" — rather than a
// record of what happened, and the record is the audit log. Keeping the rows
// turns the machine page into a list of everything that has ever run and the
// table into one that grows forever.
//
// Scoped to a terminal status so a live session can never be deleted by a
// mistimed report.
func (r *repository) DeleteFinishedSession(ctx context.Context, id int64) error {
	return r.conn(ctx).
		Where("id = ? AND status IN ?", id, []string{"exited", "killed", "failed"}).
		Delete(&model.Session{}).Error
}

// DeleteFinishedSessions removes every session that has ended, and says how
// many it removed.
//
// A session is deleted as it ends, but only on a best-effort basis, so this
// catches the rows whose delete failed, and those written before sessions
// were deleted at all.
func (r *repository) DeleteFinishedSessions(ctx context.Context) (int64, error) {
	// And the ended ones whose restart never took their place: a server that
	// stopped in the middle of one.
	res := r.conn(ctx).
		Where("status IN ? OR (restart_at IS NULL AND ended_at IS NOT NULL AND restart_until <= ?)",
			[]string{"exited", "killed", "failed"}, time.Now().UTC()).
		Delete(&model.Session{})
	return res.RowsAffected, res.Error
}

// ReconcileSessions ends the sessions a machine is no longer running.
//
// The daemon says what it is supervising; anything this machine still has
// marked live or away and the daemon did not name has ended without anybody
// being told — most often because the daemon restarted. Left alone, those
// rows sit as "running" forever and block the workspace's next launch.
//
// A session still starting since startedAfter is kept: the heartbeat may have
// been sent before the daemon heard of it.
//
// One kept for its agent to be started again stays.
//
// Scoped to one machine, so a daemon can only ever correct its own rows.
func (r *repository) ReconcileSessions(ctx context.Context, machineID int64, running []int64, startedAfter time.Time) error {
	now := time.Now().UTC()
	unnamed := func() *gorm.DB {
		q := r.conn(ctx).Model(&model.Session{}).
			Where("machine_id = ? AND status IN ? AND restart_at IS NULL", machineID, []string{"starting", "running", "away"}).
			Where("NOT (status = ? AND created_at > ?)", "starting", startedAfter)
		if len(running) > 0 {
			q = q.Where("id NOT IN ?", running)
		}
		return q
	}
	// One being restarted has ended, though its report was lost: kept for the
	// restart to take, as one reported is.
	err := unnamed().Where("stop_asked = ? AND ended_at IS NULL AND restart_until > ?", false, now).
		Updates(map[string]any{"ended_at": now, "updated_at": time.Now(), "quiet_since": nil}).Error
	if err != nil {
		return err
	}
	// Deleted rather than marked exited, for the same reason a session is
	// removed when it ends: these are rows for agents that are definitely not
	// running, on a page whose question is "what is running here".
	return unnamed().Where("stop_asked = ? OR restart_until IS NULL OR restart_until <= ?", true, now).
		Delete(&model.Session{}).Error
}

// SessionsOnMachine reads the sessions among ids that belong to a machine.
// One query for a whole heartbeat.
func (r *repository) SessionsOnMachine(ctx context.Context, machineID int64, ids []int64) ([]model.Session, error) {
	var out []model.Session
	if len(ids) == 0 {
		return out, nil
	}
	err := r.conn(ctx).Where("machine_id = ? AND id IN ?", machineID, ids).Find(&out).Error
	return out, err
}

// StaleSessions are a machine's agents whose token is signed with another
// secret than tokenKey's: the live ones, and those that have ended since since
// and have yet to be started again. One with no key, or with a key made under
// another encryption key (the first 8 characters), is left out: nobody knows.
func (r *repository) StaleSessions(ctx context.Context, machineID, userID int64, tokenKey string, since time.Time) ([]model.Session, error) {
	var out []model.Session
	err := r.conn(ctx).Where("machine_id = ? AND user_id = ? AND kind <> ?", machineID, userID, model.SessionKindACPLogin).
		Where("restart_at > ? OR (status IN ? AND token_key <> '' AND token_key <> ? AND substr(token_key, 1, 8) = substr(?, 1, 8))",
			since, []string{"starting", "running"}, tokenKey, tokenKey).
		Order("id").Find(&out).Error
	return out, err
}

// KeepSessionForRestart ends a session and keeps its row until its agent has
// been started again. The first time it is kept stands.
func (r *repository) KeepSessionForRestart(ctx context.Context, id, machineID int64, exitCode *int, endedAt time.Time, restored bool) error {
	// One a person is restarting is that restart's to start.
	if held, err := r.holdEnded(ctx, id, machineID, exitCode, endedAt); held || err != nil {
		return err
	}
	fields := map[string]any{"status": "away", "ended_at": endedAt, "updated_at": time.Now(),
		// A person may have asked for the stop since the row was read.
		"restart_at": gorm.Expr("CASE WHEN stop_asked THEN NULL ELSE COALESCE(restart_at, ?) END", endedAt)}
	if exitCode != nil {
		fields["exit_code"] = *exitCode
	}
	if restored {
		fields["restored"] = true
	}
	return r.conn(ctx).Model(&model.Session{}).Where("id = ? AND machine_id = ?", id, machineID).Updates(fields).Error
}

// RestartingSessions are a workspace's agents waiting to be started again.
func (r *repository) RestartingSessions(ctx context.Context, workspaceID, userID int64) ([]model.Session, error) {
	var out []model.Session
	err := r.conn(ctx).Where("workspace_id = ? AND user_id = ? AND restart_at IS NOT NULL", workspaceID, userID).Find(&out).Error
	return out, err
}

// ClaimRestart takes, or keeps, the starting of a session's agent until until,
// and says whether holder has it. One statement, so of several instances one
// gets it. It has none once the row is gone.
func (r *repository) ClaimRestart(ctx context.Context, id int64, holder string, now, until time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.Session{}).
		Where("id = ? AND restart_at IS NOT NULL AND stop_asked = ? AND (restart_claim = ? OR restart_until IS NULL OR restart_until < ?)", id, false, holder, now).
		UpdateColumns(map[string]any{"restart_claim": holder, "restart_until": until})
	return res.RowsAffected == 1, res.Error
}

// ReleaseRestart lets anyone claim at once what holder had.
func (r *repository) ReleaseRestart(ctx context.Context, id int64, holder string) error {
	return r.conn(ctx).Model(&model.Session{}).Where("id = ? AND restart_claim = ?", id, holder).
		UpdateColumns(map[string]any{"restart_claim": "", "restart_until": nil}).Error
}

// DeleteSessionStartedAgain forgets a session kept for its agent to be started
// again.
func (r *repository) DeleteSessionStartedAgain(ctx context.Context, id int64) error {
	return r.conn(ctx).Where("id = ? AND restart_at IS NOT NULL", id).Delete(&model.Session{}).Error
}

// FillSessionTokenKeys gives the key of the secret stored now to the sessions
// from before it was kept, to those an older release launched since, and to
// those whose key was made under another encryption key: changing that one
// replaces no secret. otherKey is that same secret's key under the encryption
// key the server can also read with, blank without one: a session with another
// key made under it holds a former secret, and stays stale.
func (r *repository) FillSessionTokenKeys(ctx context.Context, tokenKey, otherKey string) error {
	if otherKey != "" {
		// Its first 8 characters become tokenKey's, which it is compared by. The
		// rest is no secret's under this encryption key. A fingerprint is 24
		// characters, and what may follow it is the account's number.
		err := r.conn(ctx).Model(&model.Session{}).
			Where("substr(token_key, 1, 8) = substr(?, 1, 8) AND substr(token_key, 1, 24) <> ?", otherKey, otherKey).
			UpdateColumn("token_key", gorm.Expr("substr(?, 1, 8) || substr(token_key, 9)", tokenKey)).Error
		if err != nil {
			return err
		}
	}
	return r.conn(ctx).Model(&model.Session{}).
		Where("token_key = '' OR token_key IS NULL OR substr(token_key, 1, 8) <> substr(?, 1, 8)", tokenKey).
		UpdateColumn("token_key", gorm.Expr("? || COALESCE(substr(token_key, 25), '')", tokenKey)).Error
}

// RecordStopAsked marks a session its owner asked to stop, and drops a
// restart still to make.
func (r *repository) RecordStopAsked(ctx context.Context, id, userID int64) error {
	return r.conn(ctx).Model(&model.Session{}).Where("id = ? AND user_id = ?", id, userID).
		UpdateColumns(map[string]any{"stop_asked": true, "restart_at": nil}).Error
}

// ResumeSession makes an away session of a machine running again, and says
// whether it did. Only an away row moves, so two heartbeats cannot both
// resume one.
func (r *repository) ResumeSession(ctx context.Context, id, machineID int64) (bool, error) {
	res := r.conn(ctx).Model(&model.Session{}).
		Where("id = ? AND machine_id = ? AND status = ? AND restart_at IS NULL", id, machineID, "away").
		Updates(map[string]any{"status": "running", "updated_at": time.Now()})
	return res.RowsAffected == 1, res.Error
}

// MarkStaleSessionsAway marks away the live sessions of every machine not
// heard from since seenBefore, or deleted, and says how many it marked.
//
// Nothing else frees their workspaces: the daemon that would report or
// reconcile them is gone, and a kill cannot reach it. Marked rather than
// deleted, so the server still knows them if the machine wakes.
func (r *repository) MarkStaleSessionsAway(ctx context.Context, seenBefore time.Time) (int64, error) {
	seen := r.conn(ctx).Model(&model.Machine{}).Select("id").
		Where("last_seen_at >= ?", seenBefore)
	res := r.conn(ctx).Model(&model.Session{}).
		Where("status IN ? AND machine_id NOT IN (?)", []string{"starting", "running"}, seen).
		Updates(map[string]any{"status": "away", "updated_at": time.Now()})
	return res.RowsAffected, res.Error
}

// DeleteExpiredAwaySessions deletes the away sessions marked before
// awayBefore, or whose machine is gone, and says how many it deleted. A
// machine waking after that has its agents stopped.
func (r *repository) DeleteExpiredAwaySessions(ctx context.Context, awayBefore time.Time) (int64, error) {
	machines := r.conn(ctx).Model(&model.Machine{}).Select("id")
	res := r.conn(ctx).
		Where("status = ? AND (updated_at < ? OR machine_id NOT IN (?))", "away", awayBefore, machines).
		Delete(&model.Session{})
	return res.RowsAffected, res.Error
}

// CountLiveSessionsByUser counts the agent sessions still running, per
// machine. A sign-in is none: it neither fills a machine's limit nor counts
// against the license.
//
// One query for every machine rather than one per machine: the list page shows
// a count beside each row, and doing this in a loop is how a page with twenty
// machines becomes twenty-one queries.
func (r *repository) CountLiveSessionsByUser(ctx context.Context, userID int64) (map[int64]int, error) {
	var rows []struct {
		MachineID int64
		N         int
	}
	err := r.conn(ctx).Model(&model.Session{}).
		Select("machine_id, count(*) as n").
		Where("user_id = ? AND status IN ? AND kind <> ?", userID, []string{"starting", "running"}, model.SessionKindACPLogin).
		Group("machine_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(rows))
	for _, row := range rows {
		out[row.MachineID] = row.N
	}
	return out, nil
}

// RecordAvailableVersion stores a release a daemon has found, or clears it.
//
// A narrow update, like the other daemon-driven writes: these arrive while a
// person may be renaming or disabling the machine, and writing every column
// would overwrite whatever landed in between.
func (r *repository) RecordAvailableVersion(ctx context.Context, id int64, version string) error {
	return r.conn(ctx).Model(&model.Machine{}).
		Where("id = ?", id).
		Update("available_version", version).Error
}
