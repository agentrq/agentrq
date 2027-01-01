// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// An agent's task calls follow rules of their own, not the ones a person's
// calls through the API follow: a status is stored as sent, no task is held
// to one ongoing, no rate limit applies, and every change is put down to the
// agent. These pin them as they are.

// unknownTaskID is an id no task has.
var unknownTaskID = monoflake.ID(77).String()

func TestWorkspaceMCP_CreateTask(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	count := func() int64 {
		t.Helper()
		n, err := env.repo.CountTasks(ctx, base.TaskFilter{WorkspaceID: pinWorkspaceID}, pinUserID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("the agent's own task, not started, announced once", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "First", "body": "Do the first thing"})
		if got, want := env.row(t, id), agentTask("First", "Do the first thing"); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
		// Its first step is put down to no agent.
		if got, want := env.history(t, id), []step{{From: model.TaskStateNone, To: model.TaskStateNotStarted}}; !slices.Equal(got, want) {
			t.Errorf("history %+v, want %+v", got, want)
		}
		env.events.expect(t, id, agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id))
	})

	t.Run("the workspace's settings, read as the task is created", func(t *testing.T) {
		env.setWorkspace(t, func(w *model.Workspace) { w.AllowAllCommands, w.ClearContextDefault = true, true })
		t.Cleanup(func() {
			env.setWorkspace(t, func(w *model.Workspace) { w.AllowAllCommands, w.ClearContextDefault = false, false })
		})
		// An explicit false still takes the workspace's clean context.
		id := env.create(t, map[string]any{"title": "Settings", "body": "Take the workspace's", "clearContext": false})
		want := agentTask("Settings", "Take the workspace's")
		want.AllowAllCommands, want.ClearContext = true, true
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
	})

	t.Run("an explicit clean context is kept where the workspace has none", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Clean", "body": "Start afresh", "clearContext": true})
		want := agentTask("Clean", "Start afresh")
		want.ClearContext = true
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
	})

	t.Run("the assignee and the event it names are kept, the event unchecked", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "For you", "body": "Have a look", "assignee": "human", "eventId": unknownTaskID})
		want := agentTask("For you", "Have a look")
		want.Assignee, want.EventID = "human", 77
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
	})

	t.Run("a schedule makes it a cron task", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Daily", "body": "Every morning", "cronSchedule": "0 9 * * *"})
		want := agentTask("Daily", "Every morning")
		want.Status, want.CronSchedule = "cron", "0 9 * * *"
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
		if got, want := env.history(t, id), []step{{From: model.TaskStateNone, To: model.TaskStateCron}}; !slices.Equal(got, want) {
			t.Errorf("history %+v, want %+v", got, want)
		}
	})

	t.Run("an attachment is filed under the task, behind its public link", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "With a file", "body": "See the notes",
			"attachments": []any{map[string]any{"filename": "notes.txt", "mimeType": "text/plain", "textContent": "hello"}}})
		m, err := env.repo.GetTaskRow(ctx, pinWorkspaceID, id, pinUserID)
		if err != nil {
			t.Fatal(err)
		}
		var atts []struct{ ID, Filename, MimeType, Data, URL string }
		if err := json.Unmarshal(m.Attachments, &atts); err != nil || len(atts) != 1 {
			t.Fatalf("attachments %s: %v", m.Attachments, err)
		}
		a := atts[0]
		url := fmt.Sprintf("http://localhost:3000/storage/artifacts/w-%s/%s/%s", monoflake.ID(pinWorkspaceID), monoflake.ID(id), a.ID)
		if monoflake.IDFromBase62(a.ID) == 0 || a.Filename != "notes.txt" || a.MimeType != "text/plain" || a.Data != "" || a.URL != url {
			t.Errorf("attachment %+v, want notes.txt, text/plain, no data, at %s", a, url)
		}
		path := strings.TrimPrefix(a.URL, "http://localhost:3000")
		w := httptest.NewRecorder()
		env.agent.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
		if body, _ := io.ReadAll(w.Body); w.Code != http.StatusOK || string(body) != "hello" {
			t.Errorf("its link answered %d %q, want 200 \"hello\"", w.Code, body)
		}
		text, _ := env.agent.tool("task", "get", map[string]any{"taskId": monoflake.ID(id).String()})
		if want := fmt.Sprintf("Task details:\nID: %s\nStatus: notstarted\nDetails: See the notes\nAttachments:\n  - id=%s name=notes.txt type=text/plain url=%s", monoflake.ID(id), a.ID, url); text != want {
			t.Errorf("get answered\n%s\nwant\n%s", text, want)
		}
	})

	t.Run("no rate limit: twelve in a row", func(t *testing.T) {
		// A person's API allows one a second.
		for i := range 12 {
			env.create(t, map[string]any{"title": fmt.Sprintf("Batch %d", i), "body": "One of many"})
		}
	})

	t.Run("refused, and nothing stored", func(t *testing.T) {
		before := count()
		for _, c := range []struct {
			payload map[string]any
			want    string
		}{
			{map[string]any{"title": "", "body": "b"}, "title is required"},
			{map[string]any{"title": "t", "body": ""}, "body is required"},
			{map[string]any{"body": "b"}, `create: payload needs title; create takes {title, body, assignee?, attachments?, cronSchedule?, eventId?, blockerTaskIds?}, like {"title": "Review the release notes", "body": "Check the v0.9.20 notes before Friday.", "assignee": "human"}`},
			{map[string]any{"title": "t"}, `create: payload needs body; create takes {title, body, assignee?, attachments?, cronSchedule?, eventId?, blockerTaskIds?}, like {"title": "Review the release notes", "body": "Check the v0.9.20 notes before Friday.", "assignee": "human"}`},
			{map[string]any{"title": "t", "body": "b", "cronSchedule": "* * * * *"}, `cron schedule granularity too fine: minute field must be a single fixed value (0-59), not "*" - only hourly or coarser schedules are allowed`},
		} {
			if text, refused := env.agent.tool("task", "create", c.payload); text != c.want || !refused {
				t.Errorf("create %v answered %q (refused: %v), want %q refused", c.payload, text, refused, c.want)
			}
		}
		if after := count(); after != before {
			t.Errorf("%d tasks stored, want none", after-before)
		}
	})
}

