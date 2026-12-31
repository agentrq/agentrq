// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	repo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
)

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

// note is a row of anybody's.
type note struct {
	ID   int64 `gorm:"primaryKey"`
	Text string
}

// counted is a repository that counts the reads of the state, and fails when
// told.
type counted struct {
	repo.Repository
	reads atomic.Int64
	fail  atomic.Pointer[error]
	// writes is the error of everything else but Shut and End.
	writes atomic.Pointer[error]
	// refused has a table that cannot be guarded, dumped one that is read all
	// the time; cleans counts the tries to take the guards off.
	refused, dumped atomic.Bool
	cleans          atomic.Int64
}

func (r *counted) Shut(ctx context.Context, round int64) error {
	if r.refused.Load() {
		return errors.New("maintenance: guard odd: permission denied")
	}
	return r.Repository.Shut(ctx, round)
}

func (r *counted) Clean(ctx context.Context) (bool, error) {
	r.cleans.Add(1)
	clean, err := r.Repository.Clean(ctx)
	return clean && !r.dumped.Load(), err
}

func (r *counted) failure() error {
	if err := r.writes.Load(); err != nil {
		return *err
	}
	return nil
}

func (r *counted) Begin(ctx context.Context, m model.ServerMaintenance) (model.ServerMaintenance, error) {
	if err := r.failure(); err != nil {
		return m, err
	}
	return r.Repository.Begin(ctx, m)
}

func (r *counted) Describe(ctx context.Context, message string, endsAt *time.Time) error {
	if err := r.failure(); err != nil {
		return err
	}
	return r.Repository.Describe(ctx, message, endsAt)
}

func (r *counted) Instances(ctx context.Context, round int64) ([]model.ServerMaintenanceInstance, error) {
	if err := r.failure(); err != nil {
		return nil, err
	}
	return r.Repository.Instances(ctx, round)
}

func (r *counted) Arrive(ctx context.Context, m model.ServerMaintenanceInstance) error {
	if err := r.failure(); err != nil {
		return err
	}
	return r.Repository.Arrive(ctx, m)
}

func (r *counted) Drained(ctx context.Context, id string, round int64) error {
	if err := r.failure(); err != nil {
		return err
	}
	return r.Repository.Drained(ctx, id, round)
}

func (r *counted) State(ctx context.Context) (model.ServerMaintenance, error) {
	r.reads.Add(1)
	if err := r.fail.Load(); err != nil {
		return model.ServerMaintenance{}, *err
	}
	return r.Repository.State(ctx)
}

type tellOf chan string

func (c tellOf) Write(b []byte) (int, error) { c <- string(b); return len(b), nil }

// server is one server on a database it may share.
type server struct {
	*controller
	db                    *gorm.DB
	repo                  *counted
	closing, ended, flush atomic.Int64
	busy                  atomic.Bool
	stop                  context.CancelFunc
}

func database(t *testing.T) string {
	t.Helper()
	return "file:" + filepath.Join(t.TempDir(), "m.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
}

func serve(t *testing.T, dsn, name string) *server {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, TranslateError: true})
	must(t, err)
	must(t, db.AutoMigrate(&note{}, &model.ServerMaintenance{}, &model.ServerMaintenanceInstance{}))
	s := &server{db: db, repo: &counted{Repository: repo.New(gormConn{db})}}
	s.controller = New(Params{
		Repository: s.repo, ID: name, Name: name, Release: "v1",
		Closing: func() { s.closing.Add(1) }, Ended: func() { s.ended.Add(1) },
		Idle: func() bool { return !s.busy.Load() }, Flush: func() { s.flush.Add(1) },
		Poll: 10 * time.Millisecond, Settle: 150 * time.Millisecond, DrainLimit: 2 * time.Second, GuardEvery: 20 * time.Millisecond,
	}).(*controller)
	must(t, dbconn.SetGate(db, s))
	ctx, cancel := context.WithCancel(context.Background())
	must(t, s.Load(ctx))
	done := s.Follow(ctx)
	s.stop = func() { s.Stop(); cancel(); <-done }
	t.Cleanup(func() {
		s.stop()
		if pool, err := db.DB(); err == nil {
			_ = pool.Close()
		}
	})
	return s
}

