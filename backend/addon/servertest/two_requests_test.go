// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	askToReadA = `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"s-1","toolCall":{"toolCallId":"c-1","title":"cat a","kind":"execute","rawInput":{"command":"cat a"}},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Reject","kind":"reject_once"}]}}`
	askToReadB = `{"jsonrpc":"2.0","id":8,"method":"session/request_permission","params":{"sessionId":"s-1","toolCall":{"toolCallId":"c-1","title":"cat b","kind":"execute","rawInput":{"command":"cat b"}},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Reject","kind":"reject_once"}]}}`
)

// openCards are the task's waiting permission cards by what they ask about.
func (a *away) openCards() map[string]model.Message {
	var ms []model.Message
	a.s.must(a.s.DB().Where("task_id = ?", a.task.ID).Find(&ms).Error)
	open := map[string]model.Message{}
	for _, m := range ms {
		var c struct{ Type, Status, Description string }
		if json.Unmarshal(m.Metadata, &c) == nil && c.Type == "permission_request" && c.Status == "pending" {
			open[c.Description] = m
		}
	}
	return open
}

// two is both requests asked at once, and their cards once n are up.
func newTwo(t *testing.T, onPostgres bool, servers, n int, rules ...string) (*away, map[string]model.Message) {
	t.Helper()
	a := newAsking(t, addon.RootAccountID, onPostgres, servers, askToReadA, rules...)
	a.n.write(askToReadB)
	a.until("the cards are up", func() bool { return len(a.openCards()) == n })
	return a, a.openCards()
}

// answers are what the agent hears for each request.
func (a *away) answers() map[string]string {
	got := map[string]string{}
	for len(got) < 2 {
		if f := a.n.read(); f.Method == "" && (string(f.ID) == "7" || string(f.ID) == "8") {
			got[map[string]string{"7": "cat a", "8": "cat b"}[string(f.ID)]] = string(f.Result)
		}
	}
	return got
}

// Two requests at once under one tool call id are two: each has a card and a
// tool call, and the answer to a card goes to its request, on the server that
// asked or on another that took the turn over.
func TestTwoRequestsOfOneToolCall(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			for _, when := range []string{"on line", "away"} {
				for _, order := range [][]string{{"cat a", "cat b"}, {"cat b", "cat a"}} {
					for _, allow := range order {
						t.Run(fmt.Sprintf("postgres=%v/servers=%d/%s/%s first/%s allowed", onPostgres, servers, when, order[0], allow), func(t *testing.T) {
							a, cards := newTwo(t, onPostgres, servers, 2)
							if when == "away" {
								a.s.must(a.n.ws.Close())
								time.Sleep(100 * time.Millisecond) // the server sees that the line is cut
							}
							for _, asks := range order {
								a.asked = cards[asks]
								a.says("/permission", "behavior", map[bool]string{true: "allow", false: "deny"}[asks == allow])
							}
							switch {
							case when == "on line":
							case servers == 1:
								a.n.back()
							default:
								a.n.goOn(a.other, a.task.ID, askToReadB, askToReadA)
							}
							for asks, result := range a.answers() {
								if want := map[bool]string{true: allowed, false: refused}[asks == allow]; result != want {
									t.Errorf("%s heard %s, want %s", asks, result, want)
								}
							}
							a.n.readOn()
							a.until("the tool calls say so", func() bool {
								var rows []model.ToolCall
								a.s.must(a.s.DB().Where("task_id = ?", a.task.ID).Find(&rows).Error)
								right := len(rows) == 2
								for _, r := range rows {
									right = right && r.Status == map[bool]string{true: "allowed", false: "denied"}[r.Description == allow]
								}
								return right
							})
						})
					}
				}
			}
		}
	}
}

// A rule allows the one it is for, and the other waits for its person.
func TestARuleForOneOfTwoRequests(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a, cards := newTwo(t, onPostgres, 1, 1, "cat a")
			a.asked = cards["cat b"]
			a.says("/permission", "behavior", "deny")
			if got := a.answers(); got["cat a"] != allowed || got["cat b"] != refused {
				t.Errorf("the agent heard %v", got)
			}
		})
	}
}
