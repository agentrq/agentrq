// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

// A form left open sends what was changed in it, so an update has to keep what
// it is not sent, and a save of a whole document has to say which one it was
// written over.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/addon/apitest"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

type formThings struct {
	workspace, other, start, next, flow string
}

// withFormThings runs fn on SQLite and Postgres with two workspaces, two
// events and a workflow that starts on the first.
func withFormThings(t *testing.T, fn func(t *testing.T, c *apitest.Checker, f formThings)) {
	appOnSQLiteAndPostgres(t, func(t *testing.T, a *App, signIn func(*http.Request)) {
		c := apitest.New(t, a.server.(http.Handler), signIn, "../../openapi.yaml")
		fn(t, c, madeFormThings(t, a, c))
	})
}

func madeFormThings(t *testing.T, a *App, c *apitest.Checker) formThings {
	t.Helper()
	// Written to the database: the API makes one a second and two a minute.
	id := int64(990001)
	workspace := func(name string) string {
		id++
		if err := a.db.Conn(t.Context()).Create(&model.Workspace{ID: id, UserID: contractUser, Name: name}).Error; err != nil {
			t.Fatal(err)
		}
		return monoflake.ID(id).String()
	}
	event := func(name string) string {
		return field(t, c.Expect(http.StatusCreated, http.MethodPost, "/events", map[string]any{"name": name}), "event.id")
	}
	f := formThings{workspace: workspace("builder"), other: workspace("reviewer"), start: event("build_done"), next: event("review_done")}
	f.flow = field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workflows", map[string]any{
		"name": "release", "startEventId": f.start,
	}), "workflow.id")
	return f
}

func TestATriggerChangeKeepsWhatItLeavesOut(t *testing.T) {
	withFormThings(t, func(t *testing.T, c *apitest.Checker, f formThings) {
		triggers := "/events/" + f.start + "/triggers"
		id := field(t, c.Expect(http.StatusCreated, http.MethodPost, triggers, map[string]any{
			"workspaceId": f.workspace, "title": "Review", "body": "look at it", "assignee": "agent",
			"allowAllCommands": true, "cronSchedule": "0 9 * * *", "emitEventId": f.next,
		}), "eventTrigger.id")

		read := func() view.EventTrigger {
			t.Helper()
			var got view.ListEventTriggersResponse
			if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, triggers, nil), &got); err != nil {
				t.Fatal(err)
			}
			// The page sends an older server the whole trigger, and tells
			// one from another by this.
			if !got.UpdatesKeepOmitted || len(got.EventTriggers) != 1 {
				t.Fatalf("triggers read as %+v", got)
			}
			return got.EventTriggers[0]
		}
		change := func(fields map[string]any) view.EventTrigger {
			t.Helper()
			fields["keepOmitted"] = true
			c.Expect(http.StatusOK, http.MethodPatch, triggers+"/"+id, fields)
			return read()
		}
		type kept struct {
			workspace, title, body, assignee, cron, emit string
			allowAll                                     bool
		}
		of := func(tr view.EventTrigger) kept {
			return kept{tr.WorkspaceID, tr.Title, tr.Body, tr.Assignee, tr.CronSchedule, tr.EmitEventID, tr.AllowAllCommands}
		}

		want := of(read())
		want.title = "Review the build"
		if got := of(change(map[string]any{"title": want.title})); got != want {
			t.Fatalf("after a new title: %+v, want %+v", got, want)
		}
		if got := of(change(map[string]any{})); got != want {
			t.Fatalf("after an empty change: %+v, want %+v", got, want)
		}
		want.body, want.emit = "", ""
		if got := of(change(map[string]any{"body": "", "emitEventId": ""})); got != want {
			t.Fatalf("after emptying: %+v, want %+v", got, want)
		}
		// Moved, it takes no allow-all along unless it says so.
		want.workspace, want.allowAll = f.other, false
		if got := of(change(map[string]any{"workspaceId": f.other})); got != want {
			t.Fatalf("after a move: %+v, want %+v", got, want)
		}
		want.allowAll = true
		if got := of(change(map[string]any{"allowAllCommands": true})); got != want {
			t.Fatalf("after turning allow-all on: %+v, want %+v", got, want)
		}
		// Nor does it keep it for a task no agent runs.
		want.assignee, want.allowAll = "human", false
		if got := of(change(map[string]any{"assignee": "human"})); got != want {
			t.Fatalf("after handing it to a person: %+v, want %+v", got, want)
		}
		c.Expect(http.StatusUnprocessableEntity, http.MethodPatch, triggers+"/"+id, map[string]any{"keepOmitted": true, "title": ""})

		// A client that does not ask for this sends the whole trigger, and
		// what it leaves out is emptied, as before.
		c.Expect(http.StatusOK, http.MethodPatch, triggers+"/"+id, map[string]any{"workspaceId": f.workspace, "title": "Whole"})
		whole := kept{workspace: f.workspace, title: "Whole", assignee: "agent"}
		if got := of(read()); got != whole {
			t.Fatalf("after a whole update: %+v, want %+v", got, whole)
		}
		c.Expect(http.StatusUnprocessableEntity, http.MethodPatch, triggers+"/"+id, map[string]any{"title": "no place"})
	})
}

