// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// sourceIDMaxChars is the width of account_import_files.source_id.
const sourceIDMaxChars = 64

// storedFileTime is how long a fetched file may take to be stored and added.
const storedFileTime = time.Hour

// importFiles is what an import finds of the files its file lists.
type importFiles struct {
	// hosts count the files at each host, seen the files listed already.
	hosts  map[string]int
	seen   map[entity.AccountImportFileKey]bool
	fetch  int
	noLink int
}

// fileMessages calls each with every message of the file that has files, and
// its key.
func fileMessages(tasks []entity.AccountExportTask, each func(m entity.AccountExportMessage, k entity.AccountImportMessageKey)) {
	alike := map[entity.AccountImportMessageKey]int{}
	for _, t := range tasks {
		for _, m := range t.Messages {
			if len(m.Files) == 0 {
				continue
			}
			k := entity.AccountImportMessageKey(base.MessageKey(t.ID, m.CreatedAt, m.Text))
			first := k
			k.Nth = alike[first]
			alike[first]++
			each(m, k)
		}
	}
}

// addFileIDs adds to ids what file has files for.
func addFileIDs(ids *base.AccountImportIDs, file *entity.AccountExport) {
	for _, t := range file.Tasks {
		if len(t.Files) > 0 {
			ids.FileTasks = append(ids.FileTasks, t.ID)
		}
	}
	for _, d := range file.PanoDocs {
		if len(d.Files) > 0 {
			ids.FileDocs = append(ids.FileDocs, d.ID)
		}
	}
	var keys []entity.AccountImportMessageKey
	fileMessages(file.Tasks, func(_ entity.AccountExportMessage, k entity.AccountImportMessageKey) { keys = append(keys, k) })
	ids.FileMessages = mapper.FromAccountImportMessageKeysToModel(keys)
}

// planFilesHere has the files fetched that what is here already misses: an
// import before this server fetched any, or one of another host, left them.
func (a *accountImport) planFilesHere() {
	here := a.state.Files
	for _, t := range a.file.Tasks {
		if a.state.Tasks[t.ID].Mine {
			a.planFiles(entity.AccountImportFileKey{TaskID: t.ID}, t.Files, here.Tasks[t.ID])
		}
	}
	fileMessages(a.file.Tasks, func(m entity.AccountExportMessage, k entity.AccountImportMessageKey) {
		if to, ok := here.Messages[k]; ok {
			a.planFiles(entity.AccountImportFileKey{TaskID: k.TaskID, MessageID: to.ID}, m.Files, to.Files)
		}
	})
	for _, d := range a.file.PanoDocs {
		if a.state.PanoDocs[d.ID].Mine {
			a.planFiles(entity.AccountImportFileKey{DocID: d.ID}, d.Files, here.Docs[d.ID])
		}
	}
}

// planTaskFiles has the files of t, which comes in, and of its messages fetched.
func (a *accountImport) planTaskFiles(t entity.AccountExportTask) {
	a.planFiles(entity.AccountImportFileKey{TaskID: t.ID}, t.Files, nil)
	for i := range t.Messages {
		// The plan's task has the same messages.
		if m := &t.Messages[i]; len(m.Files) > 0 {
			m.ID = a.c.idgen.NextID()
			a.planFiles(entity.AccountImportFileKey{TaskID: t.ID, MessageID: m.ID}, m.Files, nil)
		}
	}
}

// planFiles has files, of what of names, fetched: but for those on their way,
// and those that are there. have are the names of the files it has, as a file
// that came another way has another id.
func (a *accountImport) planFiles(of entity.AccountImportFileKey, files []entity.AccountExportFile, have []string) {
	if len(files) == 0 {
		return
	}
	if a.files.seen == nil {
		a.files.hosts, a.files.seen = map[string]int{}, map[entity.AccountImportFileKey]bool{}
	}
	left := map[string]int{}
	for _, name := range have {
		left[name]++
	}
	known := func(f entity.AccountExportFile) (done, ok bool) {
		of.SourceID = f.ID
		done, ok = a.state.Files.Known[of]
		return done, ok
	}
	for _, f := range files {
		if done, _ := known(f); done {
			left[fileName(f.Name)]--
		}
	}
	for _, f := range files {
		_, ok := known(f)
		if ok || a.files.seen[of] {
			continue
		}
		name := fileName(f.Name)
		if left[name] > 0 {
			left[name]--
			continue
		}
		host := linkedfile.Host(f.URL)
		if host == "" || f.ID == "" || len(f.ID) > sourceIDMaxChars || strings.ContainsFunc(f.ID, notPlain) {
			a.files.noLink++
			continue
		}
		a.files.seen[of] = true
		a.files.hosts[host]++
		if !slices.Contains(entity.AccountImportFileHosts, host) {
			continue
		}
		a.files.fetch++
		a.rows.Files = append(a.rows.Files, entity.AccountImportFile{
			AccountImportFileKey: of, ID: a.c.idgen.NextID(), UserID: a.uid, JobID: a.job,
			Link: f.URL, Host: host, Name: name, MimeType: fileType(f.Type), Size: max(f.Size, 0),
		})
	}
}

