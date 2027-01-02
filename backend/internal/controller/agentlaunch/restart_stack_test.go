// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/daemon/wire"
)

type database struct{ db *gorm.DB }

func (d database) Conn(context.Context) *gorm.DB { return d.db }
func (database) Close(context.Context)           {}

// daemon is a machine's socket whose agentrqd reports each agent it is asked
// to stop as ended, unless it is frozen.
type daemon struct {
	mu      sync.Mutex
	crud    crud.Controller
	frozen  bool
	started []uint64
	stopped []uint64
	frames  []string // "start:<id>" and "kill:<id>", as they arrived
	// beforeStart runs as a start is on its way, before the daemon has it.
	beforeStart func()
	// answers are the kills still being reported, which write to the database.
	answers sync.WaitGroup
}

// killed reports session id as ended.
func (d *daemon) killed(id uint64) {
	now := time.Now()
	_ = d.crud.UpdateSessionState(context.Background(), entity.UpdateSessionStateRequest{
		SessionID: monoflake.ID(int64(id)).String(), MachineID: 5,
		Status: machinectrl.SessionKilled, EndedAt: &now,
	})
}

// sent is how many starts and kills the daemon was sent.
func (d *daemon) sent() (started, stopped int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.started), len(d.stopped)
}

func (d *daemon) Send(f wire.Frame) error {
	c, err := wire.ParseControl(f)
	if err != nil {
		return err
	}
	d.mu.Lock()
	before := d.beforeStart
	if c.Op != wire.OpStartSession {
		before = nil
	}
	if before != nil {
		d.beforeStart = nil
	}
	d.mu.Unlock()
	if before != nil {
		before()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch c.Op {
	case wire.OpStartSession:
		var s wire.StartSession
		_ = json.Unmarshal(c.Body, &s)
		d.started = append(d.started, s.SessionID)
		d.frames = append(d.frames, fmt.Sprintf("start:%d", s.SessionID))
	case wire.OpKillSession:
		var k wire.KillSession
		_ = json.Unmarshal(c.Body, &k)
		d.stopped = append(d.stopped, k.SessionID)
		d.frames = append(d.frames, fmt.Sprintf("kill:%d", k.SessionID))
		if !d.frozen {
			d.answers.Go(func() { d.killed(k.SessionID) })
		}
	}
	return nil
}

func (d *daemon) Close() error { return nil }

var overLimit = &addon.Refusal{Status: http.StatusForbidden, Message: "Your organization has reached its limit of active agents."}

// rig is two server instances of one database, with the server's own
// controller and repository under an add-on's limit of agents, and a machine.
type rig struct {
	t        *testing.T
	db       *gorm.DB
	userID   string
	limit    int64
	asked    int
	crud     crud.Controller
	agent    *daemon
	one, two *Launcher
}

func (r *rig) launch(workspace int64) (string, error) {
	res, err := r.one.Launch(r.t.Context(), Request{UserID: r.userID, WorkspaceID: monoflake.ID(workspace).String(), MachineID: machine5, Kind: "claude-code"})
	if err != nil {
		return "", err
	}
	return res.Session.ID, nil
}

// running is how many agents fill a place.
func (r *rig) running() (n int64) {
	r.db.Model(&model.Session{}).Where("status IN ?", []string{"starting", "running"}).Count(&n)
	return n
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Machine{}, &model.Session{}, &model.ForkFolder{}, &model.AccountMove{}, &model.AgentTokenNumber{}); err != nil {
		t.Fatal(err)
	}
	const user = int64(7)
	userID := monoflake.ID(user).String()
	for _, row := range []any{
		&model.Workspace{ID: 1, UserID: user, Name: "api", WorkingDirectory: "/srv/api"},
		&model.Workspace{ID: 2, UserID: user, Name: "web", WorkingDirectory: "/srv/web"},
		&model.Machine{ID: 5, UserID: user, Name: "box", Enabled: true},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	r := &rig{t: t, db: db, userID: userID, limit: 2}
	base.SetHooks([]addon.Hooks{{AgentStarting: func(tx *gorm.DB, s addon.AgentSession) error {
		r.asked++
		var n int64
		if err := tx.Model(&model.Session{}).Where("user_id = ? AND status IN ?", s.UserID, []string{"starting", "running"}).Count(&n).Error; err != nil {
			return err
		}
		if n > r.limit {
			return overLimit
		}
		return nil
	}}})
	t.Cleanup(func() { base.SetHooks(nil) })

	ids, err := idgen.New(1)
	if err != nil {
		t.Fatal(err)
	}
	c := crud.New(crud.Params{Repository: base.New(database{db}), IDGen: ids})
	agent := &daemon{crud: c}
	// Before t.TempDir's cleanup: a write during it leaves a journal behind.
	t.Cleanup(agent.answers.Wait)
	// Each a server instance of its own, sharing the database.
	server := func() *Launcher {
		reg := machinectrl.NewRegistry("test-instance")
		reg.Add(5, agent)
		return &Launcher{
			Crud: c, Agents: fakeAgents{}, Machines: reg, Tokens: fakeTokens{},
			License: limits(license.Limits{MaxRunningAgentsPerUser: 2}),
			EndWait: 5 * time.Second, EndPoll: time.Millisecond,
		}
	}
	one, two := server(), server()
	r.crud, r.agent, r.one, r.two = c, agent, one, two
	return r
}

// An organization over its limit of agents: stopping an agent and launching it
// again is refused, and restarting it is not.
func TestRestart_OverTheLimit(t *testing.T) {
	r := newRig(t)
	db, userID, one, two := r.db, r.userID, r.one, r.two
	launch, running := r.launch, r.running
	first, err := launch(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := launch(2); err != nil {
		t.Fatal(err)
	}
	r.limit = 1 // lowered below what is in use: and the license's is 2, in use
	r.asked = 0

	res, err := one.Restart(t.Context(), RestartRequest{UserID: userID, SessionID: first})
	if err != nil {
		t.Fatalf("restart over the limit: %v", err)
	}
	if r.asked != 0 || running() != 2 || res.Session.ID == first {
		t.Errorf("the add-on was asked %d times; %d run; new session %s", r.asked, running(), res.Session.ID)
	}

	// Two restarts of one session at the same moment, on two instances.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, l := range []*Launcher{one, two} {
		wg.Go(func() {
			_, errs[i] = l.Restart(context.Background(), RestartRequest{UserID: userID, SessionID: res.Session.ID})
		})
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		// Not found when it asks after the first one has ended the session.
		case !errors.Is(err, entity.ErrLaunchBusy) && !errors.Is(err, entity.ErrNotFound):
			t.Errorf("the other was told %v", err)
		}
	}
	if won != 1 || running() != 2 {
		t.Errorf("%d restarts went on, %d run: %v", won, running(), errs)
	}

	// What the Restart button did before: stop, then launch.
	var last model.Session
	if err := db.Where("workspace_id = ? AND status IN ?", 1, []string{"starting", "running"}).First(&last).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := one.Stop(t.Context(), StopRequest{UserID: userID, WorkspaceID: monoflake.ID(1).String()}); err != nil {
		t.Fatal(err)
	}
	for running() != 1 {
		time.Sleep(time.Millisecond)
	}
	var got *addon.Refusal
	if _, err := launch(1); !errors.As(err, &got) || got != overLimit {
		t.Errorf("stop then launch: %v", err)
	}
	if running() != 1 {
		t.Errorf("%d run", running())
	}
}

