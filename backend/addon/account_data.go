// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"encoding/json"
	"time"
)

// AccountDataImport is a section being imported.
type AccountDataImport struct {
	// AccountID is the account it goes into, and PersonID who asked: the
	// session's, never the file's.
	AccountID int64
	PersonID  int64
	// Version and Data are the section as the file has it. The file is
	// whatever somebody uploaded: believe no id, name or address in it, and
	// hold what it brings to the rules the add-on's own routes do.
	Version int
	Data    json.RawMessage
	// ExportedAt is when the file says it was made, no later than an hour
	// from now. Cutoff is ExportedAt of the last file whose section of this
	// name the account imported, zero for none: leave out what is no newer.
	ExportedAt time.Time
	Cutoff     time.Time
	// Workspaces are the account's workspaces by the ids the file gives
	// them. One that was left out is missing.
	Workspaces map[int64]int64
	// Events are the account's events by the ids the file gives them: those
	// that come in, and those of a name the account had, which stay. One that
	// was left out is missing.
	Events map[int64]int64
	// HasTask is whether the account has the task: one keeps its id.
	HasTask func(id int64) bool
	// NewID is what an id of an earlier section became, by the add-on's
	// name: sections come in the order the add-ons registered.
	NewID func(section string, id int64) (int64, bool)
}

// AccountDataResult is what a section brings in, or would.
type AccountDataResult struct {
	// Counts are shown to the person before they approve, and in the email
	// once it is done.
	Counts []AccountDataCount
	// Unchanged counts the records left as they are, and Skipped says why of
	// each one left out, a sentence for the person.
	Unchanged int
	Skipped   []string
	// IDs are the ids of the section and what each became, for the sections
	// after it.
	IDs map[int64]int64
	// Triggers are the ids, in the file, of the event triggers into the
	// add-on's own targets that the section brings in. Whoever approves the
	// import is shown each; one that no section names is said to be left out.
	Triggers []int64
}

// AccountDataCount is how many of a kind come in, as in "Projects: 3".
type AccountDataCount struct {
	Label string
	N     int
}
