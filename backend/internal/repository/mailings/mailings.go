// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mailings keeps the emails an admin writes to the accounts: the
// mailing, a row for each account's email, and the pace they go at. Every
// instance sends from it, so a row is claimed before its email goes out, and
// the time that counts is the database's.
package mailings

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

const (
	// DefaultPerMinute is the pace until an admin sets another: what a small
	// mail server takes without complaint.
	DefaultPerMinute = 10
	// pageSize is how many accounts a start reads and writes at a time.
	pageSize = 500
	// claimTries bounds the rows a claim tries where other instances take
	// them first.
	claimTries = 5
	// _pace is the one row of the pace.
	_pace = 1
)

const (
	_postgresNow = "SELECT CAST(EXTRACT(EPOCH FROM clock_timestamp()) * 1000000 AS BIGINT)"
	_sqliteNow   = "SELECT CAST((julianday('now') - 2440587.5) * 86400000000 AS INTEGER)"
)

// Repository reads and writes the mailings.
type Repository interface {
	// Draft saves a mailing whose test went out, dropping the admin's earlier
	// drafts.
	Draft(ctx context.Context, m model.Mailing) error
	// Get is a mailing, a draft too.
	Get(ctx context.Context, id int64) (model.Mailing, error)
	// Recipients is how many accounts a service email started now would go
	// to, and Subscribers how many news would.
	Recipients(ctx context.Context) (int64, error)
	Subscribers(ctx context.Context) (int64, error)
	// EachName calls f with the full name, "" for none, of every account a
	// mailing of kind started now would go to.
	EachName(ctx context.Context, kind string, f func(name string)) error
	// NameAt is the full name of the account with this email address, in any
	// case; ErrNotFound where there is none.
	NameAt(ctx context.Context, email string) (string, error)
	// WantsNews is whether the account says yes to news now.
	WantsNews(ctx context.Context, userID int64) (bool, error)
	// EndNews takes the account's yes back; ended is false where it had none.
	EndNews(ctx context.Context, userID int64) (ended bool, err error)
	// Start writes a row for every account the draft's kind goes to and marks
	// the admin's draft started, once: ErrNotFound, ErrStarted or ErrNobody.
	Start(ctx context.Context, id, adminID int64) (model.Mailing, error)
	// Stop ends a started mailing's sending: its open rows stay unsent.
	Stop(ctx context.Context, id int64) error
	// List is the latest started mailings, newest first. A claimed row older
	// than unclearAfter with no outcome counts as unsure.
	List(ctx context.Context, limit int, unclearAfter time.Duration) ([]model.MailingCounts, error)

	// PerMinute is the pace, and SetPerMinute sets it.
	PerMinute(ctx context.Context) (int, error)
	SetPerMinute(ctx context.Context, n int) error
	// Due is whether a row waits to be sent now. A mailing with none left to
	// send, one claimed within unclearAfter still counting, is marked done.
	Due(ctx context.Context, unclearAfter time.Duration) (bool, error)
	// TakeSlot takes the pace's next email, one instance's alone. Where it is
	// not due yet, wait is how long until it is.
	TakeSlot(ctx context.Context) (ok bool, wait time.Duration, err error)
	// Pause takes no slot for d, or for longer where the pace says so.
	Pause(ctx context.Context, d time.Duration) error

	// Claim claims a due row for this instance, nil when there is none.
	Claim(ctx context.Context) (*model.MailingClaim, error)
	// Recipient is the account's email address and full name now; ErrNotFound
	// for one deleted.
	Recipient(ctx context.Context, userID int64) (email, name string, err error)
	// Finish writes what became of a claimed row, and its counts as c has
	// them. An open one is claimed again after delay.
	Finish(ctx context.Context, c model.MailingClaim, state string, delay time.Duration) error
	// Drop removes a claimed row, of an account that is gone.
	Drop(ctx context.Context, c model.MailingClaim) error
}

type repository struct {
	db       dbconn.DBConn
	accounts func() addon.Accounts
}

// New returns the repository on db, reading the accounts from accounts.
func New(db dbconn.DBConn, accounts func() addon.Accounts) Repository {
	return &repository{db: db, accounts: accounts}
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(ctx)
}

// now is the database's time in microseconds.
func now(db *gorm.DB) (int64, error) {
	query := _sqliteNow
	if db.Dialector.Name() == "postgres" {
		query = _postgresNow
	}
	var at int64
	err := db.Raw(query).Scan(&at).Error
	return at, err
}

func (r *repository) Draft(ctx context.Context, m model.Mailing) error {
	m.CreatedAt = time.Now().UTC()
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("admin_id = ? AND started_at IS NULL", m.AdminID).Delete(&model.Mailing{}).Error; err != nil {
			return err
		}
		return tx.Create(&m).Error
	})
}