// held is a rig over its limit with a frozen agent in workspace 1 being
// restarted by the first server: mid-restart, for as long as the test likes.
func held(t *testing.T, wait time.Duration) (r *rig, old string, done chan error) {
	t.Helper()
	r = newRig(t)
	old, err := r.launch(1)
	if err != nil {
		t.Fatal(err)
	}
	r.db.Model(&model.Session{}).Where("id = ?", monoflake.IDFromBase62(old).Int64()).Updates(map[string]any{"status": "running", "token_key": "aaaaaaaa1111"})
	r.limit = 1
	r.agent.frozen = true
	r.one.EndWait = wait
	done = make(chan error, 1)
	go func() {
		_, err := r.one.Restart(context.Background(), RestartRequest{UserID: r.userID, SessionID: old})
		done <- err
	}()
	for _, stopped := r.agent.sent(); stopped == 0; _, stopped = r.agent.sent() {
		time.Sleep(time.Millisecond)
	}
	return r, old, done
}

func (r *rig) session(id string) (row model.Session) {
	r.db.Limit(1).Find(&row, monoflake.IDFromBase62(id).Int64())
	return row
}

// started is the start frames sent since the first launch.
func (r *rig) restarts() int {
	started, _ := r.agent.sent()
	return started - 1
}

// Until the agent has ended it is the one agent there is: to a fork merge, a
// launch, a reconnecting machine, another restart and a replaced secret.
func TestRestart_TheOldAgentStaysUntilItHasEnded(t *testing.T) {
	r, old, done := held(t, 5*time.Second)
	id := monoflake.IDFromBase62(old).Int64()
	ws := monoflake.ID(1).String()

	// What a fork merge stops.
	active, err := r.crud.ActiveSessionsForWorkspace(t.Context(), entity.ActiveSessionRequest{UserID: r.userID, WorkspaceID: ws})
	if err != nil || len(active.Sessions) != 1 || active.Sessions[0].ID != old {
		t.Errorf("active %+v, %v", active, err)
	}
	// It fills its place.
	if _, err := r.launch(1); !errors.Is(err, entity.ErrLaunchBusy) {
		t.Errorf("a launch beside it: %v", err)
	}
	var refusal *addon.Refusal
	if _, err := r.launch(2); !errors.As(err, &refusal) || r.running() != 1 {
		t.Errorf("a launch over the limit: %v", err)
	}
	// A machine that reconnects and names it is not told to stop it.
	res, err := r.crud.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 5, UserID: 7, Running: []int64{id}, Scoped: true})
	if err != nil || len(res.Stop) != 0 {
		t.Errorf("reconnect: %+v, %v", res, err)
	}
	// Nor does a replaced secret keep it to be started a second time.
	v, err := r.crud.StaleSession(t.Context(), entity.StaleSessionRequest{MachineID: 5, UserID: 7, SessionID: id, TokenKey: "aaaaaaaa2222"})
	if v != nil || err != nil {
		t.Errorf("stale: %+v, %v", v, err)
	}
	// Another restart, on either server, is refused.
	for _, l := range []*Launcher{r.one, r.two} {
		_, err := l.RestartAgents(context.Background(), StopRequest{UserID: r.userID, WorkspaceID: ws})
		wantRefusal(t, err, entity.ErrLaunchBusy, entity.NotRestartable)
	}
	if r.restarts() != 0 || r.session(old).Status != "running" {
		t.Errorf("%d starts sent; old %+v", r.restarts(), r.session(old))
	}

	r.agent.killed(uint64(id))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if r.restarts() != 1 || r.running() != 1 || r.session(old).ID != 0 {
		t.Errorf("%d starts sent, %d run; old %+v", r.restarts(), r.running(), r.session(old))
	}
}

