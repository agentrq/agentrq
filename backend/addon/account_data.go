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
	// Triggers are the file's event triggers into the add-on's own targets,
	// checked by the server. The section is no place for them: whoever
	// approves the import is shown these.
	Triggers []AccountDataTrigger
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
	// Notes are what to know before approving it, such as that something is not
	// in this file and where it is imported.
	Notes []DataNote
	// Texts are those of the section that agents may read by themselves: every
	// one, however long, as the person approves by them. Each is shown under its
	// Label, and the import is refused when Check says another later.
	Texts []DataText
	// IDs are the ids of the section and what each became, for the sections
	// after it.
	IDs map[int64]int64
	// Triggers say where each of the AccountDataImport's Triggers goes that is
	// to come in, by its id there. The server writes it, as it checked it, and
	// says that any other is left out. An id that was not given, or a Write
	// that names another trigger or target than Check did, refuses the import.
	Triggers map[int64]AccountDataTarget
}

// AccountDataTrigger is an event trigger of the file into an add-on's target.
type AccountDataTrigger struct {
	// ID is the trigger's in the file, and EventID the account's event.
	ID      int64
	EventID int64
	// TargetKind is the add-on's TriggerTarget's, and TargetID the target's id
	// in the file: never one here.
	TargetKind string
	TargetID   int64
	Title      string
	Body       string
	// Paused is whether it comes in paused.
	Paused bool
}

// AccountDataTarget is the target here of a trigger that comes in: one of the
// account's.
type AccountDataTarget struct {
	// ID may be 0 in Check, before the target is written.
	ID int64
	// Name is what the person who approves the import knows it by.
	Name string
}

// AccountDataCount is how many of a kind come in, as in "Projects: 3".
type AccountDataCount struct {
	Label string
	N     int
}