func (s *server) write(ctx context.Context) error {
	return s.db.WithContext(ctx).Create(&note{Text: "x"}).Error
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

func (s *server) quiet(t *testing.T) entity.MaintenanceStatus {
	t.Helper()
	var st entity.MaintenanceStatus
	eventually(t, "quiet", func() bool {
		var err error
		st, err = s.Status(t.Context())
		must(t, err)
		return st.Quiet
	})
	return st
}

var asRequest, _ = writepass.WithRequest(context.Background())

// Two servers: one switches it on, the other follows; what is not the
// admin's is refused or waits on both, and goes on after.
func TestBothServersFollow(t *testing.T) {
	dsn := database(t)
	a, b := serve(t, dsn, "a"), serve(t, dsn, "b")
	ends := time.Now().Add(time.Hour)
	must(t, a.Start(t.Context(), entity.MaintenanceRequest{Message: "  moving  ", EndsAt: &ends}))
	if _, ok := a.Admit(); ok {
		t.Error("a request was let in where it was switched on")
	}
	st := a.quiet(t)
	if st.Message != "moving" || st.EndsAt.Unix() != ends.Unix() || len(st.Servers) != 2 || !st.Servers[0].Drained || !st.Servers[1].Drained || len(st.Open) != 4 {
		t.Errorf("status: %+v", st)
	}
	eventually(t, "b is on", func() bool { return b.Now().Phase == entity.MaintenanceOn })
	var waited [2]chan error
	for i, s := range []*server{a, b} {
		if _, ok := s.Admit(); ok {
			t.Error("a request was let in")
		}
		if err := s.write(asRequest); !errors.Is(err, entity.ErrMaintenance) {
			t.Errorf("a request's write: %v", err)
		}
		must(t, s.write(writepass.WithAdmin(t.Context())))
		if pass, _, err := s.Allow(writepass.WithServer(t.Context())); pass || err != nil {
			t.Errorf("the cluster's own write: %v, %v", pass, err)
		}
		if s.closing.Load() != 1 || s.flush.Load() != 1 || s.ended.Load() != 0 {
			t.Errorf("closed %d, flushed %d, ended %d", s.closing.Load(), s.flush.Load(), s.ended.Load())
		}
		waited[i] = make(chan error, 1)
		go func() { waited[i] <- s.write(context.Background()) }()
	}
	rounds := make(chan bool, 1)
	go func() {
		end, ok := b.Begin(context.Background())
		if ok {
			end()
		}
		rounds <- ok
	}()
	time.Sleep(60 * time.Millisecond)
	var n int64
	must(t, a.db.Model(&note{}).Count(&n).Error)
	if n != 2 || len(rounds)+len(waited[0])+len(waited[1]) != 0 {
		t.Errorf("%d rows, want the admin's two, and no job done", n)
	}

	must(t, b.Update(t.Context(), entity.MaintenanceRequest{Message: "longer"}))
	eventually(t, "a has the new text", func() bool { m := a.Now(); return m.Message == "longer" && m.EndsAt == nil })

	must(t, b.End(t.Context()))
	must(t, <-waited[0])
	must(t, <-waited[1])
	if !<-rounds {
		t.Error("a job's round never began")
	}
	eventually(t, "a is off", func() bool { return !a.Now().Active() })
	must(t, a.write(asRequest))
	leave, ok := a.Admit()
	if !ok {
		t.Fatal("still refused")
	}
	leave()
	if a.ended.Load() != 1 || b.ended.Load() != 1 {
		t.Error("not told of the end, once")
	}
	if st, err := a.Status(t.Context()); err != nil || st.Active() || st.Quiet {
		t.Errorf("after: %+v, %v", st, err)
	}
	// And once more.
	must(t, b.Start(t.Context(), entity.MaintenanceRequest{}))
	a.quiet(t)
}

// What runs is waited for before the guards go on, and a job begins no
// further round meanwhile.
func TestWaitsForWhatRuns(t *testing.T) {
	s := serve(t, database(t), "a")
	leave, _ := s.Admit()
	end, _ := s.Begin(t.Context())
	s.busy.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	still := func(what string) {
		t.Helper()
		time.Sleep(80 * time.Millisecond)
		if st, err := s.Status(t.Context()); err != nil || st.Phase != entity.MaintenanceClosing || st.Quiet || len(st.Servers) != 1 || st.Servers[0].Drained {
			t.Errorf("%s: %+v, %v", what, st, err)
		}
	}
	still("a request runs")
	must(t, s.write(asRequest)) // it finishes its write
	leave()
	leave() // counted once
	still("a job runs")
	must(t, s.write(t.Context()))
	end()
	still("an email waits")
	s.busy.Store(false)
	s.quiet(t)
}

// A job that never ends is not waited for longer than the limit, and is held.
func TestTheLimit(t *testing.T) {
	s := serve(t, database(t), "a")
	s.p.DrainLimit = 50 * time.Millisecond
	_, _ = s.Begin(t.Context())
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	st := s.quiet(t)
	if len(st.Servers) != 1 || st.Servers[0].Drained {
		t.Errorf("servers: %+v", st.Servers)
	}
	short, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := s.write(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("held: %v", err)
	}
	if s.flush.Load() != 1 {
		t.Error("what waited to be written was not, before it was held")
	}
}

// A link that takes its time to close is waited for, and the others know that
// this server is not done.
func TestALinkClosesSlowly(t *testing.T) {
	s := serve(t, database(t), "a")
	closed := make(chan struct{})
	s.p.Closing = func() { <-closed }
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	time.Sleep(100 * time.Millisecond)
	if st, err := s.Status(t.Context()); err != nil || st.Phase != entity.MaintenanceClosing || len(st.Servers) != 1 || st.Servers[0].Drained {
		t.Errorf("%+v, %v", st, err)
	}
	close(closed)
	s.quiet(t)
}

// Guards that something holds are left for a while, as each try holds up
// a table.
func TestCleansNowAndThen(t *testing.T) {
	s := serve(t, database(t), "a")
	s.repo.dumped.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	s.quiet(t)
	s.repo.cleans.Store(0)
	must(t, s.End(t.Context()))
	time.Sleep(100 * time.Millisecond)
	if n := s.repo.cleans.Load(); n != 1 {
		t.Errorf("tried %d times", n)
	}
}

// What keeps the guards off is told to the admin.
func TestAGuardThatCannotBePutOn(t *testing.T) {
	s := serve(t, database(t), "a")
	s.repo.refused.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	eventually(t, "the problem", func() bool {
		st, err := s.Status(t.Context())
		must(t, err)
		return st.Problem == "guard odd: permission denied"
	})
	must(t, s.End(t.Context()))
	said := make(tellOf, 8)
	done := make(chan error, 1)
	go func() { done <- Command(t.Context(), s.p, "on", "", nil, said) }()
	for line := range said {
		if strings.HasSuffix(line, "tried again: guard odd: permission denied\n") {
			break
		}
	}
	s.repo.refused.Store(false)
	must(t, <-done)
	if st := s.quiet(t); st.Problem != "" {
		t.Errorf("still told: %s", st.Problem)
	}
}

// A write let go before the guards is waited for, though no round has it: they
// would fail it.
func TestWaitsForAWriteUnderWay(t *testing.T) {
	for _, how := range []string{"written", "ended", "stopped", "too long"} {
		t.Run(how, func(t *testing.T) {
			s := serve(t, database(t), "a")
			if how == "too long" {
				s.p.DrainLimit = 100 * time.Millisecond
			}
			_, done, err := s.Allow(t.Context())
			must(t, err)
			must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
			eventually(t, "held", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.held })
			time.Sleep(50 * time.Millisecond)
			if st, err := s.Status(t.Context()); err != nil || st.Phase != entity.MaintenanceClosing || st.Servers[0].Drained {
				t.Errorf("%+v, %v", st, err)
			}
			switch how {
			case "written":
				done()
				if st := s.quiet(t); !st.Servers[0].Drained {
					t.Error("not finished, though it was written")
				}
			case "ended":
				must(t, s.End(t.Context()))
				must(t, s.write(t.Context()))
			case "stopped":
				s.stop()
			default:
				if st := s.quiet(t); st.Servers[0].Drained {
					t.Error("finished with a write under way")
				}
			}
		})
	}
}

