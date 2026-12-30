// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"encoding/json"
	"time"
)

// AccountFileKind is the kind of an account's own data export, which is the
// server's. A file that names none is one.
const AccountFileKind = "account"

// DataFileImported is how an approved import ended.
type DataFileImported struct {
	JobID  int64
	SHA256 string
	Counts []AccountDataCount
	// Err is why it brought nothing in, nil when it is done. It may have text of
	// the file: a log gets Reason.
	Err    error
	Reason DataFileReason
}

// DataFileReason is why an import brought nothing in. The words never change.
type DataFileReason string

const (
	// DataFileDone is an import that is in.
	DataFileDone DataFileReason = ""
	// DataFileRefused is a file, or an account, the rules refuse.
	DataFileRefused DataFileReason = "refused"
	// DataFileChanged is one that would no longer do what was approved.
	DataFileChanged DataFileReason = "changed"
	// DataFileNotAllowed is a person who no longer may.
	DataFileNotAllowed DataFileReason = "not_allowed"
	// DataFileFailed is the server's own failure, after every attempt.
	DataFileFailed DataFileReason = "failed"
)

// DataFileQuery is who asks for a file, and of what.
type DataFileQuery struct {
	// AccountID is the account they work on, and PersonID they themselves.
	AccountID int64
	PersonID  int64
	// Of is the id of the thing, 0 for an import that makes a new one.
	Of int64
	// Without names the add-ons whose data the server's admin lets into no
	// export, such as "projects": Export leaves theirs out, and says so in a
	// note. Empty but for Export.
	Without []string
}

// DataFileWriter writes the data of a file: an object of lists and values, in
// the order they are first named. An error is to be returned from Export.
type DataFileWriter interface {
	// Add writes records, each as JSON, to the end of a list. Another name
	// ends the list: Add to it no more. With no records it begins an empty one.
	Add(list string, records ...any) error
	// Set writes one value under a name of its own.
	Set(name string, value any) error
}

// DataFileExported is how an export ended.
type DataFileExported struct {
	// SHA256 and Size are the file's as it is sent, in hex and bytes, and
	// Records how many each list has.
	SHA256  string
	Size    int64
	Records map[string]int
	// Err is why there is no file, nil when there is one.
	Err error
}

// DataFileImport is a file being imported.
type DataFileImport struct {
	DataFileQuery
	// Version and Data are the file's: believe nothing in it, as in an
	// AccountDataImport.
	Version int
	Data    json.RawMessage
	// ExportedAt is when the file says it was made, no later than an hour from
	// now.
	ExportedAt time.Time
	// SHA256 is the file's, in hex, and JobID the import's, 0 while it is only
	// checked: both for the add-on's audit lines.
	SHA256 string
	JobID  int64
	// Stored is what Store answered, nil while the file is only checked.
	Stored any
}

// DataFileResult is what a file brings in, or would. The person is shown all
// of it, and approves all of it.
type DataFileResult struct {
	Counts    []AccountDataCount
	Unchanged int
	Skipped   []string
	// Shown are what the person should see by name, such as who comes in and
	// what is shared with whom.
	Shown []DataList
	// Texts are those agents may read by themselves, such as a mission: named,
	// and opened by the person as plain text.
	Texts []DataText
	Notes []DataNote
}

// DataList is a list the person is shown under its label.
type DataList struct {
	Label string
	Items []string
}

// DataText is a text a file brings in, under the label of its kind.
type DataText struct {
	Label string
	Title string
	Text  string
}

// DataNote is a sentence for the person, plain text, and where to go on, a
// path of the web app such as "/teams"; both of Link and LinkText, or neither.
type DataNote struct {
	Text     string
	Link     string
	LinkText string
}
