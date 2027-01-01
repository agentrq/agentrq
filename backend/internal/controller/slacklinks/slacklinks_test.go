// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slacklinks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	slackapi "github.com/slack-go/slack"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testKey = "0123456789abcdef0123456789abcdef"

const errDown = fakeErr("database unavailable")

type fakeErr string

func (e fakeErr) Error() string { return string(e) }

// fakeSlack records the tokens it is asked to end.
type fakeSlack struct {
	slacksvc.Service
	off    bool
	answer error
	first  []error // the answers before answer
	onCall func()

	mu    sync.Mutex
	ended []string
}

func (f *fakeSlack) IsEnabled() bool { return !f.off }

func (f *fakeSlack) RevokeToken(ctx context.Context, token string) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("a call to Slack with no deadline")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, token)
	if f.onCall != nil {
		f.onCall()
	}
	if len(f.first) > 0 {
		answer := f.first[0]
		f.first = f.first[1:]
		return answer
	}
	return f.answer
}

func (f *fakeSlack) tokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.ended)
	slices.Sort(out)
	return out
}

type conn struct{ db *gorm.DB }

func (c conn) Conn(context.Context) *gorm.DB { return c.db }
func (c conn) Close(context.Context)         {}

func open(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// eachDB runs test on a SQLite file, and on a database of its own on the
// Postgres AGENTRQ_TEST_POSTGRES_DSN names, when it is set.
func eachDB(t *testing.T, test func(t *testing.T, db *gorm.DB, repo base.Repository)) {
	t.Helper()
	run := func(t *testing.T, db *gorm.DB) {
		if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.SlackWorkspaceLink{}); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		test(t, db, base.New(conn{db}))
	}
	t.Run("sqlite", func(t *testing.T) {
		run(t, open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "links.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")))
	})
	t.Run("postgres", func(t *testing.T) {
		server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
		if server == "" {
			t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
		}
		admin := open(t, postgres.Open(server))
		name := fmt.Sprintf("slack_links_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatalf("create database: %v", err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
		run(t, open(t, postgres.Open(server+" dbname="+name)))
	})
}

