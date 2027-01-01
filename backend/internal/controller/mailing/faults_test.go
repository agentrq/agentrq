// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/mailings"
)

var errBroken = errors.New("the database broke")

// failing makes the nth query from each call of the returned func on fail. The
// func it returns ends that, and says whether one did.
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

// A database that fails a call fails the request, and one that fails while an
// email goes out never has it sent twice.
func TestAFailedQuery(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		logged(t)
		arm := failing(t, w.db)
		c := w.server(true)
		// The reads of how email stands are not this controller's to fail on.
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
			}
		}
		every("preview with a name", func() error { _, err := c.Preview(bg, adminID, named); return err })
		every("test with a name", func() error {
			_, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: named})
			return err
		})
		var id int64
		every("test", func() error {
			tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: text})
			id = tested.ID
			return err
		})
		every("send", func() error { _, err := c.Send(bg, adminID, id); return err })
		every("overview", func() error { _, err := c.Overview(bg, adminID); return err })
		every("set the rate", func() error { return c.SetRate(bg, 600) })
		w.mails.Forget()

		for n := 1; n <= 20; n++ {
			w.now()
			hit := arm(n)
			c.step(bg)
			hit()
		}
		w.sendAll(c)
		sentTo := map[string]int{}
		for _, to := range w.mails.Recipients() {
			sentTo[to]++
		}
		for to, times := range sentTo {
			if times > 1 {
				t.Errorf("%s got it %d times", to, times)
			}
		}
		every("stop", func() error { return c.Stop(bg, id) })
	})
}

// unwritten is a repository that cannot write what became of an email.
type unwritten struct{ mailings.Repository }

func (unwritten) Finish(context.Context, model.MailingClaim, string, time.Duration) error {
	return errBroken
}

// An email that went out and could not be written so is not sent again: it
// stays claimed. A second start finds the sender woken already.
func TestAnEmailNotWrittenIsNotSentAgain(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		log := logged(t)
		c := w.server(true)
		w.started(c)
		c.repo = unwritten{c.repo}
		w.sendAll(c)
		if got := w.mails.Recipients(); len(got) != 1 {
			t.Errorf("sent to %v", got)
		}
		if !strings.Contains(log.String(), "failed to write what became of an email") {
			t.Errorf("nothing said: %s", log.String())
		}
		w.started(c)
		if len(c.wake) != 1 {
			t.Error("the sender was not woken")
		}
	})
}
