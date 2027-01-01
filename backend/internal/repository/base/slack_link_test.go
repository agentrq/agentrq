// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

// slackLinks makes workspaces 1 and 2 of account 100 and 3 of account 200,
// and links them as given.
func slackLinks(t *testing.T, db *gorm.DB, links ...model.SlackWorkspaceLink) {
	t.Helper()
	if err := db.AutoMigrate(&model.SlackWorkspaceLink{}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, db, &model.Workspace{ID: 1, UserID: 100}, &model.Workspace{ID: 2, UserID: 100}, &model.Workspace{ID: 3, UserID: 200})
	for _, l := range links {
		mustCreate(t, db, &l)
	}
}

func TestClaimSlackWorkspaceLink(t *testing.T) {
	link := func(ws int64, team, channel string) model.SlackWorkspaceLink {
		return model.SlackWorkspaceLink{WorkspaceID: ws, OwnerID: map[int64]int64{1: 100, 2: 100, 3: 200}[ws], TeamID: team, SlackChannelID: channel}
	}
	inOrg := func(l model.SlackWorkspaceLink) model.SlackWorkspaceLink { l.EnterpriseID = new("E1"); return l }
	noOrg := func(l model.SlackWorkspaceLink) model.SlackWorkspaceLink { l.EnterpriseID = new(""); return l }
	const unknownTeam, unknownInstall = "an organisation-wide install, beside a team whose organisation is not known", "a team whose organisation is not known, beside an organisation-wide install"
	byHand := map[string]bool{unknownTeam: false, unknownInstall: false}
	for _, tc := range []struct {
		name  string
		there []model.SlackWorkspaceLink
		claim model.SlackWorkspaceLink
		want  bool // of a channel set by hand too, but for these
	}{
		{"a free channel", nil, link(3, "T1", "C1"), true},
		{"another account's in the team", []model.SlackWorkspaceLink{link(1, "T1", "C1")}, link(3, "T1", "C1"), false},
		{"another account's in another team", []model.SlackWorkspaceLink{link(1, "T2", "C1")}, link(3, "T1", "C1"), true},
		{"another account's in a team not known", []model.SlackWorkspaceLink{link(1, "", "C1")}, link(3, "T1", "C1"), false},
		{"a team not known, on another account's", []model.SlackWorkspaceLink{link(1, "T1", "C1")}, link(3, "", "C1"), false},
		{"another account's organisation-wide install", []model.SlackWorkspaceLink{link(1, "E1", "C1")}, inOrg(link(3, "T1", "C1")), false},
		{"an organisation-wide install, over another account's team", []model.SlackWorkspaceLink{inOrg(link(1, "T1", "C1"))}, inOrg(link(3, "E1", "C1")), false},
		{"another team of the organisation", []model.SlackWorkspaceLink{inOrg(link(1, "T2", "C1"))}, inOrg(link(3, "T1", "C1")), true},
		{"the account's own", []model.SlackWorkspaceLink{link(1, "T1", "C1")}, link(2, "T1", "C1"), true},
		{"a deleted workspace's", []model.SlackWorkspaceLink{link(9, "T1", "C1")}, link(3, "T1", "C1"), true},
		{"an organisation-wide install, beside a team of no organisation", []model.SlackWorkspaceLink{noOrg(link(1, "T1", "C1"))}, inOrg(link(3, "E1", "C1")), true},
		{"a team of no organisation, beside an organisation-wide install", []model.SlackWorkspaceLink{inOrg(link(1, "E1", "C1"))}, noOrg(link(3, "T1", "C1")), true},
		{unknownTeam, []model.SlackWorkspaceLink{link(1, "T1", "C1")}, inOrg(link(3, "E1", "C1")), true},
		{unknownInstall, []model.SlackWorkspaceLink{inOrg(link(1, "E1", "C1"))}, link(3, "T1", "C1"), true},
		{"another channel", []model.SlackWorkspaceLink{link(1, "T1", "C2")}, link(3, "T1", "C1"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				before := tc.claim
				before.SlackChannelID = "C0"
				slackLinks(t, db, append(tc.there, before)...)
				for how, claim := range map[string]func() (bool, error){
					"link": func() (bool, error) { return r.ClaimSlackWorkspaceLink(context.Background(), tc.claim) },
					"channel": func() (bool, error) {
						return r.ClaimSlackWorkspaceChannel(context.Background(), tc.claim.WorkspaceID, "C1", "ops", false)
					},
				} {
					if err := db.Save(&before).Error; err != nil {
						t.Fatal(err)
					}
					wanted := tc.want
					if differs, ok := byHand[tc.name]; ok && how == "channel" {
						wanted = differs
					}
					got, err := claim()
					if got != wanted || err != nil {
						t.Errorf("%s: claimed %v, %v; want %v", how, got, err, wanted)
					}
					saved, err := r.GetSlackWorkspaceLink(context.Background(), tc.claim.WorkspaceID)
					if want := map[bool]string{true: "C1", false: "C0"}[wanted]; err != nil || saved.SlackChannelID != want || saved.TeamID != tc.claim.TeamID {
						t.Errorf("%s: saved %+v, %v; want channel %s", how, saved, err, want)
					}
				}
			})
		})
	}
}

