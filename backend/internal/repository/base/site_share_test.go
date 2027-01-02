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
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const (
	ssUser   = int64(482467435371298817)
	ssOther  = int64(482467435371298818)
	ssWS     = int64(498041479541817345)
	ssWS2    = int64(498041479541817346)
	ssOrigin = "https://github.com"
)

func siteShareDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}, &model.ForkFolder{}, &model.Preset{}, &model.WorkspaceGitSync{}, &model.Memory{}, &model.PushSubscription{}, &model.AgentNote{}, &model.PanoDocTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ssConnect(t, db)
	return db
}

// ssConn is the connection every browser here is on.
const ssConn = 5

func ssBy(userID int64, browser string) model.SiteBrowser {
	return model.SiteBrowser{UserID: userID, BrowserID: browser, ConnectionID: ssConn}
}

// ssConnect connects the browsers of these tests, for both users.
func ssConnect(t *testing.T, db *gorm.DB) {
	t.Helper()
	browsers := []string{"browser", "browser-1", "browser-2", "browser-3", "b-a", "b-b", "b-c", "b-10"}
	for i := range 8 {
		browsers = append(browsers, fmt.Sprintf("b-%d", i), fmt.Sprintf("at-once-%d", i))
	}
	for _, user := range []int64{ssUser, ssOther} {
		for _, b := range browsers {
			if err := New(&mockDB{db: db}).ConnectSiteBrowser(context.Background(), ssBy(user, b)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func share(id, userID, workspaceID int64, origin string) model.SiteShare {
	return model.SiteShare{
		ID: id, UserID: userID, WorkspaceID: workspaceID, Origin: origin,
		BrowserID: "browser-1", InstanceID: "instance-1",
		LastURL: origin + "/", Tools: `[{"name":"search"}]`,
	}
}

func upsert(t *testing.T, r Repository, s model.SiteShare) model.SiteShare {
	t.Helper()
	got, err := r.UpsertSiteShare(context.Background(), s, ssConn, false)
	if err != nil {
		t.Fatalf("UpsertSiteShare: %v", err)
	}
	return got
}

func TestUpsertSiteShare_NewRowDefaultsToEmptyArrays(t *testing.T) {
	r := New(&mockDB{db: siteShareDB(t)})
	got := upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
	if got.ID != 1 || got.AlwaysAllow != "[]" || got.Tools != `[{"name":"search"}]` {
		t.Fatalf("got %+v", got)
	}
	bare := share(2, ssUser, ssWS, "https://example.com")
	bare.Tools = ""
	if got := upsert(t, r, bare); got.Tools != "[]" || got.AlwaysAllow != "[]" {
		t.Fatalf("got %+v", got)
	}
}

// Sharing a site again updates the one row for (user, origin). A move to
// another workspace forgets what the old one was always allowed to call.
func TestUpsertSiteShare_OneRowPerUserOrigin(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		workspaceID int64
		wantAllow   string
	}{
		{"same workspace keeps always-allow", ssWS, `["search"]`},
		{"new workspace resets always-allow", ssWS2, "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := siteShareDB(t)
			r := New(&mockDB{db: db})
			first := upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
			if added, err := r.AllowSiteTool(ctx, ssWS, ssUser, ssOrigin, "search"); !added || err != nil {
				t.Fatalf("AllowSiteTool: %v, %v", added, err)
			}

			next := share(2, ssUser, tc.workspaceID, ssOrigin)
			next.BrowserID, next.InstanceID, next.LastURL, next.Tools = "browser-2", "instance-2", ssOrigin+"/x", "[]"
			got := upsert(t, r, next)

			var n int64
			if err := db.Model(&model.SiteShare{}).Count(&n).Error; err != nil {
				t.Fatalf("count: %v", err)
			}
			if n != 1 {
				t.Fatalf("%d rows, want 1", n)
			}
			if got.ID != first.ID || got.WorkspaceID != tc.workspaceID || got.BrowserID != "browser-2" ||
				got.InstanceID != "instance-2" || got.LastURL != ssOrigin+"/x" || got.Tools != "[]" {
				t.Errorf("got %+v", got)
			}
			if got.AlwaysAllow != tc.wantAllow {
				t.Errorf("AlwaysAllow = %s, want %s", got.AlwaysAllow, tc.wantAllow)
			}
		})
	}
}

func TestSiteShares_OtherUsersRowsAreNeverListed(t *testing.T) {
	ctx := context.Background()
	r := New(&mockDB{db: siteShareDB(t)})
	upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
	upsert(t, r, share(2, ssUser, ssWS, "https://example.com"))
	upsert(t, r, share(3, ssUser, ssWS2, "https://news.ycombinator.com"))
	upsert(t, r, share(4, ssOther, ssWS, ssOrigin))

	mine, err := r.ListSiteSharesForWorkspace(ctx, ssWS, ssUser)
	if err != nil {
		t.Fatalf("ListSiteSharesForWorkspace: %v", err)
	}
	if len(mine) != 2 || mine[0].Origin != "https://example.com" || mine[1].Origin != ssOrigin {
		t.Errorf("workspace list: %+v", mine)
	}
	all, err := r.ListSiteSharesForUser(ctx, ssUser)
	if err != nil {
		t.Fatalf("ListSiteSharesForUser: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("user list: %d rows, want 3", len(all))
	}
	for _, s := range append(mine, all...) {
		if s.UserID != ssUser {
			t.Errorf("listed another user's row: %+v", s)
		}
	}

	got, err := r.GetSiteShare(ctx, ssWS, ssOther, ssOrigin)
	if err != nil || got.ID != 4 {
		t.Errorf("GetSiteShare = %+v, %v", got, err)
	}
	if _, err := r.GetSiteShare(ctx, ssWS2, ssUser, ssOrigin); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("GetSiteShare in the wrong workspace: %v, want ErrRecordNotFound", err)
	}
}

func TestDeleteSiteShare(t *testing.T) {
	ctx := context.Background()
	db := siteShareDB(t)
	r := New(&mockDB{db: db})
	upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
	theirs := share(2, ssUser, ssWS, ssOrigin)
	theirs.BrowserID = "browser-2"
	upsert(t, r, theirs)
	del := func(user int64, browser string, want bool) {
		t.Helper()
		if ok, err := r.DeleteSiteShare(ctx, ssBy(user, browser), ssOrigin); err != nil || ok != want {
			t.Errorf("delete by %q = %v, %v; want %v", browser, ok, err, want)
		}
	}

	del(ssOther, "browser-1", false)
	del(ssUser, "browser", false) // part of an id is not one
	del(ssUser, "browser-3", false)
	del(ssUser, "browser-1", true) // a holder, though not the last to announce
	del(ssUser, "browser-1", false)

	// A share made before there were holders is its browser's.
	upsert(t, r, share(3, ssUser, ssWS, ssOrigin))
	if err := db.Model(&model.SiteShare{}).Where("origin = ?", ssOrigin).Update("holders", "").Error; err != nil {
		t.Fatal(err)
	}
	del(ssUser, "browser-2", false)
	del(ssUser, "browser-1", true)
}

// An approval is added to those there are, once, and only where the site is
// shared: one given as the share moves does not go with it.
func TestAllowSiteTool(t *testing.T) {
	ctx := context.Background()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(model.Migrated()...); err != nil {
			t.Fatal(err)
		}
		cwCreate(t, db, &model.SiteShare{ID: 1, UserID: ssUser, WorkspaceID: ssWS, Origin: ssOrigin, AlwaysAllow: "[]"})
		allow := func(ws int64, tool string, added bool, want error) {
			t.Helper()
			if got, err := r.AllowSiteTool(ctx, ws, ssUser, ssOrigin, tool); got != added || !errors.Is(err, want) {
				t.Errorf("allow %s in %d = %v, %v, want %v, %v", tool, ws, got, err, added, want)
			}
		}
		allow(ssWS, "search", true, nil)
		allow(ssWS, "star", true, nil)
		allow(ssWS, "search", false, nil)
		allow(ssWS2, "fork", false, gorm.ErrRecordNotFound)
		if got := cwMust[model.SiteShare](t)(r.GetSiteShare(ctx, ssWS, ssUser, ssOrigin)); got.AlwaysAllow != `["search","star"]` {
			t.Errorf("allowed %s", got.AlwaysAllow)
		}
		cwOK(t, db.Model(&model.SiteShare{}).Where("id = ?", 1).Updates(map[string]any{"workspace_id": ssWS2, "always_allow": "[]"}).Error)
		allow(ssWS, "fork", false, gorm.ErrRecordNotFound)
		if got := cwMust[model.SiteShare](t)(r.GetSiteShare(ctx, ssWS2, ssUser, ssOrigin)); got.AlwaysAllow != "[]" {
			t.Errorf("the moved share is allowed %s", got.AlwaysAllow)
		}
	})
}

