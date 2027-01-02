// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/internal/service/taskinstruction"
)

const (
	_routePathTasks       = "/workspaces/:id/tasks"
	_routePathTask        = "/workspaces/:id/tasks/:taskID"
	_routePathRespond     = "/workspaces/:id/tasks/:taskID/respond"
	_routePathFork        = "/workspaces/:id/tasks/:taskID/fork"
	_routePathReply       = "/workspaces/:id/tasks/:taskID/reply"
	_routePathStatus      = "/workspaces/:id/tasks/:taskID/status"
	_routePathOrder       = "/workspaces/:id/tasks/:taskID/order"
	_routePathScheduled   = "/workspaces/:id/tasks/:taskID/scheduled"
	_routePathAssignee    = "/workspaces/:id/tasks/:taskID/assignee"
	_routePathTitle       = "/workspaces/:id/tasks/:taskID/title"
	_routePathBlockers    = "/workspaces/:id/tasks/:taskID/blockers"
	_routePathWorkspace   = "/workspaces/:id/tasks/:taskID/workspace"
	_routePathAllowAll    = "/workspaces/:id/tasks/:taskID/allow_all"
	_routePathPermission  = "/workspaces/:id/tasks/:taskID/permission"
	_routePathElicitation = "/workspaces/:id/tasks/:taskID/elicitation"
	_routePathA2uiAction  = "/workspaces/:id/tasks/:taskID/a2ui/actions"
	_routePathStop        = "/workspaces/:id/tasks/:taskID/stop"
	// Send now: a route of its own, so that a server without it stops nothing.
	_routePathEndTurn    = "/workspaces/:id/tasks/:taskID/end-turn"
	_routePathSendHeld   = "/workspaces/:id/tasks/:taskID/messages/:messageID/send"
	_routePathHandOff    = "/workspaces/:id/tasks/:taskID/handoff"
	_routePathEvents     = "/workspaces/:id/events"
	_routePathAttachment = "/workspaces/:id/tasks/:taskID/attachments/:attachmentID"
	_routePathCounts     = "/workspaces/:id/tasks/counts"
	_routePathToolCalls  = "/workspaces/:id/tasks/:taskID/tool-calls"
	_routePathTaskPlan   = "/workspaces/:id/tasks/:taskID/plan"
	_routePathTaskPeople = "/workspaces/:id/tasks/:taskID/people"
)

func (h *handler) registerTaskRoutes() error {
	h.router.Get("/tasks", h.listTasks()).Name("task:list")
	h.router.Get("/tasks/stats", h.getGlobalTaskStats()).Name("task_stats:read")
	h.router.Get("/tasks/overview", h.getTaskOverview()).Name("task_overview:read")
	h.router.Post(_routePathTasks, h.withFiles, h.createTask()).Name("task:create")
	h.router.Get(_routePathTasks, h.listTasks()).Name("task:list")
	h.router.Get(_routePathCounts, h.getWorkspaceTaskCounts()).Name("task_count:read")
	h.router.Get(_routePathTask, h.getTask()).Name("task:read")
	h.router.Get(_routePathToolCalls, h.listTaskToolCalls()).Name("task_tool_call:list")
	h.router.Get(_routePathTaskPlan, h.getTaskPlan()).Name("task_plan:read")
	h.router.Get(_routePathTaskPeople, h.getTaskPeople()).Name("task:read")
	h.router.Post(_routePathRespond, h.withFiles, h.respondToTask()).Name("task:respond")
	h.router.Post(_routePathFork, h.forkTask()).Name("task:fork")
	h.router.Post(_routePathReply, h.withFiles, h.replyToTask()).Name("task_message:create")
	h.router.Patch(_routePathStatus, h.updateTaskStatus()).Name("task:update")
	h.router.Patch(_routePathOrder, h.updateTaskOrder()).Name("task:update")
	h.router.Patch(_routePathAssignee, h.updateTaskAssignee()).Name("task:update")
	h.router.Patch(_routePathTitle, h.updateTaskTitle()).Name("task:update")
	h.router.Patch(_routePathBlockers, h.updateBlockerTaskIDs()).Name("task:update")
	h.router.Patch(_routePathWorkspace, h.moveTask()).Name("task:move")
	h.router.Patch(_routePathAllowAll, h.updateTaskAllowAllCommands()).Name("task_allow_all:update")
	h.router.Put(_routePathScheduled, h.updateScheduledTask()).Name("task:update")
	h.router.Post(_routePathPermission, h.sendPermissionVerdict()).Name("task_permission:create")
	h.router.Post(_routePathElicitation, h.respondToElicitation()).Name("task_elicitation:create")
	h.router.Post(_routePathA2uiAction, h.sendA2uiAction()).Name("task_a2ui_action:create")
	h.router.Post(_routePathStop, h.stopTask(false)).Name("task:stop")
	h.router.Post(_routePathEndTurn, h.stopTask(true)).Name("task:stop")
	h.router.Post(_routePathSendHeld, h.sendHeldMessage()).Name("task_message:create")
	h.router.Post(_routePathHandOff, h.handOffTask()).Name("task:hand_off")
	h.router.Delete(_routePathTask, h.deleteTask()).Name("task:delete")
	h.router.Get(_routePathEvents, h.sseEvents()).Name("workspace_stream:read")
	h.router.Get(_routePathAttachment, h.getAttachment()).Name("task_attachment:read")
	return nil
}

