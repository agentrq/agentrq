// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type conn struct{ db *gorm.DB }

func (c conn) Conn(context.Context) *gorm.DB { return c.db }
func (conn) Close(context.Context)           {}

func open(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, QueryFields: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// forEachDB runs fn on SQLite and, when AGENTRQ_TEST_POSTGRES_DSN is set, on
// Postgres, each with the tables made and the accounts ids kept.
func forEachDB(t *testing.T, ids []int64, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	dbs := map[string]*gorm.DB{"sqlite": open(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := open(t, postgres.Open(dsn))
		name := fmt.Sprintf("mailings_repo_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = open(t, postgres.Open(dsn+" dbname="+name))
	}
	for name, db := range dbs {
		store := addontest.Accounts{}
		if err := errors.Join(store.Migrate(db), db.AutoMigrate(&model.Mailing{}, &model.MailingDelivery{}, &model.MailingPace{})); err != nil {
			t.Fatalf("%s: migrate: %v", name, err)
		}
		for _, id := range ids {
			if err := store.Create(db, addon.Account{ID: id, Name: "Maria Silva", Email: fmt.Sprintf("a%d@example.com", id)}); err != nil {
				t.Fatal(err)
			}
		}
		t.Run(name, func(t *testing.T) { fn(t, db, New(conn{db}, func() addon.Accounts { return store }, nil)) })
	}
}

var bg = context.Background()

func draft(t *testing.T, r Repository, id, adminID int64) {
	t.Helper()
	if err := r.Draft(bg, model.Mailing{ID: id, AdminID: adminID, Kind: "terms", Subject: "s", Body: "b"}); err != nil {
		t.Fatal(err)
	}
}

func started(t *testing.T, r Repository, id int64) {
	t.Helper()
	draft(t, r, id, 1)
	if _, err := r.Start(bg, id, 1); err != nil {
		t.Fatal(err)
	}
}

func claim(t *testing.T, r Repository) *model.MailingClaim {
	t.Helper()
	c, err := r.Claim(bg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func finish(t *testing.T, r Repository, c *model.MailingClaim, state string) {
	t.Helper()
	if err := r.Finish(bg, *c, state, 0); err != nil {
		t.Fatal(err)
	}
}

func counts(t *testing.T, r Repository, id int64) model.MailingCounts {
	t.Helper()
	list, err := r.List(bg, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("mailing %d is not listed", id)
	return model.MailingCounts{}
}

func is(t *testing.T, r Repository, id, sent, open, failed, unsure int64) {
	t.Helper()
	c := counts(t, r, id)
	if // Open is what is not decided, on its way or waiting.
	got := []int64{c.Sent, c.Open + c.Sending, c.Failed, c.Unsure}; !slices.Equal(got, []int64{sent, open, failed, unsure}) {
		t.Errorf("sent, open, failed, unsure = %v, want %v", got, []int64{sent, open, failed, unsure})
	}
}

func TestOnlyADraftOfTheAdminsIsStartedAndOnce(t *testing.T) {
	forEachDB(t, []int64{11, 12}, func(t *testing.T, db *gorm.DB, r Repository) {
		if _, err := r.Start(bg, 100, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("starting no draft: %v", err)
		}
		draft(t, r, 100, 1)
		if _, err := r.Start(bg, 100, 2); !errors.Is(err, ErrNotFound) {
			t.Errorf("starting another admin's draft, so without a test of one's own: %v", err)
		}
		if list, err := r.List(bg, 10, time.Minute); err != nil || len(list) != 0 {
			t.Errorf("a draft is listed: %v %v", list, err)
		}
		// A newer test replaces the admin's draft, and nobody else's.
		draft(t, r, 102, 2)
		draft(t, r, 101, 1)
		if _, err := r.Start(bg, 100, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("a replaced draft: %v", err)
		}
		m, err := r.Start(bg, 101, 1)
		if err != nil || m.Recipients != 2 || m.StartedAt == nil || m.Kind != "terms" {
			t.Fatalf("started: %+v, %v", m, err)
		}
		if _, err := r.Start(bg, 101, 1); !errors.Is(err, ErrStarted) {
			t.Errorf("started twice: %v", err)
		}
		// A started one is no draft: a new test keeps it.
		draft(t, r, 103, 1)
		is(t, r, 101, 0, 2, 0, 0)
		if _, err := r.Start(bg, 102, 2); err != nil {
			t.Errorf("the other admin's draft: %v", err)
		}
	})
}

func TestStartWritesARowForEveryAccountPageByPage(t *testing.T) {
	ids := make([]int64, pageSize+1)
	for i := range ids {
		ids[i] = int64(i + 2)
	}
	forEachDB(t, ids, func(t *testing.T, db *gorm.DB, r Repository) {
		if n, err := r.Recipients(bg); err != nil || n != int64(len(ids)) {
			t.Errorf("recipients: %d, %v", n, err)
		}
		started(t, r, 100)
		is(t, r, 100, 0, int64(len(ids)), 0, 0)
	})
}

func TestStartForNobodyIsRefused(t *testing.T) {
	forEachDB(t, nil, func(t *testing.T, db *gorm.DB, r Repository) {
		draft(t, r, 100, 1)
		if _, err := r.Start(bg, 100, 1); !errors.Is(err, ErrNobody) {
			t.Errorf("%v", err)
		}
		// Still a draft, to start once somebody is there.
		if m, err := r.Get(bg, 100); err != nil || m.StartedAt != nil {
			t.Errorf("%+v, %v", m, err)
		}
	})
}

func TestEachRowIsClaimedOnceByTwoServers(t *testing.T) {
	ids := []int64{11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	forEachDB(t, ids, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 100)
		var mu sync.Mutex
		var got []int64
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				other := New(conn{db}, func() addon.Accounts { return addontest.Accounts{} }, nil)
				for {
					c, err := other.Claim(bg)
					if err != nil {
						t.Error(err)
						return
					}
					if c == nil {
						return
					}
					mu.Lock()
					got = append(got, c.UserID)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		slices.Sort(got)
		// A claimer that lost every race of a turn leaves rows for the next.
		for c := claim(t, r); c != nil; c = claim(t, r) {
			got = append(got, c.UserID)
		}
		slices.Sort(got)
		if !slices.Equal(got, ids) {
			t.Errorf("claimed %v, want each of %v once", got, ids)
		}
	})
}

func TestAClaimedRowWithNoOutcomeIsUnclearAndNeverClaimedAgain(t *testing.T) {
	forEachDB(t, []int64{11}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 100)
		if claim(t, r) == nil {
			t.Fatal("nothing claimed")
		}
		// In flight it is on its way; the server that claimed it then dies.
		if c := counts(t, r, 100); c.Sending != 1 || c.Open != 0 {
			t.Errorf("in flight: %+v", c)
		}
		if err := db.Model(&model.MailingDelivery{}).Where("user_id = ?", 11).Update("claimed_at", 1).Error; err != nil {
			t.Fatal(err)
		}
		is(t, r, 100, 0, 0, 0, 1)
		if c := claim(t, r); c != nil {
			t.Errorf("claimed again: %+v", c)
		}
		if due, err := r.Due(bg, time.Minute); err != nil || due {
			t.Errorf("due: %v, %v", due, err)
		}
	})
}

func TestFinishAndCounts(t *testing.T) {
	forEachDB(t, []int64{11, 12, 13, 14, 15}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 100)
		finish(t, r, claim(t, r), model.DeliverySent)
		finish(t, r, claim(t, r), model.DeliveryFailed)
		finish(t, r, claim(t, r), model.DeliveryUnsure)
		later := claim(t, r)
		later.Tries, later.Held = 1, 2
		if err := r.Finish(bg, *later, model.DeliveryOpen, time.Hour); err != nil {
			t.Fatal(err)
		}
		is(t, r, 100, 1, 2, 1, 1)
		last := claim(t, r)
		if last.UserID != 15 {
			t.Errorf("one put back for later was claimed before its time: %+v", last)
		}
		// Put back with no wait and no try counted, it is claimed next.
		if err := r.Finish(bg, *last, model.DeliveryOpen, 0); err != nil {
			t.Fatal(err)
		}
		if c := claim(t, r); c.UserID != 15 || c.Tries != 0 {
			t.Errorf("%+v", c)
		}
		// An outcome is written once, on a claimed row only.
		finish(t, r, last, model.DeliverySent)
		finish(t, r, last, model.DeliveryFailed)
		is(t, r, 100, 2, 1, 1, 1)
		if err := db.Model(&model.MailingDelivery{}).Where("user_id = ?", 14).Update("not_before", 0).Error; err != nil {
			t.Fatal(err)
		}
		if c := claim(t, r); c.UserID != 14 || c.Tries != 1 || c.Held != 2 {
			t.Errorf("%+v", c)
		}
	})
}

func TestStopLeavesTheRestUnsent(t *testing.T) {
	forEachDB(t, []int64{11, 12}, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := r.Stop(bg, 100); !errors.Is(err, ErrNotFound) {
			t.Errorf("stopping nothing: %v", err)
		}
		draft(t, r, 100, 1)
		if err := r.Stop(bg, 100); !errors.Is(err, ErrNotFound) {
			t.Errorf("stopping a draft: %v", err)
		}
		if _, err := r.Start(bg, 100, 1); err != nil {
			t.Fatal(err)
		}
		finish(t, r, claim(t, r), model.DeliverySent)
		if due, err := r.Due(bg, time.Minute); err != nil || !due {
			t.Errorf("due: %v, %v", due, err)
		}
		if err := r.Stop(bg, 100); err != nil {
			t.Fatal(err)
		}
		first := counts(t, r, 100).StoppedAt
		if err := r.Stop(bg, 100); err != nil {
			t.Errorf("stopping again: %v", err)
		}
		if again := counts(t, r, 100).StoppedAt; first == nil || again == nil || !again.Equal(*first) {
			t.Errorf("stopped at %v, then %v", first, again)
		}
		if c := claim(t, r); c != nil {
			t.Errorf("claimed after a stop: %+v", c)
		}
		if due, err := r.Due(bg, time.Minute); err != nil || due {
			t.Errorf("due after a stop: %v, %v", due, err)
		}
		is(t, r, 100, 1, 1, 0, 0)
	})
}

func TestADeletedAccountIsDropped(t *testing.T) {
	forEachDB(t, []int64{11, 12}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 100)
		if email, name, err := r.Recipient(bg, 11); err != nil || email != "a11@example.com" || name != "Maria Silva" {
			t.Errorf("%q, %q, %v", email, name, err)
		}
		now := time.Now()
		if err := (addontest.Accounts{}).MarkDeleted(db, addon.Account{ID: 11, Email: "11@deleted", DeletedAt: &now}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.Recipient(bg, 11); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted account has an address: %v", err)
		}
		c := claim(t, r)
		if err := r.Drop(bg, *c); err != nil {
			t.Fatal(err)
		}
		is(t, r, 100, 0, 1, 0, 0)
	})
}