func get(db *gorm.DB, id int64) (model.Mailing, error) {
	var m model.Mailing
	err := db.Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, ErrNotFound
	}
	return m, err
}

func (r *repository) Get(ctx context.Context, id int64) (model.Mailing, error) {
	return get(r.conn(ctx), id)
}

func (r *repository) Recipients(ctx context.Context) (int64, error) {
	return r.accounts().Count(r.conn(ctx))
}

// subscribed is the rows of the accounts that say yes to news.
func subscribed(db *gorm.DB) *gorm.DB {
	return db.Model(&model.AccountSetting{}).Where("name = ? AND value LIKE ?", model.NewsSettings, "%"+model.NewsWanted+"%")
}

func (r *repository) Subscribers(ctx context.Context) (int64, error) {
	var n int64
	err := subscribed(r.conn(ctx)).Count(&n).Error
	return n, err
}

func (r *repository) WantsNews(ctx context.Context, userID int64) (bool, error) {
	var n int64
	err := subscribed(r.conn(ctx)).Where("user_id = ?", userID).Count(&n).Error
	return n > 0, err
}

// EndNews only ever changes a row that is there: none is written for an
// account that never said yes, or is deleted.
func (r *repository) EndNews(ctx context.Context, userID int64) (bool, error) {
	ended := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []model.AccountSetting
		if err := subscribed(tx).Where("user_id = ?", userID).Find(&rows).Error; err != nil || len(rows) == 0 {
			return err
		}
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(rows[0].Value), &fields); err != nil {
			return err
		}
		fields["news"] = "off"
		value, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		ended = true
		return tx.Model(&model.AccountSetting{}).Where("user_id = ? AND name = ?", userID, model.NewsSettings).
			UpdateColumns(map[string]any{"value": string(value), "updated_at": time.Now()}).Error
	})
	return ended && err == nil, err
}

// recipients are the ids of up to pageSize accounts above after that a mailing
// of kind goes to, ascending.
func (r *repository) recipients(tx *gorm.DB, kind string, after int64) ([]int64, error) {
	if kind != model.MailingNews {
		return r.accounts().IDs(tx, after, pageSize)
	}
	var ids []int64
	err := subscribed(tx).Where("user_id > ?", after).Order("user_id").Limit(pageSize).Pluck("user_id", &ids).Error
	return ids, err
}

func (r *repository) Start(ctx context.Context, id, adminID int64) (model.Mailing, error) {
	var m model.Mailing
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		// Marked first: of two starts at once, the second waits here and then
		// finds it started.
		marked := tx.Model(&model.Mailing{}).Where("id = ? AND admin_id = ? AND started_at IS NULL", id, adminID).
			UpdateColumn("started_at", time.Now().UTC())
		if marked.Error != nil {
			return marked.Error
		}
		if marked.RowsAffected == 0 {
			if found, err := get(tx, id); err != nil {
				return err
			} else if found.AdminID != adminID {
				return ErrNotFound
			}
			return ErrStarted
		}
		// Returned with ErrNobody too, which says nothing without the kind.
		var err error
		if m, err = get(tx, id); err != nil {
			return err
		}
		var total, after int64
		for {
			ids, err := r.recipients(tx, m.Kind, after)
			if err != nil {
				return err
			}
			if len(ids) > 0 {
				rows := make([]model.MailingDelivery, len(ids))
				for i, userID := range ids {
					rows[i] = model.MailingDelivery{MailingID: id, UserID: userID, State: model.DeliveryOpen}
				}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error; err != nil {
					return err
				}
				total += int64(len(ids))
				after = ids[len(ids)-1]
			}
			if len(ids) < pageSize {
				break
			}
		}
		if total == 0 {
			return ErrNobody
		}
		if err := tx.Model(&model.Mailing{}).Where("id = ?", id).UpdateColumn("recipients", total).Error; err != nil {
			return err
		}
		m, err = get(tx, id)
		return err
	})
	return m, err
}

func (r *repository) Stop(ctx context.Context, id int64) error {
	db := r.conn(ctx)
	stopped := db.Model(&model.Mailing{}).Where("id = ? AND started_at IS NOT NULL AND stopped_at IS NULL", id).
		UpdateColumn("stopped_at", time.Now().UTC())
	if stopped.Error != nil || stopped.RowsAffected > 0 {
		return stopped.Error
	}
	m, err := get(db, id)
	if err == nil && m.StartedAt == nil {
		return ErrNotFound
	}
	return err
}