func (h *handler) createTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToCreateTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		if t := rq.Task; appOf(c) != nil && (len(t.BlockerTaskIDs) > 0 || t.EventID != 0 || t.WorkflowID != 0 || rq.PanoDocID != 0) {
			return refuseAppLink(c)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if rq.Task.AllowAllCommands {
			if refused, err := h.refusedToApp(ctx, c, _taskAllowAll, rq.Task.WorkspaceID); refused {
				return err
			}
		}
		rs, err := h.crud.CreateTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to fetch attachment")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		if rq.Task.CreatedBy == "human" {
			h.offerHumanTask(ctx, rq.UserID, rs.Task)
		}

		c.Status(http.StatusCreated)
		return c.Send(mapper.FromCreateTaskResponseEntityToHTTPResponse(rs))
	}
}

// offerHumanTask hands a task a person just created to the workspace's agent
// via the MCP channel, ONLY if status is NOT 'cron' (don't notify for template
// creation) or 'paused' and the task is assigned to the agent: a task the human made for
// themselves is theirs to do, and pushing it started the agent on it. One
// waiting on another is the poller's to offer, once it waits no more.
func (h *handler) offerHumanTask(ctx context.Context, userID string, t entity.Task) {
	if t.Assignee == "agent" && t.Status != "cron" && t.Status != "paused" && !t.Held() {
		if h.agentHasRoom(ctx, t.WorkspaceID, userID, t.ID) {
			h.pushTaskToAgent(ctx, userID, t)
		}
	}
}

// agentHasRoom reports whether the agent a task would go to is idle: each
// agent works on one task at a time, so with nothing but skipID ongoing every
// agent has room, and otherwise the workspace's server decides which agents
// the ongoing tasks are on.
func (h *handler) agentHasRoom(ctx context.Context, workspaceID int64, userID string, skipID int64) bool {
	// Held back only while the agent is actually working. A task
	// already waiting in the queue is not a reason to withhold this
	// one: the agent may never pick that one up, and this used to mean
	// a task created behind it was never pushed at all — not by this
	// handler, which skipped it, and not by StartPoller, which offered
	// the queue's oldest task and only that one. Between them a single
	// task the agent ignored hid every task created after it.
	//
	// Asked of the database as the counting question it is, bounded to
	// two rows: listing the workspace unfiltered pulled up to a hundred whole tasks — bodies,
	// responses, and a JSON unmarshal of every task's attachments —
	// on every task creation, to find out whether one row existed.
	// Workspace, user and status are exactly the columns
	// idx_tasks_dequeue covers.
	//
	// That call was also wrong, not merely wasteful: its implicit
	// hundred-row limit took the *most recent* tasks, so an ongoing
	// task older than those was invisible and the push went out as
	// though the agent were idle.
	//
	// Two rows are asked for because the task just created is skipped
	// below — a task created directly as ongoing sorts first on this
	// query's `updated_at desc` and would otherwise fill the answer.
	listRs, listErr := h.crud.ListTasks(ctx, entity.ListTasksRequest{
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      []string{"ongoing"},
		Limit:       2,
	})
	ongoing := 0
	if listErr == nil {
		for _, t := range listRs.Tasks {
			if t.ID == skipID {
				continue // skip the newly created task itself
			}
			ongoing++
		}
	}
	// A listing that failed leaves the count at zero and the task is
	// pushed. Withholding work from an agent because a count could
	// not be taken is the worse of the two mistakes: the poller
	// re-offers a task the agent was not ready for, and nothing
	// re-offers one that was never sent.
	if ongoing == 0 {
		return true
	}
	srv := h.mcpManager.Get(workspaceID, userID)
	return srv != nil && srv.HasRoomFor(ctx, skipID)
}

// taskPushContent is the line an agent is handed a task with: its ID, what
// Brief has go first, and its body.
// The title is left out, since a browser's local model may have written it.
func taskPushContent(t entity.Task, brief string) string {
	id := monoflake.ID(t.ID).String()
	if brief != "" {
		brief += "\nDetails:" // or the body reads as more of it
	}
	return "[Task " + id + "]" + taskinstruction.Start(id) + brief + "\n" + t.Body
}

// reassignedTaskContent tells the agent a task is now its own, by its ID.
// A not started one comes with the steps to start it.
func reassignedTaskContent(t entity.Task) string {
	id := monoflake.ID(t.ID).String()
	if t.Status == "notstarted" {
		return "[Task reassigned to agent] " + id + taskinstruction.Start(id)
	}
	return "[Task reassigned to agent] " + id
}

