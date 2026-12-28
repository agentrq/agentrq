// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// pausedList is what GET /account/paused-tasks answers.
type pausedList struct {
	Total int
	Tasks []struct {
		ID, Title string
		MadeBy    struct{ ID, Name string }
	}
}

// Bob works on alice's account: over REST, and through the agent on a task of
// his. As he leaves, what waits of his is paused, and alice starts it again.
func TestTheWorkOfAMemberWhoLeaves(t *testing.T) {
	for name, postgres := range map[string]bool{"sqlite": false, "postgres": true} {
		t.Run(name, func(t *testing.T) {
			// Not due while the test runs, whenever that is.
			nightly := fmt.Sprintf("0 %d * * *", (time.Now().UTC().Hour()+12)%24)
			m := &team{postgres: postgres}
			s := m.start(t)
			tasks := "/api/v1/workspaces/" + b62(api) + "/tasks"
			byBob := func(body string) string {
				t.Helper()
				w := as(s, http.MethodPost, tasks, "", "application/json", `{"task":`+body+`}`)
				var made struct{ Task struct{ ID string } }
				if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || made.Task.ID == "" {
					t.Fatalf("bob's task: %d %s", w.Code, w.Body)
				}
				return made.Task.ID
			}
			byBob(`{"createdBy":"human","title":"bob nightly","assignee":"agent","cronSchedule":"` + nightly + `"}`)
			running := byBob(`{"createdBy":"human","title":"bob running","assignee":"agent"}`)
			byBob(`{"createdBy":"human","title":"bob waiting","assignee":"agent"}`)
			byBob(`{"createdBy":"human","title":"bob to do","assignee":"human"}`)
			if status, body := s.Call(alice, http.MethodPost, "/workspaces/"+b62(api)+"/tasks", `{"task":{"createdBy":"human","title":"alice nightly","assignee":"agent","cronSchedule":"`+nightly+`"}}`); status != http.StatusCreated {
				t.Fatal(status, body)
			}
			agent := s.Agent(alice, api)
			use := func(action string, payload map[string]any) {
				t.Helper()
				if text, refused := agent.Tool("task", action, payload); refused {
					t.Fatal(text)
				}
			}
			use("updateStatus", map[string]any{"taskId": running, "status": "ongoing"})
			use("create", map[string]any{"title": "agent before", "body": "b", "assignee": "agent", "cronSchedule": nightly})

			statuses := func() map[string]string {
				t.Helper()
				var rows []model.Task
				s.must(s.db.Find(&rows).Error)
				got := map[string]string{}
				for _, row := range rows {
					got[row.Title] = row.Status
				}
				return got
			}
			before := statuses()
			if n, err := m.host.CountWorkToPause(t.Context(), alice, bob); n != 3 || err != nil {
				t.Errorf("%d to pause, %v, want 3", n, err)
			}
			leaves := func(end error) error {
				return s.db.Transaction(func(tx *gorm.DB) error {
					s.must(m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: alice, PersonID: bob}))
					return end
				})
			}
			if err := leaves(errors.New("the removal failed")); err == nil || !maps.Equal(statuses(), before) {
				t.Errorf("a removal that failed left %v, want %v", statuses(), before)
			}
			s.must(leaves(nil))
			m.set(false, nil)
			use("create", map[string]any{"title": "agent after", "body": "b", "assignee": "agent", "cronSchedule": nightly})
			if got, want := statuses(), map[string]string{
				"bob nightly": "paused", "bob running": "ongoing", "bob waiting": "paused", "bob to do": "notstarted",
				"alice nightly": "cron", "agent before": "paused", "agent after": "paused",
			}; !maps.Equal(got, want) {
				t.Errorf("after bob left: %v, want %v", got, want)
			}
			if n, err := m.host.CountPausedWork(t.Context(), alice); n != 4 || err != nil {
				t.Errorf("%d paused, %v, want 4", n, err)
			}

			var list pausedList
			_, body := s.Call(alice, http.MethodGet, "/account/paused-tasks", "")
			s.must(json.Unmarshal([]byte(body), &list))
			if list.Total != 4 || len(list.Tasks) != 4 || list.Tasks[0].MadeBy.Name != "Bob" || list.Tasks[0].MadeBy.ID != b62(bob) {
				t.Fatalf("alice sees %s", body)
			}
			if status, body := s.Call(alice, http.MethodPatch, "/workspaces/"+b62(api)+"/tasks/"+list.Tasks[0].ID+"/status", `{"status":{"value":"ongoing"}}`); status != http.StatusConflict {
				t.Errorf("a paused task is moved: %d %s", status, body)
			}
			if status, body := s.Call(alice, http.MethodPost, "/account/paused-tasks/start", `{"taskIds":["`+list.Tasks[0].ID+`"]}`); status != http.StatusOK || body != `{"started":["`+list.Tasks[0].ID+`"]}` {
				t.Errorf("one: %d %s", status, body)
			}
			if status, body := s.Call(alice, http.MethodPost, "/account/paused-tasks/start", `{"all":true}`); status != http.StatusOK {
				t.Errorf("all: %d %s", status, body)
			}
			var hers int64
			s.must(s.db.Model(&model.Task{}).Where("made_for_user_id = ? AND changed_for_user_id = ?", alice, alice).Count(&hers).Error)
			if hers != 5 {
				t.Errorf("%d are alice's, want hers and the 4 she started", hers)
			}

			// Back again, bob's new work goes on.
			s.must(s.db.Transaction(func(tx *gorm.DB) error { return m.host.MemberAdded(tx, alice, bob) }))
			m.set(true, nil)
			byBob(`{"createdBy":"human","title":"bob is back","assignee":"agent","cronSchedule":"` + nightly + `"}`)
			if got := statuses()["bob is back"]; got != "cron" {
				t.Errorf("made once he is back: %s, want cron", got)
			}
		})
	}
}

