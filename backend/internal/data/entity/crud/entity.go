// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/mustafaturan/monoflake"
)

type (
	// PathThereRequest is what a request's path names, to look for before the
	// request is served.
	PathThereRequest struct {
		UserID string
		// AddOnRoute is a route an add-on added.
		AddOnRoute bool
		// Object is the kind of the account's object the path names, "" for
		// none, and LookedUp one that was read already, so it is there.
		Object   addon.ObjectType
		ObjectID int64
		LookedUp bool
		// Child is what the path names inside the object ParentID.
		Child             PathChild
		ParentID, ChildID int64
	}

	// PathChild is a kind of thing a path names inside an object.
	PathChild int

	// Actor enum for mapping human and agent actions
	Actor int

	// ResourceType enum for mapping resources
	ResourceType int

	// Action enum for mapping standard CRUD and system actions
	Action int

	// Origin enum for mapping event origins
	Origin int

	// Workspace entity
	Workspace struct {
		ID                   int64
		CreatedAt            time.Time
		UpdatedAt            time.Time
		UserID               int64
		Name                 string
		Description          string
		ArchivedAt           *time.Time
		Icon                 string
		NotificationSettings *NotificationSettings
		AgentConnected       bool
		// AgentAsking is whether the workspace's agent has a question waiting
		// in its terminal for a person, as its live session says.
		AgentAsking bool
		// NoAnswerSince is since when its agent has shown no sign of life,
		// nil while it answers or waits for a person.
		NoAnswerSince *time.Time
		// NoAnswerSessionID is that agent's session, and NoAnswerTaskIDs the
		// ongoing tasks it is on, set with NoAnswerSince.
		NoAnswerSessionID int64
		NoAnswerTaskIDs   []int64
		// Agent is what the workspace's agent is doing, filled only for the
		// supervisor.
		Agent                 *AgentState
		AgentSupportsStop     bool
		AgentEndsTurns        bool
		AgentModels           *AgentModels
		AgentEffort           *AgentEffort
		AgentCommands         *AgentCommands
		AgentClient           *AgentClient
		Agents                []AgentClient
		AutoAllowedTools      []string
		AllowAllCommands      bool
		ClearContextDefault   bool
		SelfLearningLoopNote  string
		InputSendDelaySeconds int
		WorkingDirectory      string
		// MadeFromDirectory is the folder a fork is made from, "" for its parent's.
		MadeFromDirectory string
		Slack             *SlackConfig
		// ForkOfID is the parent of a workspace fork, zero on any other
		// workspace. ForkOf, ForkCount and UnfinishedTasks are read for the
		// interface, not stored: the parent's name, how many forks a parent
		// has, and how many of a fork's tasks still keep it from merging.
		ForkOfID        int64
		ForkOf          *WorkspaceRef
		ForkCount       int
		UnfinishedTasks int
		// TeamTexts is the mission and self-learning note of each team
		// workspace it is shared into, read only for one workspace.
		TeamTexts []WorkspaceTeamText
	}

	// WorkspaceTeamText is a team workspace's mission and self-learning
	// note, and whether the workspace's agent gets each in place of its own.
	WorkspaceTeamText struct {
		TeamID                    int64
		TeamName                  string
		TeamWorkspaceID           int64
		Name                      string
		Mission                   string
		SelfLearningLoopNote      string
		MissionInUse              bool
		SelfLearningLoopNoteInUse bool
	}

	// WorkspaceRef names another workspace without carrying all of it.
	WorkspaceRef struct {
		ID   int64
		Name string
	}

	// SlackConfig holds the Slack channel linked to a workspace.
	// AgentModels is what the workspace's connected agent says it can switch
	// between. Live state read off the MCP session rather than a stored column,
	// so it is absent whenever no agent is connected or none has reported any.
	AgentModels struct {
		// ConfigID names the session config option the agent advertised these
		// under, which is what a selection has to be written back to.
		ConfigID     string
		CurrentModel string
		Models       []AgentModel
		// CanSet reports whether the connected agent will act on one of these
		// being chosen. False for every gateway too old to say so, which is
		// what keeps a picker from being offered where it would do nothing.
		CanSet bool
	}

	AgentModel struct {
		ID          string
		Name        string
		Description string
		Current     bool
		Group       string
	}

	// AgentEffort is the reasoning level the connected agent offers, live state
	// like AgentModels, absent when it offers none.
	AgentEffort struct {
		ConfigID      string
		CurrentEffort string
		Efforts       []AgentEffortLevel
		CanSet        bool
	}

	AgentEffortLevel struct {
		ID          string
		Name        string
		Description string
	}

	// AgentMode is the mode an agent's session is in, and the ones a person
	// may pick: only those that ask before a tool runs. Absent when it
	// offers none.
	AgentMode struct {
		CurrentMode string
		Modes       []AgentModeOption
	}

	AgentModeOption struct {
		ID          string
		Name        string
		Description string
	}

	// AgentCommands is the set of slash commands the workspace's connected
	// agent offers. Live state read off the MCP session rather than a stored
	// column, so it is absent whenever no agent is connected or none has
	// reported any.
	AgentCommands struct {
		Commands []AgentCommand
	}

	AgentCommand struct {
		Name        string
		Description string
		Hint        string
	}

	// AgentClient is what the client attached to the workspace said it was.
	// Live state read off the MCP session, so it is absent whenever nothing is
	// connected.
	AgentClient struct {
		Agent   string
		Name    string
		Title   string
		Version string
		// What this agent's own session offers, in the workspace's agents
		// list; nil where it offers none, and always on agentClient.
		Models   *AgentModels
		Effort   *AgentEffort
		Mode     *AgentMode
		Commands *AgentCommands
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

	// NotificationSettings are what a workspace tells its person of, by each
	// of Channels, of which there is one: NotificationEmail.
	NotificationSettings struct {
		TaskCreated         bool
		TaskStatusUpdated   bool
		TaskReceivedMessage bool
		WorkspaceArchived   bool
		WorkspaceUnarchived bool
		// AgentNeedsInput is the agent waiting on a person: a tool it asks
		// to use, or a question on its terminal.
		AgentNeedsInput bool
		Channels        []string
	}

	CreateWorkspaceRequest struct {
		Workspace Workspace
		UserID    string
	}

	CreateWorkspaceResponse struct {
		Workspace Workspace
	}

	GetWorkspaceRequest struct {
		ID     int64
		UserID string
		// TeamTexts also reads the missions and notes of the team
		// workspaces it is shared into, for the workspace's own page.
		TeamTexts bool
		// FollowMerge answers the workspace that took this one in, when there
		// is none of this id any more: a link to it leads there.
		FollowMerge bool
	}

	GetWorkspaceResponse struct {
		Workspace Workspace
	}

	EnsureSupervisorWorkspaceRequest struct {
		UserID string
	}

	ListWorkspacesRequest struct {
		UserID          string
		IncludeArchived bool
	}

	ListWorkspacesResponse struct {
		Workspaces []Workspace
		// HasArchived is whether the account has an archived workspace, listed
		// or not.
		HasArchived bool
	}

	DeleteWorkspaceRequest struct {
		ID     int64
		UserID string
	}

	ArchiveWorkspaceRequest struct {
		ID     int64
		UserID string
	}

	ResetWorkspaceIDRequest struct {
		ID     int64
		UserID string
		// SkipUncopiedFiles resets even when files cannot be copied to the
		// new id, leaving them behind.
		SkipUncopiedFiles bool
	}

	// ResetWorkspaceIDResponse is the workspace's new id, and its forks,
	// whose servers still read its content under the old one.
	ResetWorkspaceIDResponse struct {
		ID      int64
		ForkIDs []int64
	}

	UnarchiveWorkspaceRequest struct {
		ID     int64
		UserID string
	}

	UpdateWorkspaceRequest struct {
		Workspace Workspace
		UserID    string
		// Keep names the settings the request did not carry, which stay as
		// stored whatever Workspace says of them.
		Keep KeptSettings
		// ChannelSwitches are the notification channels turned on or off,
		// nil when the request sends none. Sent, even naming none, the
		// channels in Workspace only stand where none are stored.
		ChannelSwitches map[string]bool
	}

	// KeptSettings are the workspace settings an update leaves alone. The
	// rest of them have an absent value of their own (nil, or no icon).
	KeptSettings struct {
		Name                  bool
		Description           bool
		AllowAllCommands      bool
		ClearContextDefault   bool
		SelfLearningLoopNote  bool
		InputSendDelaySeconds bool
		WorkingDirectory      bool
		// Notifications names the parts of NotificationSettings the request
		// did not carry, when it carried any.
		Notifications KeptNotifications
	}

	// KeptNotifications are the notification settings an update leaves alone.
	KeptNotifications struct {
		TaskCreated         bool
		TaskStatusUpdated   bool
		TaskReceivedMessage bool
		WorkspaceArchived   bool
		WorkspaceUnarchived bool
		AgentNeedsInput     bool
		Channels            bool
	}

	UpdateWorkspaceResponse struct {
		Workspace Workspace
		// ForkIDs are the forks the update's inherited settings were written
		// to, so the caller can refresh their running servers too.
		ForkIDs []int64
	}

	ForkWorkspaceRequest struct {
		UserID      string
		WorkspaceID int64
		// Name is optional; blank means "<parent>-fork".
		Name string
		// AwaitsTask marks a fork made for a task that is moved there next. One
		// that never gets it is taken back.
		AwaitsTask bool
	}

	ForkWorkspaceResponse struct {
		Workspace Workspace
	}

	// RecordForkDirectoryRequest is a daemon reporting the folder it made
	// for a fork's session. The user and the machine come from the machine's
	// socket.
	RecordForkDirectoryRequest struct {
		UserID    string
		MachineID int64
		SessionID string
		Dir       string
	}

	MergeForkRequest struct {
		UserID      string
		WorkspaceID int64
		// DeleteFolder also removes the fork's folder from each machine that
		// ran it. Without it the folder is left where it is.
		DeleteFolder bool
	}

	MergeForkResponse struct {
		ParentID   string
		MovedTasks int
		// Tasks are the moved tasks as the parent now has them, for the
		// interface's live updates.
		Tasks []Task
	}

	AllowWorkspaceToolRequest struct {
		WorkspaceID int64
		Rule        string
		UserID      string
	}

	// SetWorkspaceSlackChannelRequest assigns a Slack channel to a workspace.
	SetWorkspaceSlackChannelRequest struct {
		WorkspaceID int64
		ChannelID   string
		ChannelName string
		AutoCreated bool
		UserID      string
	}

	// ConnectSlackRequest finishes connecting a workspace to Slack with the
	// code and state Slack sent the person back with.
	ConnectSlackRequest struct {
		WorkspaceID int64
		UserID      string
		Code        string
		State       string
	}

	// RemoveWorkspaceSlackChannelRequest removes the Slack channel assignment from a workspace.
	RemoveWorkspaceSlackChannelRequest struct {
		WorkspaceID int64
		UserID      string
	}

	// Attachment is a file of a task or a message; see AttachmentMaxBytes.
	Attachment struct {
		ID       string  `json:"id"`
		Filename string  `json:"filename"`
		MimeType string  `json:"mimeType"`
		Data     string  `json:"data"` // base64
		Raw      *[]byte `json:"-"`    // internal downloads, cleared on save
		// URL is where anyone can read the file, set when the store makes
		// public links.
		URL string `json:"url,omitempty"`
		// Size is in bytes, 0 when it was saved before sizes were kept. An export says it.
		Size int64 `json:"size,omitempty"`
	}

	Message struct {
		ID          int64
		CreatedAt   time.Time
		TaskID      int64
		UserID      int64
		Sender      string
		Text        string
		Attachments []Attachment
		Metadata    any
		// MetadataJSON is Metadata as stored, for a reader that must pass it
		// on unchanged: encoding Metadata again would reorder its keys.
		MetadataJSON []byte `json:"-"`
		// Agent, AgentModel and AgentEffort name what wrote an agent's
		// message, as AgentID, AgentModelID and AgentEffortID file them.
		AgentID      int64
		AgentModelID int64
		// ByUserID is model.Message's.
		ByUserID      int64
		AgentEffortID int64
		Agent         string
		AgentModel    string
		AgentEffort   string
		// ClientKey is the key the page gave the message, see
		// RespondToTaskRequest.
		ClientKey string
		// WaitsForAgent says the task's agent is not known to have the
		// person's message yet.
		WaitsForAgent bool
		// NotDelivered says a Stop kept the message from the agent.
		NotDelivered bool
	}

	// ToolCall entity
	// Status: "auto_allowed" | "pending" | "allowed" | "denied"
	ToolCall struct {
		ID           int64
		CreatedAt    time.Time
		TaskID       int64
		WorkspaceID  int64
		ToolName     string
		Description  string
		InputPreview string
		Status       string
		Output       string
		CallID       string // the native agent's own id for the call, "" for any other
	}

	// AgentTaskFilter is what a workspace's agent lists and counts its
	// tasks by; an empty field filters nothing.
	AgentTaskFilter struct {
		Status   []string
		Assignee string
		Limit    int
		// Ready leaves out the tasks waiting on another that is not completed.
		Ready bool
	}

	// Task entity
	// CreatedBy: "human" | "agent"
	// Status:    "notstarted" | "ongoing" | "completed" | "rejected" | "cron" | "blocked" | "paused"
	Task struct {
		ID            int64
		CreatedAt     time.Time
		UpdatedAt     time.Time
		UserID        int64
		WorkspaceID   int64
		CreatedBy     string
		Assignee      string
		Status        string
		Title         string
		Body          string
		Response      string
		ReplyText     string
		Attachments   []Attachment
		Messages      []Message
		ToolCalls     []ToolCall
		ToolCallCount int64
		CronSchedule  string
		// CronDueAt is when a schedule is next due, or a one-time task's missed
		// minute, in Unix seconds; zero when not recorded.
		CronDueAt        int64
		ParentID         int64
		SortOrder        float64
		AllowAllCommands bool
		GivenBackAt      *time.Time
		ClearContext     bool
		// TriggerID is the event that caused this task, 0 for none.
		TriggerID             int64
		EventID               int64
		WorkflowID            int64
		WorkflowDepth         int
		CompletionTriggerType int16
		CreatedByWorkspaceID  int64
		// CreatedByUserID, MadeForUserID and ChangedForUserID are model.Task's.
		CreatedByUserID  int64
		MadeForUserID    int64
		ChangedForUserID int64
		// AgentNoteID is the note the agent was last handed the task with,
		// zero when none was recorded; AgentNote is its text, filled only by
		// GetTask.
		AgentNoteID int64
		AgentNote   *string
		// ChosenAgent, ChosenModel, ChosenEffort and ChosenMode are the agent,
		// model, reasoning level and session mode the task was created to run
		// on, "" for no choice: given by a create, and named by a read from
		// the IDs the row keeps.
		ChosenAgent    string
		ChosenModel    string
		ChosenEffort   string
		ChosenMode     string
		ChosenAgentID  int64
		ChosenModelID  int64
		ChosenEffortID int64
		ChosenModeID   int64
		// Agent, AgentModel and AgentEffort name the agent behind the task's
		// latest status change made by one, and the model and reasoning level
		// it ran; filled only when the listing asks for them.
		Agent       string
		AgentModel  string
		AgentEffort string
		// Timing is what the task's card shows, filled with Agent; nil when
		// the task has no history.
		Timing *TaskListTiming
		// BlockerTaskIDs are the tasks a new task waits on, on a create alone.
		BlockerTaskIDs []int64
		// WaitingOn is how many of the tasks it waits on are not completed; nil
		// when that was not looked up.
		WaitingOn *int
	}

	// TaskInHand is a task that a command of a workspace's agent may be for, with
	// only what allow-all goes by.
	TaskInHand struct {
		Task
		// TakenUp says that the agent worked on it for that workspace, wherever
		// it is and whoever's it is now.
		TakenUp bool
		// StartedSince says that it was set ongoing after the command was asked for.
		StartedSince bool
	}

	// TaskBlocker is a task at the other end of a link: one that a task waits
	// on, or one waiting on it.
	TaskBlocker struct {
		TaskID      int64
		WorkspaceID int64
		Title       string
		Status      string
	}

	UpdateBlockerTaskIDsRequest struct {
		WorkspaceID   int64
		TaskID        int64
		UserID        string
		AddTaskIDs    []int64
		RemoveTaskIDs []int64
	}

	UpdateBlockerTaskIDsResponse struct {
		Task      Task
		BlockedBy []TaskBlocker
		Blocks    []TaskBlocker
	}

	// TaskListTiming is a card's timing; see model.TaskListTiming.
	TaskListTiming struct {
		WorkedSeconds int64
		WorkingSince  *time.Time
		StatusSince   *time.Time
	}

	CreateTaskRequest struct {
		Task   Task
		UserID string
		// PanoDocID, when set, is the Pano doc the task is about: the two are
		// linked as the task is created, or neither is written.
		PanoDocID int64
		// BySupervisor says the supervisor's task tool is creating it: the
		// account's supervisor workspace is recorded as the one delegating it.
		BySupervisor bool
	}

	CreateTaskResponse struct {
		Task Task
	}

	GetTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
	}

	GetTaskResponse struct {
		Task             Task
		StateTransitions []TaskStateTransition
		Timing           TaskTiming
		// PanoDocs are the Pano docs linked to the task, with only their id
		// and title.
		PanoDocs []PanoDoc
		// BlockedBy are the tasks it waits on, and Blocks those waiting on it:
		// beside the task, whose copies reach people who may not read them.
		BlockedBy []TaskBlocker
		Blocks    []TaskBlocker
		// AgentDraft is the answer the agent is still writing, live state
		// absent between turns.
		AgentDraft *AgentDraft
	}

	// AgentDraft is a running turn's answer so far, and a line of its
	// latest reasoning.
	AgentDraft struct {
		Turn    int64
		Text    string
		Thought string
	}

	// ListTaskToolCallsRequest pages a task's tool calls: up to Limit made
	// before the call Before, or the latest when Before is 0.
	ListTaskToolCallsRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
		Before      int64
		Limit       int
	}

	ListTaskToolCallsResponse struct {
		ToolCalls []ToolCall
	}

	// GetTaskPlanRequest reads the plan of a task.
	GetTaskPlanRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
	}

	GetTaskPlanResponse struct {
		Plan *TaskPlan
	}

	// TaskPlan is the plan a task's agent works to, as markdown; its ID is the
	// task's.
	TaskPlan struct {
		ID        int64
		Content   string
		Version   int64
		CreatedAt time.Time
		UpdatedAt time.Time
	}

	// TaskStateTransition is one change of a task's status. FromState is ""
	// on the row written when the task was created.
	TaskStateTransition struct {
		FromState  string
		ToState    string
		Agent      string // the agent that made the change; "" when none did
		AgentModel string
		CreatedAt  time.Time
		// ByUserID is model.TaskStateTransition's.
		ByUserID int64
	}

	// TaskTiming is what a task's state transitions add up to. A state the
	// task is still in counts up to the moment it was asked.
	TaskTiming struct {
		StartedAt           *time.Time // first time it went ongoing
		ClosedAt            *time.Time // when it became completed or rejected, if it still is
		StartToCloseSeconds *int64
		BlockedSeconds      int64 // time spent blocked, waiting on the human
		NeedsInputSeconds   int64 // time a question to the human was pending
		WorkedSeconds       int64 // time spent ongoing
	}

	ListTasksRequest struct {
		WorkspaceID          int64
		WithForks            bool     // the tasks of WorkspaceID's forks with its own
		CreatedBy            string   // optional filter
		Assignee             string   // optional filter, e.g. "agent" | "human"
		Status               []string // optional filter
		Filter               string   // e.g. "pending_approval"
		Search               string   // optional: title or body contains it, ignoring case
		CreatedByWorkspaceID int64    // optional filter: the workspace that delegated it
		Limit                int
		Offset               int
		UserID               string
		PreloadMessages      bool
		// AwaitingReply keeps the tasks awaiting a reply, as the supervisor
		// tells them; PreloadReplyMessages loads only the messages that rule
		// reads: the pending requests and the conversation's newest message.
		AwaitingReply        bool
		PreloadReplyMessages bool
		// AsOf is when the deadlines of the tasks' questions are judged, by
		// the filters and by whoever reads the answer; zero is now.
		AsOf time.Time
		// PreloadAgents names each task's latest agent, as Task.Agent.
		PreloadAgents bool
		// WithPaused lists a paused schedule among the scheduled tasks, and
		// another paused task among the not started ones: a web app that does
		// not know the status asks for those two.
		WithPaused bool
	}

	ListTasksResponse struct {
		Tasks []Task
	}

	// ListTaskChangesRequest asks for the tasks that changed after Since:
	// their row, or their conversation.
	ListTaskChangesRequest struct {
		UserID               string
		Since                time.Time
		WorkspaceID          int64 // optional filter
		CreatedByWorkspaceID int64 // optional filter: the workspace that delegated it
		Limit                int
		// ExcludeSelf leaves out what the account's supervisor workspace
		// wrote: its messages and status changes are no change.
		ExcludeSelf bool
	}

	// ListTaskChangesResponse is the changed tasks, the least recently
	// changed first, each with the messages its reply state reads;
	// NewMessages counts, by task, its conversation's messages after Since,
	// and StatusChangedAt says when its status last changed after Since.
	// With ExcludeSelf, both leave the supervisor workspace's own out,
	// LastMessages has the newest of the others' new messages, and ChangedAt
	// when the others last changed the task, the time the list is in order of.
	ListTaskChangesResponse struct {
		Tasks           []Task
		NewMessages     map[int64]int
		StatusChangedAt map[int64]time.Time
		LastMessages    map[int64]Message
		ChangedAt       map[int64]time.Time
	}

	// GetTaskOverviewResponse is, for every workspace of the user that has
	// tasks, its task counts and the first few tasks of its Active list: what
	// the workspaces page shows on each workspace's card.
	GetTaskOverviewResponse struct {
		Workspaces []WorkspaceTaskOverview
	}

	WorkspaceTaskOverview struct {
		WorkspaceID int64
		Counts      map[string]int64
		Tasks       []TaskPreview
	}

	// TaskPreview is the part of a task a list row shows.
	TaskPreview struct {
		ID           int64
		WorkspaceID  int64
		Title        string
		Status       string
		Assignee     string
		CronSchedule string
		CronDueAt    int64
		CreatedAt    time.Time
		UpdatedAt    time.Time
	}

	// TaskChange is where a task stands for the supervisor's task changes:
	// StatusChangedAt, when not zero, is when its status last changed, and
	// NewMessages how many messages its conversation gained, since the time
	// asked about; LastMessagePreview begins the newest of those.
	TaskChange struct {
		TaskID             int64
		WorkspaceID        int64
		Title              string
		Status             string
		StatusChangedAt    time.Time
		NewMessages        int
		LastMessageBy      string
		LastMessagePreview string
		AwaitingReply      bool
	}

	// TaskReplyState is whether a task awaits a reply, as the supervisor
	// tells it, and the newest message of its conversation.
	TaskReplyState struct {
		AwaitingReply bool
		LastMessageAt time.Time
		LastMessageBy string
	}

	RespondToTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		Action      string // "allow" | "reject" | "allow_all" | "text"
		Text        string // optional for "text" action
		Attachments []Attachment
		UserID      string
		// ClientKey names the message, so that the same one sent again
		// changes nothing; "" when the sender gave it none.
		ClientKey string
		// BySupervisor says the supervisor's task tool is making the change:
		// it is put down to the account's supervisor workspace.
		BySupervisor bool
	}

	// SendHeldMessageRequest sends the agent a message a Stop left
	// undelivered.
	SendHeldMessageRequest struct {
		WorkspaceID int64
		TaskID      int64
		MessageID   int64
		UserID      string
	}

	SendHeldMessageResponse struct {
		Task Task
		// Resumed says it put a blocked, completed or rejected one back.
		Resumed bool
	}

	RespondToTaskResponse struct {
		Task Task
		// MessageID is the message stored, 0 for none.
		MessageID int64
		// Duplicate says the task already had the message: nobody is told
		// of it a second time.
		Duplicate bool
		// Reopened says the reply put a completed task back to ongoing.
		Reopened bool
		// Resumed says it put a blocked, completed or rejected one back.
		Resumed bool
	}

	// ForkTaskRequest copies a task's conversation, from its first message up
	// to and including MessageID, into a new task. Status is the new task's:
	// the caller picks it, because only the caller knows whether the agent has
	// room to take it on now.
	ForkTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		MessageID   int64
		Status      string // "ongoing" | "notstarted"
		UserID      string
	}

	ForkTaskResponse struct {
		Task Task
	}

	UpdateTaskStatusRequest struct {
		WorkspaceID int64
		TaskID      int64
		Status      string
		UserID      string
		// BySupervisor says the supervisor's task tool is making the change:
		// it is put down to the account's supervisor workspace.
		BySupervisor bool
	}

	UpdateTaskStatusResponse struct {
		Task Task
	}

	UpdateTaskOrderRequest struct {
		WorkspaceID int64
		TaskID      int64
		SortOrder   float64
		UserID      string
	}

	UpdateTaskOrderResponse struct {
		Task Task
	}

	UpdateTaskAssigneeRequest struct {
		WorkspaceID int64
		TaskID      int64
		Assignee    string
		UserID      string
	}

	UpdateTaskAssigneeResponse struct {
		Task Task
	}

	UpdateTaskTitleRequest struct {
		WorkspaceID int64
		TaskID      int64
		Title       string
		UserID      string
	}

	UpdateTaskTitleResponse struct {
		Task Task
	}

	MoveTaskRequest struct {
		WorkspaceID            int64
		TaskID                 int64
		DestinationWorkspaceID int64
		UserID                 string
	}

	MoveTaskResponse struct {
		// Restarted says that the task was ongoing, and is to be offered anew.
		Restarted bool
		// TurnGoesOn says that the agent it left cannot be stopped, and may
		// still be in a turn on it.
		TurnGoesOn bool
		Task       Task
		// LeftTurn is the turn that was marked as running on the task, nil for none.
		LeftTurn *agentlink.CutTurn
	}

	UpdateTaskAllowAllCommandsRequest struct {
		WorkspaceID      int64
		TaskID           int64
		AllowAllCommands bool
		UserID           string
	}

	UpdateTaskAllowAllCommandsResponse struct {
		Task Task
	}

	UpdateTaskBodyRequest struct {
		WorkspaceID int64
		TaskID      int64
		Body        string
		UserID      string
	}

	UpdateTaskBodyResponse struct {
		Task Task
	}

	ReplyToTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		Text        string
		Attachments []Attachment
		UserID      string
		SlackUser   string
		// BySupervisor says the supervisor's task tool is making the change:
		// it is put down to the account's supervisor workspace.
		BySupervisor bool
	}

	ReplyToTaskResponse struct {
		Task      Task
		MessageID int64
		// Reopened says the reply put a completed task back to ongoing.
		Reopened bool
		// Resumed says it put a blocked, completed or rejected one back.
		Resumed bool
	}

	FollowUpTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		Text        string
		UserID      string
		// BySupervisor says the supervisor's task tool is making the change:
		// it is put down to the account's supervisor workspace.
		BySupervisor bool
	}

	FollowUpTaskResponse struct {
		Task      Task
		MessageID int64
	}

	DeleteTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
	}

	DeleteTaskResponse struct{}

	// FinishedTasksRequest names the account's tasks that are completed or
	// rejected and that nobody has touched since Before. To delete them, Most
	// is how many to try, by id from after After on.
	FinishedTasksRequest struct {
		UserID int64
		Before time.Time
		After  int64
		Most   int
	}

	// FinishedTasksResponse is how many were deleted, and the After to go on
	// from: 0 when there was no other.
	FinishedTasksResponse struct {
		Deleted int
		Last    int64
	}

	UpdateMessageMetadataRequest struct {
		WorkspaceID int64
		TaskID      int64
		MessageID   int64
		Metadata    any
		UserID      string
	}

	// CloseExpiredElicitationRequest names a question to the human by the
	// requestId in its metadata.
	CloseExpiredElicitationRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
		RequestID   string
	}

	CloseExpiredElicitationResponse struct {
		// Closed is false when no pending question has that requestId, or
		// its deadline has not passed yet.
		Closed bool
		// TaskClosed is the status that closed the question with its task.
		TaskClosed string
		Task       Task
	}

	// GetPublicFileRequest names a file by its public link: Kind is
	// PublicFileArtifacts (attachments) or PublicFileSkills, and Key the rest of the path.
	GetPublicFileRequest struct {
		Kind string
		Key  string
	}

	// GetPublicFileResponse is the file, or RedirectURL: a link signed for
	// a moment that reads it where it is kept, such as a private bucket.
	GetPublicFileResponse struct {
		Data        []byte
		ContentType string
		RedirectURL string
	}

	GetAttachmentRequest struct {
		WorkspaceID  int64
		TaskID       int64
		AttachmentID string
		UserID       string
		// LinkOnly skips reading the file when the attachment has a public link.
		LinkOnly bool
	}

	GetAttachmentResponse struct {
		Data     []byte
		Filename string
		MimeType string
		// URL is the public link, when attachments are kept in S3.
		URL string
	}

	UpdateScheduledTaskRequest struct {
		WorkspaceID      int64
		TaskID           int64
		Title            string
		Body             string
		Assignee         string
		CronSchedule     string
		AllowAllCommands bool
		ClearContext     bool
		ChosenAgent      string
		ChosenModel      string
		ChosenEffort     string
		ChosenMode       string
		UserID           string
		// KeepRunSettings writes the title, body and schedule alone: the
		// assignee, the switches and the agent choice above are not read.
		KeepRunSettings bool
		// Keep names what else is left as stored, and not read.
		Keep KeptSchedule
	}

	// KeptSchedule is what an update of a scheduled task leaves alone.
	KeptSchedule struct {
		Title        bool
		Body         bool
		CronSchedule bool
		// Of the run settings, not read with KeepRunSettings.
		Assignee         bool
		AllowAllCommands bool
		ClearContext     bool
		// Choice is the agent, model, reasoning level and mode.
		Choice bool
	}

	UpdateScheduledTaskResponse struct {
		Task Task
	}

	DailyStat struct {
		Date  string `json:"date"`
		Count int64  `json:"count"`
	}

	GlobalTaskStatsResponse struct {
		PendingTasks   int64 `json:"pendingTasks"`
		ScheduledTasks int64 `json:"scheduledTasks"`
	}

	// GetTaskLatencyStatsRequest asks for one workspace's task latency, or
	// the whole account's when WorkspaceID is 0.
	GetTaskLatencyStatsRequest struct {
		WorkspaceID int64
		UserID      string
		Range       string
		From        int64
		To          int64
		Aggregate   string
	}

	// TaskLatencyValue is one metric's aggregate over a bucket or the whole
	// period. Seconds is nil when no closed task had a value: a gap, not zero.
	TaskLatencyValue struct {
		Seconds *int64
		Count   int64
	}

	TaskLatencyPoint struct {
		PeriodStart  int64
		Closed       int64
		StartToClose TaskLatencyValue
		Worked       TaskLatencyValue
		Blocked      TaskLatencyValue
		NeedsInput   TaskLatencyValue
	}

	GetTaskLatencyStatsResponse struct {
		Granularity string
		Aggregate   string
		RangeStart  int64
		RangeEnd    int64
		Points      []TaskLatencyPoint
		Summary     TaskLatencyPoint
	}

	GetWorkspaceTaskCountsRequest struct {
		WorkspaceID int64
		WithForks   bool // the tasks of WorkspaceID's forks with its own
		UserID      string
	}

	GetWorkspaceStatsRequest struct {
		ID     int64  `json:"id"`
		UserID string `json:"userId"`
		Range  string `json:"range"` // 1d, 7d, week, 30d, month, custom
		From   int64  `json:"from"`  // unix timestamp for custom range
		To     int64  `json:"to"`    // unix timestamp for custom range
	}

	// GetStatsOfWorkspacesRequest asks for the workspace statistics summed
	// over WorkspaceIDs, over the window Range (and From/To for "custom")
	// names.
	GetStatsOfWorkspacesRequest struct {
		WorkspaceIDs []int64
		Range        string
		From         int64
		To           int64
	}

	GetDetailedWorkspaceStatsResponse struct {
		Summary    WorkspaceStatsSummary    `json:"summary"`
		Timeseries WorkspaceStatsTimeseries `json:"timeseries"`
		Heatmap    WorkspaceStatsHeatmap    `json:"heatmap"`
	}

	WorkspaceStatsSummary struct {
		TasksCompleted  int64 `json:"tasksCompleted"`
		TasksScheduled  int64 `json:"tasksScheduled"`
		Messages        int64 `json:"messages"`
		ManualApprovals int64 `json:"manualApprovals"`
		AutoApprovals   int64 `json:"autoApprovals"`
		Denies          int64 `json:"denies"`
	}

	WorkspaceStatsTimeseries struct {
		TasksCompleted []DailyStat `json:"tasksCompleted"`
		Messages       []DailyStat `json:"messages"`
	}

	HeatmapStat struct {
		Bucket string `json:"bucket"`
		Count  int64  `json:"count"`
	}

	WorkspaceStatsHeatmap struct {
		Granularity    string        `json:"granularity"` // "hour" or "day"
		RangeStart     int64         `json:"rangeStart"`  // unix timestamp
		RangeEnd       int64         `json:"rangeEnd"`    // unix timestamp
		TasksCompleted []HeatmapStat `json:"tasksCompleted"`
		Messages       []HeatmapStat `json:"messages"`
	}

	// GetUserStatsRequest asks for the same statistics as
	// GetWorkspaceStatsRequest, but summed over every workspace the user owns.
	// There is no ID to pass: the scope *is* the caller, taken from the
	// session, which is what makes the endpoint safe without an ownership
	// check of its own.
	GetUserStatsRequest struct {
		UserID string `json:"userId"`
		Range  string `json:"range"` // 1d, 7d, week, 30d, month, custom
		From   int64  `json:"from"`  // unix timestamp for custom range
		To     int64  `json:"to"`    // unix timestamp for custom range
	}

	// GetDetailedUserStatsResponse embeds the per-workspace response shape
	// verbatim so the account dashboard can render the very same components,
	// and adds the breakdown that only makes sense once several workspaces are
	// in view.
	GetDetailedUserStatsResponse struct {
		Summary    WorkspaceStatsSummary     `json:"summary"`
		Timeseries WorkspaceStatsTimeseries  `json:"timeseries"`
		Heatmap    WorkspaceStatsHeatmap     `json:"heatmap"`
		Workspaces []WorkspaceStatsBreakdown `json:"workspaces"`
	}

	// WorkspaceStatsBreakdown is one workspace's contribution to the account
	// totals over the same window.
	//
	// Name is resolved from the workspaces table rather than stored on the
	// telemetry row, so a renamed workspace reads correctly in history. A
	// workspace the user has since deleted keeps its rows and surfaces with an
	// empty name; the frontend labels that case rather than dropping the count,
	// which would make the breakdown fail to add up to the total.
	WorkspaceStatsBreakdown struct {
		WorkspaceID    string `json:"workspaceId"`
		Name           string `json:"name"`
		TasksCompleted int64  `json:"tasksCompleted"`
		Messages       int64  `json:"messages"`
	}

	User struct {
		ID        int64
		CreatedAt time.Time
		UpdatedAt time.Time
		Email     string
		Name      string
		Picture   string
	}

	FindOrCreateUserRequest struct {
		Email   string
		Name    string
		Picture string
		// Root is the server's root administrator, whom the license's
		// account limit never keeps out: it is how a full server is run.
		Root bool
		// SignUpRegion is the region the person chose to sign up in, empty
		// for a plain sign-in. On a server in a region, only its own makes
		// an account.
		SignUpRegion string
	}

	FindOrCreateUserResponse struct {
		User User
	}

	// LicenseSeats is how many accounts there are, and the most the license
	// allows; both zero when it sets no number.
	LicenseSeats struct {
		Accounts int64
		Max      int64
	}

	// CRUDEvent is the central structure for all CRUD events published via PubSub
	CRUDEvent struct {
		Action       Action       `json:"action"`
		WorkspaceID  int64        `json:"workspaceId"`
		UserID       int64        `json:"userId"`
		ResourceType ResourceType `json:"resourceType"`
		ResourceID   int64        `json:"resourceId"`
		Actor        Actor        `json:"actor"`  // 1: Human, 2: Agent, 3: Extension
		Origin       Origin       `json:"origin"` // 1: API, 2: MCP, 3: Scheduler, 4: Slack
		// TeamID is the team a team skill event goes to, its members.
		TeamID int64 `json:"teamId,omitempty"`
		// SubAction labels the action on Prometheus, from a fixed list:
		// a hook request's outcome.
		SubAction string `json:"subAction,omitempty"`
		// Hook labels a hook action on Prometheus: a built-in hook's name,
		// "custom" for an account's own, "unknown" when it is not known.
		Hook string `json:"hook,omitempty"`
		// NotStored counts the event on Prometheus only, never in the
		// database: an add-on's count of a failure.
		NotStored bool `json:"notStored,omitempty"`
		// StatusChanged is set on an ActionTaskUpdate whose write changed the
		// task's status, the only one a status update is sent for.
		StatusChanged bool `json:"statusChanged,omitempty"`
	}

	// Push subscription entities

	SavePushSubscriptionRequest struct {
		UserID      int64
		WorkspaceID int64
		Endpoint    string
		P256dh      string
		Auth        string
		UserAgent   string
		Types       []string // empty = all types
	}

	// RecordTelemetryRequest reports one client-side occurrence of Action.
	// Action is already resolved from the allowlist by the time it gets here,
	// so the controller never sees a name the client invented.
	RecordTelemetryRequest struct {
		Action      Action
		WorkspaceID int64
		UserID      string
	}

	DeletePushSubscriptionRequest struct {
		UserID   int64
		Endpoint string
	}

	CheckPushSubscriptionRequest struct {
		UserID      int64
		WorkspaceID int64
		Endpoint    string
	}

	DeletePushSubscriptionByWorkspaceRequest struct {
		UserID      int64
		WorkspaceID int64
		Endpoint    string
	}

	// Event entities

	EventFAQ struct {
		Q string
		A string
	}

	// Memory is one of a workspace's remembered notes. Size travels with the
	// list so a caller can show what is there without fetching every memory in
	// full; Content is only populated when one was asked for by name.
	Memory struct {
		ID          int64
		CreatedAt   time.Time
		UpdatedAt   time.Time
		WorkspaceID int64
		Name        string
		Content     string
		SizeBytes   int
	}

	ListMemoriesRequest struct {
		WorkspaceID int64
		UserID      string
	}

	ListMemoriesResponse struct {
		Memories []Memory
	}

	GetMemoryRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
	}

	GetMemoryResponse struct {
		Memory Memory
	}

	// Skill is one of an account's skills. Enabled is the account-wide
	// switch; WorkspaceIDs are the workspaces it is on in, and
	// WorkspaceEnabled says whether it is on in the workspace it was asked
	// for from, if any. An agent sees it only when both are on. Files is
	// only filled when one skill was asked for, and then without content.
	Skill struct {
		ID               int64
		CreatedAt        time.Time
		UpdatedAt        time.Time
		Name             string
		Description      string
		SourceType       string
		SourceRepo       string
		SourceRef        string
		SourceCommit     string
		SourcePath       string
		LocallyModified  bool
		FileCount        int
		TotalBytes       int
		Enabled          bool
		WorkspaceIDs     []int64
		WorkspaceEnabled bool
		Files            []SkillFile
	}

	SkillFile struct {
		Path      string
		SizeBytes int
		UpdatedAt time.Time
		Content   string
		// URL is where anyone can read the file, when skills are public. A
		// linked skill's files have none: a link stops reading them when the
		// team stops sharing them, and a public link would not.
		URL string
		// Version counts the file's writes, from 1.
		Version int64
	}

	SkillImportSkip struct {
		Name   string
		Path   string
		Reason string
	}

	// SearchSkillsRequest finds an account's skills by name or description,
	// as seen from WorkspaceID, or from the account when it is 0. An empty
	// Query matches every skill, and a Limit of 0 returns every match.
	// EnabledOnly keeps only what that workspace's agent sees: the skills on
	// for the account and on in the workspace.
	SearchSkillsRequest struct {
		WorkspaceID int64
		UserID      string
		Query       string
		Limit       int
		Offset      int
		EnabledOnly bool
	}

	SearchSkillsResponse struct {
		Skills []Skill
		Total  int
		// Builtin are the server's own skills a person starts by name; only a
		// workspace's list has them, and Total leaves them out.
		Builtin []BuiltinSkill
	}

	// BuiltinSkill is a skill the server serves to every workspace.
	BuiltinSkill struct {
		Name        string
		Description string
	}

	GetSkillRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
	}

	GetSkillResponse struct {
		Skill Skill
	}

	// SetSkillEnabledRequest turns a skill on or off in WorkspaceID, or for
	// the whole account when it is 0.
	SetSkillEnabledRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
		Enabled     bool
	}

	SetSkillEnabledResponse struct {
		Skill Skill
	}

	GetSkillFileRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
		Path        string
	}

	// GetSkillFileResponse is a file with its skill.
	GetSkillFileResponse struct {
		Skill Skill
		File  SkillFile
	}

	// SaveSkillFileRequest writes a file. Version is the one the writer read,
	// 0 for no file yet; without it a file is replaced whatever its version.
	SaveSkillFileRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
		Path        string
		Content     string
		Version     *int64
	}

	SaveSkillFileResponse struct {
		Skill Skill
		File  SkillFile
	}

	DeleteSkillRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
	}

	DeleteSkillFileRequest struct {
		WorkspaceID int64
		UserID      string
		Name        string
		Path        string
	}

	DeleteSkillFileResponse struct {
		Skill Skill
	}

	// ImportSkillsRequest imports every skill the URL names, or only those
	// whose directories Skills lists, into the account, and turns each on in
	// the workspaces WorkspaceIDs lists.
	ImportSkillsRequest struct {
		UserID       string
		URL          string
		Overwrite    bool
		Skills       []string
		WorkspaceIDs []int64
		// List offers the skills as Candidates and imports nothing.
		List bool
		// Progress, when set, is told as the import's files are stored.
		Progress ImportProgress
	}

	// ImportProgress is told that done of an import's total files are
	// stored: once with none done, once the download is read, then after
	// each file.
	ImportProgress func(done, total int)

	// SkillImportCandidate is a skill a repository too large to import whole
	// offers, for the import to be asked again naming the ones wanted.
	SkillImportCandidate struct {
		Name       string
		Path       string
		SkillBytes int64
		Reason     string
	}

	ImportSkillsResponse struct {
		Imported   []Skill
		Skipped    []SkillImportSkip
		Candidates []SkillImportCandidate
		// TooLarge says an import of the repository must name its skills.
		TooLarge     bool
		SourceRepo   string
		SourceRef    string
		SourceCommit string
	}

	Event struct {
		ID                int64
		CreatedAt         time.Time
		UpdatedAt         time.Time
		UserID            int64
		Name              string
		PayloadGuidelines string
	}

	CreateEventRequest struct {
		Name              string
		PayloadGuidelines string
		UserID            string
	}

	CreateEventResponse struct {
		Event Event
	}

	GetEventRequest struct {
		ID     int64
		UserID string
	}

	GetEventResponse struct {
		Event Event
	}

	ListEventsRequest struct {
		UserID string
	}

	ListEventsResponse struct {
		Events []Event
		// Uses holds, by event, what the account has that listens to it or
		// names it; an event nothing uses has no entry.
		Uses map[int64]EventUses
	}

	// EventUses is what one event is used by: the triggers that turn it
	// into work, and the workflows that name it, as their start event, a
	// step's event or the event a step fires.
	EventUses struct {
		Triggers  int
		Workflows int
	}

	UpdateEventRequest struct {
		ID                int64
		UserID            string
		PayloadGuidelines string
	}

	UpdateEventResponse struct {
		Event Event
	}

	DeleteEventRequest struct {
		ID     int64
		UserID string
	}

	// EventTrigger entities

	EventTrigger struct {
		ID               int64
		CreatedAt        time.Time
		UpdatedAt        time.Time
		EventID          int64
		WorkspaceID      int64
		UserID           int64
		Title            string
		Body             string
		Assignee         string
		CronSchedule     string
		AllowAllCommands bool
		EmitEventID      int64
		// TargetKind and TargetID name an add-on's target the trigger makes
		// its work in, when WorkspaceID is 0.
		TargetKind string
		TargetID   int64
		// Status is model.EventTrigger's.
		Status string
	}

	CreateEventTriggerRequest struct {
		EventID          int64
		WorkspaceID      int64
		Title            string
		Body             string
		Assignee         string
		CronSchedule     string
		AllowAllCommands bool
		EmitEventID      int64
		UserID           string
		TargetKind       string
		TargetID         int64
	}

	CreateEventTriggerResponse struct {
		EventTrigger EventTrigger
	}

	GetEventTriggerRequest struct {
		ID     int64
		UserID string
	}

	GetEventTriggerResponse struct {
		EventTrigger EventTrigger
	}

	ListEventTriggersRequest struct {
		EventID int64
		UserID  string
	}

	ListEventTriggersResponse struct {
		EventTriggers []EventTrigger
	}

	UpdateEventTriggerRequest struct {
		ID               int64
		UserID           string
		WorkspaceID      int64
		Title            string
		Body             string
		Assignee         string
		CronSchedule     string
		AllowAllCommands bool
		EmitEventID      int64
		TargetKind       string
		TargetID         int64
		// Keep names what the request did not carry, and so what stays as
		// stored.
		Keep KeptTriggerFields
	}

	// KeptTriggerFields are the parts of a trigger an update leaves alone. The
	// place is the workspace, or the add-on's target.
	KeptTriggerFields struct {
		Place            bool
		Title            bool
		Body             bool
		Assignee         bool
		CronSchedule     bool
		AllowAllCommands bool
		EmitEventID      bool
	}

	UpdateEventTriggerResponse struct {
		EventTrigger EventTrigger
	}

	DeleteEventTriggerRequest struct {
		ID     int64
		UserID string
	}

	ListTasksFromEventRequest struct {
		EventID int64
		UserID  string
	}

	ListTasksFromEventResponse struct {
		Tasks []Task
		// Made is what the add-ons' triggers made of the event, by each
		// target's key; nil when no add-on lists any.
		Made map[string]any
	}

	// TriggerError refuses an event trigger: its target is not one the
	// server has, or the trigger takes what its target does not.
	TriggerError struct {
		Message string
	}

	// Workflow entities (experimental)

	Workflow struct {
		ID           int64
		CreatedAt    time.Time
		UpdatedAt    time.Time
		UserID       int64
		Name         string
		Description  string
		StartEventID int64
		Layout       string
	}

	CreateWorkflowRequest struct {
		Name         string
		Description  string
		StartEventID int64
		UserID       string
	}

	CreateWorkflowResponse struct {
		Workflow Workflow
	}

	GetWorkflowRequest struct {
		ID     int64
		UserID string
	}

	GetWorkflowResponse struct {
		Workflow Workflow
	}

	ListWorkflowsRequest struct {
		UserID string
	}

	ListWorkflowsResponse struct {
		Workflows []Workflow
		// Shapes holds, by workflow, how many steps it has and in how many
		// workspaces they make tasks; a workflow with no step has no entry.
		Shapes map[int64]WorkflowShape
	}

	// WorkflowShape is the size of one workflow: its steps, and the
	// workspaces they make tasks in, each counted once.
	WorkflowShape struct {
		Steps      int
		Workspaces int
	}

	// UpdateWorkflowRequest carries only the mutable fields. Each is a pointer
	// so a PATCH can distinguish "not supplied" from "set to empty" — a layout
	// save must not blank the description, and vice versa.
	UpdateWorkflowRequest struct {
		ID           int64
		UserID       string
		Name         *string
		Description  *string
		StartEventID *int64
		Layout       *string
	}

	UpdateWorkflowResponse struct {
		Workflow Workflow
	}

	DeleteWorkflowRequest struct {
		ID     int64
		UserID string
	}

	// WorkflowStep entities

	WorkflowStep struct {
		ID               int64
		CreatedAt        time.Time
		UpdatedAt        time.Time
		WorkflowID       int64
		UserID           int64
		EventID          int64
		WorkspaceID      int64
		EmitEventID      int64
		Title            string
		Body             string
		Assignee         string
		AllowAllCommands bool
		// Status is model.EventTrigger's.
		Status string
	}

	CreateWorkflowStepRequest struct {
		WorkflowID       int64
		EventID          int64
		WorkspaceID      int64
		EmitEventID      int64
		Title            string
		Body             string
		Assignee         string
		AllowAllCommands bool
		UserID           string
	}

	CreateWorkflowStepResponse struct {
		WorkflowStep WorkflowStep
	}

	ListWorkflowStepsRequest struct {
		WorkflowID int64
		UserID     string
	}

	ListWorkflowStepsResponse struct {
		WorkflowSteps []WorkflowStep
	}

	// UpdateWorkflowStepRequest is what changes of a step: a nil field stays
	// as it is.
	UpdateWorkflowStepRequest struct {
		ID               int64
		WorkflowID       int64
		UserID           string
		WorkspaceID      *int64
		EmitEventID      *int64
		Title            *string
		Body             *string
		Assignee         *string
		AllowAllCommands *bool
	}

	UpdateWorkflowStepResponse struct {
		WorkflowStep WorkflowStep
	}

	DeleteWorkflowStepRequest struct {
		ID         int64
		WorkflowID int64
		UserID     string
	}

	ListTasksFromWorkflowRequest struct {
		WorkflowID int64
		UserID     string
	}

	ListTasksFromWorkflowResponse struct {
		Tasks []Task
	}

	// Workflow text mode

	GetWorkflowTextRequest struct {
		ID     int64
		UserID string
	}

	GetWorkflowTextResponse struct {
		Text    string
		Version string
	}

	ReplaceWorkflowFromTextRequest struct {
		ID     int64
		UserID string
		Text   string
		// Version, when set, is the workflow the text was edited from.
		Version string
	}

	ReplaceWorkflowFromTextResponse struct {
		Workflow  Workflow
		StepCount int
	}
)

