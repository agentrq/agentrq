// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// exportID is an id as the API writes it, or "" for none.
func exportID(id int64) string {
	if id == 0 {
		return ""
	}
	return monoflake.ID(id).String()
}

// AccountExportWriter writes an export's file as its parts come, and keeps
// none of them.
type AccountExportWriter struct {
	w io.Writer
	// size is how much was written.
	size int
	// field is the one of exportFields being written, -1 before the first, and
	// some whether it has a value already.
	field int
	some  bool
	buf   bytes.Buffer
}

// exportFields are the file's fields after its head, in their order; sections
// alone is an object.
var exportFields = []string{"presets", "workspaces", "memories", "panoDocs", "events", "triggers", "workflows", "workflowSteps", "skillFiles", "skills", "skillWorkspaces", "tasks", "taskBlockers", "panoDocTasks", "mergedWorkspaces", exportSections}

const exportSections = "sections"

// ErrExportOrder is a part of an export that came after one it goes before.
const ErrExportOrder importErr = "a part of the export came out of its order"

// NewAccountExportWriter returns one that writes to w.
func NewAccountExportWriter(w io.Writer) *AccountExportWriter {
	return &AccountExportWriter{w: w, field: -1}
}

// Size is how many bytes were written.
func (x *AccountExportWriter) Size() int { return x.size }

func (x *AccountExportWriter) put(b []byte) error {
	n, err := x.w.Write(b)
	x.size += n
	return err
}

// Write adds part to the file. The first is its head; of the others, none may
// have what goes before what is written already.
func (x *AccountExportWriter) Write(part *entity.AccountExport) error {
	if x.size == 0 {
		head, _ := json.Marshal(view.AccountExportHead{ // no value of it can fail
			Kind:    addon.AccountFileKind,
			Version: part.Version, ExportedAt: part.ExportedAt, OrganizationName: part.OrganizationName,
			Profile:  view.AccountExportProfile{ID: exportID(part.Profile.ID), Email: part.Profile.Email, Name: part.Profile.Name},
			Settings: accountSettingsView(part.Settings),
		})
		if err := x.put(head[:len(head)-1]); err != nil {
			return err
		}
	}
	v := fromAccountExportEntityToView(part)
	for i, write := range []func(int) error{
		values(x, v.Presets), values(x, v.Workspaces), values(x, v.Memories), values(x, v.PanoDocs),
		values(x, v.Events), values(x, v.Triggers), values(x, v.Workflows), values(x, v.WorkflowSteps),
		values(x, v.SkillFiles), values(x, v.Skills), values(x, v.SkillWorkspaces), values(x, v.Tasks), values(x, v.TaskBlockers), values(x, v.PanoDocTasks), values(x, v.MergedWorkspaces), x.sections(part.Sections),
	} {
		if err := write(i); err != nil {
			return err
		}
	}
	return nil
}

// Close ends the file, with the fields nothing came for empty.
func (x *AccountExportWriter) Close() error {
	if err := x.open(len(exportFields) - 1); err != nil {
		return err
	}
	return x.put([]byte("}}"))
}

// open goes on to the field i, ending those before it.
func (x *AccountExportWriter) open(i int) error {
	if i < x.field {
		return ErrExportOrder
	}
	for x.field < i {
		if x.field >= 0 {
			if err := x.put([]byte("]")); err != nil {
				return err
			}
		}
		x.field++
		x.some = false
		begin := "["
		if exportFields[x.field] == exportSections {
			begin = "{"
		}
		if err := x.put([]byte(`,"` + exportFields[x.field] + `":` + begin)); err != nil {
			return err
		}
	}
	return nil
}

// values writes each of vs to the field it is given.
func values[V any](x *AccountExportWriter, vs []V) func(field int) error {
	return func(field int) error {
		for _, v := range vs {
			x.buf.Reset()
			if err := x.next(field); err != nil {
				return err
			}
			// Into memory, texts, numbers and layouts read as JSON: it cannot fail.
			_ = json.NewEncoder(&x.buf).Encode(v)
			if err := x.put(bytes.TrimRight(x.buf.Bytes(), "\n")); err != nil {
				return err
			}
		}
		return nil
	}
}

// next opens the field for one more value.
func (x *AccountExportWriter) next(field int) error {
	if err := x.open(field); err != nil {
		return err
	}
	if x.some {
		return x.put([]byte(","))
	}
	x.some = true
	return nil
}