// One row in the database paces every server: a slot goes to one of them.
func TestTheRateIsSharedByEveryServer(t *testing.T) {
	forEachDB(t, nil, func(t *testing.T, db *gorm.DB, r Repository) {
		if n, err := r.PerMinute(bg); err != nil || n != DefaultPerMinute {
			t.Errorf("default rate: %d, %v", n, err)
		}
		other := New(conn{db}, func() addon.Accounts { return addontest.Accounts{} }, nil)
		ok, _, err := r.TakeSlot(bg)
		if err != nil || !ok {
			t.Fatalf("the first slot: %v, %v", ok, err)
		}
		ok, wait, err := other.TakeSlot(bg)
		every := time.Minute / DefaultPerMinute
		if err != nil || ok || wait <= every-time.Second || wait > every {
			t.Errorf("a second slot at once: %v, wait %v, %v", ok, wait, err)
		}
		if err := r.SetPerMinute(bg, 60); err != nil {
			t.Fatal(err)
		}
		if n, err := other.PerMinute(bg); err != nil || n != 60 {
			t.Errorf("rate: %d, %v", n, err)
		}
		// A new rate counts from the next slot taken.
		past := func() {
			if err := db.Model(&model.MailingPace{}).Where("id = ?", 1).Update("next_at", 0).Error; err != nil {
				t.Fatal(err)
			}
		}
		past()
		if ok, _, err = other.TakeSlot(bg); err != nil || !ok {
			t.Fatalf("a due slot: %v, %v", ok, err)
		}
		if _, wait, _ = r.TakeSlot(bg); wait > time.Second || wait <= 0 {
			t.Errorf("at 60 a minute, wait %v", wait)
		}
		if err := r.Pause(bg, time.Hour); err != nil {
			t.Fatal(err)
		}
		if _, wait, _ = r.TakeSlot(bg); wait < time.Hour-time.Minute {
			t.Errorf("paused, wait %v", wait)
		}
		// A pause never brings a slot forward.
		if err := r.Pause(bg, time.Second); err != nil {
			t.Fatal(err)
		}
		if _, wait, _ = r.TakeSlot(bg); wait < time.Hour-time.Minute {
			t.Errorf("after a shorter pause, wait %v", wait)
		}
	})
}