const (
	PubSubTopicCRUD int64 = 1
	PubSubTopicMCP  int64 = 2
)

// What a task fires when it completes. Stored on Task.CompletionTriggerType to
// record the author's choice, which a non-zero WorkflowID alone cannot express:
// choosing a workflow also sets EventID to that workflow's start event.
const (
	CompletionTriggerNone     int16 = 0
	CompletionTriggerEvent    int16 = 1
	CompletionTriggerWorkflow int16 = 2
)

// EventPublishedPayload is an event as it was published, by an agent or a hook.
type EventPublishedPayload struct {
	EventID int64
	Name    string
	// Subject is an optional one-line name for what happened, such as "Jira
	// issue ABC-1234", which a trigger's title takes through {{EVENT_SUBJECT}}.
	// Only a hook sets one.
	Subject string
	Payload string
	FAQ     []EventFAQ
	// WorkflowID is set when the publishing task was part of a workflow run.
	// It scopes the consumer's fan-out to that workflow's steps instead of the
	// global event triggers; zero keeps the original global behavior.
	WorkflowID int64
	// Depth counts how many hops this run has already taken, so a cyclic graph
	// exhausts a budget instead of spawning tasks forever.
	Depth int
	// DeliveryID is the hook delivery that published it, when one did: what
	// it sets off names it, so an audit trail follows a request to the tasks
	// and issues it made.
	DeliveryID int64
}