// Every statement can fail, and each failure reaches the caller.
func TestSiteShareRepository_EveryStatementFailure(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		call func(r Repository) error
	}{
		{"upsert", func(r Repository) error {
			_, err := r.UpsertSiteShare(ctx, share(2, ssUser, ssWS2, ssOrigin), ssConn, false)
			return err
		}},
		{"move by another, and follow", func(r Repository) error {
			moved := share(2, ssUser, ssWS2, ssOrigin)
			moved.BrowserID = "browser-2"
			if _, err := r.UpsertSiteShare(ctx, moved, ssConn, false); err != nil {
				return err
			}
			_, err := r.UpsertSiteShare(ctx, share(2, ssUser, ssWS2, ssOrigin), ssConn, false)
			return err
		}},
		{"delete", func(r Repository) error {
			_, err := r.DeleteSiteShare(ctx, ssBy(ssUser, "browser-1"), ssOrigin)
			return err
		}},
		{"forget", func(r Repository) error { return r.ForgetSiteShare(ctx, ssBy(ssUser, "browser-2"), ssOrigin) }},
		{"delete of another's too", func(r Repository) error {
			theirs := share(2, ssUser, ssWS, ssOrigin)
			theirs.BrowserID = "browser-2"
			if _, err := r.UpsertSiteShare(ctx, theirs, ssConn, false); err != nil {
				return err
			}
			_, err := r.DeleteSiteShare(ctx, ssBy(ssUser, "browser-1"), ssOrigin)
			return err
		}},
		{"delete as filed", func(r Repository) error {
			_, err := r.DeleteSiteShareAsFiled(ctx, ssBy(ssUser, "browser-1"), ssOrigin, ssWS)
			return err
		}},
		{"list workspace", func(r Repository) error {
			_, err := r.ListSiteSharesForWorkspace(ctx, ssWS, ssUser)
			return err
		}},
		{"list user", func(r Repository) error {
			_, err := r.ListSiteSharesForUser(ctx, ssUser)
			return err
		}},
		{"get", func(r Repository) error {
			_, err := r.GetSiteShare(ctx, ssWS, ssUser, ssOrigin)
			return err
		}},
		{"always allow", func(r Repository) error {
			_, err := r.AllowSiteTool(ctx, ssWS, ssUser, ssOrigin, "search")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for n := 1; ; n++ {
				db := siteShareDB(t)
				r := New(&mockDB{db: db})
				upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
				ran := failNth(db, n)
				err := tc.call(r)
				if *ran < n {
					if err != nil {
						t.Fatalf("with no failure injected: %v", err)
					}
					if n == 1 {
						t.Fatal("the call ran no statements")
					}
					return
				}
				if !errors.Is(err, errInjected) {
					t.Fatalf("failing statement %d: got %v, want the injected failure", n, err)
				}
			}
		})
	}
}

