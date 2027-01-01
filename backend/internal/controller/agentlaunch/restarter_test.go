// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/daemon/wire"
)

type storedSecret struct {
	secret string
	err    error
}

func (s storedSecret) Stored(context.Context) (config.Service, error) {
	if s.err != nil {
		return nil, s.err
	}
	base, err := configOf("auth:\n  mcpJwtSecret: yaml\n")
	if err != nil {
		return nil, err
	}
	block, _ := json.Marshal(map[string]any{"mcpJwtSecret": s.secret})
	return config.Overlay(base, map[string][]byte{"auth": block})
}

// configOf is a config of base, whichever environment the tests run in.
func configOf(base string) (config.Service, error) {
	files := fstest.MapFS{"_config/base.yaml": {Data: []byte(base)}}
	for _, env := range []string{"development", os.Getenv("ENV")} {
		files["_config/"+env+".yaml"] = &fstest.MapFile{}
	}
	return config.NewFS(files)
}

type aStored struct{ config.Service }

func (a aStored) Stored(context.Context) (config.Service, error) { return a.Service, nil }

type filledKeys []string

func (f *filledKeys) FillSessionTokenKeys(_ context.Context, key, other string) error {
	*f = append(*f, key, other)
	return nil
}

type restartSessions struct {
	stale   *entity.SessionView
	err     error
	asked   []entity.StaleSessionRequest
	settled chan string
}

func (r *restartSessions) StaleSession(_ context.Context, req entity.StaleSessionRequest) (*entity.SessionView, error) {
	r.asked = append(r.asked, req)
	return r.stale, r.err
}

func (r *restartSessions) StartedAgain(_ context.Context, sessionID string) error {
	r.settled <- sessionID
	return r.err
}

// logLines hands each log line to a test that reads while another goroutine
// still writes.
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

func captureLines(t *testing.T) logLines {
	t.Helper()
	lines := make(logLines, 64)
	old := zlog.Logger
	zlog.Logger = zerolog.New(lines)
	t.Cleanup(func() { zlog.Logger = old })
	return lines
}

// await reads lines until one holds want.
func (l logLines) await(t *testing.T, want string) string {
	t.Helper()
	for deadline := time.After(5 * time.Second); ; {
		select {
		case line := <-l:
			if strings.Contains(line, want) {
				return line
			}
		case <-deadline:
			t.Fatalf("never said %q", want)
		}
	}
}

func drain(l logLines) (all string) {
	for {
		select {
		case line := <-l:
			all += line
		default:
			return all
		}
	}
}

func receive[T any](t *testing.T, ch chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("nothing came")
		var none T
		return none
	}
}

// restarter signs with "new" while stored is what is stored, and hands each
// launch to launched.
func restarter(stored storedSecret, sessions RestartSessions, launchErr error) (*Restarter, chan string) {
	launched := make(chan string, 4)
	return NewRestarter(RestarterParams{
		Config: stored, Fingerprint: printOf, Secret: "new", Sessions: sessions,
		Launch: func(_ context.Context, userID string, s entity.SessionView) error {
			launched <- userID + " " + s.ID
			return launchErr
		},
	}), launched
}

var restartID = machinectrl.Identity{MachineID: 11, UserID: 5}

func printOf(secret string) string { return security.SecretFingerprint("row-key", secret) }

// Only a process signing with the stored secret may act on the others' agents.
func TestInUse(t *testing.T) {
	for name, tc := range map[string]struct {
		stored storedSecret
		want   bool
		fails  bool
	}{
		"on the stored secret":       {stored: storedSecret{secret: "new"}, want: true},
		"not restarted since a save": {stored: storedSecret{secret: "newer"}},
		"the secret cannot be read":  {stored: storedSecret{err: errors.New("no database")}, fails: true},
	} {
		a, _ := restarter(tc.stored, nil, nil)
		got, err := a.InUse(t.Context())
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		key := func(userID string) string {
			t.Helper()
			k, err := a.TokenKey(t.Context(), userID)
			if err != nil {
				t.Fatal(err)
			}
			return k
		}
		if key("u") != printOf("new") {
			t.Errorf("signs with key %q", key("u"))
		}
		// Somebody left u's account twice: what was launched before is stale.
		a.p.Number = func(_ context.Context, userID string) (int64, error) { return map[string]int64{"u": 2}[userID], nil }
		if key("u") != printOf("new")+".2" || key("v") != printOf("new") {
			t.Errorf("after two left: %q and %q", key("u"), key("v"))
		}
		a.p.Number = func(context.Context, string) (int64, error) { return 0, errors.New("unreadable") }
		if k, err := a.TokenKey(t.Context(), "u"); err == nil || k != "" {
			t.Errorf("unreadable: %q, %v", k, err)
		}
		// Nothing is recorded as ended while it cannot be told whether the
		// session starts again.
		recorded := 0
		at := time.Now()
		if got := a.RecordState(t.Context(), restartID, 2, entity.UpdateSessionStateRequest{EndedAt: &at},
			func(context.Context, entity.UpdateSessionStateRequest) error { recorded++; return nil }); got != nil || recorded != 0 {
			t.Errorf("unreadable: %+v, recorded %d", got, recorded)
		}
	}
}