const (
	ActorHuman Actor = 1
	ActorAgent Actor = 2
	// ActorExtension is work done by a desktop extension acting on the user's
	// behalf. It is neither of the other two: counting it as human overstates
	// what a person did, and counting it as agent puts it in the same bucket as
	// the thing the workspace exists to measure.
	//
	// Appended, never inserted — the value is stored on every telemetry row, so
	// renumbering would silently reinterpret history.
	ActorExtension Actor = 3
	// ActorHook is a request from an outside service through a hook URL: no
	// person did it, and no agent.
	ActorHook Actor = 4
)

const (
	ResourceUser ResourceType = iota + 1
	ResourceWorkspace
	ResourceTask
	ResourceMessage
	// Appended, like the actions below: a machine belongs to an account and a
	// session to a machine, so neither could be folded into the four above.
	ResourceMachine
	ResourceSession
	ResourceSkill
	ResourcePano
	ResourceHookRegistration
	ResourceTeam
	ResourceTeamSkill
	// ResourceAddOn is an add-on's own resource, which only it reads.
	ResourceAddOn
)

func (r ResourceType) String() string {
	switch r {
	case ResourceUser:
		return "user"
	case ResourceWorkspace:
		return "workspace"
	case ResourceTask:
		return "task"
	case ResourceMessage:
		return "message"
	case ResourceMachine:
		return "machine"
	case ResourceSession:
		return "session"
	case ResourceSkill:
		return "skill"
	case ResourcePano:
		return "pano"
	case ResourceHookRegistration:
		return "hook_registration"
	case ResourceTeam:
		return "team"
	case ResourceTeamSkill:
		return "team_skill"
	case ResourceAddOn:
		return "addon"
	}
	return "unknown"
}

