// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
)

// AccountExportThrottled is an export refused because the account already
// took account.maxExportsPerDay of them in the last 24 hours; RetryAt is
// when the oldest of those ages out.
type AccountExportThrottled struct {
	// Kind is the file's, addon.AccountFileKind for an account's.
	Kind    string
	Limit   int
	RetryAt time.Time
}

func (e *AccountExportThrottled) Error() string {
	what := "Your data"
	if e.Kind != "" && e.Kind != addon.AccountFileKind {
		what = "This"
	}
	if e.Limit == 1 {
		return what + " can be exported once a day"
	}
	return fmt.Sprintf("%s can be exported %d times a day", what, e.Limit)
}

// ErrAccountExportBusy is an export refused because the server wrote or read
// other accounts' files for too long.
const ErrAccountExportBusy err = "The server is working on other exports and imports; try again in a minute"

// ErrAccountExportRunning is an export refused because the account's last one
// is still being written or downloaded.
const ErrAccountExportRunning err = "Your data is being exported already; wait until that download is done"

// AccountExportVersion is the shape of an export; it changes when a field
// changes meaning or goes, not when one is added.
const AccountExportVersion = 1

// NotificationEmail is the channel of NotificationSettings that emails.
const NotificationEmail = "email"

type (
	// ExportAccountDataRequest asks for everything the account UserID owns.
	// PersonID, Email and Name are the signed-in person's, as their session
	// says: their settings go with the file. "" is the account's own person.
	ExportAccountDataRequest struct {
		UserID   string
		PersonID string
		Email    string
		Name     string
		// OrganizationName names the account where it is not the person's own
		// and the add-on that signs people in has a name for it; else "".
		OrganizationName string
	}

	// AccountExport is an account's data: what it is, its settings, and
	// what it made in every workspace, archived ones too.
	AccountExport struct {
		// Kind is what an imported file says it is, if it does: one that is not
		// addon.AccountFileKind is no account's, and not read further.
		Kind       string
		Version    int
		ExportedAt time.Time
		// OrganizationName is the request's.
		OrganizationName string
		Profile          AccountExportProfile
		Settings         AccountSettings
		Presets          []AccountExportPreset
		Workspaces       []AccountExportWorkspace
		Memories         []AccountExportMemory
		PanoDocs         []AccountExportPanoDoc
		// HasEvents is whether the file says what events, triggers and
		// workflows there are: one of v0.35.1 or before does not.
		HasEvents     bool
		Events        []AccountExportEvent
		Triggers      []AccountExportTrigger
		Workflows     []AccountExportWorkflow
		WorkflowSteps []AccountExportWorkflowStep
		// HasSkills is HasEvents of the skills.
		HasSkills       bool
		Skills          []AccountExportSkill
		SkillFiles      []AccountExportSkillFile
		SkillWorkspaces []AccountExportSkillWorkspace
		// TaskBlockers and PanoDocTasks are links, each a record of its own.
		// HasLinks is HasEvents of them, and of the color and lifetime of docs.
		// LinksDropped counts those of a file past AccountImportMaxLinks.
		HasLinks bool
		// MoreFiles is how many files an import read past, as the lists of
		// them have more than AccountImportMaxListedFiles.
		MoreFiles    int
		LinksDropped int
		TaskBlockers []AccountExportTaskBlocker
		PanoDocTasks []AccountExportPanoDocTask
		Tasks        []AccountExportTask
		// MergedWorkspaces are only written: an import leaves them out.
		MergedWorkspaces []AccountExportMergedWorkspace
		// Sections are the add-ons', by name.
		Sections map[string]AccountExportSection
	}

	// AccountExportMergedWorkspace is a workspace merged into another when an
	// account was moved. Taken is JSON.
	AccountExportMergedWorkspace struct {
		ID, WorkspaceID               int64
		Name                          string
		MergedAt                      time.Time
		Description, OtherDescription string
		Taken                         string
	}

	// AccountExported is how an export ended.
	AccountExported struct {
		ExportedAt time.Time
		// Notes say what is missing from the file, for the person who takes it:
		// the file has none.
		Notes []addon.DataNote
	}

	// AccountExportSection is what an add-on keeps of the account, as JSON of
	// its own, in the shape Version names.
	AccountExportSection struct {
		Version int
		Data    json.RawMessage
		// TooLarge marks a section of an imported file whose data was not
		// read, as it is over AccountImportMaxSectionBytes.
		TooLarge bool
	}

	AccountExportProfile struct {
		ID    int64
		Email string
		Name  string
	}

	// AccountExportPreset is one preset; WorkspaceID zero is the account's
	// own.
	AccountExportPreset struct {
		WorkspaceID int64
		Name        string
		Body        string
		CreatedAt   time.Time
	}

	AccountExportWorkspace struct {
		ID                   int64
		Name                 string
		Description          string
		Icon                 string
		WorkingDirectory     string
		SelfLearningLoopNote string
		ForkOfID             int64
		CreatedAt            time.Time
		ArchivedAt           *time.Time
		// Notifications, ClearContextDefault and InputSendDelaySeconds are
		// nil when the file does not say.
		Notifications         *AccountExportNotifications
		ClearContextDefault   *bool
		InputSendDelaySeconds *int
		// AllowAllCommands and AllowedTools are whether its agent may run all
		// commands, or some tools, unasked: said to the person, never turned on.
		AllowAllCommands bool
		AllowedTools     bool
	}

	// AccountExportNotifications are what a workspace emails its account's
	// person about. Email is the one channel there is.
	AccountExportNotifications struct {
		TaskCreated         bool
		TaskStatusUpdated   bool
		TaskReceivedMessage bool
		WorkspaceArchived   bool
		WorkspaceUnarchived bool
		AgentNeedsInput     bool
		Email               bool
	}

	AccountExportEvent struct {
		ID                int64
		Name              string
		PayloadGuidelines string
	}

	// AccountExportWork is the task a trigger or a workflow step makes when
	// EventID is published, and the event that one publishes, 0 for none.
	AccountExportWork struct {
		EventID          int64
		EmitEventID      int64
		WorkspaceID      int64
		Title            string
		Body             string
		Assignee         string
		CreatedBy        string
		AllowAllCommands bool
		// Paused is one that waits since whoever it worked for left.
		Paused bool
	}

	// AccountExportTrigger is an event trigger. TargetKind names an add-on's
	// target, whose TargetID it works in, with no workspace.
	AccountExportTrigger struct {
		ID int64
		AccountExportWork
		TargetKind string
		TargetID   int64
	}

	// AccountExportWorkflow is a workflow without its steps. Layout is where
	// its canvas has each box, as the page stores it.
	AccountExportWorkflow struct {
		ID           int64
		Name         string
		Description  string
		StartEventID int64
		Layout       json.RawMessage
	}

	AccountExportWorkflowStep struct {
		ID         int64
		WorkflowID int64
		AccountExportWork
	}

	// AccountExportSkill is an account's skill; its files, and the workspaces
	// it is on in, name it.
	AccountExportSkill struct {
		ID        int64
		Name      string
		Disabled  bool
		CreatedAt time.Time
		UpdatedAt time.Time
	}

	AccountExportSkillFile struct {
		SkillID int64
		Path    string
		Content string
	}

	AccountExportSkillWorkspace struct {
		SkillID     int64
		WorkspaceID int64
	}

	// AccountExportTaskBlocker has TaskID wait until BlockerID is completed.
	AccountExportTaskBlocker struct {
		TaskID    int64
		BlockerID int64
	}

	// AccountExportPanoDocTask links a doc to a task that worked on it.
	AccountExportPanoDocTask struct {
		DocID    int64
		TaskID   int64
		Unticked bool
	}

	AccountExportMemory struct {
		WorkspaceID int64
		Name        string
		Content     string
		UpdatedAt   time.Time
	}

	AccountExportPanoDoc struct {
		ID        int64
		Title     string
		Markdown  string
		CreatedAt time.Time
		UpdatedAt time.Time
		// Color is a PanoColor's name, and TTLDays how long the doc lives; ""
		// and 0 in an older file.
		Color   string
		TTLDays int
		// Files are listed only, as a task's: an import fetches them later.
		Files []AccountExportFile
	}

	// AccountExportFile is an attachment of a task or a message, or a file of a
	// Pano doc, whose content is not in the export.
	AccountExportFile struct {
		ID   string
		Name string
		Type string
		// Size is in bytes, 0 when the server keeps none, as of an older
		// attachment.
		Size int64
		// URL is where anybody can read it, "" when the server keeps no lasting
		// public link to it.
		URL string
		// Linked is a Pano doc's file its text links to, not one attached.
		Linked bool
	}

	AccountExportTask struct {
		ID            int64
		WorkspaceID   int64
		ParentID      int64
		Title         string
		Body          string
		Status        string
		CreatedBy     string
		CreatedByName string
		Assignee      string
		CronSchedule  string
		CreatedAt     time.Time
		UpdatedAt     time.Time
		// CompletionTriggerType is the CompletionTrigger the task has, with
		// the EventID it publishes when it is done, and the WorkflowID that
		// leads on from it, WorkflowDepth hops into its run; 0 for none.
		// FromEventID is the event that made the task.
		CompletionTriggerType int16
		EventID               int64
		WorkflowID            int64
		WorkflowDepth         int
		FromEventID           int64
		Messages              []AccountExportMessage
		Files                 []AccountExportFile
	}

	AccountExportMessage struct {
		Sender string
		// PersonName names who wrote it, or answered it; "" for none known.
		PersonName string
		Text       string
		CreatedAt  time.Time
		Files      []AccountExportFile
		// ID is what an import gives a message with files; 0 for any other.
		ID int64
	}
)

// Records is how many records e holds but for the tasks' messages.
func (e *AccountExport) Records() int {
	return len(e.Presets) + len(e.Workspaces) + len(e.Memories) + len(e.PanoDocs) + len(e.Tasks) + len(e.Sections) +
		len(e.Events) + len(e.Triggers) + len(e.Workflows) + len(e.WorkflowSteps) +
		len(e.Skills) + len(e.SkillFiles) + len(e.SkillWorkspaces)
}

// Messages is how many messages e's tasks have.
func (e *AccountExport) Messages() int {
	n := 0
	for _, t := range e.Tasks {
		n += len(t.Messages)
	}
	return n
}
