// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
)

const (
	taskA = int64(42)
	taskB = int64(55)
)

// taskBoard is a workspace's tasks, stored and listed as the database does as
// far as a session's task depends on it.
type taskBoard struct {
	ps     *WorkspaceServer
	ss     *mcp.ServerSession
	link   verdictLink
	tasks  []entity.Task // in listing order
	asked  []string      // the task each card was posted to
	calls  recordedToolCalls
	create entity.Task // what the workspace gives a task it creates

	started map[int64]time.Time // when each task was set ongoing last
	takenUp map[int64]bool      // by the agent
}

func (b *taskBoard) task(id int64) *entity.Task {
	if i := slices.IndexFunc(b.tasks, func(t entity.Task) bool { return t.ID == id }); i >= 0 {
		return &b.tasks[i]
	}
	return nil
}

// newTaskBoard is a workspace holding tasks, with the agent's session on none.
func newTaskBoard(t *testing.T, tasks ...entity.Task) *taskBoard {
	t.Helper()
	replies := 0
	b := &taskBoard{ps: permissionServer(t, &replies), tasks: tasks, started: map[int64]time.Time{}, takenUp: map[int64]bool{}}
	ps := b.ps
	ps.sessionTasks = map[string]int64{}
	ps.idgen = fixedIDs(t, taskB)
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		if found := b.task(id); found != nil {
			return *found, nil
		}
		return entity.Task{}, entity.ErrNotFound
	}
	ps.listTasks = func(_ context.Context, f ListTasksFilter) ([]entity.Task, error) {
		var out []entity.Task
		for _, s := range f.Status {
			for _, task := range b.tasks {
				if task.Status == s && (f.Assignee == "" || f.Assignee == task.Assignee) {
					out = append(out, task)
				}
			}
		}
		if f.Limit > 0 && len(out) > f.Limit {
			out = out[:f.Limit]
		}
		return out, nil
	}
	ps.getNextTask = func(context.Context, []string) (entity.Task, error) {
		for _, task := range b.tasks {
			if task.Status == "notstarted" && task.Assignee == "agent" {
				return task, nil
			}
		}
		return entity.Task{}, entity.ErrNotFound
	}
	ps.createTask = func(_ context.Context, task entity.Task) (entity.Task, error) {
		task.AllowAllCommands = b.create.AllowAllCommands
		b.tasks = append([]entity.Task{task}, b.tasks...)
		return task, nil
	}
	ps.updateStatus = func(_ context.Context, id int64, status string) (entity.Task, error) {
		on := b.task(id)
		if on.Status != status {
			on.Status, on.UpdatedAt = status, time.Now()
			if status == "ongoing" {
				b.started[id], b.takenUp[id] = on.UpdatedAt, true
			}
		}
		return *on, nil
	}
	ps.tasksInHand = func(_ context.Context, _ []int64, since, asked time.Time) ([]entity.TaskInHand, error) {
		var out []entity.TaskInHand
		for _, task := range b.tasks {
			if task.WorkspaceID == 0 {
				task.WorkspaceID = ps.workspaceID
			}
			if !task.UpdatedAt.Before(since) || task.WorkspaceID == ps.workspaceID && (isOpen(task) || task.Status == "notstarted") {
				out = append(out, entity.TaskInHand{Task: task, TakenUp: b.takenUp[task.ID], StartedSince: b.started[task.ID].After(asked)})
			}
		}
		return out, nil
	}
	ps.reply = func(_ context.Context, chatID, _ string, _ []entity.Attachment, metadata any) (int64, error) {
		if metadata != nil {
			b.asked = append(b.asked, chatID)
			raw, _ := json.Marshal(metadata)
			if on := b.task(monoflake.IDFromBase62(chatID).Int64()); on != nil {
				on.Messages = append(on.Messages, entity.Message{ID: 700, CreatedAt: time.Now(), MetadataJSON: raw})
			}
		}
		return 700, nil
	}
	ps.updateMessageMetadata = func(_ context.Context, taskID, messageID int64, metadata any) error {
		on := b.task(taskID)
		for i, m := range on.Messages {
			if m.ID == messageID {
				card := map[string]any{}
				_ = json.Unmarshal(m.MetadataJSON, &card)
				maps.Copy(card, metadata.(map[string]any))
				on.Messages[i].MetadataJSON, _ = json.Marshal(card)
			}
		}
		return nil
	}
	ps.recordToolCall = func(_ context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
		b.calls.add(tc)
		return tc, nil
	}
	b.ss = namedSession(t, ps, "sess-agent")
	ps.streaming = map[string]int{"sess-agent": 1}
	b.link = verdictLink{fakeLink: &fakeLink{id: "sess-agent"}, delivered: make(chan string, 1)}
	ps.AttachAgentLink(b.link)
	return b
}