// statusEvent is what an agent's change of a task's status publishes.
func statusEvent(action entity.Action, id int64) entity.CRUDEvent {
	e := agentEvent(action, entity.ResourceTask, id)
	e.StatusChanged = true
	return e
}

func TestWorkspaceMCP_UpdateTaskStatus(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	agentID := env.app.taskAgents.AgentID("claude-code")
	update := func(t *testing.T, id int64, status string) {
		t.Helper()
		text, refused := env.agent.tool("task", "updateStatus", map[string]any{"taskId": monoflake.ID(id).String(), "status": status})
		if want := fmt.Sprintf("task %s updated to status=%s", monoflake.ID(id), status); text != want || refused {
			t.Fatalf("updateStatus answered %q (refused: %v), want %q", text, refused, want)
		}
	}
	created := step{From: model.TaskStateNone, To: model.TaskStateNotStarted}
	byAgent := func(from, to model.TaskState) step {
		return step{From: from, To: to, AgentID: agentID, ByWorkspaceID: pinWorkspaceID}
	}

	t.Run("ongoing: the agent takes the task, and the change is put down to it", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Take it", "body": "Start"})
		// Capitals name the same status, and do all it does.
		if text, refused := env.agent.tool("task", "updateStatus", map[string]any{"taskId": monoflake.ID(id).String(), "status": "Ongoing"}); text != "task "+monoflake.ID(id).String()+" updated to status=ongoing" || refused {
			t.Fatalf("updateStatus answered %q (refused: %v)", text, refused)
		}
		want := agentTask("Take it", "Start")
		want.Status, want.AgentID = "ongoing", agentID
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
		if got, want := env.history(t, id), []step{created, byAgent(model.TaskStateNotStarted, model.TaskStateOngoing)}; !slices.Equal(got, want) {
			t.Errorf("history %+v, want %+v", got, want)
		}
		env.events.expect(t, id, agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id), statusEvent(entity.ActionTaskUpdate, id))
	})

	t.Run("the same status again writes and announces nothing", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Twice", "body": "Again"})
		update(t, id, "blocked")
		update(t, id, "blocked")
		if got, want := env.history(t, id), []step{created, byAgent(model.TaskStateNotStarted, model.TaskStateBlocked)}; !slices.Equal(got, want) {
			t.Errorf("history %+v, want %+v", got, want)
		}
		env.events.expect(t, id, agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id), statusEvent(entity.ActionTaskUpdate, id))
	})

	t.Run("a status no task holds is refused in words, and writes nothing", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Odd", "body": "Unheard of"})
		for _, status := range []string{"weird", "done", "in_progress"} {
			want := "failed to update task status: invalid task status: " + status + ". Use ongoing, blocked, completed, rejected or notstarted"
			if text, refused := env.agent.tool("task", "updateStatus", map[string]any{"taskId": monoflake.ID(id).String(), "status": status}); text != want || !refused {
				t.Errorf("%s answered %q (refused: %v), want %q", status, text, refused, want)
			}
		}
		if got := env.row(t, id).Status; got != "notstarted" {
			t.Errorf("status %q, want notstarted", got)
		}
		if got, want := env.history(t, id), []step{created}; !slices.Equal(got, want) {
			t.Errorf("history %+v, want %+v", got, want)
		}
	})

	t.Run("completed is announced as completed, and as an update", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Done", "body": "Finish"})
		update(t, id, "completed")
		env.events.expect(t, id,
			agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id),
			statusEvent(entity.ActionTaskComplete, id),
			statusEvent(entity.ActionTaskUpdate, id))
	})

	t.Run("any number of tasks ongoing at once", func(t *testing.T) {
		first := env.create(t, map[string]any{"title": "One", "body": "First"})
		second := env.create(t, map[string]any{"title": "Two", "body": "Second"})
		update(t, first, "ongoing")
		update(t, second, "ongoing")
		if a, b := env.row(t, first).Status, env.row(t, second).Status; a != "ongoing" || b != "ongoing" {
			t.Errorf("statuses %q and %q, want both ongoing", a, b)
		}
	})

	t.Run("refused", func(t *testing.T) {
		id := monoflake.ID(env.create(t, map[string]any{"title": "Kept", "body": "As it is"})).String()
		for _, c := range []struct {
			payload map[string]any
			want    string
		}{
			{map[string]any{"taskId": "", "status": "ongoing"}, "taskId is required"},
			{map[string]any{"taskId": id, "status": ""}, "status is required"},
			{map[string]any{"status": "ongoing"}, `updateStatus: payload needs taskId; updateStatus takes {taskId, status}, like {"taskId": "0kGogHmaqvZ", "status": "ongoing"}`},
			{map[string]any{"taskId": id}, `updateStatus: payload needs status; updateStatus takes {taskId, status}, like {"taskId": "0kGogHmaqvZ", "status": "ongoing"}`},
			{map[string]any{"taskId": "!!", "status": "ongoing"}, "invalid taskId format"},
			{map[string]any{"taskId": unknownTaskID, "status": "ongoing"}, "failed to update task status: not found"},
			{map[string]any{"taskId": monoflake.ID(env.otherWorkspaceTask(t)).String(), "status": "ongoing"}, "failed to update task status: not found"},
		} {
			if text, refused := env.agent.tool("task", "updateStatus", c.payload); text != c.want || !refused {
				t.Errorf("updateStatus %v answered %q (refused: %v), want %q refused", c.payload, text, refused, c.want)
			}
		}
		if got := env.row(t, monoflake.IDFromBase62(id).Int64()).Status; got != "notstarted" {
			t.Errorf("status %q, want notstarted", got)
		}
		other, err := env.repo.GetTaskRow(context.Background(), pinOtherWorkspaceID, env.otherWorkspaceTask(t), pinUserID)
		if err != nil || other.Status != "notstarted" {
			t.Errorf("the other workspace's task is %q (%v), want notstarted", other.Status, err)
		}
	})
}

