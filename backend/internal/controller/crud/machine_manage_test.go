// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	machinerules "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/daemon/wire"
)

// A stored flag says "online" forever when a daemon is killed, which is
// exactly the moment somebody is looking at the screen to find out.
func TestListMachinesDerivesOnlineFromTheLastHeartbeat(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()

	now := time.Now()
	fresh := now.Add(-time.Second)
	stale := now.Add(-2 * machinerules.OnlineThreshold)

	env.repo.EXPECT().ListMachines(gomock.Any(), uid).Return([]model.Machine{
		{ID: 1, UserID: uid, Name: "live", Enabled: true, LastSeenAt: &fresh},
		{ID: 2, UserID: uid, Name: "gone", Enabled: true, LastSeenAt: &stale},
		{ID: 3, UserID: uid, Name: "never", Enabled: true},
	}, nil)
	env.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), uid).
		Return(map[int64]int{1: 2}, nil)

	rs, err := env.controller.ListMachines(t.Context(), entity.ListMachinesRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatalf("ListMachines: %v", err)
	}
	if len(rs.Machines) != 3 {
		t.Fatalf("machines = %d, want 3", len(rs.Machines))
	}
	want := map[string]bool{"live": true, "gone": false, "never": false}
	for _, m := range rs.Machines {
		if m.Online != want[m.Name] {
			t.Errorf("%s online = %v, want %v", m.Name, m.Online, want[m.Name])
		}
		if m.ID == "" {
			t.Errorf("%s has no base62 id", m.Name)
		}
	}

	// Zero is a real answer for a machine with no agents on it, and the count
	// comes from one query rather than one per machine.
	counts := map[string]int{}
	for _, m := range rs.Machines {
		counts[m.Name] = m.Sessions
	}
	if counts["live"] != 2 || counts["gone"] != 0 || counts["never"] != 0 {
		t.Errorf("session counts = %v", counts)
	}
}

// A machine list with no numbers on it is still the page somebody asked for.
func TestTheListSurvivesLosingItsCounts(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()

	env.repo.EXPECT().ListMachines(gomock.Any(), uid).
		Return([]model.Machine{{ID: 1, UserID: uid, Name: "live", Enabled: true}}, nil)
	env.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), uid).
		Return(nil, errors.New("the counting query failed"))

	rs, err := env.controller.ListMachines(t.Context(), entity.ListMachinesRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatalf("a failed count lost the whole list: %v", err)
	}
	if len(rs.Machines) != 1 || rs.Machines[0].Sessions != 0 {
		t.Errorf("machines = %+v", rs.Machines)
	}
}

// Without pointers, a rename would silently re-enable a machine somebody had
// deliberately turned off — a bug discovered by a machine coming back to life.
func TestUpdateMachineTouchesOnlyWhatWasSent(t *testing.T) {
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	existing := model.Machine{ID: 5, UserID: uid, Name: "old name", Enabled: false}

	t.Run("rename leaves the kill switch alone", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).Return(existing, nil)

		var saved model.Machine
		env.repo.EXPECT().UpdateMachine(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ any, m model.Machine, _ ...string) (model.Machine, error) { saved = m; return m, nil })

		name := "new name"
		if _, err := env.controller.UpdateMachine(t.Context(), entity.UpdateMachineRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Name: &name,
		}); err != nil {
			t.Fatalf("UpdateMachine: %v", err)
		}
		if saved.Name != "new name" {
			t.Errorf("name = %q", saved.Name)
		}
		if saved.Enabled {
			t.Error("a rename re-enabled a machine that was deliberately disabled")
		}
	})

	t.Run("enabling leaves the name alone", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).Return(existing, nil)

		var saved model.Machine
		env.repo.EXPECT().UpdateMachine(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ any, m model.Machine, _ ...string) (model.Machine, error) { saved = m; return m, nil })

		on := true
		if _, err := env.controller.UpdateMachine(t.Context(), entity.UpdateMachineRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Enabled: &on,
		}); err != nil {
			t.Fatalf("UpdateMachine: %v", err)
		}
		if saved.Name != "old name" {
			t.Errorf("enabling changed the name to %q", saved.Name)
		}
		if !saved.Enabled {
			t.Error("the machine was not enabled")
		}
	})
}

