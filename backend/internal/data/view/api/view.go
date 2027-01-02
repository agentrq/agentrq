// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"time"
)

type (
	// Workspace views

	Workspace struct {
		ID                   string                `json:"id"`
		CreatedAt            time.Time             `json:"createdAt"`
		UpdatedAt            time.Time             `json:"updatedAt"`
		Name                 string                `json:"name"`
		Description          string                `json:"description"`
		ArchivedAt           *time.Time            `json:"archivedAt,omitempty"`
		Icon                 string                `json:"icon,omitempty"`
		NotificationSettings *NotificationSettings `json:"notificationSettings,omitempty"`
		AgentConnected       bool                  `json:"agentConnected"`
		AgentAsking          bool                  `json:"agentAsking,omitempty"`
		NoAnswerSince        *time.Time            `json:"noAnswerSince,omitempty"`
		NoAnswerSessionID    string                `json:"noAnswerSessionId,omitempty"`
		NoAnswerTaskIDs      []string              `json:"noAnswerTaskIds,omitempty"`
		Agent                *AgentState           `json:"agent,omitempty"`
		AgentSupportsStop    bool                  `json:"agentSupportsStop"`
		AgentEndsTurns       bool                  `json:"agentEndsTurns"` // every agent connected ends each turn with the usage footer
		AgentModels          *AgentModels          `json:"agentModels,omitempty"`
		AgentEffort          *AgentEffort          `json:"agentEffort,omitempty"`
		AgentCommands        *AgentCommands        `json:"agentCommands,omitempty"`
		AgentClient          *AgentClient          `json:"agentClient,omitempty"`
		// Agents is every agent attached right now, AgentClient first among
		// them; omitted when none is.
		Agents           []AgentClient `json:"agents,omitempty"`
		MCPURL           string        `json:"mcpUrl"`
		MCPToken         string        `json:"mcpToken,omitempty"`
		AutoAllowedTools []string      `json:"autoAllowedTools,omitempty"`
		AllowAllCommands bool          `json:"allowAllCommands"`
		// ClearContextDefault is what a new task's clearContext starts as.
		ClearContextDefault   bool          `json:"clearContextDefault"`
		SelfLearningLoopNote  string        `json:"selfLearningLoopNote,omitempty"`
		InputSendDelaySeconds int           `json:"inputSendDelaySeconds"`
		WorkingDirectory      string        `json:"workingDirectory,omitempty"`
		Slack                 *SlackConfig  `json:"slack,omitempty"`
		ForkOfID              string        `json:"forkOfId,omitempty"`
		ForkOf                *WorkspaceRef `json:"forkOf,omitempty"`
		ForkCount             int           `json:"forkCount,omitempty"`
		UnfinishedTasks       int           `json:"unfinishedTasks,omitempty"`
		// TeamTexts is the mission and self-learning note of each team
		// workspace it is shared into, oldest first; only on a single read.
		TeamTexts []WorkspaceTeamText `json:"teamTexts,omitempty"`
	}

	// WorkspaceTeamText is a team workspace's mission and self-learning
	// note; missionInUse and selfLearningLoopNoteInUse mark the ones the
	// workspace's agent gets in place of its own.
	WorkspaceTeamText struct {
		TeamID                    string `json:"teamId"`
		TeamName                  string `json:"teamName"`
		TeamWorkspaceID           string `json:"teamWorkspaceId"`
		Name                      string `json:"name"`
		Mission                   string `json:"mission"`
		SelfLearningLoopNote      string `json:"selfLearningLoopNote"`
		MissionInUse              bool   `json:"missionInUse"`
		SelfLearningLoopNoteInUse bool   `json:"selfLearningLoopNoteInUse"`
	}

	// AgentState is what a workspace's agent is doing, for the supervisor:
	// running, idle, paused (a usage limit) or offline.
	AgentState struct {
		State          string         `json:"state"`
		PausedUntil    *time.Time     `json:"pausedUntil,omitempty"`
		MachineID      string         `json:"machineId,omitempty"`
		Model          string         `json:"model,omitempty"`
		TaskID         string         `json:"taskId,omitempty"`
		LastActivityAt *time.Time     `json:"lastActivityAt,omitempty"`
		NoAnswerSince  *time.Time     `json:"noAnswerSince,omitempty"`
		Terminal       *AgentTerminal `json:"terminal,omitempty"`
	}

	// AgentTerminal is what an agent's terminal showed, as plain text.
	AgentTerminal struct {
		Note         string     `json:"note"`
		Question     string     `json:"question,omitempty"`
		LastScreen   string     `json:"lastScreen,omitempty"`
		LastScreenAt *time.Time `json:"lastScreenAt,omitempty"`
	}

	// WorkspaceSummary is a workspace in the supervisor's short list.
	WorkspaceSummary struct {
		ID               string      `json:"id"`
		Name             string      `json:"name"`
		ForkOfID         string      `json:"forkOfId,omitempty"`
		WorkingDirectory string      `json:"workingDirectory,omitempty"`
		Agent            *AgentState `json:"agent,omitempty"`
	}
	ListWorkspaceSummariesResponse struct {
		Workspaces []WorkspaceSummary `json:"workspaces"`
	}

	// WorkspaceRef names another workspace.
	WorkspaceRef struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	ForkWorkspaceRequest struct {
		Name string `json:"name"`
	}

	ResetWorkspaceIDRequest struct {
		SkipUncopiedFiles bool `json:"skipUncopiedFiles"`
	}

	MergeForkRequest struct {
		DeleteFolder bool `json:"deleteFolder"`
	}

	MergeForkResponse struct {
		ParentID   string `json:"parentId"`
		MovedTasks int    `json:"movedTasks"`
	}

	// ResetWorkspaceIDResponse is the new id a workspace was given.
	ResetWorkspaceIDResponse struct {
		ID string `json:"id"`
	}

	// AgentModels is what the connected agent can switch between. Omitted
	// entirely when no agent is connected or none has reported any, so a client
	// can treat its presence as "a choice exists".
	AgentModels struct {
		ConfigID     string       `json:"configId"`
		CurrentModel string       `json:"currentModel,omitempty"`
		Models       []AgentModel `json:"models"`
		// CanSet says whether choosing one of these would do anything. A
		// client shows a picker only when it is true; false is an agent that
		// reports what it is running but cannot be told to change it.
		CanSet bool `json:"canSet"`
	}

	AgentModel struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Current     bool   `json:"current,omitempty"`
		Group       string `json:"group,omitempty"`
	}

	// AgentEffort is the reasoning level the connected agent offers. Omitted
	// when it offers none, as after a switch to a model without levels.
	AgentEffort struct {
		ConfigID      string             `json:"configId"`
		CurrentEffort string             `json:"currentEffort,omitempty"`
		Efforts       []AgentEffortLevel `json:"efforts"`
		CanSet        bool               `json:"canSet"`
	}

	AgentEffortLevel struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}

	// AgentMode is the mode an agent's session is in, and the ones a person
	// may pick: only those that ask before a tool runs. Omitted when it
	// offers none.
	AgentMode struct {
		CurrentMode string            `json:"currentMode,omitempty"`
		Modes       []AgentModeOption `json:"modes"`
	}

	AgentModeOption struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}

	// AgentCommands is the set of slash commands the connected agent offers.
	// Omitted entirely when no agent is connected or none has reported any, so
	// a client can treat its presence as "there is a menu to show".
	AgentCommands struct {
		Commands []AgentCommand `json:"commands"`
	}

	AgentCommand struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Hint        string `json:"hint,omitempty"`
	}

	// AgentClient names what is attached to the workspace right now. Omitted
	// when nothing is connected, so a client can read its presence the same way
	// it reads agentConnected.
	AgentClient struct {
		// Agent is the id a launch names it by: `codex-acp`, `claude-code`.
		Agent   string `json:"agent,omitempty"`
		Name    string `json:"name"`
		Title   string `json:"title,omitempty"`
		Version string `json:"version,omitempty"`
		// What this agent's own session offers, on an entry of agents.
		Models   *AgentModels   `json:"models,omitempty"`
		Effort   *AgentEffort   `json:"effort,omitempty"`
		Mode     *AgentMode     `json:"mode,omitempty"`
		Commands *AgentCommands `json:"commands,omitempty"`
	}

	SlackConfig struct {
		Enabled     bool   `json:"enabled"`
		Installed   bool   `json:"installed"`
		ChannelID   string `json:"channelId,omitempty"`
		ChannelName string `json:"channelName,omitempty"`
		AutoCreated bool   `json:"autoCreated,omitempty"`
		ClientID    string `json:"clientId,omitempty"`
		AuthURL     string `json:"authUrl,omitempty"`
	}

	NotificationSettings struct {
		TaskCreated         bool     `json:"taskCreated"`
		TaskStatusUpdated   bool     `json:"taskStatusUpdated"`
		TaskReceivedMessage bool     `json:"taskReceivedMessage"`
		WorkspaceArchived   bool     `json:"workspaceArchived"`
		WorkspaceUnarchived bool     `json:"workspaceUnarchived"`
		AgentNeedsInput     bool     `json:"agentNeedsInput"`
		Channels            []string `json:"channels"` // e.g. ["email"]
	}

	CreateWorkspaceRequest struct {
		Workspace Workspace `json:"workspace"`
	}

	CreateWorkspaceResponse struct {
		Workspace Workspace `json:"workspace"`
	}

	UpdateWorkspaceRequest struct {
		Workspace WorkspaceChanges `json:"workspace"`
	}

	// WorkspaceChanges is what a change to a workspace carries: a setting
	// left out stays as it is, and one sent empty is emptied. An empty icon
	// keeps the icon.
	WorkspaceChanges struct {
		Name                  *string              `json:"name"`
		Description           *string              `json:"description"`
		Icon                  string               `json:"icon"`
		NotificationSettings  *NotificationChanges `json:"notificationSettings"`
		AutoAllowedTools      []string             `json:"autoAllowedTools"`
		AllowAllCommands      *bool                `json:"allowAllCommands"`
		ClearContextDefault   *bool                `json:"clearContextDefault"`
		SelfLearningLoopNote  *string              `json:"selfLearningLoopNote"`
		InputSendDelaySeconds *int                 `json:"inputSendDelaySeconds"`
		WorkingDirectory      *string              `json:"workingDirectory"`
	}

	// NotificationChanges is what a change carries of the notification
	// settings: a switch left out stays as it is, and so do the channels.
	// ChannelSwitches turns single channels on or off and leaves the rest;
	// Channels then only stands where no list is stored, and is what an
	// older server reads.
	NotificationChanges struct {
		TaskCreated         *bool    `json:"taskCreated"`
		TaskStatusUpdated   *bool    `json:"taskStatusUpdated"`
		TaskReceivedMessage *bool    `json:"taskReceivedMessage"`
		WorkspaceArchived   *bool    `json:"workspaceArchived"`
		WorkspaceUnarchived *bool    `json:"workspaceUnarchived"`
		AgentNeedsInput     *bool    `json:"agentNeedsInput"`
		Channels            []string `json:"channels"`

		ChannelSwitches map[string]*bool `json:"channelSwitches"`
	}

	GetWorkspaceResponse struct {
		Workspace Workspace `json:"workspace"`
		// UpdatesKeepOmitted says an update of the workspace keeps every
		// setting it leaves out. A client that does not see it, on an older
		// server, sends them all.
		UpdatesKeepOmitted bool `json:"updatesKeepOmitted,omitempty"`
	}

	ListWorkspacesResponse struct {
		Workspaces []Workspace `json:"workspaces"`
		// HasArchived is whether the account has an archived workspace, listed
		// or not. Only the REST answer says it.
		HasArchived *bool `json:"hasArchived,omitempty"`
	}

	// Task views

	Attachment struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
		MimeType string `json:"mimeType"`
		Data     string `json:"data"` // base64
		// URL is the file's public link, when attachments are kept in S3.
		URL string `json:"url,omitempty"`
	}

	Message struct {
		ID        string    `json:"id"`
		CreatedAt time.Time `json:"createdAt"`
		TaskID    string    `json:"taskId"`
		UserID    string    `json:"userId"`
		Sender    string    `json:"sender"`
		// ByUserID is the signed-in person who wrote a person's message, or who
		// answered an agent's card.
		ByUserID    string       `json:"byUserId,omitempty"`
		Text        string       `json:"text"`
		Attachments []Attachment `json:"attachments,omitempty"`
		Metadata    any          `json:"metadata,omitempty"`
		// Agent, AgentModel and AgentEffort name the agent that wrote the
		// message, the model it ran and its reasoning level, as far as it
		// said.
		Agent       string `json:"agent,omitempty"`
		AgentModel  string `json:"agentModel,omitempty"`
		AgentEffort string `json:"agentEffort,omitempty"`
		// ClientKey is the key its sender gave the message.
		ClientKey string `json:"clientKey,omitempty"`
		// WaitsForAgent says the agent is not known to have the message yet.
		WaitsForAgent bool `json:"waitsForAgent,omitempty"`
		// NotDelivered says a Stop kept the message from the agent; the
		// person can send it.
		NotDelivered bool `json:"notDelivered,omitempty"`
	}

	// Status: "auto_allowed" | "pending" | "allowed" | "denied" | "running" |
	// "completed" | "failed" | "cancelled"; Output is what a failed call said.
	ToolCall struct {
		ID           string    `json:"id"`
		CreatedAt    time.Time `json:"createdAt"`
		TaskID       string    `json:"taskId"`
		ToolName     string    `json:"toolName"`
		Description  string    `json:"description,omitempty"`
		InputPreview string    `json:"inputPreview,omitempty"`
		Status       string    `json:"status"`
		Output       string    `json:"output,omitempty"`
	}

	// ToolCallUpdated is a toolCall.updated stream event: one tool call made or
	// answered, for the client to upsert into its task.
	ToolCallUpdated struct {
		WorkspaceID string   `json:"workspaceId"`
		ToolCall    ToolCall `json:"toolCall"`
	}

	// ToolCallActivity is a toolCall.activity stream event: what one recorded
	// tool call of a native agent shows as it runs and when it ends. It is
	// streamed only, never stored, so a page opened later never sees it.
	ToolCallActivity struct {
		WorkspaceID string             `json:"workspaceId"`
		TaskID      string             `json:"taskId"`
		ToolCallID  string             `json:"toolCallId"`
		Kind        string             `json:"kind,omitempty"`
		Status      string             `json:"status"`
		Locations   []ToolCallLocation `json:"locations,omitempty"`
		Output      string             `json:"output,omitempty"`
		Diff        string             `json:"diff,omitempty"`
		Added       int                `json:"added,omitempty"`
		Removed     int                `json:"removed,omitempty"`
	}

	// ToolCallLocation is a file a tool call touches, and the line when it
	// names one.
	ToolCallLocation struct {
		Path string `json:"path"`
		Line *int   `json:"line,omitempty"`
	}

	// TaskPlan is the plan a task's agent works to, as markdown. Its id is
	// the task's; version counts the agent's updates.
	TaskPlan struct {
		ID        string    `json:"id"`
		Content   string    `json:"content"`
		Version   int64     `json:"version"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
	}

	// GetTaskPlanResponse is a task's plan, or null when it has none.
	GetTaskPlanResponse struct {
		Plan *TaskPlan `json:"plan"`
	}

	// TaskPlanUpdated is a taskPlan.updated stream event: a task's plan
	// written or replaced, or withdrawn when Plan is null.
	TaskPlanUpdated struct {
		WorkspaceID string    `json:"workspaceId"`
		TaskID      string    `json:"taskId"`
		Plan        *TaskPlan `json:"plan"`
	}

	// CreatedBy: "human" | "agent"
	// Status:    "notstarted" | "ongoing" | "completed" | "rejected" | "cron" | "blocked" | "paused"
	Task struct {
		ID        string    `json:"id"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`

		WorkspaceID string       `json:"workspaceId"`
		CreatedBy   string       `json:"createdBy"`
		Assignee    string       `json:"assignee"`
		Status      string       `json:"status"`
		Title       string       `json:"title"`
		Body        string       `json:"body"`
		Response    string       `json:"response,omitempty"`
		ReplyText   string       `json:"replyText,omitempty"`
		Attachments []Attachment `json:"attachments,omitempty"`
		Metadata    any          `json:"metadata,omitempty"`
		Messages    []Message    `json:"messages,omitempty"`
		ToolCalls   []ToolCall   `json:"toolCalls,omitempty"`
		// ToolCallCount counts them all; a task carries only its latest.
		ToolCallCount int64  `json:"toolCallCount,omitempty"`
		CronSchedule  string `json:"cronSchedule,omitempty"`
		// MissedAt is when a one-time task that was never started was due: no
		// server ran then, or for a day after.
		MissedAt         *time.Time `json:"missedAt,omitempty"`
		ParentID         string     `json:"parentId,omitempty"`
		SortOrder        float64    `json:"sortOrder"`
		AllowAllCommands bool       `json:"allowAllCommands"`
		// ClearContext asks the backend to send /clear down the agent's
		// terminal before it pushes this task, so the task starts on a clean
		// context rather than on whatever the last one left behind.
		ClearContext bool   `json:"clearContext"`
		EventID      string `json:"eventId,omitempty"`
		// WorkflowID runs a whole named pipeline on completion instead of
		// firing a single event. Choosing one also sets EventID to that
		// workflow's start event, so CompletionTriggerType records which of the
		// two the author actually picked.
		WorkflowID            string `json:"workflowId,omitempty"`
		CompletionTriggerType int16  `json:"completionTriggerType,omitempty"`
		// CreatedByWorkspaceID is the workspace that delegated the task through
		// the supervisor's task tool.
		CreatedByWorkspaceID string `json:"createdByWorkspaceId,omitempty"`
		// CreatedByUserID is the signed-in person who created the task.
		CreatedByUserID string `json:"createdByUserId,omitempty"`
		// Agent is the agent that last changed the task's status, as it
		// named itself: the one working on it, or the one that did.
		// AgentModel and AgentEffort are the model and reasoning level it ran
		// then, as far as it said.
		Agent       string `json:"agent,omitempty"`
		AgentModel  string `json:"agentModel,omitempty"`
		AgentEffort string `json:"agentEffort,omitempty"`
		// ChosenAgent, ChosenModel, ChosenEffort and ChosenMode are the agent,
		// model, reasoning level and session mode the task was created to run
		// on; empty for none.
		ChosenAgent  string `json:"chosenAgent,omitempty"`
		ChosenModel  string `json:"chosenModel,omitempty"`
		ChosenEffort string `json:"chosenEffort,omitempty"`
		ChosenMode   string `json:"chosenMode,omitempty"`
		// Timing is what the task's card shows, in a task list only.
		Timing *TaskListTiming `json:"timing,omitempty"`
		// AgentNote is the workspace's note the agent was last handed the
		// task with, on the single-task read; absent when none was recorded.
		AgentNote *string `json:"agentNote,omitempty"`
		// WaitingOn is how many tasks this one waits on are not completed; left
		// out when it was not looked up, which says nothing of it.
		WaitingOn *int `json:"waitingOn,omitempty"`
	}

	// TaskStatusChange is the "task.status" stream event: an agent moving a
	// task between statuses. Published only for the agent's own change, so the
	// browser can announce it without diffing every task.updated.
	TaskStatusChange struct {
		TaskID      string `json:"taskId"`
		WorkspaceID string `json:"workspaceId"`
		Title       string `json:"title"`
		From        string `json:"from"`
		To          string `json:"to"`
	}

	CreateTaskRequest struct {
		Task Task `json:"task"`
		// PanoDocID links the new task to a Pano doc, as it is created.
		PanoDocID string `json:"panoDocId,omitempty"`
		// BlockerTaskIDs are the tasks the new one waits on.
		BlockerTaskIDs []string `json:"blockerTaskIds,omitempty"`
	}

	CreateTaskResponse struct {
		Task Task `json:"task"`
	}

	GetTaskResponse struct {
		Task             Task                  `json:"task"`
		StateTransitions []TaskStateTransition `json:"stateTransitions"`
		Timing           TaskTiming            `json:"timing"`
		PanoDocs         []TaskPanoDoc         `json:"panoDocs,omitempty"`
		// BlockedBy are the tasks it waits on, and Blocks those waiting on it.
		BlockedBy  []TaskBlocker `json:"blockedBy,omitempty"`
		Blocks     []TaskBlocker `json:"blocks,omitempty"`
		AgentDraft *AgentDraft   `json:"agentDraft,omitempty"`
		// UpdatesKeepOmitted says an edit of the task's schedule may name only
		// what it changes, with keepOmitted.
		UpdatesKeepOmitted bool `json:"updatesKeepOmitted,omitempty"`
	}

	// AgentDraft is the answer a native agent is still writing, so a page
	// opened mid-turn shows it; absent between turns.
	AgentDraft struct {
		Turn    int64  `json:"turn"`
		Text    string `json:"text"`
		Thought string `json:"thought,omitempty"`
	}

	// TaskPanoDoc is a Pano doc linked to a task.
	TaskPanoDoc struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}

	ListTaskToolCallsResponse struct {
		ToolCalls []ToolCall `json:"toolCalls"`
	}

	// SupervisorTask is a task as the supervisor's task tool lists and gets
	// it: with whether it awaits a reply, and who spoke last in its
	// conversation, and when.
	SupervisorTask struct {
		Task
		AwaitingReply bool       `json:"awaitingReply"`
		LastMessageAt *time.Time `json:"lastMessageAt,omitempty"`
		LastMessageBy string     `json:"lastMessageBy,omitempty"`
	}

	// GetTaskOverviewResponse is each workspace's task counts and the first
	// few tasks of its Active list, for the workspaces page.
	GetTaskOverviewResponse struct {
		Workspaces []WorkspaceTaskOverview `json:"workspaces"`
	}

	WorkspaceTaskOverview struct {
		WorkspaceID string           `json:"workspaceId"`
		Counts      map[string]int64 `json:"counts"`
		Tasks       []TaskPreview    `json:"tasks"`
	}

	TaskPreview struct {
		ID           string     `json:"id"`
		WorkspaceID  string     `json:"workspaceId"`
		Title        string     `json:"title"`
		Status       string     `json:"status"`
		Assignee     string     `json:"assignee"`
		CronSchedule string     `json:"cronSchedule,omitempty"`
		MissedAt     *time.Time `json:"missedAt,omitempty"`
		CreatedAt    time.Time  `json:"createdAt"`
		UpdatedAt    time.Time  `json:"updatedAt"`
	}

	SupervisorListTasksResponse struct {
		Tasks []SupervisorTask `json:"tasks"`
	}

	// SupervisorTaskListResponse is how the supervisor's task list and listAll
	// answer unless the call asks for includeBody: a task's body is most of
	// its size, and a supervisor checking on its tasks needs only where each
	// stands.
	SupervisorTaskListResponse struct {
		Tasks []SupervisorTaskListItem `json:"tasks"`
	}

	SupervisorTaskListItem struct {
		ID            string     `json:"id"`
		WorkspaceID   string     `json:"workspaceId"`
		Title         string     `json:"title"`
		Status        string     `json:"status"`
		Assignee      string     `json:"assignee"`
		CreatedAt     time.Time  `json:"createdAt"`
		UpdatedAt     time.Time  `json:"updatedAt"`
		LastMessageAt *time.Time `json:"lastMessageAt,omitempty"`
		LastMessageBy string     `json:"lastMessageBy,omitempty"`
		AwaitingReply bool       `json:"awaitingReply"`
		CronSchedule  string     `json:"cronSchedule,omitempty"`
		MissedAt      *time.Time `json:"missedAt,omitempty"`
	}

	SupervisorGetTaskResponse struct {
		GetTaskResponse
		Task SupervisorTask `json:"task"`
	}

	// TaskMessagesResponse is a task's conversation without its tool calls or
	// the agent's telemetry: what the supervisor reads to follow up on a task.
	// hasMore says the limit left older messages out.
	TaskMessagesResponse struct {
		Status    string        `json:"status"`
		UpdatedAt time.Time     `json:"updatedAt"`
		Total     int           `json:"total"`
		HasMore   bool          `json:"hasMore"`
		Messages  []TaskMessage `json:"messages"`
	}

	// TaskChangesResponse is how the supervisor's task changes answers: the
	// tasks that changed after the time asked about, and now, the time to ask
	// about next. hasMore says the limit cut the list, now being where it
	// stopped.
	TaskChangesResponse struct {
		Now     time.Time    `json:"now"`
		HasMore bool         `json:"hasMore,omitempty"`
		Changes []TaskChange `json:"changes"`
	}

	TaskChange struct {
		TaskID             string     `json:"taskId"`
		WorkspaceID        string     `json:"workspaceId"`
		Title              string     `json:"title"`
		Status             string     `json:"status"`
		StatusChangedAt    *time.Time `json:"statusChangedAt,omitempty"`
		NewMessages        int        `json:"newMessages"`
		LastMessageBy      string     `json:"lastMessageBy,omitempty"`
		LastMessagePreview string     `json:"lastMessagePreview,omitempty"`
		AwaitingReply      bool       `json:"awaitingReply"`
	}

	// TaskSummaryResponse is how the supervisor's task tool answers an action
	// that changed a task, unless the call asked for verbose: messageId is the
	// message a reply posted.
	TaskSummaryResponse struct {
		Task      TaskSummary `json:"task"`
		MessageID string      `json:"messageId,omitempty"`
	}

	TaskSummary struct {
		ID          string    `json:"id"`
		WorkspaceID string    `json:"workspaceId"`
		Title       string    `json:"title"`
		Status      string    `json:"status"`
		Assignee    string    `json:"assignee"`
		UpdatedAt   time.Time `json:"updatedAt"`
	}

	// TaskResource is a task as the supervisor's task resource reads it: its
	// state and the end of its conversation, what a change notice sends it to.
	TaskResource struct {
		ID            string        `json:"id"`
		WorkspaceID   string        `json:"workspaceId"`
		Title         string        `json:"title"`
		Status        string        `json:"status"`
		UpdatedAt     time.Time     `json:"updatedAt"`
		AwaitingReply bool          `json:"awaitingReply"`
		Messages      []TaskMessage `json:"messages"`
	}

	TaskMessage struct {
		ID          string    `json:"id"`
		CreatedAt   time.Time `json:"createdAt"`
		Sender      string    `json:"sender"`
		Text        string    `json:"text"`
		Attachments []string  `json:"attachments,omitempty"`
		// UI says the human saw it drawn as a card, text being its fallback.
		UI bool `json:"ui,omitempty"`
	}

	TaskStateTransition struct {
		FromState string `json:"fromState"`
		ToState   string `json:"toState"`
		// ByUserID is the signed-in person who made the change.
		ByUserID   string    `json:"byUserId,omitempty"`
		Agent      string    `json:"agent,omitempty"`
		AgentModel string    `json:"agentModel,omitempty"`
		CreatedAt  time.Time `json:"createdAt"`
	}

	// TaskListTiming is a card's timing. workedSeconds stops at the latest
	// transition: while workingSince is set, the card adds the time since.
	TaskListTiming struct {
		WorkedSeconds int64      `json:"workedSeconds"`
		WorkingSince  *time.Time `json:"workingSince,omitempty"`
		StatusSince   *time.Time `json:"statusSince,omitempty"`
	}

	TaskTiming struct {
		StartedAt           *time.Time `json:"startedAt"`
		ClosedAt            *time.Time `json:"closedAt"`
		StartToCloseSeconds *int64     `json:"startToCloseSeconds"`
		BlockedSeconds      int64      `json:"blockedSeconds"`
		NeedsInputSeconds   int64      `json:"needsInputSeconds"`
		WorkedSeconds       int64      `json:"workedSeconds"`
	}

	ListTasksResponse struct {
		Tasks []Task `json:"tasks"`
	}

	// EventTasksResponse is what an event's triggers made: its tasks, and
	// what the add-ons' triggers made, by each target's key.
	EventTasksResponse struct {
		Tasks []Task         `json:"tasks"`
		Made  map[string]any `json:"made,omitempty"`
	}

	RespondToTaskRequest struct {
		Response TaskResponse `json:"response"`
	}

	// ForkTaskRequest names the message a fork copies the conversation up to,
	// inclusive.
	ForkTaskRequest struct {
		MessageID string `json:"messageId"`
	}

	ForkTaskResponse struct {
		Task Task `json:"task"`
	}

	TaskResponse struct {
		Action      string       `json:"action"` // "allow" | "reject" | "allow_all" | "text"
		Text        string       `json:"text,omitempty"`
		Attachments []Attachment `json:"attachments,omitempty"`
		Metadata    any          `json:"metadata,omitempty"`
		// ClientKey, at most 64 characters and unique to the message, lets
		// it be sent again safely: a task takes each key once.
		ClientKey string `json:"clientKey,omitempty"`
	}

	RespondToTaskResponse struct {
		Task Task `json:"task"`
	}

	UpdateTaskStatusRequest struct {
		Status TaskStatusUpdate `json:"status"`
	}

	TaskStatusUpdate struct {
		Value string `json:"value"` // "notstarted" | "ongoing" | "completed"
	}

	UpdateTaskStatusResponse struct {
		Task Task `json:"task"`
	}

	UpdateTaskOrderRequest struct {
		Order TaskOrderUpdate `json:"order"`
	}

	TaskOrderUpdate struct {
		Value float64 `json:"value"`
	}

	UpdateTaskAllowAllCommandsRequest struct {
		AllowAll TaskAllowAllUpdate `json:"allowAll"`
	}

	TaskAllowAllUpdate struct {
		Value bool `json:"value"`
	}

	UpdateTaskAllowAllCommandsResponse struct {
		Task Task `json:"task"`
	}

	UpdateTaskBodyResponse struct {
		Task Task `json:"task"`
	}

	UpdateTaskOrderResponse struct {
		Task Task `json:"task"`
	}

	UpdateTaskAssigneeRequest struct {
		Assignee TaskAssigneeUpdate `json:"assignee"`
	}

	// HandOffTaskRequest hands a task to another agent, to run on model at
	// effort, with text, if any, for it to read first.
	HandOffTaskRequest struct {
		Agent  string `json:"agent"`
		Model  string `json:"model,omitempty"`
		Effort string `json:"effort,omitempty"`
		Text   string `json:"text,omitempty"`
	}

	HandOffTaskResponse struct {
		Task Task `json:"task"`
	}

	TaskAssigneeUpdate struct {
		Value string `json:"value"` // "human" | "agent"
	}

	UpdateTaskAssigneeResponse struct {
		Task Task `json:"task"`
	}

	// TaskBlocker is a task at the other end of a link: one that a task waits
	// on, or one waiting on it.
	TaskBlocker struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspaceId"`
		Title       string `json:"title"`
		Status      string `json:"status"`
	}

	UpdateBlockerTaskIDsRequest struct {
		AddTaskIDs    []string `json:"addTaskIds"`
		RemoveTaskIDs []string `json:"removeTaskIds"`
	}

	UpdateBlockerTaskIDsResponse struct {
		Task      Task          `json:"task"`
		BlockedBy []TaskBlocker `json:"blockedBy"`
		Blocks    []TaskBlocker `json:"blocks"`
	}

	UpdateTaskTitleRequest struct {
		Title TaskTitleUpdate `json:"title"`
	}

	TaskTitleUpdate struct {
		Value string `json:"value"`
	}

	UpdateTaskTitleResponse struct {
		Task Task `json:"task"`
	}

	MoveTaskRequest struct {
		Workspace TaskWorkspaceMove `json:"workspace"`
	}

	TaskWorkspaceMove struct {
		Value string `json:"value"` // destination workspace ID (base62)
	}

	MoveTaskResponse struct {
		Task Task `json:"task"`
		// TurnGoesOn says that the agent the task left cannot be stopped.
		TurnGoesOn bool `json:"turnGoesOn,omitempty"`
	}

	ReplyToTaskRequest struct {
		Reply TaskReply `json:"reply"`
	}

	TaskReply struct {
		Text        string       `json:"text"`
		Attachments []Attachment `json:"attachments,omitempty"`
		Metadata    any          `json:"metadata,omitempty"`
	}

	ReplyToTaskResponse struct {
		Task Task `json:"task"`
	}

	SendPermissionVerdictRequest struct {
		// MessageID is the id of the card's message, and names the call. A
		// client that leaves it out is refused (409) when the task has more
		// than one card with RequestID.
		MessageID string `json:"messageId,omitempty"`
		RequestID string `json:"requestId"`
		Behavior  string `json:"behavior"` // "allow" | "allow_always" | "deny"
		// DecidedBy names the installed desktop extension that reached this
		// verdict on the user's behalf, and is empty when the user answered it
		// themselves — which is every verdict from a browser.
		//
		// It is not a credential and does not widen anything: the caller is
		// already authenticated and already allowed to answer this request. What
		// it changes is what the answer is *recorded as*, and that is why it is
		// here rather than inferred — nothing else in the request distinguishes
		// a person clicking Allow from an extension deciding for them.
		DecidedBy string `json:"decidedBy,omitempty"`
	}

	// SetAgentModelRequest asks the workspace's connected agent to switch
	// model. Only the model is named: which session and which config option to
	// write it to are the server's business, resolved from what the agent
	// itself reported, and are deliberately not the browser's to choose.
	//
	// Agent, when given, names the agent to switch by its id in agents: with
	// several attached, the one the person is looking at.
	SetAgentModelRequest struct {
		ModelID string `json:"modelId"`
		Agent   string `json:"agent,omitempty"`
	}

	// SetAgentEffortRequest asks the workspace's connected agent to switch
	// reasoning level, one of the levels it offers; Agent as for a model.
	SetAgentEffortRequest struct {
		Effort string `json:"effort"`
		Agent  string `json:"agent,omitempty"`
	}

	// SetAgentModeRequest asks an agent to switch its session to one of the
	// modes it offers; Agent as for a model.
	SetAgentModeRequest struct {
		Mode  string `json:"mode"`
		Agent string `json:"agent,omitempty"`
	}

	// A2uiActionRequest is a click on a Button of an agent's card, sent as
	// the person's reply.
	A2uiActionRequest struct {
		MessageID         string         `json:"messageId"`
		SurfaceID         string         `json:"surfaceId"`
		Name              string         `json:"name"`
		SourceComponentID string         `json:"sourceComponentId"`
		Context           map[string]any `json:"context,omitempty"`
		UserMessage       string         `json:"userMessage,omitempty"`
		// DataModel is the card's data model as the person left it, kept
		// whole so the answered card shows what they picked.
		DataModel json.RawMessage `json:"dataModel,omitempty"`
	}

	A2uiActionResponse struct {
		Task Task `json:"task"`
	}

	RespondToElicitationRequest struct {
		RequestID string         `json:"requestId"`
		Action    string         `json:"action"` // "accept" | "decline" | "cancel"
		Content   map[string]any `json:"content,omitempty"`
	}

	// UpdateScheduledTaskRequest is the whole task: a field left out is
	// emptied. With KeepOmitted it is only what changes.
	UpdateScheduledTaskRequest struct {
		KeepOmitted bool                 `json:"keepOmitted,omitempty"`
		Task        ScheduledTaskChanges `json:"task"`
	}

	// ScheduledTaskChanges is what an edit of a scheduled task sets. The four
	// chosen fields are one choice: any of them sent replaces it.
	ScheduledTaskChanges struct {
		Title            *string `json:"title"`
		Body             *string `json:"body"`
		Assignee         *string `json:"assignee"`
		CronSchedule     *string `json:"cronSchedule"`
		AllowAllCommands *bool   `json:"allowAllCommands"`
		ClearContext     *bool   `json:"clearContext"`
		ChosenAgent      *string `json:"chosenAgent"`
		ChosenModel      *string `json:"chosenModel"`
		ChosenEffort     *string `json:"chosenEffort"`
		ChosenMode       *string `json:"chosenMode"`
	}

	UpdateScheduledTaskResponse struct {
		Task Task `json:"task"`
	}

	// Push notification views

	PushSubscribeRequest struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		WorkspaceID string   `json:"workspaceId"`
		Types       []string `json:"types,omitempty"` // optional; empty = all types
	}

	PushUnsubscribeRequest struct {
		Endpoint string `json:"endpoint"`
	}

	// RecordTelemetryRequest reports one occurrence of a client-side action.
	//
	// Action is a name from a fixed allowlist rather than free text, and there
	// is deliberately no field for a count, a timestamp or a payload: the
	// server decides when the event happened and how much one call is worth,
	// so a caller cannot backdate an event or claim a thousand at once.
	RecordTelemetryRequest struct {
		Action      string `json:"action"`
		WorkspaceID string `json:"workspaceId"`
	}

	VAPIDPublicKeyResponse struct {
		PublicKey string `json:"publicKey"`
	}

	PushSubscriptionStatusResponse struct {
		Subscribed bool `json:"subscribed"`
	}

	// Event views

	// Memory as the interface sees it. `content` is omitted from the list: a
	// workspace's memories are 16 KiB each, and sending them all to render a
	// list of names would ship the whole store to draw an index.
	Memory struct {
		ID          string    `json:"id"`
		CreatedAt   time.Time `json:"createdAt"`
		UpdatedAt   time.Time `json:"updatedAt"`
		WorkspaceID string    `json:"workspaceId"`
		Name        string    `json:"name"`
		SizeBytes   int       `json:"sizeBytes"`
		Content     string    `json:"content,omitempty"`
	}

	ListMemoriesResponse struct {
		Memories []Memory `json:"memories"`
	}

	// Preset is a message the composer puts in place of #name.
	Preset struct {
		ID          string    `json:"id"`
		CreatedAt   time.Time `json:"createdAt"`
		WorkspaceID string    `json:"workspaceId"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
	}

	ListPresetsResponse struct {
		Presets []Preset `json:"presets"`
	}

	CreatePresetRequest struct {
		Name string `json:"name"`
		Body string `json:"body"`
	}

	CreatePresetResponse struct {
		Preset Preset `json:"preset"`
	}

	// UpdatePresetRequest edits the preset named in the path. An empty name
	// keeps the one it has.
	UpdatePresetRequest struct {
		Name string `json:"name"`
		Body string `json:"body"`
	}

	UpdatePresetResponse struct {
		Preset Preset `json:"preset"`
	}

	// AccountSettings hold in every workspace of an account, in groups.
	AccountSettings struct {
		Display DisplaySettings `json:"display"`
		Email   EmailSettings   `json:"email"`
	}

	// EmailSettings are what the account is written to about, beyond what
	// every account is.
	EmailSettings struct {
		// News is "off" or "on": news of new features.
		News string `json:"news"`
	}

	// DisplaySettings are how the app shows things.
	DisplaySettings struct {
		// TimeFormat is "browser", "12h" or "24h".
		TimeFormat string `json:"timeFormat"`
	}

	// DeleteAccountRequest deletes the account; Confirmation is the sentence
	// the person typed.
	DeleteAccountRequest struct {
		Confirmation string `json:"confirmation"`
	}

	// UpdateAccountSettingsRequest saves the fields it carries; a group or
	// field left out keeps its value.
	UpdateAccountSettingsRequest struct {
		Display *UpdateDisplaySettings `json:"display"`
		Email   *UpdateEmailSettings   `json:"email"`
	}

	UpdateEmailSettings struct {
		News *string `json:"news"`
	}

	UpdateDisplaySettings struct {
		TimeFormat *string `json:"timeFormat"`
	}

	AccountSettingsResponse struct {
		Settings AccountSettings `json:"settings"`
		// NewsToAll says that news goes to whoever has not turned it off.
		NewsToAll bool `json:"newsToAll,omitempty"`
	}

	GetMemoryResponse struct {
		Memory Memory `json:"memory"`
	}

	// Skill as the interface sees it: one of the account's skills. `enabled`
	// is the account-wide switch, `workspaceIds` the workspaces it is on in,
	// and `workspaceEnabled`, given only when it is read from a workspace,
	// whether it is on there. An agent sees it only when both are on.
	// `files` is listed only when one skill is asked for, and never with
	// content: each file is fetched on its own.
	Skill struct {
		ID               string      `json:"id"`
		CreatedAt        time.Time   `json:"createdAt"`
		UpdatedAt        time.Time   `json:"updatedAt"`
		Name             string      `json:"name"`
		Description      string      `json:"description"`
		SourceType       string      `json:"sourceType"`
		SourceRepo       string      `json:"sourceRepo,omitempty"`
		SourceRef        string      `json:"sourceRef,omitempty"`
		SourceCommit     string      `json:"sourceCommit,omitempty"`
		SourcePath       string      `json:"sourcePath,omitempty"`
		LocallyModified  bool        `json:"locallyModified"`
		FileCount        int         `json:"fileCount"`
		TotalBytes       int         `json:"totalBytes"`
		Enabled          bool        `json:"enabled"`
		WorkspaceIDs     []string    `json:"workspaceIds"`
		WorkspaceEnabled bool        `json:"workspaceEnabled,omitempty"`
		Files            []SkillFile `json:"files,omitempty"`
	}

	SkillFile struct {
		Path      string    `json:"path"`
		SizeBytes int       `json:"sizeBytes"`
		UpdatedAt time.Time `json:"updatedAt"`
		Content   string    `json:"content,omitempty"`
		URL       string    `json:"url,omitempty"`
		// Version is given for a file others write too, to save on.
		Version int64 `json:"version,omitempty"`
	}

	// SearchSkillsResponse is one page of matching skills; total counts every
	// match, so a caller can tell whether there are more.
	SearchSkillsResponse struct {
		Skills  []Skill        `json:"skills"`
		Total   int            `json:"total"`
		Builtin []BuiltinSkill `json:"builtin,omitempty"`
	}

	// BuiltinSkill is a skill the server serves to every workspace, which a
	// person starts by name.
	BuiltinSkill struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}

	GetSkillResponse struct {
		Skill Skill `json:"skill"`
	}

	// SetSkillEnabledRequest turns a skill on or off for agents, in every
	// workspace or in one. A skill that is off stays in the account but is
	// left out of searchSkills and loadSkill.
	SetSkillEnabledRequest struct {
		Enabled *bool `json:"enabled"`
	}

	GetSkillFileResponse struct {
		Skill Skill     `json:"skill"`
		File  SkillFile `json:"file"`
	}

	// ImportSkillsRequest imports into the account; `workspaceIds` are the
	// workspaces to turn the imported skills on in.
	ImportSkillsRequest struct {
		URL          string   `json:"url"`
		Overwrite    bool     `json:"overwrite"`
		Skills       []string `json:"skills,omitempty"`
		WorkspaceIDs []string `json:"workspaceIds,omitempty"`
		// List lists the skills as `candidates` to choose from, importing nothing.
		List bool `json:"list,omitempty"`
	}

	// SkillImportCandidate is a skill offered to choose from, by a
	// repository too large to import whole.
	SkillImportCandidate struct {
		Name      string `json:"name"`
		Path      string `json:"path"`
		SizeBytes int64  `json:"sizeBytes"`
		Reason    string `json:"reason,omitempty"`
	}

	ImportedSkill struct {
		Name       string `json:"name"`
		FileCount  int    `json:"fileCount"`
		TotalBytes int    `json:"totalBytes"`
	}

	// SkippedSkillEntry is a skill or a single file an import left out.
	SkippedSkillEntry struct {
		Name   string `json:"name,omitempty"`
		Path   string `json:"path,omitempty"`
		Reason string `json:"reason"`
	}

	ImportSkillsResponse struct {
		Imported []ImportedSkill     `json:"imported"`
		Skipped  []SkippedSkillEntry `json:"skipped"`
		// Candidates, when present, are the skills to choose from; nothing
		// was imported.
		Candidates []SkillImportCandidate `json:"candidates,omitempty"`
		// TooLarge says the repository cannot be imported whole: an import
		// of it must name its skills.
		TooLarge     bool   `json:"tooLarge,omitempty"`
		SourceRepo   string `json:"sourceRepo"`
		SourceRef    string `json:"sourceRef"`
		SourceCommit string `json:"sourceCommit"`
	}

	Event struct {
		ID                string    `json:"id"`
		CreatedAt         time.Time `json:"createdAt"`
		UpdatedAt         time.Time `json:"updatedAt"`
		Name              string    `json:"name"`
		PayloadGuidelines string    `json:"payloadGuidelines"`
	}

	CreateEventRequest struct {
		Name              string `json:"name"`
		PayloadGuidelines string `json:"payloadGuidelines"`
	}

	CreateEventResponse struct {
		Event Event `json:"event"`
	}

	UpdateEventRequest struct {
		PayloadGuidelines string `json:"payloadGuidelines"`
	}

	UpdateEventResponse struct {
		Event Event `json:"event"`
	}

	GetEventResponse struct {
		Event Event `json:"event"`
	}

	ListEventsResponse struct {
		Events []EventListItem `json:"events"`
	}

	// EventListItem is an event in the account's list, with what uses it:
	// its triggers, and the workflows that name it as their start event, a
	// step's event or the event a step fires.
	EventListItem struct {
		Event
		TriggerCount  int `json:"triggerCount"`
		WorkflowCount int `json:"workflowCount"`
	}

	// EventTrigger views

	// EventTrigger makes a task in WorkspaceID, or its work in an add-on's
	// target, TargetKind's TargetID: one of the two, the other left out.
	EventTrigger struct {
		ID               string    `json:"id"`
		CreatedAt        time.Time `json:"createdAt"`
		EventID          string    `json:"eventId"`
		WorkspaceID      string    `json:"workspaceId,omitempty"`
		TargetKind       string    `json:"targetKind,omitempty"`
		TargetID         string    `json:"targetId,omitempty"`
		Title            string    `json:"title"`
		Body             string    `json:"body"`
		Assignee         string    `json:"assignee"`
		CronSchedule     string    `json:"cronSchedule,omitempty"`
		AllowAllCommands bool      `json:"allowAllCommands"`
		EmitEventID      string    `json:"emitEventId,omitempty"`
		// Status is "paused" while it waits for an admin, as on a task.
		Status string `json:"status,omitempty"`
	}

	CreateEventTriggerRequest struct {
		WorkspaceID      string `json:"workspaceId,omitempty"`
		TargetKind       string `json:"targetKind,omitempty"`
		TargetID         string `json:"targetId,omitempty"`
		Title            string `json:"title"`
		Body             string `json:"body"`
		Assignee         string `json:"assignee"`
		CronSchedule     string `json:"cronSchedule,omitempty"`
		AllowAllCommands bool   `json:"allowAllCommands"`
		EmitEventID      string `json:"emitEventId,omitempty"`
	}

	CreateEventTriggerResponse struct {
		EventTrigger EventTrigger `json:"eventTrigger"`
	}

	// UpdateEventTriggerRequest is the whole trigger: a field left out is
	// emptied. With KeepOmitted it is only what changes, a field left out
	// staying as it is, and the place being workspaceId or the target.
	UpdateEventTriggerRequest struct {
		KeepOmitted      bool    `json:"keepOmitted,omitempty"`
		WorkspaceID      *string `json:"workspaceId,omitempty"`
		TargetKind       *string `json:"targetKind,omitempty"`
		TargetID         *string `json:"targetId,omitempty"`
		Title            *string `json:"title"`
		Body             *string `json:"body"`
		Assignee         *string `json:"assignee"`
		CronSchedule     *string `json:"cronSchedule,omitempty"`
		AllowAllCommands *bool   `json:"allowAllCommands"`
		EmitEventID      *string `json:"emitEventId,omitempty"`
	}

	UpdateEventTriggerResponse struct {
		EventTrigger EventTrigger `json:"eventTrigger"`
	}

	GetEventTriggerResponse struct {
		EventTrigger EventTrigger `json:"eventTrigger"`
	}

	// AdminMailStatus is how sending the server's email stands.
	AdminMailStatus struct {
		SetUp        bool       `json:"setUp"`
		FailingSince *time.Time `json:"failingSince,omitempty"`
		LastFailedAt *time.Time `json:"lastFailedAt,omitempty"`
		Reason       string     `json:"reason,omitempty"`
		TestAddress  string     `json:"testAddress,omitempty"`
	}

	SendTestEmailRequest struct {
		To string `json:"to,omitempty"`
	}

	SendTestEmailResponse struct {
		SentTo string `json:"sentTo"`
	}

	// AdminMailingText is what an admin writes to every account.
	AdminMailingText struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}

	// AdminMailingTestRequest sends a text to the admin alone. To is used only
	// for an admin with no address of their own.
	AdminMailingTestRequest struct {
		AdminMailingText
		To string `json:"to,omitempty"`
	}

	AdminMailingPreview struct {
		Subject string `json:"subject"`
		Text    string `json:"text"`
		HTML    string `json:"html"`
		// WithoutName is the email to an account without a name, only for a
		// text that has one in it. Name is the admin's own first name.
		WithoutName *AdminMailingPreview `json:"withoutName,omitempty"`
		Name        string               `json:"name,omitempty"`
	}

	// AdminMailingTested is a test that went out: id sends its text to all.
	// WithoutName is how many have no name, only for a text that has one in it.
	AdminMailingTested struct {
		ID          string `json:"id"`
		SentTo      string `json:"sentTo"`
		Recipients  int64  `json:"recipients"`
		WithoutName *int64 `json:"withoutName,omitempty"`
	}

	// AdminMailing is a mailing and how its emails stand.
	AdminMailing struct {
		ID         string     `json:"id"`
		Kind       string     `json:"kind"`
		Subject    string     `json:"subject"`
		StartedAt  time.Time  `json:"startedAt"`
		StoppedAt  *time.Time `json:"stoppedAt,omitempty"`
		Recipients int64      `json:"recipients"`
		Sent       int64      `json:"sent"`
		Open       int64      `json:"open"`
		Sending    int64      `json:"sending"`
		Failed     int64      `json:"failed"`
		Unsure     int64      `json:"unsure"`
	}

	AdminMailings struct {
		SetUp       bool   `json:"setUp"`
		TestAddress string `json:"testAddress,omitempty"`
		Recipients  int64  `json:"recipients"`
		// NewsRecipients is how many accounts news goes to: those who said
		// yes or, with NewsToAll, all who have not said no.
		NewsRecipients int64 `json:"newsRecipients"`
		NewsToAll      bool  `json:"newsToAll,omitempty"`
		// NewsLacks is why no news can be started, such as a missing setting.
		NewsLacks string         `json:"newsLacks,omitempty"`
		PerMinute int            `json:"perMinute"`
		Mailings  []AdminMailing `json:"mailings"`
	}

	AdminMailingRate struct {
		PerMinute int `json:"perMinute"`
	}

	ListEventTriggersResponse struct {
		EventTriggers []EventTrigger `json:"eventTriggers"`
		// UpdatesKeepOmitted says an update of a trigger may name only what
		// it changes, with keepOmitted.
		UpdatesKeepOmitted bool `json:"updatesKeepOmitted,omitempty"`
	}

	// Workflow views (experimental)

	Workflow struct {
		ID           string    `json:"id"`
		CreatedAt    time.Time `json:"createdAt"`
		UpdatedAt    time.Time `json:"updatedAt"`
		Name         string    `json:"name"`
		Description  string    `json:"description"`
		StartEventID string    `json:"startEventId,omitempty"`
		// Layout is opaque canvas state owned by the editor: raw JSON, stored
		// and returned verbatim so the graph editor can evolve its own shape
		// without a backend change.
		Layout json.RawMessage `json:"layout,omitempty"`
	}

	CreateWorkflowRequest struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		StartEventID string `json:"startEventId,omitempty"`
	}

	CreateWorkflowResponse struct {
		Workflow Workflow `json:"workflow"`
	}

	// UpdateWorkflowRequest uses pointers so an omitted field stays unchanged:
	// saving a canvas layout must not blank the name or description.
	UpdateWorkflowRequest struct {
		Name         *string          `json:"name,omitempty"`
		Description  *string          `json:"description,omitempty"`
		StartEventID *string          `json:"startEventId,omitempty"`
		Layout       *json.RawMessage `json:"layout,omitempty"`
	}

	UpdateWorkflowResponse struct {
		Workflow Workflow `json:"workflow"`
	}

	GetWorkflowResponse struct {
		Workflow Workflow `json:"workflow"`
	}

	ListWorkflowsResponse struct {
		Workflows []WorkflowListItem `json:"workflows"`
	}

	// WorkflowListItem is a workflow in the account's list, with its steps
	// and the workspaces they make tasks in, each counted once.
	WorkflowListItem struct {
		Workflow
		StepCount      int `json:"stepCount"`
		WorkspaceCount int `json:"workspaceCount"`
	}

	// WorkflowStep views

	WorkflowStep struct {
		ID               string    `json:"id"`
		CreatedAt        time.Time `json:"createdAt"`
		WorkflowID       string    `json:"workflowId"`
		EventID          string    `json:"eventId"`
		WorkspaceID      string    `json:"workspaceId"`
		EmitEventID      string    `json:"emitEventId,omitempty"`
		Title            string    `json:"title"`
		Body             string    `json:"body"`
		Assignee         string    `json:"assignee"`
		AllowAllCommands bool      `json:"allowAllCommands"`
		// Status is "paused" while it waits for an admin, as on a task.
		Status string `json:"status,omitempty"`
	}

	CreateWorkflowStepRequest struct {
		EventID          string `json:"eventId"`
		WorkspaceID      string `json:"workspaceId"`
		EmitEventID      string `json:"emitEventId,omitempty"`
		Title            string `json:"title"`
		Body             string `json:"body"`
		Assignee         string `json:"assignee"`
		AllowAllCommands bool   `json:"allowAllCommands"`
	}

	CreateWorkflowStepResponse struct {
		WorkflowStep WorkflowStep `json:"workflowStep"`
	}

	// UpdateWorkflowStepRequest is what changes of a step: a field left out
	// stays as it is.
	UpdateWorkflowStepRequest struct {
		WorkspaceID      *string `json:"workspaceId"`
		EmitEventID      *string `json:"emitEventId"`
		Title            *string `json:"title"`
		Body             *string `json:"body"`
		Assignee         *string `json:"assignee"`
		AllowAllCommands *bool   `json:"allowAllCommands"`
	}

	UpdateWorkflowStepResponse struct {
		WorkflowStep WorkflowStep `json:"workflowStep"`
	}

	ListWorkflowStepsResponse struct {
		WorkflowSteps []WorkflowStep `json:"workflowSteps"`
		// UpdatesKeepOmitted says a step is changed in place, by naming what
		// changes. A client that does not see it, on an older server, deletes
		// the step and creates it again.
		UpdatesKeepOmitted bool `json:"updatesKeepOmitted,omitempty"`
	}

	// Workflow text mode

	GetWorkflowTextResponse struct {
		Text string `json:"text"`
		// Version names the workflow this text was written from.
		Version string `json:"version,omitempty"`
	}

	ReplaceWorkflowFromTextRequest struct {
		Text string `json:"text"`
		// Version is the one read with the text being replaced: the save is
		// refused when the workflow has changed since. Without it, the
		// workflow is replaced as it is.
		Version string `json:"version,omitempty"`
	}

	// WorkflowTextConflictResponse refuses a save over a workflow that has
	// changed, with what it now reads.
	WorkflowTextConflictResponse struct {
		Error   WorkflowTextError `json:"error"`
		Text    string            `json:"text"`
		Version string            `json:"version"`
	}

	ReplaceWorkflowFromTextResponse struct {
		Workflow  Workflow `json:"workflow"`
		StepCount int      `json:"stepCount"`
	}

	// OngoingTask is the ongoing task a start or approval was refused for,
	// with the count of the others ongoing beside it.
	OngoingTask struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspaceId"`
		Title       string `json:"title"`
		More        int64  `json:"more"`
	}

	// WorkflowTextError reports a parse or validation failure with the source
	// line, so the editor can mark the offending row rather than showing a bare
	// message above the document.
	WorkflowTextError struct {
		Message string `json:"message"`
		Line    int    `json:"line,omitempty"`
	}

	WorkflowTextErrorResponse struct {
		Error WorkflowTextError `json:"error"`
	}

	// BrowserTicket is the credential the Chrome extension presents to the
	// browser socket; expiresIn is seconds.
	BrowserTicket struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expiresIn"`
	}
)