// sections writes the add-ons' as they are: one encoded again would be held
// three times.
func (x *AccountExportWriter) sections(sections map[string]entity.AccountExportSection) func(field int) error {
	return func(field int) error {
		for _, name := range slices.Sorted(maps.Keys(sections)) {
			if err := x.next(field); err != nil {
				return err
			}
			key, _ := json.Marshal(name)
			s := sections[name]
			for _, b := range [][]byte{key, fmt.Appendf(nil, `:{"version":%d,"data":`, s.Version), s.Data, []byte("}")} {
				if err := x.put(b); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// fromAccountExportEntityToView is what a part has of the file's lists.
func fromAccountExportEntityToView(rs *entity.AccountExport) view.AccountExport {
	out := view.AccountExport{
		Presets:    make([]view.AccountExportPreset, len(rs.Presets)),
		Workspaces: make([]view.AccountExportWorkspace, len(rs.Workspaces)),
		Memories:   make([]view.AccountExportMemory, len(rs.Memories)),
		PanoDocs:   make([]view.AccountExportListedDoc, len(rs.PanoDocs)),
		Tasks:      make([]view.AccountExportListedTask, len(rs.Tasks)),
	}
	for i, p := range rs.Presets {
		out.Presets[i] = view.AccountExportPreset{WorkspaceID: exportID(p.WorkspaceID), Name: p.Name, Body: p.Body, CreatedAt: p.CreatedAt}
	}
	for i, w := range rs.Workspaces {
		out.Workspaces[i] = view.AccountExportWorkspace{
			ID: exportID(w.ID), Name: w.Name, Description: w.Description, Icon: w.Icon,
			WorkingDirectory: w.WorkingDirectory, SelfLearningLoopNote: w.SelfLearningLoopNote,
			ForkOfID: exportID(w.ForkOfID), CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt,
			Notifications: (*view.AccountExportNotifications)(w.Notifications), ClearContextDefault: w.ClearContextDefault, InputSendDelaySeconds: w.InputSendDelaySeconds,
			AllowAllCommands: w.AllowAllCommands, AllowedTools: w.AllowedTools,
		}
	}
	exportEventsView(&out, rs)
	exportSkillsView(&out, rs)
	exportLinksView(&out, rs)
	for i, m := range rs.Memories {
		out.Memories[i] = view.AccountExportMemory{WorkspaceID: exportID(m.WorkspaceID), Name: m.Name, Content: m.Content, UpdatedAt: m.UpdatedAt}
	}
	for i, d := range rs.PanoDocs {
		out.PanoDocs[i] = view.AccountExportListedDoc{
			AccountExportPanoDoc: view.AccountExportPanoDoc{ID: exportID(d.ID), Title: d.Title, Markdown: d.Markdown, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, Color: d.Color, TTLDays: d.TTLDays},
			Files:                exportFilesView(d.Files),
		}
	}
	for i, t := range rs.Tasks {
		msgs := make([]view.AccountExportListedMessage, len(t.Messages))
		for j, m := range t.Messages {
			msgs[j] = view.AccountExportListedMessage{
				AccountExportMessage: view.AccountExportMessage{Sender: m.Sender, PersonName: m.PersonName, Text: m.Text, CreatedAt: m.CreatedAt},
				Attachments:          exportFilesView(m.Files),
			}
		}
		out.Tasks[i] = view.AccountExportListedTask{Messages: msgs, Attachments: exportFilesView(t.Files), AccountExportTask: view.AccountExportTask{
			ID: exportID(t.ID), WorkspaceID: exportID(t.WorkspaceID), ParentID: exportID(t.ParentID),
			Title: t.Title, Body: t.Body, Status: t.Status, CreatedBy: t.CreatedBy, CreatedByName: t.CreatedByName, Assignee: t.Assignee,
			CronSchedule: t.CronSchedule, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
			CompletionTriggerType: t.CompletionTriggerType, EventID: exportID(t.EventID), WorkflowID: exportID(t.WorkflowID), WorkflowDepth: t.WorkflowDepth, FromEventID: exportID(t.FromEventID),
		}}
	}
	return out
}

func exportFilesView(files []entity.AccountExportFile) []view.AccountExportFile {
	out := make([]view.AccountExportFile, len(files))
	for i, f := range files {
		out[i] = view.AccountExportFile(f)
	}
	return out
}