// An ended agent's row is kept, and nothing is recorded while it cannot be
// read whether it starts again.
func TestRecordState(t *testing.T) {
	now := time.Now()
	stale := &entity.SessionView{ID: monoflake.ID(9).String()}
	for name, tc := range map[string]struct {
		ended    *time.Time
		stale    *entity.SessionView
		readErr  error
		writeErr error
		records  bool
		kept     bool
		says     string
	}{
		"it runs":                     {records: true, stale: stale},
		"it ended":                    {ended: &now, stale: stale, records: true, kept: true},
		"its secret is the same":      {ended: &now, records: true},
		"the sessions cannot be read": {ended: &now, readErr: errors.New("no database"), says: "could not read whether the session starts again"},
		"the state is not recorded":   {ended: &now, stale: stale, writeErr: errors.New("no database"), records: true, kept: true, says: "could not record session state"},
	} {
		t.Run(name, func(t *testing.T) {
			lines := captureLines(t)
			sessions := &restartSessions{stale: tc.stale, err: tc.readErr}
			a, _ := restarter(storedSecret{secret: "new"}, sessions, nil)
			var recorded []entity.UpdateSessionStateRequest
			got := a.RecordState(t.Context(), restartID, 9, entity.UpdateSessionStateRequest{EndedAt: tc.ended},
				func(_ context.Context, req entity.UpdateSessionStateRequest) error {
					recorded = append(recorded, req)
					return tc.writeErr
				})
			if (got != nil) != tc.kept {
				t.Errorf("to start: %+v", got)
			}
			if tc.records != (len(recorded) == 1) || tc.records && recorded[0].Again != tc.kept {
				t.Errorf("recorded %+v", recorded)
			}
			if tc.ended != nil {
				asked := sessions.asked[0]
				if asked.MachineID != 11 || asked.UserID != 5 || asked.SessionID != 9 || asked.TokenKey != printOf("new") || asked.InUse == nil {
					t.Errorf("asked %+v", asked)
				}
			} else if len(sessions.asked) != 0 {
				t.Errorf("asked of one that runs: %+v", sessions.asked)
			}
			if said := drain(lines); tc.says == "" && said != "" || !strings.Contains(said, tc.says) {
				t.Errorf("said %q, want %q", said, tc.says)
			}
		})
	}
}

// Running agents of a refused token are stopped, the stop audited once, and
// ended ones start again.
func TestReconciled(t *testing.T) {
	runs := entity.SessionView{ID: monoflake.ID(2).String(), WorkspaceID: "w", MachineID: "m"}
	ended := entity.SessionView{ID: monoflake.ID(3).String()}
	for name, sendErr := range map[string]error{"sent": nil, "the kill cannot be sent": errors.New("socket closed")} {
		t.Run(name, func(t *testing.T) {
			lines := captureLines(t)
			sessions := &restartSessions{settled: make(chan string, 4)}
			a, launched := restarter(storedSecret{secret: "new"}, sessions, nil)
			var killed []uint64
			send := func(f wire.Frame) error {
				c, _ := wire.ParseControl(f)
				var k wire.KillSession
				_ = json.Unmarshal(c.Body, &k)
				killed = append(killed, k.SessionID)
				return sendErr
			}
			res := &entity.ReconcileSessionsResponse{Stale: []entity.SessionView{runs}, Ended: []entity.SessionView{ended}}
			var said string
			// The hello and the heartbeat after it both name it.
			for range 2 {
				a.Reconciled(t.Context(), restartID, res, send, nil)
				if got, want := receive(t, launched), monoflake.ID(5).String()+" "+ended.ID; got != want {
					t.Errorf("launched %s, want %s", got, want)
				}
				if got := receive(t, sessions.settled); got != ended.ID {
					t.Errorf("forgot %s, want %s", got, ended.ID)
				}
			}
			said = drain(lines)
			if !reflect.DeepEqual(killed, []uint64{2, 2}) {
				t.Errorf("killed %v, want session 2 at each report", killed)
			}
			audited := strings.Count(said, `"action":"machine.terminal.stop"`)
			if want := map[bool]int{true: 1}[sendErr == nil]; audited != want || strings.Count(said, `"cause":"secret_replaced"`) != want {
				t.Errorf("audited %d times, want %d: %s", audited, want, said)
			}

			// One made with this secret was ended by the account's number.
			a.Reconciled(t.Context(), restartID, &entity.ReconcileSessionsResponse{
				Stale: []entity.SessionView{{ID: monoflake.ID(3).String(), TokenKey: a.tokenKey}},
			}, send, nil)
			said = drain(lines)
			if want := map[bool]int{true: 1}[sendErr == nil]; strings.Count(said, `"cause":"member_removed"`) != want {
				t.Errorf("why it stopped: %s", said)
			}
		})
	}
}

