// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/card"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// taskToolDescription is the supervisor's task tool's description.
const taskToolDescription = "Hand out, follow and steer the work of every workspace on the account. A task is one piece of work, assigned to a workspace's agent or to the human, with a conversation between them. " +
	"Use it to give a workspace work, check on it, answer an agent that is waiting, and close it. " + twoInputs +
	"An action on one task takes its workspaceId and taskId; workspaceId comes from workspace list. " +
	"list (workspaceId) and listAll list one workspace's tasks or every workspace's, 5 by default, at most 50, filtered by text, status, creator or awaitingReply, each a summary, bodies only with includeBody; never poll with get; " +
	"create (workspaceId, title, body) adds a task, assigned to the human unless assignee says agent, once or on a cronSchedule; get reads a task in full; " +
	"messages reads only a task's conversation, far smaller than get; changes (since) lists only the tasks whose status or conversation changed after since, with now for the next call: follow tasks up with changes, then messages; reply posts to a task; " +
	"followUp asks an agent for more on a task it finished or is on, reopening it with the follow-up handed over first: use it rather than a new task repeating the context; " +
	"respond approves or rejects a task; it never answers a permission request, a person does; updateStatus, updateSortingOrder, updateAssignee, updateAllowAll, updateBlockerTaskIds and updateSchedule change one thing about a task; " +
	"those and create answer only the task's id, workspaceId, title, status, assignee and updatedAt, and reply and followUp the messageId they posted; verbose: true in their payload answers the whole task. " +
	"getAttachment gets a task's attachment. delete removes a task with its messages and attachments and cannot be undone: to stop a scheduled task without losing its history, updateStatus it to rejected instead."

// respondHelp is what respond does and does not do.
const respondHelp = "text posts a reply, which sets an agent's blocked, completed or rejected task ongoing. " +
	"A completed or rejected task takes no allow and no reject: reopen it first, with updateStatus, or with a text where the agent is the assignee. " +
	"The agent hears of none of these: leave a notstarted task for it to pick up, and use followUp to hand it a message. " +
	"While a permission request waits on the task, allow and allow_all are refused: " + respondAnswersNone

// respondAnswersNone is said by the help and by the refusal.
const respondAnswersNone = "respond never answers a permission request: the person does, on its card in AgentRQ."

// allowAllHelp is who turns allow-all on where a supervisor works, as every
// action that takes it tells it; the refusal is the server's own sentence.
const allowAllHelp = "In a supervisor workspace, or a fork of one, turning allow-all on is refused: " + string(entity.ErrPersonSetsAllowAll) + " Turning it off always works."

// awaitingReplyHelp is the rule replyState follows, as list, listAll and get
// tell it.
const awaitingReplyHelp = "Each task has awaitingReply: true while the task is open and a permission request or a question of its agent still waits, " +
	"or when the newest message of its conversation (what messages returns) is the agent's and ends with \"?\", with no reply after it. " +
	"lastMessageAt and lastMessageBy say when that newest message was sent, and by whom; a supervisor's reply counts as the human's. " +
	"An agent often waits on an answer with its task still ongoing, so check awaitingReply, not only the status."

// taskListHelp is what list and listAll take and answer.
const taskListHelp = "filter keeps the tasks whose title or body contains it, ignoring case; status, createdBy ('human' or 'agent'), createdByWorkspaceId (the workspace that delegated it through create) and awaitingReply narrow the list further; limit (default 5, at most 50) and offset page through it. " +
	"Each task is a summary: id, workspaceId, title, status, assignee, createdAt, updatedAt, lastMessageAt, lastMessageBy, awaitingReply and, for a scheduled one, cronSchedule. " +
	"includeBody: true answers each task whole, its body included; to check on tasks, the summary is enough. " + awaitingReplyHelp

// taskChangesHelp is what changes takes and answers.
const taskChangesHelp = "since (required) is an RFC3339 time; workspaceId and createdByWorkspaceId narrow it to one workspace's tasks or those one delegated; limit (default 20, at most 100). " +
	"Answers now, the since of your next call, and changes: each task whose status changed or whose conversation gained messages after since, as taskId, workspaceId, title, status, statusChangedAt when its status changed, " +
	"newMessages, lastMessageBy, lastMessagePreview (the start of the newest new message) and awaitingReply. Nothing changed answers an empty list. " +
	"excludeSelf: true leaves out what you wrote: a task counts only if someone else sent it a message or set its status after since, and newMessages and lastMessagePreview count only theirs. " +
	"hasMore: true means the limit cut the list; call again with now for the rest. To follow tasks, call changes with excludeSelf and the last now, then messages only for those with newMessages."

