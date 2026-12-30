// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const filesFrom = "files.example.com"

func allowHosts(t *testing.T, hosts ...string) {
	t.Helper()
	before := entity.AccountImportFileHosts
	entity.AccountImportFileHosts = hosts
	t.Cleanup(func() { entity.AccountImportFileHosts = before })
}

// newFilesEnv has every table, and stores for the files.
func newFilesEnv(t *testing.T) *importEnv {
	t.Helper()
	e := newCutoffEnv(t)
	if err := e.db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatal(err)
	}
	pano, err := storage.NewNestedPublic(t.TempDir(), "https://agentrq.example/storage/pano")
	if err != nil {
		t.Fatal(err)
	}
	e.c.storage, e.c.panoStorage = newPublicStore(t), pano
	return e
}

func linkedAt(id, name string) entity.AccountExportFile {
	return entity.AccountExportFile{ID: id, Name: name, Type: "image/png", URL: "https://" + filesFrom + "/" + id + "?key=secret"}
}

// filedFile is Monday's file with a file of a task, of each of two messages
// alike, and of a doc.
func filedFile() *entity.AccountExport {
	f := mondayFile()
	for i := range f.Tasks {
		if f.Tasks[i].ID == monFix {
			f.Tasks[i].Files = []entity.AccountExportFile{linkedAt("t1", "a.png")}
			f.Tasks[i].Messages = []entity.AccountExportMessage{
				{Sender: "human", Text: "see", CreatedAt: mon09, Files: []entity.AccountExportFile{linkedAt("m1", "b.png")}},
				{Sender: "human", Text: "see", CreatedAt: mon09, Files: []entity.AccountExportFile{linkedAt("m2", "b.png")}},
				{Sender: "agent", Text: "no file", CreatedAt: mon09},
			}
			f.Tasks[i].Messages = append([]entity.AccountExportMessage{{Sender: "human", Text: "the first", CreatedAt: mon09}}, f.Tasks[i].Messages...)
		}
	}
	for i := range f.PanoDocs {
		if f.PanoDocs[i].ID == monDoc {
			f.PanoDocs[i].Markdown = "# Plan\n![c](c.png)"
			f.PanoDocs[i].Files = []entity.AccountExportFile{linkedAt("d1", "c.png"), linkedAt("d2", "d.png")}
			f.PanoDocs[i].Files[0].Linked = true
		}
	}
	return f
}

// waitingFiles are the files to be fetched, by their id in the export.
func waitingFiles(t *testing.T, e *importEnv) map[string]model.AccountImportFile {
	t.Helper()
	var rows []model.AccountImportFile
	if err := e.db.Where("status = ?", model.AccountImportFileWaiting).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]model.AccountImportFile{}
	for _, f := range rows {
		out[f.SourceID] = f
	}
	return out
}