// pushTaskToAgent hands a task to the workspace's agent now, rather than on
// the poller's next tick.
func (h *handler) pushTaskToAgent(ctx context.Context, userID string, t entity.Task) {
	srv := h.mcpManager.Get(t.WorkspaceID, userID)
	pushed := t
	pushed.Body = srv.AgentTaskBody(ctx, t.ID, t.AgentNoteID, t.Body)
	// Without what was written with it, a task handed on is done over.
	ctx, brief, files := srv.Brief(ctx, t)
	content := taskPushContent(pushed, brief)
	if atts := formatAttachments(t.Attachments); atts != "" {
		content += "\n" + atts
	}
	// A task bound to a workflow already carries it on the task row, so
	// the instruction only has to name the task: publishing with that
	// ID starts the run explicitly rather than by inference.
	whole := true // a copy without its event must not stand for the task
	if t.EventID != 0 {
		if ev, evErr := h.crud.GetEvent(ctx, entity.GetEventRequest{ID: t.EventID, UserID: userID}); evErr == nil {
			content += eventinstruction.Build(eventinstruction.Params{
				EventName:         ev.Event.Name,
				TaskID:            monoflake.ID(t.ID).String(),
				PayloadGuidelines: ev.Event.PayloadGuidelines,
			})
		} else {
			whole = false
			zlog.Warn().Err(evErr).Int64("eventID", t.EventID).Int64("taskID", t.ID).
				Msg("failed to resolve linked event, on-completion publishEvent instruction omitted")
		}
	}
	// This is the same "hand the agent its next task" push StartPoller
	// makes, only immediate rather than on its next tick — so it must
	// clear first for the same reason the poller does: the agent has
	// to read the task on a clean context, and clearing after it has
	// already been handed the task would throw the task away.
	//
	// Nothing records the push. The poller goes on offering the task
	// until the agent moves it to ongoing, which is what makes a push
	// made while nothing was attached recoverable. The clear is the
	// half that must not repeat, and prepareTerminalFor remembers it.
	srv.PrepareTerminalForTask(ctx, t.ID, t.ClearContext)
	if whole {
		ctx = agentlink.WithTaskOffer(ctx, brief+t.Body)
	}
	srv.SendChannelNotification(ctx, t.ID, content, slices.Concat(t.Attachments, files)...)
}

func (h *handler) listTasks() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToListTasksRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ListTasks(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromListTasksResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to get task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		if d := h.mcpManager.AgentDraft(rq.WorkspaceID, rq.TaskID); d != nil {
			rs.AgentDraft = &entity.AgentDraft{Turn: d.Turn, Text: d.Text, Thought: d.Thought}
		}
		if appOf(c) != nil {
			rs.PanoDocs = nil
			rs.BlockedBy, rs.Blocks = h.linkedForApp(ctx, c, rs.BlockedBy), h.linkedForApp(ctx, c, rs.Blocks)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromGetTaskResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) listTaskToolCalls() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToListTaskToolCallsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ListTaskToolCalls(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to list task tool calls")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromListTaskToolCallsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getTaskPlan() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetTaskPlanRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetTaskPlan(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromGetTaskPlanResponseEntityToHTTPResponse(rs))
	}
}

// getTaskPeople names the people a task's history names, for a page that
// shows someone else's words or changes.
func (h *handler) getTaskPeople() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetTaskPeopleRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetTaskPeople(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromGetTaskPeopleResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) respondToTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToRespondToTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		arrived := h.arriving(rq.TaskID)
		defer arrived()
		rs, err := h.crud.RespondToTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to respond to task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		if rs.Duplicate {
			// Told when it first came.
			c.Status(http.StatusOK)
			return c.Send(mapper.FromRespondToTaskResponseEntityToHTTPResponse(rs))
		}

		t, taken := h.forkedOff(ctx, rq.UserID, rs.Task, rs.Resumed, arrived)
		rs.Task = t
		if taken && t.WorkspaceID != rq.WorkspaceID {
			return c.Status(http.StatusOK).Send(mapper.FromRespondToTaskResponseEntityToHTTPResponse(rs))
		}

		// A bare rejection starts no agent on the task it just ended, as one
		// from Slack starts none. Words or files sent with it are passed on, and
		// so is the answer to a task an agent gave a person.
		if !taken && (rq.Action != "reject" || rq.Text != "" || len(rq.Attachments) > 0 || rs.Task.Assignee == "human") {
			// Notify LLM of the human's response via MCP channel
			srv := h.mcpManager.Get(rq.WorkspaceID, rq.UserID)
			content := fmt.Sprintf("[Response to task %s] action=%s", monoflake.ID(rq.TaskID).String(), rq.Action)
			if rq.Text != "" {
				content += ": " + rq.Text
			}
			if atts := formatAttachments(rq.Attachments); atts != "" {
				content += "\n" + atts
			}
			content += reopenedNotice(rs.Reopened)
			srv.SendChannelNotification(agentlink.WithMessages(ctx, rs.MessageID), rq.TaskID, content, rq.Attachments...)
		}

		// Push SSE event to human subscribers (ack)
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "respond.ack",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromRespondToTaskResponseEntityToHTTPResponse(rs))
	}
}