// A failure for good is said where a failed launch is, and the session
// forgotten; one for now keeps it.
func TestStart(t *testing.T) {
	s := entity.SessionView{ID: monoflake.ID(9).String(), Kind: "claude-code"}
	for name, tc := range map[string]struct {
		err     error
		says    string
		forgets bool
		fails   bool
	}{
		"started":                  {says: "started an agent again", forgets: true},
		"the launch fails":         {err: errors.New("no folder"), says: "could not start an agent again with a new token", forgets: true, fails: true},
		"another is starting it":   {err: entity.ErrStartLater},
		"it cannot be started yet": {err: fmt.Errorf("%w: %w", entity.ErrStartLater, errors.New("no database")), says: "could not start an agent again yet"},
	} {
		t.Run(name, func(t *testing.T) {
			lines := captureLines(t)
			sessions := &restartSessions{settled: make(chan string, 4)}
			a, launched := restarter(storedSecret{secret: "new"}, sessions, tc.err)
			failed := make(chan wire.SessionState, 4)
			a.Start(restartID, s, func(id string, st wire.SessionState) {
				if id != s.ID {
					t.Errorf("announced %s", id)
				}
				failed <- st
			})
			receive(t, launched)
			if tc.says != "" {
				lines.await(t, tc.says)
			}
			if tc.fails {
				want := wire.SessionState{State: machinectrl.SessionFailed, Kind: "claude-code", Error: "the agent could not be started again: no folder"}
				if got := receive(t, failed); got != want {
					t.Errorf("announced %+v", got)
				}
			}
			if tc.forgets {
				if got := receive(t, sessions.settled); got != s.ID {
					t.Errorf("forgot %s", got)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
			if len(sessions.settled) != 0 || len(failed) != 0 {
				t.Errorf("forgot %d, announced %d", len(sessions.settled), len(failed))
			}
		})
	}
}

// A kept session that was started again, and cannot be forgotten, is only said.
func TestAForgetThatFailsIsLogged(t *testing.T) {
	lines := captureLines(t)
	a, _ := restarter(storedSecret{secret: "new"}, &restartSessions{settled: make(chan string, 1), err: errors.New("no database")}, nil)
	a.Start(restartID, entity.SessionView{ID: monoflake.ID(3).String()}, nil)
	lines.await(t, "could not forget a session")
}

// The sessions from before get the stored secret's key, and none when that
// cannot be read. A server without a stored config starts nothing again.
func TestTokenKeysAreKeptBeforeTheSecretIsReplaced(t *testing.T) {
	var filled filledKeys
	if err := KeepTokenKeys(t.Context(), storedSecret{secret: "former"}, security.Keys{Current: "row-key"}, &filled); err != nil || !reflect.DeepEqual(filled, filledKeys{printOf("former"), ""}) {
		t.Errorf("filled %v, %v", filled, err)
	}
	filled = nil
	if err := KeepTokenKeys(t.Context(), storedSecret{secret: "former"}, security.Keys{Current: "next-key", Other: "row-key"}, &filled); err != nil || !reflect.DeepEqual(filled, filledKeys{security.SecretFingerprint("next-key", "former"), printOf("former")}) {
		t.Errorf("filled with both keys %v, %v", filled, err)
	}
	if err := KeepTokenKeys(t.Context(), storedSecret{err: errors.New("no database")}, security.Keys{Current: "row-key"}, &filled); err == nil || len(filled) != 2 {
		t.Errorf("filled %v, %v", filled, err)
	}
	none := NewRestarter(RestarterParams{})
	now := time.Now()
	recorded := 0
	ended := none.RecordState(t.Context(), restartID, 1, entity.UpdateSessionStateRequest{EndedAt: &now},
		func(context.Context, entity.UpdateSessionStateRequest) error { recorded++; return nil })
	none.Reconciled(t.Context(), restartID, &entity.ReconcileSessionsResponse{Ended: []entity.SessionView{{}}}, nil, nil)
	if key, err := none.TokenKey(t.Context(), "u"); key != "" || err != nil {
		t.Errorf("no restarter: %q, %v", key, err)
	}
	if none != nil || ended != nil || recorded != 1 {
		t.Error("a server without a stored config starts agents again")
	}
}

// An env var of digits is stored as a number. However that reads, it is what
// the server signs with, so it is what the stored secret must read as.
func TestAStoredSecretOfDigitsIsReadAsTheServersOwn(t *testing.T) {
	base, err := configOf("auth: {}\n")
	if err != nil {
		t.Fatal(err)
	}
	digits := "3141592653589793"
	stored, err := config.Overlay(base, map[string][]byte{"auth": []byte(`{"mcpJwtSecret":` + digits + `}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := agentSecret(t.Context(), aStored{stored}); err != nil || got != digits {
		t.Errorf("read %q, %v", got, err)
	}
}

// A closed account's agents are not started again until it is open.
func TestRestarterLeavesAClosedAccount(t *testing.T) {
	a, launched := restarter(storedSecret{secret: "new"}, nil, nil)
	a.p.Closed = func(userID int64) bool { return userID == restartID.UserID }
	a.Start(restartID, entity.SessionView{ID: "s1"}, nil)
	select {
	case got := <-launched:
		t.Errorf("started %s", got)
	case <-time.After(100 * time.Millisecond):
	}
}
