// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type (
	// Workspace hosts an agentrq workspace
	Workspace struct {
		ID                   int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt            time.Time
		UpdatedAt            time.Time
		UserID               int64  `gorm:"index:idx_workspaces_user_id"`
		Name                 string `gorm:"type:varchar(128)"`
		Description          string `gorm:"type:text"`
		ArchivedAt           *time.Time
		UnarchivedAt         *time.Time     // last taken out of the archive: an approval from before that its agent has not got is a no
		Icon                 string         `gorm:"type:text"`
		NotificationSettings datatypes.JSON `gorm:"type:text"`
		AutoAllowedTools     datatypes.JSON `gorm:"type:text"`
		AllowAllCommands     bool           `gorm:"default:false"`
		// ClearContextDefault is what a new task's ClearContext starts as.
		ClearContextDefault   bool   `gorm:"default:true"`
		SelfLearningLoopNote  string `gorm:"type:text"`
		InputSendDelaySeconds int    `gorm:"default:0"`
		WorkingDirectory      string `gorm:"type:text"`
		// MadeFromDirectory is the folder a fork was made from, where that is not
		// its parent's: the one of a workspace merged into that.
		MadeFromDirectory string `gorm:"type:text;not null;default:''"`
		// ForkOfID is the workspace this one is a fork of; zero when it is
		// not a fork. Forks are one level deep.
		ForkOfID int64 `gorm:"index:idx_workspaces_fork_of_id;default:0"`
		// AwaitsTask is set on a fork the server made by itself for a task, until
		// that task is in it. A fork a person made never has it.
		AwaitsTask bool `gorm:"not null;default:false"`
		// MovedAt is when it last came from another account; nil for never.
		MovedAt *time.Time
	}

	// Task hosts a task created by a human or an agent within a workspace
	Task struct {
		ID int64 `gorm:"primaryKey;autoIncrement:false"`
		// idx_tasks_cron_run lets one scheduled run exist once: a cron's child
		// is created at the minute it was scheduled for, so every backend
		// instance ticking that minute writes the same (parent_id, created_at)
		// and only one of them gets in. Tasks with no parent are left out.
		CreatedAt time.Time `gorm:"uniqueIndex:idx_tasks_cron_run,priority:2"`
		// idx_tasks_user_id_updated_at serves the supervisor's task changes:
		// an account's tasks written after a time.
		UpdatedAt time.Time `gorm:"index:idx_tasks_user_id_updated_at,priority:2"`

		// idx_tasks_dequeue is a composite index matching the equality prefix of the
		// agent work-dequeue query (ClaimNextTask / GetNextTask): workspace_id, user_id,
		// status. Column order mirrors the query. assignee and sort_order are left out
		// deliberately to keep the index small.
		UserID      int64  `gorm:"index:idx_tasks_user_id;index:idx_tasks_dequeue,priority:2;index:idx_tasks_user_id_updated_at,priority:1"`
		WorkspaceID int64  `gorm:"index:idx_tasks_workspace_id;index:idx_tasks_dequeue,priority:1"`
		CreatedBy   string `gorm:"type:varchar(16)"`                                       // "human" | "agent"
		Assignee    string `gorm:"type:varchar(16)"`                                       // "human" | "agent"
		Status      string `json:"status" gorm:"index;index:idx_tasks_dequeue,priority:3"` // notstarted, ongoing, completed, rejected, cron, blocked, paused
		Title       string `gorm:"type:varchar(255)"`
		Body        string `gorm:"type:text"`
		Response    string `gorm:"type:text"`
		ReplyText   string `gorm:"type:text"`
		Attachments datatypes.JSON
		Messages    []Message  `gorm:"foreignKey:TaskID"`
		ToolCalls   []ToolCall `gorm:"foreignKey:TaskID"`
		// ToolCallCount counts every tool call when ToolCalls holds only the latest.
		ToolCallCount int64 `gorm:"-"`
		// ClosedCards are the waiting cards that the write returning this
		// task closed, as it completed or rejected the task. Not stored.
		ClosedCards []int64 `gorm:"-"`
		// IfStatus and IfNoneOngoing are what a write of this row asks of the
		// database as it is made, never stored: the status the task must still
		// have, and that no other task of its workspace is ongoing.
		IfStatus      string `gorm:"-"`
		IfNoneOngoing bool   `gorm:"-"`
		// BlockerTaskIDs are the tasks a new task waits on, written with its
		// row as TaskBlockers.
		BlockerTaskIDs []int64 `gorm:"-"`
		// StatusChanged says the write returning this task changed its
		// status, compared under the row's lock. Not stored.
		StatusChanged bool `gorm:"-"`

		CronSchedule string `gorm:"type:varchar(64)"`
		// CronDueAt is, for a schedule, the minute it is next due, in Unix
		// seconds, or the one a one-time task missed; zero until a server has
		// recorded it. A new or changed schedule sets it, and the scheduler moves
		// it on without touching updated_at.
		CronDueAt int64 `gorm:"not null;default:0"`
		ParentID  int64 `gorm:"index:idx_tasks_parent_id;uniqueIndex:idx_tasks_cron_run,priority:1,where:parent_id <> 0"`
		// Never `type:real`: on Postgres that is a 4-byte float, which rounds a
		// Unix-seconds order to 128 s and puts a dragged card back where it was.
		SortOrder        float64 `gorm:"default:0"`
		AllowAllCommands bool    `gorm:"default:false"`
		// GivenBackAt is when the human last assigned the task back to the agent:
		// allow-all answers no command that waited before it. NULL when they never
		// did, or turned allow-all on since.
		GivenBackAt *time.Time
		// ClearContext asks the agent to start this task on a clean slate: the
		// backend sends /clear down the session's terminal before it pushes the
		// task. Stored per task rather than read from the workspace at push
		// time so that what a task was created with is what it runs with, even
		// if the workspace default changes in between.
		ClearContext bool  `gorm:"default:false"`
		TriggerID    int64 `gorm:"index:idx_tasks_trigger_id"` // event that caused this task
		EventID      int64 `gorm:"index:idx_tasks_event_id"`   // event this task emits on completion
		// CreatedByWorkspaceID is the workspace that delegated this task through
		// the supervisor's task tool; zero (NULL on older rows) for any other.
		CreatedByWorkspaceID int64 `gorm:"index:idx_tasks_created_by_workspace_id"`
		// CreatedByUserID is the signed-in person who created it; 0 for an
		// agent, the server, and a task older than the column.
		CreatedByUserID int64 `gorm:"not null;default:0"`
		// WorkflowID carries workflow context through a run: when this task
		// publishes its event, the consumer routes the fan-out through this
		// workflow's steps instead of the global triggers, and stamps the same
		// ID on every task it spawns. Zero means "not part of a workflow run".
		WorkflowID int64 `gorm:"index:idx_tasks_workflow_id"`
		// WorkflowDepth is how many hops preceded this task in its run. It has
		// to be persisted rather than tracked in memory because every hop
		// crosses a task boundary — the chain is task → publish → task — so
		// without it the runaway-guard counter would reset to zero each hop and
		// never trip.
		WorkflowDepth int `gorm:"default:0"`
		// CompletionTriggerType records what the author actually chose on the
		// task form: CompletionTriggerNone/Event/Workflow. Strictly it is
		// derivable (a non-zero WorkflowID implies a workflow), but choosing a
		// workflow also sets EventID to that workflow's start event — so
		// without this the UI cannot tell "they picked workflow new_feature"
		// from "they picked event code_changed" and would label it wrong.
		CompletionTriggerType int16 `gorm:"default:0"`
		// AgentNoteID is the AgentNote the agent was last handed this task
		// with, zero when no hand-off has been recorded.
		AgentNoteID int64
		// AgentID, AgentModelID, AgentEffortID and AgentModeID are the agent,
		// model, reasoning level and session mode the task was created to run
		// on, filed under their names' hashes in agents, agent_models,
		// agent_efforts and agent_modes; zero for no choice.
		AgentID       int64
		AgentModelID  int64
		AgentEffortID int64
		AgentModeID   int64 `gorm:"not null;default:0"`
		// MadeForUserID and ChangedForUserID are whose work the task is: who
		// made it and who changed it last, themselves or by an agent working
		// for them; a run has its schedule's. 0 when nobody is known, as on
		// older rows: it counts as the account's own person's.
		MadeForUserID    int64 `gorm:"not null;default:0"`
		ChangedForUserID int64 `gorm:"not null;default:0"`
	}

	// TaskAttachment names an attachment of a task or of one of its
	// messages, and the task. Not a table: the repository reads it out of
	// their attachments columns. ParentID and URL are the task's parent and
	// the file's link, set where a file may have to be found for deleting.
	TaskAttachment struct {
		TaskID   int64
		ParentID int64
		ID       string
		MimeType string
		URL      string
	}

	// ToolCall records a single tool-call permission decision for a task: either
	// auto-allowed (matched a stored auto-allow rule, or the task has
	// AllowAllCommands/"YOLO" enabled) or a manual request awaiting/resolved by a
	// human verdict. This is the only place auto-allowed calls are recorded —
	// they otherwise bypass the message thread entirely.
	ToolCall struct {
		ID           int64 `gorm:"primaryKey;autoIncrement:false;index:idx_tool_calls_task_id_id,priority:2"`
		CreatedAt    time.Time
		TaskID       int64  `gorm:"index:idx_tool_calls_task_id_id,priority:1"`
		WorkspaceID  int64  `gorm:"index:idx_tool_calls_workspace_id"`
		ToolName     string `gorm:"type:varchar(128)"`
		Description  string `gorm:"type:text"`
		InputPreview string `gorm:"type:text"`
		Status       string `gorm:"type:varchar(16)"` // "auto_allowed" | "pending" | "allowed" | "denied" | "running" | "completed" | "failed" | "cancelled"
		Output       string `gorm:"type:text"`        // what a failed call said, "" otherwise; at most ToolCallOutputMaxLen characters
		// CallID is the native agent's own id for the call, "" for any other: how
		// a server that takes the call's turn over finds its row.
		CallID string `gorm:"type:varchar(255);not null;default:''"`
	}

	// TaskPlan is the plan a task's agent is working to, as markdown: at most
	// one per task, so its ID is the task's. The agent replaces it whole on
	// every update, and Version counts the updates.
	TaskPlan struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		Content   string `gorm:"type:text"`
		Version   int64
	}

	// TaskAgentSession is the native agent session a task last ran on, so the
	// agent can take its conversation up again after a reconnect or a
	// restart: at most one per task, so its ID is the task's. The agent is
	// kept since another agent cannot restore it; the agent, model and
	// reasoning level are IDs in Agent, AgentModel and AgentEffort, 0 for
	// none. TurnStartedAt is set while a turn runs on it, so a turn the
	// connection, the server or the agent cut off is still known after it.
	// CarryOns counts the times that turn was handed back to the agent, and
	// CarriedOnAt is the last of them; both are cleared with the mark.
	// PromptedAt is when the turn's prompt was sent, which its message may
	// have waited for: what the turn did came after it. Asked says that the
	// turn is the server's own question after an outage, which is asked once.
	TaskAgentSession struct {
		ID            int64 `gorm:"primaryKey;autoIncrement:false"`
		UpdatedAt     time.Time
		AgentID       int64
		SessionID     string `gorm:"type:varchar(255)"`
		ModelID       int64
		EffortID      int64
		TurnStartedAt *time.Time
		CarryOns      int `gorm:"not null;default:0"`
		CarriedOnAt   *time.Time
		PromptedAt    *time.Time
		Asked         bool `gorm:"not null;default:false"`
	}

	// Event defines a named event that agents can publish after completing a task.
	// Other workspaces can subscribe to it via EventTrigger.
	Event struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		// The unique index spans (name, user_id): both fields carry the same
		// index name, which is what makes it composite. Tagging only Name —
		// even with a name mentioning user_id — silently produces a unique
		// index on `name` alone, making event names global across every
		// account, so one user taking "deploy" locks it for everyone.
		UserID            int64  `gorm:"index:idx_events_user_id;uniqueIndex:idx_events_name_user_id,priority:2"`
		Name              string `gorm:"type:varchar(140);uniqueIndex:idx_events_name_user_id,priority:1"`
		PayloadGuidelines string `gorm:"type:text"`
	}

	// EventTrigger subscribes a workspace to an Event; when the event fires, a task
	// is created in the target workspace using the stored template.
	EventTrigger struct {
		ID               int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt        time.Time
		UpdatedAt        time.Time
		EventID          int64  `gorm:"index:idx_event_triggers_event_id"`
		WorkspaceID      int64  `gorm:"index:idx_event_triggers_workspace_id"`
		UserID           int64  `gorm:"index:idx_event_triggers_user_id"`
		Title            string `gorm:"type:varchar(255)"`
		Body             string `gorm:"type:text"`
		Assignee         string `gorm:"type:varchar(16)"`
		CronSchedule     string `gorm:"type:varchar(64)"`
		AllowAllCommands bool   `gorm:"default:false"`
		EmitEventID      int64  `gorm:"index:idx_event_triggers_emit_event_id"` // event this trigger's task emits on completion
		// TargetKind names an add-on's target the trigger makes its work in,
		// TargetID, in place of a task in WorkspaceID, which is 0 then; ''
		// for a workspace's trigger.
		TargetKind string `gorm:"type:varchar(32);not null;default:'';index:idx_event_triggers_target,priority:1"`
		TargetID   int64  `gorm:"not null;default:0;index:idx_event_triggers_target,priority:2"`
		// MadeForUserID and ChangedForUserID are Task's: whose work the tasks
		// it makes are.
		MadeForUserID    int64 `gorm:"not null;default:0"`
		ChangedForUserID int64 `gorm:"not null;default:0"`
		// CreatedBy is "human" or "agent", '' on older rows.
		CreatedBy string `gorm:"type:varchar(16);not null;default:''"`
		// Status is "paused" while it waits for an admin since somebody left,
		// and '' while it runs.
		Status string `gorm:"type:varchar(16);not null;default:''"`
	}

	// Workflow is a named, self-contained graph of events and workspaces
	// (experimental). It composes the same edge shape as EventTrigger, but
	// scoped to one workflow so editing a workflow never changes global event
	// behavior, and two workflows may route the same event differently.
	//
	// A run starts when a task carrying this workflow's ID publishes
	// StartEventID; from there WorkflowStep rows decide the fan-out, and each
	// spawned task carries the workflow ID onward so the chain continues.
	Workflow struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		// Composite with Name, for the same reason as Event above.
		UserID      int64  `gorm:"index:idx_workflows_user_id;uniqueIndex:idx_workflows_name_user_id,priority:2"`
		Name        string `gorm:"type:varchar(140);uniqueIndex:idx_workflows_name_user_id,priority:1"`
		Description string `gorm:"type:text"`
		// StartEventID is the event that begins a run of this workflow.
		StartEventID int64 `gorm:"index:idx_workflows_start_event_id"`
		// Layout holds canvas node positions for the graph editor, keyed by
		// node id ("event:<base62>" / "workspace:<base62>"). Purely
		// presentational: the executable graph lives in WorkflowStep, so a
		// missing or stale layout degrades to auto-placement, never to wrong
		// routing.
		Layout datatypes.JSON `gorm:"type:text"`
	}

	// WorkflowStep is one edge of a Workflow: when EventID fires inside this
	// workflow, create a task in WorkspaceID from the stored template, and
	// optionally have that task publish EmitEventID on completion (which
	// advances the run to the next step).
	WorkflowStep struct {
		ID               int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt        time.Time
		UpdatedAt        time.Time
		WorkflowID       int64  `gorm:"index:idx_workflow_steps_workflow_id"`
		UserID           int64  `gorm:"index:idx_workflow_steps_user_id"`
		EventID          int64  `gorm:"index:idx_workflow_steps_event_id"`
		WorkspaceID      int64  `gorm:"index:idx_workflow_steps_workspace_id"`
		EmitEventID      int64  `gorm:"index:idx_workflow_steps_emit_event_id"`
		Title            string `gorm:"type:varchar(255)"`
		Body             string `gorm:"type:text"`
		Assignee         string `gorm:"type:varchar(16)"`
		AllowAllCommands bool   `gorm:"default:false"`
		// MadeForUserID and ChangedForUserID are Task's: whose work the tasks
		// it makes are.
		MadeForUserID    int64 `gorm:"not null;default:0"`
		ChangedForUserID int64 `gorm:"not null;default:0"`
		// CreatedBy is "human" or "agent", '' on older rows.
		CreatedBy string `gorm:"type:varchar(16);not null;default:''"`
		// Status is "paused" while it waits for an admin since somebody left,
		// and '' while it runs.
		Status string `gorm:"type:varchar(16);not null;default:''"`
	}

	// AccountSetting is one group of an account's settings, by name, such as
	// display_settings, its fields a JSON object: {"timeFormat":"12h"}. A
	// group with no row, or a field it lacks, has its default, so a new group
	// or field needs no migration.
	AccountSetting struct {
		UserID    int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"primaryKey;type:varchar(64)"`
		Value     string `gorm:"type:text"`
		UpdatedAt time.Time
	}

	// AgentTokenNumber is an account's number, which goes up when somebody
	// leaves it: an agent's token from before is refused. No row is 0.
	AgentTokenNumber struct {
		UserID    int64 `gorm:"primaryKey;autoIncrement:false"`
		Number    int64 `gorm:"not null;default:0"`
		UpdatedAt time.Time
	}

	// AccountExport is one download of an account's data, kept to count them
	// against account.maxExportsPerDay.
	AccountExport struct {
		ID        int64     `gorm:"primaryKey;autoIncrement:false"`
		UserID    int64     `gorm:"index:idx_account_exports_user_id_created_at,priority:1"`
		CreatedAt time.Time `gorm:"index:idx_account_exports_user_id_created_at,priority:2"`
		// Kind is the file's, "account" for the account's own, and ThingID what
		// an add-on's kind is of, 0 for none.
		Kind    string `gorm:"size:32;not null;default:account"`
		ThingID int64  `gorm:"not null;default:0;index:idx_account_exports_thing_id,where:thing_id <> 0"`
		// BusyUntil is set while the file is being written: when a server that
		// died at it is no longer waited for.
		BusyUntil *time.Time
	}

	// AccountImport is the last import into an account: the export time of
	// its file, which a later file must be past, and of which records are
	// imported only those past it; and the run that wrote it, by its job's
	// id, with what it brought in, so a retry of that run finds it done. One
	// row an account, replaced by each import in the import's own
	// transaction: no history of imports, nor of the ids they brought, is
	// kept.
	AccountImport struct {
		UserID     int64 `gorm:"primaryKey;autoIncrement:false"`
		ExportedAt time.Time
		// Sections are the export times of the last files whose add-on
		// sections came in, a JSON object by the section's name.
		Sections string `gorm:"type:text"`
		JobID    int64  `gorm:"not null;default:0"`
		Result   string `gorm:"type:text"`
		// Held is what another account had of its file, JSON of an
		// entity.AccountImportHeldBack: a later import may still bring it in.
		Held string `gorm:"type:text"`
		// ImportedAt is when, in UTC: the cleanup of finished tasks takes the
		// account's as touched then, so what came in with old dates stays.
		ImportedAt time.Time
	}

	// AccountImportJob is one import a person approved: the file they
	// uploaded, until a worker of any instance brings it in.
	AccountImportJob struct {
		ID int64 `gorm:"primaryKey;autoIncrement:false"`
		// idx_account_import_jobs_user_id_created_at serves the count against
		// account.maxImportsPerDay.
		UserID    int64     `gorm:"not null;index:idx_account_import_jobs_user_id_created_at,priority:1"`
		CreatedAt time.Time `gorm:"index:idx_account_import_jobs_user_id_created_at,priority:2"`
		UpdatedAt time.Time
		// ByUserID is the person who asked, whose settings the file's are and
		// who is emailed how it ended.
		ByUserID int64 `gorm:"not null;default:0"`
		// Status is one of the AccountImport* statuses below.
		Status int16 `gorm:"not null;index:idx_account_import_jobs_status"`
		// Kind and ThingID are AccountExport's; a thing has one active job,
		// whoever asked for it.
		Kind    string `gorm:"size:32;not null;default:account"`
		ThingID int64  `gorm:"not null;default:0;index:idx_account_import_jobs_thing_id,where:thing_id <> 0;uniqueIndex:idx_account_import_jobs_thing_id_active,where:thing_id <> 0 AND status < 3"`
		// FileKey is the upload's key in the import store, sealed with
		// FileSecret; both empty once the job ended, and the file deleted.
		// FileSize and FileSum, its SHA-256 in hex, are of the file as it came.
		FileKey    string `gorm:"size:64;not null;default:''"`
		FileSecret []byte
		FileSize   int64  `gorm:"not null;default:0"`
		FileSum    string `gorm:"size:64;not null;default:''"`
		// Approved stands for what the person approved to run here: the
		// import is refused when it would run anything else.
		Approved string `gorm:"size:64;not null;default:''"`
		// Attempts counts the claims of the job: each run, and each run an
		// instance that died left behind.
		Attempts int `gorm:"not null;default:0"`
		// ClaimedAt is when its instance last said it is at it; a running job
		// not heard of for long is taken by another. A job queued again waits
		// until then.
		ClaimedAt  *time.Time
		FinishedAt *time.Time
		// Result is what the import brought in, or why it was refused, as
		// JSON; empty until the job ended, and for one that failed. A running
		// job of an add-on's kind that has one is written already.
		Result string `gorm:"type:text"`
		// FilesEndedAt is when the last of its AccountImportFiles was in or
		// given up; nil before that, and for a job with none.
		FilesEndedAt *time.Time
	}

	// AccountImportFile is a file a message, a task or a Pano doc had on the
	// server an import came from, fetched after the import. One that is in
	// stays, so that a later export of that server does not bring it twice.
	AccountImportFile struct {
		ID        int64     `gorm:"primaryKey;autoIncrement:false"`
		UserID    int64     `gorm:"not null;index:idx_account_import_files_user_id_ended_at,priority:1"`
		JobID     int64     `gorm:"not null;index:idx_account_import_files_job_id"`
		CreatedAt time.Time `gorm:"not null"`
		// TaskID and MessageID, 0 for the task's own, or DocID say what it is
		// of. SourceID is its id on the other server, only ever compared.
		TaskID    int64  `gorm:"not null;default:0;uniqueIndex:uk_account_import_files_task_id_message_id_doc_id_source_id,priority:1"`
		MessageID int64  `gorm:"not null;default:0;uniqueIndex:uk_account_import_files_task_id_message_id_doc_id_source_id,priority:2"`
		DocID     int64  `gorm:"not null;default:0;uniqueIndex:uk_account_import_files_task_id_message_id_doc_id_source_id,priority:3"`
		SourceID  string `gorm:"size:64;not null;uniqueIndex:uk_account_import_files_task_id_message_id_doc_id_source_id,priority:4"`
		// Linked is whether its doc names it. FollowsTaskID is, for a file of a
		// scheduled run, the schedule whose own file it is: that one is
		// fetched, and the run names it, as runs do.
		Linked        bool  `gorm:"not null;default:false"`
		FollowsTaskID int64 `gorm:"not null;default:0"`
		// Link is where it is fetched from, and as good as a key to it: empty
		// once the file ended, and never shown or logged. Host is its host.
		Link string `gorm:"type:text;not null"`
		Host string `gorm:"size:255;not null;default:''"`
		// Name is empty once the file is in, which has it from then on.
		Name     string `gorm:"size:255;not null;default:''"`
		MimeType string `gorm:"size:255;not null;default:''"`
		// Size is what the other server said, 0 for unknown, and once the file
		// is in what it is.
		Size int64 `gorm:"not null;default:0"`
		// Status is one of the AccountImportFile* statuses below, and Reason
		// why a file failed, as a code.
		Status int16  `gorm:"not null"`
		Reason string `gorm:"size:32;not null;default:''"`
		// Attempts counts its claims, and names the last one. DueAt is when it
		// may be claimed next: a claim moves it, so a file whose server died
		// is due again by itself.
		Attempts int        `gorm:"not null;default:0"`
		DueAt    time.Time  `gorm:"not null;index:idx_account_import_files_due_at,where:status = 1"`
		EndedAt  *time.Time `gorm:"index:idx_account_import_files_user_id_ended_at,priority:2"`
	}

	// Preset is a message kept for a workspace, which the composer puts in
	// place of #name. A fork uses its parent's, so a merge moves none.
	// Workspace 0 is the account's own, offered in every workspace.
	// One name per workspace: the unique index carries every column.
	Preset struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		UserID      int64  `gorm:"uniqueIndex:uk_presets_user_id_workspace_id_name,priority:1"`
		WorkspaceID int64  `gorm:"uniqueIndex:uk_presets_user_id_workspace_id_name,priority:2"`
		Name        string `gorm:"type:varchar(64);uniqueIndex:uk_presets_user_id_workspace_id_name,priority:3"`
		Body        string `gorm:"type:text"`
	}

	// Message is an entry in a task's chat history
	// Memory is what an agent has chosen to remember about a workspace.
	//
	// Scoped to the workspace's owner rather than to whichever agent wrote it:
	// this is the workspace's memory, so every agent working there reads and
	// writes the same rows. Keyed per (owner, workspace, name), so several
	// named memories can live side by side; MEMORY.md is the one agents read
	// first and is where the index to the others belongs.
	//
	// The unique index spans all three columns, and every one of them carries
	// the same index name with a priority — see the note on Event for what
	// happens otherwise. Here the consequence would be a memory name that is
	// unique across every workspace and every account, so one workspace saving
	// "MEMORY.md" would take the name from everybody else.
	//
	// Content is capped by memory.maxFileSize (16 KiB by default) in the tools
	// that write it, where there is a caller to refuse, and the repository
	// refuses anything over MaxMemoryContentBytes whatever the setting says.
	Memory struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		UpdatedAt   time.Time
		UserID      int64  `gorm:"index:idx_memories_user_id;uniqueIndex:uk_user_id_workspace_id_name,priority:1"`
		WorkspaceID int64  `gorm:"index:idx_memories_workspace_id;uniqueIndex:uk_user_id_workspace_id_name,priority:2"`
		Name        string `gorm:"type:varchar(32);uniqueIndex:uk_user_id_workspace_id_name,priority:3"`
		Content     string `gorm:"type:text"`
		// Version counts the memory's writes, from 1: a save must send the one
		// it read, so two agents cannot overwrite each other's learnings.
		Version int64 `gorm:"not null;default:1"`
	}

	// Skill is an account's playbook for a kind of task: a SKILL.md and the
	// files beside it. Only metadata lives here; every file's content is in
	// the storage service under SkillFile.StorageID. WorkspaceSkill says which
	// workspaces' agents see it.
	//
	// WorkspaceID is 0 on every account skill, which makes the index on
	// (owner, workspace, name) one name per account. A non-zero WorkspaceID is
	// a skill from before skills belonged to the account, which the startup
	// backfill moves.
	Skill struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		UpdatedAt   time.Time
		UserID      int64 `gorm:"index:idx_skills_user_id;uniqueIndex:uk_skills_user_id_workspace_id_team_workspace_id_name,priority:1"`
		WorkspaceID int64 `gorm:"index:idx_skills_workspace_id;uniqueIndex:uk_skills_user_id_workspace_id_team_workspace_id_name,priority:2"`
		// TeamWorkspaceID makes it a team workspace's skill, with UserID and
		// WorkspaceID 0: it belongs to no person, so it outlives any member.
		TeamWorkspaceID int64  `gorm:"not null;default:0;index:idx_skills_team_workspace_id;uniqueIndex:uk_skills_user_id_workspace_id_team_workspace_id_name,priority:3"`
		Name            string `gorm:"type:varchar(64);uniqueIndex:uk_skills_user_id_workspace_id_team_workspace_id_name,priority:4"`
		Description     string `gorm:"type:varchar(1024)"`
		SourceType      string `gorm:"type:varchar(16)"`
		SourceRepo      string `gorm:"type:varchar(255)"`
		SourceRef       string `gorm:"type:varchar(255)"`
		SourceCommit    string `gorm:"type:varchar(40)"`
		SourcePath      string `gorm:"type:varchar(255)"`
		LocallyModified bool
		FileCount       int
		TotalBytes      int
		// Disabled hides the skill from agents while keeping it. Stored as the
		// negative so every skill, old or new, is on without a default.
		Disabled bool
		// LinkedSkillID marks a link to a teammate's skill, from before team
		// workspaces owned skills: no files of its own. ConvertSkillLinks
		// makes each a skill of its own at startup; nothing writes one now.
		LinkedSkillID int64 `gorm:"not null;default:0;index:idx_skills_linked_skill_id"`
	}

	// SkillFile is one file of a skill. Its content is in storage.
	SkillFile struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		SkillID   int64  `gorm:"index:idx_skill_files_skill_id;uniqueIndex:uk_skill_files_skill_id_path,priority:1"`
		Path      string `gorm:"type:varchar(255);uniqueIndex:uk_skill_files_skill_id_path,priority:2"`
		SizeBytes int
		SHA256    string `gorm:"type:varchar(64)"`
		StorageID string `gorm:"type:varchar(64)"`
		// Version counts the file's writes, from 1. A write to a skill that
		// teammates write too must name the version it read.
		Version int64 `gorm:"not null;default:1"`
	}

	// PanoDoc is a markdown document on an account's Pano, the board every
	// workspace of the account reads and writes. The markdown is kept here,
	// its files in the Pano storage; the board lists docs without the
	// markdown, by Excerpt, its opening.
	//
	// CreatedByWorkspaceID and UpdatedByWorkspaceID are the workspace that
	// wrote it, a fork's parent for a fork; 0 is the person, from the
	// interface.
	//
	// A doc lives TTLDays from its last save, until ExpiresAt; it is hidden
	// from then on and deleted by the next sweep.
	PanoDoc struct {
		ID                   int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt            time.Time
		UpdatedAt            time.Time
		UserID               int64  `gorm:"index:idx_pano_docs_user_id"`
		Title                string `gorm:"type:varchar(200)"`
		Excerpt              string `gorm:"type:varchar(1024)"`
		Markdown             string `gorm:"type:text"`
		SizeBytes            int
		CreatedByWorkspaceID int64
		UpdatedByWorkspaceID int64
		TTLDays              int
		ExpiresAt            time.Time `gorm:"index:idx_pano_docs_expires_at"`
		// Color is the post-it's, an entity.PanoColor.
		Color uint8
		// ChecklistDone of ChecklistTotal of the markdown's task-list items
		// are checked, for the card's progress without reading the blob.
		ChecklistDone  int
		ChecklistTotal int
		// Version counts the doc's writes, from 1: a writer must send the
		// one it read, so two writers cannot overwrite each other.
		Version int64 `gorm:"not null;default:1"`
	}

	// PanoFile is a file of a Pano doc. A linked one is named by a link in
	// the markdown and goes when the markdown stops naming it; an attachment
	// is listed with the doc and needs no link. Its content is in storage.
	PanoFile struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		DocID       int64 `gorm:"index:idx_pano_files_doc_id"`
		WorkspaceID int64
		Linked      bool
		Filename    string `gorm:"type:varchar(255)"`
		MimeType    string `gorm:"type:varchar(255)"`
		SizeBytes   int
		StorageID   string `gorm:"type:varchar(64)"`
	}

	// PanoComment is a comment on a Pano doc, by a workspace (a fork's
	// parent, for a fork) or, with WorkspaceID 0, by the person.
	PanoComment struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		DocID       int64 `gorm:"index:idx_pano_comments_doc_id"`
		WorkspaceID int64
		Body        string `gorm:"type:text"`
	}

	// PanoDocTask links a Pano doc to a task that worked on it: a task a chat
	// named the doc for, the one task its agent was on when it wrote the doc,
	// or a task one of its checklist items is assigned to. The link is kept
	// out of the markdown, so making one never moves the doc's version.
	PanoDocTask struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		// Every read reaches a link by its doc, its task or its workspace,
		// each indexed; the account is checked, never searched by.
		UserID      int64
		DocID       int64 `gorm:"uniqueIndex:uk_pano_doc_tasks_doc_id_task_id,priority:1;index:idx_pano_doc_tasks_task_id_doc_id,priority:2"`
		TaskID      int64 `gorm:"uniqueIndex:uk_pano_doc_tasks_doc_id_task_id,priority:2;index:idx_pano_doc_tasks_task_id_doc_id,priority:1"`
		WorkspaceID int64 `gorm:"index:idx_pano_doc_tasks_workspace_id"`
		// Unticked is set when the doc's items of a completed task were
		// unticked by hand, and keeps them unticked until its status changes.
		Unticked bool `gorm:"not null;default:false"`
	}

	// WorkspaceSkill turns an account's skill on in one of its workspaces:
	// that workspace's agent sees it. A fork's is filed under its parent.
	WorkspaceSkill struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		UserID      int64 `gorm:"index:idx_workspace_skills_user_id"`
		SkillID     int64 `gorm:"index:idx_workspace_skills_skill_id;uniqueIndex:uk_workspace_skills_skill_id_workspace_id,priority:1"`
		WorkspaceID int64 `gorm:"index:idx_workspace_skills_workspace_id;uniqueIndex:uk_workspace_skills_skill_id_workspace_id,priority:2"`
	}

	// SkillShare made a workspace's skill readable from another workspace,
	// before skills belonged to the account. The startup backfill turns each
	// into a WorkspaceSkill and deletes it; nothing else writes one.
	SkillShare struct {
		ID                int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt         time.Time
		UserID            int64 `gorm:"index:idx_skill_shares_user_id"`
		SkillID           int64 `gorm:"index:idx_skill_shares_skill_id;uniqueIndex:uk_skill_shares_skill_id_target,priority:1"`
		TargetWorkspaceID int64 `gorm:"index:idx_skill_shares_target_workspace_id;uniqueIndex:uk_skill_shares_skill_id_target,priority:2"`
	}

	Message struct {
		ID int64 `gorm:"primaryKey;autoIncrement:false"`
		// idx_messages_user_id_created_at serves the supervisor's task
		// changes: an account's messages created after a time.
		CreatedAt time.Time `gorm:"index:idx_messages_user_id_created_at,priority:2"`
		// idx_messages_waiting holds only the messages waiting for an agent.
		TaskID      int64  `gorm:"index:idx_messages_task_id;uniqueIndex:uk_messages_task_id_client_key,priority:1;index:idx_messages_waiting,where:waits_for_agent"`
		UserID      int64  `gorm:"index:idx_messages_user_id;index:idx_messages_user_id_created_at,priority:1"`
		Sender      string `gorm:"type:varchar(16)"` // "human" | "agent"
		Text        string `gorm:"type:text"`
		Attachments datatypes.JSON
		Metadata    datatypes.JSON
		// ByWorkspaceID is the workspace whose agent wrote the message: its
		// own, or the supervisor workspace for the supervisor's; 0 for a
		// person or the server. The sender cannot tell: the supervisor's
		// replies are the human's.
		ByWorkspaceID int64 `gorm:"not null;default:0"`
		// ByUserID is the signed-in person who wrote a person's message, or
		// who answered an agent's card; 0 for none known.
		ByUserID int64 `gorm:"not null;default:0"`
		// AgentID, AgentModelID and AgentEffortID are the agent, model and
		// reasoning level that wrote an agent's message, filed under their
		// names' hashes in agents, agent_models and agent_efforts; zero for
		// a person's, or for one whose writer named none.
		AgentID       int64 `gorm:"not null;default:0"`
		AgentModelID  int64 `gorm:"not null;default:0"`
		AgentEffortID int64 `gorm:"not null;default:0"`
		// ClientKey is the random key the page gave the message, "" for one
		// written any other way. The unique index lets a message sent again,
		// since its answer was lost, in only once.
		ClientKey string `gorm:"type:varchar(64);not null;default:'';uniqueIndex:uk_messages_task_id_client_key,priority:2,where:client_key <> ''"`
		// WaitsForAgent is set on a person's message until the agent is known
		// to have it. Positive, so that the rows of an older server, which
		// does not know the column, wait for nobody.
		WaitsForAgent bool `gorm:"not null;default:false"`
		// NotDelivered is set on a message that waited for the agent when the
		// person pressed Stop, until they send it or the agent reads it.
		NotDelivered bool `gorm:"not null;default:false"`
	}

	// Telemetry record for user and workspace actions
	Telemetry struct {
		UserID      int64 `gorm:"index:idx_telemetry_user_id"`
		WorkspaceID int64 `gorm:"index:idx_telemetry_workspace_id"`
		OccurredAt  int64 `gorm:"index:idx_telemetry_occurred_at"`
		Action      uint8 `gorm:"index:idx_telemetry_action"`
		Actor       uint8 `gorm:"index:idx_telemetry_actor"`
		ClientID    int64 `gorm:"index:idx_telemetry_client_id"` // xxhash64(name+version) of the MCP client (reinterpreted as int64; no unsigned bigint in Postgres), 0 if unknown; see MCPClient
		// SubActionID names which tool, resource or prompt an
		// ActionIDMCPToolCall/ActionIDMCPMethodCall row was for — see the
		// SubActionID* constants. Zero (SubActionIDUnknown) on every other
		// Action, including all CRUD rows: it has no meaning outside the MCP
		// tool/resource/prompt breakdown.
		SubActionID uint8 `gorm:"index:idx_telemetry_sub_action_id"`
	}

	// HourlyTelemetry, DailyTelemetry and MonthlyTelemetry are rollups of
	// Telemetry, one row per (period, user, workspace, action, sub-action,
	// actor) so a stats query never has to scan the raw event log for a wide
	// date range. Like Telemetry, they carry no primary key — the unique
	// index below is both the dedup key and the upsert target, and nothing
	// ever references a row by id.
	//
	// PeriodStart is the bucket's start (UTC, unix seconds): the top of the
	// hour, midnight, or the first of the month. DailyTelemetry is built by
	// summing HourlyTelemetry, and MonthlyTelemetry by summing DailyTelemetry
	// — neither re-scans the raw table — see internal/service/telemetryaggregator.

	HourlyTelemetry struct {
		PeriodStart int64 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:1"`
		UserID      int64 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:2"`
		WorkspaceID int64 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:3;index:idx_hourly_telemetries_workspace_id"`
		Action      uint8 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:4"`
		SubActionID uint8 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:5"`
		Actor       uint8 `gorm:"uniqueIndex:uk_hourly_telemetries_dims,priority:6"`
		Count       int64
	}

	DailyTelemetry struct {
		PeriodStart int64 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:1"`
		UserID      int64 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:2"`
		WorkspaceID int64 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:3;index:idx_daily_telemetries_workspace_id"`
		Action      uint8 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:4"`
		SubActionID uint8 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:5"`
		Actor       uint8 `gorm:"uniqueIndex:uk_daily_telemetries_dims,priority:6"`
		Count       int64
	}

	// MonthlyTelemetry is recomputed every day for the current, still-open
	// month (see the aggregator note above), so its rows are upserted rather
	// than inserted once: the unique index below is the ON CONFLICT target.
	MonthlyTelemetry struct {
		PeriodStart int64 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:1"`
		UserID      int64 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:2"`
		WorkspaceID int64 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:3;index:idx_monthly_telemetries_workspace_id"`
		Action      uint8 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:4"`
		SubActionID uint8 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:5"`
		Actor       uint8 `gorm:"uniqueIndex:uk_monthly_telemetries_dims,priority:6"`
		Count       int64
	}

	// TelemetryAggregation claims one aggregation run so that only one
	// backend instance performs it even with several instances polling the
	// same schedule: the first INSERT (see ClaimTelemetryAggregation) wins
	// the unique index below, every other instance sees zero rows affected
	// and skips. AggregationType is "hourly"/"daily"/"monthly"; PeriodKey
	// identifies which run — the hour or day being aggregated for hourly and
	// daily, and the day it ran (not the month) for monthly, since monthly
	// aggregation re-runs once per day. No row is ever read back by id.
	TelemetryAggregation struct {
		CreatedAt       time.Time
		AggregationType string `gorm:"type:varchar(16);uniqueIndex:uk_telemetry_aggregations_type_period,priority:1"`
		PeriodKey       string `gorm:"type:varchar(32);uniqueIndex:uk_telemetry_aggregations_type_period,priority:2"`
	}

	// MCPClient is a lookup table of distinct MCP client identities seen on
	// requests, keyed by xxhash64(name+"@"+version) reinterpreted as int64 so
	// Telemetry rows can reference "which agent" (Claude Code, Codex, ...)
	// without repeating the raw name/version on every row.
	MCPClient struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"type:varchar(255)"`
		Version   string `gorm:"type:varchar(64)"`
		CreatedAt time.Time
	}

	// Agent, AgentModel and AgentEffort are lookup tables of the agents that
	// changed a task's status or ran its session, as they named themselves,
	// and the models and reasoning levels they ran, keyed by xxhash64(name)
	// reinterpreted as int64, so TaskStateTransition and TaskAgentSession
	// name one without repeating it on every row. A model is wide enough to
	// be read back whole and sent to the agent again.
	Agent struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"type:varchar(32)"`
		CreatedAt time.Time
	}
	AgentModel struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"type:varchar(255)"`
		CreatedAt time.Time
	}
	AgentEffort struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"type:varchar(32)"`
		CreatedAt time.Time
	}
	// AgentMode is the session modes (Plan, Ask…) a task was created to run
	// in, filed as AgentEffort files reasoning levels.
	AgentMode struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		Name      string `gorm:"type:varchar(32)"`
		CreatedAt time.Time
	}

	// AgentNote is a workspace's notes as an agent was handed them with a
	// task, once per account per text: ID is AgentNoteID(UserID, Text).
	AgentNote struct {
		ID        int64  `gorm:"primaryKey;autoIncrement:false"`
		UserID    int64  `gorm:"index:idx_agent_notes_user_id"`
		Text      string `gorm:"type:text"`
		CreatedAt time.Time
	}

	// Machine is one enrolled computer, as seen by one account.
	//
	// A physical box enrolled against two accounts is two rows, because the
	// token is account-scoped. That is correct rather than a limitation:
	// sharing one row would tell account B that account A's machine exists.
	Machine struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		UserID    int64 `gorm:"index:idx_machines_user_id"`

		// Reported by the daemon at enrolment. None of it is a secret; it is
		// what the control panel shows so a person can tell one machine from
		// another.
		Name     string `gorm:"type:varchar(128)"`
		Hostname string `gorm:"type:varchar(255)"`
		OS       string `gorm:"type:varchar(32)"`
		Arch     string `gorm:"type:varchar(32)"`
		Version  string `gorm:"type:varchar(64)"`

		// TokenHash is the SHA-256 of the machine token, hex encoded. The
		// token itself is returned once at enrolment and never stored: a
		// database that leaks must not hand over the ability to act as every
		// enrolled machine. Indexed because every daemon request looks a
		// machine up by it.
		TokenHash string `gorm:"type:varchar(64);uniqueIndex:idx_machines_token_hash"`

		// TokenNumber is the account's [AgentTokenNumber] the token was made
		// under. Behind the account's, somebody has left since, and the
		// machine is sent a new one: NextTokenHash until it connects with it.
		TokenNumber     int64  `gorm:"not null;default:0"`
		NextTokenHash   string `gorm:"type:varchar(64);index:idx_machines_next_token_hash"`
		NextTokenNumber int64  `gorm:"not null;default:0"`

		// ConnectedFrom is the address of the latest connection, and
		// ContestedAt when one last took the machine from another.
		ConnectedFrom string `gorm:"type:varchar(64);not null;default:''"`
		ContestedAt   *time.Time
		// ConfirmedAt is when the account's person last let RenewFrom in.
		ConfirmedAt *time.Time
		// FormerUserID is the account it came from, which its daemon may still
		// name as its own; 0 for none.
		FormerUserID int64 `gorm:"not null;default:0"`
		// TokenNotKeptAt is when the machine said it could not store the token
		// it was sent: said on its page until it is confirmed again.
		TokenNotKeptAt *time.Time

		// RenewNumber is the account's number this machine may renew its
		// token for, from RenewFrom alone: it was connected from there when
		// somebody left, or the account's person confirmed it.
		RenewNumber int64  `gorm:"not null;default:0"`
		RenewFrom   string `gorm:"type:varchar(64);not null;default:''"`

		// Enabled is the kill switch. Disabling closes the socket server-side
		// and takes effect without the daemon's cooperation.
		Enabled bool `gorm:"default:true"`

		// MaxSessions caps the agents this account may run here. Nil is the
		// server's machines.maxSessions; 0 is no cap.
		MaxSessions *int

		// LastSeenAt drives online/offline, which is **derived** and never
		// stored: a stored flag says "online" forever when a daemon is killed,
		// which is exactly when the answer matters.
		LastSeenAt *time.Time

		// InstanceID names the backend process currently holding this
		// machine's socket, so an attach arriving at a different instance
		// knows where to relay. Cleared on disconnect. Treated as a lease
		// rather than a fact, because an instance killed outright never gets
		// to clear it — LastSeenAt is what makes a stale row harmless.
		InstanceID  string `gorm:"type:varchar(128);index:idx_machines_instance_id"`
		ConnectedAt *time.Time

		// AvailableVersion is set when the daemon reports an update it has
		// found. Null means it is current.
		AvailableVersion string `gorm:"type:varchar(64)"`

		// The latest metrics snapshot, and only the latest. Storing every
		// heartbeat would be a table that grows forever to power a widget
		// nobody has asked for.
		MemTotal     int64
		MemAvailable int64
		CPUPercent   float64
		LoadAvg      string `gorm:"type:varchar(64)"` // JSON array; absent on Windows
		UptimeSec    int64
		Disks        datatypes.JSON `gorm:"type:text"` // per mount, never one number
		MetricsAt    *time.Time

		// DaemonLimit is the daemon's own cap that holds this machine below
		// the server's limit, from its last heartbeat, and DaemonLimitFrom
		// which one it is, an entity.SessionLimitSource. Nil when none does.
		DaemonLimit     *int
		DaemonLimitFrom uint8 `gorm:"not null;default:0"`
	}

	// EnrolmentCode is a short, single-use secret a person types on the
	// machine being enrolled.
	//
	// Stored hashed like any other credential even though it lives for
	// minutes: it is short enough to be guessable if the table ever leaks, and
	// hashing it costs nothing.
	EnrolmentCode struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UserID    int64  `gorm:"index:idx_enrolment_codes_user_id"`
		CodeHash  string `gorm:"type:varchar(64);uniqueIndex:idx_enrolment_codes_hash"`
		ExpiresAt time.Time
		// UsedAt makes the code single-use. Kept rather than deleted so a
		// second attempt can be told "already used" instead of "unknown",
		// which is the difference between a person retrying and a person
		// wondering whether they mistyped it.
		UsedAt    *time.Time
		MachineID int64
	}

	// Session is one agent process in one pseudo-terminal on one machine.
	Session struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		MachineID int64 `gorm:"index:idx_sessions_machine_id"`
		UserID    int64 `gorm:"index:idx_sessions_user_id"`

		// Kind is claude-code, acp-gateway, or SessionKindACPLogin for an
		// agent's sign-in, which is no agent. Never a command line: the
		// daemon resolves a kind to an executable from its own config, so a
		// backend that has been taken over cannot ask for /bin/sh.
		Kind        string `gorm:"type:varchar(32)"`
		WorkspaceID int64  `gorm:"index:idx_sessions_workspace_id"`

		Status   string `gorm:"type:varchar(16)"` // starting|running|away|exited|killed|failed
		ExitCode *int
		// Restored marks a session re-spawned after a daemon update. Surfaced
		// in the UI so nobody wonders why their scrollback is empty: what is
		// restored is the intent, not the state.
		Restored bool `gorm:"default:false"`

		Cols      int
		Rows      int
		StartedAt *time.Time
		EndedAt   *time.Time

		// Model is what the launch asked for, empty for the agent's default,
		// and Effort likewise: what the task's chip shows for Claude Code.
		Model  string `gorm:"type:varchar(128)"`
		Effort string `gorm:"type:varchar(16)"`
		// Agent is the agent the session runs, as a launch names it
		// (entity.SessionAgent): claude-code, or an ACP agent's registry id.
		// Empty on a row from before it was kept.
		Agent string `gorm:"type:varchar(128)"`
		// Asking is the agent's question waiting on its terminal for a person,
		// as its daemon last said.
		Asking bool `gorm:"default:false"`
		// QuietSince is since when the daemon's heartbeat has said the turn on
		// screen shows no sign of life; nil while it does.
		QuietSince *time.Time
		// HeardAt is when a heartbeat last said anything of this session.
		HeardAt *time.Time
		// What the daemon's heartbeat last said of the terminal: when it last
		// printed, and whether a usage-limit notice is on it, until when.
		LastOutputAt  *time.Time
		UsageLimited  bool
		UsageResetsAt *time.Time

		// Autocompact, Mode and AllowUnverified are the rest of what the
		// launch asked for, to start the agent again with. Blank on a row
		// from before they were kept.
		Autocompact     string `gorm:"type:varchar(16)"`
		Mode            string `gorm:"type:varchar(128)"`
		AllowUnverified bool   `gorm:"default:false"`
		// TokenKey is the fingerprint of the secret the agent's token is
		// signed with (security.SecretFingerprint). Under another secret
		// the agent is refused, and is started again.
		TokenKey string `gorm:"type:varchar(32)"`
		// StopAsked is a session somebody asked to stop: never started again.
		StopAsked bool `gorm:"default:false"`
		// RestartAt is when an agent that ended was found to be one to start
		// again. Its row is kept as away, which an older release deletes.
		RestartAt *time.Time
		// RestartClaim and RestartUntil are the claim of whoever is starting it,
		// so that several instances start it once. With no RestartAt they mark
		// a live session a person or a supervisor is restarting.
		RestartClaim string `gorm:"type:varchar(32)"`
		RestartUntil *time.Time
	}

	// SessionActivity is what a heartbeat said of one session's terminal,
	// for its row. Not a table.
	SessionActivity struct {
		SessionID     int64
		LastOutputAt  time.Time
		UsageLimited  bool
		UsageResetsAt *time.Time
		Quiet         bool
		At            time.Time // when the server heard it
		Anew          bool      // a quiet turn is counted from At
	}

	// User represents a human user
	User struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		Email     string `gorm:"type:varchar(255);uniqueIndex"`
		Name      string `gorm:"type:varchar(255)"`
		Picture   string `gorm:"type:text"`
		// DeletedAt is null until the account is deleted, and never changes
		// after: the row stays, with nothing of the person in it. Being gorm's type, it keeps a deleted account out of every
		// query that does not ask for it with Unscoped.
		DeletedAt gorm.DeletedAt `gorm:"index:idx_users_deleted_at"`
		// ClearedAt is when everything else of a deleted account was last
		// deleted; null while that has yet to finish.
		ClearedAt *time.Time
	}

	// SlackWorkspaceLink stores the Slack channel assigned to a workspace.
	// One row per workspace; upserted whenever the channel is changed.
	SlackWorkspaceLink struct {
		WorkspaceID int64 `gorm:"primaryKey;autoIncrement:false"`
		// OwnerID is the account whose workspace it must still be for the link to
		// be claimed. Not stored.
		OwnerID          int64   `gorm:"-"`
		SlackChannelID   string  `gorm:"type:varchar(32)"`
		SlackChannelName string  `gorm:"type:varchar(80)"`
		AccessToken      string  `gorm:"type:text"`
		TokenNonce       string  `gorm:"type:varchar(32)"`
		TeamID           string  `gorm:"type:varchar(32)"` // the organisation's id for an organisation-wide install
		EnterpriseID     *string `gorm:"type:varchar(32)"` // the team's organisation, empty if it has none; nil when not known, on a link saved before it was kept
		BotUserID        string  `gorm:"type:varchar(32)"`
		AutoCreated      bool    `gorm:"default:false"` // true if created automatically on workspace creation
	}

	// SlackChannelLink is a link with its workspace's account and archiving: a
	// row read, not a table.
	SlackChannelLink struct {
		SlackWorkspaceLink `gorm:"embedded"`
		UserID             int64
		ArchivedAt         *time.Time
	}

	// PushSubscription stores a Web Push subscription for a user per workspace.
	PushSubscription struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt   time.Time
		UserID      int64  `gorm:"index:idx_push_subscriptions_user_id"`
		WorkspaceID int64  `gorm:"index:idx_push_subscriptions_workspace_id;uniqueIndex:idx_push_endpoint_workspace"`
		Endpoint    string `gorm:"type:text;uniqueIndex:idx_push_endpoint_workspace"`
		P256dh      string `gorm:"type:text"`
		Auth        string `gorm:"type:varchar(64)"`
		UserAgent   string `gorm:"type:varchar(255)"`
		Types       string `gorm:"type:text"` // comma-separated; empty = all types
	}

	// SlackTaskThread maps an AgentRQ task to a Slack thread timestamp (ts).
	// One row per task; created when the first Slack message for the task is posted.
	SlackTaskThread struct {
		TaskID         int64  `gorm:"primaryKey;autoIncrement:false"`
		WorkspaceID    int64  `gorm:"index"`
		SlackChannelID string `gorm:"type:varchar(32)"`
		ThreadTS       string `gorm:"type:varchar(32)"` // Slack message ts that anchors the thread
		// FilesNoticeSent is that the thread was told, once, that files need
		// Slack connected again.
		FilesNoticeSent bool `gorm:"not null;default:false"`
	}
)

