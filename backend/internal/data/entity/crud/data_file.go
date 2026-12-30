// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/json"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
)

type (
	// DataFileRequest names a file of an add-on's kind, an addon.DataFile, and
	// who asks for it: Of is the id of what it is of, 0 for an import that makes
	// a new one.
	DataFileRequest struct {
		Kind     string
		Of       int64
		UserID   int64
		PersonID int64
	}

	// DataFile is such a file, read. A File that could not be read is nil.
	DataFile struct {
		// Kind is addon.AccountFileKind for a file that names none, and nothing
		// more is read of an account's.
		Kind       string
		Version    int
		ExportedAt time.Time
		Data       json.RawMessage
		// TooLarge marks one whose data was not read, as it is over
		// AccountImportMaxSectionBytes.
		TooLarge bool
	}

	// DataFileImportRequest asks to bring File in. JobID and Attempts name the
	// run, 0 for a check, and Approved is the Approval of the check whose answer
	// the person approved.
	DataFileImportRequest struct {
		DataFileRequest
		File     *DataFile
		SHA256   string
		JobID    int64
		Attempts int
		Approved string
	}

	// DataFileOut is a file being exported to.
	DataFileOut interface {
		addon.DataFileWriter
		Begin(kind string, version int, at time.Time) error
		// End ends the file, and says how it came out.
		End() (DataFileSize, error)
	}

	// DataFileSize is how a file came out: as it is sent, and its data unpacked,
	// in bytes, with the records of each list.
	DataFileSize struct {
		SHA256  string
		Size    int
		Data    int
		Records map[string]int
	}

	// DataFileExported is how an export ended.
	DataFileExported struct {
		ExportedAt time.Time
		Notes      []addon.DataNote
	}

	// DataFileNames are what a person calls a kind of file, and where it is
	// imported.
	DataFileNames struct {
		Name  string
		Where string
		// PerDay is how many are imported in any 24 hours.
		PerDay int
	}
)