// Two accounts that claim one channel at once: one gets it.
func TestClaimSlackWorkspaceLinkAtOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		slackLinks(t, db)
		for range 20 {
			var wg sync.WaitGroup
			got := make([]bool, 2)
			for i, ws := range []int64{1, 3} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					if got[i], err = r.ClaimSlackWorkspaceLink(context.Background(), model.SlackWorkspaceLink{WorkspaceID: ws, OwnerID: map[int64]int64{1: 100, 3: 200}[ws], TeamID: "T1", SlackChannelID: "C1"}); err != nil {
						t.Error(err)
					}
				}()
			}
			wg.Wait()
			if got[0] == got[1] {
				t.Fatalf("claimed %v, want one", got)
			}
			db.Where("1 = 1").Delete(&model.SlackWorkspaceLink{})
		}
	})
}

func TestClaimSlackWorkspaceLinkThatCannotBeRead(t *testing.T) {
	db, r := crudDB(t)
	mustCreate(t, db, &model.Workspace{ID: 1, UserID: 100})
	if err := db.Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ClaimSlackWorkspaceChannel(context.Background(), 1, "C1", "ops", false); ok || !errors.Is(err, ErrNotFound) {
		t.Errorf("no link: claimed %v, %v", ok, err)
	}
	mustCreate(t, db, &model.SlackWorkspaceLink{WorkspaceID: 1})
	if ok, err := r.ClaimSlackWorkspaceLink(context.Background(), model.SlackWorkspaceLink{WorkspaceID: 1, SlackChannelID: "C1"}); ok || err == nil {
		t.Errorf("claimed %v, %v", ok, err)
	}
	if ok, err := r.ClaimSlackWorkspaceChannel(context.Background(), 1, "C1", "ops", false); ok || err == nil {
		t.Errorf("claimed the channel %v, %v", ok, err)
	}
}

// A deleted workspace takes its link, and the bot token in it, along.
func TestDeleteWorkspace_DeletesItsSlackLink(t *testing.T) {
	db, r := forkDB(t)
	mustCreate(t, db, &model.Workspace{ID: 1, UserID: 100}, &model.Workspace{ID: 2, UserID: 100},
		&model.SlackWorkspaceLink{WorkspaceID: 1, AccessToken: "enc"}, &model.SlackWorkspaceLink{WorkspaceID: 2, AccessToken: "enc"})
	if _, err := r.DeleteWorkspace(context.Background(), 1, 100); err != nil {
		t.Fatal(err)
	}
	if gone, kept := countRows(db, &model.SlackWorkspaceLink{}, "workspace_id = 1"), countRows(db, &model.SlackWorkspaceLink{}, "workspace_id = 2"); gone != 0 || kept != 1 {
		t.Errorf("links left: %d of the deleted workspace, %d of the other", gone, kept)
	}
}

// The oldest workspace's first, and none of a workspace that is gone.
func TestListSlackWorkspaceLinksByChannel(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		slackLinks(t, db, model.SlackWorkspaceLink{WorkspaceID: 3, TeamID: "T2", SlackChannelID: "C1"}, model.SlackWorkspaceLink{WorkspaceID: 1, TeamID: "T1", SlackChannelID: "C1"},
			model.SlackWorkspaceLink{WorkspaceID: 2, SlackChannelID: "C2"}, model.SlackWorkspaceLink{WorkspaceID: 9, SlackChannelID: "C1"})
		links, err := r.ListSlackWorkspaceLinksByChannel(context.Background(), "C1")
		if err != nil || len(links) != 2 || links[0].WorkspaceID != 1 || links[0].TeamID != "T1" || links[0].UserID != 100 || links[1].WorkspaceID != 3 || links[1].UserID != 200 {
			t.Errorf("links = %+v, %v", links, err)
		}
	})
}

