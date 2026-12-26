// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/daemon/wire"
)

type storedSecret struct {
	secret string
	err    error
}

func (s storedSecret) Secret(_ context.Context, block, field string) (string, error) {
	if block != "auth" || field != "mcpJwtSecret" {
		return "", errors.New("asked for " + block + "." + field)
	}
	return s.secret, s.err
}

type filledKeys []string

func (f *filledKeys) FillSessionTokenKeys(_ context.Context, key string) error {
	*f = append(*f, key)
	return nil
}

// againOn is a server signing with "new" while stored is what is stored, and
// the launches it makes.
func againOn(stored storedSecret, launchErr error) (*startAgain, chan entity.SessionView) {
	launched := make(chan entity.SessionView, 4)
	return &startAgain{
		key:    security.SecretFingerprint("new"),
		secret: func(ctx context.Context) (string, error) { return agentSecret(ctx, stored) },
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
	runs, ended := entity.SessionView{ID: monoflake.ID(2).String()}, entity.SessionView{ID: monoflake.ID(3).String()}
	for name, tc := range map[string]struct {
		stored storedSecret
		acts   bool
	}{
		"on the stored secret":       {storedSecret{secret: "new"}, true},
		"not restarted since a save": {storedSecret{secret: "newer"}, false},
		"the secret cannot be read":  {storedSecret{secret: "new", err: errors.New("no database")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			again, launched := againOn(tc.stored, nil)
			rec := &recordedState{settled: make(chan string, 4), decided: entity.ReconcileSessionsResponse{Stale: []entity.SessionView{runs}, Ended: []entity.SessionView{ended}}}
			var killed []uint64
			reconcile(t.Context(), rec, machine.Identity{MachineID: 11, UserID: 5}, true, func(f wire.Frame) error {
				c, _ := wire.ParseControl(f)
				var k wire.KillSession
				_ = json.Unmarshal(c.Body, &k)
				killed = append(killed, k.SessionID)
				return nil
			}, nil, again, []uint64{2})
			if rec.reconciled[0].TokenKey != security.SecretFingerprint("new") {
				t.Errorf("asked with key %q", rec.reconciled[0].TokenKey)
			}
			if !tc.acts {
				time.Sleep(20 * time.Millisecond)
				if got := <-rec.settled; got != ended.ID {
					t.Errorf("forgot %s, want %s", got, ended.ID)
				}
				if len(killed) != 0 || len(launched) != 0 {
					t.Errorf("killed %v, launched %d", killed, len(launched))
				}
				return
			}
			if !reflect.DeepEqual(killed, []uint64{2}) {
				t.Errorf("killed %v, want session 2", killed)
			}
			if got := <-launched; got.ID != ended.ID {
				t.Errorf("launched %s, want %s", got.ID, ended.ID)
			}
			if got := <-rec.settled; got != ended.ID {
				t.Errorf("forgot %s, want %s", got, ended.ID)
			}
		})
	}
}

// An agent's end starts it again when its session was signed with the former
// secret, and says so when that fails.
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
		launches  bool
	}{
		"it ended":                   {state: "killed", stale: stale, stored: "new", launches: true},
		"the launch fails":           {state: "exited", stale: stale, stored: "new", launchErr: errors.New("no folder"), launches: true},
		"it runs":                    {state: "running", stale: stale, stored: "new"},
		"its secret is the same":     {state: "killed", stored: "new"},
		"this server has the former": {state: "killed", stale: stale, stored: "newer"},
		"its row cannot be read":     {state: "killed", stale: stale, recErr: errors.New("no database"), stored: "new"},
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
			<-events // its own state
			if rec.reqs[0].Again != tc.launches {
				t.Errorf("its row is kept: %v", rec.reqs[0].Again)
			}
			if !tc.launches {
				time.Sleep(20 * time.Millisecond)
				if len(launched) != 0 {
					t.Error("it was started again")
				}
				return
			}
			if got := <-launched; got.ID != stale.ID {
				t.Errorf("launched %+v", got)
			}
			if got := <-rec.settled; got != stale.ID {
				t.Errorf("forgot %s", got)
			}
			if tc.launchErr != nil {
				if e := <-events; e["status"] != machine.SessionFailed || e["error"] != "the agent could not be started again: no folder" {
					t.Errorf("announced %v", e)
				}
			}
		})
	}
}

// The sessions from before get the stored secret's key, and none when that
// cannot be read. A server without a stored config starts nothing again.
func TestTokenKeysAreKeptBeforeTheSecretIsReplaced(t *testing.T) {
	var filled filledKeys
	if err := keepTokenKeys(t.Context(), storedSecret{secret: "former"}, &filled); err != nil || !reflect.DeepEqual(filled, filledKeys{security.SecretFingerprint("former")}) {
		t.Errorf("filled %v, %v", filled, err)
	}
	if err := keepTokenKeys(t.Context(), storedSecret{err: errors.New("no database")}, &filled); err == nil || len(filled) != 1 {
		t.Errorf("filled %v, %v", filled, err)
	}
	none := newStartAgain(Config{}, nil)
	if none != nil || none.tokenKey() != "" || none.ended(t.Context(), nil, machine.Identity{}, 1) != nil {
		t.Error("a server without a stored config starts agents again")
	}
}

// Every heartbeat names a session until its launch is settled: it is launched
// once.
func TestAnAgentIsStartedAgainOnce(t *testing.T) {
	again, launched := againOn(storedSecret{secret: "new"}, nil)
	launch, held := again.launch, make(chan struct{})
	again.launch = func(ctx context.Context, userID string, s entity.SessionView) error {
		<-held
		return launch(ctx, userID, s)
	}
	rec := &recordedState{settled: make(chan string, 4), err: errors.New("no database")}
	s := entity.SessionView{ID: monoflake.ID(3).String()}
	for range 3 {
		again.start(rec, machine.Identity{MachineID: 11, UserID: 5}, s, nil)
	}
	close(held)
	<-rec.settled
	time.Sleep(20 * time.Millisecond)
	if len(launched) != 1 || len(rec.settled) != 0 {
		t.Errorf("launched %d times, settled %d more", len(launched), len(rec.settled))
	}
}