func TestAWorkflowStepIsChangedInPlace(t *testing.T) {
	withFormThings(t, func(t *testing.T, c *apitest.Checker, f formThings) {
		steps := "/workflows/" + f.flow + "/steps"
		id := field(t, c.Expect(http.StatusCreated, http.MethodPost, steps, map[string]any{
			"eventId": f.start, "workspaceId": f.workspace, "title": "Review", "body": "look at it",
			"assignee": "agent", "allowAllCommands": true, "emitEventId": f.next,
		}), "workflowStep.id")

		read := func() view.WorkflowStep {
			t.Helper()
			var got view.ListWorkflowStepsResponse
			if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, steps, nil), &got); err != nil {
				t.Fatal(err)
			}
			if !got.UpdatesKeepOmitted || len(got.WorkflowSteps) != 1 {
				t.Fatalf("steps read as %+v", got)
			}
			return got.WorkflowSteps[0]
		}
		type kept struct {
			id, workspace, title, body, assignee, emit string
			allowAll                                   bool
		}
		of := func(s view.WorkflowStep) kept {
			return kept{s.ID, s.WorkspaceID, s.Title, s.Body, s.Assignee, s.EmitEventID, s.AllowAllCommands}
		}
		change := func(fields map[string]any) kept {
			t.Helper()
			c.Expect(http.StatusOK, http.MethodPatch, steps+"/"+id, fields)
			return of(read())
		}

		want := of(read())
		want.title = "Review the build"
		if got := change(map[string]any{"title": want.title}); got != want {
			t.Fatalf("after a new title: %+v, want %+v", got, want)
		}
		if got := change(map[string]any{}); got != want {
			t.Fatalf("after an empty change: %+v, want %+v", got, want)
		}
		want.body, want.emit = "", ""
		if got := change(map[string]any{"body": "", "emitEventId": ""}); got != want {
			t.Fatalf("after emptying: %+v, want %+v", got, want)
		}
		want.workspace, want.allowAll = f.other, false
		if got := change(map[string]any{"workspaceId": f.other}); got != want {
			t.Fatalf("after a move: %+v, want %+v", got, want)
		}
		want.allowAll = true
		if got := change(map[string]any{"allowAllCommands": true}); got != want {
			t.Fatalf("after turning allow-all on: %+v, want %+v", got, want)
		}
		want.assignee, want.allowAll = "human", false
		if got := change(map[string]any{"assignee": "human"}); got != want {
			t.Fatalf("after handing it to a person: %+v, want %+v", got, want)
		}

		c.Expect(http.StatusUnprocessableEntity, http.MethodPatch, steps+"/"+id, map[string]any{"title": ""})
		// The event it reacts to would fire it again for ever.
		c.Expect(http.StatusConflict, http.MethodPatch, steps+"/"+id, map[string]any{"emitEventId": f.start})
		c.Expect(http.StatusNotFound, http.MethodPatch, steps+"/"+id, map[string]any{"emitEventId": "zzzzzzzz"})
		c.Expect(http.StatusNotFound, http.MethodPatch, steps+"/"+id, map[string]any{"workspaceId": "zzzzzzzz"})
		c.Expect(http.StatusNotFound, http.MethodPatch, steps+"/zzzzzzzz", map[string]any{"title": "no such step"})
		c.Expect(http.StatusNotFound, http.MethodPatch, "/workflows/zzzzzzzz/steps/"+id, map[string]any{"title": "not its workflow"})
		if got := of(read()); got != want {
			t.Fatalf("after refused changes: %+v, want %+v", got, want)
		}
	})
}

