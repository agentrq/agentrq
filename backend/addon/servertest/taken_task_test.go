// Copyright 2026 Contextual, Inc. https://agentrq.com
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

// askAgain is the next command of the turn that askToRun is of.
var askAgain = strings.NewReplacer(`"id":7`, `"id":8`, `"c-1"`, `"c-2"`, `"ls"`, `"rm"`).Replace(askToRun)

// frames reads what the agent is sent from now on.
func (n *native) frames() <-chan acpFrame {
	out := make(chan acpFrame, 100)
	_ = n.ws.SetReadDeadline(time.Time{})
	go func() {
		defer close(out)
		for {
			var f acpFrame
			if n.ws.ReadJSON(&f) != nil {
				return
			}
			out <- f
		}
	}()
	return out
}

func (a *away) cards() (n int64) {
	a.s.must(a.s.DB().Model(&model.Message{}).Where("task_id = ? AND CAST(metadata AS TEXT) LIKE ?", a.task.ID, "%_request%").Count(&n).Error)
	return n
}

// A person who rejects or completes a task, or archives its workspace, while its
// agent runs a command stops that turn, and nothing it asks afterwards is put
// to anybody. The same on a second server of the database, where the turn ends
// at its next request. An agent that completed its own task is still asked for.
func TestATaskTakenFromItsAgentEndsItsTurn(t *testing.T) {
	post := func(path, body string) func(*away, *Server) {
		return func(a *away, on *Server) {
			if code, answer := on.Call(a.owner, http.MethodPost, path, body); code >= 300 {
				a.t.Fatalf("%s answered %d %s", path, code, answer)
			}
		}
	}
	for name, c := range map[string]struct {
		do    func(*away, *Server)
		stops bool
	}{
		"rejected": {func(a *away, on *Server) { post(a.path+"/respond", `{"response":{"action":"reject"}}`)(a, on) }, true},
		"set to rejected": {func(a *away, on *Server) {
			if code, answer := on.Call(a.owner, http.MethodPatch, a.path+"/status", `{"status":{"value":"rejected"}}`); code >= 300 {
				a.t.Fatalf("answered %d %s", code, answer)
			}
		}, true},
		"completed": {func(a *away, on *Server) {
			if code, answer := on.Call(a.owner, http.MethodPatch, a.path+"/status", `{"status":{"value":"completed"}}`); code >= 300 {
				a.t.Fatalf("answered %d %s", code, answer)
			}
		}, true},
		"archived": {post("/workspaces/"+b62(awayWorkspace)+"/archive", ""), true},
		"completed by its agent": {func(a *away, on *Server) {
			if text, refused := on.Agent(a.owner, awayWorkspace).Tool("task", "updateStatus", map[string]any{"taskId": b62(a.task.ID), "status": "completed"}); refused {
				a.t.Fatal(text)
			}
		}, false},
	} {
		for _, servers := range []int{1, 2} {
			for _, onPostgres := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/servers=%d/postgres=%v", name, servers, onPostgres), func(t *testing.T) {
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
					c.do(a, on)
					var methods []string
					// With one server the turn ends before the agent asks anything.
					if c.stops && a.other == nil {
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
					if !c.stops {
						if answer != "a card" || slices.Contains(methods, "session/cancel") {
							t.Fatalf("got %s after %v, want a card", answer, methods)
						}
						return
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
				})
			}
		}
	}
}

func awaitMethod(t *testing.T, sent <-chan acpFrame, method string) string {
	t.Helper()
	for end := time.After(10 * time.Second); ; {
		select {
		case f, open := <-sent:
			if !open {
				t.Fatalf("the line closed before %s", method)
			}
			if f.Method == method {
				return method
			}
		case <-end:
			t.Fatalf("the agent was not sent %s", method)
		}
	}
}

// allowedCommand is a task whose native agent was allowed a command, and what the
// agent is sent from then on.
func allowedCommand(t *testing.T, onPostgres bool) (*away, <-chan acpFrame) {
	t.Helper()
	a := newAsking(t, 1, onPostgres, 1, askToRun)
	a.says("/permission", "behavior", "allow")
	if heard := a.n.hears(); heard[len(heard)-1] != allowed {
		t.Fatalf("the agent heard %v", heard)
	}
	return a, a.n.frames()
}

// next is what the agent is sent up to a frame that is, and that one.
func next(t *testing.T, sent <-chan acpFrame, what string, is func(acpFrame) bool) (methods []string, found acpFrame) {
	t.Helper()
	for end := time.After(10 * time.Second); ; {
		select {
		case f, open := <-sent:
			if !open {
				t.Fatalf("the line closed before %s", what)
			}
			if f.Method != "" {
				methods = append(methods, f.Method)
			}
			if is(f) {
				return methods, f
			}
		case <-end:
			t.Fatalf("no %s; the agent was sent %v", what, methods)
		}
	}
}

func isCall(method string) func(acpFrame) bool {
	return func(f acpFrame) bool { return f.Method == method }
}