// link is a link of a workspace of the account of the same number, holding
// token, in team, and of the organisation org when it is not "-".
func link(t *testing.T, id int64, token, team, org string) model.SlackWorkspaceLink {
	t.Helper()
	l := model.SlackWorkspaceLink{WorkspaceID: id, TeamID: team, SlackChannelID: fmt.Sprintf("C%d", id)}
	if org != "-" {
		l.EnterpriseID = &org
	}
	if token != "" {
		var err error
		if l.AccessToken, l.TokenNonce, err = (security.Keys{Current: testKey}).Encrypt(token); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// store saves each link, with its workspace unless it is one of gone.
func store(t *testing.T, db *gorm.DB, gone []int64, links ...model.SlackWorkspaceLink) {
	t.Helper()
	for _, l := range links {
		if err := db.Create(&l).Error; err != nil {
			t.Fatal(err)
		}
		if slices.Contains(gone, l.WorkspaceID) {
			continue
		}
		if err := db.Create(&model.Workspace{ID: l.WorkspaceID, UserID: l.WorkspaceID}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func stored(t *testing.T, db *gorm.DB) []int64 {
	t.Helper()
	var ids []int64
	if err := db.Model(&model.SlackWorkspaceLink{}).Order("workspace_id").Pluck("workspace_id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	out := &syncBuffer{}
	was := zlog.Logger
	zlog.Logger = zerolog.New(out)
	t.Cleanup(func() { zlog.Logger = was })
	return out
}

func newController(repo base.Repository, slack *fakeSlack) Controller {
	return New(Params{Repository: repo, SlackSvc: slack, TokenKey: testKey})
}

func TestEndEndsATokenOnlyWhereNoLinkThatStaysMayUseItsBot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		links func(t *testing.T) []model.SlackWorkspaceLink
		going []int64
		want  []string
	}{
		{"the only link", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", "")}
		}, []int64{1}, []string{"a"}},
		{"a token two workspaces share, one deleted", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", ""), link(t, 2, "a", "T1", "")}
		}, []int64{1}, nil},
		{"another token of the same team", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", ""), link(t, 2, "b", "T1", "")}
		}, []int64{1}, nil},
		{"both of them go", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", ""), link(t, 2, "a", "T1", "")}
		}, []int64{1, 2}, []string{"a", "a"}},
		{"another team stays", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", ""), link(t, 2, "b", "T2", "")}
		}, []int64{1}, []string{"a"}},
		{"a link that stays has no team known", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", ""), link(t, 2, "b", "", "-")}
		}, []int64{1}, nil},
		{"the one that goes has no team known", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "", "-"), link(t, 2, "b", "T2", "")}
		}, []int64{1}, nil},
		{"no team known, and no other link", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "", "-")}
		}, []int64{1}, []string{"a"}},
		{"an organisation-wide install goes, a team of it stays", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "E1", "E1"), link(t, 2, "b", "T1", "E1")}
		}, []int64{1}, nil},
		{"a team goes, its organisation-wide install stays", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", "E1"), link(t, 2, "b", "E1", "E1")}
		}, []int64{1}, nil},
		{"a team whose organisation is not known may be of the install's", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "E1", "E1"), link(t, 2, "b", "T1", "-")}
		}, []int64{1}, nil},
		{"a team of no organisation", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "E1", "E1"), link(t, 2, "b", "T1", "")}
		}, []int64{1}, []string{"a"}},
		{"another team of the same organisation", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "a", "T1", "E1"), link(t, 2, "b", "T2", "E1")}
		}, []int64{1}, []string{"a"}},
		{"a link with no token", func(t *testing.T) []model.SlackWorkspaceLink {
			return []model.SlackWorkspaceLink{link(t, 1, "", "T1", "")}
		}, []int64{1}, nil},
		{"a token no key opens", func(t *testing.T) []model.SlackWorkspaceLink {
			l := link(t, 1, "a", "T1", "")
			l.AccessToken = "not a token"
			return []model.SlackWorkspaceLink{l}
		}, []int64{1}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
				store(t, db, nil, tc.links(t)...)
				slack := &fakeSlack{}
				newController(repo, slack).End(context.Background(), func(l entity.SlackLink) bool {
					return slices.Contains(tc.going, l.WorkspaceID)
				})
				if got := slack.tokens(); !slices.Equal(got, tc.want) {
					t.Errorf("ended %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestEndReplacedEndsATokenNoLinkLeftMayUse(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		store(t, db, nil, link(t, 1, "new", "T2", ""))
		slack := &fakeSlack{}
		c := newController(repo, slack)
		for _, old := range []struct{ token, team string }{{"old", "T1"}, {"shared", "T2"}} {
			l := link(t, 1, old.token, old.team, "")
			c.EndReplaced(context.Background(), entity.SlackLink{WorkspaceID: 1, TeamID: old.team, Token: l.AccessToken, TokenNonce: l.TokenNonce})
		}
		if got := slack.tokens(); !slices.Equal(got, []string{"old"}) {
			t.Errorf("ended %v", got)
		}
	})
}

func TestEndSaysNothingOfADeadTokenAndGoesOnWhenSlackFails(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer error
		logged bool
	}{
		{"ended", nil, false},
		{"dead already", errors.New("slack: auth revoke: token_revoked"), false},
		{"no answer in time", context.DeadlineExceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
				store(t, db, nil, link(t, 1, "xoxb-secret", "T1", ""))
				log := captureLog(t)
				newController(repo, &fakeSlack{answer: tc.answer}).End(context.Background(), func(entity.SlackLink) bool { return true })
				if got := log.String(); strings.Contains(got, "could not end") != tc.logged || strings.Contains(got, "xoxb-secret") {
					t.Errorf("log %q", got)
				}
			})
		})
	}
}

