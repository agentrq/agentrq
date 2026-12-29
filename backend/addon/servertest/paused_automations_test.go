// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// pausedWork is what GET /account/paused-work answers.
type pausedWork struct {
	Paused, AgentMade []struct {
		ID, Kind, Title, EventName, WorkflowName string
		MadeBy, ChangedBy                        struct{ Name string }
	}
}

// Bob makes a trigger and a workflow step on alice's account and changes one of
// her triggers. As he leaves all three are paused: the event makes nothing of
// them. Alice starts them again.
func TestTheTriggersAndStepsOfAMemberWhoLeaves(t *testing.T) {
	for name, postgres := range map[string]bool{"sqlite": false, "postgres": true} {
		t.Run(name, func(t *testing.T) {
			m := &team{postgres: postgres}
			s := m.start(t)
			// made sends a request, as bob or as alice, and answers the id of
			// what it made under key.
			made := func(byBob bool, method, path, body, key string) string {
				t.Helper()
				var status int
				var got string
				if byBob {
					w := as(s, method, "/api/v1"+path, "", "application/json", body)
					status, got = w.Code, w.Body.String()
				} else {
					status, got = s.Call(alice, method, path, body)
				}
				var rs map[string]struct{ ID string }
				if err := json.Unmarshal([]byte(got), &rs); status >= http.StatusMultipleChoices || err != nil || rs[key].ID == "" {
					t.Fatalf("%s %s: %d %s", method, path, status, got)
				}
				return rs[key].ID
			}
			event := made(false, http.MethodPost, "/events", `{"name":"built","payloadGuidelines":""}`, "event")
			triggers := "/events/" + event + "/triggers"
			trigger := func(title string) string {
				return `{"workspaceId":"` + b62(api) + `","title":"` + title + `","body":"b","assignee":"agent"}`
			}
			made(true, http.MethodPost, triggers, trigger("bob's trigger"), "eventTrigger")
			made(false, http.MethodPost, triggers, trigger("alice's trigger"), "eventTrigger")
			taken := made(false, http.MethodPost, triggers, trigger("to be changed"), "eventTrigger")
			made(true, http.MethodPatch, triggers+"/"+taken, `{"keepOmitted":true,"title":"changed by bob"}`, "eventTrigger")
			workflow := made(false, http.MethodPost, "/workflows", `{"name":"release","description":"","startEventId":"`+event+`"}`, "workflow")
			step := `{"eventId":"` + event + `","workspaceId":"` + b62(api) + `","title":"bob's step","body":"b","assignee":"agent"}`
			made(true, http.MethodPost, "/workflows/"+workflow+"/steps", step, "workflowStep")

			// publish fires the event as alice's agent, in a run of the
			// workflow, and answers the titles of the tasks it made.
			agent := s.Agent(alice, api)
			seen := map[int64]bool{}
			publish := func(want ...string) []model.Task {
				t.Helper()
				run := made(false, http.MethodPost, "/workspaces/"+b62(api)+"/tasks",
					`{"task":{"createdBy":"human","title":"run","assignee":"agent","workflowId":"`+workflow+`"}}`, "task")
				if text, refused := agent.Tool("workspace", "publishEvent", map[string]any{"name": "built", "payload": "done", "taskId": run}); refused {
					t.Fatal(text)
				}
				var rows, fresh []model.Task
				got := map[string]bool{}
				for end := time.Now().Add(10 * time.Second); len(fresh) < len(want) && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					s.must(s.db.Where("trigger_id <> 0").Find(&rows).Error)
					for _, row := range rows {
						if !seen[row.ID] {
							seen[row.ID], got[row.Title], fresh = true, true, append(fresh, row)
						}
					}
				}
				wanted := map[string]bool{}
				for _, w := range want {
					wanted[w] = true
				}
				if !maps.Equal(got, wanted) {
					t.Fatalf("the event made %v, want %v", got, wanted)
				}
				return fresh
			}
			publish("bob's trigger", "alice's trigger", "changed by bob", "bob's step")

			// The two triggers and the step, and the three waiting tasks they
			// made as his.
			if n, err := m.host.CountWorkToPause(t.Context(), alice, bob); n != 6 || err != nil {
				t.Errorf("%d to pause, %v, want 6", n, err)
			}
			s.must(s.db.Transaction(func(tx *gorm.DB) error {
				return m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: alice, PersonID: bob})
			}))
			if n, err := m.host.CountPausedWork(t.Context(), alice); n != 6 || err != nil {
				t.Errorf("%d paused, %v, want 6", n, err)
			}
			m.set(false, nil)
			publish("alice's trigger")

			list := func() pausedWork {
				t.Helper()
				var l pausedWork
				status, body := s.Call(alice, http.MethodGet, "/account/paused-work", "")
				if err := json.Unmarshal([]byte(body), &l); status != http.StatusOK || err != nil {
					t.Fatal(status, body)
				}
				return l
			}
			l := list()
			got := map[string]string{}
			ids := map[string]string{}
			for _, a := range l.Paused {
				got[a.Title] = a.Kind + " " + a.EventName + " " + a.WorkflowName + " " + a.MadeBy.Name + " " + a.ChangedBy.Name
				ids[a.Title] = a.ID
			}
			if want := map[string]string{
				"bob's trigger":  "trigger built  Bob Bob",
				"changed by bob": "trigger built  Alice Bob",
				"bob's step":     "step built release Bob Bob",
			}; !maps.Equal(got, want) {
				t.Errorf("alice sees %v, want %v", got, want)
			}

			// A save of the workflow as text keeps the step paused and his.
			status, body := s.Call(alice, http.MethodGet, "/workflows/"+workflow+"/text", "")
			var text struct{ Text string }
			s.must(json.Unmarshal([]byte(body), &text))
			if status != http.StatusOK || text.Text == "" {
				t.Fatal(status, body)
			}
			put, err := json.Marshal(map[string]string{"text": text.Text})
			s.must(err)
			if status, body := s.Call(alice, http.MethodPut, "/workflows/"+workflow+"/text", string(put)); status != http.StatusOK {
				t.Fatal(status, body)
			}
			var steps []model.WorkflowStep
			s.must(s.db.Find(&steps).Error)
			if len(steps) != 1 || steps[0].Status != "paused" || steps[0].MadeForUserID != bob {
				t.Fatalf("after the text was saved: %+v", steps)
			}
			publish("alice's trigger")

			start := "/account/paused-work/start"
			if status, body := s.Call(alice, http.MethodPost, start, `{"triggerIds":["`+ids["bob's trigger"]+`"]}`); status != http.StatusOK || body != `{"started":["`+ids["bob's trigger"]+`"]}` {
				t.Errorf("one: %d %s", status, body)
			}
			if status, body := s.Call(alice, http.MethodPost, start, `{"all":true}`); status != http.StatusOK || strings.Count(body, `"`) != 6 {
				t.Errorf("all: %d %s, want the two left", status, body)
			}
			if l := list(); len(l.Paused) != 0 {
				t.Errorf("still paused: %v", l.Paused)
			}
			for _, task := range publish("bob's trigger", "alice's trigger", "changed by bob", "release: built") {
				if task.Title != "alice's trigger" && (task.MadeForUserID != alice || task.ChangedForUserID != alice || task.Status == "paused") {
					t.Errorf("%q is %d's and %d's, %s: want alice's", task.Title, task.MadeForUserID, task.ChangedForUserID, task.Status)
				}
			}
			var audited int
			for _, line := range s.Log() {
				if msg, _ := line["message"].(string); strings.HasPrefix(msg, "paused ") {
					audited++
				}
			}
			if audited != 3 {
				t.Errorf("%d starts in the audit log, want 3", audited)
			}
		})
	}
}