func TestMachineReadsRejectUnusableIDs(t *testing.T) {
	env := newTestController(t) // no repository calls may happen
	if _, err := env.controller.GetMachine(t.Context(), entity.GetMachineRequest{UserID: "", MachineID: "x"}); err == nil {
		t.Error("GetMachine accepted an absent user")
	}
	if _, err := env.controller.ListMachines(t.Context(), entity.ListMachinesRequest{UserID: ""}); err == nil {
		t.Error("ListMachines accepted an absent user")
	}
	if err := env.controller.DeleteMachine(t.Context(), entity.DeleteMachineRequest{UserID: "", MachineID: "x"}); err == nil {
		t.Error("DeleteMachine accepted an absent user")
	}
}

// setCeiling sets the server's machines.maxSessions for one test.
func setCeiling(t *testing.T, n int) {
	was := MachineMaxSessions
	t.Cleanup(func() { MachineMaxSessions = was })
	MachineMaxSessions = n
}

// A machine's own cap is stored as sent, and null takes it back to the
// server's; a request that does not mention it leaves it alone.
func TestUpdateMachineSetsAndClearsItsSessionCap(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ceiling  int
		was      *int
		set      bool
		limit    *int
		want     *int
		wantView int
	}{
		{name: "set", ceiling: 8, set: true, limit: intPtr(3), want: intPtr(3), wantView: 3},
		{name: "set to the ceiling", ceiling: 8, set: true, limit: intPtr(8), want: intPtr(8), wantView: 8},
		{name: "no cap under no ceiling", was: intPtr(3), set: true, limit: intPtr(0), want: intPtr(0), wantView: 0},
		{name: "above 8 under no ceiling", set: true, limit: intPtr(50), want: intPtr(50), wantView: 50},
		{name: "cleared", ceiling: 8, was: intPtr(3), set: true, want: nil, wantView: 8},
		{name: "not mentioned", ceiling: 8, was: intPtr(3), want: intPtr(3), wantView: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setCeiling(t, tc.ceiling)
			env := newMachineTelemetryEnv(t)
			env.repo.EXPECT().GetMachine(gomock.Any(), int64(9), testUserID).
				Return(model.Machine{ID: 9, UserID: testUserID, Enabled: true, MaxSessions: tc.was}, nil)
			var saved model.Machine
			env.repo.EXPECT().UpdateMachine(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ any, m model.Machine, _ ...string) (model.Machine, error) { saved = m; return m, nil })

			rs, err := env.controller.UpdateMachine(t.Context(), entity.UpdateMachineRequest{
				UserID: testUserIDStr, MachineID: monoflake.ID(9).String(),
				SetMaxSessions: tc.set, MaxSessions: tc.limit,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !sameLimit(saved.MaxSessions, tc.want) {
				t.Errorf("stored cap = %v, want %v", saved.MaxSessions, tc.want)
			}
			if rs.Machine.SessionLimit != tc.wantView || !sameLimit(rs.Machine.MaxSessions, tc.want) {
				t.Errorf("view = %v/%d, want %v/%d", rs.Machine.MaxSessions, rs.Machine.SessionLimit, tc.want, tc.wantView)
			}
			if rs.Machine.SessionCeiling != tc.ceiling {
				t.Errorf("ceiling = %d, want %d", rs.Machine.SessionCeiling, tc.ceiling)
			}
		})
	}
}

// Refused before the machine is read, so nothing is stored. Under a ceiling a
// machine may only go lower, and "no cap" would go past it.
func TestUpdateMachineRefusesASessionCapOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		ceiling int
		n       int
		want    string
	}{
		{0, -1, "between 0 and 1000"},
		{0, MaxMachineSessionsOverride + 1, "between 0 and 1000"},
		{8, 9, "between 1 and 8, the server's limit"},
		{8, 0, "between 1 and 8, the server's limit"},
		{8, -1, "between 1 and 8, the server's limit"},
	} {
		setCeiling(t, tc.ceiling)
		env := newTestController(t) // no repository calls may happen
		_, err := env.controller.UpdateMachine(t.Context(), entity.UpdateMachineRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(),
			SetMaxSessions: true, MaxSessions: intPtr(tc.n),
		})
		var launchErr *entity.LaunchError
		if !errors.As(err, &launchErr) || !errors.Is(launchErr.Kind, entity.ErrLaunchInvalid) ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("ceiling %d, maxSessions %d: err = %v, want an invalid request saying %q", tc.ceiling, tc.n, err, tc.want)
		}
	}
}