// A native agent has a session for each task, with tools of its own. What it
// makes in a turn is that task's person's, though it never says which task it is
// on, and also when it keeps one tools connection for all its sessions, that of
// the one opened last.
func TestWhatANativeAgentMakesIsItsTasksPersons(t *testing.T) {
	for name, postgres := range map[string]bool{"sqlite": false, "postgres": true} {
		t.Run(name, func(t *testing.T) {
			m := &team{postgres: postgres}
			s := m.start(t)
			n := s.native(alice, api)
			opened, tools := n.opened, map[int64]*Agent{}
			// turnOf has the person write in the task, and is the prompt of the
			// turn that starts.
			turnOf := func(id int64) acpFrame {
				t.Helper()
				if status, body := s.Call(alice, http.MethodPost, "/workspaces/"+b62(api)+"/tasks/"+b62(id)+"/respond", `{"response":{"action":"text","text":"go"}}`); status >= 300 {
					t.Fatal(status, body)
				}
				turn := n.read()
				for ; turn.Method != "session/prompt"; turn = n.read() {
					if turn.Method == "session/new" {
						opened = turn
						n.answer(turn, `{"sessionId":"s-2"}`)
					}
				}
				return turn
			}
			create := func(agent *Agent, title string) {
				t.Helper()
				if text, refused := agent.Tool("task", "create", map[string]any{"title": title, "body": "b", "assignee": "agent", "cronSchedule": "0 9 1 1 *"}); refused {
					t.Fatal(text)
				}
			}
			for i, person := range []int64{bob, alice} {
				id := int64(911 + i)
				s.must(s.db.Create(&model.Task{ID: id, UserID: alice, WorkspaceID: api, Assignee: "agent", Status: "ongoing", Title: "asked", MadeForUserID: person, ChangedForUserID: person}).Error)
				turn := turnOf(id)
				tools[person] = n.toolsOf(opened)
				create(tools[person], "made for "+b62(person))
				n.answer(turn, `{"stopReason":"cancelled"}`)
			}
			turn := turnOf(911)
			create(tools[alice], "made over one connection")
			n.answer(turn, `{"stopReason":"end_turn"}`)
			s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob}))
			for title, person := range map[string]int64{"made for " + b62(bob): bob, "made for " + b62(alice): alice, "made over one connection": bob} {
				var row model.Task
				s.must(s.db.Where("title = ?", title).First(&row).Error)
				if want := map[int64]string{bob: "paused", alice: "cron"}[person]; row.Status != want || row.MadeForUserID != person {
					t.Errorf("%s is %s and %d's, want %s and %d's", row.Title, row.Status, row.MadeForUserID, want, person)
				}
			}
		})
	}
}