func (b *taskBoard) setStatus(t *testing.T, id int64, status string) {
	t.Helper()
	res, _, _ := b.ps.handleUpdateTaskStatus(context.Background(), callOn(b.ss), UpdateTaskStatusParams{TaskID: monoflake.ID(id).String(), Status: status})
	if res.IsError {
		t.Fatalf("updateStatus %s failed: %s", status, toolResultText(res))
	}
}

func (b *taskBoard) replyTo(t *testing.T, id int64) {
	t.Helper()
	res, _, _ := b.ps.handleReply(context.Background(), callOn(b.ss), ReplyParams{TaskID: monoflake.ID(id).String(), Text: "a note"})
	if res.IsError {
		t.Fatalf("reply failed: %s", toolResultText(res))
	}
}

// runCommand sends a permission request as Claude Code does: naming no task.
func (b *taskBoard) runCommand(t *testing.T) {
	t.Helper()
	relayThroughMiddleware(t, b.ps, middlewareRequest(b.ss, agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash"}))
}

// wantAsked is the person asked about the command on id alone, where it is
// recorded as waiting.
func (b *taskBoard) wantAsked(t *testing.T, id int64) {
	t.Helper()
	if want := []string{monoflake.ID(id).String()}; !slices.Equal(b.asked, want) {
		t.Errorf("the person was asked on %v, want %v", b.asked, want)
	}
	b.wantRecorded(t, id, "pending")
}

func (b *taskBoard) wantRecorded(t *testing.T, id int64, status string) {
	t.Helper()
	b.calls.mu.Lock()
	defer b.calls.mu.Unlock()
	if len(b.calls.rows) != 1 || b.calls.rows[0].TaskID != id || b.calls.rows[0].Status != status {
		t.Errorf("recorded %+v, want one %s call on task %d", b.calls.rows, status, id)
	}
}

func agentTask(id int64, status string) entity.Task {
	return entity.Task{ID: id, Status: status, Assignee: "agent"}
}

func humanTask(id int64, status string) entity.Task {
	return entity.Task{ID: id, Status: status, Assignee: "human"}
}

// Creating a task is not working on it: the next command still belongs to the
// task the agent is on, whoever the new one is for.
func TestCreatingATaskLeavesTheSessionOnItsOwn(t *testing.T) {
	for name, params := range map[string]CreateTaskParams{
		"for the human": {Title: "t", Body: "b", Assignee: "human"},
		"for the agent": {Title: "t", Body: "b", Assignee: "agent"},
		"scheduled":     {Title: "t", Body: "b", CronSchedule: "0 9 * * *"},
	} {
		for _, allowA := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				a := agentTask(taskA, "notstarted")
				a.AllowAllCommands = allowA
				b := newTaskBoard(t, a)
				b.create.AllowAllCommands = !allowA
				b.setStatus(t, taskA, "ongoing")

				if res, _, _ := b.ps.handleCreateTask(context.Background(), callOn(b.ss), params); res.IsError {
					t.Fatalf("create failed: %s", toolResultText(res))
				}
				b.runCommand(t)

				if allowA {
					awaitVerdict(t, b.link, "req-1=allow")
					b.wantRecorded(t, taskA, "auto_allowed")
				} else {
					b.wantAsked(t, taskA)
				}
				if b.ps.held(taskB) {
					t.Error("the new task counts as held by the agent that only created it")
				}
			})
		}
	}
}