func TestWorkflowTextIsRefusedWhenTheWorkflowChanged(t *testing.T) {
	withFormThings(t, func(t *testing.T, c *apitest.Checker, f formThings) {
		textPath := "/workflows/" + f.flow + "/text"
		step := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workflows/"+f.flow+"/steps", map[string]any{
			"eventId": f.start, "workspaceId": f.workspace, "title": "Review",
		}), "workflowStep.id")
		read := func() view.GetWorkflowTextResponse {
			t.Helper()
			var got view.GetWorkflowTextResponse
			if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, textPath, nil), &got); err != nil {
				t.Fatal(err)
			}
			if got.Version == "" {
				t.Fatal("the text has no version")
			}
			return got
		}
		opened := read()
		if again := read(); again != opened {
			t.Fatalf("read twice: %+v, then %+v", opened, again)
		}

		// Instructions changed elsewhere: the text reads the same, and saving
		// it would still write over them.
		c.Expect(http.StatusOK, http.MethodPatch, "/workflows/"+f.flow+"/steps/"+step, map[string]any{"body": "written elsewhere"})
		var refused view.WorkflowTextConflictResponse
		raw := c.Expect(http.StatusConflict, http.MethodPut, textPath, map[string]any{"text": opened.Text, "version": opened.Version})
		if err := json.Unmarshal(raw, &refused); err != nil {
			t.Fatal(err)
		}
		now := read()
		if refused.Text != now.Text || refused.Version != now.Version || refused.Version == opened.Version || refused.Error.Message == "" {
			t.Fatalf("refused with %s, while the workflow reads %+v", raw, now)
		}
		if !bytes.Contains(c.Expect(http.StatusOK, http.MethodGet, "/workflows/"+f.flow+"/steps", nil), []byte("written elsewhere")) {
			t.Fatal("the refused save wrote")
		}

		// With the version it was just shown, it is saved.
		mine := strings.Replace(now.Text, "builder", "reviewer", 1)
		c.Expect(http.StatusOK, http.MethodPut, textPath, map[string]any{"text": mine, "version": refused.Version})
		// A client that sends none saves as before.
		c.Expect(http.StatusOK, http.MethodPut, textPath, map[string]any{"text": mine})
	})
}

