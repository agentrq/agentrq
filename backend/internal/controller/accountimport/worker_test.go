// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

func (e *env) brings(err error) {
	e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		return entity.AccountImported{}, err
	}
}

func TestHowAJobEnds(t *testing.T) {
	problems := make([]string, entity.AccountImportMaxProblems+5)
	for i := range problems {
		problems[i] = strings.Repeat("é", maxReasonChars+1)
	}
	for name, tc := range map[string]struct {
		err     error
		closed  bool
		runs    int
		reasons int
		counted string
		subject string
		says    string
	}{
		"refused":           {err: &entity.AccountImportRefused{Problems: []string{"it names an id twice"}}, runs: 1, reasons: 1, counted: "refused", subject: failedSubject, says: "The reason:\n\n  - it names an id twice\n"},
		"refused at length": {err: &entity.AccountImportRefused{Problems: problems}, runs: 1, reasons: entity.AccountImportMaxProblems + 1, counted: "refused", subject: failedSubject, says: "The reasons:"},
		"closed meanwhile":  {closed: true, runs: 1, reasons: 1, counted: "refused", subject: failedSubject, says: reasonClosed},
		"gone":              {err: base.ErrNoAccount, runs: 1, counted: "failed"},
		"something missing": {err: entity.ErrNotFound, runs: maxAttempts, counted: "failed", subject: failedSubject, says: "failed on our side"},
		"failed for good":   {err: boom, runs: maxAttempts, counted: "failed", subject: failedSubject, says: "failed on our side"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.Closed = func(id int64) bool { return tc.closed && id == account }
			e.queued(t)
			e.brings(tc.err)
			for i := range tc.runs {
				if s := e.last(t).Status; s != entity.AccountImportQueued {
					t.Fatalf("before run %d it is %v", i+1, s)
				}
				e.workQueue(context.Background())
			}
			got := e.last(t)
			if got.Status != entity.AccountImportFailed || len(got.Reasons) != tc.reasons || got.FinishedAt == nil {
				t.Errorf("ended as %+v", got)
			}
			for _, r := range got.Reasons {
				if n := len([]rune(r)); n > maxReasonChars {
					t.Errorf("a reason of %d characters is kept", n)
				}
			}
			if want := []string{"queued", tc.counted}; !slices.Equal(e.events, want) {
				t.Errorf("counted %v, want %v", e.events, want)
			}
			if tc.subject == "" {
				if len(e.emails) != 0 {
					t.Errorf("emailed %+v", e.emails)
				}
				return
			}
			if len(e.emails) != 1 || e.emails[0].to != person || e.emails[0].subject != tc.subject || !strings.Contains(e.emails[0].body, tc.says) {
				t.Errorf("emailed %+v, want %q", e.emails, tc.says)
			}
			// Over, it is never run again.
			e.workQueue(context.Background())
			if len(e.emails) != 1 {
				t.Error("it ran again")
			}
		})
	}
}

// A panic is the server's failure, and leaves the server able to import.
func TestAPanicIsAFailure(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) { panic("boom") }
	e.workQueue(context.Background())
	if s := e.last(t).Status; s != entity.AccountImportQueued {
		t.Errorf("after a panic it is %v", s)
	}
	// A file that no longer unpacks is no export, and no panic.
	e.importer.bring = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
		if req.File != nil {
			t.Errorf("read %+v", req.File)
		}
		return entity.AccountImported{}, nil
	}
	e.storedAs(t, []byte("no gzip"))
	e.workQueue(context.Background())
	if s := e.last(t).Status; s != entity.AccountImportDone {
		t.Errorf("run again it is %v", s)
	}
}

// What it writes is told as the server's doing for the person who asked.
func TestTheImportNamesWhoAsked(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	e.importer.bring = func(ctx context.Context, _ entity.AccountImportRequest) (entity.AccountImported, error) {
		c, ok := audit.ClientFromContext(ctx)
		if want := (audit.Client{Actor: "system", RequestSource: "internal", UserID: "00000000008", AccountID: "00000000007"}); !ok || c != want {
			t.Errorf("audited as %+v", c)
		}
		return entity.AccountImported{}, nil
	}
	e.workQueue(context.Background())
}

// A stop while a file is brought in is not the job's fault: it is queued
// again, with that attempt given back, and never fails for it.
func TestAStopQueuesTheJobAgain(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	if err := e.db.Model(&model.AccountImportJob{}).Where("true").Update("attempts", maxAttempts-1).Error; err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	e.importer.bring = func(ctx context.Context, _ entity.AccountImportRequest) (entity.AccountImported, error) {
		stop()
		return entity.AccountImported{}, ctx.Err()
	}
	e.workQueue(ctx)
	if s := e.last(t).Status; s != entity.AccountImportQueued || len(e.emails) != 0 {
		t.Errorf("it is %v, emailed %v", s, e.emails)
	}
	var j model.AccountImportJob
	if err := e.db.Take(&j).Error; err != nil || j.Attempts != maxAttempts-1 {
		t.Errorf("%d attempts, %v: want the one that was stopped given back", j.Attempts, err)
	}
	// Stopped, it takes no more.
	e.Work.Take(context.Background(), 0)
	if e.next(ctx) {
		t.Error("a stopped worker goes on")
	}
}