// The server's cap applies until the machine sets one, and is the ceiling of
// one it sets: lowering it lowers a cap stored above it, or a stored "no cap".
func TestMachineViewSessionLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ceiling int
		own     *int
		want    int
	}{
		{"no cap of its own", 5, nil, 5},
		{"its own, lower", 5, intPtr(2), 2},
		{"its own, the same", 5, intPtr(5), 5},
		{"its own, above a lowered ceiling", 5, intPtr(9), 5},
		{"its own no cap, under a ceiling", 5, intPtr(0), 5},
		{"no ceiling, its own", 0, intPtr(50), 50},
		{"no ceiling, its own no cap", 0, intPtr(0), 0},
		{"no ceiling, nothing of its own", 0, nil, 0},
	} {
		setCeiling(t, tc.ceiling)
		if got := toMachineView(model.Machine{MaxSessions: tc.own}, time.Now(), 0, 0).SessionLimit; got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// Who is about to stop an agent needs the count itself, not none in its place.
func TestGetMachine_NeedSessions(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	failed := errors.New("the counting query failed")
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(1), uid).Return(model.Machine{ID: 1, UserID: uid}, nil).Times(2)
	env.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), uid).Return(nil, failed).Times(2)

	rq := entity.GetMachineRequest{UserID: testUserBase62, MachineID: monoflake.ID(1).String()}
	if _, err := env.controller.GetMachine(t.Context(), rq); err != nil {
		t.Errorf("for a page: %v", err)
	}
	rq.NeedSessions = true
	if _, err := env.controller.GetMachine(t.Context(), rq); !errors.Is(err, failed) {
		t.Errorf("to restart: %v", err)
	}
}

