// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

// movedMachine is an agentrqd that still names the account it was enrolled with.
type movedMachine struct {
	t    *testing.T
	ws   *websocket.Conn
	told chan wire.Control
	gone chan struct{}
}

// connectMachine connects it, and answers nil where the server refuses it.
func connectMachine(t *testing.T, url string, capabilities ...string) *movedMachine {
	t.Helper()
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/api/v1/daemon/connect", http.Header{
		"Authorization": {"Bearer token"}, "X-Agentrq-Machine-Id": {b62(machineID)}, "X-Agentrq-User-Id": {b62(alice)}})
	if err != nil {
		t.Fatalf("the machine is refused: %v %+v", err, res)
	}
	t.Cleanup(func() { _ = ws.Close() })
	m := &movedMachine{t: t, ws: ws, told: make(chan wire.Control, 64), gone: make(chan struct{})}
	go func() {
		defer close(m.gone)
		defer close(m.told)
		for {
			_, b, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if f, err := wire.Decode(b); err == nil && f.Type == wire.TypeControl {
				if c, err := wire.ParseControl(f); err == nil {
					m.told <- c
				}
			}
		}
	}()
	m.say(wire.OpHello, wire.Hello{Version: "9.9.9", Capabilities: capabilities, Sessions: []uint64{uint64(sessionID)}})
	return m
}

func (m *movedMachine) say(op wire.Op, body any) {
	m.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		m.t.Fatal(err)
	}
	f, err := wire.ControlFrame(wire.Control{Op: op, Body: raw})
	if err != nil {
		m.t.Fatal(err)
	}
	b, err := f.Encode()
	if err != nil {
		m.t.Fatal(err)
	}
	_ = m.ws.WriteMessage(websocket.BinaryMessage, b)
}

// hears waits for op, and answers what came with it, also when the connection
// was closed right after.
func (m *movedMachine) hears(op wire.Op) string {
	m.t.Helper()
	for timeout := time.After(10 * time.Second); ; {
		select {
		case c, open := <-m.told:
			if !open {
				m.t.Fatalf("it closed before %q came", op)
			}
			if c.Op == op {
				return string(c.Body)
			}
		case <-timeout:
			m.t.Fatalf("%q never came", op)
		}
	}
}

func (m *movedMachine) closes() {
	m.t.Helper()
	select {
	case <-m.gone:
	case <-time.After(10 * time.Second):
		m.t.Fatal("its connection was never closed")
	}
}

// A machine keeps its token and is the other account's. One that was there
// stops its agent and is cut off; one that was away does not hold up the move,
// and is told to stop what it still runs as soon as it is back. Neither is
// asked to start anything.
func TestAMachineGoesWithItsAccount(t *testing.T) {
	for _, away := range []bool{false, true} {
		for _, onPostgres := range []bool{false, true} {
			t.Run(fmt.Sprintf("away=%v/postgres=%v", away, onPostgres), func(t *testing.T) {
				mover := addon.AddOn{Name: "mover", Block: "mover", Defaults: []byte("enabled: false\n"),
					Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }}
				s := start(t, Options{AddOns: []addon.AddOn{mover}, Postgres: onPostgres})
				srv := httptest.NewServer(s)
				t.Cleanup(srv.Close)
				long := time.Now().Add(-time.Hour)
				s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("token"), Enabled: true, LastSeenAt: &long}).Error)
				s.must(s.db.Create(&model.Session{ID: sessionID, UserID: alice, WorkspaceID: api, MachineID: machineID, Kind: "claude-code", Status: "running"}).Error)

				var before *movedMachine
				if !away {
					before = connectMachine(t, srv.URL)
					waitFor(t, "the machine is never there", func() bool {
						_, page := s.Call(alice, "GET", "/machines/"+b62(machineID), "")
						return strings.Contains(page, `"online":true`)
					})
				}
				host, ctx := s.Host("mover"), context.Background()
				s.must(host.MoveAccount(ctx, addon.AccountMove{FromUserID: alice, ToUserID: bob, SupervisorName: "old"}, func(*gorm.DB) error { return nil }))
				if !away {
					before.hears(wire.OpKillSession)
					if got, err := host.AccountMove(ctx, alice); err != nil || got.State != addon.AccountMoveStopping {
						t.Errorf("while its agent stops the move is %+v: %v", got, err)
					}
					before.say(wire.OpSessionState, wire.SessionState{SessionID: uint64(sessionID), State: "exited"})
					before.closes()
				}
				waitFor(t, "the move never ended", func() bool {
					got, err := host.AccountMove(ctx, alice)
					return err == nil && got.State == addon.AccountMoveNone
				})

				// Heard once it is registered: the page says online before that,
				// and it would replace the one that connects last.
				back := connectMachine(t, srv.URL)
				back.hears(wire.OpSessionLimit)
				if away {
					back.hears(wire.OpKillSession)
					back.say(wire.OpSessionState, wire.SessionState{SessionID: uint64(sessionID), State: "exited"})
				}
				waitFor(t, "Bob never has the machine with no agent on it", func() bool {
					_, page := s.Call(bob, "GET", "/machines/"+b62(machineID), "")
					var left int64
					s.must(s.db.Model(&model.Session{}).Where("id = ? AND ended_at IS NULL AND status = 'running'", sessionID).Count(&left).Error)
					return strings.Contains(page, `"online":true`) && left == 0
				})
				if status, page := s.Call(alice, "GET", "/machines/"+b62(machineID), ""); status != http.StatusNotFound {
					t.Errorf("Alice still has the machine: %d %s", status, page)
				}
				for len(back.told) > 0 {
					if c := <-back.told; c.Op == wire.OpStartSession || c.Op == wire.OpAccountMoved {
						t.Errorf("it is sent %q, which nobody asked for or it does not know", c.Op)
					}
				}
				// One that knows of a move is told the account it is in now.
				if body := connectMachine(t, srv.URL, wire.CapabilityAccountMoved).hears(wire.OpAccountMoved); !strings.Contains(body, b62(bob)) {
					t.Errorf("it is told %s", body)
				}
			})
		}
	}
}