// A deleted workspace takes its site shares with it, and nobody else's.
func TestDeleteWorkspace_DeletesItsSiteShares(t *testing.T) {
	db := deleteTaskDB(t)
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}, &model.ForkFolder{}, &model.Preset{}, &model.WorkspaceGitSync{}, &model.Memory{}, &model.PushSubscription{}, &model.AgentNote{}, &model.PanoDocTask{}, &model.TaskBlocker{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ssConnect(t, db)
	now := time.Now()
	for _, id := range []int64{ssWS, ssWS2} {
		if err := db.Create(&model.Workspace{ID: id, CreatedAt: now, UpdatedAt: now, UserID: ssUser, Name: "w"}).Error; err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
	}
	r := New(&mockDB{db: db})
	upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
	upsert(t, r, share(2, ssUser, ssWS2, "https://example.com"))

	if _, err := r.DeleteWorkspace(context.Background(), ssWS, ssUser); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	left, err := r.ListSiteSharesForUser(context.Background(), ssUser)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(left) != 1 || left[0].WorkspaceID != ssWS2 {
		t.Errorf("left behind: %+v", left)
	}
}

// A share made again says which fork it was made into, or none, and keeps
// every browser that has announced it.
func TestUpsertSiteShare_TakesTheLatestForkAndKeepsTheHolders(t *testing.T) {
	r := New(&mockDB{db: siteShareDB(t)})
	forked := share(1, ssUser, ssWS, ssOrigin)
	forked.ForkWorkspaceID = ssWS2
	if got := upsert(t, r, forked); got.ForkWorkspaceID != ssWS2 || got.Holders != ",browser-1," {
		t.Fatalf("got %+v", got)
	}
	theirs := share(2, ssUser, ssWS, ssOrigin)
	theirs.BrowserID = "browser-2"
	for range 2 {
		if got := upsert(t, r, theirs); got.ForkWorkspaceID != 0 || got.Holders != ",browser-1,,browser-2," {
			t.Fatalf("got %+v", got)
		}
	}
}