// arriving is autofork.Forker.Arriving: what it returns is for forkedOff, and
// to be called once the request is done.
func (h *handler) arriving(taskID int64) func() {
	if h.taskForks == nil {
		return func() {}
	}
	return h.taskForks.Arriving(taskID)
}

// forkedOff is autofork.Forker.Take: a message it takes is pushed to nobody
// here. It tells the pages where a moved task has gone.
func (h *handler) forkedOff(ctx context.Context, userID string, t entity.Task, resumed bool, arrived func()) (entity.Task, bool) {
	if h.taskForks == nil {
		return t, false
	}
	if !resumed {
		arrived()
	}
	return h.taskForks.Take(ctx, userID, t, resumed)
}

// forkTask copies a conversation, up to one of its messages, into a new task.
//
// The fork is ongoing and handed to the agent straight away when the agent has
// room for it. When it has not — usually because the task being forked is the
// one it is working on — the fork waits as notstarted: the poller only offers
// notstarted tasks, so an ongoing fork nobody pushed would never be delivered.
func (h *handler) forkTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToForkTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		room := h.forkHasRoom(ctx, rq.WorkspaceID, rq.UserID, rq.TaskID)
		rq.Status = "notstarted"
		if room {
			rq.Status = "ongoing"
		}
		rs, err := h.crud.ForkTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to fork task")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		if room {
			h.pushTaskToAgent(ctx, rq.UserID, rs.Task)
		}

		c.Status(http.StatusCreated)
		return c.Send(mapper.FromForkTaskResponseEntityToHTTPResponse(rs))
	}
}

// forkHasRoom reports whether a fork of sourceID can be pushed now. The fork
// names the source's agent, so it is room for that agent that counts, not
// for whichever agent is free: that one would not be handed the fork. With
// no server there is nobody to push to, and the fork waits for the poller.
func (h *handler) forkHasRoom(ctx context.Context, workspaceID int64, userID string, sourceID int64) bool {
	srv := h.mcpManager.Get(workspaceID, userID)
	return srv != nil && srv.HasRoomForFork(ctx, sourceID)
}

// reopenedNotice is the line ending what the agent is told of a reply that
// reopened a completed task, or nothing.
func reopenedNotice(reopened bool) string {
	if !reopened {
		return ""
	}
	return "\n" + entity.TaskReopenedNotice
}

// replyChannelContent composes what the agent is told when a human replies.
//
// Ordinary text is wrapped in an envelope naming the task, which is what gives
// an agent reading a stream of notifications the context to answer in.
//
// A slash command is not wrapped. ACP runs a command as ordinary prompt text
// and the agent matches the command at the *start* of what it is given (see the
// spec's "Running commands"), so `[Reply to task 0iOq7fDWLPl] /compact` is not a
// command at all — it is a sentence mentioning one. Nothing is lost by dropping
// the envelope: the gateway takes the task from the notification's `chat_id`
// metadata, never from the prose.
//
// The text has to name a command the agent actually advertised. That is the
// whole guard: without it `/Users/mt/thing is broken` or `/etc/hosts looks
// wrong` would be delivered stripped of their context on the strength of a
// leading slash. An agent that advertises nothing — anything that is not an ACP
// agent — therefore behaves exactly as it did before.
func replyChannelContent(
	taskID int64,
	text string,
	attachments []entity.Attachment,
	commands *agentlink.CommandsSnapshot,
) string {
	// Leading whitespace is trimmed rather than disqualifying: the point is for
	// the command to lead the prompt, and " /compact" would defeat that while
	// plainly meaning the same thing.
	trimmed := strings.TrimLeft(text, " \t\r\n")

	content := fmt.Sprintf("[Reply to task %s] %s", monoflake.ID(taskID).String(), text)
	if commands.Opens(trimmed) {
		content = trimmed
	}

	// Attachments are listed after the message either way. They are their own
	// lines, so they never come between the command and the start of the
	// prompt.
	if atts := formatAttachments(attachments); atts != "" {
		content += "\n" + atts
	}
	return content
}

func (h *handler) replyToTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToReplyToTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		arrived := h.arriving(rq.TaskID)
		defer arrived()
		rs, err := h.crud.ReplyToTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to reply to task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		t, taken := h.forkedOff(ctx, rq.UserID, rs.Task, rs.Resumed, arrived)
		rs.Task = t
		if taken && t.WorkspaceID != rq.WorkspaceID {
			return c.Status(http.StatusOK).Send(mapper.FromReplyToTaskResponseEntityToHTTPResponse(rs))
		}

		// Notify LLM of the human's reply via MCP channel
		if !taken {
			srv := h.mcpManager.Get(rq.WorkspaceID, rq.UserID)
			content := replyChannelContent(rq.TaskID, rq.Text, rq.Attachments, h.mcpManager.AgentCommands(rq.WorkspaceID)) + reopenedNotice(rs.Reopened)
			srv.SendChannelNotification(agentlink.WithMessages(ctx, rs.MessageID), rq.TaskID, content, rq.Attachments...)
		}

		// Push reply.received SSE event to human subscribers
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "reply.received",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromReplyToTaskResponseEntityToHTTPResponse(rs))
	}
}