// The end of the old agent may be said only by a heartbeat without it, the
// report having been lost.
func TestRestart_TheReportOfTheEndIsLost(t *testing.T) {
	r, _, done := held(t, 5*time.Second)
	r.db.Model(&model.Session{}).Where("1 = 1").Update("created_at", time.Now().Add(-time.Hour))
	if _, err := r.crud.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 5, UserID: 7, Scoped: true}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if r.restarts() != 1 || r.running() != 1 {
		t.Errorf("%d starts sent, %d run", r.restarts(), r.running())
	}
}

// A stop asked while it waits ends the agent, and nothing is started.
func TestRestart_StoppedWhileItWaits(t *testing.T) {
	r, old, done := held(t, 5*time.Second)
	if _, err := r.two.Stop(t.Context(), StopRequest{UserID: r.userID, WorkspaceID: monoflake.ID(1).String()}); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, <-done, entity.ErrLaunchBusy, "the agent was asked to stop, so it was not started again")
	r.agent.killed(uint64(monoflake.IDFromBase62(old).Int64()))
	if r.restarts() != 0 || r.session(old).ID != 0 {
		t.Errorf("%d starts sent; old %+v", r.restarts(), r.session(old))
	}
}

// One that does not end in time keeps its row, without the mark, and ends as
// any other when its machine answers again.
func TestRestart_GivesUpOnAFrozenAgent(t *testing.T) {
	r, old, done := held(t, 50*time.Millisecond)
	wantRefusal(t, <-done, entity.ErrLaunchBusy, "the agent has not stopped yet, so it was not started again. It should stop once its machine answers again")
	if got := r.session(old); got.Status != "running" || got.RestartUntil != nil || got.EndedAt != nil {
		t.Errorf("old %+v", got)
	}
	r.agent.killed(uint64(monoflake.IDFromBase62(old).Int64()))
	if r.session(old).ID != 0 || r.restarts() != 0 {
		t.Errorf("old %+v, %d starts sent", r.session(old), r.restarts())
	}
}