// With no task of its own yet, a session that creates one gets the ongoing task.
func TestCreatingATaskOnAFreshSessionFallsBackToTheOngoingTask(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	b.create.AllowAllCommands = true
	if res, _, _ := b.ps.handleCreateTask(context.Background(), callOn(b.ss), CreateTaskParams{Title: "t", Body: "b"}); res.IsError {
		t.Fatalf("create failed: %s", toolResultText(res))
	}
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// Only taking a task up moves the session: closing or blocking another does not.
func TestClosingAnotherTaskLeavesTheSessionOnItsOwn(t *testing.T) {
	for _, status := range []string{"completed", "rejected", "blocked", "notstarted"} {
		t.Run(status, func(t *testing.T) {
			other := agentTask(taskB, "ongoing")
			other.AllowAllCommands = true
			b := newTaskBoard(t, other, agentTask(taskA, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			b.setStatus(t, taskB, status)
			b.runCommand(t)
			b.wantAsked(t, taskA)
		})
	}
}

// An agent that finishes its own task still has it for what it runs next, also
// when it reconnected in between and its session was on none.
func TestClosingTheSessionsOwnTaskKeepsIt(t *testing.T) {
	for _, reconnected := range []bool{false, true} {
		b := newTaskBoard(t, agentTask(taskA, "notstarted"))
		b.setStatus(t, taskA, "ongoing")
		if reconnected {
			b.ps.sessionTasks = map[string]int64{}
		}
		b.setStatus(t, taskA, "completed")
		b.runCommand(t)
		b.wantAsked(t, taskA)
	}
}

// Closing a task gives a fresh session that one, unless it is the human's.
func TestClosingATaskOnAFreshSession(t *testing.T) {
	t.Run("the human's", func(t *testing.T) {
		b := newTaskBoard(t, humanTask(taskB, "ongoing"))
		b.setStatus(t, taskB, "completed")
		if id, ok := sessionTask(b.ps, "sess-agent"); ok {
			t.Errorf("the session is on %d, want none", id)
		}
	})
	// Which of the two it was on is not known: the one it named is asked on.
	t.Run("while another is ongoing", func(t *testing.T) {
		other := agentTask(taskB, "ongoing")
		other.AllowAllCommands = true
		b := newTaskBoard(t, other, agentTask(taskA, "ongoing"))
		b.setStatus(t, taskA, "completed")
		b.runCommand(t)
		b.wantAsked(t, taskA)
	})
}

// A reply moves the session to another task the agent has open, and to no
// other: a note on the human's task, or on a closed one, is not work on it.
func TestAReplyMovesTheSessionOnlyToAnOpenAgentTask(t *testing.T) {
	for _, tc := range []struct {
		name string
		to   entity.Task
		want int64
	}{
		{"the agent's, ongoing", agentTask(taskB, "ongoing"), taskB},
		{"the agent's, blocked", agentTask(taskB, "blocked"), taskB},
		{"the agent's, completed", agentTask(taskB, "completed"), taskA},
		{"the agent's, scheduled", agentTask(taskB, "cron"), taskA},
		{"the human's, not started", humanTask(taskB, "notstarted"), taskA},
		{"the human's, ongoing", humanTask(taskB, "ongoing"), taskA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTaskBoard(t, tc.to, agentTask(taskA, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			b.replyTo(t, taskB)
			b.runCommand(t)
			b.wantAsked(t, tc.want)
		})
	}
}

// Asking for the next task takes it up only with nothing ongoing: until then the
// agent is still on the one it has. A blocked one is parked.
func TestGettingTheNextTaskTakesItUpOnlyWithNothingOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string // task A's status once the agent has it
		want  int64
	}{
		{"while on an ongoing task", "ongoing", taskA},
		{"while on a blocked task", "blocked", taskB},
		{"after completing one", "completed", taskB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTaskBoard(t, agentTask(taskB, "notstarted"), agentTask(taskA, "ongoing"))
			b.setStatus(t, taskA, "ongoing")
			b.setStatus(t, taskA, tc.first)
			if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
				t.Fatalf("get failed: %s", toolResultText(res))
			}
			b.runCommand(t)
			b.wantAsked(t, tc.want)
		})
	}
}

// The task a session with none of its own falls back to is the agent's, never
// the human's, however recent.
func TestTheFallbackIsNeverTheHumansTask(t *testing.T) {
	mine, theirs := agentTask(taskA, "blocked"), humanTask(taskB, "ongoing")
	theirs.AllowAllCommands = true
	b := newTaskBoard(t, theirs, mine)
	b.runCommand(t)
	b.wantAsked(t, taskA)

	b = newTaskBoard(t, theirs)
	b.runCommand(t)
	if len(b.asked) != 0 || b.calls.len() != 0 {
		t.Errorf("asked on %v with %d calls recorded, want neither with only the human's task ongoing", b.asked, b.calls.len())
	}
}

// A workspace that cannot be read gives a session no task, rather than a guess.
func TestTheFallbackWithAWorkspaceThatCannotBeRead(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	b.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, errNotTheRealThing }
	b.runCommand(t)
	if id, ok := sessionTask(b.ps, "sess-agent"); ok || len(b.asked) != 0 {
		t.Errorf("on task %d and asked on %v, want neither", id, b.asked)
	}
}

// A task looked up for a session never replaces one taken up meanwhile, and a
// caller with no session is remembered under no key.
func TestALookedUpTaskNeverReplacesOneTakenUp(t *testing.T) {
	b := newTaskBoard(t)
	putOn(b.ps, "sess-agent", taskA)
	b.ps.moveSession("sess-agent", sessionPlace{}, taskB)
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
	b.ps.takeUp(nil, entity.Task{ID: taskA})
	b.ps.moveSession("", sessionPlace{}, taskA)
	if id, ok := sessionTask(b.ps, ""); ok {
		t.Errorf("task %d is kept under the empty key", id)
	}
}

