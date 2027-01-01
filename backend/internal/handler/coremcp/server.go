// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcphint"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/mustafaturan/monoflake"
)

const (
	errForkNameTooLong  err = "the fork's name is longer than 128 characters"
	errMergeSelf        err = "you work in this fork, and merging it stops you: ask the human, or an agent in another workspace, to merge it"
	errBodyRequired     err = "body is required"
	errInvalidBlockerID err = "invalid id among the tasks to wait for"
)

type WorkspaceServer struct {
	server       *mcp.Server
	streamServer *mcp.StreamableHTTPHandler
	crud         crud.Controller
	pano         crud.PanoController
	forks        ForkMerger
	launcher     AgentLauncher
	agents       AgentPresence
	terminals    TerminalTexts
	notifier     TaskNotifier
	servers      WorkspaceServers
	baseURL      string
	// workspaceMCPURL is the mcpUrl each workspace is answered with.
	workspaceMCPURL string
	pubsub          pubsub.Service
	listeners       *TaskListeners
	// closing, when set, is setClosed's.
	closing ClosedAccounts
	skills  *mcpskill.Set
	// addOns are the add-ons' parts, and addOnTools their tools as help
	// lists them.
	addOns     AddOns
	addOnTools []mcpevent.ActionTool
}

// WorkspaceServers tells a workspace's running MCP server what the workspace
// is called now.
type WorkspaceServers interface {
	UpdateMetadata(workspaceID int64, name, description, icon string)
}

// ForkMerger is forkmerge.Merger: the merge REST runs too, so mergeFork stops
// the fork's agent before its tasks move.
type ForkMerger interface {
	Merge(ctx context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error)
}

// NewServer creates a single MCP server instance with tools that span all user-accessible endpoints.
func NewServer(crudCtrl crud.Controller, baseURL string, pubsubSvc pubsub.Service) *WorkspaceServer {
	return newServer(crudCtrl, baseURL, pubsubSvc, NewTaskListeners(), AddOns{})
}

// The title, description and website match the registry manifest (serverManifest).
const (
	serverTitle        = "AgentRQ"
	serverWebsiteURL   = "https://agentrq.com"
	serverDescription  = "Task manager and orchestrator for AI agents"
	serverInstructions = "AgentRQ account server: every workspace, task and agent of the signed-in account. " +
		"Each workspace is one agent with its own mission; give it work by creating a task there rather than doing the work yourself.\n" +
		"Tools take {action, payload}; call `help` for a tool's actions and payloads before its first use.\n" +
		"- `workspace` list/get: what each agent is doing; create, fork, mergeFork.\n" +
		"- `task` create to delegate; messages to follow up; respond never answers permission requests.\n" +
		"- `memory`, `skills`: what a workspace knows, read-only.\n" +
		"- `events`, `workflows`: let one workspace's task start tasks in another.\n" +
		"- `machines`: agentrqd machines; launch or stop their agents.\n" +
		"- `pano`: markdown docs every workspace shares.\n" +
		"IDs come from list and get results; never guess one.\n" +
		"From a shell here, `npx -y @agentrq/agentrq-core@latest` runs each action; its `--attach` sends a file from disk and `attachment get` saves one, not base64.\n" +
		"The skill at skill://agentrq/SKILL.md (skills/list, resources/read) is the full supervisor guide."
)

func newServer(crudCtrl crud.Controller, baseURL string, pubsubSvc pubsub.Service, listeners *TaskListeners, addOns AddOns) *WorkspaceServer {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:        "agentrq",
		Title:       serverTitle,
		Description: serverDescription,
		Version:     config.Release(),
		WebsiteURL:  serverWebsiteURL,
		Icons: []mcp.Icon{
			{
				Source:   baseURL + "/agentrq.png",
				MIMEType: "image/png",
				Sizes:    []string{"512x512"},
			},
		},
	}, &mcp.ServerOptions{
		Instructions:       instructions(addOns),
		Capabilities:       skillsCapabilities(),
		SubscribeHandler:   subscribeNothing,
		UnsubscribeHandler: unsubscribeNothing,
	})

	// Stateless, unlike the per-workspace server, which pushes to its agent over
	// the SSE stream and so must keep sessions. Only a listen pushes here, on
	// the stream of its own request — and only a stateless transport may serve
	// revision 2026-07-28. Older revisions are served exactly as before.
	streamHandler := mcp.NewStreamableHTTPHandler(func(request *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true, TrustedHost: hosts.IsOwnHost, MaxRequestBodyBytes: int64(entity.AttachmentRequestMaxBytes())})

	ws := &WorkspaceServer{
		server:       srv,
		streamServer: streamHandler,
		crud:         crudCtrl,
		pano:         crudCtrl,
		baseURL:      baseURL,
		pubsub:       pubsubSvc,
		listeners:    listeners,
		skills:       skillsFor(addOns.Tools),
		addOns:       addOns,
	}

	ws.registerTools()
	listeners.serve(srv)
	return ws
}

// emitTelemetry reports a tool call or a resource/prompt read on
// PubSubTopicMCP, the same topic and event shape the per-workspace MCP server
// uses (see controller/mcp/event.go) — the telemetry controller's recordMCP
// switch doesn't care which server an MCPEvent came from.
//
// workspaceID is 0 when the call has no single workspace to attribute to
// (listWorkspaces, an account-wide machine tool, a resource or prompt read),
// mirroring the machine-action convention in controller/telemetry.
func (s *WorkspaceServer) emitTelemetry(ctx context.Context, action mcpevent.Action, toolOrMethod string, workspaceID int64) {
	if action == mcpevent.ActionMCPToolCall {
		mcpevent.NoteToolCall(ctx, toolOrMethod, workspaceID)
	}
	if s.pubsub == nil {
		return
	}
	s.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicMCP,
		Event: mcpevent.MCPEvent{
			Action:      action,
			WorkspaceID: workspaceID,
			UserID:      monoflake.IDFromBase62(getUserID(ctx)).Int64(),
			ToolName:    toolOrMethod,
			Method:      toolOrMethod,
			Actor:       2, // Agent — coremcp is reached only from a workspace's own agent session.
		},
	})
}

