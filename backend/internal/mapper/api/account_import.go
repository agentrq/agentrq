// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"github.com/gofiber/fiber/v3"
	"io"
	"strconv"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// FromHTTPRequestToAccountImportUploadRequestEntity says whether the person
// approved the file they upload. The file is its handler's to give.
func FromHTTPRequestToAccountImportUploadRequestEntity(c fiber.Ctx) *entity.AccountImportUpload {
	return &entity.AccountImportUpload{Kind: addon.AccountFileKind, Confirm: c.Query("confirm") == "true", Approved: c.Query("approval")}
}

// FromHTTPRequestToAccountImportTextAt is the text of a checked file asked for,
// by its place in agentTexts, -1 for one that is none; ok is false when the
// file is sent for another reason.
func FromHTTPRequestToAccountImportTextAt(c fiber.Ctx) (at int, ok bool) {
	q := c.Query("text")
	if q == "" {
		return 0, false
	}
	at, err := strconv.Atoi(q)
	if err != nil {
		return -1, true
	}
	return at, true
}

// FromAccountImportTextToHTTPResponse is one text of a checked file.
func FromAccountImportTextToHTTPResponse(text string) []byte {
	b, _ := json.Marshal(view.AccountImportTextResponse{Text: text})
	return b
}

// FromAccountImportJobEntityToHTTPResponse is an account's import, nil for
// none.
func FromAccountImportJobEntityToHTTPResponse(j *entity.AccountImportJob) []byte {
	out := view.AccountImportResponse{MaxBytes: entity.AccountImportMaxUpload()}
	if j != nil {
		v := view.AccountImport{Status: fromAccountImportStatusEntityToView(j.Status), FinishedAt: j.FinishedAt, Reasons: append([]string{}, j.Reasons...), Notes: append([]string{}, j.Notes...), Approval: j.Imported.Approval, AddOnNotes: fromDataNotesToViews(j.Imported.Notes)}
		if j.ID != 0 {
			v.ID, v.CreatedAt = monoflake.ID(j.ID).String(), &j.CreatedAt
		}
		if j.Status == entity.AccountImportChecked || j.Status == entity.AccountImportDone {
			v.Counts = fromAccountImportedEntityToView(j.Imported)
		}
		if j.Status == entity.AccountImportDone || j.FilesNow.Waiting > 0 {
			v.Files = fromAccountImportFilesNowEntityToView(j.FilesNow)
		}
		out.Import = &v
	}
	b, _ := json.Marshal(out)
	return b
}

// fromAccountImportStatusEntityToView names a status as the API does: these
// words never change.
func fromAccountImportStatusEntityToView(s entity.AccountImportStatus) string {
	switch s {
	case entity.AccountImportChecked:
		return "checked"
	case entity.AccountImportQueued:
		return "queued"
	case entity.AccountImportRunning:
		return "running"
	case entity.AccountImportDone:
		return "done"
	}
	return "failed"
}

func fromAccountImportedEntityToView(n entity.AccountImported) *view.AccountImportCounts {
	out := &view.AccountImportCounts{
		Workspaces: n.Workspaces, Tasks: n.Tasks, Messages: n.Messages, Memories: n.Memories,
		Presets: n.Presets, PanoDocs: n.PanoDocs, Settings: n.Settings, Unchanged: n.Unchanged, HeldBack: n.HeldBack(),
		Events: n.Events, Triggers: n.Triggers, Workflows: n.Workflows, Skills: n.Skills, ActiveTriggers: append([]string{}, n.ActiveTriggers...),
		AddOns: make([]view.AccountImportAddOnCount, len(n.AddOns)), Schedules: append([]string{}, n.Schedules...), Skipped: append([]string{}, n.Skipped...),
		ActiveSteps:        append([]string{}, n.ActiveSteps...),
		ActiveTriggerTexts: append([]string{}, n.ActiveTriggerTexts...), ActiveStepTexts: append([]string{}, n.ActiveStepTexts...), ScheduleTexts: append([]string{}, n.ScheduleTexts...), ScheduleTimes: append([]string{}, n.ScheduleTimes...),
		CompletedTasks: append([]string{}, n.CompletedTasks...), CompletedTaskTexts: append([]string{}, n.CompletedTaskTexts...), CompletedWorkspaces: append([]string{}, n.CompletedWorkspaces...),
	}
	out.Files = fromAccountImportFilesEntityToView(n.Files)
	out.Shown = make([]view.AccountImportList, len(n.Shown))
	for i, l := range n.Shown {
		out.Shown[i] = view.AccountImportList{Label: l.Label, Items: append([]string{}, l.Items...)}
	}
	out.AgentTexts = make([]view.AccountImportText, len(n.AgentTexts))
	for i, t := range n.AgentTexts {
		out.AgentTexts[i] = view.AccountImportText{Kind: string(t.Kind), Title: t.Title}
		if !t.Apart {
			out.AgentTexts[i].Text = &t.Text
		}
	}
	for i, a := range n.AddOns {
		out.AddOns[i] = view.AccountImportAddOnCount{Label: a.Label, Count: a.Count}
	}
	return out
}