// The revoke of a share leaves one announced since by another browser, or into
// another workspace.
func TestDeleteSiteShareAsFiled(t *testing.T) {
	ctx := context.Background()
	r := New(&mockDB{db: siteShareDB(t)})
	upsert(t, r, share(1, ssUser, ssWS, ssOrigin))
	for name, c := range map[string]struct {
		user    int64
		browser string
		ws      int64
		want    bool
	}{
		"another user":      {ssOther, "browser-1", ssWS, false},
		"another browser":   {ssUser, "browser-2", ssWS, false},
		"another workspace": {ssUser, "browser-1", ssWS2, false},
	} {
		if ok, err := r.DeleteSiteShareAsFiled(ctx, ssBy(c.user, c.browser), ssOrigin, c.ws); err != nil || ok != c.want {
			t.Errorf("%s: delete = %v, %v", name, ok, err)
		}
	}
	if ok, err := r.DeleteSiteShareAsFiled(ctx, ssBy(ssUser, "browser-1"), ssOrigin, ssWS); err != nil || !ok {
		t.Errorf("delete as filed = %v, %v; want true", ok, err)
	}
}

// Every browser that has had a share stays among its holders, however many
// announce it at once, and so does the one of a row older than the holders:
// one lost could not end it.
func TestUpsertSiteShare_KeepsEveryHolder(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}); err != nil {
			t.Fatal(err)
		}
		ssConnect(t, db)
		by := func(browser string) model.SiteShare {
			s := share(1, ssUser, ssWS, ssOrigin)
			s.BrowserID = browser
			return s
		}
		for _, tc := range []struct{ browser, want string }{{"b-1", ",b-1,"}, {"b-10", ",b-1,,b-10,"}} {
			upsert(t, r, by("b-1"))
			if err := db.Model(&model.SiteShare{}).Where("1 = 1").Update("holders", "").Error; err != nil {
				t.Fatal(err)
			}
			if got := upsert(t, r, by(tc.browser)); got.Holders != tc.want {
				t.Fatalf("an old row after %s: %s, want %s", tc.browser, got.Holders, tc.want)
			}
		}
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if _, err := r.UpsertSiteShare(context.Background(), by(fmt.Sprintf("at-once-%d", i)), ssConn, false); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		holders := upsert(t, r, by("b-1")).Holders
		for i := range 8 {
			if want := fmt.Sprintf(",at-once-%d,", i); !strings.Contains(holders, want) {
				t.Errorf("holders %s, want %s", holders, want)
			}
		}
	})
}