type (
	// AcpRegistryAgents is the official ACP registry's agents, for the launch
	// forms' agent picker.
	AcpRegistryAgents struct {
		Agents []AcpRegistryAgent `json:"agents"`
	}

	AcpRegistryAgent struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Version     string   `json:"version"`
		Description string   `json:"description"`
		Runtimes    []string `json:"runtimes"`
	}
)

// ── Pano ────────────────────────────────────────────────────────────────────

// PanoDoc is a Pano doc. A blank workspace id is the person. Markdown, files,
// attachments and comments come only with one doc.
type PanoDoc struct {
	ID                   string        `json:"id"`
	Title                string        `json:"title"`
	Excerpt              string        `json:"excerpt"`
	Markdown             string        `json:"markdown,omitempty"`
	CreatedByWorkspaceID string        `json:"createdByWorkspaceId,omitempty"`
	UpdatedByWorkspaceID string        `json:"updatedByWorkspaceId,omitempty"`
	CreatedAt            time.Time     `json:"createdAt"`
	UpdatedAt            time.Time     `json:"updatedAt"`
	TTLDays              int           `json:"ttlDays"`
	ExpiresAt            time.Time     `json:"expiresAt"`
	Color                string        `json:"color"`
	ChecklistDone        int           `json:"checklistDone"`
	ChecklistTotal       int           `json:"checklistTotal"`
	Version              int64         `json:"version"`
	Files                []PanoFile    `json:"files,omitempty"`
	Attachments          []PanoFile    `json:"attachments,omitempty"`
	Comments             []PanoComment `json:"comments,omitempty"`
	Tasks                []PanoDocTask `json:"tasks,omitempty"`
}