func TestOnlyAnAdminSeesThePausedWork(t *testing.T) {
	for admin, want := range map[bool]int{true: http.StatusOK, false: http.StatusForbidden} {
		s := (&team{admin: admin}).start(t)
		if w := as(s, http.MethodGet, "/api/v1/account/paused-tasks", "", "", ""); w.Code != want {
			t.Errorf("bob, admin %v: %d %s, want %d", admin, w.Code, w.Body, want)
		}
		if w := as(s, http.MethodPost, "/api/v1/account/paused-tasks/start", "", "application/json", `{"all":true}`); w.Code != want {
			t.Errorf("bob starts, admin %v: %d %s, want %d", admin, w.Code, w.Body, want)
		}
	}
}

// What bob makes with his own MCP client, on one workspace or the whole
// account, and what a trigger of his makes, is his: it is paused as he leaves.
func TestAMembersOwnClientMakesTheirWork(t *testing.T) {
	m := &team{}
	s := m.start(t)
	one, _ := allow(t, s, "/mcp/workspace", url.Values{"workspace": {b62(api)}})
	wide, _ := allow(t, s, "/mcp", url.Values{})
	client := &Agent{s: s, token: one}
	client.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bob's own", "version": "1"}})
	use := func(tool, action string, payload map[string]any) {
		t.Helper()
		if text, refused := client.Tool(tool, action, payload); refused {
			t.Fatal(text)
		}
	}
	use("task", "create", map[string]any{"title": "workspace client", "body": "b", "assignee": "agent", "cronSchedule": "0 9 1 1 *"})
	if w := as(s, http.MethodPost, "/mcp", wide, "application/json", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task","arguments":{"action":"create","payload":{"workspaceId":"`+b62(api)+`","title":"account client","body":"b","assignee":"agent","cronSchedule":"0 9 1 1 *"}}}}`); !strings.Contains(w.Body.String(), "account client") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	made := func(path, body string) string {
		t.Helper()
		w := as(s, http.MethodPost, "/api/v1"+path, "", "application/json", body)
		id := regexp.MustCompile(`"id":"([^"]+)"`).FindStringSubmatch(w.Body.String())
		if w.Code >= 300 || id == nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return id[1]
	}
	event := made("/events", `{"name":"shipped"}`)
	made("/events/"+event+"/triggers", `{"workspaceId":"`+b62(api)+`","title":"from a trigger","body":"b","assignee":"agent"}`)
	use("workspace", "publishEvent", map[string]any{"name": "shipped", "payload": "v1"})

	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob}))
	var rows []model.Task
	s.must(s.db.Order("title").Find(&rows).Error)
	if len(rows) != 3 {
		t.Fatalf("%d tasks, want 3", len(rows))
	}
	for _, row := range rows {
		if row.Status != "paused" || row.MadeForUserID != bob {
			t.Errorf("%s is %s and %d's, want paused and bob's", row.Title, row.Status, row.MadeForUserID)
		}
	}
}

// Work that could not be paused fails the removal, which ends no token alone
// where that is part of it. After it, the tokens end all the same.
func TestARemovalThatCannotPauseFails(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Migrator().DropTable(&model.AccountLeaver{}))
	left := addon.MemberLeft{AccountID: alice, PersonID: bob}
	raises := func(want int64) {
		t.Helper()
		var raised int64
		s.must(s.db.Model(&model.AgentTokenNumber{}).Where("number > 0").Count(&raised).Error)
		if raised != want {
			t.Errorf("%d numbers are raised, want %d", raised, want)
		}
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error { return m.host.MemberRemovedIn(tx, left) }); err == nil {
		t.Error("removed in a transaction, though nothing could be paused")
	}
	raises(0)
	// Out of time too, the tokens end.
	late, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.host.MemberRemoved(late, left); err == nil {
		t.Error("nothing is said of what could not be paused")
	}
	raises(1)
}