// ssStep is one browser's announce, or with into 0 its Stop sharing.
type ssStep struct {
	browser string
	into    int64
	fork    int64
	made    bool
	want    int64 // where the site is shared then, 0 for not
	refused bool  // ErrSiteShareEnded
	forget  bool  // told of the end instead
	gone    int64 // instead, this fork is deleted
}

// A browser not told that its share was ended or moved in another one changes
// nothing by announcing it. It is told once: what it announces after its own
// withdraw, or where the site is now, is taken.
func TestSiteShareEnds(t *testing.T) {
	ctx := context.Background()
	const a, b, c, one, two, three = "b-a", "b-b", "b-c", ssWS, ssWS2, int64(498041479541817999)
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(model.Migrated()...); err != nil {
			t.Fatal(err)
		}
		ssConnect(t, db)
		both := []ssStep{{browser: a, into: one, want: one}, {browser: b, into: one, want: one}}
		for name, steps := range map[string][]ssStep{
			"stopped": {{browser: a}, {browser: b, into: one, refused: true}, {browser: b, into: one, refused: true}, {browser: b},
				{browser: b, into: one, want: one}},
			"stopped, by the one that shared it first": {{browser: a}, {browser: a, into: one, want: one}, {browser: b, into: one, want: one}},
			"stopped, and shared elsewhere here":       {{browser: a}, {browser: b, into: two, want: two}},
			"moved": {{browser: b, into: two, want: two}, {browser: a, into: one, want: two, refused: true},
				{browser: a, into: two, want: two}, {browser: a, into: one, want: one}},
			"moved twice": {{browser: b, into: two, want: two}, {browser: b, into: three, want: three},
				{browser: a, into: one, want: three, refused: true}, {browser: a, into: three, want: three}},
			"moved, then stopped, and known only from a list": {{browser: b, into: two, want: two}, {browser: b},
				{browser: a, into: two, refused: true}, {browser: a, into: one, refused: true}},
			"moved, and told": {{browser: b, into: two, want: two}, {browser: a, forget: true, want: two}, {browser: a, into: one, want: two, refused: true}, {browser: a, want: two},
				{browser: a, into: one, want: one}},
			"moved, and the last to announce told": {{browser: b, forget: true, want: one}, {browser: b}},
			"stopped, and told":                    {{browser: a}, {browser: b, forget: true}, {browser: b, into: one, refused: true}, {browser: b}, {browser: b, into: one, want: one}},
			"moved into a fork that is gone": {{browser: b, into: one, fork: two, want: one}, {gone: two, want: one},
				{browser: a, into: one, want: one}},
			"made, and moved":             {{browser: b, into: two, want: two}, {browser: c, into: one, made: true, want: two, refused: true}},
			"made, and moved into a fork": {{browser: b, into: one, fork: two, want: one}, {browser: c, into: one, made: true, want: one}},
			"moved and back":              {{browser: b, into: two, want: two}, {browser: b, into: one, want: one}, {browser: a, into: one, want: one}},
			"moved into a fork": {{browser: b, into: one, fork: two, want: one}, {browser: a, into: one, want: one, refused: true},
				{browser: a, into: one, fork: two, want: one}},
			"moved, then stopped":                     {{browser: b, into: two, want: two}, {browser: b}, {browser: a, into: one, refused: true}},
			"moved, then stopped by the one not told": {{browser: b, into: two, want: two}, {browser: a}, {browser: b, into: two, refused: true}},
			"never had it":                            {{browser: c, want: one}, {browser: a}, {browser: c, into: one, want: one}},
			"made, and gone":                          {{browser: a}, {browser: c, into: one, made: true, refused: true}},
			"made":                                    {{browser: c, into: one, made: true, want: one}},
		} {
			t.Run(name, func(t *testing.T) {
				for _, m := range []any{&model.SiteShare{}, &model.SiteShareEnd{}} {
					if err := db.Where("1 = 1").Delete(m).Error; err != nil {
						t.Fatal(err)
					}
				}
				theirs := share(99, ssOther, one, ssOrigin)
				theirs.BrowserID = b
				upsert(t, r, theirs)
				for n, step := range append(slices.Clone(both), steps...) {
					var err error
					if step.gone != 0 {
						err = db.Transaction(func(tx *gorm.DB) error {
							if err := tx.Create(&model.Workspace{ID: step.gone, UserID: ssUser, Name: "fork", ForkOfID: one}).Error; err != nil {
								return err
							}
							_, err := deleteWorkspaceRows(tx, step.gone, ssUser)
							return err
						})
					} else if step.forget {
						err = r.ForgetSiteShare(ctx, ssBy(ssUser, step.browser), ssOrigin)
					} else if step.into == 0 {
						_, err = r.DeleteSiteShare(ctx, ssBy(ssUser, step.browser), ssOrigin)
					} else {
						s := share(int64(n+1), ssUser, step.into, ssOrigin)
						s.BrowserID, s.ForkWorkspaceID = step.browser, step.fork
						_, err = r.UpsertSiteShare(ctx, s, ssConn, step.made)
					}
					if errors.Is(err, ErrSiteShareEnded) != step.refused || err != nil && !step.refused {
						t.Fatalf("step %d %+v: %v", n, step, err)
					}
					rows, err := r.ListSiteSharesForUser(ctx, ssUser)
					if err != nil || (len(rows) == 1) != (step.want != 0) || len(rows) == 1 && rows[0].WorkspaceID != step.want {
						t.Fatalf("step %d %+v: %+v, %v", n, step, rows, err)
					}
				}
				if got, err := r.GetSiteShare(ctx, one, ssOther, ssOrigin); err != nil || got.BrowserID != b {
					t.Errorf("another account's: %+v, %v", got, err)
				}
			})
		}
	})
}

