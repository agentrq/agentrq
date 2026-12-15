// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/controller/slackevents"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	slackeventsrepo "github.com/agentrq/agentrq/backend/internal/repository/slackevents"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const errClaimDown err = "database down"

// gormConn is a DBConn on one *gorm.DB.
type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

func openDB(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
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

// claimDBs runs test on a migrated SQLite database, and on a fresh Postgres
// one when AGENTRQ_TEST_POSTGRES_DSN is set.
func claimDBs(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	migrate := func(t *testing.T, db *gorm.DB) *gorm.DB {
		if err := db.AutoMigrate(&model.SlackEventClaim{}); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		return db
	}
	t.Run("sqlite", func(t *testing.T) {
		test(t, migrate(t, openDB(t, sqlite.Open(filepath.Join(t.TempDir(), "claims.db")+"?_pragma=busy_timeout(5000)"))))
	})
	t.Run("postgres", func(t *testing.T) {
		server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
		if server == "" {
			t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
		}
		admin := openDB(t, postgres.Open(server))
		name := fmt.Sprintf("slack_events_once_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatalf("create database: %v", err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
		test(t, migrate(t, openDB(t, postgres.Open(server+" dbname="+name))))
	})
}

// acceptAll verifies every request, and is safe for concurrent use.
type acceptAll struct{ slacksvc.Service }

func (acceptAll) VerifyRequest(*http.Request, []byte) error { return nil }

// onceFixture is the handler with event claims kept in db.
func onceFixture(db *gorm.DB) *fixture {
	f := &fixture{mux: http.NewServeMux(), ctrl: newStubController()}
	f.ctrl.events = make(chan slackctrl.SlackEventPayload, 64)
	claims := slackevents.New(slackevents.Params{Repository: slackeventsrepo.New(gormConn{db})})
	New(Params{SlackCtrl: f.ctrl, SlackSvc: acceptAll{}, TokenSvc: &stubTokenService{}, Mux: f.mux, Events: claims})
	return f
}

func eventRequest(eventID string, retry int) *http.Request {
	r := httptest.NewRequest(http.MethodPost, PathEvents, strings.NewReader(
		`{"type":"event_callback","event_id":"`+eventID+`","event":{"type":"app_mention","text":"hi","channel":"C1","thread_ts":"1.1"}}`))
	if retry > 0 {
		r.Header.Set("X-Slack-Retry-Num", fmt.Sprint(retry))
		r.Header.Set("X-Slack-Retry-Reason", "http_timeout")
	}
	return r
}

// runs counts the events the controller was handed, once every delivery
// was answered: a delivery that runs its event starts it before answering.
func runs(f *fixture) int {
	time.Sleep(100 * time.Millisecond)
	return len(f.ctrl.events)
}

// Slack sends an event it got a late answer for again, with the same
// event_id: every delivery is answered 200, and the event runs once.
func TestARetriedSlackEventRunsOnce(t *testing.T) {
	claimDBs(t, func(t *testing.T, db *gorm.DB) {
		f := onceFixture(db)
		for retry := 0; retry <= 3; retry++ {
			if rr := f.serve(eventRequest("EvRetried", retry)); rr.Code != http.StatusOK {
				t.Fatalf("delivery %d: code = %d", retry, rr.Code)
			}
		}
		if n := runs(f); n != 1 {
			t.Fatalf("the event ran %d times, want 1", n)
		}
		// Another event still runs.
		f.serve(eventRequest("EvOther", 0))
		if n := runs(f); n != 2 {
			t.Fatalf("%d runs, want 2", n)
		}
	})
}

// Deliveries of one event arriving at once, as on two instances sharing
// the database: one runs it.
func TestConcurrentDeliveriesOfOneSlackEventRunOnce(t *testing.T) {
	claimDBs(t, func(t *testing.T, db *gorm.DB) {
		// Two handlers, each with its own connection pool on one database,
		// as two instances.
		a, b := onceFixture(db), onceFixture(openDB(t, db.Dialector))
		const deliveries = 8
		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make(chan int, deliveries)
		for i := range deliveries {
			f := a
			if i%2 == 1 {
				f = b
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes <- f.serve(eventRequest("EvRace", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		close(codes)
		for code := range codes {
			if code != http.StatusOK {
				t.Errorf("code = %d", code)
			}
		}
		if n := runs(a) + runs(b); n != 1 {
			t.Fatalf("the event ran %d times, want 1", n)
		}
	})
}

// failingClaims fails every claim.
type failingClaims struct{}

func (failingClaims) Claim(context.Context, entity.SlackEventDelivery) (bool, error) {
	return false, errClaimDown
}

// A claim that cannot be written is answered 503, for Slack to send the
// event again, and the event is not run.
func TestASlackEventWhoseClaimFailsIsRetriedBySlack(t *testing.T) {
	logs := captureLogs(t)
	f := &fixture{mux: http.NewServeMux(), svc: &stubSlackService{}, ctrl: newStubController(), token: &stubTokenService{}}
	New(Params{SlackCtrl: f.ctrl, SlackSvc: f.svc, TokenSvc: f.token, Mux: f.mux, Events: failingClaims{}})
	if rr := f.serve(eventRequest("EvDown", 0)); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503", rr.Code)
	}
	logs.waitFor(t, "claiming the event failed")
	if n := runs(f); n != 0 {
		t.Fatalf("the event ran %d times", n)
	}
}

// The URL check carries no event id and is never claimed.
func TestTheURLVerificationIsNotClaimed(t *testing.T) {
	f := &fixture{mux: http.NewServeMux(), svc: &stubSlackService{}, ctrl: newStubController(), token: &stubTokenService{}}
	New(Params{SlackCtrl: f.ctrl, SlackSvc: f.svc, TokenSvc: f.token, Mux: f.mux, Events: failingClaims{}})
	rr := f.serve(httptest.NewRequest(http.MethodPost, PathEvents, strings.NewReader(`{"type":"url_verification","challenge":"c"}`)))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"c"`) {
		t.Fatalf("code = %d, body %q", rr.Code, rr.Body.String())
	}
}