// sendHeldMessage hands the agent a message a Stop left undelivered.
func (h *handler) sendHeldMessage() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSendHeldMessageRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		// Before the server is made for it.
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, rq.WorkspaceID, rq.UserID); err != nil || !ok {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
		}
		arrived := h.arriving(rq.TaskID)
		defer arrived()
		rs, err := h.crud.SendHeldMessage(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		// The one way a waiting message goes: it is read again there.
		t, taken := h.forkedOff(ctx, rq.UserID, rs.Task, rs.Resumed, arrived)
		if rs.Task = t; !taken {
			h.mcpManager.Get(rq.WorkspaceID, rq.UserID).HandOverSoon()
		}

		c.Status(http.StatusOK)
		return c.Send(mapper.FromSendHeldMessageResponseEntityToHTTPResponse(rs))
	}
}

// sendA2uiAction posts a click on a card's Button as the person's reply, and
// hands it to the agent the way a typed reply is.
func (h *handler) sendA2uiAction() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSendA2uiActionRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		arrived := h.arriving(rq.TaskID)
		defer arrived()
		rs, err := h.crud.SendA2uiAction(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		t, taken := h.forkedOff(ctx, rq.UserID, rs.Task, rs.Resumed, arrived)
		rs.Task = t
		if taken && t.WorkspaceID != rq.WorkspaceID {
			return c.Status(http.StatusOK).Send(mapper.FromSendA2uiActionResponseEntityToHTTPResponse(rs))
		}

		if !taken {
			srv := h.mcpManager.Get(rq.WorkspaceID, rq.UserID)
			srv.SendChannelNotification(agentlink.WithMessages(ctx, rs.MessageID), rq.TaskID, a2uiActionChannelContent(rq, rs.Text)+reopenedNotice(rs.Reopened))
		}

		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "reply.received",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromSendA2uiActionResponseEntityToHTTPResponse(rs))
	}
}

// a2uiActionChannelContent is what the agent is told of a click: the reply,
// as typed text is, then which action on which card, for an agent that acts
// on the name rather than the words. Never read as a slash command.
func a2uiActionChannelContent(rq *entity.SendA2uiActionRequest, text string) string {
	action := map[string]any{"messageId": monoflake.ID(rq.MessageID).String(), "surfaceId": rq.SurfaceID, "name": rq.Name}
	if len(rq.Context) > 0 {
		action["context"] = rq.Context
	}
	b, _ := json.Marshal(action)
	return replyChannelContent(rq.TaskID, text, nil, nil) + "\n[A2UI action] " + string(b)
}

func (h *handler) updateTaskStatus() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateTaskStatusRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateTaskStatus(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update task status")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Broadcast status update
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "status.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateTaskStatusResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateTaskOrder() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateTaskOrderRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateTaskOrder(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update task order")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Broadcast order update
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateTaskOrderResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateTaskTitle() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateTaskTitleRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateTaskTitle(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to rename task")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateTaskTitleResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateTaskAssignee() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateTaskAssigneeRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateTaskAssignee(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update task assignee")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Broadcast task update
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		// Notify agent if reassigned to agent
		if rq.Assignee == "agent" && rs.Task.Status != "paused" {
			srv := h.mcpManager.Get(rq.WorkspaceID, rq.UserID)
			// With the workspace's notes: a task reassigned while ongoing is
			// read back without them, so this push is the agent's only copy.
			content := srv.AgentTaskBody(ctx, rs.Task.ID, rs.Task.AgentNoteID, reassignedTaskContent(rs.Task))
			// Same reasoning as the immediate push in createTask: clear before
			// pushing, and leave the push itself unrecorded so StartPoller goes
			// on offering the task until the agent takes it.
			srv.PrepareTerminalForTask(ctx, rs.Task.ID, rs.Task.ClearContext)
			srv.SendChannelNotification(ctx, rs.Task.ID, content)
		}

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateTaskAssigneeResponseEntityToHTTPResponse(rs))
	}
}

// handOffTask gives a task to another agent: the turn the old one is on is
// stopped, and the task is offered to the new one at once when it has room,
// as a new task is, or by the poller once it attaches.
func (h *handler) handOffTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToHandOffTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.HandOffTask(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		if srv := h.mcpManager.Get(rq.WorkspaceID, rq.UserID); srv != nil {
			closeLeftTurn(ctx, srv, srv, rs.LeftTurn)
			srv.SendCancelNotification(ctx, rq.TaskID)
			srv.ReleaseTask(ctx, rq.TaskID)
			if h.agentHasRoom(ctx, rq.WorkspaceID, rq.UserID, rq.TaskID) {
				h.pushTaskToAgent(ctx, rq.UserID, rs.Task)
			}
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromHandOffTaskResponseEntityToHTTPResponse(rs))
	}
}

// closeLeftTurn closes what a turn between two connections left open on a task
// its agent has lost, now in to. One an agent is still on is its own to end.
func closeLeftTurn(ctx context.Context, from, to workspaceServer, t *agentlink.CutTurn) {
	if t == nil || to == nil || from != nil && from.RunsTask(t.TaskID) {
		return
	}
	to.CloseCutTurn(ctx, *t, true)
}