func sourceIDs(files map[string]model.AccountImportFile) []string {
	var ids []string
	for id := range files {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// addAll adds every file that waits, each holding its name.
func addAll(t *testing.T, e *importEnv) {
	t.Helper()
	for id, f := range waitingFiles(t, e) {
		if err := e.c.AddImportedFile(context.Background(), mapper.FromAccountImportFileModelToEntity(f), []byte(f.Name)); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func attachmentsOf(t *testing.T, raw []byte) []entity.Attachment {
	t.Helper()
	var atts []entity.Attachment
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &atts); err != nil {
			t.Fatal(err)
		}
	}
	return atts
}

func TestImportAccountData_ItsFilesFollow(t *testing.T) {
	allowHosts(t, filesFrom)
	e, ctx := newFilesEnv(t), context.Background()
	n, err := e.bring(ctx, impUser, 4, filedFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := (entity.AccountImportFiles{Fetch: 5, Hosts: []entity.AccountImportFileHost{{Name: filesFrom, Files: 5, Allowed: true}}}); !reflect.DeepEqual(n.Files, want) {
		t.Errorf("found %+v", n.Files)
	}
	waits := waitingFiles(t, e)
	if ids := sourceIDs(waits); !slices.Equal(ids, []string{"d1", "d2", "m1", "m2", "t1"}) {
		t.Fatalf("waiting %v", ids)
	}
	if f := waits["t1"]; f.UserID != impUser || f.JobID != 4 || f.TaskID != monFix || f.MessageID != 0 || f.Link != linkedAt("t1", "").URL || f.Host != filesFrom || f.Name != "a.png" || f.MimeType != "image/png" {
		t.Errorf("the task's waits as %+v", f)
	}
	var before model.Task
	if err := e.db.Take(&before, monFix).Error; err != nil {
		t.Fatal(err)
	}

	addAll(t, e)
	var task model.Task
	if err := e.db.Take(&task, monFix).Error; err != nil {
		t.Fatal(err)
	}
	if !task.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("the task looks changed")
	}
	check := func(raw []byte, name string) {
		t.Helper()
		atts := attachmentsOf(t, raw)
		if len(atts) != 1 || atts[0].Filename != name || atts[0].MimeType != "image/png" || atts[0].Size != int64(len(name)) || !strings.HasPrefix(atts[0].URL, filesURL) || !strings.HasSuffix(atts[0].URL, "/"+atts[0].ID) {
			t.Fatalf("attached %+v", atts)
		}
		data, err := storage.LoadAttachment(e.c.storage, 0, task.WorkspaceID, storage.AttachmentRef{TaskID: monFix, ID: atts[0].ID})
		if err != nil || string(data) != name {
			t.Errorf("stored %q, %v", data, err)
		}
	}
	check(task.Attachments, "a.png")
	var messages []model.Message
	if err := e.db.Where("task_id = ?", monFix).Order("id").Find(&messages).Error; err != nil || len(messages) != 4 {
		t.Fatalf("%d messages, %v", len(messages), err)
	}
	// Read by their ids, they are in the order of the file.
	if messages[0].Text != "the first" || messages[3].Text != "no file" {
		t.Errorf("the messages are in the order %q, %q, %q, %q", messages[0].Text, messages[1].Text, messages[2].Text, messages[3].Text)
	}
	for _, m := range messages {
		if m.Text == "see" {
			check(m.Attachments, "b.png")
		} else if atts := attachmentsOf(t, m.Attachments); atts != nil {
			t.Errorf("a message got %+v", atts)
		}
	}
	var files []model.PanoFile
	if err := e.db.Order("filename").Find(&files).Error; err != nil || len(files) != 2 {
		t.Fatalf("docs have %+v, %v", files, err)
	}
	if c, d := files[0], files[1]; c.Filename != "c.png" || !c.Linked || d.Filename != "d.png" || d.Linked || c.DocID != monDoc || c.SizeBytes != 5 {
		t.Errorf("docs have %+v", files)
	}
	if data, err := e.c.panoStorage.LoadRaw(files[0].StorageID); err != nil || string(data) != "c.png" {
		t.Errorf("stored %q, %v", data, err)
	}
	var left, links int64
	e.db.Model(&model.DeletedFile{}).Count(&left)
	e.db.Model(&model.AccountImportFile{}).Where("link <> '' OR name <> ''").Count(&links)
	if left != 0 || links != 0 {
		t.Errorf("%d stored files are to be deleted, and %d links or names are kept", left, links)
	}

	// Nothing is missing, so the same file is one of before.
	if _, err := e.bring(ctx, impUser, 5, filedFile()); err == nil || !strings.Contains(err.Error(), "no later than") {
		t.Errorf("the same file again: %v", err)
	}
	// One that failed is all it comes in for.
	if err := e.db.Model(&model.AccountImportFile{}).Where("source_id = 'm2'").Update("status", model.AccountImportFileFailed).Error; err != nil {
		t.Fatal(err)
	}
	for _, m := range messages[1:3] {
		if f := waits["m2"]; m.ID == f.MessageID {
			if err := e.db.Model(&m).Update("attachments", nil).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	n, err = e.bring(ctx, impUser, 5, filedFile())
	if err != nil {
		t.Fatal(err)
	}
	waits = waitingFiles(t, e)
	if ids := sourceIDs(waits); n.Files.Fetch != 1 || n.Tasks+n.PanoDocs+n.Messages != 0 || !slices.Equal(ids, []string{"m2"}) || waits["m2"].JobID != 5 || waits["m2"].Link == "" {
		t.Errorf("came in for %v: %+v", waits, n)
	}
}

// Whoever imported before the server fetched any picks the same file again.
func TestImportAccountData_TheFilesOfAnEarlierImport(t *testing.T) {
	e, ctx := newFilesEnv(t), context.Background()
	n, err := e.bring(ctx, impUser, 1, filedFile())
	if err != nil {
		t.Fatal(err)
	}
	if n.Files.Fetch != 0 || !slices.Equal(n.Files.Hosts, []entity.AccountImportFileHost{{Name: filesFrom, Files: 5}}) || len(waitingFiles(t, e)) != 0 {
		t.Errorf("without a host it found %+v", n.Files)
	}
	if _, err := e.check(ctx, impUser, filedFile()); err == nil {
		t.Error("the same file again is taken with nothing to fetch")
	}
	allowHosts(t, filesFrom)
	// Somebody added one of them by hand, or it is of this server: its name
	// may have what a fetched one's has not.
	if err := e.db.Model(&model.Task{}).Where("id = ?", monFix).Update("attachments", []byte(`[{"id":"x","filename":"a.png"}]`)).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Create(&model.PanoFile{ID: 1, DocID: monDoc, Filename: "d.png"}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err = e.bring(ctx, impUser, 2, filedFile()); err != nil {
		t.Fatal(err)
	}
	if ids := sourceIDs(waitingFiles(t, e)); n.Files.Fetch != 3 || !slices.Equal(ids, []string{"d1", "m1", "m2"}) {
		t.Errorf("fetches %v of %+v", ids, n.Files)
	}
	waits := waitingFiles(t, e)
	if a, b := waits["m1"].MessageID, waits["m2"].MessageID; a == 0 || b == 0 || a == b {
		t.Errorf("two messages alike are %d and %d", a, b)
	}
	addAll(t, e)
	var task model.Task
	if err := e.db.Take(&task, monFix).Error; err != nil {
		t.Fatal(err)
	}
	if atts := attachmentsOf(t, task.Attachments); len(atts) != 1 || atts[0].ID != "x" {
		t.Errorf("the task has %+v", atts)
	}
}

func TestImportAccountData_FilesThatCannotBeFetched(t *testing.T) {
	allowHosts(t, filesFrom)
	e := newFilesEnv(t)
	f := filedFile()
	i := slices.IndexFunc(f.Tasks, func(t entity.AccountExportTask) bool { return t.ID == monFix })
	bad := func(id, url string) entity.AccountExportFile {
		return entity.AccountExportFile{ID: id, Name: "x", URL: url}
	}
	f.Tasks[i].Files = []entity.AccountExportFile{
		linkedAt("t1", " ../a\u202e\n.png "), linkedAt("t1", "again"), linkedAt("", "no id"), linkedAt(strings.Repeat("i", 65), "long id"), linkedAt("a\x00", "bad id"),
		bad("1", ""), bad("2", "http://files.example.com/a"), bad("3", "https://10.0.0.1/a"),
	}
	for h := range 25 {
		f.Tasks[i].Files = append(f.Tasks[i].Files, bad(fmt.Sprintf("h%d", h), fmt.Sprintf("https://h%02d.example.net/a", h)))
	}
	f.Tasks[i].Files = append(f.Tasks[i].Files, bad("more", "https://h09.example.net/b"))
	f.Tasks[i].Files[0].Type = "image/\x00png"
	f.MoreFiles = 3
	n, err := e.check(context.Background(), impUser, f)
	if err != nil {
		t.Fatal(err)
	}
	if g := n.Files; g.Fetch != 5 || g.NoLink != 6 || g.TooMany != 3 || g.OtherHosts != 6 || len(g.Hosts) != 20 || !g.Hosts[0].Allowed || g.Hosts[1].Name != "h09.example.net" || g.Hosts[1].Files != 2 || g.Hosts[2].Name != "h00.example.net" {
		t.Errorf("found %+v", g)
	}
	if _, err := e.bring(context.Background(), impUser, 1, f); err != nil {
		t.Fatal(err)
	}
	if f := waitingFiles(t, e)["t1"]; f.Name != ".._a.png" || f.MimeType != "" {
		t.Errorf("waits as %+v", f)
	}
}

// A file of this server is known by its name, though that has what a fetched
// one's has not.
func TestImportAccountData_AFileThatIsHereUnderItsOldName(t *testing.T) {
	allowHosts(t, filesFrom)
	e, ctx := newFilesEnv(t), context.Background()
	f := filedFile()
	i := slices.IndexFunc(f.Tasks, func(t entity.AccountExportTask) bool { return t.ID == monFix })
	f.Tasks[i].Files[0].Name = "docs/a.png"
	if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&model.Task{}).Where("id = ?", monFix).Update("attachments", []byte(`[{"id":"x","filename":"docs/a.png"}]`)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.bring(ctx, impUser, 2, f); err != nil {
		t.Fatal(err)
	}
	if ids := sourceIDs(waitingFiles(t, e)); slices.Contains(ids, "t1") || !slices.Contains(ids, "d1") {
		t.Errorf("fetches %v", ids)
	}
}

// The next import of the same file gets those past the most one fetches.
func TestImportAccountData_MoreFilesThanOneImportFetches(t *testing.T) {
	allowHosts(t, filesFrom)
	before := entity.AccountImportMaxFiles
	entity.AccountImportMaxFiles = 2
	t.Cleanup(func() { entity.AccountImportMaxFiles = before })
	e := newFilesEnv(t)
	for job, want := range []entity.AccountImportFiles{{Fetch: 2, TooMany: 3}, {Fetch: 2, TooMany: 1}, {Fetch: 1}} {
		n, err := e.bring(context.Background(), impUser, int64(job+1), filedFile())
		if err != nil {
			t.Fatal(err)
		}
		if n.Files.Fetch != want.Fetch || n.Files.TooMany != want.TooMany {
			t.Errorf("import %d found %+v", job+1, n.Files)
		}
		addAll(t, e)
	}
}

// A schedule's file is fetched once, and its runs name it.
func TestImportAccountData_TheFileOfASchedulesRuns(t *testing.T) {
	allowHosts(t, filesFrom)
	e, ctx := newFilesEnv(t), context.Background()
	f := filedFile()
	i := slices.IndexFunc(f.Tasks, func(t entity.AccountExportTask) bool { return t.ID == monFix })
	run := func(n int64, files ...entity.AccountExportFile) int64 {
		r := f.Tasks[i]
		r.ID, r.ParentID, r.Messages, r.Files = mfID(mon09, 400+n), monFix, nil, files
		r.CreatedAt = r.CreatedAt.Add(time.Duration(n) * time.Hour)
		f.Tasks = append(f.Tasks, r)
		return r.ID
	}
	first, second, own := run(1, linkedAt("t1", "a.png")), run(2, linkedAt("t1", "a.png")), run(3, linkedAt("o1", "own.png"))
	n, err := e.bring(ctx, impUser, 1, f)
	if err != nil {
		t.Fatal(err)
	}
	var follow int64
	e.db.Model(&model.AccountImportFile{}).Where("follows_task_id = ? AND task_id IN ?", monFix, []int64{first, second}).Count(&follow)
	if n.Files.Fetch != 8 || follow != 2 {
		t.Fatalf("%d files, of which %d follow: %+v", n.Files.Fetch, follow, n.Files)
	}
	add := func(task int64) {
		t.Helper()
		var m model.AccountImportFile
		if err := e.db.Where("task_id = ? AND message_id = 0", task).Take(&m).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.c.AddImportedFile(ctx, mapper.FromAccountImportFileModelToEntity(m), []byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	add(monFix)
	add(own)
	named := map[string]bool{}
	for _, id := range []int64{monFix, first, second} {
		var task model.Task
		if err := e.db.Take(&task, id).Error; err != nil {
			t.Fatal(err)
		}
		atts := attachmentsOf(t, task.Attachments)
		if len(atts) != 1 {
			t.Fatalf("%d has %+v", id, atts)
		}
		named[atts[0].ID] = true
		data, err := storage.LoadAttachment(e.c.storage, impUser, task.WorkspaceID, storage.AttachmentRef{TaskID: id, ParentID: task.ParentID, ID: atts[0].ID, Link: atts[0].URL})
		if err != nil || string(data) != "data" {
			t.Errorf("%d reads %q, %v", id, data, err)
		}
	}
	var size, waiting int64
	e.db.Model(&model.AccountImportFile{}).Where("source_id = 't1'").Select("SUM(size)").Scan(&size)
	e.db.Model(&model.AccountImportFile{}).Where("status = ? AND source_id IN ('t1', 'o1')", model.AccountImportFileWaiting).Count(&waiting)
	if len(named) != 1 || size != 4 || waiting != 0 {
		t.Errorf("%d files of %d bytes for one, %d still waiting", len(named), size, waiting)
	}
}

func TestDecodedSize(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 57, 58, 200} {
		data := base64.StdEncoding.EncodeToString(make([]byte, n))
		wrapped := data
		for at := 76; at < len(wrapped); at += 78 {
			wrapped = wrapped[:at] + "\r\n" + wrapped[at:]
		}
		for _, d := range []string{data, wrapped, wrapped + "\n"} {
			if got := decodedSize(d); got != int64(n) {
				t.Errorf("%d bytes are %d in %q", n, got, d)
			}
		}
	}
}

func TestFileName(t *testing.T) {
	for name, want := range map[string]string{"": "file", "\n": "file", "a/b\\c": "a_b_c", strings.Repeat("é", 200): strings.Repeat("é", 127)} {
		if got := fileName(name); got != want {
			t.Errorf("%q is called %q", name, got)
		}
	}
	if fileType(strings.Repeat("a", 256)) != "" || fileType(" text/plain ") != "text/plain" {
		t.Error("a type is kept as it came")
	}
}

// failingStore stores nothing.
type failingStore struct{ storage.Service }

func (failingStore) Save(string, string) error { return errors.New("the disk is full") }

func TestAddImportedFile_WhereItCannotBeAdded(t *testing.T) {
	allowHosts(t, filesFrom)
	e, ctx := newFilesEnv(t), context.Background()
	if _, err := e.bring(ctx, impUser, 1, filedFile()); err != nil {
		t.Fatal(err)
	}
	waits := waitingFiles(t, e)
	add := func(id string) error {
		return e.c.AddImportedFile(ctx, mapper.FromAccountImportFileModelToEntity(waits[id]), []byte("x"))
	}
	files, docs := e.c.storage, e.c.panoStorage
	e.c.storage, e.c.panoStorage = failingStore{files}, failingStore{docs}
	for _, id := range []string{"t1", "d1"} {
		if err := add(id); err == nil || !strings.Contains(err.Error(), "the disk is full") {
			t.Errorf("%s with a full disk: %v", id, err)
		}
	}
	e.c.storage, e.c.panoStorage = files, docs
	// What was stored is deleted unless its row is written.
	var left int64
	if e.db.Model(&model.DeletedFile{}).Count(&left); left != 2 {
		t.Errorf("%d files are to be deleted, want 2", left)
	}

	taken := waits["m1"]
	taken.Attempts = 9
	if err := e.c.AddImportedFile(ctx, mapper.FromAccountImportFileModelToEntity(taken), nil); !errors.Is(err, base.ErrImportFileTaken) {
		t.Errorf("under another claim: %v", err)
	}
	if err := e.db.Create(&model.PanoFile{ID: 1, DocID: monDoc, Filename: "c.png", Linked: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := add("d1"); !errors.Is(err, base.ErrImportFileHere) {
		t.Errorf("a second file by the name a link has: %v", err)
	}
	if err := e.db.Where("id = ?", waits["m2"].MessageID).Delete(&model.Message{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := add("m2"); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("of a message that is gone: %v", err)
	}
	if err := errors.Join(e.db.Where("id = ?", monFix).Delete(&model.Task{}).Error, e.db.Where("id = ?", monDoc).Delete(&model.PanoDoc{}).Error); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t1", "d2"} {
		if err := add(id); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("%s of what is gone: %v", id, err)
		}
	}
}

func TestImportedFileMaxBytes(t *testing.T) {
	doc := entity.AccountImportFile{AccountImportFileKey: entity.AccountImportFileKey{DocID: 1}}
	if ImportedFileMaxBytes(doc) != PanoMaxFileBytes || ImportedFileMaxBytes(entity.AccountImportFile{}) != int64(entity.AttachmentMaxBytes()) {
		t.Error("the wrong limit")
	}
}
