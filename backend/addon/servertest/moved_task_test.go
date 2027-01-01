// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A task moved while its agent runs a command ends that turn: what the agent
// asks afterwards is refused with no card, and it is free for its next task.
// The other workspace's agent is handed the task by itself.
func TestATaskMovedFromItsAgentEndsItsTurn(t *testing.T) {
	for _, servers := range []int{1, 2} {
		for _, onPostgres := range []bool{false, true} {
			t.Run(fmt.Sprintf("servers=%d/postgres=%v", servers, onPostgres), func(t *testing.T) {
				a := newAsking(t, 1, onPostgres, servers, askToRun)
				a.says("/permission", "behavior", "allow")
				if heard := a.n.hears(); heard[len(heard)-1] != allowed {
					t.Fatalf("the agent heard %v", heard)
				}
				sent := a.n.frames()
				on := a.s
				if a.other != nil {
					on = a.other
				}
				// The other workspace's agent, on the server that does the move.
				offered := on.native(a.owner, elsewhere).frames()
				path := a.path + "/workspace"
				if code, answer := on.Call(a.owner, http.MethodPatch, path, `{"workspace":{"value":"`+b62(elsewhere)+`"}}`); code >= 300 {
					t.Fatalf("answered %d %s", code, answer)
				}
				var methods []string
				if a.other == nil {
					methods = append(methods, awaitMethod(t, sent, "session/cancel"))
				}
				a.n.write(askAgain)
				answer := ""
				for end := time.After(10 * time.Second); answer == ""; {
					select {
					case f := <-sent:
						switch {
						case f.Method != "":
							methods = append(methods, f.Method)
						case string(f.ID) == "8":
							answer = string(f.Result)
						}
					case <-time.After(20 * time.Millisecond):
						if a.cards() > 1 {
							answer = "a card"
						}
					case <-end:
						t.Fatalf("neither an answer nor a card; the agent heard %v", methods)
					}
				}
				if answer != refused && answer != noTask {
					t.Fatalf("the next command got %s after %v, want a no", answer, methods)
				}
				if !slices.Contains(methods, "session/cancel") {
					methods = append(methods, awaitMethod(t, sent, "session/cancel"))
				}
				if n := a.cards(); n != 1 {
					t.Fatalf("the task has %d cards, want the first alone", n)
				}
				a.n.write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"cancelled"}}`, a.turn.ID))

				// The next task of the old agent.
				if code, answer := a.s.Call(a.owner, http.MethodPost, "/workspaces/"+b62(awayWorkspace)+"/tasks",
					`{"task":{"title":"next","body":"next","assignee":"agent","createdBy":"human"}}`); code >= 300 {
					t.Fatalf("answered %d %s", code, answer)
				}
				next(t, sent, "a session for the next task", isCall("session/new"))
				// The moved one, to the new agent.
				next(t, offered, "a turn on the moved task", isCall("session/prompt"))
				a.until("the moved task is its new agent's", func() bool {
					var moved model.Task
					a.s.must(a.s.DB().Take(&moved, a.task.ID).Error)
					return moved.WorkspaceID == elsewhere && moved.Status == "ongoing"
				})
			})
		}
	}
}

// A message the old agent never had goes with the task, still waiting, and the
// new agent has it as it reads the task. A task its agent completed and a person
// then moved is not one they took from the agent: it is still asked for.
func TestAMovedTaskKeepsWhatWaitsAndWhoClosedIt(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a, sent := allowedCommand(t, onPostgres)
			a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"and also this"}}`)
			move := func() {
				if code, answer := a.s.Call(a.owner, http.MethodPatch, a.path+"/workspace", `{"workspace":{"value":"`+b62(elsewhere)+`"}}`); code >= 300 {
					t.Fatalf("answered %d %s", code, answer)
				}
			}
			waiting := func() (m model.Message) {
				a.s.must(a.s.DB().Take(&m, "task_id = ? AND text = ?", a.task.ID, "and also this").Error)
				return m
			}
			if !waiting().WaitsForAgent {
				t.Fatal("the message does not wait")
			}
			move()
			next(t, sent, "session/cancel", isCall("session/cancel"))
			if m := waiting(); !m.WaitsForAgent || m.NotDelivered {
				t.Fatalf("after the move: waiting %v, not delivered %v", m.WaitsForAgent, m.NotDelivered)
			}
			text, refused := a.s.Agent(a.owner, elsewhere).Tool("task", "get", map[string]any{"taskId": b62(a.task.ID), "includeConversation": true})
			if refused || !strings.Contains(text, "and also this") {
				t.Fatalf("the new agent read %q", text)
			}
			a.until("the new agent has it", func() bool { return !waiting().WaitsForAgent })
		})
		t.Run(fmt.Sprintf("completed by its agent/postgres=%v", onPostgres), func(t *testing.T) {
			a, _ := allowedCommand(t, onPostgres)
			if text, refused := a.s.Agent(a.owner, awayWorkspace).Tool("task", "updateStatus", map[string]any{"taskId": b62(a.task.ID), "status": "completed"}); refused {
				t.Fatal(text)
			}
			if code, answer := a.s.Call(a.owner, http.MethodPatch, a.path+"/workspace", `{"workspace":{"value":"`+b62(elsewhere)+`"}}`); code >= 300 {
				t.Fatalf("answered %d %s", code, answer)
			}
			if text, refused := a.s.Agent(a.owner, elsewhere).Tool("task", "updateStatus", map[string]any{"taskId": b62(a.task.ID), "status": "ongoing"}); refused {
				t.Fatalf("its new agent may not take it up again: %s", text)
			}
		})
	}
}