const (
	OriginInvalid Origin = iota
	OriginAPI
	OriginMCP
	OriginScheduler
	OriginSlack
)

func (e *TriggerError) Error() string { return e.Message }

func (o Origin) String() string {
	switch o {
	case OriginInvalid:
		return "invalid"
	case OriginAPI:
		return "api"
	case OriginMCP:
		return "mcp"
	case OriginScheduler:
		return "scheduler"
	case OriginSlack:
		return "slack"
	}
	return "unknown"
}

func (o Origin) Int64() int64 {
	return int64(o)
}

type contextKey string

const OriginContextKey contextKey = "event_origin"

func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, OriginContextKey, o)
}

func GetOrigin(ctx context.Context) Origin {
	if ctx == nil {
		return OriginInvalid
	}
	if o, ok := ctx.Value(OriginContextKey).(Origin); ok {
		return o
	}
	return OriginInvalid
}

// TaskAgent is the agent behind a request, as it named itself, and the model
// it was running. ID and ModelID are their rows once registered; a status
// change made under it records those.
type TaskAgent struct {
	Name     string
	Model    string
	Effort   string
	ID       int64
	ModelID  int64
	EffortID int64
}

const TaskAgentContextKey contextKey = "task_agent"

type statusFromKey struct{}

// WithStatusFrom makes a status change apply only to a task still in from: a
// change the server itself makes, decided on what it had read.
func WithStatusFrom(ctx context.Context, from string) context.Context {
	return context.WithValue(ctx, statusFromKey{}, from)
}

// GetStatusFrom is the status WithStatusFrom attached, or "".
func GetStatusFrom(ctx context.Context) string {
	from, _ := ctx.Value(statusFromKey{}).(string)
	return from
}

// WithTaskAgent attaches the agent, and its ids as the repository reads them:
// through attribution, which records them on the rows the request writes.
func WithTaskAgent(ctx context.Context, a TaskAgent) context.Context {
	ctx = attribution.WithAgent(ctx, attribution.Agent{ID: a.ID, ModelID: a.ModelID, EffortID: a.EffortID})
	return context.WithValue(ctx, TaskAgentContextKey, a)
}

// GetTaskAgent is the agent WithTaskAgent attached, or the zero value.
func GetTaskAgent(ctx context.Context) TaskAgent {
	if ctx == nil {
		return TaskAgent{}
	}
	a, _ := ctx.Value(TaskAgentContextKey).(TaskAgent)
	return a
}

// WithAgentWorkspace says which workspace's agent made the request: the
// workspace itself, a fork and not its parent, since a fork runs its own tasks.
// It is kept in attribution, where the repository reads it.
func WithAgentWorkspace(ctx context.Context, workspaceID int64) context.Context {
	return attribution.WithWorkspace(ctx, workspaceID)
}

// GetAgentWorkspace is the workspace WithAgentWorkspace attached, or 0.
func GetAgentWorkspace(ctx context.Context) int64 {
	return attribution.Workspace(ctx)
}

// WithPerson says which signed-in person made the request, from their session.
// It is kept in attribution, where the repository reads it.
func WithPerson(ctx context.Context, personID int64) context.Context {
	return attribution.WithPerson(ctx, personID)
}

// WithTokensPerson says whose client asks, as its token's claims name them:
// member, or, for a token the account's person made by hand, that person. One
// of an agent launched for the account names nobody.
func WithTokensPerson(ctx context.Context, member, account string, byHand bool) context.Context {
	if member == "" && byHand {
		return attribution.WithClientOf(ctx, monoflake.IDFromBase62(account).Int64())
	}
	return WithAgentPerson(ctx, monoflake.IDFromBase62(member).Int64())
}

// WithoutClientOf has what is written under ctx be work of the people whose
// task the workspace's agent is on, though the token is the person's own.
func WithoutClientOf(ctx context.Context) context.Context {
	return attribution.WithClientOf(ctx, 0)
}

// WithAgentPerson says whose agent makes the request, as its token names them.
func WithAgentPerson(ctx context.Context, personID int64) context.Context {
	return attribution.WithAgentPerson(ctx, personID)
}

// WithAgentAt says which task the agent that asked is on, for whose work it
// makes; 0 for a task or an agent not known.
func WithAgentAt(ctx context.Context, workspaceID, taskID, agentID int64) context.Context {
	return attribution.WithAt(ctx, attribution.At{WorkspaceID: workspaceID, TaskID: taskID, AgentID: agentID})
}

// GetPerson is the person WithPerson attached, or 0, also under an agent's
// workspace.
func GetPerson(ctx context.Context) int64 {
	return attribution.Person(ctx)
}

// WithAnswer says that what is written under ctx is personID's answer to a
// card; 0 is an answer no person gave.
func WithAnswer(ctx context.Context, personID int64) context.Context {
	return attribution.WithAnswer(ctx, personID)
}

const callingSupervisorKey contextKey = "calling_supervisor"

// WithCallingSupervisor says which workspace a request to the account-wide
// server is from, as its launch token names it: the supervisor or a fork of it.
func WithCallingSupervisor(ctx context.Context, workspaceID int64) context.Context {
	return context.WithValue(ctx, callingSupervisorKey, workspaceID)
}

// GetCallingSupervisor is the workspace WithCallingSupervisor attached, or 0
// for a request whose token names only the account.
func GetCallingSupervisor(ctx context.Context) int64 {
	id, _ := ctx.Value(callingSupervisorKey).(int64)
	return id
}

const accountServerKey contextKey = "account_server"

// WithAccountServer says a request came in through the account-wide MCP
// server, whichever token it carries.
func WithAccountServer(ctx context.Context) context.Context {
	return context.WithValue(ctx, accountServerKey, true)
}

// ByAccountServer is whether WithAccountServer marked the request.
func ByAccountServer(ctx context.Context) bool {
	by, _ := ctx.Value(accountServerKey).(bool)
	return by
}

// SupervisorWorkspaceName is the name of an account's supervisor workspace, as
// model.SupervisorWorkspaceName.
const SupervisorWorkspaceName = "supervisor"

// IsSupervisor is whether this is a supervisor workspace itself, and not a
// fork of one, which has a name of its own.
func (w Workspace) IsSupervisor() bool {
	return w.ForkOfID == 0 && w.Name == SupervisorWorkspaceName
}

const (
	ActionUserCreate Action = iota + 1
	ActionUserUpdate
	ActionUserDelete
	ActionWorkspaceCreate
	ActionWorkspaceUpdate
	ActionWorkspaceDelete
	ActionTaskCreate
	ActionTaskUpdate
	ActionTaskDelete
	ActionMessageCreate
	ActionMessageUpdate
	ActionMessageDelete
	ActionTaskComplete               Action = 13
	ActionTaskApproveManual          Action = 14
	ActionTaskFromScheduled          Action = 15
	ActionTaskRejectManual           Action = 16
	ActionMCPToolCall                Action = 20
	ActionMCPPermissionManual        Action = 21
	ActionMCPPermissionAuto          Action = 22
	ActionTaskAllowAllCommandsToggle Action = 23
	// A model chosen from the interface. Recorded through the same controller
	// as the browser reports below, but emitted by the backend right after it
	// asks the agent to switch — so it stays out of ClientReportableAction,
	// which exists to say what a browser may claim, and this is not claimed.
	ActionAgentModelSelect Action = 24
	ActionEventPublished   Action = 30
	// Local-AI feature usage, reported by the browser rather than emitted by
	// the backend: these models run in the user's own tab, so nothing
	// server-side ever observes them. See ClientReportableAction, which is the
	// allowlist of what a browser is permitted to claim.
	ActionLocalAITitleGenerate Action = 40
	ActionLocalAIRecordingEnd  Action = 41
	// Interface usage, reported by the browser for the same reason: a keypress,
	// a search and a copy all begin and end in the tab, so the report is the
	// only evidence there is. Same allowlist, same ownership check.
	ActionUIShortcutUse    Action = 50
	ActionUISearch         Action = 51
	ActionUISearchOpen     Action = 52
	ActionUICopyLink       Action = 53
	ActionUICopyMarkdown   Action = 54
	ActionUITrajectoryView Action = 55
	ActionUICopyCode       Action = 56
	// A dictation finished with a phone's own speech recognition (an iPhone's,
	// an iPad's or an Android's) rather than the local Whisper model, which is
	// ActionLocalAIRecordingEnd. Browser-reported: the audio never leaves the
	// phone's recogniser for us to see.
	ActionUIDictationEnd Action = 57
	// Machines and the agents run on them, all emitted by the backend right
	// after it does the work — an enrolment, a delete, a kill switch, a
	// session row, a terminal socket. None of them is browser-reported and
	// none belongs in ClientReportableAction: the server is what observes
	// every one, so there is nothing for a client to claim.
	//
	// The three machine actions carry no workspace, and that is not an
	// omission: a machine belongs to an account and runs agents for many
	// workspaces at once, so there is no one workspace to attribute an
	// enrolment to. The session and terminal actions do carry one, because a
	// session knows which workspace it is working in.
	ActionMachineAdd     Action = 60
	ActionMachineRemove  Action = 61
	ActionMachineDisable Action = 62
	// Three moments rather than one, because the gaps between them are where
	// launching an agent goes wrong: a create with no open is a launch that
	// never started, and the interval between open and close is how long an
	// agent actually ran.
	ActionMachineSessionCreate Action = 63
	ActionMachineSessionOpen   Action = 64
	ActionMachineSessionClose  Action = 65
	// Somebody watching an agent work. The attach is already audited for the
	// same reason it is counted here — that a person opened a terminal, and
	// when they left, is the fact worth keeping. What they typed is not.
	ActionMachineTerminalOpen  Action = 66
	ActionMachineTerminalClose Action = 67
	// The other half of the kill switch. Numbered after the terminal actions
	// rather than beside its opposite because these are only ever appended;
	// the pairing is in the names, not the values.
	ActionMachineEnable Action = 68
	// A person stopping an agent, as distinct from one that ended.
	//
	// Close counts every session that finishes, however it finished — the
	// daemon reports the same terminal state whether the agent completed,
	// crashed, or was cut short. Only the request distinguishes somebody
	// deciding this was not working, which is the more interesting of the two.
	ActionMachineSessionKill Action = 69
	// Asking for an enrolment code: the first half of adding a machine.
	//
	// Counted separately from the enrolment itself because the gap between
	// them is the install funnel — somebody who asks for a code and never
	// redeems it got stuck installing the daemon, and that is invisible if
	// only the finished enrolments are counted.
	ActionMachineEnrolCodeCreate Action = 70
	// Retired: the gateway's task-concurrency limit, changed from the
	// interface. Kept for the counts already stored; an agent now runs one
	// task at a time and nothing records this.
	ActionAgentConcurrencySelect Action = 71
	// Which kind of agent process was launched for a workspace. Two actions
	// rather than one action with a kind attribute, so acp-gateway and
	// claude-code are two directly comparable counts instead of a value
	// buried inside one bucket.
	ActionAgentLaunchClaudeCode Action = 72
	// Retired: the gateway's old MCP mode. Kept for the counts already
	// stored; a gateway launch is now ActionAgentLaunchACPNativeV1 or V2.
	ActionAgentLaunchACPGateway Action = 73
	// Skills used from the interface. An agent's skill tools are already
	// counted as MCP tool calls, so these skip an MCP-origin context rather
	// than count the same read twice.
	ActionSkillImport Action = 74
	ActionSkillView   Action = 75
	ActionSkillSearch Action = 76
	// A conversation forked into a new task from the interface. The new task
	// is also counted as a task_create.
	ActionTaskFork Action = 77
	// A site shared into a workspace from the Chrome extension, or withdrawn.
	// Backend-observed, on the browser socket.
	ActionSiteShare   Action = 78
	ActionSiteUnshare Action = 79
	// A workspace fork made, and merged back into its parent. The fork is
	// also counted as a workspace_create, so the workspace count stays true;
	// the merge is recorded against the parent, which is what survives it.
	ActionWorkspaceForkCreate Action = 80
	ActionWorkspaceForkMerge  Action = 81
	// Spin up: a task handed to an agent of its own — fork, move, launch —
	// composed in the browser from three calls the server counts one by one,
	// so the browser is the only one that knows they were one action.
	ActionUISpinUp Action = 82
	// A daemon asked from the panel to restart, or to install the update it
	// offered. Counted once the machine has been sent it; the daemon's next
	// hello is what says whether it came back.
	ActionMachineRestart Action = 83
	ActionMachineUpdate  Action = 84
	// The desktop app's side panel opening, reported by the browser: it is
	// a layout change in the window, which nothing on the server sees.
	ActionUISidePanelOpen Action = 85
	// A link in a task or message opened in that side panel instead of the
	// system browser. Browser-reported for the same reason.
	ActionUISidePanelLink Action = 86
	// A person answering the OAuth consent page, before an app gets a code
	// for a workspace's MCP server or the supervisor's. Backend-observed: the
	// server is what issues the code. The supervisor's carry workspace 0,
	// because what it is granted is the whole account.
	ActionOAuthConsentAllow Action = 87
	ActionOAuthConsentDeny  Action = 88
	// A task's title changed after it was created: renamed by hand, or by the
	// browser's local model naming a task created without one. Kept apart
	// from task_update so a rename does not send "status updated" emails and
	// pushes, and so the two can be told apart in the counts.
	ActionTaskTitleUpdate Action = 89
	// A skill turned on or off for agents from the interface.
	ActionSkillEnable  Action = 90
	ActionSkillDisable Action = 91
	// A reaction sent from a message's quick-reaction menu, reported by the
	// browser: on the server it is an ordinary reply, indistinguishable from
	// one typed out.
	ActionUIMessageReact Action = 92
	// An agent picked from the ACP registry's list in a launch form, reported
	// by the browser: the launch itself carries only the id, typed or picked.
	ActionUIAcpAgentPick Action = 93
	// A Pano doc written, deleted, commented on or given attachments, by the
	// person or by an agent.
	ActionPanoCreate  Action = 94
	ActionPanoUpdate  Action = 95
	ActionPanoDelete  Action = 96
	ActionPanoComment Action = 97
	ActionPanoAttach  Action = 98
	// A Pano doc linked to a task: by a chat that named the doc, or by the
	// one task its agent was on when it wrote the doc.
	ActionPanoLink Action = 99
	// A native ACP v1 agent connected, counted when a fresh connection comes
	// up (not on a resume), and each turn it ran. Backend-observed, on the
	// /api/acp/v1 socket.
	ActionACPV1Connect Action = 100
	ActionACPV1Turn    Action = 101
	// An acp-gateway launched in native ACP v1 mode. V2 is retired: no
	// gateway or server speaks it. Kept for any count already stored.
	ActionAgentLaunchACPNativeV1 Action = 102
	ActionAgentLaunchACPNativeV2 Action = 103
	// A reasoning level asked of the connected agent from the interface;
	// backend-emitted, like ActionAgentModelSelect.
	ActionAgentEffortSelect Action = 104
	// A native ACP v1 agent logged out on a person's /logout.
	ActionACPV1Logout Action = 105
	// A workspace given a new id from its settings, which revokes every MCP
	// token issued for the old one. Recorded against the new id.
	ActionWorkspaceResetID Action = 106
	// A comment on a step of a task's plan, sent to the agent. Reported by
	// the browser: the server sees only the message it becomes.
	ActionUIPlanComment Action = 107
	// A link followed from a task's links panel. Reported by the browser: the
	// server sees nothing of it.
	ActionUITaskLinkOpen Action = 108
	// A task opened from its workspace's card on the workspaces page.
	// Reported by the browser: the server sees only the task being read.
	ActionUIOverviewTaskOpen Action = 109
	// A person allowing an app on the supervisor's consent page with Read
	// only chosen. A read-write allow is ActionOAuthConsentAllow.
	ActionOAuthConsentAllowReadOnly Action = 110
	// A hook registered in an account, which gives it a URL outside services
	// fire its events through. Emitted by the backend; workspace 0, since a
	// registration belongs to the account.
	ActionHookRegister Action = 111
	// A request to a hook URL with the right token, once its delivery has
	// ended, under its outcome (HookReceiveOutcomes). Emitted by the
	// backend, like the two below; workspace 0, like a registration. Counted
	// on Prometheus only, never stored: there is one per provider request.
	ActionHookReceive Action = 112
	// A queued request the hook refused, such as for a wrong signature.
	ActionHookReject Action = 113
	// A request whose events were published.
	ActionHookPublish Action = 114
	// A team created. Emitted by the backend, like the three below; workspace
	// 0, since a team belongs to no workspace.
	ActionTeamCreate Action = 115
	// An invitation to a team created.
	ActionTeamInvite Action = 116
	// An invitation to a team accepted.
	ActionTeamJoin Action = 117
	// A workspace shared with a team, or its group changed; it carries the
	// workspace.
	ActionWorkspaceShare Action = 118
	// A teammate's task cloned into one of the account's workspaces, which
	// it carries.
	ActionTeamTaskClone Action = 119
	// A team's memory saved by a member; workspace 0. Teams no longer have
	// a memory of their own: kept so the rows recorded still read.
	ActionTeamMemorySave Action = 120
	// A teammate's skill linked into the account; workspace 0. Nothing
	// sends it since links were retired; kept so past counts still read.
	ActionTeamSkillAdd Action = 121
	// A teammate's memory included in, or left out of, the memory index of
	// one of the account's shared workspaces, which it carries.
	ActionTeammateMemoryInclude Action = 122
	ActionTeammateMemoryExclude Action = 123
	// A Pano doc shared with a team; workspace 0, as the Pano is the
	// account's.
	ActionPanoShare Action = 124
	// One of a teammate's memories read by a person, from the team
	// workspace of one of the account's workspaces, which it carries.
	ActionTeammateMemoryView Action = 125
	// A team workspace's skill created, deleted for every workspace, given
	// to it by a member, or opted into or out of by a workspace, which it
	// carries (0 from the team's page).
	ActionTeamSkillCreate Action = 126
	ActionTeamSkillDelete Action = 127
	ActionTeamSkillGive   Action = 128
	ActionTeamSkillOptIn  Action = 129
	ActionTeamSkillOptOut Action = 130
	// A person signing in, by any provider or the root token, and signing
	// out. Emitted by the backend; workspace 0, since a session belongs to
	// the account. A session renewed by its refresh cookie is no sign-in.
	ActionUserSignIn  Action = 131
	ActionUserSignOut Action = 132
	// A workspace preset saved or removed from the settings page; emitted by
	// the backend.
	ActionPresetCreate Action = 133
	ActionPresetDelete Action = 134
	// A preset put into the composer with #name. Browser-reported: choosing
	// it begins and ends in the tab.
	ActionUIPresetInsert Action = 135
	// A machine's own session cap set or cleared; emitted by the backend,
	// workspace 0 like the other machine actions.
	ActionMachineSessionLimitSet Action = 136
	// An invitation's email sent, or the send failed and the inviter has only
	// the link. Emitted by the backend; workspace 0, like the other team
	// actions, and the invitation's team.
	ActionTeamInviteEmailSent   Action = 137
	ActionTeamInviteEmailFailed Action = 138
	// An invitation revoked by a member, or declined by its invitee.
	ActionTeamInviteRevoke  Action = 139
	ActionTeamInviteDecline Action = 140
	// An invitation that reached its expiry unaccepted and unrevoked, counted
	// once by the hourly sweep, as its inviter.
	ActionTeamInviteExpire Action = 141
	// Autoscroll paused for a task from its chat minimap. Browser-reported:
	// the pause lives only in the tab.
	ActionUIAutoscrollPause Action = 142
	// An agent's reply that carried a card drawn with A2UI. Backend-emitted:
	// the server validated and stored it.
	ActionA2UIReply Action = 143
	// A person's click on a card's Button, posted as their reply.
	// Backend-emitted: the server checked the card and stored the reply.
	ActionA2UIAction Action = 144
	// An agent's question to the human drawn as an A2UI card (elicit with
	// mode a2ui). Backend-emitted: the server validated and posted it.
	ActionA2UIElicit Action = 145
	// An agent's reply that updated a card already in the task instead of
	// posting one. Backend-emitted: the server merged and stored it.
	ActionA2UIUpdate Action = 146
	// An agent's card posted to the task's Slack thread as Block Kit rather
	// than as its text. Backend-emitted: the server posted it.
	ActionA2UISlack Action = 147
	// An agent's card that came as A2UI's MCP binding, an embedded resource,
	// rather than as ui's array. Backend-emitted: the server stored it.
	ActionA2UIResource Action = 148
	// An agent's card that draws a Chart, from our own catalog: a reply, a
	// question or an update. Backend-emitted: the server stored it.
	ActionA2UIChart Action = 149
	// An agent's card that draws a Progress bar, from our own catalog: a
	// reply, a question or an update. Backend-emitted: the server stored it.
	ActionA2UIProgress Action = 150
	// A workspace preset edited from the settings page: its body, its name
	// or both. Emitted by the backend.
	ActionPresetUpdate Action = 151
	// Text selected in an agent's message, quoted into the reply or copied
	// from the toolbar under it. Browser-reported: it happens only in the tab.
	ActionUISelectionQuote Action = 152
	ActionUISelectionCopy  Action = 153
	// A woken machine's agent taken back as running, or stopped because the
	// server would not take it back. Emitted by the backend.
	ActionMachineSessionResume Action = 154
	ActionMachineSessionRefuse Action = 155
	// An account's own settings saved from its settings page, such as its
	// 12h or 24h clock. Emitted by the backend; no workspace.
	ActionAccountSettingsUpdate Action = 156
	// An account's data downloaded from its settings page. Emitted by the
	// backend; no workspace. The account is emailed that it was asked for.
	ActionAccountExport Action = 157
	// An agent's session restarted from its terminal or its machine's page:
	// stopped, then started again after a countdown. Browser-reported, since
	// the server sees only a stop and a launch.
	ActionUISessionRestart Action = 158
	// A team workspace's mission and self-learning note set, or copied from
	// a member's workspace. Emitted by the backend; no workspace.
	ActionTeamWorkspaceTextsSave Action = 159
	// A workspace's git sync set up or changed, and a push of its skills
	// and memory, under its outcome (GitSyncPushOutcomes): one that made a
	// commit, or one that failed. Emitted by the backend.
	ActionGitSyncSave Action = 160
	ActionGitSyncPush Action = 161
	// A team workspace's git sync set up or changed by a member, and a push
	// of its skills, under its outcome as above. Emitted by the backend; no
	// workspace.
	ActionTeamGitSyncSave Action = 162
	ActionTeamGitSyncPush Action = 163
	// A native ACP v1 agent taking a task's session up again, and one it
	// could not, whose task went on in a new session. Emitted by the backend.
	ActionACPV1SessionRestore     Action = 164
	ActionACPV1SessionRestoreFail Action = 165
	// A native ACP v1 task's session restarted onto a model or reasoning
	// level the agent would not switch it to live. Emitted by the backend.
	ActionACPV1SessionRestart Action = 166
	// A native ACP v1 turn whose answer or reasoning was shown while the
	// agent wrote it. Emitted by the backend.
	ActionACPV1TurnStreamed Action = 167
	// A tool call opened in the chat's activity group, and the group's
	// visibility setting changed; browser-reported.
	ActionUIToolActivityInspect    Action = 168
	ActionUIToolActivityVisibility Action = 169
	// A session's agent began waiting on a person, its question shown on its
	// terminal: what turns the terminal yellow. Emitted by the backend, once
	// per change, and notified when the workspace asks for it.
	ActionSessionAsking Action = 170
	// An issue report handed on to GitHub from the Report an issue dialog;
	// browser-reported, since the report goes from the tab to GitHub.
	ActionUIIssueReport Action = 171
	// A mode picked for a native ACP agent's session, from the picker or
	// with /mode.
	ActionAgentModeSelect Action = 172
	// A custom ACP agent saved to, or removed from, a machine from its page.
	ActionMachineCustomAgentSave   Action = 173
	ActionMachineCustomAgentRemove Action = 174
	// The acp-gateway program an account runs on a machine, set or cleared
	// from its page.
	ActionMachineAcpGatewaySet Action = 175
	// An add-on's own action, under the sub-action <add-on>.<action> the
	// add-on lists; emitted by the backend, through the add-on's Host.Count.
	ActionAddOn Action = 176
	// An account deleted from its settings page. Emitted by the backend; no
	// workspace, and never stored: the account's rows are gone.
	ActionAccountDelete Action = 177
	// A native ACP v1 turn taken over from another server or connection while
	// it ran, the agent asked nothing again. Emitted by the backend.
	ActionACPV1TurnTakeOver Action = 178
	// A message a Stop left undelivered, sent by the person. Emitted by the
	// backend.
	ActionMessageSendHeld Action = 179
	// An account's data import: approved, then done, refused or failed, one
	// of AccountImportOutcomes. Emitted by the backend; no workspace.
	ActionAccountImport Action = 180

	// ActionTaskBlockersUpdate is a change of what a task waits on, by a
	// person or an agent, a new task's first ones included.
	ActionTaskBlockersUpdate Action = 181
	// A workspace moved to another account. Told to the account it left and to
	// the one it is in; an add-on that moves it counts it, so it is not.
	ActionWorkspaceMove Action = 182
)

