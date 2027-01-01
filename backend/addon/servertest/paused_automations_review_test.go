// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"net/http"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func readWorkflow(t *testing.T, edit func(string) string, steps func(built, tested string) map[bool]string) []model.WorkflowStep {
	t.Helper()
	m := &team{}
	s := m.start(t)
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
		if err := json.Unmarshal([]byte(got), &rs); status >= 300 || err != nil {
			t.Fatalf("%s %s: %d %s", method, path, status, got)
		}
		return rs[key].ID
	}
	built := made(false, "POST", "/events", `{"name":"built","payloadGuidelines":""}`, "event")
	tested := made(false, "POST", "/events", `{"name":"tested","payloadGuidelines":""}`, "event")
	wf := made(false, "POST", "/workflows", `{"name":"release","description":"","startEventId":"`+built+`"}`, "workflow")
	for byBob, body := range steps(built, tested) {
		made(byBob, "POST", "/workflows/"+wf+"/steps", body, "workflowStep")
	}
	s.must(s.db.Transaction(func(tx *gorm.DB) error {
		return m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: alice, PersonID: bob})
	}))
	m.set(false, nil)
	var before []model.WorkflowStep
	s.must(s.db.Order("id").Find(&before).Error)
	for _, x := range before {
		t.Logf("before %q event %d emit %d ws %d status %q for %d", x.Title, x.EventID, x.EmitEventID, x.WorkspaceID, x.Status, x.MadeForUserID)
	}
	_, body := s.Call(alice, http.MethodGet, "/workflows/"+wf+"/text", "")
	var text struct{ Text string }
	s.must(json.Unmarshal([]byte(body), &text))
	next := edit(text.Text)
	t.Logf("text:\n%s\nsaved as:\n%s", text.Text, next)
	put, _ := json.Marshal(map[string]string{"text": next})
	if status, body := s.Call(alice, http.MethodPut, "/workflows/"+wf+"/text", string(put)); status != 200 {
		t.Fatal(status, body)
	}
	var after []model.WorkflowStep
	s.must(s.db.Order("id").Find(&after).Error)
	for _, x := range after {
		t.Logf("after  %q event %d emit %d ws %d status %q for %d", x.Title, x.EventID, x.EmitEventID, x.WorkspaceID, x.Status, x.MadeForUserID)
	}
	return after
}

func readStep(event, emit, title string) string {
	e := ""
	if emit != "" {
		e = `"emitEventId":"` + emit + `",`
	}
	return `{"eventId":"` + event + `",` + e + `"workspaceId":"` + b62(api) + `","title":"` + title + `","body":"b","assignee":"agent"}`
}

// Bob's and alice's steps on one event in one workspace; the text is saved as it is.
func TestReadARunningNeighbourRunsOn(t *testing.T) {
	after := readWorkflow(t, func(s string) string { return s }, func(built, tested string) map[bool]string {
		return map[bool]string{true: readStep(built, "", "bob's"), false: readStep(built, tested, "alice's")}
	})
	for _, x := range after {
		if paused := x.Status == "paused"; paused != (x.EmitEventID == 0) {
			t.Errorf("the step that emits %d: status %q", x.EmitEventID, x.Status)
		}
	}
}

// Bob's paused step is moved in the text: under another event.
func TestReadAMovedStepStaysPaused(t *testing.T) {
	after := readWorkflow(t, func(s string) string {
		return "workflow: release\nevent: built\n- agent:api\n  - event:tested\n- agent:api\n"
	}, func(built, tested string) map[bool]string {
		return map[bool]string{false: readStep(built, tested, "alice's"), true: readStep(tested, "", "bob's")}
	})
	for _, x := range after {
		if paused := x.Status == "paused"; paused != (x.EmitEventID == 0) {
			t.Errorf("the step that emits %d: status %q", x.EmitEventID, x.Status)
		}
	}
}