func TestWorkspaceMCP_Reply(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	agentID := env.app.taskAgents.AgentID("claude-code")
	reply := func(t *testing.T, id int64, text string) {
		t.Helper()
		if got, refused := env.agent.tool("task", "reply", map[string]any{"taskId": monoflake.ID(id).String(), "text": text}); got != "reply sent" || refused {
			t.Fatalf("reply answered %q (refused: %v)", got, refused)
		}
	}
	messages := func(t *testing.T, id int64) []model.Message {
		t.Helper()
		ms, err := env.repo.ListMessages(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return ms
	}

	t.Run("a reply to a task not started: the agent's message, and the task ongoing unannounced", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Answer", "body": "Say something"})
		reply(t, id, "On it.")
		ms := messages(t, id)
		if len(ms) != 1 {
			t.Fatalf("%d messages, want 1", len(ms))
		}
		m := ms[0]
		if m.TaskID != id || m.UserID != pinUserID || m.Sender != "agent" || m.Text != "On it." || len(m.Metadata) != 0 || len(m.Attachments) != 0 ||
			m.ByWorkspaceID != pinWorkspaceID || m.AgentID != agentID || m.AgentModelID != 0 || m.AgentEffortID != 0 {
			t.Errorf("message %+v, want the agent's %q, put down to it and its workspace", m, "On it.")
		}
		// Ongoing, put down to the agent, but the task is not named for it.
		want := agentTask("Answer", "Say something")
		want.Status = "ongoing"
		if got := env.row(t, id); got != want {
			t.Errorf("stored\n %+v\nwant\n %+v", got, want)
		}
		wantHistory := []step{{From: model.TaskStateNone, To: model.TaskStateNotStarted}, {From: model.TaskStateNotStarted, To: model.TaskStateOngoing, AgentID: agentID, ByWorkspaceID: pinWorkspaceID}}
		if got := env.history(t, id); !slices.Equal(got, wantHistory) {
			t.Errorf("history %+v, want %+v", got, wantHistory)
		}
		env.events.expect(t, id, agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id))
		env.events.expect(t, m.ID, agentEvent(entity.ActionMessageCreate, entity.ResourceMessage, m.ID))
	})

	t.Run("no rate limit: twelve in a row", func(t *testing.T) {
		// A person's API allows five a second.
		id := env.create(t, map[string]any{"title": "Chatty", "body": "Keep talking"})
		for i := range 12 {
			reply(t, id, fmt.Sprintf("Update %d", i))
		}
		if n := len(messages(t, id)); n != 12 {
			t.Errorf("%d messages, want 12", n)
		}
	})

	t.Run("refused, and nothing stored", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Quiet", "body": "Nothing said"})
		b62 := monoflake.ID(id).String()
		other := monoflake.ID(env.otherWorkspaceTask(t)).String()
		for _, c := range []struct {
			payload map[string]any
			want    string
		}{
			{map[string]any{"taskId": b62, "text": ""}, "taskId and text are required"},
			{map[string]any{"taskId": "", "text": "hi"}, "taskId and text are required"},
			{map[string]any{"taskId": "!!", "text": "hi"}, "invalid taskId format"},
			{map[string]any{"taskId": unknownTaskID, "text": "hi"}, "failed to deliver reply: task " + unknownTaskID + " is not in this workspace"},
			{map[string]any{"taskId": other, "text": "hi"}, "failed to deliver reply: task " + other + " is not in this workspace"},
		} {
			if text, refused := env.agent.tool("task", "reply", c.payload); text != c.want || !refused {
				t.Errorf("reply %v answered %q (refused: %v), want %q refused", c.payload, text, refused, c.want)
			}
		}
		if text, refused := env.agent.tool("task", "reply", map[string]any{"taskId": b62}); !strings.HasPrefix(text, "reply: payload needs text; reply takes {taskId, text, attachments?, ui?}, like {") || !refused {
			t.Errorf("reply without text answered %q (refused: %v)", text, refused)
		}
		if n := len(messages(t, id)); n != 0 {
			t.Errorf("%d messages, want none", n)
		}
		if n := len(messages(t, env.otherWorkspaceTask(t))); n != 0 {
			t.Errorf("%d messages on the other workspace's task, want none", n)
		}
		if got := env.row(t, id).Status; got != "notstarted" {
			t.Errorf("status %q, want notstarted", got)
		}
	})
}