func (h *handler) moveTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToMoveTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if refused, err := h.refusedToApp(ctx, c, _taskMove, rq.DestinationWorkspaceID); refused {
			return err
		}
		rs, err := h.crud.MoveTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to move task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		if rs.LeftTurn != nil {
			closeLeftTurn(ctx, h.mcpManager.Get(rq.WorkspaceID, rq.UserID), h.mcpManager.Get(rq.DestinationWorkspaceID, rq.UserID), rs.LeftTurn)
		}

		// An ongoing task had been started: its new agent is given it now,
		// ahead of the queue the poller offers.
		if rs.Restarted {
			if srv := h.mcpManager.Get(rq.DestinationWorkspaceID, rq.UserID); srv != nil && h.agentHasRoom(ctx, rq.DestinationWorkspaceID, rq.UserID, rq.TaskID) {
				h.pushTaskToAgent(ctx, rq.UserID, rs.Task)
			}
		}

		// The task leaves the source workspace and appears in the destination one.
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.deleted",
			Payload: map[string]string{"id": monoflake.ID(rq.TaskID).String(), "workspaceId": monoflake.ID(rq.WorkspaceID).String()},
		})
		h.bus.Publish(rq.DestinationWorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.created",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromMoveTaskResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateTaskAllowAllCommands() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateTaskAllowAllCommandsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateTaskAllowAllCommands(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update task allow all")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Broadcast task update
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateTaskAllowAllCommandsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) deleteTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeleteTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if _, err := h.crud.DeleteTask(ctx, *rq); err != nil {
			zlog.Error().Err(err).Msg("Failed to delete task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// The stream hears of it from the delete's CRUD event, which an MCP
		// delete raises too; see app.publishTaskDelete.
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}

// sseEvents streams real-time workspace events to the human UI.
// Implements the standard text/event-stream protocol.
func (h *handler) sseEvents() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceIDParam := c.Params("id")
		workspaceID := monoflake.IDFromBase62(workspaceIDParam).Int64()
		if workspaceID == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		c.Set(_headerContentType, _mimeEventStream)
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("X-Accel-Buffering", "no")

		userID := signedin.AccountID(c)

		// Verify workspace access
		// Use request context for the immediate authorization check
		authCtx, cancelAuth := newContext(c)
		defer cancelAuth()
		if ok, err := h.crud.CheckWorkspaceAccess(authCtx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		ch := h.bus.Subscribe(workspaceID, signedin.PersonID(c), userID)
		who, _ := c.Locals(_localIdentity).(auth.Identity)
		recheck := h.streamRecheck(c, who, workspaceID)

		// Use Fiber's streaming response
		c.RequestCtx().SetBodyStreamWriter(func(w *bufio.Writer) {
			defer h.bus.Unsubscribe(workspaceID, userID, ch)
			// This goroutine is fasthttp's: Fiber's recover does not reach it.
			defer recovery.Log("api: streaming a workspace's events")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// The mux's stream does the same; a trailing slash or another
			// letter case in the address ends up here.
			keptOut := auth.AuthenticatorOr(h.authn, h.tokenSvc).Watch(ctx, func(context.Context) (auth.Identity, error) { return who, nil })
			keptOut = h.authz.Watch(ctx, keptOut, recheck)
			streamEvents(w, workspaceIDParam, ch, keptOut, 30*time.Second)
		})
		return nil
	}
}

// streamEvents writes the workspace's events until the bus closes ch, keptOut
// closes or a write fails. fasthttp gives a stream writer no context, so a failed flush is
// the only sign that the client has gone; the keepalive lets an idle stream
// find out too, instead of holding its bus subscription forever.
func streamEvents(w *bufio.Writer, workspaceIDParam string, ch <-chan []byte, keptOut <-chan struct{}, keepalive time.Duration) {
	if !writeFrame(w, []byte(": connected to workspace "+workspaceIDParam+" events\n\n")) {
		return
	}

	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()

	for {
		frame := []byte(": agentrq\n\n")
		select {
		case <-keptOut:
			return
		case data, ok := <-ch:
			if !ok {
				return
			}
			frame = data
		case <-ticker.C:
		}
		if !writeFrame(w, frame) {
			return
		}
	}
}

// writeFrame reports whether the frame reached the client. A bufio.Writer
// keeps its first error, so Flush also reports a failed Write.
func writeFrame(w *bufio.Writer, frame []byte) bool {
	_, _ = w.Write(frame)
	return w.Flush() == nil
}
func (h *handler) getAttachment() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
		attachmentID := c.Params("attachmentID")
		if workspaceID == 0 || taskID == 0 || attachmentID == "" {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}

		userID := signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		res, err := h.crud.GetAttachment(ctx, entity.GetAttachmentRequest{
			WorkspaceID:  workspaceID,
			TaskID:       taskID,
			AttachmentID: attachmentID,
			UserID:       userID,
		})
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to fetch attachment")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		return SendFile(c, res.MimeType, res.Filename, res.Data)
	}
}