// emitToolError counts a call of one of this server's tools that failed.
func (s *WorkspaceServer) emitToolError(ctx context.Context, _ *mcp.CallToolRequest, call mcpevent.ToolCall) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCallError, call.Name, call.WorkspaceID)
}

func (s *WorkspaceServer) Handler() *mcp.StreamableHTTPHandler {
	return s.streamServer
}

// MCPServer returns the underlying MCP server for introspection — currently
// only controller/telemetry's SubActionID parity test, which lists what's
// actually registered rather than trusting a hand-typed copy of it. Not for
// handling requests directly; use Handler for that.
func (s *WorkspaceServer) MCPServer() *mcp.Server {
	return s.server
}

func textResponse(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: text,
			},
		},
	}
}

const errTitleRequired err = "title is required"

const errSinceRequired err = "since is required: an RFC3339 time, like 2026-10-26T09:00:00Z, or the now of your last changes call"

// errorResponse is a tool's failure as the agent reads it. The database's own
// error goes to the log only.
func errorResponse(err error) *mcp.CallToolResult {
	err = dberr.Public(err, "[coremcp] a tool call failed in the database")
	text := err.Error()
	var ongoing *entity.OngoingTaskError
	if errors.As(err, &ongoing) {
		text = apiMapper.FromOngoingTaskErrorToToolText(ongoing)
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: text,
			},
		},
	}
}

func jsonResponse(data interface{}) *mcp.CallToolResult {
	b, err := json.Marshal(data)
	if err != nil {
		return errorResponse(err)
	}
	return textResponse(string(b))
}

// Helper to extract user_id from context
func getUserID(ctx context.Context) string {
	if val := ctx.Value("user_id"); val != nil {
		if s, ok := val.(string); ok {
			return s
		}
	}
	return ""
}

// parseID parses a base62 string to int64, handling the case where it's already a numeric string
func parseID(str interface{}) int64 {
	if str == nil {
		return 0
	}
	s, ok := str.(string)
	if !ok || s == "" {
		return 0
	}
	return monoflake.IDFromBase62(s).Int64()
}

// ── Params Structs ────────────────────────────────────────────────────────────

type ListWorkspacesParams struct {
	IncludeArchived bool `json:"includeArchived,omitempty" jsonschema:"Include archived workspaces"`
	IncludeDetails  bool `json:"includeDetails,omitempty" jsonschema:"true returns every field of each workspace, its description and settings included. Default false: only id, name, forkOfId, workingDirectory and agent."`
}

type CreateWorkspaceParams struct {
	Name                 string         `json:"name" jsonschema:"The workspace's name, in kebab-case, at most 128 characters."`
	Description          *string        `json:"description,omitempty" jsonschema:"Its mission: what its agent is for."`
	NotificationSettings map[string]any `json:"notificationSettings,omitempty" jsonschema:"Its notification settings, as the web app stores them."`
	SelfLearningLoopNote *string        `json:"selfLearningLoopNote,omitempty" jsonschema:"A note its agent is asked to keep, about what it learned."`
}

type ForkWorkspaceParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace to fork (base62)"`
	Name        string `json:"name,omitempty" jsonschema:"Name for the fork in kebab-case, like other workspace names, at most 128 characters. Defaults to '<parent>-fork'"`
}

type MergeForkParams struct {
	WorkspaceID  string `json:"workspaceId" jsonschema:"The fork to merge back (base62)"`
	DeleteFolder bool   `json:"deleteFolder,omitempty" jsonschema:"Also delete the fork's folder on its machine. Its git branch is kept. Refused if that machine is offline. Default false"`
}

type GetWorkspaceParams struct {
	ID string `json:"id" jsonschema:"Workspace ID (base62 or integer)"`
}

type UpdateWorkspaceParams struct {
	ID                   string         `json:"id" jsonschema:"Workspace ID (base62)."`
	Name                 *string        `json:"name,omitempty" jsonschema:"A new name, in kebab-case, at most 128 characters."`
	Description          *string        `json:"description,omitempty" jsonschema:"A new mission."`
	NotificationSettings map[string]any `json:"notificationSettings,omitempty" jsonschema:"Notification settings to change, as the web app stores them; one left out stays as it is. channelSwitches, such as {\"email\": false}, turns single channels on or off. channels replaces the whole list; sent with channelSwitches, it counts only where no list is stored."`
	SelfLearningLoopNote *string        `json:"selfLearningLoopNote,omitempty" jsonschema:"A new self-learning note."`
}

type GetWorkspaceStatsParams struct {
	ID    string `json:"id" jsonschema:"Workspace ID (base62)."`
	Range string `json:"range" jsonschema:"Time range strictly in format '7d' or '30d'"`
	From  int64  `json:"from,omitempty" jsonschema:"Unix timestamp"`
	To    int64  `json:"to,omitempty" jsonschema:"Unix timestamp"`
}

type ListTasksParams struct {
	WorkspaceID          string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	Filter               string `json:"filter,omitempty" jsonschema:"Only tasks whose title or body contains it, ignoring case."`
	Status               string `json:"status,omitempty" jsonschema:"Only tasks with this status."`
	CreatedBy            string `json:"createdBy,omitempty" jsonschema:"Only tasks created by 'human' or 'agent'."`
	CreatedByWorkspaceID string `json:"createdByWorkspaceId,omitempty" jsonschema:"Only tasks delegated by this workspace (base62) through this tool's create."`
	AwaitingReply        bool   `json:"awaitingReply,omitempty" jsonschema:"true keeps only the tasks awaiting a reply: a question or permission request waiting on an open task, or an agent's last message ending in a question mark."`
	Limit                int    `json:"limit,omitempty" jsonschema:"Maximum number of tasks to return, default 5, capped at 50"`
	Offset               int    `json:"offset,omitempty" jsonschema:"Number of tasks to skip"`
	IncludeBody          bool   `json:"includeBody,omitempty" jsonschema:"true answers each task whole, its body included; left out, a summary of where each task stands."`
}