func (r *repository) List(ctx context.Context, limit int, unclearAfter time.Duration) ([]model.MailingCounts, error) {
	db := r.conn(ctx)
	var mailings []model.Mailing
	if err := db.Where("started_at IS NOT NULL").Order("started_at DESC, id DESC").Limit(limit).Find(&mailings).Error; err != nil || len(mailings) == 0 {
		return nil, err
	}
	at, err := now(db)
	if err != nil {
		return nil, err
	}
	out := make([]model.MailingCounts, len(mailings))
	byID := make(map[int64]*model.MailingCounts, len(mailings))
	ids := make([]int64, len(mailings))
	for i, m := range mailings {
		out[i].Mailing, ids[i], byID[m.ID] = m, m.ID, &out[i]
	}
	var states []struct {
		MailingID int64
		State     string
		N, Stale  int64
	}
	if err := db.Model(&model.MailingDelivery{}).
		Select("mailing_id, state, COUNT(*) AS n, SUM(CASE WHEN claimed_at < ? THEN 1 ELSE 0 END) AS stale", at-unclearAfter.Microseconds()).
		Where("mailing_id IN ?", ids).Group("mailing_id, state").Scan(&states).Error; err != nil {
		return nil, err
	}
	for _, s := range states {
		c := byID[s.MailingID]
		switch s.State {
		case model.DeliverySent:
			c.Sent += s.N
		case model.DeliveryFailed:
			c.Failed += s.N
		case model.DeliveryUnsure:
			c.Unsure += s.N
		case model.DeliverySending:
			c.Unsure += s.Stale
			c.Sending += s.N - s.Stale
		default:
			c.Open += s.N
		}
	}
	return out, nil
}

// pace is the one row of the pace, made where there is none.
func pace(db *gorm.DB) (model.MailingPace, error) {
	var rows []model.MailingPace
	if err := db.Where("id = ?", _pace).Find(&rows).Error; err != nil {
		return model.MailingPace{}, err
	}
	if len(rows) > 0 {
		return rows[0], nil
	}
	p := model.MailingPace{ID: _pace, PerMinute: DefaultPerMinute}
	return p, db.Clauses(clause.OnConflict{DoNothing: true}).Create(&p).Error
}

func (r *repository) PerMinute(ctx context.Context) (int, error) {
	p, err := pace(r.conn(ctx))
	return p.PerMinute, err
}

func (r *repository) SetPerMinute(ctx context.Context, n int) error {
	db := r.conn(ctx)
	if _, err := pace(db); err != nil {
		return err
	}
	return db.Model(&model.MailingPace{}).Where("id = ?", _pace).UpdateColumn("per_minute", n).Error
}

// running is the mailings started, not stopped and not done.
func running(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{NewDB: true}).Model(&model.Mailing{}).
		Where("started_at IS NOT NULL AND stopped_at IS NULL AND done_at IS NULL")
}

// due is the open rows of mailing id whose time has come.
func due(db *gorm.DB, id, at int64) *gorm.DB {
	return db.Model(&model.MailingDelivery{}).
		Where("state = ? AND mailing_id = ? AND not_before <= ?", model.DeliveryOpen, id, at)
}

// next is the row to claim next, nil when none is due: the oldest running
// mailing's, those never tried first. Each mailing is asked alone, so the index
// answers however many rows the others hold.
func next(db *gorm.DB, at int64) (*model.MailingDelivery, error) {
	var ids []int64
	if err := running(db).Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		var rows []model.MailingDelivery
		if err := due(db, id, at).Order("not_before, user_id").Limit(1).Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			return &rows[0], nil
		}
	}
	return nil, nil
}

func (r *repository) Due(ctx context.Context, unclearAfter time.Duration) (bool, error) {
	db := r.conn(ctx)
	at, err := now(db)
	if err != nil {
		return false, err
	}
	var ids []int64
	if err := running(db).Order("id").Pluck("id", &ids).Error; err != nil {
		return false, err
	}
	for _, id := range ids {
		var rows []int64
		if err := due(db, id, at).Limit(1).Pluck("user_id", &rows).Error; err != nil || len(rows) > 0 {
			return err == nil, err
		}
		if err := markDone(db, id, at-unclearAfter.Microseconds()); err != nil {
			return false, err
		}
	}
	return false, nil
}

// markDone marks mailing id done where nothing of it will be sent again: no row
// waits, and none was claimed since then.
func markDone(db *gorm.DB, id, since int64) error {
	var left []int64
	if err := db.Model(&model.MailingDelivery{}).
		Where("state IN ? AND mailing_id = ?", []string{model.DeliveryOpen, model.DeliverySending}, id).
		Where("state = ? OR claimed_at >= ?", model.DeliveryOpen, since).
		Limit(1).Pluck("user_id", &left).Error; err != nil || len(left) > 0 {
		return err
	}
	// Looked at again in the write: a late claimer may have put one back.
	open := db.Session(&gorm.Session{NewDB: true}).Model(&model.MailingDelivery{}).Select("user_id").
		Where("state = ? AND mailing_id = ?", model.DeliveryOpen, id)
	return db.Model(&model.Mailing{}).Where("id = ? AND NOT EXISTS (?)", id, open).UpdateColumn("done_at", time.Now().UTC()).Error
}