// What an agent made for nobody known is listed, and runs, only while several
// people work in the account.
func TestAnAgentsTriggerIsListedWhileSeveralWorkInTheAccount(t *testing.T) {
	m := &team{}
	s := m.start(t)
	status, body := s.Call(alice, http.MethodPost, "/events", `{"name":"built","payloadGuidelines":""}`)
	var rs struct{ Event struct{ ID string } }
	if err := json.Unmarshal([]byte(body), &rs); status != http.StatusCreated || err != nil {
		t.Fatal(status, body)
	}
	wide, _ := allow(t, s, "/mcp", url.Values{})
	// bob's supervisor agent is his.
	call := func(bearer, title string) {
		t.Helper()
		session := as(s, http.MethodPost, "/mcp", bearer, "application/json", initialize).Header().Get("Mcp-Session-Id")
		args, err := json.Marshal(map[string]any{"name": "events", "arguments": map[string]any{"action": "createTrigger", "payload": map[string]any{
			"eventId": rs.Event.ID, "workspaceId": b62(api), "title": title, "body": "b", "assignee": "agent"}}})
		s.must(err)
		r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp",
			strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":`+string(args)+`}`))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Mcp-Session-Id", session)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), title) {
			t.Fatal(w.Code, w.Body)
		}
	}
	call(wide, "by bob's agent")
	// An agent launched for the account, at work on no task, asks for nobody.
	token, err := s.tokens.CreateLaunchToken(b62(alice), b62(api), "", 0)
	s.must(err)
	launched := &Agent{s: s, token: token}
	launched.call("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "servertest", "version": "1.0.0"},
	})
	if text, refused := launched.Tool("task", "create", map[string]any{"title": "by a workspace's agent", "body": "b", "assignee": "agent", "cronSchedule": "0 3 * * *"}); refused {
		t.Fatal(text)
	}

	var triggers []model.EventTrigger
	s.must(s.db.Order("id").Find(&triggers).Error)
	if len(triggers) != 1 || triggers[0].MadeForUserID != bob || triggers[0].CreatedBy != "agent" {
		t.Fatalf("the triggers name %+v", triggers)
	}
	var l pausedWork
	status, body = s.Call(alice, http.MethodGet, "/account/paused-work", "")
	s.must(json.Unmarshal([]byte(body), &l))
	if status != http.StatusOK || len(l.AgentMade) != 1 || l.AgentMade[0].Title != "by a workspace's agent" || l.AgentMade[0].Kind != "schedule" || len(l.Paused) != 0 {
		t.Errorf("shared: %d %s", status, body)
	}
}

func TestOnlyAnAdminSeesThePausedTriggers(t *testing.T) {
	for admin, want := range map[bool]int{true: http.StatusOK, false: http.StatusForbidden} {
		s := (&team{admin: admin}).start(t)
		if w := as(s, http.MethodGet, "/api/v1/account/paused-work", "", "", ""); w.Code != want {
			t.Errorf("bob, admin %v: %d %s, want %d", admin, w.Code, w.Body, want)
		}
		if w := as(s, http.MethodPost, "/api/v1/account/paused-work/start", "", "application/json", `{"all":true}`); w.Code != want {
			t.Errorf("bob starts, admin %v: %d %s, want %d", admin, w.Code, w.Body, want)
		}
	}
}