// With several agents attached, a session falls back to its own agent's task,
// then to one whose agent has gone, never to one another agent here is on.
func TestTheFallbackIsNeverAnotherAttachedAgentsTask(t *testing.T) {
	store := &fakeSessions{}
	named := func(id int64, agent string) entity.Task {
		task := agentTask(id, "ongoing")
		task.ChosenAgentID = store.AgentID(agent)
		return task
	}
	for _, tc := range []struct {
		name  string
		tasks []entity.Task
		want  int64 // 0 for none
	}{
		{"its own after another's", []entity.Task{named(taskB, "codex"), named(taskA, "claude-code")}, taskA},
		{"its own before a gone agent's", []entity.Task{named(taskB, "gemini"), named(taskA, "claude-code")}, taskA},
		{"a gone agent's", []entity.Task{named(taskB, "codex"), named(taskA, "gemini")}, taskA},
		{"only another's", []entity.Task{named(taskB, "codex")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTaskBoard(t, tc.tasks...)
			b.ps.SetAgentSessions(store)
			b.ps.agentIdentities = map[string]agentlink.ClientInfo{"acp1:x": {Agent: "codex", Name: "codex"}}
			b.ps.AttachAgentLink(&fakeLink{id: "acp1:x"})

			got, _ := b.ps.resolveTaskID(context.Background(), "sess-agent", "")
			if got != tc.want {
				t.Errorf("resolved task %d, want %d", got, tc.want)
			}
		})
	}
}

// A fresh session with nothing open takes up the task it is handed.
func TestGettingTheNextTaskOnAFreshSession(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskB, "notstarted"))
	if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
		t.Fatalf("get failed: %s", toolResultText(res))
	}
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// The agent behind a session is its client's own name, and nobody's for a
// session that is gone.
func TestSessionClient(t *testing.T) {
	b := newTaskBoard(t)
	if got := b.ps.sessionClient("sess-agent"); got == nil || got.Name != "claude-code" {
		t.Errorf("the session's agent is %+v, want claude-code", got)
	}
	b.ps.streaming["sess-gone"] = 1
	if got := b.ps.sessionClient("sess-gone"); got != nil {
		t.Errorf("a session that is gone has the agent %+v, want none", got)
	}
}

// On a fresh session, an old blocked task is no sign the agent is on it: the
// one it just closed, replied in or was handed is nearer.
func TestAFreshSessionPrefersTheTaskItNamesOverAnOldBlockedOne(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    string // task A's status
		act  func(*testing.T, *taskBoard)
	}{
		{"closing it", "ongoing", func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "completed") }},
		{"replying in it once closed", "completed", func(t *testing.T, b *taskBoard) { b.replyTo(t, taskA) }},
		{"being handed it", "notstarted", func(t *testing.T, b *taskBoard) {
			if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
				t.Fatalf("get failed: %s", toolResultText(res))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := agentTask(taskB, "blocked")
			old.AllowAllCommands = true
			b := newTaskBoard(t, old, agentTask(taskA, tc.a))
			tc.act(t, b)
			b.runCommand(t)
			b.wantAsked(t, taskA)
		})
	}
}

// A reply in a closed task still gives a fresh session a task when nothing is
// open, or its next request would reach nobody.
func TestAReplyInAClosedTaskOnAFreshSession(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "completed"))
	b.replyTo(t, taskA)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A task handed to another agent here is no longer the session's, so the next
// one it is handed is.
func TestGettingTheNextTaskAfterAHandOff(t *testing.T) {
	store := &fakeSessions{}
	b := newTaskBoard(t, agentTask(taskB, "notstarted"), agentTask(taskA, "ongoing"))
	b.ps.SetAgentSessions(store)
	b.ps.agentIdentities = map[string]agentlink.ClientInfo{"acp1:x": {Agent: "codex", Name: "codex"}}
	b.ps.AttachAgentLink(&fakeLink{id: "acp1:x"})
	putOn(b.ps, "sess-agent", taskA)
	b.task(taskA).ChosenAgentID = store.AgentID("codex")

	if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
		t.Fatalf("get failed: %s", toolResultText(res))
	}
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskB {
		t.Errorf("the session is on %d, want %d", id, taskB)
	}
}

// boardBesideCodex is a board whose session is Claude Code's, with an attached
// Codex beside it.
func boardBesideCodex(t *testing.T, tasks ...entity.Task) *taskBoard {
	t.Helper()
	b := newTaskBoard(t, tasks...)
	b.ps.SetAgentSessions(&fakeSessions{})
	b.ps.agentIdentities = map[string]agentlink.ClientInfo{"acp1:x": {Agent: "codex", Name: "Codex CLI"}}
	b.ps.AttachAgentLink(&fakeLink{id: "acp1:x", token: "codex-token"})
	return b
}

func namedTask(id int64, status, agent string) entity.Task {
	task := agentTask(id, status)
	task.ChosenAgentID = (&fakeSessions{}).AgentID(agent)
	return task
}

// A note on a task another attached agent is on is not work on it, on a
// session with a task or without.
func TestAReplyInAnotherAgentsTaskLeavesTheSession(t *testing.T) {
	for _, mapped := range []bool{true, false} {
		b := boardBesideCodex(t, namedTask(taskB, "ongoing", "codex"), namedTask(taskA, "ongoing", "claude-code"))
		if mapped {
			putOn(b.ps, "sess-agent", taskA)
		}
		b.replyTo(t, taskB)
		b.runCommand(t)
		b.wantAsked(t, taskA)
	}
}

