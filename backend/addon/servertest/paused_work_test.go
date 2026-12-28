// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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
					if n, err := m.host.PauseWork(tx, alice, bob); n != 3 || err != nil {
						t.Errorf("paused %d, %v, want 3", n, err)
					}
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