type ListAllTasksParams struct {
	Filter               string `json:"filter,omitempty" jsonschema:"Only tasks whose title or body contains it, ignoring case."`
	Status               string `json:"status,omitempty" jsonschema:"Only tasks with this status."`
	CreatedBy            string `json:"createdBy,omitempty" jsonschema:"Only tasks created by 'human' or 'agent'."`
	CreatedByWorkspaceID string `json:"createdByWorkspaceId,omitempty" jsonschema:"Only tasks delegated by this workspace (base62) through this tool's create."`
	AwaitingReply        bool   `json:"awaitingReply,omitempty" jsonschema:"true keeps only the tasks awaiting a reply: a question or permission request waiting on an open task, or an agent's last message ending in a question mark."`
	Limit                int    `json:"limit,omitempty" jsonschema:"Maximum number of tasks to return, default 5, capped at 50"`
	Offset               int    `json:"offset,omitempty" jsonschema:"Number of tasks to skip"`
	IncludeBody          bool   `json:"includeBody,omitempty" jsonschema:"true answers each task whole, its body included; left out, a summary of where each task stands."`
}

type CreateTaskParams struct {
	WorkspaceID    string                     `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	Title          string                     `json:"title" jsonschema:"The task's title, at most 255 characters."`
	Body           string                     `json:"body,omitempty" jsonschema:"The task's body: what is to be done."`
	Assignee       string                     `json:"assignee,omitempty" jsonschema:"enum: human, agent"`
	CronSchedule   string                     `json:"cronSchedule,omitempty" jsonschema:"A 5-field cron schedule (minute hour dom month dow) in UTC to run the task on. At most hourly: a single minute 0-59. It runs once only when hour, dom and month are single values too and dow is '*', e.g. '30 14 25 4 *'; every other schedule repeats, e.g. '0 9 1 */3 *'."`
	ParentID       string                     `json:"parentId,omitempty" jsonschema:"The task this one belongs under (base62)."`
	Attachments    []mcpevent.AttachmentParam `json:"attachments,omitempty" jsonschema:"Optional files for the task: {filename, mimeType, data (base64) or textContent (plain text)}. The server gives each its own id. Send files from the shell instead wherever npx is available: npx -y @agentrq/agentrq-core@latest task create <workspaceId> <title> --attach a.png. A file may be 4 MB unless the server is set otherwise, and all files of one call together little more."`
	BlockerTaskIDs []string                   `json:"blockerTaskIds,omitempty" jsonschema:"Tasks of any workspace (base62) that must be completed before an agent is given this one, at most 20. Not for a repeating schedule."`
	// AllowAllCommands is set with the task, never after: an agent task is
	// handed over as it is made, and a request its agent makes before a
	// second call switches it waits on the human.
	AllowAllCommands bool `json:"allowAllCommands,omitempty" jsonschema:"Let the task's agent run every command without asking for permission. Default: the workspace's setting."`
	// ClearContext is unlisted: workspaces start tasks on a clean slate by
	// default, and older supervisors still send it.
	ClearContext bool `json:"clearContext,omitempty" mcp:"unlisted"`
	Verbose      bool `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type GetTaskParams struct {
	WorkspaceID      string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID           string `json:"taskId" jsonschema:"The task's ID (base62)."`
	IncludeToolCalls bool   `json:"includeToolCalls,omitempty" jsonschema:"true adds the agent's tool calls, most of a busy task's size; without it toolCallCount still says how many there are. Default false."`
	MessagesSince    string `json:"messagesSince,omitempty" jsonschema:"Only the messages created after this time (RFC3339), like the createdAt of the last message you read."`
}

type TaskMessagesParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
	Since       string `json:"since,omitempty" jsonschema:"Only the messages after this one: a message id, like the id of the last message you read, or an RFC3339 time."`
	Before      string `json:"before,omitempty" jsonschema:"Only the messages before this one: a message id, like the id of the oldest message you have, to page back, or an RFC3339 time."`
	Limit       int    `json:"limit,omitempty" jsonschema:"At most this many messages, the newest ones; default 5, capped at 100."`
	MaxChars    int    `json:"maxChars,omitempty" jsonschema:"Cut each message's text to this many characters, marking the cut. Default 0, whole."`
}

type TaskChangesParams struct {
	Since                string `json:"since" jsonschema:"Only the tasks that changed after this RFC3339 time: the now of your last changes call, or when you started following."`
	WorkspaceID          string `json:"workspaceId,omitempty" jsonschema:"Only this workspace's tasks (base62)."`
	CreatedByWorkspaceID string `json:"createdByWorkspaceId,omitempty" jsonschema:"Only the tasks this workspace delegated through create (base62), such as your own workspace's."`
	Limit                int    `json:"limit,omitempty" jsonschema:"At most this many tasks, the least recently changed first; default 20, capped at 100."`
	ExcludeSelf          bool   `json:"excludeSelf,omitempty" jsonschema:"true leaves out what you wrote: a task changed only if someone else sent it a message or set its status. Use it to follow up."`
}

type RespondToTaskParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
	// Must match crud.ValidTaskResponseActions. `reject`, not `deny`.
	Action  string `json:"action" jsonschema:"enum: allow, allow_all, reject, text"`
	Text    string `json:"text,omitempty" jsonschema:"With action text, the reply to post."`
	Verbose bool   `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type ReplyToTaskParams struct {
	WorkspaceID string                     `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string                     `json:"taskId" jsonschema:"The task's ID (base62)."`
	Text        string                     `json:"text" jsonschema:"The message's text."`
	Attachments []mcpevent.AttachmentParam `json:"attachments,omitempty" jsonschema:"Optional files for the message: {filename, mimeType, data (base64) or textContent (plain text)}. The server gives each its own id. Send files from the shell instead wherever npx is available: npx -y @agentrq/agentrq-core@latest reply <workspaceId> <taskId> <text> --attach a.png. A file may be 4 MB unless the server is set otherwise, and all files of one call together little more."`
	Verbose     bool                       `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateTaskStatusParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
	// Must match crud.ValidTaskStatuses — a struct tag cannot be built from that
	// slice, so a test compares them instead.
	Status  string `json:"status" jsonschema:"enum: notstarted, ongoing, blocked, completed, rejected"`
	Verbose bool   `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateTaskOrderParams struct {
	WorkspaceID string  `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string  `json:"taskId" jsonschema:"The task's ID (base62)."`
	SortOrder   float64 `json:"sortOrder" jsonschema:"The task's new sort order: tasks are listed in ascending order."`
	Verbose     bool    `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateTaskAssigneeParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
	Assignee    string `json:"assignee" jsonschema:"enum: agent, human"`
	Verbose     bool   `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateTaskAllowAllParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
	AllowAll    bool   `json:"allowAll" jsonschema:"Whether the task's agent may run every command without asking."`
	Verbose     bool   `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateTaskBodyParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The ID (base62) of a not started task."`
	Body        string `json:"body" jsonschema:"The task's new body, its description, replacing the old one whole."`
	Verbose     bool   `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

type UpdateScheduledTaskParams struct {
	WorkspaceID  string  `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID       string  `json:"taskId" jsonschema:"The task's ID (base62)."`
	Title        *string `json:"title,omitempty" jsonschema:"The task's new title, at most 255 characters. Leave it out to keep the title."`
	Body         *string `json:"body,omitempty" jsonschema:"The task's new body. Leave it out to keep the body."`
	CronSchedule *string `json:"cronSchedule,omitempty" jsonschema:"The task's new 5-field cron schedule, in UTC. Leave it out to keep the schedule; an empty one removes it."`
	IsOneTime    bool    `json:"isOneTime,omitempty" jsonschema:"Ignored: the schedule says whether it is one-time."`
	Verbose      bool    `json:"verbose,omitempty" jsonschema:"true answers with the whole task, its body, messages and tool calls included; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

// DeleteTaskParams removes a task outright, attachments and messages with it.
//
// The supervisor could already create a scheduled task and revise it, but not
// retire one — which is only a gap until something has to *reconcile*. An
// extension that declares a nightly task, and is then uninstalled, has to be
// able to leave nothing behind; without this it could only abandon the schedule
// and hope somebody noticed.
type DeleteTaskParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID      string `json:"taskId" jsonschema:"The task's ID (base62)."`
}

type GetAttachmentParams struct {
	WorkspaceID  string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID       string `json:"taskId" jsonschema:"The task's ID (base62)."`
	AttachmentID string `json:"attachmentId" jsonschema:"The attachment's ID."`
	Format       string `json:"format,omitempty" jsonschema:"'url' (default) returns the attachment's public link when it has one, and its base64 content as data when it does not. 'base64' always returns the content. 'textContent' returns it as plain text, for a text file such as markdown or HTML."`
}

type ListMemoriesParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
}

type GetMemoryParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	Name        string `json:"name" jsonschema:"The memory's name, as memory action list reports it."`
}

type SearchSkillsParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace whose view of the skills to search (base62)."`
	Q           string `json:"q,omitempty" jsonschema:"Text to find in a skill's name or description, ignoring case; 3 to 256 characters. Leave it out to list every skill."`
	Limit       int    `json:"limit,omitempty" jsonschema:"How many skills to return, at most 100. Leave it out to return every match."`
	Offset      int    `json:"offset,omitempty" jsonschema:"How many matches to skip, for the next page."`
}