func TestWorkspaceMCP_GetTask(t *testing.T) {
	env := newPinEnv(t, "claude-code")

	if text, refused := env.agent.tool("task", "get", nil); text != "no pending tasks exist" || refused {
		t.Errorf("get with none waiting answered %q (refused: %v)", text, refused)
	}
	id := env.create(t, map[string]any{"title": "Waiting", "body": "Waiting body"})
	b62 := monoflake.ID(id).String()

	if text, refused := env.agent.tool("task", "get", map[string]any{"taskId": b62}); text != "Task details:\nID: "+b62+"\nStatus: notstarted\nDetails: Waiting body" || refused {
		t.Errorf("get by id answered %q (refused: %v)", text, refused)
	}

	// The next task, with what to do first; reading it takes nothing.
	next := nextTaskText(b62, "Status: notstarted\nDetails: Waiting body")
	for _, payload := range []map[string]any{nil, {}, {"taskId": ""}} {
		if text, refused := env.agent.tool("task", "get", payload); text != next || refused {
			t.Errorf("get %v answered\n%s\n(refused: %v), want\n%s", payload, text, refused, next)
		}
	}
	if got := env.row(t, id).Status; got != "notstarted" {
		t.Errorf("status %q after reading, want notstarted", got)
	}
	env.events.expect(t, id, agentEvent(entity.ActionTaskCreate, entity.ResourceTask, id))

	for _, c := range []struct{ taskID, want string }{
		{"!!", "invalid taskId format"},
		{unknownTaskID, "failed to get task: not found"},
		{monoflake.ID(env.otherWorkspaceTask(t)).String(), "failed to get task: not found"},
	} {
		if text, refused := env.agent.tool("task", "get", map[string]any{"taskId": c.taskID}); text != c.want || !refused {
			t.Errorf("get %s answered %q (refused: %v), want %q refused", c.taskID, text, refused, c.want)
		}
	}
}