// HookReceiveOutcomes are how a request to a hook URL ends: the sub-actions
// ActionHookReceive is counted under, named as its delivery's status.
var HookReceiveOutcomes = []string{"published", "rejected", "ignored", "duplicate", "failed"}

// How a git sync push ends: the sub-actions ActionGitSyncPush and
// ActionTeamGitSyncPush are counted under.
const (
	GitSyncPushSuccess = "success"
	GitSyncPushFailed  = "failed"
)

// GitSyncPushOutcomes are every outcome a git sync push is counted under.
var GitSyncPushOutcomes = []string{GitSyncPushSuccess, GitSyncPushFailed}

// The hook label of a hook action that is not a built-in hook's name: an
// account's own hook, whose name is its owner's to choose, and a
// registration whose hook is not known where the action happened.
const (
	HookLabelCustom  = "custom"
	HookLabelUnknown = "unknown"
)

// HookActions are the actions counted under a hook label.
var HookActions = []Action{ActionHookRegister, ActionHookReceive, ActionHookReject, ActionHookPublish}

// ClientReportableAction resolves an action name a browser is allowed to
// report into its Action.
//
// The allowlist is the security boundary for the telemetry ingest route.
// Every other action is emitted by the backend after it has done the work it
// describes, so accepting an arbitrary name from a client would let a caller
// mint task or message events it never performed and skew the same counters
// the real ones feed.
func ClientReportableAction(name string) (Action, bool) {
	switch name {
	case "local_ai_title_generate":
		return ActionLocalAITitleGenerate, true
	case "local_ai_recording_end":
		return ActionLocalAIRecordingEnd, true
	case "ui_shortcut_use":
		return ActionUIShortcutUse, true
	case "ui_search":
		return ActionUISearch, true
	case "ui_search_open":
		return ActionUISearchOpen, true
	case "ui_copy_link":
		return ActionUICopyLink, true
	case "ui_copy_markdown":
		return ActionUICopyMarkdown, true
	case "ui_trajectory_view":
		return ActionUITrajectoryView, true
	case "ui_copy_code":
		return ActionUICopyCode, true
	case "ui_dictation_end":
		return ActionUIDictationEnd, true
	case "ui_spin_up":
		return ActionUISpinUp, true
	case "ui_side_panel_open":
		return ActionUISidePanelOpen, true
	case "ui_side_panel_link":
		return ActionUISidePanelLink, true
	case "ui_message_react":
		return ActionUIMessageReact, true
	case "ui_acp_agent_pick":
		return ActionUIAcpAgentPick, true
	case "ui_plan_comment":
		return ActionUIPlanComment, true
	case "ui_task_link_open":
		return ActionUITaskLinkOpen, true
	case "ui_overview_task_open":
		return ActionUIOverviewTaskOpen, true
	case "ui_preset_insert":
		return ActionUIPresetInsert, true
	case "ui_autoscroll_pause":
		return ActionUIAutoscrollPause, true
	case "ui_selection_quote":
		return ActionUISelectionQuote, true
	case "ui_selection_copy":
		return ActionUISelectionCopy, true
	case "ui_session_restart":
		return ActionUISessionRestart, true
	case "ui_tool_activity_inspect":
		return ActionUIToolActivityInspect, true
	case "ui_tool_activity_visibility":
		return ActionUIToolActivityVisibility, true
	case "ui_issue_report":
		return ActionUIIssueReport, true
	}
	return 0, false
}

func (a Action) String() string {
	switch a {
	case ActionUserCreate:
		return "user_create"
	case ActionUserUpdate:
		return "user_update"
	case ActionUserDelete:
		return "user_delete"
	case ActionWorkspaceCreate:
		return "workspace_create"
	case ActionWorkspaceUpdate:
		return "workspace_update"
	case ActionWorkspaceDelete:
		return "workspace_delete"
	case ActionTaskCreate:
		return "task_create"
	case ActionTaskUpdate:
		return "task_update"
	case ActionTaskDelete:
		return "task_delete"
	case ActionMessageCreate:
		return "message_create"
	case ActionMessageUpdate:
		return "message_update"
	case ActionMessageDelete:
		return "message_delete"
	case ActionTaskComplete:
		return "task_complete"
	case ActionTaskApproveManual:
		return "task_approve_manual"
	case ActionTaskFromScheduled:
		return "task_from_scheduled"
	case ActionTaskRejectManual:
		return "task_reject_manual"
	case ActionMCPToolCall:
		return "mcp_tool_call"
	case ActionMCPPermissionManual:
		return "mcp_permission_manual"
	case ActionMCPPermissionAuto:
		return "mcp_permission_auto"
	case ActionTaskAllowAllCommandsToggle:
		return "task_allow_all_commands_toggle"
	case ActionAgentModelSelect:
		return "agent_model_select"
	case ActionEventPublished:
		return "event_published"
	case ActionLocalAITitleGenerate:
		return "local_ai_title_generate"
	case ActionLocalAIRecordingEnd:
		return "local_ai_recording_end"
	case ActionUIShortcutUse:
		return "ui_shortcut_use"
	case ActionUISearch:
		return "ui_search"
	case ActionUISearchOpen:
		return "ui_search_open"
	case ActionUICopyLink:
		return "ui_copy_link"
	case ActionUICopyMarkdown:
		return "ui_copy_markdown"
	case ActionUITrajectoryView:
		return "ui_trajectory_view"
	case ActionUICopyCode:
		return "ui_copy_code"
	case ActionUIDictationEnd:
		return "ui_dictation_end"
	case ActionMachineAdd:
		return "machine_add"
	case ActionMachineRemove:
		return "machine_remove"
	case ActionMachineDisable:
		return "machine_disable"
	case ActionMachineSessionCreate:
		return "machine_session_create"
	case ActionMachineSessionOpen:
		return "machine_session_open"
	case ActionMachineSessionClose:
		return "machine_session_close"
	case ActionMachineTerminalOpen:
		return "machine_terminal_open"
	case ActionMachineTerminalClose:
		return "machine_terminal_close"
	case ActionMachineEnable:
		return "machine_enable"
	case ActionMachineSessionKill:
		return "machine_session_kill"
	case ActionMachineEnrolCodeCreate:
		return "machine_enrol_code_create"
	case ActionAgentConcurrencySelect:
		return "agent_concurrency_select"
	case ActionAgentLaunchClaudeCode:
		return "agent_launch_claude_code"
	case ActionAgentLaunchACPGateway:
		return "agent_launch_acp_gateway"
	case ActionSkillImport:
		return "skill_import"
	case ActionSkillView:
		return "skill_view"
	case ActionSkillSearch:
		return "skill_search"
	case ActionTaskFork:
		return "task_fork"
	case ActionSiteShare:
		return "site_share"
	case ActionSiteUnshare:
		return "site_unshare"
	case ActionWorkspaceForkCreate:
		return "workspace_fork_create"
	case ActionWorkspaceForkMerge:
		return "workspace_fork_merge"
	case ActionUISpinUp:
		return "ui_spin_up"
	case ActionMachineRestart:
		return "machine_restart"
	case ActionMachineUpdate:
		return "machine_update"
	case ActionUISidePanelOpen:
		return "ui_side_panel_open"
	case ActionUISidePanelLink:
		return "ui_side_panel_link"
	case ActionOAuthConsentAllow:
		return "oauth_consent_allow"
	case ActionOAuthConsentDeny:
		return "oauth_consent_deny"
	case ActionTaskTitleUpdate:
		return "task_title_update"
	case ActionSkillEnable:
		return "skill_enable"
	case ActionSkillDisable:
		return "skill_disable"
	case ActionUIMessageReact:
		return "ui_message_react"
	case ActionUIAcpAgentPick:
		return "ui_acp_agent_pick"
	case ActionPanoCreate:
		return "pano_create"
	case ActionPanoUpdate:
		return "pano_update"
	case ActionPanoDelete:
		return "pano_delete"
	case ActionPanoComment:
		return "pano_comment"
	case ActionPanoAttach:
		return "pano_attach"
	case ActionPanoLink:
		return "pano_link"
	case ActionACPV1Connect:
		return "acp_v1_connect"
	case ActionACPV1Turn:
		return "acp_v1_turn"
	case ActionAgentLaunchACPNativeV1:
		return "agent_launch_acp_native_v1"
	case ActionAgentLaunchACPNativeV2:
		return "agent_launch_acp_native_v2"
	case ActionAgentEffortSelect:
		return "agent_effort_select"
	case ActionACPV1Logout:
		return "acp_v1_logout"
	case ActionWorkspaceResetID:
		return "workspace_reset_id"
	case ActionUIPlanComment:
		return "ui_plan_comment"
	case ActionUITaskLinkOpen:
		return "ui_task_link_open"
	case ActionUIOverviewTaskOpen:
		return "ui_overview_task_open"
	case ActionOAuthConsentAllowReadOnly:
		return "oauth_consent_allow_read_only"
	case ActionHookRegister:
		return "hook_register"
	case ActionHookReceive:
		return "hook_receive"
	case ActionHookReject:
		return "hook_reject"
	case ActionHookPublish:
		return "hook_publish"
	case ActionTeamCreate:
		return "team_create"
	case ActionTeamInvite:
		return "team_invite"
	case ActionTeamJoin:
		return "team_join"
	case ActionWorkspaceShare:
		return "workspace_share"
	case ActionTeamTaskClone:
		return "team_task_clone"
	case ActionTeamMemorySave:
		return "team_memory_save"
	case ActionTeamSkillAdd:
		return "team_skill_add"
	case ActionTeammateMemoryInclude:
		return "teammate_memory_include"
	case ActionTeammateMemoryExclude:
		return "teammate_memory_exclude"
	case ActionPanoShare:
		return "pano_share"
	case ActionTeammateMemoryView:
		return "teammate_memory_view"
	case ActionTeamSkillCreate:
		return "team_skill_create"
	case ActionTeamSkillDelete:
		return "team_skill_delete"
	case ActionTeamSkillGive:
		return "team_skill_give"
	case ActionTeamSkillOptIn:
		return "team_skill_opt_in"
	case ActionTeamSkillOptOut:
		return "team_skill_opt_out"
	case ActionUserSignIn:
		return "user_signin"
	case ActionUserSignOut:
		return "user_signout"
	case ActionPresetCreate:
		return "preset_create"
	case ActionPresetDelete:
		return "preset_delete"
	case ActionUIPresetInsert:
		return "ui_preset_insert"
	case ActionMachineSessionLimitSet:
		return "machine_session_limit_set"
	case ActionTeamInviteEmailSent:
		return "team_invite_email_sent"
	case ActionTeamInviteEmailFailed:
		return "team_invite_email_failed"
	case ActionTeamInviteRevoke:
		return "team_invite_revoke"
	case ActionTeamInviteDecline:
		return "team_invite_decline"
	case ActionTeamInviteExpire:
		return "team_invite_expire"
	case ActionUIAutoscrollPause:
		return "ui_autoscroll_pause"
	case ActionA2UIReply:
		return "a2ui_reply"
	case ActionA2UIAction:
		return "a2ui_action"
	case ActionA2UIElicit:
		return "a2ui_elicit"
	case ActionA2UIUpdate:
		return "a2ui_update"
	case ActionA2UISlack:
		return "a2ui_slack"
	case ActionA2UIResource:
		return "a2ui_resource"
	case ActionA2UIChart:
		return "a2ui_chart"
	case ActionA2UIProgress:
		return "a2ui_progress"
	case ActionPresetUpdate:
		return "preset_update"
	case ActionUISelectionQuote:
		return "ui_selection_quote"
	case ActionUISelectionCopy:
		return "ui_selection_copy"
	case ActionMachineSessionResume:
		return "machine_session_resume"
	case ActionMachineSessionRefuse:
		return "machine_session_refuse"
	case ActionAccountSettingsUpdate:
		return "account_settings_update"
	case ActionAccountExport:
		return "account_export"
	case ActionAccountImport:
		return "account_import"
	case ActionTaskBlockersUpdate:
		return "task_blockers_update"
	case ActionWorkspaceMove:
		return "workspace_move"
	case ActionAccountDelete:
		return "account_delete"
	case ActionUISessionRestart:
		return "ui_session_restart"
	case ActionTeamWorkspaceTextsSave:
		return "team_workspace_texts_save"
	case ActionGitSyncSave:
		return "git_sync_save"
	case ActionGitSyncPush:
		return "git_sync_push"
	case ActionTeamGitSyncSave:
		return "team_git_sync_save"
	case ActionTeamGitSyncPush:
		return "team_git_sync_push"
	case ActionACPV1SessionRestore:
		return "acp_v1_session_restore"
	case ActionACPV1SessionRestoreFail:
		return "acp_v1_session_restore_fail"
	case ActionACPV1SessionRestart:
		return "acp_v1_session_restart"
	case ActionACPV1TurnStreamed:
		return "acp_v1_turn_streamed"
	case ActionUIToolActivityInspect:
		return "ui_tool_activity_inspect"
	case ActionUIToolActivityVisibility:
		return "ui_tool_activity_visibility"
	case ActionSessionAsking:
		return "session_asking"
	case ActionUIIssueReport:
		return "ui_issue_report"
	case ActionAgentModeSelect:
		return "agent_mode_select"
	case ActionMachineCustomAgentSave:
		return "machine_custom_agent_save"
	case ActionMachineCustomAgentRemove:
		return "machine_custom_agent_remove"
	case ActionMachineAcpGatewaySet:
		return "machine_acp_gateway_set"
	case ActionAddOn:
		return "addon"
	case ActionMessageSendHeld:
		return "message_send_held"
	case ActionACPV1TurnTakeOver:
		return "acp_v1_turn_takeover"
	}
	return "unknown"
}