// Two switches turned at the same moment, each by a request naming only its
// own, must both stay.
func TestTwoNotificationSwitchesAtOnceBothStay(t *testing.T) {
	appOnSQLiteAndPostgres(t, func(t *testing.T, a *App, signIn func(*http.Request)) {
		send := func(method, path string, body any) *httptest.ResponseRecorder {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Error(err)
			}
			r := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(raw))
			r.Header.Set("Content-Type", "application/json")
			signIn(r)
			w := httptest.NewRecorder()
			a.server.(http.Handler).ServeHTTP(w, r)
			return w
		}
		created := send(http.MethodPost, "/workspaces", map[string]any{"workspace": map[string]any{"name": "switches"}})
		if created.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", created.Code, created.Body)
		}
		id := field(t, created.Body.Bytes(), "workspace.id")
		patch := func(fields map[string]any) {
			w := send(http.MethodPatch, "/workspaces/"+id, map[string]any{"workspace": map[string]any{"notificationSettings": fields}})
			if w.Code != http.StatusOK {
				t.Errorf("patch: %d %s", w.Code, w.Body)
			}
		}
		const rounds = 100
		lost := 0
		for i := range rounds {
			on := i%2 == 0
			var wg sync.WaitGroup
			for _, key := range []string{"taskCreated", "taskStatusUpdated"} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					patch(map[string]any{key: on})
				}()
			}
			wg.Wait()
			var got view.GetWorkspaceResponse
			if err := json.Unmarshal(send(http.MethodGet, "/workspaces/"+id, nil).Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			n := got.Workspace.NotificationSettings
			if n == nil || n.TaskCreated != on || n.TaskStatusUpdated != on {
				lost++
				patch(map[string]any{"taskCreated": on, "taskStatusUpdated": on})
			}
		}
		if lost > 0 {
			t.Fatalf("a switch was lost in %d of %d rounds", lost, rounds)
		}
	})
}

func TestAScheduledTaskChangeKeepsWhatItLeavesOut(t *testing.T) {
	withFormThings(t, func(t *testing.T, c *apitest.Checker, f formThings) {
		tasks := "/workspaces/" + f.workspace + "/tasks"
		id := field(t, c.Expect(http.StatusCreated, http.MethodPost, tasks, map[string]any{"task": map[string]any{
			"title": "Report", "body": "write it", "assignee": "agent", "createdBy": "human",
			"status": "cron", "cronSchedule": "0 9 * * *", "allowAllCommands": true, "clearContext": true,
			"chosenAgent": "codex-acp", "chosenModel": "gpt-5", "chosenEffort": "high", "chosenMode": "plan",
		}}), "task.id")
		scheduled := tasks + "/" + id + "/scheduled"

		type kept struct {
			title, body, assignee, cron, agent, model, effort, mode string
			allowAll, clearContext                                  bool
		}
		read := func() kept {
			t.Helper()
			var got view.GetTaskResponse
			if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, tasks+"/"+id, nil), &got); err != nil {
				t.Fatal(err)
			}
			if !got.UpdatesKeepOmitted {
				t.Fatal("the task does not say an update keeps what it is not sent")
			}
			tk := got.Task
			return kept{tk.Title, tk.Body, tk.Assignee, tk.CronSchedule, tk.ChosenAgent, tk.ChosenModel, tk.ChosenEffort, tk.ChosenMode, tk.AllowAllCommands, tk.ClearContext}
		}
		change := func(fields map[string]any) kept {
			t.Helper()
			c.Expect(http.StatusOK, http.MethodPut, scheduled, map[string]any{"keepOmitted": true, "task": fields})
			return read()
		}

		want := read()
		want.title = "Weekly report"
		if got := change(map[string]any{"title": want.title}); got != want {
			t.Fatalf("after a new title: %+v, want %+v", got, want)
		}
		if got := change(map[string]any{}); got != want {
			t.Fatalf("after an empty change: %+v, want %+v", got, want)
		}
		want.body, want.clearContext = "", false
		if got := change(map[string]any{"body": "", "clearContext": false}); got != want {
			t.Fatalf("after emptying: %+v, want %+v", got, want)
		}
		want.cron = "0 10 * * *"
		if got := change(map[string]any{"cronSchedule": want.cron}); got != want {
			t.Fatalf("after a new schedule: %+v, want %+v", got, want)
		}
		want.agent, want.model, want.effort, want.mode = "", "", "", ""
		if got := change(map[string]any{"chosenAgent": ""}); got != want {
			t.Fatalf("after dropping the chosen agent: %+v, want %+v", got, want)
		}
		// Handed to a person, it takes no allow-all along.
		want.assignee, want.allowAll = "human", false
		if got := change(map[string]any{"assignee": "human"}); got != want {
			t.Fatalf("after handing it to a person: %+v, want %+v", got, want)
		}
		c.Expect(http.StatusUnprocessableEntity, http.MethodPut, scheduled, map[string]any{"keepOmitted": true, "task": map[string]any{"title": ""}})

		// A client that does not ask for this sends the whole task, and what
		// it leaves out is emptied, as before.
		c.Expect(http.StatusOK, http.MethodPut, scheduled, map[string]any{"task": map[string]any{"title": "Whole", "assignee": "agent"}})
		if got, whole := read(), (kept{title: "Whole", assignee: "agent"}); got != whole {
			t.Fatalf("after a whole update: %+v, want %+v", got, whole)
		}
		c.Expect(http.StatusUnprocessableEntity, http.MethodPut, scheduled, map[string]any{"task": map[string]any{"body": "no title"}})
	})
}

