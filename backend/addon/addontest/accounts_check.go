// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// CheckAccounts fails t where s is not what addon.Accounts says. db has the
// store's table, empty; CheckAccounts leaves rows in it. Run it on SQLite and
// on Postgres: only there does it see that Lock makes another wait.
func CheckAccounts(t testing.TB, db *gorm.DB, s addon.Accounts) {
	t.Helper()
	c := &accountsCheck{TB: t, db: db, s: s}
	c.reads()
	c.writes()
	c.pages()
	c.deletes()
	c.locks()
}

type accountsCheck struct {
	testing.TB
	db *gorm.DB
	s  addon.Accounts
}

// checkT0 has no part of a second below what Postgres keeps.
var checkT0 = time.Date(2026, 1, 2, 3, 4, 5, 678000, time.UTC)

const (
	checkAda, checkBo, checkCy = int64(1001), int64(1002), int64(1003)
	checkNone                  = int64(1999)
)

func checkAccount(id int64, email, name string) addon.Account {
	return addon.Account{ID: id, CreatedAt: checkT0, UpdatedAt: checkT0.Add(time.Minute), Email: email, Name: name, Picture: "https://cdn/" + name + ".png"}
}

func (c *accountsCheck) must(what string, err error) {
	c.Helper()
	if err != nil {
		c.Fatalf("%s: %v", what, err)
	}
}

func (c *accountsCheck) notFound(what string, err error) {
	c.Helper()
	if !errors.Is(err, addon.ErrNotFound) {
		c.Errorf("%s: %v, want ErrNotFound", what, err)
	}
}

func (c *accountsCheck) is(what string, want, got addon.Account, err error) {
	c.Helper()
	if err != nil || !sameAccount(want, got) {
		c.Errorf("%s: %+v, %v, want %+v", what, got, err, want)
	}
}

func (c *accountsCheck) counts(what string, want, got int64, err error) {
	c.Helper()
	if err != nil || got != want {
		c.Errorf("%s: %d, %v, want %d", what, got, err, want)
	}
}

func (c *accountsCheck) ids(what string, want []int64, as []addon.Account, err error) {
	c.Helper()
	got := make([]int64, len(as))
	for i, a := range as {
		got[i] = a.ID
	}
	if err != nil || !slices.Equal(got, want) {
		c.Errorf("%s: %v, %v, want %v", what, got, err, want)
	}
}

func (c *accountsCheck) reads() {
	c.Helper()
	n, err := c.s.Count(c.db)
	c.counts("Count of an empty store", 0, n, err)
	ada, bo := checkAccount(checkAda, "Ada@Example.com", "Ada"), checkAccount(checkBo, "bo@example.com", "Bo")
	for _, a := range []addon.Account{ada, bo} {
		c.must("Create", c.s.Create(c.db, a))
	}
	got, err := c.s.Get(c.db, checkAda)
	c.is("Get", ada, got, err)
	got, err = c.s.ByEmail(c.db, "Ada@Example.com")
	c.is("ByEmail", ada, got, err)
	got, err = c.s.ByEmailFold(c.db, "aDA@example.com")
	c.is("ByEmailFold", ada, got, err)
	_, err = c.s.Get(c.db, checkNone)
	c.notFound("Get of no account", err)
	_, err = c.s.ByEmail(c.db, "ada@example.com")
	c.notFound("ByEmail in another case", err)
	_, err = c.s.ByEmailFold(c.db, "cy@example.com")
	c.notFound("ByEmailFold of no account", err)

	as, err := c.s.List(c.db, []int64{checkBo, checkNone, checkAda})
	slices.SortFunc(as, func(a, b addon.Account) int { return int(a.ID - b.ID) })
	c.ids("List", []int64{checkAda, checkBo}, as, err)
	as, err = c.s.List(c.db, nil)
	c.ids("List of none", nil, as, err)
	n, err = c.s.Count(c.db)
	c.counts("Count", 2, n, err)
	n, err = c.s.CountEmails(c.db, []string{"ada@example.com", "bo@example.com", "cy@example.com"})
	c.counts("CountEmails", 2, n, err)
	n, err = c.s.CountEmails(c.db, nil)
	c.counts("CountEmails of none", 0, n, err)
}