// MaxMemoryContentBytes is the most a memory may hold whatever memory.maxFileSize
// says: the repository refuses anything larger.
const MaxMemoryContentBytes = 128 * 1024

// SessionKindACPLogin is a session that signs an agent in on a machine: the
// agent's own login, run by acp-gateway. It is no agent, so every count and
// list of a workspace's or an account's agents leaves it out.
const SessionKindACPLogin = "acp-login"

const (
	ActionIDUnknown uint8 = iota
	ActionIDWorkspaceCreate
	ActionIDWorkspaceUpdate
	ActionIDWorkspaceDelete
	ActionIDTaskCreate
	ActionIDTaskUpdate
	ActionIDTaskDelete
	ActionIDMessageCreate
	ActionIDMessageUpdate
	ActionIDMessageDelete
	ActionIDMCPToolCall
	ActionIDTaskApproveManual
	ActionIDMCPPermissionManual
	ActionIDMCPPermissionAuto
	ActionIDMCPPermissionDeny
	ActionIDTaskRejectManual
	ActionIDTaskComplete
	ActionIDTaskFromScheduled
	ActionIDUserCreate
	ActionIDMCPConnect
	// These values are stored in telemetry.action, so new ones only ever go on
	// the end: inserting above would silently reinterpret every existing row.
	ActionIDLocalAITitleGenerate
	ActionIDLocalAIRecordingEnd
	// Interface usage, also browser-reported: which of the shortcuts, the
	// finder and the copy affordances people actually reach for. Nothing
	// server-side sees any of them.
	ActionIDUIShortcutUse
	ActionIDUISearch
	ActionIDUISearchOpen
	ActionIDUICopyLink
	ActionIDUICopyMarkdown
	ActionIDUITrajectoryView
	// A model chosen from the interface, emitted by the backend when it asks
	// the agent to switch. On the end like everything else here, for the reason
	// recorded above.
	ActionIDAgentModelSelect
	// A permission request answered by an installed desktop extension the user
	// consented to, rather than by the user. Their own pair rather than folded
	// into the manual or automatic counts: nobody stopped to decide these, and
	// they are not a standing rule the user wrote either, so counting them as
	// either would make one of those numbers mean something it does not.
	ActionIDMCPPermissionExtensionAllow
	ActionIDMCPPermissionExtensionDeny
	// Machines, the agent sessions run on them, and somebody watching one.
	// On the end like everything else here, for the reason recorded above:
	// these values are the stored ones.
	//
	// The three machine actions store workspace 0 — a machine belongs to an
	// account and runs agents for many workspaces, so there is no workspace to
	// attribute an enrolment to. Session and terminal rows carry the real one.
	ActionIDMachineAdd
	ActionIDMachineRemove
	ActionIDMachineDisable
	ActionIDMachineSessionCreate
	ActionIDMachineSessionOpen
	ActionIDMachineSessionClose
	ActionIDMachineTerminalOpen
	ActionIDMachineTerminalClose
	// A machine turned back on. Last because it was asked for last, which is
	// the only ordering these constants may have.
	ActionIDMachineEnable
	// A session a person stopped, as opposed to one that ended on its own.
	ActionIDMachineSessionKill
	// An enrolment code asked for, which is the start of adding a machine.
	// The difference between this and ActionIDMachineAdd is the install funnel.
	ActionIDMachineEnrolCodeCreate
	// The backend clearing an agent's context ahead of a task push. Emitted
	// only when the clear actually went out, not on every task that asked for
	// one — a failed clear left nothing to count.
	ActionIDMCPClearContext
	// A resource read or prompt get, on either MCP server — the non-tool
	// counterpart to ActionIDMCPToolCall.
	ActionIDMCPMethodCall
	// Retired: the gateway's task-concurrency limit, changed from the
	// interface. Kept so the IDs after it do not move.
	ActionIDAgentConcurrencySelect
	// Which kind of agent process was launched for a workspace: acp-gateway or
	// claude-code, as two directly comparable counts rather than one action
	// with a kind attribute.
	ActionIDAgentLaunchClaudeCode
	ActionIDAgentLaunchACPGateway
	// Skills imported, read and searched from the interface; an agent's are
	// ActionIDMCPToolCall rows instead.
	ActionIDSkillImport
	ActionIDSkillView
	ActionIDSkillSearch
	// A code block's own copy button; browser-reported like the other copies.
	ActionIDUICopyCode
	// A conversation forked into a new task, emitted by the backend.
	ActionIDTaskFork
	// A site shared into a workspace from the Chrome extension, and withdrawn.
	ActionIDSiteShare
	ActionIDSiteUnshare
	// A workspace fork made, and merged back into its parent.
	ActionIDWorkspaceForkCreate
	ActionIDWorkspaceForkMerge
	// Spin up from a task row, reported by the browser: a fork, a move and a
	// launch that were one decision.
	ActionIDUISpinUp
	// A machine's daemon restarted, or updated, from the panel.
	ActionIDMachineRestart
	ActionIDMachineUpdate
	// A dictation done by a phone's own speech recognition, as distinct
	// from ActionIDLocalAIRecordingEnd, which is the local Whisper model.
	ActionIDUIDictationEnd
	// The desktop side panel opened.
	ActionIDUISidePanelOpen
	// A link opened in the desktop side panel.
	ActionIDUISidePanelLink
	// An app allowed, or denied, on the OAuth consent page.
	ActionIDOAuthConsentAllow
	ActionIDOAuthConsentDeny
	// A task renamed after it was created, by hand or by the local model.
	ActionIDTaskTitleUpdate
	// A skill turned on or off for agents from the interface.
	ActionIDSkillEnable
	ActionIDSkillDisable
	// A reaction sent from a message's quick-reaction menu.
	ActionIDUIMessageReact
	// An agent picked from the ACP registry's list in a launch form.
	ActionIDUIAcpAgentPick
	// A Pano doc written, deleted, commented on or given attachments.
	ActionIDPanoCreate
	ActionIDPanoUpdate
	ActionIDPanoDelete
	ActionIDPanoComment
	ActionIDPanoAttach
	// A Pano doc linked to a task by a chat or by the task its agent was on.
	ActionIDPanoLink
	// A native ACP v1 agent connected, and a turn it ran.
	ActionIDACPV1Connect
	ActionIDACPV1Turn
	// An acp-gateway launched in native ACP v1 or v2 mode.
	ActionIDAgentLaunchACPNativeV1
	ActionIDAgentLaunchACPNativeV2
	// A reasoning level asked of the connected agent.
	ActionIDAgentEffortSelect
	// A native ACP v1 agent logged out on a person's /logout.
	ActionIDACPV1Logout
	// A workspace given a new id, to revoke its MCP tokens.
	ActionIDWorkspaceResetID
	// A native agent's plan for a task, written or replaced.
	ActionIDMCPPlanUpdate
	// A comment on a step of a task's plan, sent to the agent.
	ActionIDUIPlanComment
	// A link followed from a task's links panel.
	ActionIDUITaskLinkOpen
	// A task opened from its workspace's card on the workspaces page.
	ActionIDUIOverviewTaskOpen
	// An app allowed on the supervisor's consent page, read only.
	ActionIDOAuthConsentAllowReadOnly
	// A hook registered in an account, emitted by the backend.
	ActionIDHookRegister
	// A request to a hook URL queued, refused by its hook, or published;
	// emitted by the backend.
	ActionIDHookReceive
	ActionIDHookReject
	ActionIDHookPublish
	// A team created, an invitation to one created or accepted, and a
	// workspace shared with one; emitted by the backend.
	ActionIDTeamCreate
	ActionIDTeamInvite
	ActionIDTeamJoin
	ActionIDWorkspaceShare
	// A teammate's task cloned, the team's memory saved, and a teammate's
	// skill added to the account, in team mode; emitted by the backend.
	ActionIDTeamTaskClone
	ActionIDTeamMemorySave
	ActionIDTeamSkillAdd
	// A teammate's memory included in or left out of the memory index of
	// one of the account's workspaces; emitted by the backend.
	ActionIDTeammateMemoryInclude
	ActionIDTeammateMemoryExclude
	// A Pano doc shared with a team; emitted by the backend.
	ActionIDPanoShare
	// One of a teammate's memories read by a person; emitted by the backend.
	ActionIDTeammateMemoryView
	// A team workspace's skill created, deleted, given to it, or opted into
	// or out of by a workspace; emitted by the backend.
	ActionIDTeamSkillCreate
	ActionIDTeamSkillDelete
	ActionIDTeamSkillGive
	ActionIDTeamSkillOptIn
	ActionIDTeamSkillOptOut
	// A person signing in and signing out; emitted by the backend.
	ActionIDUserSignIn
	ActionIDUserSignOut
	// A workspace preset saved or removed, emitted by the backend, and one
	// put into the composer, reported by the browser.
	ActionIDPresetCreate
	ActionIDPresetDelete
	ActionIDUIPresetInsert
	ActionIDMachineSessionLimitSet
	// An invitation's email sent or failed, the invitation revoked, declined
	// or expired; emitted by the backend.
	ActionIDTeamInviteEmailSent
	ActionIDTeamInviteEmailFailed
	ActionIDTeamInviteRevoke
	ActionIDTeamInviteDecline
	ActionIDTeamInviteExpire
	// A call of one of our MCP tools that ended in an error, and a call of
	// one of the agent's own tools that failed; emitted by the backend.
	ActionIDMCPToolCallError
	ActionIDAgentToolCallFail
	// Autoscroll paused for a task from its chat minimap.
	ActionIDUIAutoscrollPause
	// A new MCP session (a successful initialize), and a session rebuilt from
	// its signed id when its client reopened its push stream; emitted by the
	// backend.
	ActionIDMCPInitialize
	ActionIDMCPReconnect
	// An agent's reply that carried an A2UI card; emitted by the backend.
	ActionIDA2UIReply
	// A click on a card's Button, posted as the person's reply; emitted by
	// the backend.
	ActionIDA2UIAction
	// An agent's question drawn as an A2UI card; emitted by the backend.
	ActionIDA2UIElicit
	// An agent's reply that updated a card in place; emitted by the backend.
	ActionIDA2UIUpdate
	// An agent's card posted to Slack as Block Kit; emitted by the backend.
	ActionIDA2UISlack
	// An agent's card that came as A2UI's MCP binding; emitted by the backend.
	ActionIDA2UIResource
	// An agent's card that draws a Chart; emitted by the backend.
	ActionIDA2UIChart
	// An agent's card that draws a Progress bar; emitted by the backend.
	ActionIDA2UIProgress
	// A workspace preset edited; emitted by the backend.
	ActionIDPresetUpdate
	// Text selected in an agent's message, quoted into the reply or copied.
	ActionIDUISelectionQuote
	ActionIDUISelectionCopy
	// A woken machine's agent taken back, or stopped; emitted by the backend.
	ActionIDMachineSessionResume
	ActionIDMachineSessionRefuse
	// An account's own settings saved; emitted by the backend, workspace 0.
	ActionIDAccountSettingsUpdate
	// An account's data downloaded; emitted by the backend, workspace 0.
	ActionIDAccountExport
	// An agent's session restarted from the interface; browser-reported.
	ActionIDUISessionRestart
	// A team workspace's mission and note saved; emitted by the backend,
	// workspace 0.
	ActionIDTeamWorkspaceTextsSave
	// A workspace's git sync saved, and a push that made a commit; emitted
	// by the backend.
	ActionIDGitSyncSave
	ActionIDGitSyncPush
	// A team workspace's git sync saved, and a push that made a commit;
	// emitted by the backend.
	ActionIDTeamGitSyncSave
	ActionIDTeamGitSyncPush
	// A native ACP v1 agent taking a task's session up again, and one it
	// could not; emitted by the backend.
	ActionIDACPV1SessionRestore
	ActionIDACPV1SessionRestoreFail
	// A native ACP v1 task's session restarted onto a new model or level;
	// emitted by the backend.
	ActionIDACPV1SessionRestart
	// A native ACP v1 turn shown while the agent wrote it; emitted by the
	// backend.
	ActionIDACPV1TurnStreamed
	// A tool call opened in the chat's activity group; browser-reported.
	ActionIDUIToolActivityInspect
	// The chat's tool activity visibility changed; browser-reported.
	ActionIDUIToolActivityVisibility
	// A session's agent began waiting on a person; emitted by the backend.
	ActionIDSessionAsking
	// An issue report handed on to GitHub; browser-reported.
	ActionIDUIIssueReport
	// A mode picked for a native ACP agent's session, from the picker or
	// with /mode; emitted by the backend.
	ActionIDAgentModeSelect
	// A custom ACP agent saved to, or removed from, a machine from its page;
	// emitted by the backend.
	ActionIDMachineCustomAgentSave
	ActionIDMachineCustomAgentRemove
	// The acp-gateway program an account runs on a machine, set or cleared
	// from its page; emitted by the backend.
	ActionIDMachineAcpGatewaySet
	// An add-on's own action; which one is on Prometheus only, as its
	// sub-action. Emitted by the backend.
	ActionIDAddOn
	// An account deleted: counted on Prometheus, never stored.
	ActionIDAccountDelete
	// A native ACP v1 turn taken over from another server or connection while
	// it ran; emitted by the backend.
	ActionIDACPV1TurnTakeOver
	// A message a Stop left undelivered, sent by the person; emitted by the
	// backend.
	ActionIDMessageSendHeld
	// An account's data imported: only one that is done is stored. Emitted by
	// the backend, workspace 0.
	ActionIDAccountImport
	// What a task waits on changed, a new task's first ones included. Emitted
	// by the backend.
	ActionIDTaskBlockersUpdate
)

