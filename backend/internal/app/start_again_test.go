// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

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

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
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

// receive is what comes on ch, rather than a test that hangs when nothing does.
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

type filledKeys []string

func (f *filledKeys) FillSessionTokenKeys(_ context.Context, key, other string) error {
	*f = append(*f, key, other)
	return nil
}

func printOf(secret string) string { return security.SecretFingerprint("row-key", secret) }

// againOn is a server signing with "new" while stored is what is stored, and
// the launches it makes.
func againOn(stored storedSecret, launchErr error) (*startAgain, chan entity.SessionView) {
	launched := make(chan entity.SessionView, 4)
	return &startAgain{
		key:         printOf("new"),
		fingerprint: printOf,
		secret:      func(ctx context.Context) (string, error) { return agentSecret(ctx, stored) },
		launch: func(_ context.Context, userID string, s entity.SessionView) error {
			if userID != monoflake.ID(5).String() {
				return errors.New("launched for " + userID)
			}
			launched <- s
			return launchErr
		},
	}, launched
}

// A machine's agents of the former secret are stopped where they run and
// started where they have ended, only by a server on the stored secret.
func TestAgentsOfTheFormerSecretStartAgain(t *testing.T) {
	runs := entity.SessionView{ID: monoflake.ID(2).String(), WorkspaceID: "w", MachineID: "m"}
	ended := entity.SessionView{ID: monoflake.ID(3).String()}
	for name, tc := range map[string]struct {
		stored  storedSecret
		sendErr error
		acts    bool
	}{
		"on the stored secret":       {stored: storedSecret{secret: "new"}, acts: true},
		"the kill cannot be sent":    {stored: storedSecret{secret: "new"}, sendErr: errors.New("socket closed"), acts: true},
		"not restarted since a save": {stored: storedSecret{secret: "newer"}},
		"the secret cannot be read":  {stored: storedSecret{err: errors.New("no database")}},
	} {
		t.Run(name, func(t *testing.T) {
			buf := captureLog(t)
			logs := buf.String
			again, launched := againOn(tc.stored, nil)
			rec := &recordedState{settled: make(chan string, 4), decided: entity.ReconcileSessionsResponse{Stale: []entity.SessionView{runs}, Ended: []entity.SessionView{ended}}}
			var killed []uint64
			send := func(f wire.Frame) error {
				c, _ := wire.ParseControl(f)
				var k wire.KillSession
				_ = json.Unmarshal(c.Body, &k)
				killed = append(killed, k.SessionID)
				return tc.sendErr
			}
			// The hello and the heartbeat after it both name it.
			for range 2 {
				reconcile(t.Context(), rec, machine.Identity{MachineID: 11, UserID: 5}, true, send, nil, again, []uint64{2})
			}
			if rec.reconciled[0].TokenKey != printOf("new") {
				t.Errorf("asked with key %q", rec.reconciled[0].TokenKey)
			}
			if !tc.acts {
				time.Sleep(20 * time.Millisecond)
				if len(killed) != 0 || len(launched) != 0 || len(rec.settled) != 0 {
					t.Errorf("killed %v, launched %d, forgot %d", killed, len(launched), len(rec.settled))
				}
				return
			}
			if !reflect.DeepEqual(killed, []uint64{2, 2}) {
				t.Errorf("killed %v, want session 2 at each report", killed)
			}
			for range 2 {
				if got := receive(t, launched); got.ID != ended.ID {
					t.Errorf("launched %s, want %s", got.ID, ended.ID)
				}
				if got := receive(t, rec.settled); got != ended.ID {
					t.Errorf("forgot %s, want %s", got, ended.ID)
				}
			}
			audited := strings.Count(logs(), `"action":"machine.terminal.stop"`)
			if want := map[bool]int{true: 1}[tc.sendErr == nil]; audited != want || strings.Count(logs(), `"cause":"secret_replaced"`) != want {
				t.Errorf("audited %d times, want %d: %s", audited, want, logs())
			}
		})
	}
}