// TaskParams is the input to the task tool.
type TaskParams struct {
	Action  string         `json:"action" jsonschema:"What to do: one of the actions this tool's description lists, or help for each action's fields and an example."`
	Payload map[string]any `json:"payload,omitempty" jsonschema:"The fields the chosen action works on, such as the ids it reads or the text it writes; help with payload {\"topic\": \"<action>\"} names them and gives an example. Leave it out for an action that takes none."`
}

// taskActions are the task tool's actions, each run by the handler of the
// tool it replaced, with that tool's parameters as its payload.
func (s *WorkspaceServer) taskActions() []mcpevent.ToolAction {
	return []mcpevent.ToolAction{
		mcpevent.NewToolAction("list", "List a workspace's tasks.", s.handleListTasks).
			WithDetails(taskListHelp).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "status": "blocked", "limit": 10}`).
			ReadOnly(),
		mcpevent.NewToolAction("listAll", "List the tasks of every workspace.", s.handleListAllTasks).
			WithDetails(taskListHelp).
			WithExample(`{"status": "ongoing"}`).
			ReadOnly(),
		mcpevent.NewToolAction("create", "Create a task in a workspace, assigned to the human unless assignee says otherwise.", s.handleCreateTask).
			WithDetails("Write the full context into body: the receiving agent has nothing else. cronSchedule makes it a scheduled task, at most hourly: it runs once only when it names one minute of one date (day of week '*'), else it repeats. The task records the supervisor workspace as its createdByWorkspaceId, which list and listAll filter on. " + allowAllHelp).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "title": "Release v0.9.20", "body": "Tag main and publish the release notes.", "assignee": "agent"}`),
		mcpevent.NewToolAction("get", "Get a task.", s.handleGetTask).
			WithDetails("The agent's tool calls, most of a busy task's size, are left out unless includeToolCalls is true; toolCallCount says how many there are. messagesSince keeps only the messages created after it. To follow up on a reply, messages is more efficient still. " + awaitingReplyHelp).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "messagesSince": "2026-10-26T09:00:00Z"}`).
			ReadOnly(),
		mcpevent.NewToolAction("messages", "Read a task's conversation: its text messages, oldest first, with the task's status and updatedAt.", s.handleTaskMessages).
			WithDetails("Each message has its id, createdAt, sender (human or agent), text and attachment names; an agent's question to the human is one. ui: true marks one the human saw as a card, its text saying the same in short. Tool calls, permission requests, the agent's thoughts, usage and notices, and the line that marks a hand-off to another agent are left out. limit (default 5, at most 100) keeps the newest. since, a message id or an RFC3339 time, keeps the messages after it: pass the id of the last one you read to poll for news. before, the same, keeps those before it: pass the id of the oldest you have to page back. total says how many matched, hasMore whether the limit left older ones out. maxChars cuts each text to that many characters, marking the cut, to skim.").
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "since": "0kGoh3Xr2Pa", "maxChars": 500}`).
			ReadOnly(),
		mcpevent.NewToolAction("changes", "List the tasks that changed after a time: a status change or new messages, one short line each.", s.handleTaskChanges).
			WithDetails(taskChangesHelp).
			WithExample(`{"since": "2026-10-26T09:00:00Z", "createdByWorkspaceId": "0ZzhYQG2qtl", "excludeSelf": true}`).
			ReadOnly(),
		mcpevent.NewToolAction("reply", "Post a message to a task's thread.", s.handleReplyToTask).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "text": "Looks good, go ahead."}`),
		mcpevent.NewToolAction("followUp", "Ask the agent for more on a task it finished or is working on, rather than creating a new task.", s.handleFollowUpTask).
			WithDetails(taskFollowUpHelp).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "text": "Also cover the error path in the tests."}`),
		mcpevent.NewToolAction("respond", "Approve or reject a task: allow and allow_all set it ongoing, reject sets it rejected. "+respondHelp, s.handleRespondToTask).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "action": "allow"}`),
		mcpevent.NewToolAction("updateStatus", "Set a task's status.", s.handleUpdateTaskStatus).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "status": "completed"}`),
		mcpevent.NewToolAction("updateSortingOrder", "Set a task's sort order.", s.handleUpdateTaskOrder).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "sortOrder": 1.5}`),
		mcpevent.NewToolAction("updateAssignee", "Hand a task to the agent or the human.", s.handleUpdateTaskAssignee).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "assignee": "agent"}`),
		mcpevent.NewToolAction("updateAllowAll", "Let a task's agent run every command without asking, or stop it.", s.handleUpdateTaskAllowAll).
			WithDetails(allowAllHelp).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "allowAll": false}`),
		mcpevent.NewToolAction("updateBody", "Replace a not started task's body, its description; refused once the task has started.", s.handleUpdateTaskBody).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "body": "Also update the changelog."}`),
		mcpevent.NewToolAction("updateBlockerTaskIds", "Change which tasks a not started task waits for: no agent is given it until each of them is completed.", s.handleUpdateBlockerTaskIDs).
			WithDetails("create takes them as blockerTaskIds; get lists them as blockedBy, and the tasks waiting for this one as blocks. They may be in any workspace. A rejected task keeps it waiting: remove it to let the task start.").
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "addTaskIds": ["0kGoh3Xr2Pa"]}`),
		mcpevent.NewToolAction("updateSchedule", "Change a scheduled task's title, body or schedule: only the fields sent change.", s.handleUpdateScheduledTask).
			WithDetails("In a supervisor workspace, or a fork of one, a task that has allow-all is not made a repeating one: each run would have it too. " + string(entity.ErrPersonSetsAllowAll)).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "cronSchedule": "0 9 * * 1"}`),
		mcpevent.NewToolAction("delete", "Delete a task, with its messages and attachments. This cannot be undone.", s.handleDeleteTask).
			WithDetails("To stop a scheduled task without losing its history, updateStatus it to rejected instead.").
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ"}`),
		mcpevent.NewToolAction("getAttachment", "Get an attachment of a task: its public link, or its content as base64 or plain text, and metadata.", s.handleGetAttachment).
			WithExample(`{"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "attachmentId": "att-1"}`).
			ReadOnly(),
	}
}