func (c *accountsCheck) writes() {
	c.Helper()
	// Each in a transaction, which a failed statement ends on Postgres.
	inTx := func(run func(tx *gorm.DB) error) error { return c.db.Transaction(run) }
	if err := inTx(func(tx *gorm.DB) error { return c.s.Create(tx, checkAccount(checkAda, "other@example.com", "Other")) }); err == nil {
		c.Error("Create took an id that is taken")
	}
	if err := inTx(func(tx *gorm.DB) error { return c.s.Create(tx, checkAccount(checkCy, "bo@example.com", "Cy")) }); err == nil {
		c.Error("Create took an address that is taken")
	}

	changed := checkAccount(checkAda, "ada@example.org", "Ada L")
	changed.CreatedAt, changed.UpdatedAt = checkT0.Add(time.Hour), checkT0.Add(2*time.Hour)
	c.must("UpdateProfile", c.s.UpdateProfile(c.db, changed))
	changed.CreatedAt = checkT0 // not the profile's
	got, err := c.s.Get(c.db, checkAda)
	c.is("Get after UpdateProfile", changed, got, err)
	c.notFound("UpdateProfile of no account", c.s.UpdateProfile(c.db, checkAccount(checkNone, "none@example.com", "None")))
	_, err = c.s.Get(c.db, checkNone)
	c.notFound("the account UpdateProfile did not find", err)

	// A write is part of the transaction it is given.
	_ = inTx(func(tx *gorm.DB) error {
		c.must("Create", c.s.Create(tx, checkAccount(checkCy, "cy@example.com", "Cy")))
		return addon.ErrNotFound // any error undoes it
	})
	_, err = c.s.Get(c.db, checkCy)
	c.notFound("an account whose transaction was undone", err)
}

// pages reads the ids as IDs gives them, with checkAda and checkBo there.
func (c *accountsCheck) pages() {
	c.Helper()
	c.pageIs("IDs", 0, 10, checkAda, checkBo)
	c.pageIs("the first page", 0, 1, checkAda)
	c.pageIs("the next page", checkAda, 1, checkBo)
	c.pageIs("IDs after the last", checkBo, 10)
}

func (c *accountsCheck) pageIs(what string, after int64, limit int, want ...int64) {
	c.Helper()
	got, err := c.s.IDs(c.db, after, limit)
	if err != nil || !slices.Equal(got, want) {
		c.Errorf("%s: %v, %v, want %v", what, got, err, want)
	}
}