// It ends before it was quiet: nothing stays held.
func TestEndsWhileClosing(t *testing.T) {
	s := serve(t, database(t), "a")
	leave, _ := s.Admit()
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	must(t, s.End(t.Context()))
	leave()
	time.Sleep(60 * time.Millisecond)
	must(t, s.write(asRequest))
	must(t, s.write(t.Context()))
	s.Wait(t.Context()) // for nothing
}

// A server stops: what waits is let go, unwritten.
func TestStopLetsGo(t *testing.T) {
	s := serve(t, database(t), "a")
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	s.quiet(t)
	wrote, began := make(chan error, 1), make(chan bool, 1)
	go func() { wrote <- s.write(context.Background()) }()
	go func() { _, ok := s.Begin(context.Background()); began <- ok }()
	waited := make(chan struct{})
	go func() { s.Wait(context.Background()); close(waited) }()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-waited:
		t.Error("it is not over yet")
	default:
	}
	s.stop()
	<-waited
	if err := <-wrote; !errors.Is(err, entity.ErrMaintenance) {
		t.Errorf("a write that waited: %v", err)
	}
	if <-began {
		t.Error("a round began")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := s.Begin(ctx); ok {
		t.Error("a round began for a job that ended")
	}
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	s.controller.stop = nil
	if _, ok := s.Begin(ctx); ok {
		t.Error("a round began for a job that ended as it waited")
	}
}