// An agent's end starts it again when its session was signed with the former
// secret, and says so when that fails for good.
func TestAnEndedAgentOfTheFormerSecretStartsAgain(t *testing.T) {
	stale := &entity.SessionView{ID: monoflake.ID(9).String(), Kind: "claude-code"}
	frame := func(state string) wire.Frame {
		body, _ := json.Marshal(wire.SessionState{SessionID: 9, State: state})
		f, _ := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: body})
		return f
	}
	for name, tc := range map[string]struct {
		state     string
		stale     *entity.SessionView
		recErr    error
		stored    string
		launchErr error
		kept      bool
		launches  bool
		forgets   bool
	}{
		"it ended":                   {state: "killed", stale: stale, stored: "new", kept: true, launches: true, forgets: true},
		"the launch fails":           {state: "exited", stale: stale, stored: "new", launchErr: errors.New("no folder"), kept: true, launches: true, forgets: true},
		"another is starting it":     {state: "killed", stale: stale, stored: "new", launchErr: entity.ErrStartLater, kept: true, launches: true},
		"it cannot be started yet":   {state: "killed", stale: stale, stored: "new", launchErr: fmt.Errorf("%w: %w", entity.ErrStartLater, errors.New("no database")), kept: true, launches: true},
		"it runs":                    {state: "running", stale: stale, stored: "new"},
		"its secret is the same":     {state: "killed", stored: "new"},
		"this server has the former": {state: "killed", stale: stale, stored: "newer"},
	} {
		t.Run(name, func(t *testing.T) {
			again, launched := againOn(storedSecret{secret: tc.stored}, tc.launchErr)
			events := make(chan map[string]any, 4)
			rec := &recordedState{stale: tc.stale, err: tc.recErr, settled: make(chan string, 4)}
			handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec,
				func(_ string, e eventbus.Event) { events <- e.Payload.(map[string]any) }, again)
			if err := handle(t.Context(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 5}}, frame(tc.state)); err != nil {
				t.Fatal(err)
			}
			receive(t, events) // its own state
			if rec.reqs[0].Again != tc.kept {
				t.Errorf("its row is kept: %v", rec.reqs[0].Again)
			}
			if tc.state != "running" && rec.staleAsked[0].UserID != 5 {
				t.Errorf("asked for account %d", rec.staleAsked[0].UserID)
			}
			if tc.launches {
				if got := receive(t, launched); got.ID != stale.ID {
					t.Errorf("launched %+v", got)
				}
			}
			if tc.forgets {
				if tc.launchErr != nil {
					if e := receive(t, events); e["status"] != machine.SessionFailed || e["error"] != "the agent could not be started again: no folder" {
						t.Errorf("announced %v", e)
					}
				}
				if got := receive(t, rec.settled); got != stale.ID {
					t.Errorf("forgot %s", got)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
			if len(launched) != 0 || len(rec.settled) != 0 || len(events) != 0 {
				t.Errorf("launched %d, forgot %d, announced %d", len(launched), len(rec.settled), len(events))
			}
		})
	}
}

// Recording the end deletes the row: when it cannot be read whether the agent
// starts again, that is left to the next heartbeat.
func TestAnEndIsNotRecordedWhileItIsUnknownWhetherTheAgentStartsAgain(t *testing.T) {
	body, _ := json.Marshal(wire.SessionState{SessionID: 9, State: "killed"})
	f, _ := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: body})
	noDatabase := errors.New("no database")
	for name, tc := range map[string]struct {
		stored storedSecret
		rec    recordedState
	}{
		"the sessions cannot be read": {stored: storedSecret{secret: "new"}, rec: recordedState{err: noDatabase}},
		"the secret cannot be read": {stored: storedSecret{err: noDatabase},
			rec: recordedState{stale: &entity.SessionView{ID: monoflake.ID(9).String()}}},
	} {
		t.Run(name, func(t *testing.T) {
			again, launched := againOn(tc.stored, nil)
			events := make(chan map[string]any, 4)
			handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &tc.rec,
				func(_ string, e eventbus.Event) { events <- e.Payload.(map[string]any) }, again)
			if err := handle(t.Context(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 5}}, f); err != nil {
				t.Fatal(err)
			}
			if len(tc.rec.reqs) != 0 || len(launched) != 0 || len(events) != 1 {
				t.Errorf("recorded %d, launched %d, announced %d", len(tc.rec.reqs), len(launched), len(events))
			}
		})
	}
}

// A kept session that was started again, and cannot be forgotten, is only said.
func TestAForgetThatFailsIsLogged(t *testing.T) {
	lines := make(logLines, 8)
	old := zlog.Logger
	zlog.Logger = zerolog.New(lines)
	t.Cleanup(func() { zlog.Logger = old })
	again, _ := againOn(storedSecret{secret: "new"}, nil)
	rec := &recordedState{settled: make(chan string, 1), err: errors.New("no database")}
	again.start(rec, machine.Identity{MachineID: 11, UserID: 5}, entity.SessionView{ID: monoflake.ID(3).String()}, nil)
	for deadline := time.After(5 * time.Second); ; {
		select {
		case line := <-lines:
			if strings.Contains(line, "could not forget a session") {
				return
			}
		case <-deadline:
			t.Fatal("not said")
		}
	}
}

// logLines hands each log line to a test that reads while another goroutine
// still writes.
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

// The sessions from before get the stored secret's key, and none when that
// cannot be read. A server without a stored config starts nothing again.
func TestTokenKeysAreKeptBeforeTheSecretIsReplaced(t *testing.T) {
	var filled filledKeys
	if err := keepTokenKeys(t.Context(), storedSecret{secret: "former"}, security.Keys{Current: "row-key"}, &filled); err != nil || !reflect.DeepEqual(filled, filledKeys{printOf("former"), ""}) {
		t.Errorf("filled %v, %v", filled, err)
	}
	filled = nil
	if err := keepTokenKeys(t.Context(), storedSecret{secret: "former"}, security.Keys{Current: "next-key", Other: "row-key"}, &filled); err != nil || !reflect.DeepEqual(filled, filledKeys{security.SecretFingerprint("next-key", "former"), printOf("former")}) {
		t.Errorf("filled with both keys %v, %v", filled, err)
	}
	if err := keepTokenKeys(t.Context(), storedSecret{err: errors.New("no database")}, security.Keys{Current: "row-key"}, &filled); err == nil || len(filled) != 2 {
		t.Errorf("filled %v, %v", filled, err)
	}
	none := newStartAgain(Config{}, nil)
	ended, err := none.ended(t.Context(), nil, machine.Identity{}, 1)
	if none != nil || none.tokenKey() != "" || ended != nil || err != nil {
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

type aStored struct{ config.Service }

func (a aStored) Stored(context.Context) (config.Service, error) { return a.Service, nil }