// ── Machines ────────────────────────────────────────────────────────────────

type (
	// CreateEnrolmentCodeRequest asks for a short code to type on a machine.
	CreateEnrolmentCodeRequest struct {
		UserID string
	}

	// CreateEnrolmentCodeResponse carries the code back exactly once. It is
	// stored hashed, so this is the only moment it can be shown.
	CreateEnrolmentCodeResponse struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expiresAt"`
	}

	// EnrolMachineRequest is what a daemon sends to trade a code for identity.
	//
	// There is no UserID: the caller is not authenticated, and the code is what
	// decides whose machine this becomes. Taking an account from the request
	// would let anyone enrol a machine into anyone's account.
	EnrolMachineRequest struct {
		Code     string
		Name     string
		Hostname string
		OS       string
		Arch     string
		Version  string
	}

	// EnrolMachineResponse is returned once. The token is never recoverable.
	EnrolMachineResponse struct {
		MachineID string `json:"machineId"`
		// UserID is the account this machine now belongs to. Not a secret —
		// the daemon just traded a code issued by that account — and it is
		// what lets the daemon name itself in the headers on every later
		// connection, so a mismatch between token and claim is something the
		// backend can refuse rather than something it has to infer.
		UserID       string `json:"userId"`
		MachineToken string `json:"machineToken"`
	}
)

type (
	// MachineTokenNotKeptRequest is a machine saying it could not store the
	// token it was sent.
	MachineTokenNotKeptRequest struct {
		MachineID, UserID int64
		TokenHash         string
	}

	// MachineCredentialRequest names a connected machine, from its socket.
	MachineCredentialRequest struct {
		MachineID int64
		UserID    int64
		// From is the address it connects from, and CanKeep a daemon that can
		// be handed a new token on this connection.
		From    string
		CanKeep bool
		// TokenHash is of the token the connection came in with.
		TokenHash string
	}

	// MachineCredentialResponse is whether the machine is held until it is
	// confirmed, and otherwise the new token to send it, empty for none.
	MachineCredentialResponse struct {
		Held bool
		// Stale is one held because its token was replaced on another
		// connection: nobody can confirm it.
		Stale bool
		Token string
	}

	ConfirmMachineRequest struct {
		UserID    string
		MachineID string
		// ConnectedFrom is the address the person was shown.
		ConnectedFrom string
	}

	// MachineView is one machine as the control panel sees it.
	//
	// Online is **derived** here rather than stored, from LastSeenAt against a
	// threshold. A stored flag says "online" forever when a daemon is killed,
	// which is exactly the moment somebody is looking at the screen to find out.
	MachineView struct {
		ID         string     `json:"id"`
		Name       string     `json:"name"`
		Hostname   string     `json:"hostname"`
		OS         string     `json:"os"`
		Arch       string     `json:"arch"`
		Version    string     `json:"version"`
		Enabled    bool       `json:"enabled"`
		Online     bool       `json:"online"`
		LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
		CreatedAt  time.Time  `json:"createdAt"`

		AvailableVersion string `json:"availableVersion,omitempty"`
		// CredentialStale is a machine whose token was made before somebody
		// left the account, and which has not taken a new one.
		CredentialStale bool `json:"credentialStale,omitempty"`
		// NeedsConfirmation is one nothing is sent to until the account's
		// person confirms it, shown where it connects from.
		// WillNeedConfirmation is one that would, if somebody left now.
		NeedsConfirmation bool `json:"needsConfirmation,omitempty"`
		// TokenNotKept is one that could not store the token it was sent.
		TokenNotKept         bool       `json:"tokenNotKept,omitempty"`
		ConnectedFrom        string     `json:"connectedFrom,omitempty"`
		ConnectedSince       *time.Time `json:"connectedSince,omitempty"`
		WillNeedConfirmation bool       `json:"willNeedConfirmation,omitempty"`
		// NeedsUpdate is a connected machine whose agentrqd cannot keep a new
		// token, known to the server it is connected to.
		NeedsUpdate bool `json:"needsUpdate,omitempty"`

		// Sessions is how many are still running on this machine. Zero is a
		// real answer here, unlike Metrics: a machine with no agents on it is
		// exactly what "0" should say.
		Sessions int `json:"sessions"`

		// MaxSessions is this machine's own cap, null when it uses the
		// server's. SessionLimit is the one that applies, and SessionCeiling
		// the server's, which an own cap cannot exceed; 0 is no cap.
		MaxSessions    *int `json:"maxSessions"`
		SessionLimit   int  `json:"sessionLimit"`
		SessionCeiling int  `json:"sessionCeiling"`
		// SessionLimitFrom names the setting of an older agentrqd that holds
		// the machine below the server's limit, such as "machineFlag" for its
		// --max-per-machine, or "olderDaemon" for an agentrqd too old to
		// take the server's limit; empty when SessionLimit is the server's.
		SessionLimitFrom string `json:"sessionLimitFrom,omitempty"`

		// Metrics is the last snapshot the daemon reported, or nil if it has
		// not reported one. Nil rather than a zeroed struct: a machine that
		// has never said how much memory it has is a different thing from one
		// that has none.
		Metrics *MachineMetricsView `json:"metrics,omitempty"`

		// Agents is what each agent on it is doing, filled only for the
		// supervisor.
		Agents []AgentState `json:"agents,omitempty"`
	}

	// MachineMetricsView is what a machine last said about itself.
	MachineMetricsView struct {
		// MemAvailable is what a new process could get, not what is unused —
		// on Linux "free" excludes the page cache and reads alarmingly low on
		// a perfectly healthy machine.
		MemTotal     int64 `json:"memTotal"`
		MemAvailable int64 `json:"memAvailable"`

		CPUPercent float64 `json:"cpuPercent"`

		// LoadAvg is absent on Windows, and must render as absent rather than
		// as three zeroes — which would read as a perfectly idle machine.
		LoadAvg []float64 `json:"loadAvg,omitempty"`

		UptimeSec int64 `json:"uptimeSec"`

		// Disks is per mount, never one number: a machine can be 2% full and
		// still fail to check out a repository, because the full filesystem is
		// the one that matters.
		Disks []MachineDiskView `json:"disks,omitempty"`

		// ReportedAt is when the machine measured this, so a stale snapshot
		// can be shown as stale rather than as current.
		ReportedAt time.Time `json:"reportedAt"`
	}

	// MachineDiskView is one filesystem's space.
	MachineDiskView struct {
		Mount string `json:"mount"`
		Total int64  `json:"total"`
		Free  int64  `json:"free"`
	}

	// RecordMachineMetricsRequest is a daemon's report about its own machine.
	//
	// The machine id comes from the authenticated socket, never from the
	// payload: a daemon may only ever describe itself.
	RecordMachineMetricsRequest struct {
		MachineID    int64
		MemTotal     int64
		MemAvailable int64
		CPUPercent   float64
		LoadAvg      []float64
		UptimeSec    int64
		Disks        []MachineDiskView
		ReportedAt   time.Time
		// Caps are the daemon's caps in force, nil from an agentrqd that
		// does not report them.
		Caps *DaemonCaps
	}

	// DaemonCaps are the caps a daemon applies: PerProfile to the account on
	// its socket, PerMachine to all of them; 0 is no cap.
	DaemonCaps struct {
		PerProfile     int
		PerProfileFrom DaemonCapSource
		PerMachine     int
		PerMachineFrom DaemonCapSource
	}

	// MachineSessionLimitRequest asks for the limit the server sends a
	// machine's daemon, and the one that applies there.
	MachineSessionLimitRequest struct {
		MachineID int64
		UserID    int64
	}

	// MachineSessionLimitResponse: Limit is what the daemon is sent, the
	// machine's own cap held to the server's; Applied and From are the
	// machine view's SessionLimit and SessionLimitFrom.
	MachineSessionLimitResponse struct {
		Limit   int
		Applied int
		From    string
	}

	// ReconcileSessionsRequest ends the sessions a machine is not running.
	//
	// Running is what the daemon says it is supervising. Everything else this
	// machine has marked live has ended without anybody being told.
	// RecordAvailableVersionRequest stores a release a daemon has found.
	//
	// The machine id comes from the authenticated socket, never the payload:
	// a daemon may only ever describe itself.
	RecordAvailableVersionRequest struct {
		MachineID int64
		// Version is empty when the daemon is current again, which clears the
		// offer rather than leaving a machine advertising an update it has
		// already installed.
		Version string
	}

	// ApproveMachineUpdateRequest is a person saying yes to losing their
	// sessions on one machine, for one release.
	ApproveMachineUpdateRequest struct {
		UserID    string
		MachineID string
		Version   string
	}
	ApproveMachineUpdateResponse struct {
		MachineID int64
		Version   string
		// RunningVersion is what the machine last said it runs, which decides
		// whether it can be updated from the panel at all.
		RunningVersion string
	}

	// RestartDaemonRequest is a person asking a machine's daemon to restart,
	// which stops its sessions and starts them again.
	RestartDaemonRequest struct {
		UserID    string
		MachineID string
	}
	RestartDaemonResponse struct {
		MachineID int64
		// RunningVersion is what the machine last said it runs.
		RunningVersion string
	}

	// RecordMachineCommandRequest counts a restart or update sent to a
	// machine. Resolved ids: the handler has just read the machine.
	RecordMachineCommandRequest struct {
		UserID    string
		MachineID int64
		Action    Action
	}

	// RecordMachineVersionRequest is what a daemon says it is running, from
	// its hello — the only message that knows.
	RecordMachineVersionRequest struct {
		MachineID int64
		Version   string
	}

	ReconcileSessionsRequest struct {
		MachineID int64
		// UserID owns the machine, from its socket like MachineID.
		UserID  int64
		Running []int64
		// Scoped is a daemon whose list names only this machine's sessions
		// (wire.CapabilityProfileSessions). Only then is a named session the
		// server has no row of stopped: from an older daemon it may be
		// another profile's, another account's.
		Scoped bool
		// TokenKey is the fingerprint of the secret this server signs
		// agents' tokens with; blank looks for no agent signed with another.
		TokenKey string
		// InUse says whether that secret is the stored one, asked only once a
		// session looks stale: to one that is not, none is. Nil: it is.
		InUse func(context.Context) (bool, error)
	}

	// ReconcileSessionsResponse is what the server decided about the
	// sessions the daemon named. Resumed were away and are running again;
	// Stop are those it would not take back, which the daemon is to kill.
	// Stale are running with a token this server refuses, and Ended were and
	// have ended: both are to start again.
	ReconcileSessionsResponse struct {
		Resumed []SessionView
		Stop    []int64
		Stale   []SessionView
		Ended   []SessionView
	}

	// StaleSessionRequest asks whether a session about to end is to start
	// again. MachineID is the socket's, TokenKey as in ReconcileSessions.
	StaleSessionRequest struct {
		MachineID int64
		UserID    int64
		SessionID int64
		TokenKey  string
		// InUse as in ReconcileSessionsRequest.
		InUse func(context.Context) (bool, error)
	}

	// ActiveSessionRequest asks whether a workspace already has an agent
	// running, from the database rather than from a live connection.
	ActiveSessionRequest struct {
		UserID      string
		WorkspaceID string
		// Agent narrows it to one agent's session (SessionAgent); blank asks
		// for any agent's.
		Agent string
	}

	// ActiveSessionsResponse is every agent running for a workspace, the
	// newest first.
	ActiveSessionsResponse struct {
		Sessions []SessionView
	}

	// RecordSessionKillRequest counts a person stopping an agent.
	//
	// Base62 as it arrives from the route and the session view, because the
	// caller is a REST handler that has just read the session.
	RecordSessionKillRequest struct {
		UserID      string
		WorkspaceID string
		SessionID   string
		// Kind is the session's: a sign-in is no agent, and stopping one is
		// not counted.
		Kind string
	}

	// RecordTerminalViewRequest counts a person watching a session's terminal.
	//
	// Already-resolved ids rather than base62 strings, because the caller is
	// the socket handler and it has them as numbers — it authorised the attach
	// by looking the session up.
	RecordTerminalViewRequest struct {
		UserID      int64
		WorkspaceID int64
		SessionID   int64
		// Open distinguishes the attach from the detach. Two actions rather
		// than one with a duration, because the socket can be closed by a
		// crash, and half an interval is worse than two counts.
		Open bool
	}

	// RecordSignInRequest counts a person signing in, or (SignOut) out.
	RecordSignInRequest struct {
		UserID  int64
		SignOut bool
	}

	// RecordOAuthConsentRequest counts a person allowing (Allowed) or
	// denying an app on the OAuth consent page. WorkspaceID is 0 for the
	// supervisor, which is granted the whole account, and for a deny where
	// the page offered a choice of workspaces: none was chosen.
	RecordOAuthConsentRequest struct {
		UserID      int64
		WorkspaceID int64
		Allowed     bool
		// ReadOnly is an allow with Read only chosen, on the supervisor's page.
		ReadOnly bool
	}

	// ConsentWorkspace is a workspace offered on the OAuth consent page, with
	// the labels add-ons write beside it, such as the teams it is shared with.
	ConsentWorkspace struct {
		ID     int64
		Name   string
		Labels []ConsentLabel
	}

	// ConsentLabel is a name written beside a workspace on the consent page,
	// shown as Unnamed when it could mislead.
	ConsentLabel struct {
		Name    string
		Unnamed string
	}

	// ConsentWorkspaces are the workspaces the consent page offers, and what
	// their labels name, for its search (Find, such as "team").
	ConsentWorkspaces struct {
		Workspaces []ConsentWorkspace
		Find       []string
	}

	// RecordACPV1Request counts a native ACP v1 connection coming up, (Turn)
	// one turn it ran, (Logout) the agent logging out, a task's session
	// (Restore) taken up again or (RestoreFail) not, (Restart) restarted
	// onto a new model or level, or (Streamed) a turn shown while the agent
	// wrote it.
	RecordACPV1Request struct {
		UserID      int64
		WorkspaceID int64
		Turn        bool
		Logout      bool
		Restore     bool
		RestoreFail bool
		Restart     bool
		Streamed    bool
		ModeSelect  bool
		TakeOver    bool
	}

	// RecordSiteShareRequest counts a site shared into (Shared) or withdrawn
	// from a workspace.
	RecordSiteShareRequest struct {
		UserID      int64
		WorkspaceID int64
		Shared      bool
	}

	GetSessionRequest struct {
		UserID    string
		SessionID string
	}
	GetSessionResponse struct {
		Session SessionView `json:"session"`
	}

	// WorkspaceSessionResponse answers "is an agent running here, and which
	// one" for a single workspace.
	//
	// A pointer so that "nothing is running" is `null` rather than a
	// SessionView full of zero values. An empty struct would arrive at the
	// interface as a session with no id, which reads as a session right up to
	// the point something tries to open it.
	//
	// Sessions is every agent running there, newest first; Session is the
	// newest of them, for the callers that know only one.
	WorkspaceSessionResponse struct {
		Session  *SessionView  `json:"session"`
		Sessions []SessionView `json:"sessions"`
	}

	ListMachinesRequest struct {
		UserID string
	}
	ListMachinesResponse struct {
		Machines []MachineView `json:"machines"`
	}

	GetMachineRequest struct {
		UserID    string
		MachineID string
		// NeedSessions fails the request where what the machine runs cannot be
		// counted, rather than showing none.
		NeedSessions bool
	}
	GetMachineResponse struct {
		Machine MachineView `json:"machine"`
	}

	// UpdateMachineRequest renames or enables/disables a machine.
	//
	// Both fields are pointers so "not mentioned" and "set to empty/false" are
	// different requests. Without that, a rename would silently re-enable a
	// machine somebody had deliberately turned off.
	UpdateMachineRequest struct {
		UserID    string
		MachineID string
		Name      *string
		Enabled   *bool
		// MaxSessions sets the machine's own cap when SetMaxSessions is
		// true; nil then clears it back to the server's.
		SetMaxSessions bool
		MaxSessions    *int
	}
	UpdateMachineResponse struct {
		Machine MachineView `json:"machine"`
	}

	DeleteMachineRequest struct {
		UserID    string
		MachineID string
	}
)

