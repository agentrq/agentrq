// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"time"
)

// AccountExport is the file an account's data is downloaded as. Ids are the
// API's; a workspaceId of "" is the account's own.
type (
	// AccountExport is the whole file, which is written part by part, in the
	// order of its fields.
	AccountExport struct {
		AccountExportHead
		Presets    []AccountExportPreset    `json:"presets"`
		Workspaces []AccountExportWorkspace `json:"workspaces"`
		Memories   []AccountExportMemory    `json:"memories"`
		PanoDocs   []AccountExportListedDoc `json:"panoDocs"`
		// Events, triggers, workflows and steps came after v0.35.1: a file
		// without them does not say the account had none.
		Events        []AccountExportEvent        `json:"events"`
		Triggers      []AccountExportTrigger      `json:"triggers"`
		Workflows     []AccountExportWorkflow     `json:"workflows"`
		WorkflowSteps []AccountExportWorkflowStep `json:"workflowSteps"`
		// So did the skills. Their files, as text, and the workspaces they are
		// on in are records of their own: a file could make a list any length.
		// The files come first: only a skill that has some is in the file.
		SkillFiles      []AccountExportSkillFile      `json:"skillFiles"`
		Skills          []AccountExportSkill          `json:"skills"`
		SkillWorkspaces []AccountExportSkillWorkspace `json:"skillWorkspaces"`
		Tasks           []AccountExportListedTask     `json:"tasks"`
		// What waits for what, and the tasks of each doc, came after v0.36.0.
		TaskBlockers []AccountExportTaskBlocker `json:"taskBlockers"`
		PanoDocTasks []AccountExportPanoDocTask `json:"panoDocTasks"`
		// The workspaces merged into others came after v1.3.0. An import reads
		// past them: what they name is under new ids there.
		MergedWorkspaces []AccountExportMergedWorkspace `json:"mergedWorkspaces"`
		// Sections are what the server's add-ons keep of the account, by the
		// add-on's name; {} on a server with none.
		Sections map[string]AccountExportSection `json:"sections"`
	}

	// AccountExportMergedWorkspace is a workspace merged into workspaceId when
	// an account was moved: what came of it, and what it was described as.
	AccountExportMergedWorkspace struct {
		ID               string    `json:"id"`
		WorkspaceID      string    `json:"workspaceId"`
		Name             string    `json:"name"`
		MergedAt         time.Time `json:"mergedAt"`
		Description      string    `json:"description"`
		OtherDescription string    `json:"otherDescription"`
		// Taken is the tasks, ended schedules and memories that came of it.
		Taken json.RawMessage `json:"taken"`
	}

	// AccountExportTaskBlocker is a task that waits until another is completed.
	AccountExportTaskBlocker struct {
		TaskID    string `json:"taskId"`
		BlockerID string `json:"blockerId"`
	}

	// AccountExportPanoDocTask is a doc's link to a task. Unticked is whether
	// its items stay unticked although the task is done.
	AccountExportPanoDocTask struct {
		DocID    string `json:"docId"`
		TaskID   string `json:"taskId"`
		Unticked bool   `json:"unticked,omitempty"`
	}

	// AccountExportHead is what the file begins with.
	AccountExportHead struct {
		// Kind comes first: it tells the file from an add-on's.
		Kind       string    `json:"kind"`
		Version    int       `json:"version"`
		ExportedAt time.Time `json:"exportedAt"`
		// OrganizationName says whose data it is, for an account that is not
		// the person's own.
		OrganizationName string               `json:"organizationName,omitempty"`
		Profile          AccountExportProfile `json:"profile"`
		Settings         AccountSettings      `json:"settings"`
	}

	// AccountExportSection is an add-on's: Data is in a shape of its own,
	// which Version names.
	AccountExportSection struct {
		Version int             `json:"version"`
		Data    json.RawMessage `json:"data"`
	}

	AccountExportProfile struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	}

	AccountExportPreset struct {
		WorkspaceID string    `json:"workspaceId"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
		CreatedAt   time.Time `json:"createdAt"`
	}

	AccountExportWorkspace struct {
		ID                   string     `json:"id"`
		Name                 string     `json:"name"`
		Description          string     `json:"description"`
		Icon                 string     `json:"icon"`
		WorkingDirectory     string     `json:"workingDirectory"`
		SelfLearningLoopNote string     `json:"selfLearningLoopNote"`
		ForkOfID             string     `json:"forkOfId"`
		CreatedAt            time.Time  `json:"createdAt"`
		ArchivedAt           *time.Time `json:"archivedAt"`

		Notifications         *AccountExportNotifications `json:"notifications,omitempty"`
		ClearContextDefault   *bool                       `json:"clearContextDefault,omitempty"`
		InputSendDelaySeconds *int                        `json:"inputSendDelaySeconds,omitempty"`

		// AllowedTools is whether it has any, never which.
		AllowAllCommands bool `json:"allowAllCommands,omitempty"`
		AllowedTools     bool `json:"allowedTools,omitempty"`
	}

	// AccountExportNotifications has the channels as switches, never as a
	// list, whose length a file could choose.
	AccountExportNotifications struct {
		TaskCreated         bool `json:"taskCreated"`
		TaskStatusUpdated   bool `json:"taskStatusUpdated"`
		TaskReceivedMessage bool `json:"taskReceivedMessage"`
		WorkspaceArchived   bool `json:"workspaceArchived"`
		WorkspaceUnarchived bool `json:"workspaceUnarchived"`
		AgentNeedsInput     bool `json:"agentNeedsInput"`
		Email               bool `json:"email"`
	}

	AccountExportEvent struct {
		ID                string `json:"id"`
		Name              string `json:"name"`
		PayloadGuidelines string `json:"payloadGuidelines"`
	}

	// AccountExportWork is the task a trigger or a workflow step makes when
	// the event is published.
	AccountExportWork struct {
		EventID          string `json:"eventId"`
		EmitEventID      string `json:"emitEventId"`
		WorkspaceID      string `json:"workspaceId"`
		Title            string `json:"title"`
		Body             string `json:"body"`
		Assignee         string `json:"assignee"`
		CreatedBy        string `json:"createdBy"`
		AllowAllCommands bool   `json:"allowAllCommands"`
		Paused           bool   `json:"paused"`
	}

	AccountExportTrigger struct {
		ID string `json:"id"`
		AccountExportWork
		TargetKind string `json:"targetKind,omitempty"`
		TargetID   string `json:"targetId,omitempty"`
	}

	AccountExportWorkflow struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		Description  string          `json:"description"`
		StartEventID string          `json:"startEventId"`
		Layout       json.RawMessage `json:"layout,omitempty"`
	}

	AccountExportWorkflowStep struct {
		ID         string `json:"id"`
		WorkflowID string `json:"workflowId"`
		AccountExportWork
	}

	AccountExportSkill struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Disabled  bool      `json:"disabled"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
	}

	AccountExportSkillFile struct {
		SkillID string `json:"skillId"`
		Path    string `json:"path"`
		Content string `json:"content"`
	}

	AccountExportSkillWorkspace struct {
		SkillID     string `json:"skillId"`
		WorkspaceID string `json:"workspaceId"`
	}

	AccountExportMemory struct {
		WorkspaceID string    `json:"workspaceId"`
		Name        string    `json:"name"`
		Content     string    `json:"content"`
		UpdatedAt   time.Time `json:"updatedAt"`
	}

	AccountExportPanoDoc struct {
		ID        string    `json:"id"`
		Title     string    `json:"title"`
		Markdown  string    `json:"markdown"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
		Color     string    `json:"color,omitempty"`
		TTLDays   int       `json:"ttlDays,omitempty"`
	}

	// AccountExportFile is an attachment, or a file of a Pano doc, whose content
	// is not in the file. Each is part of the record it is of: of a message by
	// its createdAt, as messages have no ids here. An import reads them
	// one by one, which is why the records below are not those it reads: a file
	// could make the lists any length.
	AccountExportFile struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
		// Size is in bytes; that of an older attachment is not known.
		Size int64 `json:"size,omitempty"`
		// URL is where anybody can read it; none on a server that keeps no
		// lasting public links.
		URL    string `json:"url,omitempty"`
		Linked bool   `json:"linked,omitempty"`
	}

	AccountExportListedDoc struct {
		AccountExportPanoDoc
		Files []AccountExportFile `json:"files,omitempty"`
	}

	AccountExportListedTask struct {
		AccountExportTask
		Attachments []AccountExportFile          `json:"attachments,omitempty"`
		Messages    []AccountExportListedMessage `json:"messages"`
	}

	AccountExportListedMessage struct {
		AccountExportMessage
		Attachments []AccountExportFile `json:"attachments,omitempty"`
	}

	AccountExportTask struct {
		ID            string    `json:"id"`
		WorkspaceID   string    `json:"workspaceId"`
		ParentID      string    `json:"parentId"`
		Title         string    `json:"title"`
		Body          string    `json:"body"`
		Status        string    `json:"status"`
		CreatedBy     string    `json:"createdBy"`
		CreatedByName string    `json:"createdByName,omitempty"`
		Assignee      string    `json:"assignee"`
		CronSchedule  string    `json:"cronSchedule"`
		CreatedAt     time.Time `json:"createdAt"`
		UpdatedAt     time.Time `json:"updatedAt"`
		// What the task publishes when it is done, and the event that made it.
		CompletionTriggerType int16  `json:"completionTriggerType,omitempty"`
		EventID               string `json:"eventId,omitempty"`
		WorkflowID            string `json:"workflowId,omitempty"`
		WorkflowDepth         int    `json:"workflowDepth,omitempty"`
		FromEventID           string `json:"fromEventId,omitempty"`
	}

	AccountExportMessage struct {
		Sender     string    `json:"sender"`
		PersonName string    `json:"personName,omitempty"`
		Text       string    `json:"text"`
		CreatedAt  time.Time `json:"createdAt"`
	}
)