// contentDisposition builds a Content-Disposition value that is safe to put in
// an HTTP header, for disposition ("inline" or "attachment") and filename.
//
// Header values are US-ASCII. Filenames are not: a macOS screenshot is named
// "Screenshot 2026-08-30 at 5.51.27 PM.png", where the space before PM is
// U+202F NARROW NO-BREAK SPACE. Interpolating that straight into the header
// emitted a multi-byte character in a place the protocol does not allow one,
// and the desktop app's HTTP stack rejects such a header outright rather than
// mangling it -- taking down its main process with
//
//	TypeError: Cannot convert argument to a ByteString because the character
//	at index 50 has a value of 8239 which is greater than 255
//
// Browsers were more forgiving and showed a mis-decoded name, so this only ever
// looked like a desktop bug.
//
// Both forms are emitted, as RFC 6266 section 5 recommends: a plain ASCII
// filename any client can read, and the exact name in the extended form for
// clients that understand it. Building the quoted string by hand also closes
// the injection the old fmt.Sprintf allowed, where a filename containing a
// quote could end the parameter early and append parameters of its own.
func contentDisposition(disposition, filename string) string {
	fallback := asciiFilename(filename)
	if fallback == "" {
		fallback = "download"
	}

	disposition += `; filename="` + fallback + `"`
	// Only worth the extended form when there is a real name that the ASCII
	// fallback does not already carry exactly.
	if filename != "" && fallback != filename {
		disposition += "; filename*=UTF-8''" + rfc5987Encode(filename)
	}
	return disposition
}

// asciiFilename reduces a filename to what may appear inside a quoted header
// value: printable US-ASCII, with anything else replaced rather than dropped so
// the name keeps its shape. The quote and backslash go too -- one would end the
// string early, the other escape what follows -- as do control characters,
// since a carriage return would split the header in two.
func asciiFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r < 0x20 || r > 0x7e, r == '"', r == '\\':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// rfc5987Encode percent-encodes the UTF-8 bytes of s, leaving only the
// attr-char set from RFC 5987 section 3.2.1 untouched.
func rfc5987Encode(s string) string {
	const hex = "0123456789ABCDEF"

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			strings.IndexByte("!#$&+-.^_`|~", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String()
}

func (h *handler) sendPermissionVerdict() fiber.Handler {
	return func(c fiber.Ctx) error {
		verdict := mapper.FromHTTPRequestToSendPermissionVerdictRequestEntity(c)
		if verdict == nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request payload"})
		}

		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}
		// It answers this request, and is a setting of the workspace from then on.
		if verdict.Behavior == "allow_always" {
			if refused, err := h.refusedToApp(ctx, c, "workspace:update", workspaceID); refused {
				return err
			}
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		// Not ended with the request, and naming the person who answers.
		if err := srv.SendPermissionVerdict(context.WithoutCancel(ctx), *verdict); err != nil {
			if strings.Contains(err.Error(), "(expired)") {
				return c.Status(http.StatusGone).JSON(fiber.Map{"error": "This action request has expired (server was likely restarted). The agent must re-request this action."})
			}
			// Told apart from a server-side failure: both of these mean the
			// request was malformed, and answering 500 would have the desktop
			// app retrying something that can never succeed.
			if errors.Is(err, mcpctrl.ErrBadDecider) || errors.Is(err, mcpctrl.ErrExtensionCannotRemember) {
				return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
			}
			var refusal entity.AnswerRefusal // written for the person
			if errors.Is(err, mcpctrl.ErrVerdictHeld) || errors.As(err, &refusal) {
				c.Set(_headerContentType, _mimeJSON)
				return c.Status(http.StatusConflict).Send(mapper.FromMessageToHTTPResponse(err.Error(), http.StatusConflict))
			}
			zlog.Error().Err(err).Msg("Failed to send permission verdict")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		return c.SendStatus(http.StatusOK)
	}
}

// errNothingToStop is the stop refusal for an agent that can stop but has no
// turn running for the task; the dashboard knows it by these words.
const errNothingToStop = "the agent has nothing running for this task"

// stopTask asks whatever agent is working on a task to stop.
//
// Nothing about the task itself changes: this is a message to the agent, and
// the agent decides what its own state becomes.
//
// Only an agent that can actually be stopped is asked. Stopping travels over a
// notification this server invents, and a client not built to listen for it —
// Claude Code speaking MCP directly, for one — would drop it without a word.
// Such an agent is instead refused the approval it is standing at, which is as
// close to a stop as it can be brought.
func (h *handler) stopTask(endTurn bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
		if taskID == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid task id"})
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		// How much of a stop was possible depends on what is connected, and
		// the human is told which it was: reporting a plain success for an
		// agent that never stopped would leave them believing a task had
		// ended while it is still running.
		stop := srv.StopTask
		if endTurn {
			stop = srv.EndTurn
		}
		outcome := stop(context.WithoutCancel(ctx), taskID)
		if !outcome.Acted() && outcome.Err != nil {
			return notChecked(c, outcome.Err, "")
		}
		if !outcome.Acted() {
			// An agent that can stop but had nothing to: the dashboard was
			// wrong to think it was working, and says so (#1347).
			reason := "the connected agent does not support being stopped"
			if outcome.NothingRunning {
				reason = errNothingToStop
			}
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": reason})
		}
		return c.Status(http.StatusOK).JSON(fiber.Map{
			"stopped":         outcome.Stopped,
			"approvalsDenied": outcome.ApprovalsDenied,
		})
	}
}