func TestDeleteSlackWorkspaceLinkTo(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		slackLinks(t, db, model.SlackWorkspaceLink{WorkspaceID: 1, SlackChannelID: "C1"}, model.SlackWorkspaceLink{WorkspaceID: 3, SlackChannelID: "C2"})
		for _, tc := range []struct {
			channel string
			left    int64
		}{{"C2", 1}, {"C1", 0}} {
			if err := r.DeleteSlackWorkspaceLinkTo(context.Background(), 1, tc.channel); err != nil {
				t.Fatal(err)
			}
			if own, other := countRows(db, &model.SlackWorkspaceLink{}, "workspace_id = 1"), countRows(db, &model.SlackWorkspaceLink{}, "workspace_id = 3"); own != tc.left || other != 1 {
				t.Errorf("after %s: %d and %d links", tc.channel, own, other)
			}
		}
	})
}

// Only a link that lacks its team or its organisation gets them, and its token
// stays as it is.
func TestSetSlackWorkspaceTeam(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		slackLinks(t, db, model.SlackWorkspaceLink{WorkspaceID: 1, AccessToken: "sealed"}, model.SlackWorkspaceLink{WorkspaceID: 2, TeamID: "T1", EnterpriseID: new(""), AccessToken: "sealed"},
			model.SlackWorkspaceLink{WorkspaceID: 3, TeamID: "T1", AccessToken: "sealed"})
		// An answer about a token the link no longer has is of another install.
		if err := r.SetSlackWorkspaceTeam(context.Background(), 1, "replaced", "T9", "E9"); err != nil {
			t.Fatal(err)
		}
		if l, err := r.GetSlackWorkspaceLink(context.Background(), 1); err != nil || l.TeamID != "" || l.EnterpriseID != nil {
			t.Errorf("written over another install: %+v, %v", l, err)
		}
		for ws, want := range map[int64]string{1: "E1", 2: "T1", 3: "E1"} {
			if err := r.SetSlackWorkspaceTeam(context.Background(), ws, "sealed", "E1", "E1"); err != nil {
				t.Fatal(err)
			}
			if l, err := r.GetSlackWorkspaceLink(context.Background(), ws); err != nil || l.TeamID != want || l.AccessToken != "sealed" || l.EnterpriseID == nil || (*l.EnterpriseID == "E1") != (ws != 2) {
				t.Errorf("link %d = %+v, %v", ws, l, err)
			}
		}
	})
}

// A link whose workspace is gone is listed apart, and deleted only while it
// is still gone.
func TestSlackLinksOfGoneWorkspaces(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		slackLinks(t, db,
			model.SlackWorkspaceLink{WorkspaceID: 1, TeamID: "T1", AccessToken: "one"},
			model.SlackWorkspaceLink{WorkspaceID: 8, TeamID: "T1", AccessToken: "eight"},
			model.SlackWorkspaceLink{WorkspaceID: 9, TeamID: "T2", AccessToken: "nine"})

		there, err := r.ListSlackWorkspaceLinks(ctx)
		if err != nil || len(there) != 1 || there[0].WorkspaceID != 1 || there[0].UserID != 100 || there[0].AccessToken != "one" {
			t.Errorf("links of workspaces there: %+v, %v", there, err)
		}
		for after, want := range map[int64][]int64{0: {8}, 8: {9}, 9: nil} {
			gone, err := r.ListSlackWorkspaceLinksWithoutWorkspace(ctx, after, 1)
			var ids []int64
			for _, l := range gone {
				ids = append(ids, l.WorkspaceID)
			}
			if err != nil || !slices.Equal(ids, want) {
				t.Errorf("after %d: %v, %v; want %v", after, ids, err, want)
			}
		}
		for _, tc := range []struct {
			name string
			call func() (bool, error)
			want bool
		}{
			{"a workspace that is there", func() (bool, error) { return r.DeleteSlackWorkspaceLinkWithoutWorkspace(ctx, 1) }, false},
			{"a workspace that is gone", func() (bool, error) { return r.DeleteSlackWorkspaceLinkWithoutWorkspace(ctx, 8) }, true},
			{"gone already", func() (bool, error) { return r.DeleteSlackWorkspaceLinkWithoutWorkspace(ctx, 8) }, false},
			{"a token replaced since", func() (bool, error) { return r.DeleteSlackWorkspaceLinkWithToken(ctx, 1, "older") }, false},
			{"the token it holds", func() (bool, error) { return r.DeleteSlackWorkspaceLinkWithToken(ctx, 1, "one") }, true},
		} {
			if got, err := tc.call(); err != nil || got != tc.want {
				t.Errorf("%s: %v, %v", tc.name, got, err)
			}
		}
		if n := countRows(db, &model.SlackWorkspaceLink{}, "1 = 1"); n != 1 {
			t.Errorf("%d links left, want workspace 9's", n)
		}
	})
}

