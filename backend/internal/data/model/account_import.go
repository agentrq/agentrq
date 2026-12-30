// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"crypto/sha256"
	"iter"
	"time"
)

// What an import into an account reads and writes: no table's.
type (
	// AccountImportState is what of an account an import is checked
	// against.
	AccountImportState struct {
		// Last is the account's last import; nil when it has none.
		Last *AccountImport
		// Supervisor is the account's supervisor workspace; ID 0 when it has
		// none, and the file's comes in as a new one.
		Supervisor Workspace
		// PersonLeft is whether whoever imports no longer works on the account.
		PersonLeft bool
		// Workspaces are all the account's.
		Workspaces []Workspace
		// Presets and Memories are all the account's.
		Presets  []Preset
		Memories []Memory
		// Settings are the importing person's stored settings.
		Settings []AccountSetting
		// Tasks are those of the file's task ids some row holds, the
		// account's or another's: only an account's own tell their
		// workspace.
		Tasks map[int64]AccountImportHeld
		// Starting are the account's own of the run's Starting ids: only what
		// they are called, how they stand and what they start.
		Starting []Task
		// Runs are when each of the account's tasks among them had a
		// subtask made, as the scheduler keeps one a moment.
		Runs map[int64][]time.Time
		// PanoDocs are those of the file's doc ids some row holds.
		PanoDocs map[int64]AccountImportHeld
		// Events and Workflows are all the account's, and Triggers the ids
		// of all its triggers.
		Events    []Event
		Workflows []Workflow
		Triggers  []int64
		// Skills are the account's, their id and name only.
		Skills []Skill
		// Files are what of the file's files is here already.
		Files AccountImportFilesHere
	}

	// AccountImportFilesHere are the names of the files that the account's own
	// tasks, messages and docs have, of those an import has files for, and the
	// status of the files earlier imports had for them.
	AccountImportFilesHere struct {
		Tasks    map[int64][]string
		Messages map[AccountImportMessageKey]AccountImportMessageHere
		Docs     map[int64][]string
		Known    map[AccountImportFileKey]int16
	}

	// AccountImportMessageKey names a message of a file, which has no id there:
	// its task, its text's SHA-256, its time in Unix milliseconds, and its place
	// among those alike.
	AccountImportMessageKey struct {
		TaskID int64
		Text   [sha256.Size]byte
		At     int64
		Nth    int
	}

	// AccountImportMessageHere is such a message as the account has it.
	AccountImportMessageHere struct {
		ID    int64
		Files []string
	}

	// AccountImportFileCount is how many files of an import are in Status, for
	// Reason, AtHost for those that failed.
	AccountImportFileCount struct {
		Status int16
		Reason string
		AtHost string
		Files  int
	}

	// AccountImportFileKey is what one AccountImportFile is told from others by.
	AccountImportFileKey struct {
		TaskID, MessageID, DocID int64
		SourceID                 string
	}

	// AccountImportHeld is a row holding an id of the file: whether it is
	// the account's, and if so, the workspace it is in; if not, whether that
	// account is being deleted.
	AccountImportHeld struct {
		Mine        bool
		Leaving     bool
		WorkspaceID int64
		// Status and CronSchedule are a task's of the account.
		Status       string
		CronSchedule string
	}

	// AccountImportSettings is a workspace of the account's with the settings
	// Columns names changed, and its UpdatedAt as it was read.
	AccountImportSettings struct {
		Workspace
		Columns []string
	}

	// AccountImportRows are the rows an import writes, every one new, but for
	// TaskStarts and WorkspaceSettings, and the account's. The many of a large file are made as they are written, never
	// all at once.
	AccountImportRows struct {
		// Workspaces have parents before their forks, whose settings are
		// taken from the parent's row.
		Workspaces []Workspace
		// Events come before what names them.
		Events        []Event
		Workflows     []Workflow
		Triggers      iter.Seq[EventTrigger]
		WorkflowSteps iter.Seq[WorkflowStep]
		// Skills have their files' content stored already.
		Skills          []Skill
		SkillFiles      iter.Seq[SkillFile]
		WorkspaceSkills iter.Seq[WorkspaceSkill]
		Tasks           iter.Seq[Task]
		// Transitions start each task's history.
		Transitions iter.Seq[TaskStateTransition]
		Messages    iter.Seq[Message]
		Memories    iter.Seq[Memory]
		Presets     iter.Seq[Preset]
		PanoDocs    iter.Seq[PanoDoc]
		// TaskBlockers and PanoDocTasks link rows above, or some here.
		TaskBlockers iter.Seq[TaskBlocker]
		PanoDocTasks iter.Seq[PanoDocTask]
		// TaskStarts have each task here that starts nothing yet, and still has
		// its row's Status and UpdatedAt, start what the row says;
		// WorkspaceSettings change workspaces nobody changed since.
		TaskStarts        []Task
		WorkspaceSettings []AccountImportSettings
		// Files are fetched once the import is done.
		Files iter.Seq[AccountImportFile]
		// Settings replace the person's groups of the same name.
		Settings []AccountSetting
		// TargetTriggers are the triggers into the add-ons' targets, asked once
		// Finish has them written; nil for none.
		TargetTriggers func() []EventTrigger
		// Last is what the account keeps of the import, asked once all else
		// is written; nil keeps nothing new.
		Last func() AccountImport
	}
)
