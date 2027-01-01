// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailings

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const errBroken err = "the database broke"

// failing makes the nth query from each call of the returned func on fail, and
// none where n is 0. The func says whether one did.
func failing(t *testing.T, db *gorm.DB) func(n int) func() bool {
	t.Helper()
	var left int
	var hit bool
	fail := func(tx *gorm.DB) {
		// A dry run only writes a subquery: it cannot fail.
		if left == 0 || tx.DryRun {
			return
		}
		if left--; left == 0 {
			hit = true
			_ = tx.AddError(errBroken)
		}
	}
	c := db.Callback()
	if err := errors.Join(
		c.Query().Before("gorm:query").Register("fail", fail),
		c.Create().Before("gorm:create").Register("fail", fail),
		c.Update().Before("gorm:update").Register("fail", fail),
		c.Delete().Before("gorm:delete").Register("fail", fail),
		c.Row().Before("gorm:row").Register("fail", fail),
	); err != nil {
		t.Fatal(err)
	}
	return func(n int) func() bool {
		left, hit = n, false
		return func() bool { left = 0; return hit }
	}
}

// A query that fails, whichever one of a call it is, fails the call.
func TestAFailedQueryFailsTheCall(t *testing.T) {
	forEachDB(t, []int64{100, 101}, func(t *testing.T, db *gorm.DB, r Repository) {
		arm := failing(t, db)
		claim := model.MailingClaim{MailingID: 1, UserID: 100}
		every := func(name string, call func() error) {
			t.Helper()
			for n := 1; ; n++ {
				hit := arm(n)
				err := call()
				if !hit() {
					if err != nil {
						t.Errorf("%s: %v", name, err)
					}
					return
				}
				if !errors.Is(err, errBroken) {
					t.Errorf("%s, query %d: %v", name, n, err)
				}
			}
		}
		// The pace's row is made by whoever asks first.
		every("per minute", func() error { _, err := r.PerMinute(bg); return err })
		if err := db.Where("1 = 1").Delete(&model.MailingPace{}).Error; err != nil {
			t.Fatal(err)
		}
		every("set per minute", func() error { return r.SetPerMinute(bg, 600) })
		every("draft", func() error {
			return r.Draft(bg, model.Mailing{ID: 1, AdminID: 1, Kind: "terms", Subject: "s", Body: "b"})
		})
		every("recipients", func() error { _, err := r.Recipients(bg); return err })
		every("get", func() error { _, err := r.Get(bg, 1); return err })
		// Not the admin's draft: the read that tells why can fail too.
		arm(2)
		if _, err := r.Start(bg, 1, 2); !errors.Is(err, errBroken) {
			t.Errorf("start of another's: %v", err)
		}
		every("start", func() error { _, err := r.Start(bg, 1, 1); return err })
		every("list", func() error { _, err := r.List(bg, 10, time.Minute); return err })
		every("due", func() error { _, err := r.Due(bg, time.Minute); return err })
		every("take a slot", func() error { _, _, err := r.TakeSlot(bg); return err })
		every("pause", func() error { return r.Pause(bg, time.Second) })
		every("claim", func() error { _, err := r.Claim(bg); return err })
		every("recipient", func() error { _, _, err := r.Recipient(bg, 100); return err })
		every("name at", func() error { _, err := r.NameAt(bg, "a100@example.com"); return err })
		every("each name", func() error { return r.EachName(bg, "terms", func(string) {}) })
		every("finish", func() error { return r.Finish(bg, claim, model.DeliverySent, 0) })
		every("drop", func() error { return r.Drop(bg, claim) })
		// Nothing left to send: it is marked done, and that can fail too.
		if err := db.Model(&model.MailingDelivery{}).Where("1 = 1").Update("state", model.DeliverySent).Error; err != nil {
			t.Fatal(err)
		}
		every("due with nothing left", func() error { _, err := r.Due(bg, time.Minute); return err })
		every("stop", func() error { return r.Stop(bg, 1) })
		// Stopped already: it is read to tell whether it was ever started.
		every("stop again", func() error { return r.Stop(bg, 1) })
		if ErrNotFound.Error() == "" {
			t.Error("an error that says nothing")
		}
	})
}

// A claim another server takes first, every time, is none.
func TestAClaimAlwaysLostIsNone(t *testing.T) {
	forEachDB(t, []int64{100}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 1)
		lost := false
		if err := db.Callback().Update().Before("gorm:update").Register("lose", func(tx *gorm.DB) {
			if lost {
				tx.Statement.AddClause(clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "1 = 0"}}})
			}
		}); err != nil {
			t.Fatal(err)
		}
		lost = true
		if c, err := r.Claim(bg); c != nil || err != nil {
			t.Errorf("%+v, %v", c, err)
		}
		lost = false
		if c, err := r.Claim(bg); c == nil || err != nil {
			t.Errorf("the row was lost: %+v, %v", c, err)
		}
	})
}