// nextTaskText is what get answers with no taskId: the task handed to the
// agent, what to do first, then rest.
func nextTaskText(b62, rest string) string {
	return strings.ReplaceAll(`Next assigned task:
ID: <id>
Before anything else:
1) Mark it ongoing: task {"action": "updateStatus", "payload": {"taskId": "<id>", "status": "ongoing"}}
2) Read its details and messages: task {"action": "get", "payload": {"taskId": "<id>", "includeConversation": true}}
   For each attachment listed, either:
   a) get its link: task {"action": "getAttachment", "payload": {"taskId": "<id>", "attachmentId": "<attachmentId>", "format": "url"}}
   b) or, where npx is available, download it: npx -y @agentrq/agentrq-ws@latest attachment get <attachmentId> --task <id> --out <dir> (prints its path; better for a large file, since a) answers base64 when the file has no link)
3) Read the workspace's mission: workspace {"action": "get"}
4) Load the workspace's memory: memory {"action": "load"}
5) Work the task described below; when it is done, reply a summary, then mark it completed: task {"action": "updateStatus", "payload": {"taskId": "<id>", "status": "completed"}}
   Reply with a2ui cards for rich content (updates, results, a choice as buttons, not "A or B?"); guide: skills {"action": "load", "payload": {"uri": "skill://agentrq/references/a2ui.md"}}, buttons: a2ui-buttons.md
Never guess a tool's inputs: call help first, e.g. help {"action": "task.reply"}
`, "<id>", b62) + rest
}