func (h *handler) respondToElicitation() fiber.Handler {
	return func(c fiber.Ctx) error {
		var rq view.RespondToElicitationRequest
		if err := c.Bind().Body(&rq); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request payload"})
		}
		if rq.RequestID == "" || (rq.Action != "accept" && rq.Action != "decline" && rq.Action != "cancel") {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "requestId and a valid action ('accept', 'decline', or 'cancel') are required"})
		}

		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		if err := srv.RespondToElicitation(ctx, rq.RequestID, rq.Action, rq.Content); err != nil {
			// Neither held for the agent nor closing the question.
			if errors.Is(err, mcpctrl.ErrArchivedAnswer) || errors.Is(err, mcpctrl.ErrAnsweredBefore) || errors.Is(err, entity.ErrAnswerNotSaved) {
				return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
			}
			var refusal entity.AnswerRefusal
			if errors.As(err, &refusal) {
				return c.Status(http.StatusGone).JSON(fiber.Map{"error": refusal.Error(), "closed": true})
			}
			taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
			held, notHeld := srv.HoldElicitationAnswer(ctx, taskID, rq.RequestID, rq.Action, rq.Content)
			if held {
				return c.SendStatus(http.StatusOK)
			}
			if errors.Is(notHeld, mcpctrl.ErrQuestionLeft) {
				return c.Status(http.StatusGone).JSON(fiber.Map{"error": notHeld.Error(), "closed": true})
			}
			if notHeld != nil && !errors.Is(notHeld, mcpctrl.ErrNotHeld) && !errors.Is(notHeld, mcpctrl.ErrAnsweredBefore) {
				return notChecked(c, notHeld, "") // it waits on: whoever takes its turn over may ask for the answer
			}
			if notHeld != nil { // the question stays open
				return c.Status(http.StatusConflict).JSON(fiber.Map{"error": notHeld.Error()})
			}
			rs, err := h.crud.CloseExpiredElicitation(ctx, entity.CloseExpiredElicitationRequest{
				WorkspaceID: workspaceID,
				TaskID:      taskID,
				UserID:      userID,
				RequestID:   rq.RequestID,
			})
			if dberr.Away(err) {
				return notChecked(c, err, "")
			}
			if err == nil && rs.Closed {
				h.bus.Publish(workspaceID, userID, eventbus.Event{
					Type:    "task.updated",
					Payload: mapper.FromEntityTaskToView(rs.Task),
				})
				why := mcpctrl.ErrQuestionLeft.Error()
				if rs.TaskClosed != "" {
					why = "This question was cancelled because its task was " + rs.TaskClosed + ", so your answer was not used."
				}
				return c.Status(http.StatusGone).JSON(fiber.Map{"error": why, "closed": true})
			}
			return c.Status(http.StatusGone).JSON(fiber.Map{"error": "This request has expired (the agent stopped waiting, or the server restarted). The agent must ask again."})
		}
		// Not audited: the answer is the person's own decision, and changes
		// nothing about how the system behaves.
		return c.SendStatus(http.StatusOK)
	}
}

func (h *handler) updateScheduledTask() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateScheduledTaskRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if rq.AllowAllCommands {
			if refused, err := h.refusedToApp(ctx, c, _taskAllowAll, rq.WorkspaceID); refused {
				return err
			}
		}
		rs, err := h.crud.UpdateScheduledTask(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update scheduled task")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Broadcast task update
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateScheduledTaskResponseEntityToHTTPResponse(rs))
	}
}

// formatAttachments builds a compact attachment summary for LLM notifications,
// listing each attachment id, name, and type so the agent can call getAttachment.
func formatAttachments(atts []entity.Attachment) string {
	if len(atts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(atts))
	for _, a := range atts {
		if a.ID != "" {
			part := fmt.Sprintf("  - id=%s name=%s type=%s", a.ID, a.Filename, a.MimeType)
			if a.URL != "" {
				part += " url=" + a.URL
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "Attachments:\n" + strings.Join(parts, "\n")
}

func (h *handler) getGlobalTaskStats() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		userID := signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.GetGlobalTaskStats(ctx, userID)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.JSON(rs)
	}
}

func (h *handler) getTaskOverview() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		userID := signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.GetTaskOverview(ctx, userID)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromGetTaskOverviewResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getWorkspaceTaskCounts() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspaceID == 0 {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		counts, err := h.crud.GetWorkspaceTaskCounts(ctx, entity.GetWorkspaceTaskCountsRequest{
			WorkspaceID: workspaceID,
			WithForks:   c.Query("withForks") == "true",
			UserID:      userID,
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.JSON(counts)
	}
}