func TestSweepRemovesOnlyTheLinksOfWorkspacesThatAreGone(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		// 2 is gone and its team has nothing left; 3 is gone and shares its
		// token with 1; 4 and 5 are gone, and shared theirs.
		store(t, db, []int64{2, 3, 4, 5},
			link(t, 1, "xoxb-one", "T1", ""), link(t, 2, "xoxb-two", "T2", ""), link(t, 3, "xoxb-one", "T1", ""),
			link(t, 4, "xoxb-four", "T4", ""), link(t, 5, "xoxb-four", "T4", ""))
		was := sweepBatch
		sweepBatch = 2
		t.Cleanup(func() { sweepBatch = was })
		slack, log := &fakeSlack{}, captureLog(t)
		c := newController(repo, slack)

		c.Sweep(context.Background())

		if got := stored(t, db); !slices.Equal(got, []int64{1}) {
			t.Fatalf("links left: %v", got)
		}
		// 4 is ended while 5 is still stored: only a link with a workspace stays.
		if got, want := slack.tokens(), []string{"xoxb-four", "xoxb-four", "xoxb-two"}; !slices.Equal(got, want) {
			t.Errorf("ended %v, want %v", got, want)
		}
		if got := log.String(); !strings.Contains(got, `"removed":4`) || strings.Count(got, `"workspace.slack.sweep"`) != 4 || strings.Contains(got, "xoxb") {
			t.Errorf("log: %s", got)
		}

		log = captureLog(t)
		c.Sweep(context.Background())
		if got := log.String(); got != "" {
			t.Errorf("a second sweep logged %s", got)
		}
	})
}

func TestSweepWithSlackOffStillRemovesTheLinks(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		store(t, db, []int64{1}, link(t, 1, "a", "T1", ""))
		slack := &fakeSlack{off: true}
		newController(repo, slack).Sweep(context.Background())
		if got := stored(t, db); len(got) != 0 || len(slack.tokens()) != 0 {
			t.Errorf("left %v, ended %v", got, slack.tokens())
		}
	})
}

func TestSweepCutShortGoesOnAtTheNextStart(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		store(t, db, []int64{1, 2, 3}, link(t, 1, "a", "T1", ""), link(t, 2, "b", "T2", ""), link(t, 3, "c", "T3", ""))
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		captureLog(t)
		newController(repo, &fakeSlack{onCall: stop}).Sweep(ctx)
		if got := stored(t, db); len(got) == 0 {
			t.Fatal("a stopped sweep went on")
		}
		newController(repo, &fakeSlack{}).Sweep(context.Background())
		if got := stored(t, db); len(got) != 0 {
			t.Errorf("links left: %v", got)
		}
	})
}

func TestTwoServersSweepingAtOnceRemoveEachLinkOnce(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		const n = 40
		links := []model.SlackWorkspaceLink{link(t, 1000, "living", "T0", "")}
		var gone []int64
		for id := int64(1); id <= n; id++ {
			links = append(links, link(t, id, fmt.Sprintf("t%d", id), fmt.Sprintf("T%d", id), ""))
			gone = append(gone, id)
		}
		store(t, db, gone, links...)
		was := sweepBatch
		sweepBatch = 3
		t.Cleanup(func() { sweepBatch = was })
		slack, log := &fakeSlack{}, captureLog(t)

		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				newController(repo, slack).Sweep(context.Background())
			}()
		}
		close(start)
		wg.Wait()

		if got := stored(t, db); !slices.Equal(got, []int64{1000}) {
			t.Fatalf("links left: %v", got)
		}
		if got := strings.Count(log.String(), `"workspace.slack.sweep"`); got != n {
			t.Errorf("%d removals audited, want %d", got, n)
		}
		if slices.Contains(slack.tokens(), "living") {
			t.Error("ended the living link's token")
		}
	})
}