func TestAFailingDatabaseIsAnError(t *testing.T) {
	db := open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "empty.db")))
	r := New(conn{db}, func() addon.Accounts { return addontest.Accounts{} }, nil)
	c := model.MailingClaim{MailingID: 1, UserID: 2}
	_, start := r.Start(bg, 1, 1)
	_, get := r.Get(bg, 1)
	_, list := r.List(bg, 1, time.Minute)
	_, due := r.Due(bg, time.Minute)
	_, rate := r.PerMinute(bg)
	_, _, slot := r.TakeSlot(bg)
	_, claimed := r.Claim(bg)
	_, count := r.Recipients(bg)
	_, _, recipient := r.Recipient(bg, 2)
	_, name := r.NameAt(bg, "a@example.com")
	for what, err := range map[string]error{
		"Draft": r.Draft(bg, model.Mailing{ID: 1}), "Start": start, "Get": get, "Stop": r.Stop(bg, 1), "List": list,
		"Due": due, "PerMinute": rate, "SetPerMinute": r.SetPerMinute(bg, 1), "TakeSlot": slot, "Pause": r.Pause(bg, time.Second),
		"Claim": claimed, "Finish": r.Finish(bg, c, model.DeliverySent, 0), "Drop": r.Drop(bg, c), "Recipients": count, "Recipient": recipient, "NameAt": name,
		"EachName": r.EachName(bg, "terms", func(string) {}),
	} {
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// One put back comes after those never tried, so it holds none of them up.
func TestAClaimTakesTheUntriedFirst(t *testing.T) {
	forEachDB(t, []int64{100, 101}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 1)
		first, err := r.Claim(bg)
		if err != nil || first == nil || first.UserID != 100 {
			t.Fatalf("%+v, %v", first, err)
		}
		if err := r.Finish(bg, *first, model.DeliveryOpen, 0); err != nil {
			t.Fatal(err)
		}
		for _, want := range []int64{101, 100} {
			c, err := r.Claim(bg)
			if err != nil || c == nil || c.UserID != want {
				t.Fatalf("claimed %+v, %v, want account %d", c, err, want)
			}
		}
	})
}