// Following reads the state once a poll, not in a loop of its own making.
func TestFollowRests(t *testing.T) {
	s := serve(t, database(t), "a")
	time.Sleep(100 * time.Millisecond)
	before := s.repo.reads.Load()
	time.Sleep(300 * time.Millisecond)
	if n := s.repo.reads.Load() - before; n > 40 || n == 0 {
		t.Errorf("%d reads in 30 polls", n)
	}
}

// A server that starts meanwhile is in it from its first moment, and one the
// database was away for finds its way back.
func TestStartsInIt(t *testing.T) {
	dsn := database(t)
	a := serve(t, dsn, "a")
	must(t, a.Start(t.Context(), entity.MaintenanceRequest{}))
	a.quiet(t)
	b := serve(t, dsn, "b")
	if _, ok := b.Admit(); ok || b.Now().Phase != entity.MaintenanceOn {
		t.Errorf("a new server is not in it: %+v", b.Now())
	}
	for release, refused := range map[string]bool{"v1": false, "v2": true} {
		on, err := MayStart(t.Context(), a.repo, release)
		if !on || (err != nil) != refused || err != nil && !strings.Contains(err.Error(), "agentrq maintenance off") {
			t.Errorf("%s: %v, %v", release, on, err)
		}
	}
	away := errors.New("away")
	b.repo.fail.Store(&away)
	if _, err := MayStart(t.Context(), b.repo, "v1"); !errors.Is(err, away) {
		t.Errorf("may start: %v", err)
	}
	if err := b.Load(t.Context()); !errors.Is(err, away) {
		t.Errorf("load: %v", err)
	}
	if _, err := b.Status(t.Context()); !errors.Is(err, away) {
		t.Errorf("status: %v", err)
	}
	must(t, a.End(t.Context()))
	time.Sleep(40 * time.Millisecond)
	if !b.Now().Active() {
		t.Error("it ended for a server that cannot know")
	}
	b.repo.fail.Store(nil)
	eventually(t, "b is off", func() bool { return !b.Now().Active() })
	if on, err := MayStart(t.Context(), a.repo, "v2"); on || err != nil {
		t.Errorf("once off: %v, %v", on, err)
	}
}

func TestRefusals(t *testing.T) {
	s := serve(t, database(t), "a")
	said := func(err error, want string) {
		t.Helper()
		var e *entity.MaintenanceError
		if !errors.As(err, &e) || !strings.Contains(e.Message, want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	said(s.End(t.Context()), "off already")
	said(s.Update(t.Context(), entity.MaintenanceRequest{}), "off already")
	said(s.Start(t.Context(), entity.MaintenanceRequest{Message: strings.Repeat("é", MaxMessage+1)}), "500")
	said(s.Update(t.Context(), entity.MaintenanceRequest{Message: "\xff"}), "plain text")
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{Message: strings.Repeat("é", MaxMessage)}))
	said(s.Start(t.Context(), entity.MaintenanceRequest{}), "on already")
}

// A database that fails on the way: this server still stops writing, and it is
// not called quiet before the others are known to have.
func TestTheDatabaseFailsOnTheWay(t *testing.T) {
	s := serve(t, database(t), "a")
	broken := errors.New("broken")
	s.repo.writes.Store(&broken)
	if err := s.Start(t.Context(), entity.MaintenanceRequest{}); !errors.Is(err, broken) {
		t.Errorf("start: %v", err)
	}
	s.repo.writes.Store(nil)
	s.busy.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	s.repo.writes.Store(&broken)
	if err := s.Update(t.Context(), entity.MaintenanceRequest{}); !errors.Is(err, broken) {
		t.Errorf("update: %v", err)
	}
	if _, err := s.Status(t.Context()); !errors.Is(err, broken) {
		t.Errorf("status: %v", err)
	}
	s.busy.Store(false)
	eventually(t, "it finished", func() bool { return s.flush.Load() == 1 })
	time.Sleep(60 * time.Millisecond)
	if s.Now().Phase != entity.MaintenanceClosing {
		t.Error("the guards went on, with the others not asked")
	}
	s.repo.writes.Store(nil)
	s.quiet(t)
}