func answers(id string) func(acpFrame) bool {
	return func(f acpFrame) bool { return f.Method == "" && string(f.ID) == id }
}

// Rejecting or completing another task leaves the agent's turn alone.
func TestAnotherTasksTurnIsNotTouched(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a, sent := allowedCommand(t, onPostgres)
			for i, status := range []string{"rejected", "completed"} {
				other := model.Task{ID: int64(90 + i), WorkspaceID: awayWorkspace, UserID: a.owner, Title: "o", Status: "blocked", Assignee: "agent"}
				a.s.must(a.s.DB().Create(&other).Error)
				path := "/workspaces/" + b62(awayWorkspace) + "/tasks/" + b62(other.ID) + "/status"
				if code, answer := a.s.Call(a.owner, http.MethodPatch, path, `{"status":{"value":"`+status+`"}}`); code >= 300 {
					t.Fatalf("answered %d %s", code, answer)
				}
			}
			a.n.write(askAgain)
			a.until("the next command has a card", func() bool { return a.cards() == 2 })
			// Only the server's receipt of the agent's own frames ("ack") may come.
			// It goes out each second, so watch longer: a fast machine meets one too.
			for end := time.After(1500 * time.Millisecond); ; {
				select {
				case f, open := <-sent:
					if !open {
						t.Fatal("the line closed")
					}
					if f.Kind != "ack" {
						t.Fatalf("the agent was sent %+v", f)
					}
				case <-end:
					return
				}
			}
		})
	}
}

// Writing in a task that was rejected or completed wakes its agent as before,
// and it is asked for again.
func TestWritingInAClosedTaskWakesItsAgent(t *testing.T) {
	for name, close := range map[string]func(*away){
		"rejected":  func(a *away) { a.do(http.MethodPost, "/respond", `{"response":{"action":"reject"}}`) },
		"completed": func(a *away) { a.status("completed") },
	} {
		for _, onPostgres := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/postgres=%v", name, onPostgres), func(t *testing.T) {
				a, sent := allowedCommand(t, onPostgres)
				close(a)
				next(t, sent, "session/cancel", isCall("session/cancel"))
				a.n.answer(a.turn, `{"stopReason":"cancelled"}`)
				a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"once more"}}`)
				next(t, sent, "session/prompt", isCall("session/prompt"))
				a.n.write(askAgain)
				a.until("the command has a card", func() bool { return a.cards() == 2 })
			})
		}
	}
}

// Words sent with a rejection still reach the agent, in a turn of their own. A
// command or a question of it is answered no, with no card, and the turn goes on.
func TestARejectionWithWordsStartsATurnThatMayNotAct(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a, sent := allowedCommand(t, onPostgres)
			a.do(http.MethodPost, "/respond", `{"response":{"action":"reject","text":"say why"}}`)
			next(t, sent, "session/cancel", isCall("session/cancel"))
			a.n.answer(a.turn, `{"stopReason":"cancelled"}`)
			next(t, sent, "session/prompt", isCall("session/prompt"))
			a.n.write(askAgain)
			_, command := next(t, sent, "an answer to the command", answers("8"))
			a.n.write(strings.Replace(askWhich, `"id":7`, `"id":9`, 1))
			methods, question := next(t, sent, "an answer to the question", answers("9"))
			if string(command.Result) != refused || string(question.Result) != taken {
				t.Errorf("answered %s and %s", command.Result, question.Result)
			}
			if slices.Contains(methods, "session/cancel") || a.cards() != 1 {
				t.Errorf("sent %v, with %d cards", methods, a.cards())
			}
		})
	}
}

// A server that has not met the agent, as after a restart, still ends the turn
// on record: left there, reopening would bring it back.
func TestAServerThatNeverMetTheAgentEndsItsTurn(t *testing.T) {
	ws := "/workspaces/" + b62(awayWorkspace)
	for name, close := range map[string]func(*away) (string, string, string){
		"rejected": func(a *away) (string, string, string) {
			return http.MethodPost, a.path + "/respond", `{"response":{"action":"reject"}}`
		},
		"completed": func(a *away) (string, string, string) {
			return http.MethodPatch, a.path + "/status", `{"status":{"value":"completed"}}`
		},
		"archived": func(*away) (string, string, string) { return http.MethodPost, ws + "/archive", "" },
	} {
		for _, onPostgres := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/postgres=%v", name, onPostgres), func(t *testing.T) {
				a := newAway(t, onPostgres, 2, askToRun)
				method, path, body := close(a)
				if code, answer := a.other.Call(a.owner, method, path, body); code >= 300 {
					t.Fatalf("answered %d %s", code, answer)
				}
				a.until("no turn is on record", func() bool {
					var n int64
					a.s.must(a.s.DB().Model(&model.TaskAgentSession{}).Where("id = ? AND turn_started_at IS NOT NULL", a.task.ID).Count(&n).Error)
					return n == 0
				})
			})
		}
	}
}
