// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

type (
	// DocsStamp differs once any doc of the server changed, was added or
	// deleted, or got a comment: a version only rises, and Ids adds up the ids,
	// each cut short. Not the highest id: a doc takes its id before its files
	// are stored, so one made later may be saved first. It is no table.
	DocsStamp struct {
		Docs, Versions, Ids, Comments, LastComment int64
	}

	// DocVersion tells whether what a Pano doc shows can have changed. It is
	// no table. A comment never changes, and goes only with its doc.
	DocVersion struct {
		ID, Version, Comments int64
	}

	// ShownFile is a task's file that a Pano doc, or a comment on it, shows by
	// its address, or with no ID the task itself, which the doc links to. It is
	// no table.
	ShownFile struct {
		DocID, TaskID int64
		ID            string
	}
)