type (
	// SessionView is one agent session as the control panel sees it.
	SessionView struct {
		ID        string `json:"id"`
		MachineID string `json:"machineId"`
		// MachineName is which machine this agent is running on. Only the
		// single-session read fills it: a list is already one machine's.
		MachineName string `json:"machineName,omitempty"`
		WorkspaceID string `json:"workspaceId,omitempty"`
		// WorkspaceName is which workspace this agent is working in.
		//
		// Carried beside the id because the id is not an answer to anybody:
		// a machine runs agents for several workspaces at once, and a list of
		// sessions that says only "claude-code" three times cannot be read.
		WorkspaceName string `json:"workspaceName,omitempty"`
		Kind          string `json:"kind"`
		// Agent is the agent it runs, as a launch names it: claude-code, or
		// an ACP agent's registry id. Blank on a session from before.
		Agent string `json:"agent,omitempty"`
		// Model and Effort are what the launch asked for, blank for the
		// agent's default: Claude Code in a terminal reports neither.
		Model  string `json:"model,omitempty"`
		Effort string `json:"effort,omitempty"`
		// Asking is a question of the agent's waiting on its terminal.
		Asking    bool       `json:"asking,omitempty"`
		Status    string     `json:"status"`
		ExitCode  *int       `json:"exitCode,omitempty"`
		Restored  bool       `json:"restored,omitempty"`
		Cols      int        `json:"cols,omitempty"`
		Rows      int        `json:"rows,omitempty"`
		StartedAt *time.Time `json:"startedAt,omitempty"`
		EndedAt   *time.Time `json:"endedAt,omitempty"`
		CreatedAt time.Time  `json:"createdAt"`
		// Autocompact, Mode and AllowUnverified are the rest of what the
		// launch asked for, to start the agent again with; no page reads them.
		Autocompact     string `json:"-"`
		Mode            string `json:"-"`
		AllowUnverified bool   `json:"-"`
		// TokenKey says what the agent's token was made under, for why it
		// was stopped.
		TokenKey string `json:"-"`
		// StopAsked is a session somebody asked to stop; no page reads it.
		StopAsked bool `json:"-"`
		// Restarting is a session a restart has marked, and not yet replaced.
		Restarting bool `json:"-"`
	}

	CreateSessionRequest struct {
		UserID      string
		MachineID   string
		WorkspaceID string
		Kind        string
		Agent       string
		Model       string
		Effort      string
		Cols        uint16
		Rows        uint16

		Autocompact     string
		Mode            string
		AllowUnverified bool
		// TokenKey is the fingerprint of the secret its token is signed with.
		TokenKey string
		// Restart is the server starting an ended agent again: no person
		// asked for it, and it is not counted as one's.
		Restart bool
		// Replaces is the ended session a restart puts this one in the place
		// of, blank for a launch, and ReplacesHolder the restart that marked
		// it. It takes no new place.
		Replaces       string
		ReplacesHolder string
	}

	// RecordSessionAskingRequest is a daemon saying whether a session's agent
	// has a question waiting on its terminal. MachineID is the socket's.
	RecordSessionAskingRequest struct {
		MachineID int64
		SessionID int64
		Asking    bool
	}
	// RecordSessionAskingResponse names the session's workspace, blank for none.
	RecordSessionAskingResponse struct {
		WorkspaceID string
		// StillAsking is set when this session's question is gone and another
		// of the workspace's agents still has one waiting.
		StillAsking bool
	}

	// RecordSessionOptionsRequest is the model or effort last asked of a
	// running session's agent, blank for unchanged. IDs are base62.
	RecordSessionOptionsRequest struct {
		UserID    string
		SessionID string
		Model     string
		Effort    string
	}

	// RecordSessionActivityRequest is what a heartbeat said of each session's
	// terminal. MachineID is the socket's, so a daemon writes only its own.
	RecordSessionActivityRequest struct {
		MachineID int64
		Sessions  []SessionActivity
	}
	// RecordSessionActivityResponse names the workspaces whose pages are to be
	// told whether their agent answers.
	RecordSessionActivityResponse struct {
		NoAnswer []NoAnswer
	}
	// AgentTurn is what decides whether a live session's agent answers.
	AgentTurn struct {
		SessionID   int64
		UserID      int64
		WorkspaceID int64
		Kind        string
		// Agent is the agent it runs, as a task names it (SessionAgent).
		Agent        string
		Asking       bool
		UsageLimited bool
		// QuietSince is since when its turn has shown no sign of life, and
		// HeardAt when a heartbeat last said anything of it.
		QuietSince *time.Time
		HeardAt    *time.Time
	}
	// NoAnswer is since when a workspace's agent has shown no sign of life,
	// nil once it has or where nothing is to be said.
	NoAnswer struct {
		WorkspaceID string
		SessionID   string
		Since       *time.Time
		// TaskIDs are the ongoing tasks that agent is on.
		TaskIDs []string
	}
	SessionActivity struct {
		SessionID     int64
		LastOutputAt  time.Time
		UsageLimited  bool
		UsageResetsAt *time.Time
		// Quiet is a turn on screen with no sign of life since the last
		// heartbeat, and At when that was heard.
		Quiet bool
		At    time.Time
		// Anew counts a quiet turn from At: nothing was heard just before.
		Anew bool
	}

	// ListAgentActivityRequest asks what is known of every agent of a user's
	// workspaces: their live sessions, and the task each is on.
	ListAgentActivityRequest struct {
		UserID string
	}
	ListAgentActivityResponse struct {
		// Workspaces has a workspace with a live session or an ongoing agent
		// task; one with neither is left out.
		Workspaces map[int64]AgentActivity
	}
	// AgentActivity is one workspace's agent as the database knows it.
	// MachineID is zero when no machine runs it.
	AgentActivity struct {
		WorkspaceID   int64
		WorkspaceName string
		MachineID     int64
		Model         string
		LastOutputAt  *time.Time
		UsageLimited  bool
		UsageResetsAt *time.Time
		TaskID        int64
		NoAnswerSince *time.Time
	}

	// AgentState is what a workspace's agent is doing, as the supervisor
	// reads it. State is running, idle, paused or offline.
	AgentState struct {
		WorkspaceID    string     `json:"workspaceId"`
		WorkspaceName  string     `json:"workspaceName,omitempty"`
		State          string     `json:"state"`
		PausedUntil    *time.Time `json:"pausedUntil,omitempty"`
		MachineID      string     `json:"machineId,omitempty"`
		Model          string     `json:"model,omitempty"`
		TaskID         string     `json:"taskId,omitempty"`
		LastActivityAt *time.Time `json:"lastActivityAt,omitempty"`
		// NoAnswerSince is set while the agent has a task and has shown no
		// sign of life for some minutes. Nothing is done about it by itself.
		NoAnswerSince *time.Time `json:"noAnswerSince,omitempty"`
		// Terminal is what its terminal showed, to who may open it.
		Terminal *AgentTerminal `json:"terminal,omitempty"`
	}
	// AgentTerminal is an agent's terminal text as a supervisor reads it. It
	// is terminal output, never to be stored or logged.
	AgentTerminal struct {
		Note         string     `json:"note"`
		Question     string     `json:"question,omitempty"`
		LastScreen   string     `json:"lastScreen,omitempty"`
		LastScreenAt *time.Time `json:"lastScreenAt,omitempty"`
	}
	CreateSessionResponse struct {
		Session SessionView `json:"session"`
	}

	UpdateSessionStateRequest struct {
		SessionID string
		// OnlyStopAsked records it only of a session asked to stop, and answers
		// ErrNotFound for any other.
		OnlyStopAsked bool
		// MachineID is the machine reporting, from its authenticated socket
		// (or the launch that just sent to it), never a payload: a session
		// of any other machine is left alone.
		MachineID int64
		// UserID is who owns the session, and is only used to count it.
		//
		// The state report authenticates a machine rather than a workspace and
		// names no workspace, so counting an agent starting or finishing needs
		// the row — and the row can only be read scoped to its owner. Optional
		// on purpose: a caller that does not set it still records the state, it
		// just is not counted, which is the right way round for a report that
		// must never fail over telemetry.
		UserID   string
		Status   string
		ExitCode *int
		EndedAt  *time.Time
		// Error explains a failure in terms the person can act on. Not stored
		// on the row today — it reaches the UI through the event stream — but
		// carried here so the controller has it when that lands.
		Error string
		// Restored marks a session re-spawned after an update, so the UI can
		// say why the scrollback is empty.
		Restored bool
		// Again keeps the row of a session that ended, until its agent has
		// been started again (StartedAgain).
		Again bool
		// QuestionEnded, when set, is told the workspace of a session that
		// ended with a question waiting on its terminal: its row goes, so no
		// report that the question is gone can be recorded any more.
		QuestionEnded func(workspaceID string)
		// NoAnswerEnded is the same for a session that ended quiet: no
		// heartbeat names it again to say it answers.
		NoAnswerEnded func(workspaceID string)
	}

	// TerminalTicketResponse is the credential a page presents when it opens
	// a session's terminal socket.
	//
	// `expiresIn` is seconds, and is here so the caller does not have to know
	// the server's policy to know whether what it is holding is still worth
	// sending. Nothing caches a ticket today — every connection attempt asks
	// for a new one — and that is what keeps the lifetime short enough to
	// travel in a URL.
	TerminalTicketResponse struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expiresIn"`
	}

	ListSessionsRequest struct {
		UserID    string
		MachineID string
	}
	ListSessionsResponse struct {
		Sessions []SessionView `json:"sessions"`
	}
)

// The kinds of file a public link names, as they appear in its path.
const (
	PublicFileArtifacts = "artifacts"
	PublicFileSkills    = "skills"
	PublicFilePano      = "pano"
	PublicFileLoginIcon = "login-icons"
	PublicFileAvatars   = "avatars"
)

// Why a fork, or a merge, was refused. Each one reaches the caller wrapped in a
// ForkError carrying the sentence to show, and the HTTP mapper answers with
// that sentence rather than the generic message it gives unknown errors.
const (
	// ErrHasForks: a parent cannot be deleted or archived while it has forks,
	// or they would be left pointing at nothing.
	ErrHasForks err = "workspace has forks"
	// ErrForkOfFork: forks are one level deep.
	ErrForkOfFork err = "workspace cannot be forked"
	// ErrForkUnfinished: a merge is refused while any of the fork's tasks
	// is not finished.
	ErrForkUnfinished err = "fork has unfinished tasks"
	// ErrForkNoDelete: merging is the only way out of a fork, so none of its
	// tasks can be lost with it.
	ErrForkNoDelete err = "fork cannot be deleted"
	// ErrForkInherited: a fork's settings are its parent's.
	ErrForkInherited err = "setting is inherited"
	// ErrNotAFork: only a fork can be merged.
	ErrNotAFork err = "workspace is not a fork"
	// ErrForkTarget: an event trigger or a workflow step creates its tasks
	// in a workspace that stays, never in a fork, which a merge deletes.
	ErrForkTarget err = "fork cannot take an event's tasks"
	// ErrForkAgentRunning: a merge is refused while the fork's agent cannot
	// be stopped, or it would keep working, token on disk, for a workspace
	// that is gone.
	ErrForkAgentRunning err = "fork's agent is still running"
)

// Why an agent launch was refused. Each one reaches the caller wrapped in a
// LaunchError carrying the sentence to show, for the web launch form and the
// supervisor's launchAgent alike.
const (
	// ErrLaunchInvalid: the request names no workspace or machine.
	ErrLaunchInvalid err = "invalid launch request"
	// ErrLaunchBusy: the workspace already has an agent, or the machine
	// cannot take this one as asked.
	ErrLaunchBusy err = "agent cannot be launched now"
	// ErrLaunchNoFolder: the workspace has no folder to run in, and one is
	// never guessed.
	ErrLaunchNoFolder err = "workspace has no working directory"
	// ErrLaunchUnavailable: this server holds no machine connections.
	ErrLaunchUnavailable err = "machine connections are not available"
	// ErrLaunchUnreachable: the start request could not be sent.
	ErrLaunchUnreachable err = "machine could not be reached"
	// ErrLaunchStillRunning: a stop did not end the agent.
	ErrLaunchStillRunning err = "agent could not be stopped"
	// ErrStartLater: an agent is not started again now, and its session is
	// kept for a later connection of its machine to ask.
	ErrStartLater err = "the agent is started again later"
)

// Kinds of AgentSignInWay.
const (
	// AgentSignInLink is the agent's own login, run on the machine: it shows
	// a link to open on any device, and takes back the code that page gives.
	AgentSignInLink = "link"
	// AgentSignInKey is an API key kept on the machine for the agent.
	AgentSignInKey = "key"
)

type (
	// AgentSignIn is how one agent can be signed in on a machine from another
	// device: at most a link way and a key way, the link first.
	AgentSignIn struct {
		Agent string
		Ways  []AgentSignInWay
	}

	// AgentSignInWay is one of them. ID is the agent's own sign-in method,
	// which a start or a key names it by.
	AgentSignInWay struct {
		ID   string
		Kind string
		// Name is what the person signs in with: an account, or a key.
		Name string
		// KeyLabel names the key a key way takes, and KeyLink is where to
		// get one; both blank when not known.
		KeyLabel string
		KeyLink  string
		// Saved is a key way with a key kept on the machine.
		Saved bool
	}
)

// NotRestartable refuses a restart of a session that is not there to restart,
// with nothing stopped or started.
const NotRestartable = "this agent has ended or is already being restarted"

// LaunchError is one of the ErrLaunch* kinds above with the sentence a person
// sees.
type LaunchError struct {
	Kind    error
	Message string
}

func (e *LaunchError) Error() string { return e.Message }
func (e *LaunchError) Unwrap() error { return e.Kind }

// NewLaunchError wraps kind with the message to show for it.
func NewLaunchError(kind error, message string) error {
	return &LaunchError{Kind: kind, Message: message}
}

