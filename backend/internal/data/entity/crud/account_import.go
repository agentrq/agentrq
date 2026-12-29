// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"time"
)

// AccountImportMaxProblems is how many problems a refused import names; the
// rest are counted in one more line.
const AccountImportMaxProblems = 50

const (
	// AccountImportMaxRecords is how many records a file may hold: each costs
	// the server memory of its own beside its text.
	AccountImportMaxRecords = 500_000
	// AccountImportMaxRecordBytes is about how much JSON one record may be, a
	// task's messages counted one by one: it is held whole to be read.
	AccountImportMaxRecordBytes = 16 << 20
)

// AccountImportRefused is an import refused before anything was written:
// every problem the file has, or the account has with it, each a sentence
// for the person, in the file's order.
// When there are more than AccountImportMaxProblems, the last line counts
// the Dropped rest.
type AccountImportRefused struct {
	Problems []string
	Dropped  int
}

// Error names the first problem, and says how many more there are.
func (e *AccountImportRefused) Error() string {
	more := len(e.Problems) - 1 + e.Dropped
	if e.Dropped > 0 {
		// The line that counts them is not one of them.
		more--
	}
	if more == 0 {
		return "This file cannot be imported: " + e.Problems[0]
	}
	return fmt.Sprintf("This file cannot be imported: %s (and %d more)", e.Problems[0], more)
}

// AccountImportRequest asks to bring File into the account UserID; a File
// that could not be read is nil. PersonID is who asked, whose settings the
// file's become. JobID names the run, 0 for a check.
type AccountImportRequest struct {
	UserID   int64
	PersonID int64
	JobID    int64
	File     *AccountExport
}

// AccountImportedCount is how many of a kind an add-on's section brings in.
type AccountImportedCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// AccountImported counts what an import brings in, or would. The server keeps
// it as JSON, so a field is never renamed.
type AccountImported struct {
	Workspaces int `json:"workspaces"`
	Tasks      int `json:"tasks"`
	Messages   int `json:"messages"`
	Memories   int `json:"memories"`
	Presets    int `json:"presets"`
	PanoDocs   int `json:"panoDocs"`
	Settings   int `json:"settings"`
	// AddOns are what the add-ons' sections bring in.
	AddOns []AccountImportedCount `json:"addOns,omitempty"`
	// Schedules are the titles of the scheduled tasks that run again here, up
	// to AccountImportMaxProblems, then how many more.
	Schedules []string `json:"schedules,omitempty"`
	// Unchanged counts the records left as they are: older than the file
	// the account imported last, or already the account's.
	Unchanged int `json:"unchanged"`
	// Skipped says of each record left out that the person should know of
	// why, up to AccountImportMaxProblems, then how many more.
	Skipped []string `json:"skipped,omitempty"`
}

// AccountImportStatus is where an import is. The API names each in words.
type AccountImportStatus int

const (
	// AccountImportChecked is a file checked and not yet approved: no job.
	AccountImportChecked AccountImportStatus = iota
	AccountImportQueued
	AccountImportRunning
	AccountImportDone
	AccountImportFailed
)

// AccountImportJob is an account's import, checked, waiting or over.
type AccountImportJob struct {
	ID         int64
	Status     AccountImportStatus
	CreatedAt  time.Time
	FinishedAt *time.Time
	// Imported is what the import brings in: known once it is checked, and
	// again once it is done.
	Imported AccountImported
	// Reasons are why it was refused; none for one that failed on the
	// server's side.
	Reasons []string
}

// AccountImportError is an upload the server will not import now, with the
// HTTP status it is answered with and the sentence to show. RetryAt, for the
// daily cap reached, is when another import is taken.
type AccountImportError struct {
	Status  int
	Message string
	RetryAt time.Time
}

func (e *AccountImportError) Error() string { return e.Message }

type (
	// AccountImportState is what of the account an import is planned on: see
	// model.AccountImportState. Presets and Memories name the account's own
	// workspaces.
	AccountImportState struct {
		Last         *AccountImportLast
		SupervisorID int64
		Workspaces   []AccountImportWorkspace
		Presets      []AccountExportPreset
		Memories     []AccountExportMemory
		// Settings are the importing person's, as they are stored.
		Settings AccountSettings
		Tasks    map[int64]AccountImportHeld
		Runs     map[int64][]time.Time
		PanoDocs map[int64]AccountImportHeld
	}

	// AccountImportWorkspace is one of the account's workspaces.
	AccountImportWorkspace struct {
		ID       int64
		Name     string
		ForkOfID int64
		Archived bool
	}

	// AccountImportHeld is a row holding an id of the file: whether it is the
	// account's, and if so, the workspace it is in.
	AccountImportHeld struct {
		Mine        bool
		WorkspaceID int64
	}

	// AccountImportLast is the account's last import: the export time of its
	// file, those of the last files whose add-on sections came in, by the
	// section's name, and the job that brought it in, with what.
	AccountImportLast struct {
		ExportedAt time.Time
		Sections   map[string]time.Time
		JobID      int64
		Imported   AccountImported
	}

	// AccountImportPlan is what an import writes into the account UserID.
	// Every time in it is no later than Now, and every id but a message's is
	// the row's here.
	AccountImportPlan struct {
		UserID   int64
		PersonID int64
		Now      time.Time
		// Workspaces have parents before their forks.
		Workspaces []Workspace
		Tasks      []AccountImportTask
		Memories   []AccountImportMemory
		Presets    []AccountImportPreset
		PanoDocs   []AccountImportPanoDoc
		// Settings are whole groups of the person's.
		Settings AccountSettings
		// Last is what the account keeps of the import, asked once all else is
		// written; nil keeps nothing new.
		Last func() AccountImportLast
	}

	// AccountImportTask is a task coming in, with its next due time in Unix
	// seconds when it is scheduled.
	AccountImportTask struct {
		AccountExportTask
		CronDueAt int64
	}

	// AccountImportMemory is a memory coming in.
	AccountImportMemory struct {
		ID int64
		AccountExportMemory
	}

	// AccountImportPreset is a preset coming in.
	AccountImportPreset struct {
		ID int64
		AccountExportPreset
	}

	// AccountImportPanoDoc is a doc coming in, with what the server keeps of
	// it beside its markdown.
	AccountImportPanoDoc struct {
		AccountExportPanoDoc
		Excerpt                       string
		ChecklistDone, ChecklistTotal int
		TTLDays                       int
		ExpiresAt                     time.Time
	}
)