// importID is s as an id: 0 for "", and -1 for one the server could not
// have written, which the controller refuses.
func importID(s string) int64 {
	if s == "" {
		return 0
	}
	id := monoflake.IDFromBase62(s).Int64()
	if id > 0 && monoflake.ID(id).String() == s {
		return id
	}
	return -1
}

// FromAccountImportFileToEntity reads file, an account's data export as
// FromAccountExportResponseEntityToHTTPResponse writes it, a record at a time,
// so little more than what it holds is ever in memory. It keeps the file's ids
// as numbers to tell its rows apart (-1 for one that is not an id). It is nil
// when the file is not JSON of that shape, or one record of it is over
// entity.AccountImportMaxRecordBytes; past entity.AccountImportMaxRecords or
// AccountImportMaxMessages it stops one after, for the controller to refuse. The names of people in the
// file are not read: nothing here may be taken for theirs.
func FromAccountImportFileToEntity(file io.Reader) *entity.AccountExport {
	in := &importFile{}
	in.read(file)
	out := &entity.AccountExport{Settings: entity.AccountSettings{}, Sections: map[string]entity.AccountExportSection{}}
	err := in.object(func(key string) error { return in.field(key, out) })
	out.MoreFiles = in.moreFiles
	if errors.Is(err, errEnoughRecords) || errors.Is(err, errOtherKind) {
		return out
	}
	if err != nil {
		return nil
	}
	if _, err := in.dec.Token(); !errors.Is(err, io.EOF) {
		return nil
	}
	return out
}

type importErr string

func (e importErr) Error() string { return string(e) }

const (
	errImportShape   importErr = "not JSON of an export's shape"
	errRecordTooLong importErr = "a record of the file is too long"
	errOtherKind     importErr = "a file of another kind"
	errEnoughRecords importErr = "the file holds more records than an import takes"
)

// boundedReader reads r until left is used up.
type boundedReader struct {
	r    io.Reader
	left int
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errRecordTooLong
	}
	n, err := b.r.Read(p[:min(len(p), b.left)])
	b.left -= n
	return n, err
}

// importFile is a file being read.
type importFile struct {
	bounded boundedReader
	dec     *json.Decoder
	// records, messages and links count what was read.
	records, messages, links int
	// files are the files listed, and moreFiles those past what an import
	// takes.
	files, moreFiles int
}

// read goes on with r.
func (f *importFile) read(r io.Reader) {
	f.bounded = boundedReader{r: r, left: entity.AccountImportMaxRecordBytes}
	f.dec = json.NewDecoder(&f.bounded)
}

// value reads the next value into v.
func (f *importFile) value(v any) error {
	err := f.dec.Decode(v)
	f.bounded.left = entity.AccountImportMaxRecordBytes
	return err
}

// counted adds one to n, the file's records or messages, of which it may hold
// most.
func counted(n *int, most int) error {
	if *n++; *n > most {
		return errEnoughRecords
	}
	return nil
}

// opens reads the start of an object or array, open; false is a null.
func (f *importFile) opens(open json.Delim) (bool, error) {
	t, err := f.dec.Token()
	switch {
	case err != nil:
		return false, err
	case t == nil:
		return false, nil
	case t != open:
		return false, errImportShape
	}
	return true, nil
}

// object reads the next value, an object, with field for each of its keys,
// which reads that key's value.
func (f *importFile) object(field func(key string) error) error {
	some, err := f.opens('{')
	if err != nil || !some {
		return err
	}
	for f.dec.More() {
		key, err := f.dec.Token()
		if err != nil {
			return err
		}
		// Within an object, a key is a string.
		if err := field(key.(string)); err != nil {
			return err
		}
	}
	_, err = f.dec.Token()
	return err
}

// array reads the next value, an array of records, with item for each.
func (f *importFile) array(item func() error) error {
	return f.items(&f.records, entity.AccountImportMaxRecords, item)
}

// items is array for records counted in n, up to most.
func (f *importFile) items(n *int, most int, item func() error) error {
	some, err := f.opens('[')
	if err != nil || !some {
		return err
	}
	for f.dec.More() {
		if err := item(); err != nil {
			return err
		}
		if err := counted(n, most); err != nil {
			return err
		}
	}
	_, err = f.dec.Token()
	return err
}

// skip reads past the next value.
func (f *importFile) skip() error {
	var v json.RawMessage
	return f.value(&v)
}

