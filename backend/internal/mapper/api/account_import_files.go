// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
)

// fileList is the list of files of one record. A file could make it any length,
// so it is read one by one, and those past what an import reads are counted. It
// refuses no record: what is no file has no link.
type fileList struct {
	files []entity.AccountExportFile
	more  int
}

// maxListed is entity.AccountImportMaxListedFiles; a test's is lower.
var maxListed = entity.AccountImportMaxListedFiles

func (l *fileList) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, _ := dec.Token(); t != json.Delim('[') {
		return nil
	}
	for dec.More() {
		var v view.AccountExportFile
		_ = dec.Decode(&v) // JSON already, so it can only be of another shape
		if len(l.files) >= maxListed {
			l.more++
			continue
		}
		if len(v.URL) > linkedfile.MaxLinkBytes {
			v.URL = ""
		}
		l.files = append(l.files, entity.AccountExportFile{ID: v.ID, Name: v.Name, Type: v.Type, Size: v.Size, URL: v.URL, Linked: v.Linked})
	}
	return nil
}

// keep is l's files, as many as the import still takes.
func (f *importFile) keep(l fileList) []entity.AccountExportFile {
	n := min(len(l.files), maxListed-f.files)
	f.files += n
	f.moreFiles += l.more + len(l.files) - n
	if n == 0 {
		return nil
	}
	return slices.Clone(l.files[:n])
}

func fromAccountImportFilesEntityToView(n entity.AccountImportFiles) view.AccountImportFileCounts {
	return view.AccountImportFileCounts{Fetch: n.Fetch, From: append([]string{}, n.From()...), Left: append([]string{}, n.Left()...)}
}

func fromAccountImportFilesNowEntityToView(n entity.AccountImportFilesNow) *view.AccountImportFiles {
	out := &view.AccountImportFiles{Waiting: n.Waiting, In: n.In, Missing: make([]view.AccountImportFilesMissing, len(n.Failed))}
	for i, f := range n.Failed {
		out.Missing[i] = view.AccountImportFilesMissing{Host: f.Host, Why: f.Why, Files: f.Files, Names: append([]string{}, f.Names...)}
	}
	return out
}