// Nor does closing it put a session on it.
func TestClosingAnotherAgentsTaskLeavesTheSession(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskB, "ongoing", "codex"))
	b.setStatus(t, taskB, "completed")
	if id, ok := sessionTask(b.ps, "sess-agent"); ok {
		t.Errorf("the session is on %d, want none", id)
	}
}

// An old blocked task a request once fell back to is not one the session took
// up: the next task it is handed is.
func TestAGuessedBlockedTaskIsNotTheSessions(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskB, "blocked"), agentTask(taskA, "notstarted"))
	if id, ok := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); !ok || id != taskB {
		t.Fatalf("resolved %d (%v), want the blocked task %d", id, ok, taskB)
	}
	if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
		t.Fatalf("get failed: %s", toolResultText(res))
	}
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// The MCP session a native agent opens for its tools is that agent's, whatever
// its client calls itself.
func TestALinksOwnMCPSessionFindsItsTask(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskA, "ongoing", "codex"))
	b.ps.streamTokens = map[string]string{"sess-agent": "codex-token"}
	if id, ok := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); !ok || id != taskA {
		t.Errorf("resolved %d (%v), want Codex's own task %d", id, ok, taskA)
	}
}

// A task naming the session's agent comes before one naming none, which may be
// another's.
func TestTheFallbackPrefersATaskNamingTheAgent(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskB, "ongoing"), namedTask(taskA, "ongoing", "claude-code"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A task closed without ever being started is still the last the agent had.
func TestClosingANotStartedTaskOnAFreshSession(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "notstarted"))
	b.setStatus(t, taskA, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// Once its own task is closed, a session follows the next one it closes or
// blocks.
func TestASessionLeavesAClosedTaskForTheNextItCloses(t *testing.T) {
	for _, status := range []string{"completed", "blocked"} {
		finished := agentTask(taskB, "completed")
		finished.AllowAllCommands = true
		b := newTaskBoard(t, finished, agentTask(taskA, "ongoing"))
		putOn(b.ps, "sess-agent", taskB)
		b.setStatus(t, taskA, status)
		b.runCommand(t)
		b.wantAsked(t, taskA)
	}
}

// A reply whose task cannot be read back leaves the session where it is.
func TestAReplyInATaskThatCannotBeRead(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	putOn(b.ps, "sess-agent", taskA)
	b.replyTo(t, taskB)
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
}

// What an agent runs right after closing its task is still that task's, not one
// it left ongoing some time ago.
func TestClosingATaskKeepsTheSessionOffAnOldOngoingOne(t *testing.T) {
	old := agentTask(taskB, "ongoing")
	old.AllowAllCommands = true
	b := newTaskBoard(t, old, agentTask(taskA, "ongoing"))
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskA, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A task looked up for a session is not remembered as its own: the one it
// closes next is what it was on.
func TestALookedUpTaskIsNotRemembered(t *testing.T) {
	old := agentTask(taskB, "ongoing")
	old.AllowAllCommands = true
	b := newTaskBoard(t, old, agentTask(taskA, "ongoing"))
	if id, ok := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); !ok || id != taskB {
		t.Fatalf("resolved %d (%v), want the first ongoing task %d", id, ok, taskB)
	}
	b.setStatus(t, taskA, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A task taken up while a reply was being looked up is not undone by it.
func TestAReplyNeverUndoesATaskTakenUpMeanwhile(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "notstarted"), agentTask(taskB, "ongoing"))
	read, posted := b.ps.getTask, false
	b.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if posted {
			putOn(b.ps, "sess-agent", taskA)
		}
		return read(ctx, id)
	}
	b.ps.reply = func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
		posted = true
		return 700, nil
	}
	b.replyTo(t, taskB)
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
}

