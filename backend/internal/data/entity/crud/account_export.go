// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/json"
	"fmt"
	"time"
)

// AccountExportThrottled is an export refused because the account already
// took account.maxExportsPerDay of them in the last 24 hours; RetryAt is
// when the oldest of those ages out.
type AccountExportThrottled struct {
	Limit   int
	RetryAt time.Time
}

func (e *AccountExportThrottled) Error() string {
	if e.Limit == 1 {
		return "Your data can be exported once a day"
	}
	return fmt.Sprintf("Your data can be exported %d times a day", e.Limit)
}

// AccountExportVersion is the shape of an export; it changes when a field
// changes meaning or goes, not when one is added.
const AccountExportVersion = 1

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
		Tasks            []AccountExportTask
		// Sections are the add-ons', by name.
		Sections map[string]AccountExportSection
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
		Messages      []AccountExportMessage
	}

	AccountExportMessage struct {
		Sender string
		// PersonName names who wrote it, or answered it; "" for none known.
		PersonName string
		Text       string
		CreatedAt  time.Time
	}
)

// Records is how many records e holds but for the tasks' messages.
func (e *AccountExport) Records() int {
	return len(e.Presets) + len(e.Workspaces) + len(e.Memories) + len(e.PanoDocs) + len(e.Tasks) + len(e.Sections)
}

// Messages is how many messages e's tasks have.
func (e *AccountExport) Messages() int {
	n := 0
	for _, t := range e.Tasks {
		n += len(t.Messages)
	}
	return n
}