// Two steps saved at the same moment, each to fire what the other reacts to,
// must not both be stored: the event would go round for ever. Either may be a
// step that is there or a new one.
func TestStepsSavedAtOnceCloseNoLoop(t *testing.T) {
	appOnSQLiteAndPostgres(t, func(t *testing.T, a *App, signIn func(*http.Request)) {
		c := apitest.New(t, a.server.(http.Handler), signIn, "../../openapi.yaml")
		f := madeFormThings(t, a, c)
		steps := "/workflows/" + f.flow + "/steps"
		made := func(event, emit string) string {
			return steps + "/" + field(t, c.Expect(http.StatusCreated, http.MethodPost, steps, map[string]any{
				"eventId": event, "workspaceId": f.workspace, "title": "step", "emitEventId": emit,
			}), "workflowStep.id")
		}
		// Sent without the checker, which two goroutines cannot share.
		send := func(method, path, body string) {
			r := httptest.NewRequest(method, "http://localhost/api/v1"+path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			signIn(r)
			a.server.(http.Handler).ServeHTTP(httptest.NewRecorder(), r)
		}
		// The two saves that make a step on event fire emit: a change to one
		// that is there, or a new one.
		change := func(event, emit string) func() {
			path := made(event, "")
			return func() { send(http.MethodPatch, path, `{"emitEventId":"`+emit+`"}`) }
		}
		create := func(event, emit string) func() {
			return func() {
				send(http.MethodPost, steps, `{"eventId":"`+event+`","workspaceId":"`+f.workspace+`","title":"step","emitEventId":"`+emit+`"}`)
			}
		}
		for _, tc := range []struct {
			name        string
			first, next func(event, emit string) func()
		}{
			{"two changes", change, change},
			{"a change and a new step", change, create},
			{"two new steps", create, create},
		} {
			const rounds = 40
			loops := 0
			for range rounds {
				saves := []func(){tc.first(f.start, f.next), tc.next(f.next, f.start)}
				var wg sync.WaitGroup
				for _, save := range saves {
					wg.Add(1)
					go func() {
						defer wg.Done()
						save()
					}()
				}
				wg.Wait()
				var got view.ListWorkflowStepsResponse
				if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, steps, nil), &got); err != nil {
					t.Fatal(err)
				}
				fired := map[string]bool{}
				for _, s := range got.WorkflowSteps {
					if s.EmitEventID != "" {
						fired[s.EventID] = true
					}
					c.Expect(http.StatusNoContent, http.MethodDelete, steps+"/"+s.ID, nil)
				}
				if len(fired) == 2 {
					loops++
				}
			}
			if loops > 0 {
				t.Errorf("%s: a loop was stored in %d of %d rounds", tc.name, loops, rounds)
			}
		}
	})
}