// filesFound is what an answer says of the files.
func (a *accountImport) filesFound() entity.AccountImportFiles {
	n := entity.AccountImportFiles{Fetch: a.files.fetch, NoLink: a.files.noLink, TooMany: a.file.MoreFiles}
	for host, files := range a.files.hosts {
		n.Hosts = append(n.Hosts, entity.AccountImportFileHost{Name: host, Files: files, Allowed: slices.Contains(entity.AccountImportFileHosts, host)})
	}
	slices.SortFunc(n.Hosts, func(x, y entity.AccountImportFileHost) int {
		if x.Allowed != y.Allowed {
			if x.Allowed {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(y.Files, x.Files), strings.Compare(x.Name, y.Name))
	})
	for _, h := range n.Hosts[min(len(n.Hosts), entity.AccountImportMaxFileHosts):] {
		n.OtherHosts += h.Files
	}
	n.Hosts = slices.Clip(n.Hosts[:min(len(n.Hosts), entity.AccountImportMaxFileHosts)])
	return n
}

// notPlain is whether r is no printable ASCII.
func notPlain(r rune) bool { return r < ' ' || r > '~' }

// fileName is name as a file is called here: of this file alone, and with
// nothing in it that is not seen.
func fileName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\':
			return '_'
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, name))
	for len(name) > panoMaxFilenameBytes {
		_, last := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-last]
	}
	return cmp.Or(name, "file")
}

// fileType is a file's type as it is kept, "" for one that is none.
func fileType(t string) string {
	if t = strings.TrimSpace(t); len(t) > 255 || strings.ContainsFunc(t, notPlain) {
		return ""
	}
	return t
}

// ImportedFileMaxBytes is the most a file f may be, as of one uploaded here.
func ImportedFileMaxBytes(f entity.AccountImportFile) int64 {
	if f.DocID != 0 {
		return PanoMaxFileBytes
	}
	return entity.AttachmentMaxBytes
}

// AddImportedFile stores data, the file f, and adds it to what it is of, beside
// what is there. Its id and link are this server's. ErrNotFound when what it is
// of is gone; base.ErrImportFileHere and base.ErrImportFileTaken are the
// repository's.
func (c *controller) AddImportedFile(ctx context.Context, f entity.AccountImportFile, data []byte) error {
	mimeType := cmp.Or(f.MimeType, mime.TypeByExtension(filepath.Ext(f.Name)), http.DetectContentType(data))
	now := time.Now().UTC()
	in := base.ImportedFile{File: mapper.FromAccountImportFileEntityToModel(f), PanoMost: PanoMaxFiles, Size: int64(len(data))}
	expect := func(store, key string) error {
		in.Store, in.Key = store, key
		return c.repository.ExpectFile(ctx, store, key, now.Add(storedFileTime))
	}
	if f.DocID != 0 {
		doc, err := c.repository.GetPanoDoc(ctx, f.UserID, f.DocID, now)
		if err != nil {
			return err
		}
		links := panoLinks(doc.Markdown)
		panoA2UILinks(doc.Markdown, links)
		key := panoStorageID(f.UserID, f.DocID, c.idgen.NextID())
		in.Pano = mapper.FromImportedPanoFileToModel(f.DocID, entity.PanoFile{
			ID: c.idgen.NextID(), CreatedAt: now, Filename: f.Name, MimeType: mimeType, SizeBytes: len(data),
		}, links[f.Name] && panoLinkedName.MatchString(f.Name), key)
		if err := expect(base.FileStorePano, key); err != nil {
			return err
		}
		if _, err := storage.SaveBlob(c.panoStorage, key, base64.StdEncoding.EncodeToString(data), storage.SafeContentType(mimeType)); err != nil {
			return fmt.Errorf("store an imported file: %w", err)
		}
		return c.repository.AddImportedFile(ctx, in, time.Now().UTC())
	}
	w, err := c.repository.TaskWorkspace(ctx, f.TaskID, f.UserID)
	if err != nil {
		return err
	}
	att := entity.Attachment{ID: monoflake.ID(c.idgen.NextID()).String(), Filename: f.Name, MimeType: mimeType, Size: in.Size}
	if err := expect(base.FileStoreAttachments, storage.AttachmentKey(w.ContentID(), f.TaskID, att.ID)); err != nil {
		return err
	}
	if att.URL, err = storage.SaveRawAttachment(c.storage, w.ContentID(), f.TaskID, att.ID, data, mimeType); err != nil {
		return fmt.Errorf("store an imported file: %w", err)
	}
	in.Attachment = mapper.FromAttachmentEntityToJSON(att)
	return c.repository.AddImportedFile(ctx, in, time.Now().UTC())
}
