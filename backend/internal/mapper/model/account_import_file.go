// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"
	"time"

	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// messageID is the id m comes in with.
func messageID(m entity.AccountExportMessage, nextID func() int64) int64 {
	if m.ID != 0 {
		return m.ID
	}
	return nextID()
}

func fromFilesHereModelToEntity(m model.AccountImportFilesHere) entity.AccountImportFilesHere {
	out := entity.AccountImportFilesHere{
		Tasks: m.Tasks, Docs: m.Docs,
		Messages: make(map[entity.AccountImportMessageKey]entity.AccountImportMessageHere, len(m.Messages)),
		Known:    make(map[entity.AccountImportFileKey]bool, len(m.Known)),
	}
	for k, v := range m.Messages {
		out.Messages[entity.AccountImportMessageKey(k)] = entity.AccountImportMessageHere(v)
	}
	for k, status := range m.Known {
		// One that failed may be fetched again.
		if status != model.AccountImportFileFailed {
			out.Known[entity.AccountImportFileKey(k)] = status == model.AccountImportFileDone
		}
	}
	return out
}

func fromImportedFileToModel(now time.Time, f entity.AccountImportFile) model.AccountImportFile {
	return model.AccountImportFile{
		ID: f.ID, UserID: f.UserID, JobID: f.JobID, CreatedAt: now, TaskID: f.TaskID, MessageID: f.MessageID, DocID: f.DocID, SourceID: f.SourceID,
		Linked: f.Linked, FollowsTaskID: f.Follows, Link: f.Link, Host: f.Host, Name: f.Name, MimeType: f.MimeType, Size: f.Size, Status: model.AccountImportFileWaiting, DueAt: now,
	}
}

// FromAccountImportFileModelToEntity is a file a worker claimed.
func FromAccountImportFileModelToEntity(m model.AccountImportFile) entity.AccountImportFile {
	return entity.AccountImportFile{
		AccountImportFileKey: entity.AccountImportFileKey{TaskID: m.TaskID, MessageID: m.MessageID, DocID: m.DocID, SourceID: m.SourceID},
		ID:                   m.ID, UserID: m.UserID, JobID: m.JobID, Linked: m.Linked, Link: m.Link, Host: m.Host, Name: m.Name, MimeType: m.MimeType, Size: m.Size, Attempts: m.Attempts,
	}
}

// FromAccountImportFileEntityToModel names f's row, its claim, and what it is of.
func FromAccountImportFileEntityToModel(f entity.AccountImportFile) model.AccountImportFile {
	return model.AccountImportFile{ID: f.ID, UserID: f.UserID, JobID: f.JobID, TaskID: f.TaskID, MessageID: f.MessageID, DocID: f.DocID, SourceID: f.SourceID, Host: f.Host, Attempts: f.Attempts}
}

// FromAttachmentEntityToJSON is one entry of a row's attachments.
func FromAttachmentEntityToJSON(a entity.Attachment) datatypes.JSON {
	b, _ := json.Marshal(a) // strings and a number: it cannot fail
	return b
}

// FromAccountImportFileCountModelsToEntity is how far an import's files are.
func FromAccountImportFileCountModelsToEntity(ms []model.AccountImportFileCount) entity.AccountImportFilesNow {
	var out entity.AccountImportFilesNow
	for _, m := range ms {
		switch m.Status {
		case model.AccountImportFileWaiting:
			out.Waiting += m.Files
		case model.AccountImportFileDone:
			out.In += m.Files
		default:
			out.Failed = append(out.Failed, entity.AccountImportFilesFailed{Host: m.AtHost, Reason: m.Reason, Files: m.Files})
		}
	}
	return out
}

// FromAccountImportMessageKeysToModel are keys as the repository looks for them.
func FromAccountImportMessageKeysToModel(keys []entity.AccountImportMessageKey) map[model.AccountImportMessageKey]bool {
	out := make(map[model.AccountImportMessageKey]bool, len(keys))
	for _, k := range keys {
		out[model.AccountImportMessageKey(k)] = true
	}
	return out
}

// FromImportedPanoFileToModel is a file of a doc, stored under storageID; linked
// is whether the doc's text names it.
func FromImportedPanoFileToModel(docID int64, f entity.PanoFile, linked bool, storageID string) *model.PanoFile {
	return &model.PanoFile{ID: f.ID, CreatedAt: f.CreatedAt, DocID: docID, Linked: linked, Filename: f.Filename, MimeType: f.MimeType, SizeBytes: f.SizeBytes, StorageID: storageID}
}
