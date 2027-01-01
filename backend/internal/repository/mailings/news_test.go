// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forNews(t *testing.T, db *gorm.DB, values map[int64]string) {
	t.Helper()
	if err := db.AutoMigrate(&model.AccountSetting{}); err != nil {
		t.Fatal(err)
	}
	for id, value := range values {
		if err := db.Create(&model.AccountSetting{UserID: id, Name: model.NewsSettings, Value: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestOnlyASavedYesIsSentNews(t *testing.T) {
	forEachDB(t, []int64{10, 11, 12, 13}, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on","other":"x"}`, 11: `{"news":"off"}`, 12: `{"news":"on"}`})
		// Another group's "on" is not a yes.
		if err := db.Create(&model.AccountSetting{UserID: 13, Name: "display_settings", Value: `{"news":"on"}`}).Error; err != nil {
			t.Fatal(err)
		}
		if n, err := r.Subscribers(ctx); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		for id, want := range map[int64]bool{10: true, 11: false, 12: true, 13: false, 99: false} {
			if wants, err := r.WantsNews(ctx, id); err != nil || wants != want {
				t.Errorf("%d: %v, %v", id, wants, err)
			}
		}

		if err := r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"}); err != nil {
			t.Fatal(err)
		}
		m, err := r.Start(ctx, 1, 7)
		if err != nil || m.Recipients != 2 {
			t.Fatalf("%+v, %v", m, err)
		}
		var ids []int64
		if err := db.Model(&model.MailingDelivery{}).Order("user_id").Pluck("user_id", &ids).Error; err != nil || len(ids) != 2 || ids[0] != 10 || ids[1] != 12 {
			t.Fatal(ids, err)
		}
	})
}

func TestEndingNewsKeepsTheRest(t *testing.T) {
	forEachDB(t, []int64{10, 11, 12}, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on","other":"x"}`, 11: `{"news":"off"}`})
		for id, want := range map[int64]bool{10: true, 11: false, 12: true, 99: false} {
			if ended, err := r.EndNews(ctx, id); err != nil || ended != want {
				t.Errorf("%d: %v, %v", id, ended, err)
			}
		}
		if ended, err := r.EndNews(ctx, 10); err != nil || ended {
			t.Fatal("ended twice", err)
		}
		var rows []model.AccountSetting
		if err := db.Order("user_id").Find(&rows).Error; err != nil || len(rows) != 3 {
			t.Fatal(rows, err)
		}
		var saved map[string]string
		if err := json.Unmarshal([]byte(rows[0].Value), &saved); err != nil || saved["news"] != "off" || saved["other"] != "x" {
			t.Fatal(saved, err)
		}
		// Who never chose has said no with the link, should news come to all.
		if ids, err := r.ListRefused(ctx); err != nil || !slices.Equal(ids, []int64{10, 11, 12}) {
			t.Fatal(ids, err)
		}
	})
}

func TestNewsForNobodyAndABrokenRow(t *testing.T) {
	forEachDB(t, []int64{10}, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, nil)
		if err := r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"}); err != nil {
			t.Fatal(err)
		}
		m, err := r.Start(ctx, 1, 7)
		if !errors.Is(err, ErrNobody) || m.Kind != model.MailingNews {
			t.Fatalf("%+v, %v", m, err)
		}
		// Not JSON, though it reads as a yes: an error, not a silent "done".
		if err := db.Create(&model.AccountSetting{UserID: 10, Name: model.NewsSettings, Value: `"news":"on"`}).Error; err != nil {
			t.Fatal(err)
		}
		if ended, err := r.EndNews(ctx, 10); err == nil || ended {
			t.Fatal(ended, err)
		}
	})
}

// asked is an add-on's part in the news, which refuses those of no.
type asked struct {
	*addon.News
	no    []int64
	heard []string
	fails error
}

func asking(everybody bool, no ...int64) *asked {
	a := &asked{no: no}
	a.News = &addon.News{
		Everybody: everybody,
		Refused: func(_ *gorm.DB, people []addon.User) (out []int64, _ error) {
			for _, p := range people {
				if p.Email != "" && slices.Contains(a.no, p.ID) {
					out = append(out, p.ID)
				}
			}
			return out, a.fails
		},
		Chose: func(_ context.Context, p addon.User, on, byLink bool) error {
			a.heard = append(a.heard, fmt.Sprintf("%d %s %v %v", p.ID, p.Email, on, byLink))
			return a.fails
		},
	}
	return a
}

func (a *asked) on(db *gorm.DB) Repository {
	return New(conn{db}, func() addon.Accounts { return addontest.Accounts{} }, a.News)
}