// A machine somebody left since is held until it was let renew, is sent a new
// token once, and says so where it is shown.
func TestMachineCredential(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	rq := entity.MachineCredentialRequest{MachineID: 9, UserID: uid, From: "10.0.0.1", CanKeep: true}
	check := func() *entity.MachineCredentialResponse {
		t.Helper()
		rs, err := env.controller.MachineCredential(t.Context(), rq)
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	reads := func(m model.Machine) {
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(9), uid).Return(m, nil)
	}

	// Revocation applies even before the first change of the account's number.
	reads(model.Machine{ID: 9, UserID: uid})
	if _, err := env.controller.MachineCredential(t.Context(), rq); !errors.Is(err, machinerules.ErrMachineDisabled) {
		t.Errorf("disabled machine: %v", err)
	}
	reads(model.Machine{ID: 9, UserID: uid, Enabled: true})
	if rs := check(); rs.Held || rs.Token != "" {
		t.Errorf("nobody left: %+v", rs)
	}

	env.number = 2
	reads(model.Machine{ID: 9, UserID: uid, Enabled: true, TokenNumber: 2})
	if rs := check(); rs.Held || rs.Token != "" {
		t.Errorf("made since: %+v", rs)
	}
	reads(model.Machine{ID: 9, UserID: uid, Enabled: true, TokenNumber: 1})
	if rs := check(); !rs.Held || rs.Token != "" {
		t.Errorf("not let renew: %+v", rs)
	}

	let := model.Machine{ID: 9, UserID: uid, Enabled: true, TokenNumber: 1, RenewNumber: 2, RenewFrom: "10.0.0.1"}
	rq.CanKeep = false
	reads(let)
	if rs := check(); rs.Held || rs.Token != "" {
		t.Errorf("a daemon that cannot keep one: %+v", rs)
	}
	rq.CanKeep = true
	reads(let)
	var stored string
	made := base.MachineRenewal{MachineID: 9, Number: 2, From: "10.0.0.1"}
	env.repo.EXPECT().SetNextMachineToken(gomock.Any(), made, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ base.MachineRenewal, hash string) (bool, error) {
			stored = hash
			return true, nil
		})
	if rs := check(); rs.Held || !machinerules.SecretMatches(stored, rs.Token) {
		t.Errorf("let renew: %+v", rs)
	}

	// A connection that came in with a token renewed since.
	rq.TokenHash = "old"
	reads(model.Machine{ID: 9, UserID: uid, Enabled: true, TokenNumber: 2, TokenHash: "new"})
	if rs := check(); !rs.Held || !rs.Stale || rs.Token != "" {
		t.Errorf("a stale connection: %+v", rs)
	}
	rq.TokenHash = ""

	// One was already made: none for whoever else asks, and the machine waits.
	reads(let)
	env.repo.EXPECT().SetNextMachineToken(gomock.Any(), made, gomock.Any()).Return(false, nil)
	env.repo.EXPECT().EndMachineRenewal(gomock.Any(), made).Return(true, nil)
	if rs := check(); !rs.Held || rs.Stale || rs.Token != "" {
		t.Errorf("a second token: %+v", rs)
	}

	// The row moved on between the read and the write: nothing is made or taken
	// back, and the answer is what holds now.
	reads(let)
	env.repo.EXPECT().SetNextMachineToken(gomock.Any(), made, gomock.Any()).Return(false, nil)
	env.repo.EXPECT().EndMachineRenewal(gomock.Any(), made).Return(false, nil)
	reads(model.Machine{ID: 9, UserID: uid, Enabled: true, TokenNumber: 2})
	if rs := check(); rs.Held || rs.Token != "" {
		t.Errorf("renewed meanwhile: %+v", rs)
	}

	failed := errors.New("down")
	reads(let)
	env.repo.EXPECT().SetNextMachineToken(gomock.Any(), made, gomock.Any()).Return(false, failed)
	if rs, err := env.controller.MachineCredential(t.Context(), rq); !errors.Is(err, failed) || rs != nil {
		t.Errorf("a token nobody kept was handed out: %+v, %v", rs, err)
	}
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(9), uid).Return(model.Machine{}, failed)
	if _, err := env.controller.MachineCredential(t.Context(), rq); !errors.Is(err, failed) {
		t.Errorf("unreadable machine: %v", err)
	}
	env.numberErr = failed
	if _, err := env.controller.MachineCredential(t.Context(), rq); !errors.Is(err, failed) {
		t.Errorf("unreadable number: %v", err)
	}
}

func TestMachineViewOfAHeldMachine(t *testing.T) {
	now := time.Now()
	seen, longAgo := now.Add(-time.Second), now.Add(-time.Hour)
	on := model.Machine{ID: 9, TokenNumber: 1, InstanceID: "a", LastSeenAt: &seen, ConnectedFrom: "10.0.0.1"}
	type said struct {
		stale, needs, will bool
		from               string
	}
	for name, tc := range map[string]struct {
		change func(*model.Machine)
		number int64
		want   said
	}{
		"nobody left":        {func(*model.Machine) {}, 0, said{from: "10.0.0.1"}},
		"made since":         {func(*model.Machine) {}, 1, said{from: "10.0.0.1"}},
		"offline":            {func(m *model.Machine) { m.LastSeenAt = &longAgo }, 0, said{will: true}},
		"two sockets lately": {func(m *model.Machine) { m.ContestedAt = &seen }, 1, said{will: true, from: "10.0.0.1"}},
		"stopped just now":   {func(m *model.Machine) { m.InstanceID = "" }, 1, said{will: true, from: "10.0.0.1"}},
		"two sockets once":   {func(m *model.Machine) { m.ContestedAt = &longAgo }, 1, said{from: "10.0.0.1"}},
		"let renew":          {func(m *model.Machine) { m.RenewNumber, m.RenewFrom = 2, "10.0.0.1" }, 2, said{stale: true, from: "10.0.0.1"}},
		"held":               {func(*model.Machine) {}, 2, said{needs: true, will: true, from: "10.0.0.1"}},
	} {
		m := on
		tc.change(&m)
		v := toMachineView(m, now, 0, tc.number)
		if got := (said{v.CredentialStale, v.NeedsConfirmation, v.WillNeedConfirmation, v.ConnectedFrom}); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestConfirmMachine(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.number = 3
	rq := entity.ConfirmMachineRequest{UserID: testUserBase62, MachineID: monoflake.ID(9).String(), ConnectedFrom: "10.0.0.1"}
	confirm := func() error { return env.controller.ConfirmMachine(t.Context(), rq) }
	stored := func(ok bool, err error) {
		env.repo.EXPECT().ConfirmMachine(gomock.Any(), int64(9), uid, "10.0.0.1", int64(3), gomock.Any()).Return(ok, err)
	}

	stored(true, nil)
	if err := confirm(); err != nil {
		t.Error(err)
	}
	// The socket here is asked to answer, so it is let in at once.
	conn := &pinged{}
	machines := machinerules.NewRegistry("a")
	machines.Add(9, conn)
	env.controller.(*controller).machines = machines
	stored(true, nil)
	if err := confirm(); err != nil || conn.pings != 1 {
		t.Errorf("%v, asked %d times", err, conn.pings)
	}
	stored(false, nil)
	if err := confirm(); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("it connects from elsewhere now: %v", err)
	}
	failed := errors.New("down")
	stored(false, failed)
	if err := confirm(); !errors.Is(err, failed) {
		t.Errorf("unstored: %v", err)
	}
	env.numberErr = failed
	if err := confirm(); !errors.Is(err, failed) {
		t.Errorf("unreadable number: %v", err)
	}
	rq.MachineID = ""
	if err := confirm(); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no machine named: %v", err)
	}
}