// However a stop and the announces of the other browsers meet, the site ends
// up not shared: each announce comes before the stop, or is out of date.
func TestSiteShareEnds_AtOnce(t *testing.T) {
	ctx := context.Background()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}); err != nil {
			t.Fatal(err)
		}
		ssConnect(t, db)
		by := func(id int64, browser string) model.SiteShare {
			s := share(id, ssUser, ssWS, ssOrigin)
			s.BrowserID = browser
			return s
		}
		for round := range int64(25) {
			for i := range int64(5) {
				upsert(t, r, by(round*100+i, fmt.Sprintf("b-%d", i)))
			}
			var wg sync.WaitGroup
			for i := range int64(4) {
				wg.Go(func() {
					for n := range int64(3) {
						if _, err := r.UpsertSiteShare(ctx, by(round*100+10*(i+1)+n, fmt.Sprintf("b-%d", i)), ssConn, false); err != nil && !errors.Is(err, ErrSiteShareEnded) {
							t.Error(err)
						}
					}
				})
			}
			wg.Go(func() {
				if ok, err := r.DeleteSiteShare(ctx, ssBy(ssUser, "b-4"), ssOrigin); !ok || err != nil {
					t.Errorf("stop: %v, %v", ok, err)
				}
			})
			wg.Wait()
			if rows, err := r.ListSiteSharesForUser(ctx, ssUser); err != nil || len(rows) != 0 {
				t.Fatalf("round %d: still shared %+v, %v", round, rows, err)
			}
			for i := range 4 {
				if _, err := r.DeleteSiteShare(ctx, ssBy(ssUser, fmt.Sprintf("b-%d", i)), ssOrigin); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

// Only the latest connection of a browser writes. One that is stored later
// than the next began is not the latest.
func TestSiteBrowser_OnlyTheLatestConnectionWrites(t *testing.T) {
	ctx := context.Background()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}); err != nil {
			t.Fatal(err)
		}
		on := func(user int64, browser string, id int64) model.SiteBrowser {
			return model.SiteBrowser{UserID: user, BrowserID: browser, ConnectionID: id}
		}
		for _, c := range []struct {
			by  model.SiteBrowser
			old bool
		}{{by: on(ssUser, "browser-1", 5)}, {by: on(ssUser, "browser-1", 7)}, {by: on(ssUser, "browser-1", 6), old: true},
			{by: on(ssUser, "browser-1", 7), old: true}, {by: on(ssOther, "browser-1", 5)}, {by: on(ssUser, "browser-2", 5)}} {
			if err := r.ConnectSiteBrowser(ctx, c.by); errors.Is(err, ErrSiteConnectionOld) != c.old || err != nil && !c.old {
				t.Fatalf("connect %+v: %v", c.by, err)
			}
		}
		write := func(by model.SiteBrowser) []error {
			s := share(1, by.UserID, ssWS, ssOrigin)
			s.BrowserID = by.BrowserID
			_, up := r.UpsertSiteShare(ctx, s, by.ConnectionID, false)
			_, filed := r.DeleteSiteShareAsFiled(ctx, by, ssOrigin, ssWS2)
			forget := r.ForgetSiteShare(ctx, by, ssOrigin)
			_, del := r.DeleteSiteShare(ctx, by, ssOrigin)
			return []error{up, filed, forget, del}
		}
		for _, err := range write(on(ssUser, "browser-1", 7)) {
			if err != nil {
				t.Errorf("the latest: %v", err)
			}
		}
		for _, by := range []model.SiteBrowser{on(ssUser, "browser-1", 5), on(ssUser, "browser-1", 6), on(ssUser, "browser-3", 5)} {
			for n, err := range write(by) {
				if !errors.Is(err, ErrSiteConnectionOld) {
					t.Errorf("%+v: write %d: %v", by, n, err)
				}
			}
		}
	})
}