// Where an add-on has news go to everybody, whoever said no stays out, here or
// to the add-on; elsewhere its no counts beside the settings.
func TestNewsToAllButWhoSaidNo(t *testing.T) {
	forEachDB(t, []int64{10, 11, 12, 13, 14}, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on"}`, 11: `{"news":"off"}`, 14: `{"news":"on"}`, 15: `{"news":"on"}`})
		for everybody, want := range map[bool][]int64{true: {10, 12}, false: {10}} {
			r := asking(everybody, 13, 14).on(db)
			if n, err := r.Subscribers(ctx); err != nil || n != int64(len(want)) {
				t.Errorf("to all %v: %d, %v", everybody, n, err)
			}
			for id := int64(10); id <= 16; id++ {
				if wants, err := r.WantsNews(ctx, id); err != nil || wants != slices.Contains(want, id) {
					t.Errorf("to all %v, %d: %v, %v", everybody, id, wants, err)
				}
			}
			names := 0
			if err := r.EachName(ctx, model.MailingNews, func(string) { names++ }); err != nil || names != len(want) {
				t.Errorf("to all %v: %d names, %v", everybody, names, err)
			}
			if err := errors.Join(r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"})); err != nil {
				t.Fatal(err)
			}
			if m, err := r.Start(ctx, 1, 7); err != nil || m.Recipients != int64(len(want)) {
				t.Errorf("to all %v: %+v, %v", everybody, m, err)
			}
			var ids []int64
			if err := db.Model(&model.MailingDelivery{}).Order("user_id").Pluck("user_id", &ids).Error; err != nil || !slices.Equal(ids, want) {
				t.Errorf("to all %v: %v, %v", everybody, ids, err)
			}
			// Every other kind still goes to all.
			if n, err := r.Recipients(ctx); err != nil || n != 5 {
				t.Errorf("%d, %v", n, err)
			}
			if err := errors.Join(db.Where("1 = 1").Delete(&model.Mailing{}).Error, db.Where("1 = 1").Delete(&model.MailingDelivery{}).Error); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// News that lacks something is not started: nobody is written down for it, and
// the draft can be started later.
func TestNewsIsNotReady(t *testing.T) {
	forEachDB(t, []int64{10}, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx := context.Background()
		forNews(t, db, nil)
		a := asking(true)
		a.Lacks = "an address"
		r := a.on(db)
		if err := r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Start(ctx, 1, 7); !errors.Is(err, ErrNotReady) {
			t.Fatal(err)
		}
		var rows int64
		if err := db.Model(&model.MailingDelivery{}).Count(&rows).Error; err != nil || rows != 0 {
			t.Fatal(rows, err)
		}
		a.Lacks = ""
		if m, err := r.Start(ctx, 1, 7); err != nil || m.Recipients != 1 {
			t.Fatalf("%+v, %v", m, err)
		}
	})
}

// A page of which everybody said no does not end the reading.
func TestNewsGoesOnAfterAPageOfNo(t *testing.T) {
	var ids []int64
	for id := int64(1); id <= pageSize+2; id++ {
		ids = append(ids, id)
	}
	forEachDB(t, ids, func(t *testing.T, db *gorm.DB, _ Repository) {
		forNews(t, db, nil)
		if n, err := asking(true, ids[:pageSize]...).on(db).Subscribers(context.Background()); err != nil || n != 2 {
			t.Fatal(n, err)
		}
	})
}

func TestAnAddOnHearsWhatWasChosen(t *testing.T) {
	forEachDB(t, []int64{10}, func(t *testing.T, db *gorm.DB, alone Repository) {
		ctx := context.Background()
		forNews(t, db, nil)
		a := asking(true)
		r := a.on(db)
		if err := errors.Join(alone.ChoseNews(ctx, 10, true, false), r.ChoseNews(ctx, 10, true, false), r.ChoseNews(ctx, 10, false, true), r.ChoseNews(ctx, 99, true, false)); err != nil {
			t.Fatal(err)
		}
		if want := []string{"10 a10@example.com true false", "10 a10@example.com false true"}; !slices.Equal(a.heard, want) {
			t.Errorf("heard %q", a.heard)
		}
		a.fails = errBroken
		if err := r.ChoseNews(ctx, 10, true, false); !errors.Is(err, errBroken) {
			t.Error(err)
		}
		if wants, err := r.WantsNews(ctx, 10); !errors.Is(err, errBroken) {
			t.Error(wants, err)
		}
	})
}

// A query that fails is never taken for a yes, nor for a no.
func TestAFailedQueryOfNewsFailsTheCall(t *testing.T) {
	forEachDB(t, []int64{10}, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on"}`})
		arm := failing(t, db)
		for _, everybody := range []bool{true, false} {
			r := asking(everybody).on(db)
			for name, call := range map[string]func() error{
				"wants":       func() error { _, err := r.WantsNews(ctx, 10); return err },
				"subscribers": func() error { _, err := r.Subscribers(ctx); return err },
				"each name":   func() error { return r.EachName(ctx, model.MailingNews, func(string) {}) },
				"refused":     func() error { _, err := r.ListRefused(ctx); return err },
				"chose":       func() error { return r.ChoseNews(ctx, 10, true, false) },
				"end": func() error {
					db.Session(&gorm.Session{SkipHooks: true}).Exec("UPDATE account_settings SET value = ?", `{"news":"on"}`)
					_, err := r.EndNews(ctx, 10)
					return err
				},
			} {
				for n := 1; ; n++ {
					hit := arm(n)
					err := call()
					if !hit() {
						if err != nil || n == 1 {
							t.Errorf("%s: %v after %d queries", name, err, n-1)
						}
						break
					}
					if !errors.Is(err, errBroken) {
						t.Errorf("%s, query %d: %v", name, n, err)
					}
				}
			}
			if err := db.Exec("UPDATE account_settings SET value = ?", `{"news":"on"}`).Error; err != nil {
				t.Fatal(err)
			}
		}
	})
}