func (s *WorkspaceServer) handleTask(ctx context.Context, req *mcp.CallToolRequest, p TaskParams) (*mcp.CallToolResult, any, error) {
	return s.runTool(ctx, req, "task", s.taskActions(), p.Action, p.Payload)
}

// taskChanged answers an action that changed task t: with verbose, the whole
// task as full renders it; otherwise only what says which task it is and where
// it stands, a busy task's full answer being tens of thousands of tokens.
// messageID, when not 0, is the message a reply posted.
func taskChanged(verbose bool, t entity.Task, messageID int64, full func() []byte) *mcp.CallToolResult {
	if verbose {
		return textResponse(string(full()))
	}
	return textResponse(string(apiMapper.FromTaskEntityToTaskSummaryMCPResponse(t, messageID)))
}

// How many tasks the task tool's changes action returns by default, and at
// most, and how many characters of a task's newest message it previews.
const (
	defaultTaskChanges = 20
	maxTaskChanges     = 100
	previewChars       = 200
)

// changesLag is how far behind the clock changes' now is: a write stamped
// before a read can commit after it, and a now taken at the read would skip
// it for good. Within the lag a change can be answered twice, never missed.
const changesLag = time.Second

// handleTaskChanges answers which tasks changed after since, a short line
// each, so a supervisor following its tasks reads only those.
func (s *WorkspaceServer) handleTaskChanges(ctx context.Context, req *mcp.CallToolRequest, args TaskChangesParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "taskChanges", parseID(args.WorkspaceID))
	since, err := parseSince("since", args.Since)
	if err == nil && since.IsZero() {
		err = errSinceRequired
	}
	if err != nil {
		return errorResponse(err), nil, nil
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultTaskChanges
	}
	limit = min(limit, maxTaskChanges)
	now := time.Now().Add(-changesLag).Truncate(time.Microsecond)
	res, err := s.crud.ListTaskChanges(ctx, entity.ListTaskChangesRequest{
		UserID:               getUserID(ctx),
		Since:                since,
		WorkspaceID:          parseID(args.WorkspaceID),
		CreatedByWorkspaceID: parseID(args.CreatedByWorkspaceID),
		Limit:                limit + 1,
		ExcludeSelf:          args.ExcludeSelf,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	tasks := res.Tasks
	hasMore := len(tasks) > limit
	if hasMore {
		tasks = tasks[:limit]
	}
	changes := make([]entity.TaskChange, len(tasks))
	for i, t := range tasks {
		state := replyState(t, time.Now())
		changes[i] = entity.TaskChange{
			TaskID:          t.ID,
			WorkspaceID:     t.WorkspaceID,
			Title:           t.Title,
			Status:          t.Status,
			StatusChangedAt: res.StatusChangedAt[t.ID],
			NewMessages:     res.NewMessages[t.ID],
			LastMessageBy:   state.LastMessageBy,
			AwaitingReply:   state.AwaitingReply,
		}
		switch {
		case args.ExcludeSelf:
			if last, ok := res.LastMessages[t.ID]; ok {
				changes[i].LastMessagePreview = preview([]entity.Message{last})
			}
		case changes[i].NewMessages > 0:
			changes[i].LastMessagePreview = preview(textMessages(t.Messages))
		}
		if hasMore {
			// Where the cut list stopped, as the repository orders it.
			now = t.UpdatedAt
			if state.LastMessageAt.After(now) {
				now = state.LastMessageAt
			}
			if args.ExcludeSelf {
				now = res.ChangedAt[t.ID]
			}
		}
	}
	return textResponse(string(apiMapper.FromTaskChangeEntitiesToTaskChangesMCPResponse(now, hasMore, changes))), nil, nil
}

// preview begins the newest of a conversation's messages, at most
// previewChars characters of it, marking a cut.
func preview(conversation []entity.Message) string {
	if len(conversation) == 0 {
		return ""
	}
	text := []rune(strings.TrimSpace(conversation[len(conversation)-1].Text))
	if len(text) > previewChars {
		return string(text[:previewChars]) + "…"
	}
	return string(text)
}

// How many messages the task tool's messages action returns by default, and
// at most.
const (
	defaultTaskMessages = 5
	maxTaskMessages     = 100
)

// messageCursor is where the task tool's messages action starts or stops
// reading a thread: a message, by id, or a time. The zero cursor is unset.
type messageCursor struct {
	id int64
	at time.Time
}

// parseMessageCursor reads field's value as an RFC3339 time or a message id;
// empty is the unset cursor.
func parseMessageCursor(field, value string) (messageCursor, error) {
	if value == "" {
		return messageCursor{}, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return messageCursor{at: t}, nil
	}
	if id := parseID(value); id > 0 && isBase62(value) {
		return messageCursor{id: id}, nil
	}
	return messageCursor{}, fmt.Errorf("%s must be a message id or an RFC3339 time, like 2026-10-26T09:00:00Z", field)
}

func isBase62(s string) bool {
	return strings.Trim(s, "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == ""
}

// after says whether m comes after c; every message does when c is unset.
func (c messageCursor) after(m entity.Message) bool {
	if c.id != 0 {
		return m.ID > c.id
	}
	return c.at.IsZero() || m.CreatedAt.After(c.at)
}

// before says whether m comes before c; every message does when c is unset.
func (c messageCursor) before(m entity.Message) bool {
	if c.id != 0 {
		return m.ID < c.id
	}
	return c.at.IsZero() || m.CreatedAt.Before(c.at)
}

// truncateMessages cuts each message's text to maxChars characters, ending
// it with a marker that says how many were cut; maxChars 0 keeps them whole.
func truncateMessages(msgs []entity.Message, maxChars int) {
	if maxChars <= 0 {
		return
	}
	for i, m := range msgs {
		text := []rune(m.Text)
		if len(text) > maxChars {
			msgs[i].Text = fmt.Sprintf("%s…[%d more characters]", string(text[:maxChars]), len(text)-maxChars)
		}
	}
}

// parseSince reads the RFC3339 time in field; empty is the zero time.
func parseSince(field, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be an RFC3339 time, like 2026-10-26T09:00:00Z", field)
	}
	return t, nil
}

// messagesAfter keeps the messages created after since, or all of them when
// since is the zero time.
func messagesAfter(msgs []entity.Message, since time.Time) []entity.Message {
	if since.IsZero() {
		return msgs
	}
	var out []entity.Message
	for _, m := range msgs {
		if m.CreatedAt.After(since) {
			out = append(out, m)
		}
	}
	return out
}

// withoutCards leaves a card's JSON out of what an agent reads, as the
// workspace server does: the message keeps its text, and "ui": true says the
// human saw it drawn as a card.
func withoutCards(msgs []entity.Message) []entity.Message {
	out := make([]entity.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		meta, _ := m.Metadata.(map[string]any)
		if meta["type"] != mcpevent.MessageTypeA2UI && (meta["type"] != "elicitation_request" || meta["mode"] != "a2ui") {
			continue
		}
		kept := maps.Clone(meta)
		delete(kept, "messages")
		kept["ui"] = true
		out[i].Metadata = kept
	}
	return out
}

// textMessages keeps what was said in a task's thread, oldest first: plain
// messages, those with a card, and an agent's questions to the human. The rest
// is the agent at work, permission requests, thoughts, usage and notices, and
// the line that marks a hand-off. pgConversation in the repository is the same
// rule in SQL.
func textMessages(msgs []entity.Message) []entity.Message {
	var out []entity.Message
	for _, m := range msgs {
		meta, _ := m.Metadata.(map[string]any)
		switch meta["type"] {
		case nil, "", mcpevent.MessageTypeA2UI, "elicitation_request":
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b entity.Message) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// permissionWaits says whether a permission request of t still waits for the
// person.
func permissionWaits(t entity.Task) bool { return cardWaits(t, time.Now(), card.Permission) }

// cardWaits says whether t waits for a person on a card of one of types, or of
// either kind when none is given, by data/card's rule at now. As in the web app, none
// does on a completed or rejected task: a card left pending there would refuse
// allow for good.
func cardWaits(t entity.Task, now time.Time, types ...string) bool {
	if !card.Open(t.Status) {
		return false
	}
	return slices.ContainsFunc(t.Messages, func(m entity.Message) bool {
		meta, _ := m.Metadata.(map[string]any)
		kind, _ := meta["type"].(string)
		return (len(types) == 0 || slices.Contains(types, kind)) && card.Waits(meta, m.CreatedAt, now)
	})
}

// replyState answers whether a task awaits a reply, from its status and its
// messages, or any subset of them holding its pending requests and its
// conversation's newest message: yes while it waits for a person on a card, or
// when that newest message is an agent's, no elicitation, ending in "?".
// awaitingReplyClause in the repository is the same rule in SQL; now is the
// time a list was filtered at.
func replyState(t entity.Task, now time.Time) entity.TaskReplyState {
	state := entity.TaskReplyState{AwaitingReply: cardWaits(t, now)}
	conversation := textMessages(t.Messages)
	if len(conversation) == 0 {
		return state
	}
	last := conversation[len(conversation)-1]
	state.LastMessageAt, state.LastMessageBy = last.CreatedAt, last.Sender
	if meta, _ := last.Metadata.(map[string]any); last.Sender == "agent" && meta["type"] != "elicitation_request" &&
		strings.HasSuffix(strings.TrimRight(last.Text, " \t\n\r"), "?") {
		state.AwaitingReply = true
	}
	return state
}

// replyStates is replyState for each task, from the messages the list
// preloaded for it, which then leave the task: a list carries no messages.
func replyStates(tasks []entity.Task, now time.Time) []entity.TaskReplyState {
	states := make([]entity.TaskReplyState, len(tasks))
	for i := range tasks {
		states[i] = replyState(tasks[i], now)
		tasks[i].Messages = nil
	}
	return states
}

// taskList answers list and listAll with the tasks res holds: with
// includeBody, each task whole; otherwise a summary of where each stands,
// a task's body being most of its size.
func taskList(includeBody bool, res *entity.ListTasksResponse, asOf time.Time) *mcp.CallToolResult {
	states := replyStates(res.Tasks, asOf)
	if includeBody {
		return textResponse(string(apiMapper.FromListTasksResponseEntityToMCPResponse(res, states)))
	}
	return textResponse(string(apiMapper.FromListTasksResponseEntityToTaskListMCPResponse(res, states)))
}
