// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/service/a2ui"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// TaskToolDescription is the workspace server's task tool's description.
var TaskToolDescription = "Work on this workspace's tasks and talk to the human in them. Two inputs: action, and payload, the action's fields. " +
	"Run action help for the actions, and help with payload {\"topic\": \"<action>\"} for one's payload. " +
	"get {taskId}: a task, or with no taskId the next not started task assigned to the agent. " +
	"updateStatus {taskId, status}: 'ongoing' when you start, 'completed' when you finish, 'blocked' when you need the human. " +
	"updateBody {taskId, body}: a new description, only while the task is not started. " +
	"updateBlockerTaskIds {taskId, addTaskIds, removeTaskIds}: the tasks it waits for, until it starts; no agent is given it before they are all completed. " +
	"reply {taskId, text}: a message to the task; the human sees only these. Add `ui`, a card as a JSON array of A2UI messages, not one object (help task.reply), when it has structure: progress, results, a choice. " +
	"elicit {taskId, message, mode}: asks the human and waits for the answer. getAttachment {taskId, attachmentId}: a task's attachment. create {title, body}: a new task. " +
	"taskId is the chat_id a task arrives with. " +
	fmt.Sprintf("Limits: a title at most 255 characters. ui: every message has \"version\": \"%s\", and createSurface \"catalogId\": \"%s\" (or %s for Chart and Progress); at most %d KiB, %d components, %d levels deep.",
		a2uiVersion, a2ui.BasicCatalogID, a2ui.AgentRQCatalogID, a2ui.MaxBytes>>10, a2ui.MaxComponents, a2ui.MaxDepth)

// TaskCLIHint points a workspace's agent at agentrq-ws for attachments, which
// reads and writes the files on disk, so no base64 passes through the agent's
// context. It is for the workspace server only: agentrq-ws reads a workspace's
// .mcp.json.
const TaskCLIHint = " Prefer the shell for attachments to save tokens, and for a card over about 1 KB, whose inline JSON can fail to parse: " +
	"`npx -y @agentrq/agentrq-ws@latest reply <taskId> \"text\" --attach a.png --ui @card.json` " +
	"and `task create <title> --body @brief.md --attach a.png` upload files from disk, and `attachment get <attachmentId> --task <taskId> --out DIR` " +
	"downloads one there, printing its path; see `--help`."

// TaskParams is the input to the task tool.
type TaskParams struct {
	Action  string         `json:"action" jsonschema:"What to do: one of the actions this tool's description lists, or help for each action's fields and an example."`
	Payload map[string]any `json:"payload,omitempty" jsonschema:"The fields the chosen action works on, such as the ids it reads or the text it writes; help with payload {\"topic\": \"<action>\"} names them and gives an example. Leave it out for an action that takes none."`
}

// taskActions are the task tool's actions, each run by the handler of the
// tool it replaced, with that tool's parameters as its payload.
func (ps *WorkspaceServer) taskActions() []ToolAction {
	return []ToolAction{
		NewToolAction("create", "Create a task for the human or the agent, optionally scheduled. Returns its ID.", ps.handleCreateTask).
			WithExample(`{"title": "Review the release notes", "body": "Check the v0.9.20 notes before Friday.", "assignee": "human"}`),
		NewToolAction("get", "Get a task, or with no taskId the next not started task assigned to the agent (dequeues the work queue).", ps.handleGetTask).
			WithDetails("A taskId may also be a task of this workspace's parent or of the parent's forks: it is answered read only, naming its workspace, and only get and getAttachment take it.").
			WithExample(`{"taskId": "0kGogHmaqvZ", "includeConversation": true, "limit": 10}`).ReadOnly(),
		NewToolAction("updateStatus", "Set a task's status: ongoing when you start, completed when you finish, blocked when you need the human.", ps.handleUpdateTaskStatus).
			WithExample(`{"taskId": "0kGogHmaqvZ", "status": "ongoing"}`),
		NewToolAction("updateBody", "Replace a not started task's body, its description; refused once the task has started.", ps.handleUpdateTaskBody).
			WithExample(`{"taskId": "0kGogHmaqvZ", "body": "Check the v0.9.20 notes, and the changelog, before Friday."}`),
		NewToolAction("updateBlockerTaskIds", "Change which tasks a not started task waits for: no agent is given it until each of them is completed.", ps.handleUpdateBlockerTaskIDs).
			WithDetails("create takes them as blockerTaskIds. You may add only tasks of this workspace, and remove any. A rejected task keeps it waiting: remove it to let the task start.").
			WithExample(`{"taskId": "0kGogHmaqvZ", "addTaskIds": ["0kGoh3Xr2Pa"], "removeTaskIds": ["0kGoh4Tb9Qc"]}`),
		NewToolAction("reply", "Post a message to the task, optionally with attachments and an A2UI card. The human sees only these.", ps.handleReply).
			WithDetails("Send a ui card, not text alone, whenever the message has structure: progress steps, results, a table, a choice. text stays the one-line fallback for push, email and Slack. One card per task: the example creates it; later replies send only updateComponents or updateDataModel with its surfaceId, and it updates in place. Send a new card, starting with createSurface, once the human has answered it, or when it comes with new attachments, even before an answer: a card shows only the files its own reply attached. Send every attachment, and a card over about 1 KB, from disk: `npx -y @agentrq/agentrq-ws@latest reply <taskId> \"text\" --attach chart.png --ui @card.json`. Inline, a file's base64 fills your context and a long card can fail to parse before it is sent. Guide: skill://agentrq/references/a2ui.md.").
			WithExample(`{"taskId": "0kGogHmaqvZ", "text": "Build passed: 412 tests.", "ui": [{"version": "1.0", "createSurface": {"surfaceId": "build", "catalogId": "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}}, {"version": "1.0", "updateComponents": {"surfaceId": "build", "components": [{"id": "root", "component": "Card", "child": "col"}, {"id": "col", "component": "Column", "children": ["title"]}, {"id": "title", "component": "Text", "text": "## Build passed"}]}}]}`),
		NewToolAction("elicit", "Ask the human a question and wait for the answer: {action, content}, action being accept, decline or cancel.", ps.handleElicit).
			WithDetails("mode a2ui draws the question as a card, ui being reply's, with no media: a Button's click answers, content being {name, context, dataModel}.").
			WithExample(`{"taskId": "0kGogHmaqvZ", "message": "Which branch should I release from?", "mode": "form", "requestedSchema": {"type": "object", "properties": {"branch": {"type": "string", "enum": ["main", "release"]}}, "required": ["branch"]}}`),
		NewToolAction("getAttachment", "Get an attachment of a task: its name, type and public link, or its content as base64 or plain text.", ps.handleGetAttachment).
			WithDetails("Download it from the shell instead wherever npx is available: `npx -y @agentrq/agentrq-ws@latest attachment get <attachmentId> --task <taskId> --out DIR` saves the file and prints its path, so its content never fills your context.").
			WithExample(`{"taskId": "0kGogHmaqvZ", "attachmentId": "att_1"}`).ReadOnly(),
	}
}

func (ps *WorkspaceServer) handleTask(ctx context.Context, req *mcp.CallToolRequest, p TaskParams) (*mcp.CallToolResult, any, error) {
	return ps.runTool(ctx, req, "task", ps.taskActions(), p.Action, p.Payload)
}