// For a session whose agent is not known, the first ongoing task is as good a
// guess as one that names some agent.
func TestTheFallbackForAnUnknownAgentKeepsTheListsOrder(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "ongoing"), namedTask(taskB, "ongoing", "codex"))
	b.ps.streaming = map[string]int{}
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A reconnected agent that replies in the human's ongoing task it works on gets
// that one, but only with nothing of its own to go back to.
func TestAReplyInTheHumansOngoingTaskOnAFreshSession(t *testing.T) {
	b := newTaskBoard(t, humanTask(taskA, "ongoing"))
	b.replyTo(t, taskA)
	b.runCommand(t)
	b.wantAsked(t, taskA)

	b = newTaskBoard(t, humanTask(taskB, "ongoing"), agentTask(taskA, "ongoing"))
	b.replyTo(t, taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)

	// An old blocked task is nothing to go back to.
	b = newTaskBoard(t, humanTask(taskA, "ongoing"), agentTask(taskB, "blocked"))
	b.replyTo(t, taskA)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// An ongoing task naming no agent is a better sign than a blocked one naming
// this one.
func TestTheFallbackPrefersAnOngoingTaskToABlockedOne(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskB, "blocked", "claude-code"), agentTask(taskA, "ongoing"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A human's task the agent itself set ongoing is what it works on, until it is
// closed.
func TestATaskTakenUpFromTheHumanIsKept(t *testing.T) {
	b := newTaskBoard(t, humanTask(taskA, "notstarted"), agentTask(taskB, "ongoing"))
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskB, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A failed read of the session's task is no sign it is closed; a deleted task is.
func TestASessionStaysWhenItsTaskCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int64
	}{{errNotTheRealThing, taskA}, {entity.ErrNotFound, taskB}} {
		b := newTaskBoard(t, agentTask(taskB, "completed"))
		putOn(b.ps, "sess-agent", taskA)
		read := b.ps.getTask
		b.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			if id == taskA {
				return entity.Task{}, tc.err
			}
			return read(ctx, id)
		}
		b.replyTo(t, taskB)
		if id, _ := sessionTask(b.ps, "sess-agent"); id != tc.want {
			t.Errorf("%v: the session is on %d, want %d", tc.err, id, tc.want)
		}
	}
}

// A note on the task of an agent that is offline is not work on it either.
func TestAReplyInAnOfflineAgentsTaskLeavesTheSession(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskB, "ongoing", "gemini"), namedTask(taskA, "ongoing", "claude-code"))
	putOn(b.ps, "sess-agent", taskA)
	b.replyTo(t, taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A client that opens no stream may be a native agent under another name, so
// its name says nothing: any task of an agent's may be its own.
func TestASessionWithNoStreamIsNoKnownAgent(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskA, "ongoing", "codex"))
	b.ps.streaming = map[string]int{}
	b.replyTo(t, taskA)
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
}

// A reconnected agent goes back to the human's task it set ongoing, which names
// it, before an old blocked one, and after any it has ongoing itself. One that
// does not name it is never the fallback.
func TestTheFallbackFindsTheHumansTaskTheAgentTookUp(t *testing.T) {
	humans := func(agent string) entity.Task {
		task := namedTask(taskA, "ongoing", agent)
		task.Assignee = "human"
		return task
	}
	for _, tc := range []struct {
		name  string
		tasks []entity.Task
		want  int64
	}{
		{"before a blocked one", []entity.Task{agentTask(taskB, "blocked"), humans("claude-code")}, taskA},
		{"with nothing else", []entity.Task{humans("claude-code")}, taskA},
		{"after its own ongoing", []entity.Task{humans("claude-code"), agentTask(taskB, "ongoing")}, taskB},
		{"naming none", []entity.Task{humans("")}, 0},
		{"naming another here", []entity.Task{humans("codex")}, 0},
		{"naming one that left", []entity.Task{humans("gemini")}, taskA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, tc.tasks...)
			if got, _ := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); got != tc.want {
				t.Errorf("resolved %d, want %d", got, tc.want)
			}
		})
	}
}

// A listing that fails says nothing of what the agent has: the session stays on
// none rather than on the human's task.
func TestAFailedListingNeverPutsASessionOnTheHumansTask(t *testing.T) {
	for _, assignee := range []string{"agent", "human"} {
		b := boardBesideCodex(t, humanTask(taskB, "ongoing"))
		list := b.ps.listTasks
		b.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
			if f.Assignee == assignee {
				return nil, errNotTheRealThing
			}
			return list(ctx, f)
		}
		b.replyTo(t, taskB)
		if id, ok := sessionTask(b.ps, "sess-agent"); ok {
			t.Errorf("%s listing failed: the session is on %d, want none", assignee, id)
		}
	}
}

// An edit to another ongoing task reorders the listing. The fallback stays on
// the task it found first for as long as that is ongoing.
func TestTheFallbackStaysOnTheTaskItFound(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"), agentTask(taskB, "ongoing"))
	resolve := func(want int64) {
		t.Helper()
		if got, _ := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); got != want {
			t.Errorf("resolved %d, want %d", got, want)
		}
	}
	resolve(taskA)
	slices.Reverse(b.tasks)
	resolve(taskA)
	b.task(taskA).Status = "completed"
	resolve(taskB)
}