func (r *repository) TakeSlot(ctx context.Context) (bool, time.Duration, error) {
	db := r.conn(ctx)
	p, err := pace(db)
	if err != nil {
		return false, 0, err
	}
	at, err := now(db)
	if err != nil {
		return false, 0, err
	}
	every := time.Minute / time.Duration(max(p.PerMinute, 1))
	// Only a row still due is taken: of two instances, one.
	took := db.Model(&model.MailingPace{}).Where("id = ? AND next_at <= ?", _pace, at).
		UpdateColumn("next_at", at+every.Microseconds())
	if took.Error != nil || took.RowsAffected > 0 {
		return took.Error == nil, 0, took.Error
	}
	if p.NextAt <= at {
		return false, every, nil // taken since it was read
	}
	return false, time.Duration(p.NextAt-at) * time.Microsecond, nil
}

func (r *repository) Pause(ctx context.Context, d time.Duration) error {
	db := r.conn(ctx)
	if _, err := pace(db); err != nil {
		return err
	}
	at, err := now(db)
	if err != nil {
		return err
	}
	until := at + d.Microseconds()
	return db.Model(&model.MailingPace{}).Where("id = ? AND next_at < ?", _pace, until).UpdateColumn("next_at", until).Error
}

func (r *repository) Claim(ctx context.Context) (*model.MailingClaim, error) {
	db := r.conn(ctx)
	for range claimTries {
		at, err := now(db)
		if err != nil {
			return nil, err
		}
		row, err := next(db, at)
		if err != nil || row == nil {
			return nil, err
		}
		// Only a row still open, of a mailing still running, is taken.
		claimed := due(db, row.MailingID, at).
			Where("user_id = ? AND mailing_id IN (?)", row.UserID, running(db).Select("id")).
			UpdateColumns(map[string]any{"state": model.DeliverySending, "claimed_at": at})
		if claimed.Error != nil {
			return nil, claimed.Error
		}
		if claimed.RowsAffected == 1 {
			return &model.MailingClaim{MailingID: row.MailingID, UserID: row.UserID, Tries: row.Tries, Held: row.Held}, nil
		}
	}
	return nil, nil
}

func (r *repository) Recipient(ctx context.Context, userID int64) (string, string, error) {
	a, err := r.accounts().Get(r.conn(ctx), userID)
	if errors.Is(err, addon.ErrNotFound) {
		return "", "", ErrNotFound
	}
	return a.Email, a.Name, err
}

func (r *repository) NameAt(ctx context.Context, email string) (string, error) {
	a, err := r.accounts().ByEmailFold(r.conn(ctx), email)
	if errors.Is(err, addon.ErrNotFound) {
		return "", ErrNotFound
	}
	return a.Name, err
}

func (r *repository) EachName(ctx context.Context, kind string, f func(name string)) error {
	db := r.conn(ctx)
	for after := int64(0); ; {
		ids, err := r.recipients(db, kind, after)
		if err != nil || len(ids) == 0 {
			return err
		}
		accounts, err := r.accounts().List(db, ids)
		if err != nil {
			return err
		}
		for _, a := range accounts {
			f(a.Name)
		}
		if len(ids) < pageSize {
			return nil
		}
		after = ids[len(ids)-1]
	}
}

// claimed is c's row, while it is this claim's.
func claimed(db *gorm.DB, c model.MailingClaim) *gorm.DB {
	return db.Model(&model.MailingDelivery{}).
		Where("mailing_id = ? AND user_id = ? AND state = ?", c.MailingID, c.UserID, model.DeliverySending)
}

func (r *repository) Finish(ctx context.Context, c model.MailingClaim, state string, delay time.Duration) error {
	db := r.conn(ctx)
	at, err := now(db)
	if err != nil {
		return err
	}
	if err := claimed(db, c).UpdateColumns(map[string]any{
		"state": state, "tries": c.Tries, "held": c.Held, "not_before": at + delay.Microseconds(),
	}).Error; err != nil || state != model.DeliveryOpen {
		return err
	}
	// Marked done while this one was claimed too long: there is one to send.
	return db.Model(&model.Mailing{}).Where("id = ? AND done_at IS NOT NULL", c.MailingID).UpdateColumn("done_at", nil).Error
}

func (r *repository) Drop(ctx context.Context, c model.MailingClaim) error {
	return claimed(r.conn(ctx), c).Delete(&model.MailingDelivery{}).Error
}