// The machine and an agent are connected to the other of two servers: the move
// waits for what runs there, and that server lets go of the old account by
// itself, the machine at its next heartbeat and the agent at its next request.
func TestAnAccountMovesWithItsMachineOnAnotherServer(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			mover := addon.AddOn{Name: "mover", Block: "mover", Defaults: []byte("enabled: false\n"),
				Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }}
			o := Options{AddOns: []addon.AddOn{mover}, Config: sharedDatabase(t, onPostgres)}
			s := start(t, o)
			long := time.Now().Add(-time.Hour)
			s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("token"), Enabled: true, LastSeenAt: &long}).Error)
			s.must(s.db.Create(&model.Session{ID: sessionID, UserID: alice, WorkspaceID: api, MachineID: machineID, Kind: "claude-code", Status: "running"}).Error)
			o.AddOns = keeping(mover, addontest.SignInAddOn(), probe())
			other := Start(t, o)
			srv := httptest.NewServer(other)
			t.Cleanup(srv.Close)
			there := connectMachine(t, srv.URL)
			waitFor(t, "the machine is never there", func() bool {
				_, page := s.Call(alice, "GET", "/machines/"+b62(machineID), "")
				return strings.Contains(page, `"online":true`)
			})
			agent := other.Agent(alice, api)
			if status := stillAnswered(other, agent); status != http.StatusOK {
				t.Fatalf("its agent is answered %d there before the move", status)
			}

			host, ctx := s.Host("mover"), context.Background()
			s.must(host.MoveAccount(ctx, addon.AccountMove{FromUserID: alice, ToUserID: bob, SupervisorName: "old"}, func(*gorm.DB) error { return nil }))
			waitFor(t, "its agent is never marked to stop", func() bool {
				var n int64
				s.must(s.db.Model(&model.Session{}).Where("id = ? AND stop_asked = ?", sessionID, true).Count(&n).Error)
				return n == 1
			})
			beat := wire.Heartbeat{Sessions: []uint64{uint64(sessionID)}}
			there.say(wire.OpHeartbeat, beat)
			there.hears(wire.OpKillSession)
			if got, err := host.AccountMove(ctx, alice); err != nil || got.State != addon.AccountMoveStopping {
				t.Errorf("while its agent stops the move is %+v: %v", got, err)
			}
			there.say(wire.OpSessionState, wire.SessionState{SessionID: uint64(sessionID), State: "exited"})
			waitFor(t, "the move never ended", func() bool {
				got, err := host.AccountMove(ctx, alice)
				return err == nil && got.State == addon.AccountMoveNone
			})
			there.say(wire.OpHeartbeat, wire.Heartbeat{})
			there.closes()
			if status := stillAnswered(other, agent); status != http.StatusUnauthorized {
				t.Errorf("the agent of the old account is answered %d there", status)
			}
			connectMachine(t, srv.URL).hears(wire.OpSessionLimit)
			if status, page := other.Call(bob, "GET", "/machines/"+b62(machineID), ""); status != http.StatusOK || !strings.Contains(page, `"online":true`) {
				t.Errorf("Bob has the machine there as %d %s", status, page)
			}
		})
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}