// A server that stops while it finishes, or whose maintenance ends then, is
// not held.
func TestLeavesWhileItFinishes(t *testing.T) {
	s := serve(t, database(t), "a")
	s.busy.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	s.stop()
	time.Sleep(20 * time.Millisecond)
	if s.flush.Load() != 0 {
		t.Error("it flushed as if it had finished")
	}
}

// What a start writes with no mark passes, and nobody's request beside it.
func TestBuild(t *testing.T) {
	s := serve(t, database(t), "a")
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	s.quiet(t)
	must(t, s.Build(func() error {
		if err := s.write(asRequest); !errors.Is(err, entity.ErrMaintenance) {
			t.Errorf("a request's write: %v", err)
		}
		return s.write(t.Context())
	}))
	soon, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := s.write(soon); err == nil {
		t.Error("a write passes after the start")
	}
}

// For what is asked of the server it lasts until the add-ons have started.
func TestUntilStarted(t *testing.T) {
	s := serve(t, database(t), "a")
	started := make(chan struct{})
	u := UntilStarted(s, started)
	soon, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	u.Wait(soon)
	if _, ok := u.Begin(soon); ok {
		t.Error("a round began before they listen")
	}
	if _, ok := u.Admit(); ok || !u.Now().Active() || s.Now().Active() {
		t.Error("a request was let in before they listen")
	}
	close(started)
	u.Wait(t.Context())
	leave, ok := u.Admit()
	if !ok || u.Now().Active() {
		t.Fatal("a request is refused once they listen")
	}
	leave()
	end, ok := u.Begin(t.Context())
	if !ok {
		t.Fatal("no round begins once they listen")
	}
	end()
}

// It may end while this server still finishes.
func TestEndsWhileItFinishes(t *testing.T) {
	s := serve(t, database(t), "a")
	s.busy.Store(true)
	must(t, s.Start(t.Context(), entity.MaintenanceRequest{}))
	time.Sleep(20 * time.Millisecond)
	must(t, s.End(t.Context()))
	time.Sleep(60 * time.Millisecond)
	s.busy.Store(false)
	time.Sleep(60 * time.Millisecond)
	if s.flush.Load() != 0 {
		t.Error("it flushed for a maintenance that is over")
	}
	must(t, s.write(t.Context()))
}

// A state read before a change is no step back.
func TestAnOldReadChangesNothing(t *testing.T) {
	s := New(Params{Closing: func() {}, Ended: func() {}, Idle: func() bool { return true }}).(*controller)
	at := func(round int64, phase string) entity.Maintenance {
		return entity.Maintenance{Round: round, Phase: phase}
	}
	for _, step := range []struct{ read, want entity.Maintenance }{
		{at(2, entity.MaintenanceOn), at(2, entity.MaintenanceOn)},
		{at(1, entity.MaintenanceOff), at(2, entity.MaintenanceOn)},
		{at(2, entity.MaintenanceClosing), at(2, entity.MaintenanceOn)},
		{at(2, entity.MaintenanceOff), at(2, entity.MaintenanceOff)},
		{at(2, entity.MaintenanceOn), at(2, entity.MaintenanceOff)},
		{at(3, entity.MaintenanceOn), at(3, entity.MaintenanceOn)},
		{at(4, entity.MaintenanceOn), at(4, entity.MaintenanceOn)},
	} {
		s.apply(step.read)
		if got := s.Now(); got != step.want {
			t.Errorf("read %+v: %+v, want %+v", step.read, got, step.want)
		}
	}
}

// The command says why it did not wait to the end: it was stopped, or the
// database went away. Maintenance stays on.
func TestTheCommandGivesUp(t *testing.T) {
	away := errors.New("away")
	for name, cut := range map[string]func(s *server, stop func()) error{
		"stopped": func(_ *server, stop func()) error { stop(); return context.Canceled },
		"no database": func(s *server, _ func()) error {
			s.repo.fail.Store(&away)
			return away
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := serve(t, database(t), "a")
			s.busy.Store(true)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			said, done := make(tellOf, 8), make(chan error, 1)
			go func() { done <- Command(ctx, s.p, "on", "", nil, said) }()
			<-said
			want := cut(s, stop)
			if err := <-done; !errors.Is(err, want) {
				t.Errorf("got %v, want %v", err, want)
			}
			s.repo.fail.Store(nil)
			if st, err := s.Status(t.Context()); err != nil || !st.Active() {
				t.Errorf("%+v, %v", st, err)
			}
		})
	}
	if e := (&entity.MaintenanceError{Message: "No."}); e.Error() != "No." {
		t.Error(e)
	}
}