func done(t *testing.T, db *gorm.DB, id int64) bool {
	t.Helper()
	var m model.Mailing
	if err := db.Where("id = ?", id).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	return m.DoneAt != nil
}

// A mailing with nothing left to send is marked, and not asked for again.
func TestAFinishedMailingIsNotAskedForAgain(t *testing.T) {
	forEachDB(t, []int64{100, 101}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 1)
		due := func(want, finished bool) {
			t.Helper()
			got, err := r.Due(bg, time.Minute)
			if err != nil || got != want || done(t, db, 1) != finished {
				t.Fatalf("due %v (%v), done %v; want %v and %v", got, err, done(t, db, 1), want, finished)
			}
		}
		due(true, false)
		first, err1 := r.Claim(bg)
		second, err2 := r.Claim(bg)
		if err1 != nil || err2 != nil || first == nil || second == nil {
			t.Fatal(err1, err2)
		}
		due(false, false) // both on their way
		if err := r.Finish(bg, *first, model.DeliverySent, 0); err != nil {
			t.Fatal(err)
		}
		if err := r.Finish(bg, *second, model.DeliveryOpen, time.Hour); err != nil {
			t.Fatal(err)
		}
		due(false, false) // one waits to be tried again
		if err := db.Model(&model.MailingDelivery{}).Where("user_id = ?", second.UserID).
			Updates(map[string]any{"state": model.DeliverySending, "claimed_at": 1}).Error; err != nil {
			t.Fatal(err)
		}
		due(false, true) // that one was claimed long ago: unclear for good
		// Its claimer, late, puts it back: the mailing is asked for again.
		if err := r.Finish(bg, *second, model.DeliveryOpen, 0); err != nil {
			t.Fatal(err)
		}
		due(true, false)
	})
}