// The supervisor's agent, launched with a token that names nobody, makes the
// work of the people whose task it is on, whichever of its tools it uses.
func TestALaunchedSupervisorsWorkIsOfItsTasksPeople(t *testing.T) {
	m := &team{}
	s := m.start(t)
	const supervisor, schedule = 900, 901
	s.AddWorkspace(supervisor, alice, model.SupervisorWorkspaceName)
	s.must(s.db.Create(&model.Task{ID: 902, UserID: alice, WorkspaceID: supervisor, Assignee: "agent", Status: "ongoing", Title: "bob asks", MadeForUserID: bob, ChangedForUserID: bob}).Error)
	s.must(s.db.Create(&model.Task{ID: schedule, UserID: alice, WorkspaceID: api, Assignee: "agent", Status: "cron", CronSchedule: "0 9 1 1 *", Title: "nightly", MadeForUserID: alice, ChangedForUserID: alice}).Error)
	s.must(s.db.Create(&model.Event{ID: 903, UserID: alice, Name: "shipped"}).Error)
	token, err := s.tokens.CreateSupervisorLaunchToken(b62(alice), "", b62(supervisor), 0)
	s.must(err)
	for tool, args := range map[string]string{
		"task":   `{"action":"updateSchedule","payload":{"workspaceId":"` + b62(api) + `","taskId":"` + b62(schedule) + `","title":"nightly, by bob's agent"}}`,
		"events": `{"action":"createTrigger","payload":{"eventId":"` + b62(903) + `","workspaceId":"` + b62(api) + `","title":"t","body":"b","assignee":"agent"}}`,
	} {
		w := as(s, http.MethodPost, "/mcp", token, "application/json", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"result"`) || strings.Contains(w.Body.String(), `"isError":true`) {
			t.Fatalf("%s: %d %s", tool, w.Code, w.Body)
		}
	}
	var row model.Task
	s.must(s.db.First(&row, schedule).Error)
	var trigger model.EventTrigger
	s.must(s.db.First(&trigger).Error)
	if row.ChangedForUserID != bob || trigger.MadeForUserID != bob {
		t.Errorf("the schedule was changed for %d and the trigger made for %d, want bob", row.ChangedForUserID, trigger.MadeForUserID)
	}
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob}))
	s.must(s.db.First(&row, schedule).Error)
	if row.Status != "paused" {
		t.Errorf("the schedule is %s, want paused", row.Status)
	}
}

// What a hook leaves for after the commit runs once all is paused, and never
// when nothing was.
func TestHooksHearOfPausedWorkAfterTheCommit(t *testing.T) {
	var s *Server
	var seen []string
	var fail error
	m := &team{}
	m.changed = func(tx *gorm.DB, task addon.Task) error {
		addon.AfterCommit(tx, func(ctx context.Context) {
			var status string
			s.must(s.db.WithContext(ctx).Model(&model.Task{}).Where("id = ?", task.ID).Pluck("status", &status).Error)
			seen = append(seen, status)
		})
		return fail
	}
	s = m.start(t)
	s.must(s.db.Create(&model.Task{ID: 901, UserID: alice, WorkspaceID: api, Assignee: "agent", Status: "notstarted", Title: "bob's", MadeForUserID: bob}).Error)
	left := addon.MemberLeft{AccountID: alice, PersonID: bob}
	fail = errors.New("the add-on cannot")
	if err := m.host.MemberRemoved(t.Context(), left); err == nil || len(seen) != 0 {
		t.Errorf("rolled back: %v, heard %q", err, seen)
	}
	fail = nil
	s.must(m.host.MemberRemoved(t.Context(), left))
	if len(seen) != 1 || seen[0] != "paused" {
		t.Errorf("heard %q", seen)
	}
}

// The own client of the account's person works for them, not for whoever has a
// task under way in the workspace.
func TestTheOwnersClientMakesTheirWork(t *testing.T) {
	m := &team{}
	s := m.start(t)
	const supervisor = 900
	s.AddWorkspace(supervisor, alice, model.SupervisorWorkspaceName)
	for id, workspace := range map[int64]int64{901: api, 902: supervisor} {
		s.must(s.db.Create(&model.Task{ID: id, UserID: alice, WorkspaceID: workspace, Assignee: "agent", Status: "ongoing", Title: "bob asks", MadeForUserID: bob, ChangedForUserID: bob}).Error)
	}
	one, err := s.tokens.CreateMCPToken(b62(alice), "", b62(api), "access")
	s.must(err)
	wide, err := s.tokens.CreateSupervisorToken(b62(alice), "", auth.SupervisorResource, "access")
	s.must(err)
	client := &Agent{s: s, token: one}
	client.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "alice's own", "version": "1"}})
	if text, refused := client.Tool("task", "create", map[string]any{"title": "workspace client", "body": "b", "assignee": "agent"}); refused {
		t.Fatal(text)
	}
	if w := as(s, http.MethodPost, "/mcp", wide, "application/json", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task","arguments":{"action":"create","payload":{"workspaceId":"`+b62(api)+`","title":"account client","body":"b","assignee":"agent"}}}}`); !strings.Contains(w.Body.String(), "account client") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// The workspace's agent runs agentrq-ws, for whoever's task it is on.
	cli := &Agent{s: s, token: one}
	cli.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "agentrq-ws", "version": "1"}})
	if text, refused := cli.Tool("task", "create", map[string]any{"title": "command line", "body": "b", "assignee": "agent"}); refused {
		t.Fatal(text)
	}
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob}))
	var ran model.Task
	s.must(s.db.Where("title = ?", "command line").First(&ran).Error)
	if ran.Status != "paused" || ran.MadeForUserID != bob {
		t.Errorf("the command line's is %s and %d's, want paused and bob's", ran.Status, ran.MadeForUserID)
	}
	var rows []model.Task
	s.must(s.db.Where("title LIKE ?", "% client").Find(&rows).Error)
	if len(rows) != 2 {
		t.Fatalf("%d tasks, want 2", len(rows))
	}
	for _, row := range rows {
		if row.Status != "notstarted" || row.MadeForUserID != alice {
			t.Errorf("%s is %s and %d's, want not started and alice's", row.Title, row.Status, row.MadeForUserID)
		}
	}
}