// An id from a clock that ran ahead does not refuse the browser for as long as
// it was ahead. One made a little later than this connection still does.
func TestConnectSiteBrowser_AfterAClockThatRanAhead(t *testing.T) {
	ctx := context.Background()
	ids, err := idgen.New(1)
	if err != nil {
		t.Fatal(err)
	}
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.SiteBrowser{}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			ahead time.Duration
			want  error
		}{{3 * time.Hour, nil}, {61 * time.Second, nil}, {59 * time.Second, ErrSiteConnectionOld}} {
			by := model.SiteBrowser{UserID: ssUser, BrowserID: tc.ahead.String(), ConnectionID: ids.NextID()}
			early := by
			early.ConnectionID += tc.ahead.Milliseconds() << 23
			if err := r.ConnectSiteBrowser(ctx, early); err != nil {
				t.Fatal(err)
			}
			if err := r.ConnectSiteBrowser(ctx, by); !errors.Is(err, tc.want) {
				t.Errorf("%s ahead: %v, want %v", tc.ahead, err, tc.want)
			}
			// What the clock that ran ahead numbered writes no more.
			if _, err := r.DeleteSiteShare(ctx, early, ssOrigin); tc.want == nil && !errors.Is(err, ErrSiteConnectionOld) {
				t.Errorf("%s ahead, a write by the replaced one: %v", tc.ahead, err)
			}
		}
	})
}
