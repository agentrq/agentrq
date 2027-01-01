// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// closedWhileAway is an agent whose answer was given while its line was cut,
// and whose account was closed after it.
func closedWhileAway(t *testing.T, onPostgres bool, servers int, asks, path, field, answer string) (*away, *closer) {
	t.Helper()
	c := &closer{}
	a := newAskingWith(t, []addon.AddOn{c.addOn()}, alice, onPostgres, servers, asks)
	a.s.must(a.n.ws.Close())
	time.Sleep(100 * time.Millisecond) // the server sees that the line is cut
	a.says(path, field, answer)
	c.close(t, alice)
	for _, s := range []*Server{a.s, a.other} {
		if s == nil {
			continue
		}
		a.until("the account is closed", func() bool { return refusedAsClosed(s.Call(alice, "GET", "/workspaces", "")) })
	}
	return a, c
}

// A native agent back on its connection while its account is closed is allowed
// nothing it was away for.
func TestANativeAgentOfAClosedAccountIsAllowedNothingKept(t *testing.T) {
	for name, k := range map[string]struct{ asks, path, field, answer, told, card, row string }{
		"allow":    {askToRun, "/permission", "behavior", "allow", refused, "deny", "denied"},
		"question": {askWhich, "/elicitation", "action", "accept", `{"action":"cancel"}`, "cancel", ""},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := closedWhileAway(t, false, 1, k.asks, k.path, k.field, k.answer)
			a.back(k.told)
			a.n.readOn()
			a.until("the card says "+k.card, func() bool { return a.cardSays(k.card) })
			if k.row != "" {
				a.until("the tool call says "+k.row, func() bool {
					var rows []model.ToolCall
					a.s.must(a.s.DB().Where("task_id = ?", a.task.ID).Find(&rows).Error)
					return len(rows) == 1 && rows[0].Status == k.row
				})
			}
		})
	}
}

// Another server that takes the turn over holds the allow until the account is
// open.
func TestAKeptAllowTakenOverWaitsForTheAccount(t *testing.T) {
	for dialect, onPostgres := range map[string]bool{"sqlite": false, "postgres": true} {
		t.Run(dialect, func(t *testing.T) {
			a, c := closedWhileAway(t, onPostgres, 2, askToRun, "/permission", "behavior", "allow")
			heard := make(chan []string, 1)
			go func() {
				a.n.goOn(a.other, a.task.ID, a.asks)
				heard <- a.n.hears()
			}()
			select {
			case got := <-heard:
				t.Fatalf("while closed the agent heard %v", got)
			case <-time.After(3 * time.Second):
			}
			c.close(t)
			select {
			case got := <-heard:
				if got[len(got)-1] != allowed {
					t.Errorf("once open the agent heard %v", got)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the agent heard nothing once the account was open")
			}
		})
	}
}