// PanoDocTask is a task linked to a doc, with its status now.
type PanoDocTask struct {
	TaskID      string `json:"taskId"`
	WorkspaceID string `json:"workspaceId"`
	Status      string `json:"status"`
}

type PanoFile struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	MimeType    string    `json:"mimeType"`
	Size        int       `json:"size"`
	URL         string    `json:"url,omitempty"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type PanoComment struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"createdAt"`
}

// PanoUpload is a file sent to a doc, its content base64.
type PanoUpload struct {
	Filename string `json:"filename"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type ListPanoDocsResponse struct {
	Docs []PanoDoc `json:"docs"`
}

// SavePanoDocRequest writes a doc; files are linked files. A ttlDays of 0,
// or a blank color, keeps the doc's own. Replacing a doc needs the version
// that was read.
type SavePanoDocRequest struct {
	Version  int64        `json:"version"`
	Title    string       `json:"title"`
	Markdown string       `json:"markdown"`
	TTLDays  int          `json:"ttlDays"`
	Color    string       `json:"color"`
	Files    []PanoUpload `json:"files"`
}

type PanoDocResponse struct {
	Doc PanoDoc `json:"doc"`
}

type AddPanoCommentRequest struct {
	Body string `json:"body"`
}

type AddPanoCommentResponse struct {
	Comment PanoComment `json:"comment"`
}

type AttachPanoFilesRequest struct {
	Files []PanoUpload `json:"files"`
}

type AttachPanoFilesResponse struct {
	Attachments []PanoFile `json:"attachments"`
}

// MachineCustomAgent is one of a machine's custom ACP agents: one the ACP
// registry does not list, which the machine starts from Command.
type MachineCustomAgent struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Command []string `json:"command"`
}

// MachineCustomAgents is a machine's custom ACP agents, kept on the machine
// itself. Unavailable says why there are none to show: "offline", a machine
// not connected, or "outdated", an agentrqd too old to keep them.
type MachineCustomAgents struct {
	Agents      []MachineCustomAgent `json:"agents"`
	Unavailable string               `json:"unavailable,omitempty"`
	// Error says why some of the machine's custom agents were left out.
	Error string `json:"error,omitempty"`
}

// SaveMachineCustomAgentRequest adds a custom ACP agent to a machine, or
// replaces the one with that id.
type SaveMachineCustomAgentRequest struct {
	Name    string   `json:"name"`
	Command []string `json:"command"`
}

// MachineAcpGateway is the acp-gateway program a machine runs for this
// account, kept on the machine itself. Program is the account's own setting,
// blank when it has none; Default is what runs then, the machine's
// --acp-gateway, blank for npx. Unavailable says why there is nothing to
// show: "offline" or "outdated", as for custom agents. Error says why the
// account's setting could not be read.
type MachineAcpGateway struct {
	Program     string `json:"program"`
	Default     string `json:"default"`
	Unavailable string `json:"unavailable,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SetMachineAcpGatewayRequest names the acp-gateway a machine runs for this
// account, by its full path there; blank goes back to the machine's own.
type SetMachineAcpGatewayRequest struct {
	Program string `json:"program"`
}

// AgentSignIn is how an agent can be signed in on a machine from another
// device: at most a "link" way, the agent's own login run there, and a "key"
// way, an API key kept there; the link first.
type AgentSignIn struct {
	Agent string           `json:"agent"`
	Ways  []AgentSignInWay `json:"ways"`
}

// AgentSignInWay is one of them, named as the person reads it. id is the
// agent's own method, which a start or a key names. keyLabel and keyLink
// name a key way's key and where to get one; saved is a key kept already.
type AgentSignInWay struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	KeyLabel string `json:"keyLabel,omitempty"`
	KeyLink  string `json:"keyLink,omitempty"`
	Saved    bool   `json:"saved"`
}

// StartAgentSignInRequest starts a link way's login on a machine.
type StartAgentSignInRequest struct {
	MachineID       string `json:"machineId"`
	Agent           string `json:"agent"`
	Way             string `json:"way"`
	AllowUnverified bool   `json:"allowUnverified,omitempty"`
	Cols            uint16 `json:"cols,omitempty"`
	Rows            uint16 `json:"rows,omitempty"`
}

// SaveAgentKeyRequest keeps an API key on a machine for a key way, or with
// a blank key removes the one kept. The server passes it on and keeps
// nothing.
type SaveAgentKeyRequest struct {
	Agent string `json:"agent"`
	Way   string `json:"way"`
	Key   string `json:"key"`
}

// TaskPerson names a signed-in person a task's history names by id. Former is
// one whose account was deleted, shown as a former member.
type TaskPerson struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Picture string `json:"picture,omitempty"`
	Former  bool   `json:"former,omitempty"`
}

// TaskPeopleResponse is the people of one task.
type TaskPeopleResponse struct {
	People []TaskPerson `json:"people"`
}