type GetSkillParams struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"The workspace whose skill to read (base62)."`
	URI         string `json:"uri" jsonschema:"The file to read, as skill://<name>/<path>. skill://<name> alone reads its SKILL.md."`
}

// ── Tool Definitions ──────────────────────────────────────────────────────────

func (s *WorkspaceServer) registerTools() {
	// Every tool takes an action and its payload — see tools.go and task.go.
	// The annotation is the most a tool's actions can do, so a tool with a
	// delete is destructive even for its reads.
	mcp.AddTool(s.server, &mcp.Tool{Name: "workspace", Description: workspaceToolDescription, Annotations: mcphint.Overwrite("Manage workspaces"), InputSchema: mcpevent.ActionInputSchema[WorkspaceToolParams](s.workspaceActions())}, s.handleWorkspaceTool)
	mcp.AddTool(s.server, &mcp.Tool{Name: "task", Description: taskToolDescription, Annotations: mcphint.Overwrite("Manage tasks"), InputSchema: mcpevent.ActionInputSchema[TaskParams](s.taskActions())}, s.handleTask)
	mcp.AddTool(s.server, &mcp.Tool{Name: "memory", Description: memoryToolDescription, Annotations: mcphint.Read("Read a workspace's memory"), InputSchema: mcpevent.ActionInputSchema[MemoryToolParams](s.memoryActions())}, s.handleMemoryTool)
	mcp.AddTool(s.server, &mcp.Tool{Name: "skills", Description: skillsToolDescription, Annotations: mcphint.Read("Read a workspace's skills"), InputSchema: mcpevent.ActionInputSchema[SkillsToolParams](s.skillsActions())}, s.handleSkillsTool)
	mcp.AddTool(s.server, &mcp.Tool{Name: "events", Description: eventsToolDescription, Annotations: mcphint.Overwrite("Manage events and triggers"), InputSchema: mcpevent.ActionInputSchema[EventsToolParams](s.eventsActions())}, s.handleEventsTool)
	mcp.AddTool(s.server, &mcp.Tool{Name: "workflows", Description: workflowsToolDescription, Annotations: mcphint.Overwrite("Manage workflows"), InputSchema: mcpevent.ActionInputSchema[WorkflowsToolParams](s.workflowsActions())}, s.handleWorkflowsTool)
	mcp.AddTool(s.server, &mcp.Tool{Name: "machines", Description: machinesToolDescription, Annotations: mcphint.Overwrite("Manage machines and agents"), InputSchema: mcpevent.ActionInputSchema[MachinesToolParams](s.machinesActions())}, s.handleMachinesTool)
	s.registerPanoTools()
	s.registerAddOns()
	mcp.AddTool(s.server, &mcp.Tool{Name: "help", Description: helpToolDescription, Annotations: mcphint.Read("How to call these tools")}, s.handleHelpTool)
	s.server.AddReceivingMiddleware(mcpevent.ActionToolsMiddleware(s.isActionTool, legacyTools))
	s.server.AddReceivingMiddleware(s.readOnlyToolsMiddleware)

	// Resources, prompts and skills — see resources.go, task_resources.go,
	// prompts.go and skills.go.
	s.registerResources()
	s.registerTaskResources()
	s.server.AddReceivingMiddleware(s.subscriptionsMiddleware)
	// Last, so outermost: it sees the refusals of every middleware above.
	s.server.AddReceivingMiddleware(mcpevent.ToolErrorsMiddleware(s.emitToolError))
	s.registerPrompts()
	s.registerSkills()
}

// ── Handlers ──────────────────────────────────────────────────────────────────

func (s *WorkspaceServer) handleListWorkspaces(ctx context.Context, req *mcp.CallToolRequest, args ListWorkspacesParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listWorkspaces", 0)
	userID := getUserID(ctx)
	if userID == "" {
		return errorResponse(context.Canceled), nil, nil
	}

	res, err := s.crud.ListWorkspaces(ctx, entity.ListWorkspacesRequest{
		UserID:          userID,
		IncludeArchived: args.IncludeArchived,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	activity, err := s.agentActivity(ctx, userID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	now := time.Now()
	for i := range res.Workspaces {
		s.fillAgent(&res.Workspaces[i], activity, now)
	}

	if !args.IncludeDetails {
		return textResponse(string(apiMapper.FromListWorkspacesResponseEntityToMCPSummaryResponse(res))), nil, nil
	}
	b := apiMapper.FromListWorkspacesResponseEntityToMCPResponse(res, s.workspaceMCPURL)
	return textResponse(string(b)), nil, nil
}

// notificationChanges reads a tool's notification settings, naming one of the
// wrong type: decoded past it, the call would report a success that changed
// nothing.
func notificationChanges(sent map[string]any) (*view.NotificationChanges, error) {
	// Decoded from JSON, so it encodes, and only a type can be wrong.
	b, _ := json.Marshal(sent)
	var changes view.NotificationChanges
	var wrong *json.UnmarshalTypeError
	if errors.As(json.Unmarshal(b, &changes), &wrong) {
		return nil, fmt.Errorf("notificationSettings.%s cannot be a %s", wrong.Field, wrong.Value)
	}
	return &changes, nil
}

const errChannelSwitchesOnCreate = notificationError("notificationSettings.channelSwitches is for updateWorkspace; send channels")

type notificationError string

func (e notificationError) Error() string { return string(e) }

func (s *WorkspaceServer) handleCreateWorkspace(ctx context.Context, req *mcp.CallToolRequest, args CreateWorkspaceParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createWorkspace", 0)
	userID := getUserID(ctx)
	workspace := entity.Workspace{
		Name: args.Name,
	}
	if args.Description != nil {
		workspace.Description = *args.Description
	}
	if args.SelfLearningLoopNote != nil {
		workspace.SelfLearningLoopNote = *args.SelfLearningLoopNote
	}

	if args.NotificationSettings != nil {
		changes, err := notificationChanges(args.NotificationSettings)
		if err != nil {
			return errorResponse(err), nil, nil
		}
		// Taken and not read, a new workspace would send nothing unnoticed.
		if changes.ChannelSwitches != nil {
			return errorResponse(errChannelSwitchesOnCreate), nil, nil
		}
		workspace.NotificationSettings, _ = apiMapper.FromNotificationChangesViewToEntity(changes)
	}

	res, err := s.crud.CreateWorkspace(ctx, entity.CreateWorkspaceRequest{
		UserID:    userID,
		Workspace: workspace,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	b := apiMapper.FromCreateWorkspaceResponseEntityToMCPResponse(res, s.workspaceMCPURL)
	return textResponse(string(b)), nil, nil
}

func (s *WorkspaceServer) handleForkWorkspace(ctx context.Context, req *mcp.CallToolRequest, args ForkWorkspaceParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "forkWorkspace", parseID(args.WorkspaceID))
	rq := apiMapper.FromMCPToForkWorkspaceRequestEntity(parseID(args.WorkspaceID), args.Name)
	if rq == nil {
		return errorResponse(errForkNameTooLong), nil, nil
	}
	rq.UserID = getUserID(ctx)
	res, err := s.crud.ForkWorkspace(ctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}

	b := apiMapper.FromForkWorkspaceResponseEntityToMCPResponse(res, s.workspaceMCPURL)
	return textResponse(string(b)), nil, nil
}

func (s *WorkspaceServer) handleMergeFork(ctx context.Context, req *mcp.CallToolRequest, args MergeForkParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "mergeFork", parseID(args.WorkspaceID))
	// The merge first stops the fork's agent, and this call would end with it,
	// half way.
	if id := parseID(args.WorkspaceID); id != 0 && id == entity.GetCallingSupervisor(ctx) {
		return errorResponse(errMergeSelf), nil, nil
	}
	res, err := s.forks.Merge(ctx, entity.MergeForkRequest{
		UserID:       getUserID(ctx),
		WorkspaceID:  parseID(args.WorkspaceID),
		DeleteFolder: args.DeleteFolder,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromMergeForkResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleGetWorkspace(ctx context.Context, req *mcp.CallToolRequest, args GetWorkspaceParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getWorkspace", parseID(args.ID))
	userID := getUserID(ctx)
	res, err := s.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{
		UserID: userID,
		ID:     parseID(args.ID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	activity, err := s.agentActivity(ctx, userID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	s.fillAgent(&res.Workspace, activity, time.Now())
	res.Workspace.Agent.Terminal = s.agentTerminal(ctx, userID, res.Workspace.ID, 0, true)

	b := apiMapper.FromGetWorkspaceResponseEntityToMCPResponse(res, s.workspaceMCPURL)
	return textResponse(string(b)), nil, nil
}

func (s *WorkspaceServer) handleUpdateWorkspace(ctx context.Context, req *mcp.CallToolRequest, args UpdateWorkspaceParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateWorkspace", parseID(args.ID))
	userID := getUserID(ctx)
	// Only what was sent: a workspace read here and sent back whole would
	// turn on again what was switched off in between.
	workspace := entity.Workspace{ID: parseID(args.ID)}
	keep := entity.KeptSettings{
		Name: args.Name == nil, Description: args.Description == nil, SelfLearningLoopNote: args.SelfLearningLoopNote == nil,
		// The tool sets none of these.
		AllowAllCommands: true, ClearContextDefault: true, InputSendDelaySeconds: true, WorkingDirectory: true,
	}
	if args.Name != nil {
		workspace.Name = *args.Name
	}
	if args.Description != nil {
		workspace.Description = *args.Description
	}
	if args.SelfLearningLoopNote != nil {
		workspace.SelfLearningLoopNote = *args.SelfLearningLoopNote
	}
	var switches map[string]bool
	if args.NotificationSettings != nil {
		changes, err := notificationChanges(args.NotificationSettings)
		if err != nil {
			return errorResponse(err), nil, nil
		}
		workspace.NotificationSettings, keep.Notifications = apiMapper.FromNotificationChangesViewToEntity(changes)
		switches = apiMapper.FromChannelSwitchesViewToEntity(changes.ChannelSwitches)
	}

	res, err := s.crud.UpdateWorkspace(ctx, entity.UpdateWorkspaceRequest{
		UserID:          userID,
		Workspace:       workspace,
		Keep:            keep,
		ChannelSwitches: switches,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if s.servers != nil {
		s.servers.UpdateMetadata(workspace.ID, res.Workspace.Name, res.Workspace.Description, res.Workspace.Icon)
	}

	b := apiMapper.FromUpdateWorkspaceResponseEntityToMCPResponse(&res.Workspace, s.workspaceMCPURL)
	return textResponse(string(b)), nil, nil
}

func (s *WorkspaceServer) handleGetWorkspaceStats(ctx context.Context, req *mcp.CallToolRequest, args GetWorkspaceStatsParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getWorkspaceStats", parseID(args.ID))
	userID := getUserID(ctx)
	rng := args.Range
	if rng == "" {
		rng = "7d"
	}

	res, err := s.crud.GetDetailedWorkspaceStats(ctx, entity.GetWorkspaceStatsRequest{
		UserID: userID,
		ID:     parseID(args.ID),
		Range:  rng,
		From:   args.From,
		To:     args.To,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return jsonResponse(res), nil, nil
}

func (s *WorkspaceServer) handleListTasks(ctx context.Context, req *mcp.CallToolRequest, args ListTasksParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listTasks", parseID(args.WorkspaceID))
	userID := getUserID(ctx)

	var statuses []string
	if args.Status != "" {
		statuses = []string{args.Status}
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 50 {
		limit = 50
	}

	asOf := time.Now()
	res, err := s.crud.ListTasks(ctx, entity.ListTasksRequest{
		AsOf:                 asOf,
		UserID:               userID,
		WorkspaceID:          parseID(args.WorkspaceID),
		Search:               args.Filter,
		CreatedByWorkspaceID: parseID(args.CreatedByWorkspaceID),
		Status:               statuses,
		CreatedBy:            args.CreatedBy,
		AwaitingReply:        args.AwaitingReply,
		PreloadReplyMessages: true,
		Limit:                limit,
		Offset:               args.Offset,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskList(args.IncludeBody, res, asOf), nil, nil
}

func (s *WorkspaceServer) handleListAllTasks(ctx context.Context, req *mcp.CallToolRequest, args ListAllTasksParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listAllTasks", 0)
	userID := getUserID(ctx)

	var statuses []string
	if args.Status != "" {
		statuses = []string{args.Status}
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 50 {
		limit = 50
	}

	asOf := time.Now()
	res, err := s.crud.ListTasks(ctx, entity.ListTasksRequest{
		AsOf:                 asOf,
		UserID:               userID,
		Search:               args.Filter,
		CreatedByWorkspaceID: parseID(args.CreatedByWorkspaceID),
		Status:               statuses,
		CreatedBy:            args.CreatedBy,
		AwaitingReply:        args.AwaitingReply,
		PreloadReplyMessages: true,
		Limit:                limit,
		Offset:               args.Offset,
		// WorkspaceID = 0 implies all
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskList(args.IncludeBody, res, asOf), nil, nil
}

func (s *WorkspaceServer) handleCreateTask(ctx context.Context, req *mcp.CallToolRequest, args CreateTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createTask", parseID(args.WorkspaceID))
	// Checked here because the controller now lets a title be left out, for
	// the interface's sake; an agent must still name what it asks for.
	if strings.TrimSpace(args.Title) == "" {
		return errorResponse(errTitleRequired), nil, nil
	}
	blockers, ok := apiMapper.FromTaskIDViewsToTaskIDs(args.BlockerTaskIDs)
	if !ok {
		return errorResponse(errInvalidBlockerID), nil, nil
	}
	userID := getUserID(ctx)
	assignee := args.Assignee
	if assignee == "" {
		assignee = "human" // default
	}

	res, err := s.crud.CreateTask(ctx, entity.CreateTaskRequest{
		UserID: userID,
		Task: entity.Task{
			WorkspaceID:      parseID(args.WorkspaceID),
			CreatedBy:        "agent",
			Title:            args.Title,
			Body:             args.Body,
			Assignee:         assignee,
			CronSchedule:     args.CronSchedule,
			ParentID:         parseID(args.ParentID),
			ClearContext:     args.ClearContext,
			AllowAllCommands: args.AllowAllCommands,
			Attachments:      mcpevent.ToEntityAttachments(args.Attachments),
			BlockerTaskIDs:   blockers,
		},
		BySupervisor: true,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromCreateTaskResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleGetTask(ctx context.Context, req *mcp.CallToolRequest, args GetTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getTask", parseID(args.WorkspaceID))
	since, err := parseSince("messagesSince", args.MessagesSince)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	userID := getUserID(ctx)
	res, err := s.crud.GetTask(ctx, entity.GetTaskRequest{
		UserID:      userID,
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if !args.IncludeToolCalls {
		res.Task.ToolCalls = nil
	}
	state := replyState(res.Task, time.Now())
	res.Task.Messages = withoutCards(messagesAfter(res.Task.Messages, since))

	return textResponse(string(apiMapper.FromGetTaskResponseEntityToMCPResponse(res, state))), nil, nil
}

// handleTaskMessages answers what a task's thread says, oldest first, without
// the tool calls and agent telemetry that make up most of a get.
func (s *WorkspaceServer) handleTaskMessages(ctx context.Context, req *mcp.CallToolRequest, args TaskMessagesParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getTaskMessages", parseID(args.WorkspaceID))
	since, err := parseMessageCursor("since", args.Since)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	before, err := parseMessageCursor("before", args.Before)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	res, err := s.crud.GetTask(ctx, entity.GetTaskRequest{
		UserID:      getUserID(ctx),
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	msgs := slices.DeleteFunc(textMessages(res.Task.Messages), func(m entity.Message) bool {
		return !since.after(m) || !before.before(m)
	})
	total := len(msgs)
	limit := args.Limit
	if limit <= 0 {
		limit = defaultTaskMessages
	}
	limit = min(limit, maxTaskMessages)
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	truncateMessages(msgs, args.MaxChars)
	return textResponse(string(apiMapper.FromTaskEntityToTaskMessagesMCPResponse(res.Task, msgs, total))), nil, nil
}

func (s *WorkspaceServer) handleRespondToTask(ctx context.Context, req *mcp.CallToolRequest, args RespondToTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "respondToTask", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	if args.Action == "allow" || args.Action == "allow_all" {
		// Starting the task would read as having allowed the request.
		res, err := s.crud.GetTask(ctx, entity.GetTaskRequest{UserID: userID, WorkspaceID: parseID(args.WorkspaceID), TaskID: parseID(args.TaskID)})
		if err != nil {
			return errorResponse(err), nil, nil
		}
		if permissionWaits(res.Task) {
			return errorResponse(errPermissionWaits), nil, nil
		}
	}
	res, err := s.crud.RespondToTask(ctx, entity.RespondToTaskRequest{
		UserID:       userID,
		WorkspaceID:  parseID(args.WorkspaceID),
		TaskID:       parseID(args.TaskID),
		Action:       args.Action,
		Text:         args.Text,
		BySupervisor: true,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromRespondToTaskResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleReplyToTask(ctx context.Context, req *mcp.CallToolRequest, args ReplyToTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "replyToTask", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.ReplyToTask(ctx, entity.ReplyToTaskRequest{
		UserID:       userID,
		WorkspaceID:  parseID(args.WorkspaceID),
		TaskID:       parseID(args.TaskID),
		Text:         args.Text,
		Attachments:  mcpevent.ToEntityAttachments(args.Attachments),
		BySupervisor: true,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, res.MessageID, func() []byte { return apiMapper.FromReplyToTaskResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleUpdateTaskStatus(ctx context.Context, req *mcp.CallToolRequest, args UpdateTaskStatusParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateTaskStatus", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{
		UserID:       userID,
		WorkspaceID:  parseID(args.WorkspaceID),
		TaskID:       parseID(args.TaskID),
		Status:       args.Status,
		BySupervisor: true,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateTaskStatusResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleUpdateTaskOrder(ctx context.Context, req *mcp.CallToolRequest, args UpdateTaskOrderParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateTaskOrder", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.UpdateTaskOrder(ctx, entity.UpdateTaskOrderRequest{
		UserID:      userID,
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
		SortOrder:   args.SortOrder,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateTaskOrderResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleUpdateTaskAssignee(ctx context.Context, req *mcp.CallToolRequest, args UpdateTaskAssigneeParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateTaskAssignee", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.UpdateTaskAssignee(ctx, entity.UpdateTaskAssigneeRequest{
		UserID:      userID,
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
		Assignee:    args.Assignee,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateTaskAssigneeResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleUpdateTaskAllowAll(ctx context.Context, req *mcp.CallToolRequest, args UpdateTaskAllowAllParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateTaskAllowAll", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.UpdateTaskAllowAllCommands(ctx, entity.UpdateTaskAllowAllCommandsRequest{
		UserID:           userID,
		WorkspaceID:      parseID(args.WorkspaceID),
		TaskID:           parseID(args.TaskID),
		AllowAllCommands: args.AllowAll,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateTaskAllowAllCommandsResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleUpdateTaskBody(ctx context.Context, req *mcp.CallToolRequest, args UpdateTaskBodyParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateTaskBody", parseID(args.WorkspaceID))
	if args.Body == "" {
		return errorResponse(errBodyRequired), nil, nil
	}
	res, err := s.crud.UpdateTaskBody(ctx, entity.UpdateTaskBodyRequest{
		UserID:      getUserID(ctx),
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
		Body:        args.Body,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateTaskBodyResponseEntityToHTTPResponse(res) }), nil, nil
}

// sentText is a field as it was sent, "" when it was left out.
func sentText(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func (s *WorkspaceServer) handleUpdateScheduledTask(ctx context.Context, req *mcp.CallToolRequest, args UpdateScheduledTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateScheduledTask", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.UpdateScheduledTask(ctx, entity.UpdateScheduledTaskRequest{
		UserID:       userID,
		WorkspaceID:  parseID(args.WorkspaceID),
		TaskID:       parseID(args.TaskID),
		Title:        sentText(args.Title),
		Body:         sentText(args.Body),
		CronSchedule: sentText(args.CronSchedule),
		// This tool sets no more than these: the rest is left as stored.
		KeepRunSettings: true,
		Keep:            entity.KeptSchedule{Title: args.Title == nil, Body: args.Body == nil, CronSchedule: args.CronSchedule == nil},
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateScheduledTaskResponseEntityToHTTPResponse(res) }), nil, nil
}

func (s *WorkspaceServer) handleDeleteTask(ctx context.Context, req *mcp.CallToolRequest, args DeleteTaskParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "deleteTask", parseID(args.WorkspaceID))
	if _, err := s.crud.DeleteTask(ctx, entity.DeleteTaskRequest{
		UserID:      getUserID(ctx),
		WorkspaceID: parseID(args.WorkspaceID),
		TaskID:      parseID(args.TaskID),
	}); err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse("task deleted"), nil, nil
}

func (s *WorkspaceServer) handleGetAttachment(ctx context.Context, req *mcp.CallToolRequest, args GetAttachmentParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getAttachment", parseID(args.WorkspaceID))
	format, err := mcpevent.AttachmentFormat(args.Format)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	userID := getUserID(ctx)
	res, err := s.crud.GetAttachment(ctx, entity.GetAttachmentRequest{
		UserID:       userID,
		WorkspaceID:  parseID(args.WorkspaceID),
		TaskID:       parseID(args.TaskID),
		AttachmentID: args.AttachmentID,
		LinkOnly:     format == mcpevent.AttachmentFormatURL,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	out := mcpevent.AttachmentView{Filename: res.Filename, MimeType: res.MimeType}
	if format == mcpevent.AttachmentFormatURL && res.URL != "" {
		out.URL = res.URL
	} else if err := out.SetContent(format, res.Data); err != nil {
		return errorResponse(err), nil, nil
	}
	return jsonResponse(out), nil, nil
}

func (s *WorkspaceServer) handleListMemories(ctx context.Context, req *mcp.CallToolRequest, args ListMemoriesParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listMemories", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.ListMemories(ctx, entity.ListMemoriesRequest{
		UserID:      userID,
		WorkspaceID: parseID(args.WorkspaceID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	b := apiMapper.FromListMemoriesResponseEntityToHTTPResponse(res)
	return textResponse(string(b)), nil, nil
}

func (s *WorkspaceServer) handleSearchSkills(ctx context.Context, req *mcp.CallToolRequest, args SearchSkillsParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "searchSkills", parseID(args.WorkspaceID))
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	res, err := s.crud.SearchSkills(ctx, entity.SearchSkillsRequest{
		UserID:      getUserID(ctx),
		WorkspaceID: parseID(args.WorkspaceID),
		Query:       args.Q,
		Limit:       args.Limit,
		Offset:      args.Offset,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromSearchSkillsResponseEntityToHTTPResponse(res))), nil, nil
}

// handleGetSkill returns one file with its skill's metadata; for a SKILL.md,
// the metadata lists the skill's other files too, as loadSkill's footer does
// on the workspace server.
func (s *WorkspaceServer) handleGetSkill(ctx context.Context, req *mcp.CallToolRequest, args GetSkillParams) (*mcp.CallToolResult, any, error) {
	workspaceID := parseID(args.WorkspaceID)
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getSkill", workspaceID)
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	name, p, err := skill.ParseURI(args.URI)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if p == "" {
		p = skill.FileName
	}
	userID := getUserID(ctx)
	res, err := s.crud.GetSkillFile(ctx, entity.GetSkillFileRequest{UserID: userID, WorkspaceID: workspaceID, Name: name, Path: p})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if p == skill.FileName {
		meta, err := s.crud.GetSkill(ctx, entity.GetSkillRequest{UserID: userID, WorkspaceID: workspaceID, Name: name})
		if err != nil {
			return errorResponse(err), nil, nil
		}
		res.Skill.Files = meta.Skill.Files
	}
	return textResponse(string(apiMapper.FromGetSkillFileResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleGetMemory(ctx context.Context, req *mcp.CallToolRequest, args GetMemoryParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getMemory", parseID(args.WorkspaceID))
	userID := getUserID(ctx)
	res, err := s.crud.GetMemory(ctx, entity.GetMemoryRequest{
		UserID:      userID,
		WorkspaceID: parseID(args.WorkspaceID),
		Name:        args.Name,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}

	b := apiMapper.FromGetMemoryResponseEntityToHTTPResponse(res)
	return textResponse(string(b)), nil, nil
}