func TestMachinesAreNotShownWithoutTheNumber(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.numberErr = errors.New("down")
	env.repo.EXPECT().ListMachines(gomock.Any(), uid).Return(nil, nil)
	env.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), uid).Return(nil, nil).Times(2)
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(9), uid).Return(model.Machine{ID: 9}, nil)
	if _, err := env.controller.ListMachines(t.Context(), entity.ListMachinesRequest{UserID: testUserBase62}); !errors.Is(err, env.numberErr) {
		t.Errorf("listed without knowing which are held: %v", err)
	}
	if _, err := env.controller.GetMachine(t.Context(), entity.GetMachineRequest{UserID: testUserBase62, MachineID: monoflake.ID(9).String()}); !errors.Is(err, env.numberErr) {
		t.Errorf("shown without knowing whether it is held: %v", err)
	}
}

type pinged struct{ pings int }

func (p *pinged) Send(wire.Frame) error { return nil }
func (p *pinged) Close() error          { return nil }
func (p *pinged) Ping()                 { p.pings++ }

// An agentrqd connected here that cannot keep a new token will be asked about.
func TestMachineViewOfAnOlderDaemonHere(t *testing.T) {
	env := newTestController(t)
	c := env.controller.(*controller)
	now := time.Now()
	m := model.Machine{ID: 9, InstanceID: "a", LastSeenAt: &now}
	says := func() (will, update bool) {
		v := c.machineView(m, now, 0, 0)
		return v.WillNeedConfirmation, v.NeedsUpdate
	}
	will := func() bool {
		will, update := says()
		if update != will {
			t.Errorf("needs update %v, will need confirmation %v", update, will)
		}
		return will
	}
	if will() {
		t.Error("with no connections to ask")
	}
	conn := &pinged{}
	c.machines = machinerules.NewRegistry("a")
	if will() {
		t.Error("connected to another server")
	}
	c.machines.Add(9, conn)
	if will, update := says(); !will || update {
		t.Errorf("before it has said anything: will %v, update %v", will, update)
	}
	c.machines.SetCapabilities(9, conn, nil)
	if !will() {
		t.Error("an older agentrqd is said to renew by itself")
	}
	// The row names another server: what was left here says nothing of it.
	m.InstanceID = "b"
	if will() {
		t.Error("a socket left here answers for a machine connected elsewhere")
	}
	m.InstanceID = "a"
	// Held, it is still the older one.
	c.machines.Hold(9, conn, true, c.machines.Holds(0))
	if !will() {
		t.Error("a held older agentrqd is not said to need an update")
	}
	c.machines.SetCapabilities(9, conn, []string{wire.CapabilityRenewToken})
	if will() {
		t.Error("one that can keep a token")
	}
}