// A server that stops in the middle of a restart leaves a mark that runs out.
// An agent it never told to stop lives on; one that ended holds no place once
// the mark has run out.
func TestRestart_TheServerStopsInTheMiddle(t *testing.T) {
	r := newRig(t)
	old, err := r.launch(1)
	if err != nil {
		t.Fatal(err)
	}
	id := monoflake.IDFromBase62(old).Int64()
	mark := func() {
		t.Helper()
		if ok, err := r.crud.MarkSessionRestarting(t.Context(), r.userID, old, "gone", false, time.Minute); !ok || err != nil {
			t.Fatalf("marked %v, %v", ok, err)
		}
	}
	expire := func() {
		r.db.Model(&model.Session{}).Where("id = ?", id).Update("restart_until", time.Now().UTC().Add(-time.Second))
	}
	reconcile := func(running ...int64) {
		t.Helper()
		r.db.Model(&model.Session{}).Where("id = ?", id).Update("created_at", time.Now().Add(-time.Hour))
		res, err := r.crud.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 5, UserID: 7, Running: running, Scoped: true})
		if err != nil || len(res.Stop) != 0 {
			t.Fatalf("reconcile: %+v, %v", res, err)
		}
	}

	// Never told to stop: its machine names it, before and after.
	mark()
	reconcile(id)
	expire()
	reconcile(id)
	if got := r.session(old); got.ID == 0 || got.EndedAt != nil {
		t.Errorf("alive %+v", got)
	}

	// Told to stop: its end is kept while the mark lasts, then the machine's
	// next heartbeat, or the sweep for a machine not heard from, removes it.
	for name, end := range map[string]func(){
		"heartbeat": func() { reconcile() },
		"sweep": func() {
			if n, err := r.crud.DeleteFinishedSessions(t.Context()); n != 1 || err != nil {
				t.Errorf("swept %d, %v", n, err)
			}
		},
	} {
		if r.session(old).ID == 0 {
			if old, err = r.launch(1); err != nil {
				t.Fatal(err)
			}
			id = monoflake.IDFromBase62(old).Int64()
		}
		mark()
		r.agent.killed(uint64(id))
		if r.running() != 1 {
			t.Errorf("%s: %d run while the mark lasts", name, r.running())
		}
		expire()
		end()
		if r.session(old).ID != 0 || r.running() != 0 {
			t.Errorf("%s: left %+v", name, r.session(old))
		}
	}
}