// An email on its way is counted apart from those waiting.
func TestAnEmailOnItsWayIsCounted(t *testing.T) {
	forEachDB(t, []int64{100, 101}, func(t *testing.T, db *gorm.DB, r Repository) {
		started(t, r, 1)
		if c, err := r.Claim(bg); err != nil || c == nil {
			t.Fatal(c, err)
		}
		if err := r.Stop(bg, 1); err != nil {
			t.Fatal(err)
		}
		rows, err := r.List(bg, 10, time.Minute)
		if err != nil || len(rows) != 1 || rows[0].Sending != 1 || rows[0].Open != 1 {
			t.Fatalf("%+v, %v", rows, err)
		}
	})
}

func TestTheNamesOfThoseAMailingGoesTo(t *testing.T) {
	// One page and one more, once 11 is deleted.
	ids := make([]int64, 0, pageSize+2)
	for i := range pageSize + 2 {
		ids = append(ids, int64(10+i))
	}
	forEachDB(t, ids, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.AccountSetting{}); err != nil {
			t.Fatal(err)
		}
		// 5 said yes and is no account.
		for _, id := range []int64{5, 10, 11, 12} {
			if err := db.Create(&model.AccountSetting{UserID: id, Name: model.NewsSettings, Value: `{"news":"on"}`}).Error; err != nil {
				t.Fatal(err)
			}
		}
		now := time.Now()
		if err := (addontest.Accounts{}).MarkDeleted(db, addon.Account{ID: 11, Email: "11@deleted", DeletedAt: &now}); err != nil {
			t.Fatal(err)
		}
		for kind, want := range map[string]int{"terms": pageSize + 1, model.MailingNews: 2} {
			n := 0
			if err := r.EachName(bg, kind, func(name string) {
				if name == "Maria Silva" {
					n++
				}
			}); err != nil || n != want {
				t.Errorf("%s: %d names, want %d, %v", kind, n, want, err)
			}
		}
		if name, err := r.NameAt(bg, "A12@Example.com"); err != nil || name != "Maria Silva" {
			t.Errorf("%q, %v", name, err)
		}
		if _, err := r.NameAt(bg, "a11@example.com"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted account has a name: %v", err)
		}
	})
}
