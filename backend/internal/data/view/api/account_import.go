// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// AccountImportResponse is an account's import: one just checked or
	// approved, or its newest; null when it has none.
	AccountImportResponse struct {
		Import *AccountImport `json:"import"`
		// MaxBytes is the most a file may be.
		MaxBytes int `json:"maxBytes"`
	}

	// AccountImport is an import: checked, for the person to approve, with no
	// id; or approved, and queued, running, done or failed.
	AccountImport struct {
		ID         string     `json:"id,omitempty"`
		Status     string     `json:"status"`
		CreatedAt  *time.Time `json:"createdAt,omitempty"`
		FinishedAt *time.Time `json:"finishedAt,omitempty"`
		// Counts are what it brings in, or brought in; null while it waits or
		// runs, and once it failed.
		Counts *AccountImportCounts `json:"counts"`
		// Files are how far its files are, which follow it, with those of an
		// earlier one; null before it is done, unless some of those wait.
		Files *AccountImportFiles `json:"files"`
		// Reasons are why it was refused; none when it failed on the server's
		// side.
		Reasons []string `json:"reasons"`
		// Notes are what to know before approving a checked file.
		Notes []string `json:"notes"`
		// AddOnNotes are an add-on's, beside Notes.
		AddOnNotes []DataNote `json:"addOnNotes"`
		// Approval stands for what a checked file would run here, or tell
		// agents: whoever approves it sends it back. Empty when it does neither.
		Approval string `json:"approval"`
	}

	// AccountImportText is a text agents may read: a workspace's description
	// ("workspace"), its self-learning note ("note"), a "memory", a file of a
	// "skill", a "preset", a "panoDoc", an "event"'s payload guidelines or a
	// "workflow"'s description; of an add-on's own file, under a label. Text is null when it is too long for the
	// answer: it is asked for by its place in the list.
	AccountImportText struct {
		Kind  string  `json:"kind"`
		Title string  `json:"title"`
		Text  *string `json:"text"`
	}

	// AccountImportTextResponse is one such text.
	AccountImportTextResponse struct {
		Text string `json:"text"`
	}

	// AccountImportCounts count the workspaces an import adds (the
	// supervisor's merges, and is not counted), their tasks and those tasks'
	// messages, memories, presets, Pano docs and settings.
	AccountImportCounts struct {
		Workspaces int `json:"workspaces"`
		Tasks      int `json:"tasks"`
		Messages   int `json:"messages"`
		Memories   int `json:"memories"`
		Presets    int `json:"presets"`
		PanoDocs   int `json:"panoDocs"`
		Settings   int `json:"settings"`
		Events     int `json:"events"`
		Triggers   int `json:"triggers"`
		Workflows  int `json:"workflows"`
		Skills     int `json:"skills"`
		// ActiveTriggers say of each trigger that makes tasks here what it is
		// called, its event and its workspace.
		ActiveTriggers []string `json:"activeTriggers"`
		// ActiveSteps say the same of each workflow step that makes tasks here,
		// and its workflow.
		ActiveSteps []string `json:"activeSteps"`
		// AddOns are what the add-ons' sections bring in.
		AddOns []AccountImportAddOnCount `json:"addOns"`
		// Schedules are the titles of the scheduled tasks that run again here.
		Schedules []string `json:"schedules"`
		// ActiveTriggerTexts, ActiveStepTexts and ScheduleTexts are all an agent
		// is told by each of ActiveTriggers, ActiveSteps and Schedules, in their order; empty but for a file
		// that was only checked. To be shown as text, never rendered.
		ActiveTriggerTexts []string `json:"activeTriggerTexts"`
		ActiveStepTexts    []string `json:"activeStepTexts"`
		ScheduleTexts      []string `json:"scheduleTexts"`
		// ScheduleTimes are when and where each of Schedules runs, as the texts.
		ScheduleTimes []string `json:"scheduleTimes"`
		// CompletedTasks say of each task that was here already what it starts
		// from now on when it is done, and CompletedTaskTexts what an agent is
		// told more by it, as the texts above; CompletedWorkspaces of each
		// workspace that was here which of its settings the file changes.
		CompletedTasks      []string `json:"completedTasks"`
		CompletedTaskTexts  []string `json:"completedTaskTexts"`
		CompletedWorkspaces []string `json:"completedWorkspaces"`
		// Shown are what an add-on's file has the person see by name.
		Shown []AccountImportList `json:"shown"`
		// AgentTexts name every text the file brings in that agents may read by
		// themselves; empty but for a file that was only checked. To be shown as
		// text, never rendered.
		AgentTexts []AccountImportText `json:"agentTexts"`
		// HeldBack says how many tasks and Pano docs are left out as another
		// account on this server has them, and what to do.
		HeldBack string `json:"heldBack,omitempty"`
		// Files are the files that do not come in with the rest.
		Files AccountImportFileCounts `json:"files"`
		// Unchanged counts the records left as they are: older than the file
		// the account imported last, or the account's already.
		Unchanged int `json:"unchanged"`
		// Skipped says why of each record left out the person should know of.
		Skipped []string `json:"skipped"`
	}

	// AccountImportFiles are how far the files of an import are, with those of
	// an earlier one still under way: Waiting to be fetched, In, and Missing,
	// given up.
	AccountImportFiles struct {
		Waiting int                         `json:"waiting"`
		In      int                         `json:"in"`
		Missing []AccountImportFilesMissing `json:"missing"`
	}

	// AccountImportFilesMissing is how many files at Host were given up, Why as
	// the end of a sentence, and the names of the first of them.
	AccountImportFilesMissing struct {
		Host  string   `json:"host"`
		Why   string   `json:"why"`
		Files int      `json:"files"`
		Names []string `json:"names"`
	}

	// AccountImportFileCounts are the attachments and files of Pano docs that
	// are not here: Fetch are fetched once the import is done, from the hosts
	// From. Left says of the others where they are and why, a sentence each.
	AccountImportFileCounts struct {
		Fetch int      `json:"fetch"`
		From  []string `json:"from"`
		Left  []string `json:"left"`
	}

	// DataNote is a sentence, as text, and where to go on, a path of the web
	// app; a link has both, or neither.
	DataNote struct {
		Text     string `json:"text"`
		Link     string `json:"link,omitempty"`
		LinkText string `json:"linkText,omitempty"`
	}

	// AccountImportList is a list shown under its label.
	AccountImportList struct {
		Label string   `json:"label"`
		Items []string `json:"items"`
	}

	// AccountImportAddOnCount is how many of a kind an add-on brings in, such
	// as its teams.
	AccountImportAddOnCount struct {
		Label string `json:"label"`
		Count int    `json:"count"`
	}
)