// stoppingCrud stops the workspace's agents as soon as a session is saved,
// before its start is sent.
type stoppingCrud struct {
	crud.Controller
	stop func()
}

func (c *stoppingCrud) CreateSession(ctx context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error) {
	res, err := c.Controller.CreateSession(ctx, req)
	if c.stop != nil {
		stop := c.stop
		c.stop = nil
		stop()
	}
	return res, err
}

// A stop, or a fork merge, can find a session before its machine has the
// start: nothing is left running, whichever of the two arrives first.
func TestStart_AStopThatOvertakesItLeavesNoAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		restart, sending bool
	}{
		"a launch, stopped before the start is sent":  {},
		"a launch, stopped as the start is sent":      {sending: true},
		"a restart, stopped before the start is sent": {restart: true},
		"a restart, stopped as the start is sent":     {restart: true, sending: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			ws := monoflake.ID(1).String()
			var old string
			if tc.restart {
				var err error
				if old, err = r.launch(1); err != nil {
					t.Fatal(err)
				}
			}
			stop := func() {
				if _, err := r.two.Stop(context.Background(), StopRequest{UserID: r.userID, WorkspaceID: ws}); err != nil {
					t.Error(err)
				}
			}
			if tc.sending {
				r.agent.beforeStart = stop
			} else {
				r.one.Crud = &stoppingCrud{Controller: r.crud, stop: stop}
			}
			var err error
			if tc.restart {
				_, err = r.one.Restart(t.Context(), RestartRequest{UserID: r.userID, SessionID: old})
			} else {
				_, err = r.launch(1)
			}
			// Once the start has gone out the row may already be gone with the
			// stop, and there is then nothing to say.
			if !tc.sending || err != nil {
				wantRefusal(t, err, entity.ErrLaunchBusy, "the agent was asked to stop, so it was not started")
			}
			for range 500 {
				if r.running() == 0 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			r.agent.mu.Lock()
			defer r.agent.mu.Unlock()
			// Each start is followed by a kill of the same session.
			live := map[string]bool{}
			for _, f := range r.agent.frames {
				op, id, _ := strings.Cut(f, ":")
				live[id] = op == "start"
			}
			for id, on := range live {
				if on {
					t.Errorf("session %s is left running: %v", id, r.agent.frames)
				}
			}
			if r.running() != 0 {
				t.Errorf("%d sessions fill a place", r.running())
			}
		})
	}
}

// A stop that was refused leaves its wish on an agent that runs on, which can
// still be restarted: the restart was asked after it.
func TestRestart_AfterAStopThatWasRefused(t *testing.T) {
	for name, restart := range map[string]func(r *rig, id string) error{
		"the page's": func(r *rig, id string) error {
			_, err := r.one.Restart(context.Background(), RestartRequest{UserID: r.userID, SessionID: id})
			return err
		},
		"the workspace's": func(r *rig, _ string) error {
			got, err := r.one.RestartAgents(context.Background(), StopRequest{UserID: r.userID, WorkspaceID: monoflake.ID(1).String()})
			if err == nil && got == nil {
				return errors.New("none was restarted")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			id, err := r.launch(1)
			if err != nil {
				t.Fatal(err)
			}
			daemons := r.two.Machines
			r.two.Machines = machinectrl.NewRegistry("other") // holds no daemon
			if _, err := r.two.Stop(t.Context(), StopRequest{UserID: r.userID, WorkspaceID: monoflake.ID(1).String()}); err == nil {
				t.Fatal("stopped with no daemon")
			}
			r.two.Machines = daemons
			if err := restart(r, id); err != nil {
				t.Errorf("restart of the agent that still runs: %v", err)
			}
			if r.restarts() != 1 || r.running() != 1 {
				t.Errorf("%d starts sent, %d run", r.restarts(), r.running())
			}
		})
	}
}