// SubActionID names which tool, resource or prompt an ActionIDMCPToolCall,
// ActionIDMCPToolCallError or ActionIDMCPMethodCall row was for. It is its own enumeration, not a
// continuation of ActionID above: the two columns are independent, and a
// SubActionID value only means something alongside one of those two actions.
//
// Same-named tools on the two MCP servers (e.g. getTask, createTask,
// getWorkspace, updateTaskStatus — one workspace-scoped, one account-wide)
// share one constant: this column answers "which tool", not "which server",
// and controller/telemetry/telemetry.go's recordMCP already doesn't
// distinguish the two servers anywhere else.
//
// These values are stored in telemetry.sub_action_id, so new ones only ever
// go on the end, same rule as ActionID above.
const (
	SubActionIDUnknown uint8 = iota
	SubActionIDMCPCreateEnrolmentCode
	SubActionIDMCPCreateEvent
	SubActionIDMCPCreateEventTrigger
	SubActionIDMCPCreateTask
	SubActionIDMCPCreateWorkflow
	SubActionIDMCPCreateWorkflowStep
	SubActionIDMCPCreateWorkspace
	SubActionIDMCPDeleteEvent
	SubActionIDMCPDeleteEventTrigger
	SubActionIDMCPDeleteMemory
	SubActionIDMCPDeleteTask
	SubActionIDMCPDeleteWorkflow
	SubActionIDMCPDeleteWorkflowStep
	SubActionIDMCPDownloadAttachment // retired: the workspace tool became getAttachment
	SubActionIDMCPElicit
	SubActionIDMCPGetAttachment
	SubActionIDMCPGetEvent
	SubActionIDMCPGetEventTrigger
	SubActionIDMCPGetMemory
	SubActionIDMCPGetTask
	SubActionIDMCPGetWorkflow
	SubActionIDMCPGetWorkflowText
	SubActionIDMCPGetWorkspace
	SubActionIDMCPGetWorkspaceStats
	SubActionIDMCPListAllTasks
	SubActionIDMCPListEvents
	SubActionIDMCPListEventTasks
	SubActionIDMCPListEventTriggers
	SubActionIDMCPListMemories
	SubActionIDMCPListTasks
	SubActionIDMCPListWorkflows
	SubActionIDMCPListWorkflowSteps
	SubActionIDMCPListWorkflowTasks
	SubActionIDMCPListWorkspaces
	SubActionIDMCPLoadMemory
	SubActionIDMCPPublishEvent
	SubActionIDMCPReplaceWorkflowFromText
	SubActionIDMCPReply
	SubActionIDMCPReplyToTask
	SubActionIDMCPRespondToTask
	SubActionIDMCPSaveMemory
	SubActionIDMCPUpdateEvent
	SubActionIDMCPUpdateEventTrigger
	SubActionIDMCPUpdateScheduledTask
	SubActionIDMCPUpdateTaskAllowAll
	SubActionIDMCPUpdateTaskAssignee
	SubActionIDMCPUpdateTaskOrder
	SubActionIDMCPUpdateTaskStatus
	SubActionIDMCPUpdateWorkflow
	SubActionIDMCPUpdateWorkspace
	// CoreMCP's two reference resources — see internal/handler/coremcp/resources.go.
	SubActionIDMCPResourceNewWorkspaceGuide
	SubActionIDMCPResourceAgentrqdSetupGuide
	// CoreMCP's three ready-made prompts — see internal/handler/coremcp/prompts.go.
	SubActionIDMCPPromptNewWorkspace
	SubActionIDMCPPromptSetupAgentrqd
	SubActionIDMCPPromptWorkspaceStatus
	// Skills. searchSkills is on both servers; getSkill is CoreMCP's.
	SubActionIDMCPSearchSkills
	SubActionIDMCPLoadSkill
	SubActionIDMCPSaveSkill
	SubActionIDMCPDeleteSkill
	SubActionIDMCPGetSkill
	// Site tools, the WebMCP tools of websites shared from the Chrome extension.
	SubActionIDMCPListSiteTools
	SubActionIDMCPCallSiteTool
	SubActionIDMCPGetSiteToolDefinition
	// CoreMCP's workspace forks.
	SubActionIDMCPForkWorkspace
	SubActionIDMCPMergeFork
	// CoreMCP's agents on machines.
	SubActionIDMCPListMachines
	SubActionIDMCPLaunchAgent
	SubActionIDMCPStopAgent
	// The Pano tool, on both servers.
	SubActionIDMCPPano
	// The task tool, on both servers: its help, and calls naming no action it
	// has. Its actions are recorded under the names of the tools they replaced.
	SubActionIDMCPTask
	// The other tools of actions: their help, and calls naming no action they
	// have. Their actions are recorded under the names of the tools they
	// replaced. workspace, memory, skills and help are on both servers;
	// siteTools is the workspace server's, the rest the supervisor's.
	SubActionIDMCPWorkspace
	SubActionIDMCPMemory
	SubActionIDMCPSkills
	SubActionIDMCPSiteTools
	SubActionIDMCPEvents
	SubActionIDMCPWorkflows
	SubActionIDMCPMachines
	SubActionIDMCPHelp
	// The supervisor task tool's messages action.
	SubActionIDMCPGetTaskMessages
	// CoreMCP's task resources, and the listens that follow them.
	SubActionIDMCPResourceTask
	SubActionIDMCPResourceWorkspaceTasks
	SubActionIDMCPResourceDelegatedTasks
	SubActionIDMCPSubscriptionsListen
	// The agentrq skill each server serves (CoreMCP's supervisor one, the
	// workspace server's workspace one) and the Skills extension's methods.
	SubActionIDMCPResourceAgentrqSkill
	SubActionIDMCPSkillsList
	SubActionIDMCPSkillsGet
	SubActionIDMCPDirectoryRead
	// The supervisor task tool's changes action.
	SubActionIDMCPTaskChanges
	// The supervisor task tool's followUp action.
	SubActionIDMCPFollowUpTask
	// The workspace task tool's updateBody action.
	SubActionIDMCPUpdateTaskBody
	// A tool of an add-on's, which only Prometheus names.
	SubActionIDMCPAddOnTool
	// The supervisor machines tool's restartAgent action.
	SubActionIDMCPRestartAgent
	// The task tools' updateBlockerTaskIds action.
	SubActionIDMCPUpdateBlockerTaskIDs
	// The built-in agentrq-handoff skill, read as a resource.
	SubActionIDMCPResourceHandoffSkill
)

