// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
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
// to stop as ended.
type daemon struct {
	mu      sync.Mutex
	crud    crud.Controller
	started []uint64
	stopped []uint64
}

func (d *daemon) Send(f wire.Frame) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := wire.ParseControl(f)
	if err != nil {
		return err
	}
	switch c.Op {
	case wire.OpStartSession:
		var s wire.StartSession
		_ = json.Unmarshal(c.Body, &s)
		d.started = append(d.started, s.SessionID)
	case wire.OpKillSession:
		var k wire.KillSession
		_ = json.Unmarshal(c.Body, &k)
		d.stopped = append(d.stopped, k.SessionID)
		go func() {
			now := time.Now()
			_ = d.crud.UpdateSessionState(context.Background(), entity.UpdateSessionStateRequest{
				SessionID: monoflake.ID(int64(k.SessionID)).String(), MachineID: 5,
				Status: machinectrl.SessionKilled, EndedAt: &now,
			})
		}()
	}
	return nil
}

func (d *daemon) Close() error { return nil }

// An organization over its limit of agents, on a database with the server's
// own controller and repository under an add-on's hook: stopping an agent and
// launching it again is refused, and restarting it is not.
func TestRestart_OverTheLimit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.Machine{}, &model.Session{}, &model.ForkFolder{}); err != nil {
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

	limit, asked := int64(2), 0
	refused := &addon.Refusal{Status: http.StatusForbidden, Message: "Your organization has reached its limit of active agents."}
	base.SetHooks([]addon.Hooks{{AgentStarting: func(tx *gorm.DB, s addon.AgentSession) error {
		asked++
		var n int64
		if err := tx.Model(&model.Session{}).Where("user_id = ? AND status IN ?", s.UserID, []string{"starting", "running"}).Count(&n).Error; err != nil {
			return err
		}
		if n > limit {
			return refused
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
	launch := func(workspace int64) (string, error) {
		res, err := one.Launch(t.Context(), Request{UserID: userID, WorkspaceID: monoflake.ID(workspace).String(), MachineID: machine5, Kind: "claude-code"})
		if err != nil {
			return "", err
		}
		return res.Session.ID, nil
	}
	running := func() (n int64) {
		db.Model(&model.Session{}).Where("status IN ?", []string{"starting", "running"}).Count(&n)
		return n
	}

	first, err := launch(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := launch(2); err != nil {
		t.Fatal(err)
	}
	limit = 1 // lowered below what is in use: and the license's is 2, in use
	asked = 0

	res, err := one.Restart(t.Context(), RestartRequest{UserID: userID, SessionID: first})
	if err != nil {
		t.Fatalf("restart over the limit: %v", err)
	}
	if asked != 0 || running() != 2 || res.Session.ID == first {
		t.Errorf("the add-on was asked %d times; %d run; new session %s", asked, running(), res.Session.ID)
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
	if _, err := launch(1); !errors.As(err, &got) || got != refused {
		t.Errorf("stop then launch: %v", err)
	}
	if running() != 1 {
		t.Errorf("%d run", running())
	}
}