func (c *accountsCheck) deletes() {
	c.Helper()
	at, cleared := checkT0.Add(24*time.Hour), checkT0.Add(25*time.Hour)
	gone := addon.Account{ID: checkBo, Email: "deleted-1002", UpdatedAt: at, DeletedAt: &at}
	_, err := c.s.Deleted(c.db, checkBo)
	c.notFound("Deleted of an account that is not", err)
	c.notFound("MarkCleared of an account that is not deleted", c.s.MarkCleared(c.db, addon.Account{ID: checkBo, Email: "x", ClearedAt: &cleared}))
	c.notFound("MarkDeleted of no account", c.s.MarkDeleted(c.db, addon.Account{ID: checkNone, Email: "x", DeletedAt: &at}))
	c.must("MarkDeleted", c.s.MarkDeleted(c.db, gone))
	c.notFound("a second MarkDeleted", c.s.MarkDeleted(c.db, gone))

	gone.CreatedAt = checkT0
	got, err := c.s.Deleted(c.db, checkBo)
	c.is("Deleted", gone, got, err)
	for what, read := range map[string]func() error{
		"Get":           func() error { _, err := c.s.Get(c.db, checkBo); return err },
		"ByEmail":       func() error { _, err := c.s.ByEmail(c.db, gone.Email); return err },
		"ByEmailFold":   func() error { _, err := c.s.ByEmailFold(c.db, gone.Email); return err },
		"UpdateProfile": func() error { return c.s.UpdateProfile(c.db, checkAccount(checkBo, "bo@example.com", "Bo")) },
	} {
		c.notFound(what+" of a deleted account", read())
	}
	as, err := c.s.List(c.db, []int64{checkBo})
	c.ids("List of a deleted account", nil, as, err)
	n, err := c.s.Count(c.db)
	c.counts("Count beside a deleted account", 1, n, err)
	n, err = c.s.CountEmails(c.db, []string{gone.Email})
	c.counts("CountEmails of a deleted account", 0, n, err)
	c.must("Create with a deleted account's former address", c.s.Create(c.db, checkAccount(checkCy, "bo@example.com", "Bo again")))

	c.must("MarkCleared", c.s.MarkCleared(c.db, addon.Account{ID: checkBo, Email: "deleted-again-1002", ClearedAt: &cleared}))
	gone.Email, gone.ClearedAt = "deleted-again-1002", &cleared
	got, err = c.s.Deleted(c.db, checkBo)
	c.is("Deleted after MarkCleared", gone, got, err)

	// Later, and with a smaller id than the one before.
	later := at.Add(time.Hour)
	c.must("MarkDeleted", c.s.MarkDeleted(c.db, addon.Account{ID: checkAda, Email: "deleted-1001", UpdatedAt: later, DeletedAt: &later}))
	for since, want := range map[time.Time][]int64{
		{}: {checkAda, checkBo}, at: {checkAda, checkBo}, at.Add(time.Second): {checkAda}, later.Add(time.Second): nil,
	} {
		as, err := c.s.DeletedSince(c.db, since)
		c.ids(fmt.Sprintf("DeletedSince %v", since), want, as, err)
	}
	c.pageIs("IDs beside deleted accounts", 0, 10, checkCy)
	// The server reads more than the ids: when each was deleted and cleared,
	// and its address.
	all, err := c.s.DeletedSince(c.db, time.Time{})
	c.must("DeletedSince", err)
	for _, a := range all {
		want, err := c.s.Deleted(c.db, a.ID)
		c.must("Deleted", err)
		c.is("DeletedSince's account", want, a, nil)
	}
}

func (c *accountsCheck) locks() {
	c.Helper()
	for _, id := range []int64{checkCy, checkBo} { // one of them deleted
		c.must("Lock", c.db.Transaction(func(tx *gorm.DB) error { return c.s.Lock(tx, id) }))
	}
	c.notFound("Lock of no account", c.db.Transaction(func(tx *gorm.DB) error { return c.s.Lock(tx, checkNone) }))
	if c.db.Name() != "postgres" {
		return // one writer at a time, whatever Lock does
	}
	second := make(chan error, 1)
	c.must("Lock", c.db.Transaction(func(tx *gorm.DB) error {
		c.must("Lock", c.s.Lock(tx, checkCy))
		go func() {
			second <- c.db.Transaction(func(tx *gorm.DB) error { return c.s.Lock(tx, checkCy) })
		}()
		select {
		case err := <-second:
			c.Errorf("a second Lock did not wait: %v", err)
			second <- err
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	}))
	c.must("the second Lock", <-second)
}

func sameAccount(a, b addon.Account) bool {
	same := func(a, b *time.Time) bool { return a == b || a != nil && b != nil && a.Equal(*b) }
	return a.ID == b.ID && a.Email == b.Email && a.Name == b.Name && a.Picture == b.Picture &&
		a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt) && same(a.DeletedAt, b.DeletedAt) && same(a.ClearedAt, b.ClearedAt)
}