// ForkSettings is the one list of what a workspace fork inherits from its
// parent, keyed by column: copied when the fork is made, written to every fork
// whenever the parent is saved, and refused when edited on the fork itself.
// Name, icon, description and working directory are the fork's own.
func (w Workspace) ForkSettings() map[string]any {
	return map[string]any{
		"notification_settings":    w.NotificationSettings,
		"auto_allowed_tools":       w.AutoAllowedTools,
		"allow_all_commands":       w.AllowAllCommands,
		"clear_context_default":    w.ClearContextDefault,
		"self_learning_loop_note":  w.SelfLearningLoopNote,
		"input_send_delay_seconds": w.InputSendDelaySeconds,
	}
}

// TakeForkSettings gives a fork what ForkSettings lists, as parent has it.
func (w *Workspace) TakeForkSettings(parent Workspace) {
	w.NotificationSettings, w.AutoAllowedTools = parent.NotificationSettings, parent.AutoAllowedTools
	w.AllowAllCommands, w.ClearContextDefault = parent.AllowAllCommands, parent.ClearContextDefault
	w.SelfLearningLoopNote, w.InputSendDelaySeconds = parent.SelfLearningLoopNote, parent.InputSendDelaySeconds
}

// ContentID is the workspace whose memory, skills, site shares and attachment
// files this one uses: its parent for a fork, itself otherwise. A fork keeps
// none of its own, so a task moved in or merged back never moves a file.
func (w Workspace) ContentID() int64 {
	if w.ForkOfID != 0 {
		return w.ForkOfID
	}
	return w.ID
}

// SupervisorWorkspaceName is the name of an account's supervisor workspace.
const SupervisorWorkspaceName = "supervisor"

// IsSupervisor is whether this is a supervisor workspace itself, and not a
// fork of one: a fork has a name of its own, which says nothing of what it is
// (base.Repository.IsSupervisorWorkspace says that).
func (w Workspace) IsSupervisor() bool {
	return w.ForkOfID == 0 && w.Name == SupervisorWorkspaceName
}

// ToolCallOutputMaxLen caps ToolCall.Output, in characters: the repository
// trims anything longer before it is written.
const ToolCallOutputMaxLen = 2000

// The statuses of an AccountImportFile, as they are stored.
const (
	AccountImportFileWaiting int16 = iota + 1
	AccountImportFileDone
	AccountImportFileFailed
)

// An AccountImportJob's Status. Stored, so never renumbered or reused.
const (
	AccountImportQueued  int16 = 1
	AccountImportRunning int16 = 2
	AccountImportDone    int16 = 3
	AccountImportFailed  int16 = 4
)