func TestSweepWaitsOutSlacksRateLimit(t *testing.T) {
	limited := func(wait time.Duration) error { return &slackapi.RateLimitedError{RetryAfter: wait} }
	for _, tc := range []struct {
		name  string
		slack *fakeSlack
		calls int
	}{
		{"once", &fakeSlack{first: []error{limited(time.Millisecond)}}, 2},
		// The link goes all the same.
		{"every time", &fakeSlack{answer: limited(time.Millisecond)}, revokeTries},
		{"for longer than it waits", &fakeSlack{first: []error{limited(time.Hour)}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
				was := maxRetryWait
				maxRetryWait = 20 * time.Millisecond
				t.Cleanup(func() { maxRetryWait = was })
				store(t, db, []int64{1}, link(t, 1, "a", "T1", ""))
				slack := &fakeSlack{answer: tc.slack.answer, first: slices.Clone(tc.slack.first)}
				captureLog(t)
				newController(repo, slack).Sweep(context.Background())
				if got := stored(t, db); len(got) != 0 || len(slack.tokens()) != tc.calls {
					t.Errorf("left %v after %d calls, want %d", got, len(slack.tokens()), tc.calls)
				}
			})
		})
	}
}

// A server stopping while it waits keeps the link, and its token, for the next
// start.
func TestSweepStoppedWhileWaitingKeepsTheLink(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB, repo base.Repository) {
		store(t, db, []int64{1}, link(t, 1, "a", "T1", ""))
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		captureLog(t)
		slack := &fakeSlack{answer: &slackapi.RateLimitedError{RetryAfter: time.Hour}, onCall: stop}
		newController(repo, slack).Sweep(ctx)
		if got := stored(t, db); !slices.Equal(got, []int64{1}) || len(slack.tokens()) != 1 {
			t.Errorf("left %v after %d calls", got, len(slack.tokens()))
		}
	})
}

func TestWhatCannotBeReadOrRemovedIsLoggedAndLeft(t *testing.T) {
	orphan := model.SlackWorkspaceLink{WorkspaceID: 7}
	for _, tc := range []struct {
		name   string
		expect func(r *mock_repository.MockRepository)
		run    func(c Controller)
		want   string
	}{
		{"the links, before a deletion", func(r *mock_repository.MockRepository) {
			r.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, errDown).Times(2)
		}, func(c Controller) {
			c.End(context.Background(), func(entity.SlackLink) bool { return true })
			c.EndReplaced(context.Background(), entity.SlackLink{WorkspaceID: 7})
		}, "no token is ended"},
		{"the links of gone workspaces", func(r *mock_repository.MockRepository) {
			r.EXPECT().ListSlackWorkspaceLinksWithoutWorkspace(gomock.Any(), int64(0), sweepBatch).Return(nil, errDown)
		}, func(c Controller) { c.Sweep(context.Background()) }, "could not look for links"},
		{"the links that stay, in a sweep", func(r *mock_repository.MockRepository) {
			r.EXPECT().ListSlackWorkspaceLinksWithoutWorkspace(gomock.Any(), int64(0), sweepBatch).Return([]model.SlackWorkspaceLink{orphan}, nil)
			r.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, errDown)
		}, func(c Controller) { c.Sweep(context.Background()) }, "no token is ended"},
		{"one of them, deleted", func(r *mock_repository.MockRepository) {
			r.EXPECT().ListSlackWorkspaceLinksWithoutWorkspace(gomock.Any(), int64(0), sweepBatch).Return([]model.SlackWorkspaceLink{orphan}, nil)
			r.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
			r.EXPECT().DeleteSlackWorkspaceLinkWithoutWorkspace(gomock.Any(), int64(7)).Return(false, errDown)
			r.EXPECT().ListSlackWorkspaceLinksWithoutWorkspace(gomock.Any(), int64(7), sweepBatch).Return(nil, nil)
		}, func(c Controller) { c.Sweep(context.Background()) }, "could not remove the link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := mock_repository.NewMockRepository(gomock.NewController(t))
			tc.expect(repo)
			log := captureLog(t)
			tc.run(newController(repo, &fakeSlack{}))
			if got := log.String(); !strings.Contains(got, tc.want) || strings.Contains(got, `"removed"`) {
				t.Errorf("log: %s", got)
			}
		})
	}
}