// A connect writes over the link it read, and over no other.
func TestReplaceSlackWorkspaceLink(t *testing.T) {
	old := model.SlackWorkspaceLink{WorkspaceID: 3, TeamID: "T1", SlackChannelID: "C0", SlackChannelName: "ops", AccessToken: "old", BotUserID: "B1"}
	added := model.SlackWorkspaceLink{WorkspaceID: 3, TeamID: "T1", SlackChannelID: "C0", SlackChannelName: "ops", AccessToken: "new", TokenNonce: "n", BotUserID: "B2", EnterpriseID: new("E1"), AutoCreated: true}
	moved, channel := added, added
	moved.TeamID, channel.SlackChannelID = "T2", "C1"
	others := func(team, channel string) model.SlackWorkspaceLink {
		return model.SlackWorkspaceLink{WorkspaceID: 1, TeamID: team, SlackChannelID: channel}
	}
	for name, tc := range map[string]struct {
		others []model.SlackWorkspaceLink
		change map[string]any // made after old was read; nil for a disconnect
		link   model.SlackWorkspaceLink
		saved  bool
		err    error
	}{
		"as it was read":                  {link: added, change: map[string]any{}, saved: true},
		"to a new channel":                {link: channel, change: map[string]any{}, saved: true},
		"disconnected":                    {link: added, err: ErrNotFound},
		"connected again":                 {link: added, change: map[string]any{"access_token": "third"}, err: ErrNotFound},
		"another channel":                 {link: added, change: map[string]any{"slack_channel_id": "C9"}, err: ErrNotFound},
		"a channel taken":                 {link: channel, change: map[string]any{}, others: []model.SlackWorkspaceLink{others("T1", "C1")}},
		"a team where it is taken":        {link: moved, change: map[string]any{}, others: []model.SlackWorkspaceLink{others("T2", "C0")}},
		"its own channel, shared by hand": {link: added, change: map[string]any{}, others: []model.SlackWorkspaceLink{others("T1", "C0")}, saved: true},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				ctx := context.Background()
				slackLinks(t, db, append(tc.others, old)...)
				switch {
				case tc.change == nil:
					if err := r.DeleteSlackWorkspaceLink(ctx, 3); err != nil {
						t.Fatal(err)
					}
				case len(tc.change) > 0:
					if err := db.Model(&model.SlackWorkspaceLink{}).Where("workspace_id = ?", 3).Updates(tc.change).Error; err != nil {
						t.Fatal(err)
					}
				}
				was, wasErr := r.GetSlackWorkspaceLink(ctx, 3)
				saved, err := r.ReplaceSlackWorkspaceLink(ctx, tc.link, old)
				if saved != tc.saved || !errors.Is(err, tc.err) {
					t.Fatalf("saved %v, %v; want %v, %v", saved, err, tc.saved, tc.err)
				}
				want, wantErr := was, wasErr
				if tc.saved {
					want, wantErr = tc.link, nil
				}
				got, err := r.GetSlackWorkspaceLink(ctx, 3)
				if !errors.Is(err, wantErr) || !reflect.DeepEqual(got, want) {
					t.Errorf("there is %+v, %v; want %+v, %v", got, err, want, wantErr)
				}
			})
		})
	}
}

// A claim whose write failed is no claim, whatever it counted.
func TestClaimSlackFilesNoticeNotCommitted(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.SlackTaskThread{}); err != nil {
			t.Fatal(err)
		}
		if err := r.UpsertSlackTaskThread(ctx, model.SlackTaskThread{TaskID: 1, WorkspaceID: 7, SlackChannelID: "C1", ThreadTS: "1.1"}); err != nil {
			t.Fatal(err)
		}
		failed := errors.New("commit")
		if err := db.Callback().Update().After("gorm:update").Register("test:fail", func(tx *gorm.DB) { _ = tx.AddError(failed) }); err != nil {
			t.Fatal(err)
		}
		if first, err := r.ClaimSlackFilesNotice(ctx, 1); first || !errors.Is(err, failed) {
			t.Errorf("claimed %v, %v", first, err)
		}
	})
}

// One caller a thread may say that files cannot be read.
func TestClaimSlackFilesNotice(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.SlackTaskThread{}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []int64{1, 2} {
			if err := r.UpsertSlackTaskThread(ctx, model.SlackTaskThread{TaskID: id, WorkspaceID: 7, SlackChannelID: "C1", ThreadTS: "1.1"}); err != nil {
				t.Fatal(err)
			}
		}
		claim := func(id int64) bool {
			first, err := r.ClaimSlackFilesNotice(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return first
		}
		if got := []bool{claim(1), claim(1), claim(2), claim(3)}; !slices.Equal(got, []bool{true, false, true, false}) {
			t.Errorf("claims %v", got)
		}
		if err := r.ReleaseSlackFilesNotice(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if got := []bool{claim(1), claim(2)}; !slices.Equal(got, []bool{true, false}) {
			t.Errorf("claims after a release of the first %v", got)
		}
	})
}