// A reconnected agent that closes or blocks the human's task it had set ongoing
// still has it for what it runs next.
func TestClosingTheHumansTaskTheAgentTookUpOnAFreshSession(t *testing.T) {
	for _, status := range []string{"completed", "blocked"} {
		task := namedTask(taskA, "ongoing", "claude-code")
		task.Assignee = "human"
		b := boardBesideCodex(t, task)
		b.setStatus(t, taskA, status)
		b.runCommand(t)
		b.wantAsked(t, taskA)
	}
	// Blocked before the reconnect.
	task := namedTask(taskA, "blocked", "claude-code")
	task.Assignee = "human"
	b := boardBesideCodex(t, task)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A task a reconnected session was found to be on is held, so a message on it
// is not handed to another agent.
func TestTheTaskASessionFellBackToIsHeld(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	if b.ps.held(taskA) || b.ps.mcpAgentHas(taskA) {
		t.Fatal("held before any session is on it")
	}
	b.runCommand(t)
	if !b.ps.held(taskA) || !b.ps.mcpAgentHas(taskA) {
		t.Errorf("held = %v, mcpAgentHas = %v; want both", b.ps.held(taskA), b.ps.mcpAgentHas(taskA))
	}
	// Once it took another up, the guess holds nothing.
	b.tasks = append(b.tasks, agentTask(taskB, "ongoing"))
	b.setStatus(t, taskB, "ongoing")
	if b.ps.held(taskA) || !b.ps.held(taskB) {
		t.Errorf("held: A %v, B %v; want B alone", b.ps.held(taskA), b.ps.held(taskB))
	}
}

// A reconnected agent that asks for its next task is still on the ongoing one
// that names it. One naming no agent, or an old blocked one, is no such sign.
func TestLookingAheadAfterAReconnectKeepsTheOngoingTask(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    entity.Task
		want int64
	}{
		{"ongoing, naming it", namedTask(taskA, "ongoing", "claude-code"), taskA},
		{"ongoing, naming none", agentTask(taskA, "ongoing"), taskB},
		{"blocked, naming it", namedTask(taskA, "blocked", "claude-code"), taskB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, agentTask(taskB, "notstarted"), tc.a)
			if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
				t.Fatalf("get failed: %s", toolResultText(res))
			}
			b.runCommand(t)
			b.wantAsked(t, tc.want)
		})
	}
}

func (b *taskBoard) getNext(t *testing.T) {
	t.Helper()
	if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(b.ss), GetTaskParams{}); res.IsError {
		t.Fatalf("get failed: %s", toolResultText(res))
	}
}

// While its agent has a task ongoing that names it, a session with none open
// is not moved by a note on a closed task or by looking ahead.
func TestASessionIsNotMovedWhileItsAgentHasATaskOngoing(t *testing.T) {
	t.Run("a note after a reconnect", func(t *testing.T) {
		b := boardBesideCodex(t, agentTask(taskB, "completed"), namedTask(taskA, "ongoing", "claude-code"))
		b.replyTo(t, taskB)
		b.runCommand(t)
		b.wantAsked(t, taskA)
	})
	t.Run("looking ahead from a closed task", func(t *testing.T) {
		const closed = int64(60)
		b := boardBesideCodex(t, agentTask(taskB, "notstarted"), agentTask(closed, "completed"), namedTask(taskA, "ongoing", "claude-code"))
		putOn(b.ps, "sess-agent", closed)
		b.getNext(t)
		b.runCommand(t)
		b.wantAsked(t, taskA)
	})
	t.Run("a failed listing", func(t *testing.T) {
		b := boardBesideCodex(t, agentTask(taskB, "notstarted"))
		b.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, errNotTheRealThing }
		b.getNext(t)
		if id, ok := sessionTask(b.ps, "sess-agent"); ok {
			t.Errorf("the session is on %d, want none", id)
		}
	})
}