// UntitledTaskTitle is the title of a task created from the interface without
// one. The browser that created it may then name it with its local model; a
// task it does not name keeps this one, so lists and emails always have
// something to show.
const UntitledTaskTitle = "Untitled"

// MessageTypeAgentUsage is the metadata type of a task's usage footer, the
// message an agent's turn ends with.
const MessageTypeAgentUsage = "agent_usage"

// DefaultMemoryName is the memory an agent reads and writes when it names
// none: the workspace's index.
const DefaultMemoryName = "memory.md"

// BuiltMemoryVersion is the version of a memory built at each load, such as
// a team workspace's index, which no save can name.
const BuiltMemoryVersion int64 = -1

// WorkflowRun identifies the workflow run a publishing task belongs to. The
// zero value means "not part of a workflow run", which keeps the publish on
// the original global-trigger path.
type WorkflowRun struct {
	// WorkflowID is the run the publishing task belongs to, read from the task
	// itself. The task is the only thing that knows this: an agent is told which
	// task it is publishing for, never which workflow that task sits in.
	WorkflowID int64
	// Depth is how many hops already preceded the publishing task, carried so
	// the consumer's runaway guard survives the task boundary.
	Depth int
}

// TaskTitleEditWindow is how long after it was created a task can be renamed.
// Past it the interface stops offering a click on the title, using the same number.
const TaskTitleEditWindow = 7 * 24 * time.Hour

// ErrNotFound is a thing that is not there, or not the caller's. It is the
// repository's base.ErrNotFound, the same value, which controllers often pass
// on as it came, so a handler tests for it here without the repository.
var ErrNotFound = dataerr.ErrNotFound

// ErrNoSignUp is a sign-up on a server that keeps root's account alone.
const ErrNoSignUp = dataerr.ErrNoSignUp

// ErrVersionConflict is a write made on a version of a doc or memory that has
// since changed. It is the repository's base.ErrVersionConflict, the same
// value, for the same reason.
var ErrVersionConflict = dataerr.ErrVersionConflict

// ErrInvalidAssignee is a task given to neither "human" nor "agent": every
// caller but the REST API fills in a default, so an empty one is refused too.
const ErrInvalidAssignee err = "assignee must be human or agent"

// ErrTaskWithPerson refuses to send the agent a message of a task that is a
// person's now: nobody would be given it, and its mark would be gone.
const ErrTaskWithPerson err = "the task is assigned to a person"

// ErrTaskChanged refuses to send a held message of a task that was given to
// somebody else, moved or closed while it was being sent.
const ErrTaskChanged err = "the task changed meanwhile: look at it, and send again"

// ErrTitleRequired refuses an update that empties a title.
const ErrTitleRequired err = "title is required"

// ErrStatsWindow refuses a stats window outside the dates tasks can close in:
// the latency chart has a bucket for each of its hours, days or months, so a
// window from year -292 billion would never finish answering. Its text is
// shown to the person as it is.
const ErrStatsWindow err = "the range must lie between 1970 and a year from now"

// ErrTaskTitleLocked refuses a rename past TaskTitleEditWindow. Its text is
// shown to the person as it is.
const ErrTaskTitleLocked err = "a task can only be renamed in the first 7 days after it was created"

// ErrTaskStarted refuses a new body for a task that has started: its body is
// then the brief its agent works from.
const ErrTaskStarted err = "only a not started task's body can be changed"

// TaskBlockerError is a change of a task's blockers the server refuses, with
// the sentence to show its caller.
type TaskBlockerError struct {
	Message string
	// Conflict is a refusal by what the tasks are now: started, or linked.
	Conflict bool
}

func (e *TaskBlockerError) Error() string { return e.Message }

// MayWait reports whether a task of this status has not started, so that a
// blocker of its holds it back.
func MayWait(status string) bool {
	return status == "notstarted" || status == "paused" || status == "cron"
}

// Held reports whether the task is known to wait on another.
func (t Task) Held() bool { return t.WaitingOn != nil && *t.WaitingOn > 0 }

// ErrAnotherTaskOngoing refuses a task a second ongoing place in its workspace.
// Its text is shown to the person as it is.
const ErrAnotherTaskOngoing err = "another task is already ongoing in this workspace"

// OngoingTaskError is ErrAnotherTaskOngoing naming the task in the way, one
// the person refused owns.
type OngoingTaskError struct {
	WorkspaceID int64
	TaskID      int64
	Title       string
	// More is how many other tasks are ongoing besides that one.
	More int64
}

func (e *OngoingTaskError) Error() string { return ErrAnotherTaskOngoing.Error() }

func (e *OngoingTaskError) Unwrap() error { return ErrAnotherTaskOngoing }

// ongoingTitleRunes is as much of a title as the refusal's sentence quotes.
const ongoingTitleRunes = 80

// Name is the task as a sentence writes it: its title quoted, on one line and
// cut short, or words for a task with none.
func (e *OngoingTaskError) Name() string {
	title := strings.Join(strings.Fields(e.Title), " ")
	if r := []rune(title); len(r) > ongoingTitleRunes {
		title = strings.TrimSpace(string(r[:ongoingTitleRunes-1])) + "…"
	}
	if title == "" {
		return "An untitled task"
	}
	return "«" + title + "»"
}

// Sentence is what a person is told, with the task written as name, such as
// Name, or a link around it.
func (e *OngoingTaskError) Sentence(name string) string {
	if e.More > 0 {
		return fmt.Sprintf("%s and %d more are still ongoing in this workspace. Finish them first.", name, e.More)
	}
	return name + " is still ongoing in this workspace. Finish it first."
}

// Over is whether there are more accounts than the license allows.
func (s LicenseSeats) Over() bool { return s.Max > 0 && s.Accounts > s.Max }

// ErrChannelSwitches refuses more channel switches, or a longer channel name,
// than a save takes.
const ErrChannelSwitches err = "channelSwitches takes at most 32 channels, each named in 64 bytes or fewer"

// ErrWorkspaceArchived refuses a change in an archived workspace. Its text is
// shown to the person as it is.
const ErrWorkspaceArchived err = "workspace is archived and read-only"

// ErrTaskScheduled refuses a status change to a scheduled task, which stays
// one.
const ErrTaskScheduled err = "cannot update status of a chronic task template; it must remain in 'cron' state"

// ErrTaskPaused refuses to move a paused task, which only starting it again does.
const ErrTaskPaused = dataerr.ErrTaskPaused

// ErrInvalidTaskStatus refuses a state no task can hold; the state sent
// follows its text.
const ErrInvalidTaskStatus err = "invalid task status"

// ErrRateLimited refuses an account that has made too many of them. Its text is
// shown to the person as it is.
const ErrRateLimited err = "rate limit exceeded"

// ErrTaskNotEditable refuses an edit of a task that is neither scheduled nor
// not started. Its text is shown to the person as it is.
const ErrTaskNotEditable err = "only chronic or not started tasks can be edited"

// ErrPersonSetsAllowAll refuses the account-wide MCP server allow-all for a
// task of a supervisor workspace or of a fork of one.
const ErrPersonSetsAllowAll err = "Allow all for this task is changed by the person, in AgentRQ."

// ErrPersonNamesSupervisor refuses that server a workspace made with the
// supervisor's name, and a rename to it or from it.
const ErrPersonNamesSupervisor err = "The supervisor workspace's name is changed by the person, in AgentRQ."

// ErrFilesNotCopied stops a workspace id reset that would leave a file's link
// dead. Its text is shown to the person as it is.
const ErrFilesNotCopied err = "some attached files could not be copied to a new ID, so nothing was changed"

// ErrSlackNotAuthorized refuses a workspace a Slack channel before the account
// has authorized Slack. Its text is shown to the person as it is.
const ErrSlackNotAuthorized err = "Slack integration must be authorized first"

// ErrSlackChannelTaken refuses a workspace a Slack channel another account has
// linked. Its text is shown to the person as it is, and never says whose.
const ErrSlackChannelTaken err = "This Slack channel is already linked to another account. Please choose another channel."

// These refuse to finish connecting Slack. Their texts are shown to the person
// as they are.
const (
	// ErrSlackConnectExpired is a state too old, or not one for the workspace.
	ErrSlackConnectExpired err = "This Slack link has expired or is not valid. Choose Add to Slack to start again."
	// ErrSlackConnectAccount is a state another account started with.
	ErrSlackConnectAccount err = "This Slack connection was started by another account. Sign in to that account, or choose Add to Slack in a workspace of this one."
	// ErrSlackConnectUsed is a state that counted already.
	ErrSlackConnectUsed err = "This Slack link was used already. If Slack is not connected, choose Add to Slack to start again."
	// ErrSlackConnectOff is Slack switched off while the person was there. The
	// state is not spent.
	ErrSlackConnectOff err = "Slack was switched off on this server, so nothing was connected. Ask the server's admin."
	// ErrSlackConnectOtherTeam is Slack added to a team that cannot see the
	// channel a connected workspace has.
	ErrSlackConnectOtherTeam err = "Slack was added to another Slack workspace, where AgentRQ cannot see this channel, so nothing changed. To move there, disconnect the channel first, then choose Add to Slack."
	// ErrSlackConnectOtherBot is another Slack app's bot, added to the same
	// team, that cannot see the channel a connected workspace has.
	ErrSlackConnectOtherBot err = "The Slack app added now cannot see this channel, so nothing changed. Invite it to the channel, or disconnect the channel first, then choose Add to Slack."
	// ErrSlackConnectFailed is Slack refusing, or not answering.
	ErrSlackConnectFailed err = "Slack did not finish the connection. Choose Add to Slack to try again."
)

// Why a workspace's move to another account was refused.
var (
	ErrMoveFork         = &MoveError{Message: "A fork moves with the workspace it was made from. Move that one"}
	ErrMoveSupervisor   = &MoveError{Message: "The supervisor workspace cannot be moved: every account has its own"}
	ErrMoveSameAccount  = &MoveError{Message: "The workspace is there already"}
	ErrMoveAgentRunning = &MoveError{Message: "An agent is still running in this workspace or in a fork of it. Stop it first, then move the workspace"}
	ErrMoveTasksWait    = &MoveError{Message: "An open task in this workspace waits on a task in another workspace, or the other way around. Finish one of them or remove that link first, then move the workspace"}
)

// MoveError is why a workspace cannot be moved, in the sentence a person sees.
type MoveError struct{ Message string }

func (e *MoveError) Error() string { return e.Message }

// ForkError is one of the Err* kinds above with the sentence a person sees.
type ForkError struct {
	Kind    error
	Message string
}

func (e *ForkError) Error() string { return e.Message }
func (e *ForkError) Unwrap() error { return e.Kind }

// NewForkError wraps kind with the message to show for it.
func NewForkError(kind error, message string) error {
	return &ForkError{Kind: kind, Message: message}
}

// TaskReopenedNotice ends what an agent is told of a reply that put a
// completed task back to ongoing: the status changed silently, and an agent
// that acted on the reply left the task ongoing.
const TaskReopenedNotice = "This reply reopened the task (now ongoing); mark it completed again when done."

// ClaudeCodeKind is the session kind that runs Claude Code in a terminal.
const ClaudeCodeKind = "claude-code"

// SignInKind is the session kind of an agent's own login, which runs no agent.
const SignInKind = "acp-login"

// SeveralAgents lets a workspace run several agents at once, one of each, in
// place of one agent in all. On since each task goes to its own agent and
// each agent has a lane of its own; a var so a test can take the old gate.
var SeveralAgents = true

// SessionAgent is the agent a session runs, as a launch, the picker and a task
// name it: Claude Code by its kind, any other by the agent it was started
// with, else by its kind.
func SessionAgent(kind, agent string) string {
	if kind == ClaudeCodeKind || agent == "" {
		return kind
	}
	return agent
}

// RunsAgent reports whether a session runs the agent named. A session from
// before sessions kept their agent stands for every ACP agent, since which
// one it runs is unknown: a launch it lets through could be its twin.
func (v SessionView) RunsAgent(agent string) bool {
	if v.Agent != "" {
		return v.Agent == agent
	}
	if v.Kind == ClaudeCodeKind {
		return agent == ClaudeCodeKind
	}
	return agent != ClaudeCodeKind
}

// SharesAgent reports whether v and o could be running the same agent: one
// session from before sessions kept their agent stands for every ACP agent.
func (v SessionView) SharesAgent(o SessionView) bool {
	if v.Agent == "" && v.Kind != ClaudeCodeKind {
		return o.Kind != ClaudeCodeKind
	}
	return o.RunsAgent(SessionAgent(v.Kind, v.Agent))
}

// SiteShare is one site shared into a workspace from the Chrome extension,
// with the WebMCP tools its page last registered.
type SiteShare struct {
	UserID, WorkspaceID int64
	// ForkWorkspaceID is the fork it was shared into, filed under its parent
	// in WorkspaceID; zero otherwise.
	ForkWorkspaceID               int64
	Origin, BrowserID, InstanceID string
	LastURL                       string
	Tools                         []SiteTool
	AlwaysAllow                   []string
	// Online is set only for the agent: the browser that shared the site is
	// connected to this instance.
	Online bool
}

// SiteBrowser is a browser that shares sites, on one of its connections.
type SiteBrowser struct {
	UserID       int64
	BrowserID    string
	ConnectionID int64
}

// SiteTool is one WebMCP tool a page registered.
type SiteTool struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	InputSchema json.RawMessage      `json:"inputSchema,omitempty"`
	Annotations *SiteToolAnnotations `json:"annotations,omitempty"`
}

// SiteToolAnnotations are the page's hints about a tool.
type SiteToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
}

// ReadOnly is true only for an explicit readOnlyHint: true; anything else
// needs the human's approval.
func (t SiteTool) ReadOnly() bool {
	return t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
}

// TerminalPrep is what is typed into Claude Code's terminal before it is
// handed a task: /clear when the task asks for a clean context, and /model and
// /effort when it names a model or a level. Claude Code is one session for
// every task, so the task's choice can reach it only this way.
type TerminalPrep struct {
	Clear  bool
	Model  string
	Effort string
}

// DaemonCapSource is where a daemon's cap came from, as the daemon names it
// (wire.CapFrom…), read at the socket. Appended, never reordered.
type DaemonCapSource uint8

const (
	DaemonCapUnknown DaemonCapSource = iota
	DaemonCapServer
	DaemonCapFlag
	DaemonCapEnv
	DaemonCapDefault
	DaemonCapAuto
)

// DaemonCapSources are the sources' names on the wire, indexed by
// DaemonCapSource.
var DaemonCapSources = []string{"", "server", "flag", "env", "default", "auto"}

// ParseDaemonCapSource reads a source's name; one it does not know is
// DaemonCapUnknown.
func ParseDaemonCapSource(name string) DaemonCapSource {
	for i, n := range DaemonCapSources {
		if n == name {
			return DaemonCapSource(i)
		}
	}
	return DaemonCapUnknown
}

// SessionLimitSource is the setting of an older agentrqd that holds a machine
// below the server's limit, stored on its row. Zero is none: the server's
// limit applies. Appended, never reordered.
type SessionLimitSource uint8

const (
	SessionLimitFromServer SessionLimitSource = iota
	SessionLimitFromProfileFlag
	SessionLimitFromProfileEnv
	SessionLimitFromProfileDefault
	SessionLimitFromMachineFlag
	SessionLimitFromMachineEnv
	// SessionLimitFromOlderDaemon is an agentrqd that reports no caps: it
	// predates the server's limit and may hold the machine lower with its
	// own --max-per-profile, which the server cannot see.
	SessionLimitFromOlderDaemon
)

// SessionLimitSources are the sources' names in the API, indexed by
// SessionLimitSource.
var SessionLimitSources = []string{"", "profileFlag", "profileEnv", "profileDefault", "machineFlag", "machineEnv", "olderDaemon"}

func (s SessionLimitSource) String() string {
	if int(s) < len(SessionLimitSources) {
		return SessionLimitSources[s]
	}
	return ""
}

// CreatedTaskID is the task created: team mode's clone answers the response
// as it is, naming its task by this.
func (r *CreateTaskResponse) CreatedTaskID() int64 { return r.Task.ID }

const (
	PathChildNone PathChild = iota
	PathChildStep
	PathChildTrigger
)

// PermissionVerdict is an answer to a tool call an agent asked about.
type PermissionVerdict struct {
	TaskID int64
	// CardID is the message id of the card that was answered, and names the
	// call. A client from before it was sent names only RequestID, which an
	// agent may use again.
	CardID    int64
	RequestID string
	Behavior  string // allow, allow_always or deny
	// DecidedBy names the desktop extension that decided, "" for the person.
	DecidedBy string
	// Who pressed the button, for an answer given in Slack.
	SlackUserID, SlackUserName string
	// PersonID is the signed-in person who answered, 0 for none: taken from
	// the request's context, never from what was sent, and kept with the
	// answer for a card written again later.
	PersonID int64
}

// ErrPushEndpoint refuses a subscription whose address no push service has.
const ErrPushEndpoint err = "a push subscription needs the https address of a public push service"

// Who did something on a task, for the person's screen.
type (
	// TaskPerson is a signed-in person a task's history names. Former is one
	// whose account was deleted: no name or picture is left of it.
	TaskPerson struct {
		ID      int64
		Name    string
		Picture string
		Former  bool
	}

	GetTaskPeopleRequest struct {
		UserID      string
		WorkspaceID int64
		TaskID      int64
	}

	GetTaskPeopleResponse struct {
		People []TaskPerson
	}
)

// FormerMember is what stands for the name of a person whose account was
// deleted.
const FormerMember = "Former member"