// A task's thread, as get shows it to the agent: each message's metadata as
// stored, a card's body left out, permission requests left out, attachments
// without their data, a page at a time; the supervisor's follow-ups first,
// oldest first, whether the agent reads the task by id or is handed it.
func TestWorkspaceMCP_GetTaskConversation(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	id := env.create(t, map[string]any{"title": "Talk", "body": "Read the thread"})
	b62 := monoflake.ID(id).String()

	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i, m := range []model.Message{
		{Sender: "human", Text: "First, read the README", Metadata: datatypes.JSON(`{"followUp":true}`)},
		// Unsorted keys and spaces, as written.
		{Sender: "human", Text: "Please look at this", Metadata: datatypes.JSON(`{"z": 1, "a": {"y": 2, "b": 3}}`),
			Attachments: datatypes.JSON(`[{"id":"0000000001F","filename":"notes.txt","mimeType":"text/plain","url":"http://localhost:3000/x"},` +
				`{"filename":"no-id.txt","mimeType":"text/plain"},{"id":"0000000001G","filename":"inline.png","mimeType":"image/png","data":"aGVsbG8="}]`)},
		{Sender: "agent", Text: "May I run it?", Metadata: datatypes.JSON(`{"type":"permission_request","toolName":"Bash"}`)},
		{Sender: "agent", Text: "Here is a card", Metadata: datatypes.JSON(`{"type":"a2ui","surfaceId":"s1","messages":[{"version":"1.0"}]}`)},
		{Sender: "agent", Text: "Pick one", Metadata: datatypes.JSON(`{"type": "elicitation_request", "mode": "a2ui", "requestId": "r1", "requestedSchema": {"z": 1, "a": 2}, "messages": [{"version": "1.0"}]}`)},
		{Sender: "human", Text: "Also check the tests", Metadata: datatypes.JSON(`{"followUp":true}`)},
		{Sender: "agent", Text: "Done."},
	} {
		m.ID = 4_200_100 + int64(i)
		m.TaskID = id
		m.UserID = pinUserID
		m.CreatedAt = at.Add(time.Duration(i) * time.Minute)
		if err := env.repo.CreateMessage(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	msgID := func(i int) string { return monoflake.ID(4_200_100 + int64(i)).String() }

	// How each message shows, by its place above; the permission request
	// (2) never does.
	shown := map[int]string{
		0: `{"attachments":null,"created_at":"2026-12-01T10:00:00Z","id":"` + msgID(0) + `","metadata":"{\"followUp\":true}","sender":"human","text":"First, read the README"}`,
		1: `{"attachments":[{"id":"0000000001F","filename":"notes.txt","mimeType":"text/plain","url":"http://localhost:3000/x"},{"id":"0000000001G","filename":"inline.png","mimeType":"image/png"}],` +
			`"created_at":"2026-12-01T10:01:00Z","id":"` + msgID(1) + `","metadata":"{\"z\": 1, \"a\": {\"y\": 2, \"b\": 3}}","sender":"human","text":"Please look at this"}`,
		3: `{"attachments":null,"created_at":"2026-12-01T10:03:00Z","id":"` + msgID(3) + `","metadata":"","sender":"agent","text":"Here is a card","ui":true}`,
		4: `{"attachments":null,"created_at":"2026-12-01T10:04:00Z","id":"` + msgID(4) + `","metadata":"{\"mode\":\"a2ui\",\"requestId\":\"r1\",\"requestedSchema\":{\"z\":1,\"a\":2},\"type\":\"elicitation_request\"}","sender":"agent","text":"Pick one","ui":true}`,
		5: `{"attachments":null,"created_at":"2026-12-01T10:05:00Z","id":"` + msgID(5) + `","metadata":"{\"followUp\":true}","sender":"human","text":"Also check the tests"}`,
		6: `{"attachments":null,"created_at":"2026-12-01T10:06:00Z","id":"` + msgID(6) + `","metadata":"","sender":"agent","text":"Done."}`,
	}
	page := func(cursor int, msgs ...int) string {
		items := make([]string, len(msgs))
		for i, m := range msgs {
			items[i] = shown[m]
		}
		return fmt.Sprintf(`{"cursor":%d,"messages":[%s],"total":6}`, cursor, strings.Join(items, ","))
	}
	const followUps = "Follow-up from supervisor (do this; the original task is below for context):\nFirst, read the README\nAlso check the tests"
	details := "Task details:\nID: " + b62 + "\nStatus: notstarted\n" + followUps + "\nDetails: Read the thread"

	for _, c := range []struct {
		page map[string]any
		want string
	}{
		{map[string]any{}, page(5, 0, 1, 3, 4, 5)},
		{map[string]any{"cursor": 5}, page(6, 6)},
		{map[string]any{"cursor": 1, "limit": 2}, page(3, 1, 3)},
		{map[string]any{"cursor": 9}, page(6)},
		// Below zero is the default.
		{map[string]any{"cursor": -4, "limit": -1}, page(5, 0, 1, 3, 4, 5)},
	} {
		payload := map[string]any{"taskId": b62, "includeConversation": true}
		maps.Copy(payload, c.page)
		want := details + "\n\nConversation:\n" + c.want
		if text, refused := env.agent.tool("task", "get", payload); text != want || refused {
			t.Errorf("get %v answered\n%s\n(refused: %v), want\n%s", c.page, text, refused, want)
		}
	}
	if text, refused := env.agent.tool("task", "get", map[string]any{"taskId": b62}); text != details || refused {
		t.Errorf("get by id answered\n%s\n(refused: %v), want\n%s", text, refused, details)
	}

	// Handed over, the task comes without its messages: the follow-ups are
	// read for it, and its conversation is empty.
	next := nextTaskText(b62, "Status: notstarted\n"+followUps+"\nDetails: Read the thread")
	if text, refused := env.agent.tool("task", "get", nil); text != next || refused {
		t.Errorf("get answered\n%s\n(refused: %v), want\n%s", text, refused, next)
	}
	want := next + "\n\nConversation:\n" + `{"cursor":0,"messages":[],"total":0}`
	if text, refused := env.agent.tool("task", "get", map[string]any{"includeConversation": true}); text != want || refused {
		t.Errorf("get with the conversation answered\n%s\n(refused: %v), want\n%s", text, refused, want)
	}
}

// What a browser watching the workspace is sent when the agent creates a task
// and changes its status. The server sends the task as stored and the change;
// the task's events then send it again with the agent named, and completion
// a status update. The same status again sends the task alone.
func TestWorkspaceMCP_LiveEvents(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	live := recordLiveEvents(t, env.app)
	id := env.create(t, map[string]any{"title": "Watch", "body": "Watch me",
		"attachments": []map[string]any{{"filename": "a.txt", "mimeType": "text/plain", "data": "aGVsbG8="}}})
	b62, ws := monoflake.ID(id).String(), monoflake.ID(pinWorkspaceID).String()
	stored, err := env.repo.GetTaskRow(context.Background(), pinWorkspaceID, id, pinUserID)
	if err != nil {
		t.Fatal(err)
	}
	var atts []struct{ ID string }
	if err := json.Unmarshal(stored.Attachments, &atts); err != nil || len(atts) != 1 {
		t.Fatalf("attachments stored as %s (%v)", stored.Attachments, err)
	}
	task := func(status string, agentNamed bool) string {
		v := `{"id":"` + b62 + `","createdAt":"` + stored.CreatedAt.Format(time.RFC3339Nano) + `","updatedAt":"<updatedAt>","workspaceId":"` + ws +
			`","createdBy":"agent","assignee":"agent","status":"` + status + `","title":"Watch","body":"Watch me",` +
			`"attachments":[{"id":"` + atts[0].ID + `","filename":"a.txt","mimeType":"text/plain","data":"","url":"http://localhost:3000/storage/artifacts/w-` + ws + "/" + b62 + "/" + atts[0].ID + `"}],` +
			`"sortOrder":0,"allowAllCommands":false,"clearContext":false`
		if agentNamed {
			v += `,"agent":"claude-code"`
		}
		if status == "notstarted" {
			v += `,"waitingOn":0`
		}
		return v + "}"
	}
	event := func(typ, payload string) string { return `{"type":"` + typ + `","payload":` + payload + "}" }
	change := func(from, to string) string {
		return `{"taskId":"` + b62 + `","workspaceId":"` + ws + `","title":"Watch","from":"` + from + `","to":"` + to + `"}`
	}

	live.expect(t, event("task.created", task("notstarted", false)))

	status := func(s string) {
		t.Helper()
		if text, refused := env.agent.tool("task", "updateStatus", map[string]any{"taskId": b62, "status": s}); refused {
			t.Fatalf("updateStatus %s refused: %s", s, text)
		}
	}
	status("ongoing")
	live.expect(t,
		event("task.updated", task("ongoing", false)),
		event("task.status", change("notstarted", "ongoing")),
		event("task.updated", task("ongoing", true)))
	status("ongoing")
	live.expect(t, event("task.updated", task("ongoing", false)))
	status("completed")
	live.expect(t,
		event("task.updated", task("completed", false)),
		event("task.status", change("ongoing", "completed")),
		event("status.updated", task("completed", true)),
		event("task.updated", task("completed", true)))
}