// The ongoing task is another live session's of the same agent: this one takes
// what it is handed.
func TestASessionIsNotKeptFromATaskByAnotherSessions(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskB, "notstarted"), namedTask(taskA, "ongoing", "claude-code"))
	putOn(b.ps, "sess-other", taskA)
	b.ps.streaming["sess-other"] = 1
	b.getNext(t)
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// A task naming the agent beats one a request fell back to before.
func TestATaskNamingTheAgentBeatsAnEarlierGuess(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskB, "ongoing"))
	if id, _ := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); id != taskB {
		t.Fatalf("resolved %d, want %d", id, taskB)
	}
	b.tasks = append(b.tasks, namedTask(taskA, "ongoing", "claude-code"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// An ongoing task whose agent has gone is a better guess than a blocked one.
func TestTheFallbackPrefersAGoneAgentsOngoingTaskToABlockedOne(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskB, "blocked"), namedTask(taskA, "ongoing", "gemini"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// putOn puts a session on a task it did not set ongoing itself.
func putOn(ps *WorkspaceServer, sessID string, taskID int64) {
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	ps.sessionTasks[sessID] = taskID
}

// Setting another agent's task ongoing leaves its name on it. The session stays
// there until the task is given to yet another.
func TestATaskTakenUpFromAnotherAgentKeepsItsSession(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskA, "notstarted", "codex"), agentTask(taskB, "ongoing"))
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskB, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// It may be a note as well as a return to it, so only setting it ongoing again
// moves the session.
func TestAReplyInTheHumansTaskTheAgentTookUpKeepsTheSession(t *testing.T) {
	h := namedTask(taskB, "ongoing", "claude-code")
	h.Assignee = "human"
	b := boardBesideCodex(t, h, agentTask(taskA, "ongoing"))
	b.setStatus(t, taskA, "ongoing")
	b.replyTo(t, taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.setStatus(t, taskB, "ongoing")
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskB {
		t.Errorf("the session is on %d, want %d", id, taskB)
	}
}

// Looking up what an agent may be on holds nothing; a request that lands there
// does, unless it names an agent and the session's is not known.
func TestOnlyARequestHoldsTheTaskFallenBackTo(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskA, "ongoing", "claude-code"), agentTask(taskB, "completed"))
	b.replyTo(t, taskB)
	if b.ps.held(taskA) {
		t.Error("a lookup holds the task")
	}
	if id, _ := b.ps.resolveTaskID(context.Background(), "sess-unknown", ""); id != taskA || b.ps.held(taskA) {
		t.Errorf("an unknown agent's request: resolved %d, held %v; want %d, not held", id, b.ps.held(taskA), taskA)
	}
	b.runCommand(t)
	if !b.ps.held(taskA) {
		t.Error("the agent's own request does not hold the task")
	}
}

// Of two ongoing tasks that name an agent, a session on none is on the one its
// other live session is not on.
func TestTheFallbackSkipsATaskAnotherSessionIsOn(t *testing.T) {
	const next = int64(60)
	b := boardBesideCodex(t, namedTask(taskA, "ongoing", "claude-code"), namedTask(taskB, "ongoing", "claude-code"), agentTask(next, "notstarted"))
	putOn(b.ps, "sess-other", taskA)
	b.ps.streaming["sess-other"] = 1
	b.getNext(t)
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// A request from an agent that is not known yet still reaches someone when the
// only open task is a human's that an agent took up.
func TestAnUnknownAgentFallsBackToTheHumansTaskAnAgentTookUp(t *testing.T) {
	h := namedTask(taskA, "ongoing", "claude-code")
	h.Assignee = "human"
	b := boardBesideCodex(t, h)
	resolve := func(want int64) {
		t.Helper()
		if id, _ := b.ps.resolveTaskID(context.Background(), "sess-unknown", ""); id != want {
			t.Errorf("resolved %d, want %d", id, want)
		}
	}
	resolve(taskA)
	b.tasks = append(b.tasks, agentTask(taskB, "ongoing"))
	resolve(taskB)
	b.tasks = []entity.Task{humanTask(taskA, "ongoing")}
	resolve(0)
}

func TestTheFallbackPrefersAnOngoingTaskToTheHumansBlockedOne(t *testing.T) {
	h := namedTask(taskB, "blocked", "claude-code")
	h.Assignee = "human"
	b := boardBesideCodex(t, h, namedTask(taskA, "ongoing", "gemini"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A reconnected agent that closes or blocks a side task is still on the ongoing
// one that names it. Closing one that names it as well says it was on that.
func TestClosingASideTaskAfterAReconnectKeepsTheOngoingOne(t *testing.T) {
	for _, status := range []string{"completed", "blocked"} {
		for _, tc := range []struct {
			side entity.Task
			want int64
		}{
			{agentTask(taskB, "ongoing"), taskA},
			{namedTask(taskB, "ongoing", "claude-code"), taskB},
		} {
			b := boardBesideCodex(t, tc.side, namedTask(taskA, "ongoing", "claude-code"))
			b.setStatus(t, taskB, status)
			b.runCommand(t)
			b.wantAsked(t, tc.want)
		}
	}
}

// Closing the task a session is on leaves it there, even with an older one
// ongoing that names its agent.
func TestClosingItsOwnTaskNeverMovesASession(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "ongoing"), namedTask(taskB, "ongoing", "claude-code"))
	b.replyTo(t, taskA)
	b.setStatus(t, taskA, "completed")
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// With its stream down an agent is not known, so a reply says nothing about a
// task that names one.
func TestAReplyWhileTheStreamIsDownKeepsTheSession(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "ongoing"), namedTask(taskB, "ongoing", "codex"))
	b.setStatus(t, taskA, "ongoing")
	delete(b.ps.streaming, "sess-agent")
	b.replyTo(t, taskB)
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
}

// The agent reopens the task its session is on while a slower call, which read
// it as closed, is still looking for another.
func TestASlowCallNeverUndoesReopeningTheSameTask(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "completed"), agentTask(taskB, "ongoing"))
	putOn(b.ps, "sess-agent", taskA)
	list := b.ps.listTasks
	b.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
		b.ps.listTasks = list
		b.setStatus(t, taskA, "ongoing")
		return list(ctx, f)
	}
	b.setStatus(t, taskB, "completed")
	if id, _ := sessionTask(b.ps, "sess-agent"); id != taskA {
		t.Errorf("the session is on %d, want %d", id, taskA)
	}
}