// field reads the value of key, one of the file's own, into out.
func (f *importFile) field(key string, out *entity.AccountExport) error {
	switch key {
	case "kind":
		if err := f.value(&out.Kind); err != nil || out.Kind == addon.AccountFileKind {
			return err
		}
		return errOtherKind
	case "version":
		return f.value(&out.Version)
	case "exportedAt":
		return f.value(&out.ExportedAt)
	case "settings":
		var v view.AccountSettings
		if err := f.value(&v); err != nil {
			return err
		}
		if v.Display.TimeFormat != "" {
			out.Settings[entity.SettingsDisplay] = map[string]string{entity.SettingTimeFormat: v.Display.TimeFormat}
		}
		return nil
	case "workspaces":
		return f.array(func() error {
			var w view.AccountExportWorkspace
			if err := f.value(&w); err != nil {
				return err
			}
			out.Workspaces = append(out.Workspaces, entity.AccountExportWorkspace{
				ID: importID(w.ID), Name: w.Name, Description: w.Description, Icon: w.Icon,
				WorkingDirectory: w.WorkingDirectory, SelfLearningLoopNote: w.SelfLearningLoopNote,
				ForkOfID: importID(w.ForkOfID), CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt,
				Notifications: (*entity.AccountExportNotifications)(w.Notifications), ClearContextDefault: w.ClearContextDefault, InputSendDelaySeconds: w.InputSendDelaySeconds,
				AllowAllCommands: w.AllowAllCommands, AllowedTools: w.AllowedTools,
			})
			return nil
		})
	case "presets":
		return f.array(func() error {
			var p view.AccountExportPreset
			if err := f.value(&p); err != nil {
				return err
			}
			out.Presets = append(out.Presets, entity.AccountExportPreset{WorkspaceID: importID(p.WorkspaceID), Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt})
			return nil
		})
	case "memories":
		return f.array(func() error {
			var m view.AccountExportMemory
			if err := f.value(&m); err != nil {
				return err
			}
			out.Memories = append(out.Memories, entity.AccountExportMemory{WorkspaceID: importID(m.WorkspaceID), Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt})
			return nil
		})
	case "panoDocs":
		return f.array(func() error {
			var d struct {
				view.AccountExportPanoDoc
				Files fileList `json:"files"`
			}
			if err := f.value(&d); err != nil {
				return err
			}
			out.PanoDocs = append(out.PanoDocs, entity.AccountExportPanoDoc{ID: importID(d.ID), Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, Color: d.Color, TTLDays: d.TTLDays, Files: f.keep(d.Files)})
			return nil
		})
	case "tasks":
		return f.array(func() error {
			t, err := f.task()
			out.Tasks = append(out.Tasks, t)
			return err
		})
	case "sections":
		return f.sections(out.Sections)
	}
	if known, err := f.eventField(key, out); known {
		return err
	}
	if known, err := f.skillField(key, out); known {
		return err
	}
	if known, err := f.linkField(key, out); known {
		return err
	}
	return f.skip()
}

// task reads a task, its messages one by one.
func (f *importFile) task() (entity.AccountExportTask, error) {
	var t entity.AccountExportTask
	var id, workspaceID, parentID, eventID, workflowID, fromEventID string
	fields := map[string]any{
		"id": &id, "workspaceId": &workspaceID, "parentId": &parentID,
		"title": &t.Title, "body": &t.Body, "status": &t.Status, "createdBy": &t.CreatedBy, "assignee": &t.Assignee,
		"cronSchedule": &t.CronSchedule, "createdAt": &t.CreatedAt, "updatedAt": &t.UpdatedAt,
		"completionTriggerType": &t.CompletionTriggerType, "eventId": &eventID, "workflowId": &workflowID, "workflowDepth": &t.WorkflowDepth, "fromEventId": &fromEventID,
	}
	err := f.object(func(key string) error {
		if v, ok := fields[key]; ok {
			return f.value(v)
		}
		if key == "attachments" {
			var files fileList
			err := f.value(&files)
			t.Files = f.keep(files)
			return err
		}
		if key != "messages" {
			return f.skip()
		}
		return f.items(&f.messages, entity.AccountImportMaxMessages, func() error {
			var m struct {
				view.AccountExportMessage
				Attachments fileList `json:"attachments"`
			}
			if err := f.value(&m); err != nil {
				return err
			}
			t.Messages = append(t.Messages, entity.AccountExportMessage{Sender: m.Sender, Text: m.Text, CreatedAt: m.CreatedAt, Files: f.keep(m.Attachments)})
			return nil
		})
	})
	t.ID, t.WorkspaceID, t.ParentID = importID(id), importID(workspaceID), importID(parentID)
	t.EventID, t.WorkflowID, t.FromEventID = importID(eventID), importID(workflowID), importID(fromEventID)
	return t, err
}