// Open pages hear of each paused task, once it is saved as paused.
func TestPagesHearOfPausedWork(t *testing.T) {
	for name, leaves := range map[string]func(s *Server, m *team, left addon.MemberLeft) error{
		"after the removal": func(s *Server, m *team, left addon.MemberLeft) error {
			return m.host.MemberRemoved(s.t.Context(), left)
		},
		"with the removal": func(s *Server, m *team, left addon.MemberLeft) error {
			ctx, done := addon.WithAfterCommit(s.t.Context())
			err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return m.host.MemberRemovedIn(tx, left) })
			done(err)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := &team{}
			s := m.start(t)
			s.must(s.db.Create(&model.Task{ID: 901, UserID: alice, WorkspaceID: api, Assignee: "agent", Status: "notstarted", Title: "bob's", MadeForUserID: bob}).Error)
			events, err := m.host.Events(t.Context())
			s.must(err)
			s.must(leaves(s, m, addon.MemberLeft{AccountID: alice, PersonID: bob}))
			for {
				select {
				case e := <-events:
					if e.Type != "task.updated" {
						continue
					}
					if e.ResourceID != 901 || e.WorkspaceID != api || e.UserID != alice {
						t.Errorf("heard %+v", e)
					}
					return
				case <-time.After(10 * time.Second):
					t.Fatal("no page heard of it")
				}
			}
		})
	}
}