// A job whose every attempt ended its server is not tried again: it fails, and
// only one that had committed is done.
func TestAJobPastItsAttempts(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		want    entity.AccountImportStatus
		subject string
	}{
		"none came to an end": {err: &entity.AccountImportRefused{Problems: []string{"it is not an AgentRQ data export"}}, want: entity.AccountImportFailed, subject: failedSubject},
		"one had committed":   {want: entity.AccountImportDone, subject: doneEmail.subject},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.queued(t)
			if err := e.db.Model(&model.AccountImportJob{}).Where("true").
				Updates(map[string]any{"attempts": maxAttempts, "status": model.AccountImportRunning, "claimed_at": time.Now().UTC().Add(-staleAfter - time.Minute)}).Error; err != nil {
				t.Fatal(err)
			}
			e.importer.bring = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
				if req.File != nil {
					t.Error("its file was read again")
				}
				return entity.AccountImported{}, tc.err
			}
			e.workQueue(context.Background())
			got := e.last(t)
			if got.Status != tc.want || len(got.Reasons) != 0 || len(e.emails) != 1 || e.emails[0].subject != tc.subject {
				t.Errorf("ended as %+v, emailed %+v", got, e.emails)
			}
		})
	}
}

func TestAWorkerWithTheDatabaseAway(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	job := e.queued(t)
	e.store.fail["claim"] = boom
	e.workQueue(ctx)
	stopped, stop := context.WithCancel(ctx)
	stop()
	e.next(stopped)
	delete(e.store.fail, "claim")

	e.brings(boom)
	e.store.fail["requeue"] = boom
	e.workQueue(ctx)
	delete(e.store.fail, "requeue")

	// It could not say it was done: the job is claimed until it is stale, and
	// nobody is emailed yet.
	e.importer.bring = nil
	e.store.fail["finish"] = boom
	e.workQueue(ctx)
	if s := e.last(t).Status; s != entity.AccountImportRunning || len(e.emails) != 0 {
		t.Errorf("it is %v, emailed %v", s, e.emails)
	}
	delete(e.store.fail, "finish")
	e.workQueue(ctx)
	if s := e.last(t).Status; s != entity.AccountImportRunning {
		t.Errorf("a claim that is not stale was taken: %v", s)
	}
	if err := e.db.Model(&model.AccountImportJob{}).Where("id = ?", job.ID).Update("claimed_at", time.Now().UTC().Add(-staleAfter-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	// An email that cannot go changes nothing.
	e.mailErr = boom
	e.workQueue(ctx)
	if s := e.last(t).Status; s != entity.AccountImportDone || len(e.emails) != 1 {
		t.Errorf("it is %v, emailed %v", s, e.emails)
	}
}

// One whose claim was taken over tells nobody: the other ends the job.
func TestAClaimTakenOver(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		return entity.AccountImported{}, e.db.Model(&model.AccountImportJob{}).Where("true").Update("attempts", 2).Error
	}
	e.workQueue(context.Background())
	if want := []string{"queued"}; !slices.Equal(e.events, want) || len(e.emails) != 0 {
		t.Errorf("counted %v, emailed %v", e.events, e.emails)
	}
}

func TestAJobStaysClaimedWhileItRuns(t *testing.T) {
	before := heartbeat
	heartbeat = time.Millisecond
	t.Cleanup(func() { heartbeat = before })
	e := newEnv(t)
	e.queued(t)
	e.store.fail["beat"] = boom // logged, and tried again
	e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		for deadline := time.Now().Add(5 * time.Second); e.store.beats.Load() < 3 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		return entity.AccountImported{}, nil
	}
	e.workQueue(context.Background())
	if n := e.store.beats.Load(); n < 3 {
		t.Errorf("%d heartbeats", n)
	}
	if s := e.last(t).Status; s != entity.AccountImportDone {
		t.Errorf("it is %v", s)
	}
}

// Two servers on one database: a job queued on one is run once, by either,
// and one a dead server left is taken over.
func TestTwoServers(t *testing.T) {
	before := tick
	tick = 5 * time.Millisecond
	t.Cleanup(func() { tick = before })
	a := newEnv(t)
	b := newEnvOn(t, a.db)
	var runs atomic.Int64
	bring := func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		runs.Add(1)
		return entity.AccountImported{}, nil
	}
	a.importer.bring, b.importer.bring = bring, bring
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { a.Run(ctx) })
	running.Go(func() { b.Run(ctx) })
	defer running.Wait()
	defer stop()
	ended := func(what string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); a.last(t).Status != entity.AccountImportDone; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: never done", what)
			}
		}
	}
	a.queued(t)
	ended("queued here")
	long := time.Now().UTC().Add(-time.Hour)
	f, err := a.controller.store(context.Background(), export(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&model.AccountImportJob{ID: 1 << 62, UserID: account, CreatedAt: time.Now().UTC().Add(time.Minute), Status: model.AccountImportRunning, Attempts: 1, ClaimedAt: &long, FileKey: f.Key, FileSecret: f.Secret, FileSum: f.Sum}).Error; err != nil {
		t.Fatal(err)
	}
	ended("left behind")
	if n := runs.Load(); n != 2 {
		t.Errorf("two jobs ran %d times", n)
	}
}
