// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A person writes while the agent works, and the agent, which has not seen it,
// sets its task completed. Its turn still runs as its server is replaced.
func TestAMessageBehindACompletedTasksTurnOutlivesItsServer(t *testing.T) {
	const (
		noTurn  = `{"agentrqBridge":"turn"}`
		written = "one more thing"
	)
	move := func(t *testing.T, meanwhile func(*stopRig), offered bool) (r *stopRig, work bridgePrompt) {
		cfg := testConfig(t, keepingAccounts(t), signingIn(t))
		serve := func() *App {
			a, err := New(cfg)
			if err != nil {
				t.Fatalf("New failed: %v", err)
			}
			return a
		}
		stop := func(a *App) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Shutdown(ctx); err != nil {
				t.Errorf("Shutdown returned %v", err)
			}
		}
		r, work = workingRigOn(t, serve(), func(t *testing.T, a *App) *bridgeAgent { return connectMovingAgent(t, a, noTurn) })
		meanwhile(r)
		stop(r.app)

		r.app = serve()
		t.Cleanup(func() { stop(r.app) })
		offer := noTurn
		if offered {
			offer = fmt.Sprintf(`{"agentrqBridge":"turn","connectionId":"gone","taskId":%q,"sessionId":%q,"turn":%q}`, path.Base(r.path), work.session, work.turn)
		}
		r.agent = connectMovingAgent(t, r.app, offer)
		return r, work
	}
	completes := func(r *stopRig) { r.agentSets("completed") }
	writes := func(r *stopRig) { r.say(written); completes(r) }

	t.Run("its turn goes on, and it has the message next", func(t *testing.T) {
		onBothDatabases(t, func(t *testing.T) {
			r, work := move(t, writes, true)
			if !<-r.agent.taken {
				t.Fatal("the running turn was refused")
			}
			r.agent.write(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + work.session + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"All done."}}}}`)
			r.agent.write(`{"jsonrpc":"2.0","method":"agentrq/caughtUp"}`)
			r.agent.answer([]byte("0"), `{"stopReason":"end_turn"}`)
			r.agent.end(r.agent.prompted(written), "end_turn")
			r.message("All done.")
			r.waits(written, false, false)
			r.agent.notPrompted() // once, and no question of the server's
		})
	})
	t.Run("its turn is gone, and it has the message all the same", func(t *testing.T) {
		onBothDatabases(t, func(t *testing.T) {
			r, _ := move(t, writes, false)
			r.agent.end(r.agent.prompted(written), "end_turn")
			r.waits(written, false, false)
			r.agent.notPrompted()
		})
	})
	t.Run("with no message, the task stays as the agent left it", func(t *testing.T) {
		r, _ := move(t, completes, true)
		if !<-r.agent.taken {
			t.Fatal("the running turn was refused")
		}
		r.agent.write(`{"jsonrpc":"2.0","method":"agentrq/caughtUp"}`)
		r.agent.answer([]byte("0"), `{"stopReason":"end_turn"}`)
		r.agent.notPrompted()
		if s := r.status(); s != "completed" {
			t.Errorf("the task is %s", s)
		}
	})
	for name, closes := range map[string]func(*stopRig){
		"rejected":      func(r *stopRig) { r.personSets("rejected") },
		"stopped":       func(r *stopRig) { r.call(http.MethodPost, r.path+"/stop", nil, http.StatusOK, nil) },
		"then rejected": func(r *stopRig) { completes(r); r.personSets("rejected") },
		"rejected on v0.34": func(r *stopRig) { // whose close left what waited waiting
			r.personSets("rejected")
			if err := r.app.db.Conn(r.t.Context()).Exec("UPDATE messages SET waits_for_agent = ?, not_delivered = ? WHERE text = ?", true, false, written).Error; err != nil {
				r.t.Fatal(err)
			}
		},
	} {
		t.Run("a turn the person has "+name+" does not come back", func(t *testing.T) {
			onBothDatabases(t, func(t *testing.T) {
				r, _ := move(t, func(r *stopRig) { r.say(written); closes(r) }, true)
				if <-r.agent.taken {
					t.Fatal("the turn was taken over")
				}
				r.agent.notPrompted()
				r.waits(written, false, true)
			})
		})
	}
}

// agentSets sets the task's status as its own agent does.
func (r *stopRig) agentSets(status string) {
	r.t.Helper()
	ctx := entity.WithAgentWorkspace(r.t.Context(), stopWorkspace)
	id := monoflake.IDFromBase62(path.Base(r.path)).Int64()
	if _, err := testRepo(r.app).UpdateTaskByAgent(ctx, model.Task{ID: id, WorkspaceID: stopWorkspace, UserID: stopUser, Status: status, UpdatedAt: time.Now()}, "Status"); err != nil {
		r.t.Fatal(err)
	}
}

func (r *stopRig) personSets(status string) {
	r.t.Helper()
	r.call(http.MethodPatch, r.path+"/status", map[string]any{"status": map[string]any{"value": status}}, http.StatusOK, nil)
}

func (r *stopRig) status() string {
	r.t.Helper()
	var got struct {
		Task struct {
			Status string `json:"status"`
		} `json:"task"`
	}
	r.call(http.MethodGet, r.path, nil, http.StatusOK, &got)
	return got.Task.Status
}

// A turn that nobody takes over in a task its agent completed is told of once,
// and for what it was: the agent's own server may be there still.
func TestATaskIsToldOnceWhyItsTurnStopped(t *testing.T) {
	const (
		stopped   = "⚠️ The agent stopped: its gateway was shut down."
		moved     = "⚠️ The agent stopped: AgentRQ moved to another server, and this turn was cut off. Reply to have it go on."
		restarted = "⚠️ The agent stopped: AgentRQ restarted, and this turn was cut off. Reply to have it go on."
	)
	for name, c := range map[string]struct {
		routed bool
		cut    func(r *stopRig, stop func())
		want   string
	}{
		"its gateway was stopped": {cut: func(r *stopRig, _ func()) {
			r.agent.write(`{"agentrqBridge":"bye"}`)
			r.eventuallyTold(stopped)
		}, want: stopped},
		"its account moved": {routed: true, cut: func(r *stopRig, _ func()) {
			r.app.acpV1Hub.CloseAccount(monoflake.ID(stopUser).String(), "the account moved")
		}, want: moved},
		"its server restarted": {cut: func(_ *stopRig, stop func()) { stop() }, want: restarted},
	} {
		t.Run(name, func(t *testing.T) {
			onBothDatabases(t, func(t *testing.T) {
				cfg := testConfig(t, keepingAccounts(t), signingIn(t))
				serve := func() (*App, func()) {
					a, err := New(cfg)
					if err != nil {
						t.Fatalf("New failed: %v", err)
					}
					if c.routed {
						a.questions.(*mcp.Manager).SetRouted()
					}
					stop := sync.OnceFunc(func() {
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						if err := a.Shutdown(ctx); err != nil {
							t.Errorf("Shutdown returned %v", err)
						}
					})
					t.Cleanup(stop)
					return a, stop
				}
				first, stop := serve()
				r, _ := workingRigOn(t, first, func(t *testing.T, a *App) *bridgeAgent { return connectMovingAgent(t, a, `{"agentrqBridge":"turn"}`) })
				r.agentSets("completed")
				c.cut(r, stop)

				r.app, _ = serve()
				here := r.app.questions.(*mcp.Manager).Get(stopWorkspace, monoflake.ID(stopUser).String())
				here.CloseLeftTurns(t.Context())
				here.CloseLeftTurns(t.Context())
				if got := r.notes(); !slices.Equal(got, []string{c.want}) {
					t.Errorf("the task says %q, want %q", got, c.want)
				}
			})
		})
	}
}

// notes are the notes the task has on why its agent stopped.
func (r *stopRig) notes() (notes []string) {
	r.t.Helper()
	var got struct {
		Task struct {
			Messages []stopMessage `json:"messages"`
		} `json:"task"`
	}
	r.call(http.MethodGet, r.path, nil, http.StatusOK, &got)
	for _, m := range got.Task.Messages {
		if strings.HasPrefix(m.Text, agentlink.NotePrefix) {
			notes = append(notes, m.Text)
		}
	}
	return notes
}

func (r *stopRig) eventuallyTold(note string) {
	r.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !slices.Contains(r.notes(), note); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("the task says %q, want %q", r.notes(), note)
		}
	}
}
