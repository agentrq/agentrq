// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// MemoryRule is the rule a memory's name and content are held to, the
// memory tool's: it answers the name as it is stored, or why the memory
// cannot be. Set once at startup, before anything is served.
var MemoryRule func(name, content string) (string, error)

const (
	// workspaceNameMaxChars and taskTitleMaxChars are their columns'.
	workspaceNameMaxChars = 128
	taskTitleMaxChars     = 255
)

// AccountImportController brings an account's data export into an account.
type AccountImportController interface {
	CheckAccountImport(ctx context.Context, userID int64, file *entity.AccountExport) (entity.AccountImported, error)
	ImportAccountData(ctx context.Context, userID int64, file *entity.AccountExport) (entity.AccountImported, error)
}

// CheckAccountImport holds file to every rule ImportAccountData does, as
// the account is now, and writes nothing: what it would bring in, or an
// *entity.AccountImportRefused naming every problem. A file that could not
// be read is nil. ErrNotFound when there is no such account.
func (c *controller) CheckAccountImport(ctx context.Context, userID int64, file *entity.AccountExport) (entity.AccountImported, error) {
	state, err := c.repository.AccountImportState(ctx, userID)
	if err != nil {
		return entity.AccountImported{}, err
	}
	_, n, err := c.planAccountImport(userID, file, state, time.Now().UTC())
	return n, err
}

// ImportAccountData brings file into the account in one transaction, checked
// again inside it, so nothing is written unless all of it is. Every row is
// new, with an id of this server's, and the account's. The file's
// supervisor workspace merges into the account's: a memory or preset there,
// or an account preset, by a name the account already uses for another, or a
// setting the account set otherwise, refuses the import. Tasks that were
// still open come in blocked, so no agent takes old work up by itself;
// scheduled tasks keep their schedule, and run again from their next time.
// Each task's history starts at its status, as of when it last changed.
//
// Nothing is told of what it writes: no event, so no trigger, workflow,
// hook or add-on runs, and no agent is offered a task.
func (c *controller) ImportAccountData(ctx context.Context, userID int64, file *entity.AccountExport) (entity.AccountImported, error) {
	var n entity.AccountImported
	err := c.repository.ImportAccount(ctx, userID, func(state base.AccountImportState) (base.AccountImportRows, error) {
		var rows base.AccountImportRows
		var err error
		rows, n, err = c.planAccountImport(userID, file, state, time.Now().UTC())
		return rows, err
	})
	if err != nil {
		return entity.AccountImported{}, err
	}
	auditedFor(ctx, audit.AccountImport, userID).
		Int("workspaces", n.Workspaces).Int("tasks", n.Tasks).Int("messages", n.Messages).Int("memories", n.Memories).
		Int("presets", n.Presets).Int("pano_docs", n.PanoDocs).Int("settings", n.Settings).
		Msg("account data imported")
	// The supervisor's memories may be synced to a repository.
	c.GitSyncChanged(ctx, userID)
	return n, nil
}

// accountImport is one import being planned: the rows it makes, and every
// problem it found.
type accountImport struct {
	c     *controller
	uid   int64
	now   time.Time
	state base.AccountImportState
	rows  base.AccountImportRows
	n     entity.AccountImported

	problems []string
	dropped  int

	// workspaces are the file's by its id; newIDs what each comes in as,
	// the account's supervisor for the file's.
	workspaces map[int64]entity.AccountExportWorkspace
	newIDs     map[int64]int64
	// merged is the file's supervisor workspace when it merges into the
	// account's; 0 when none does.
	merged int64
}

// refuse adds a problem, up to entity.AccountImportMaxProblems.
func (a *accountImport) refuse(format string, args ...any) {
	if len(a.problems) == entity.AccountImportMaxProblems {
		a.dropped++
		return
	}
	a.problems = append(a.problems, fmt.Sprintf(format, args...))
}

// planAccountImport makes the rows file brings into the account, as state
// says it is, or refuses it with every problem it has.
func (c *controller) planAccountImport(uid int64, file *entity.AccountExport, state base.AccountImportState, now time.Time) (base.AccountImportRows, entity.AccountImported, error) {
	a := &accountImport{c: c, uid: uid, now: now, state: state}
	switch {
	case file == nil || file.Version == 0:
		a.refuse("it is not an AgentRQ data export")
	case file.Version != entity.AccountExportVersion:
		a.refuse("it is a version %d export; this server reads version %d", file.Version, entity.AccountExportVersion)
	case !a.checkIDs(file):
		// Rows cannot be told apart, or wired together, by ids that are not.
	default:
		a.planWorkspaces(file.Workspaces)
		a.planPresets(file.Presets)
		a.planMemories(file.Memories)
		a.planPanoDocs(file.PanoDocs)
		a.planTasks(file.Tasks)
		a.planSettings(file.Settings)
	}
	if len(a.problems) > 0 {
		if a.dropped > 0 {
			a.problems = append(a.problems, fmt.Sprintf("and %d more problems", a.dropped))
		}
		return base.AccountImportRows{}, entity.AccountImported{}, &entity.AccountImportRefused{Problems: a.problems, Dropped: a.dropped}
	}
	a.n.Workspaces = len(a.rows.Workspaces)
	a.n.Tasks = len(a.rows.Tasks)
	a.n.Messages = len(a.rows.Messages)
	a.n.Memories = len(a.rows.Memories)
	a.n.Presets = len(a.rows.Presets)
	a.n.PanoDocs = len(a.rows.PanoDocs)
	return a.rows, a.n, nil
}

// checkIDs refuses every id of the file that is not one, as its reader marks
// them (negative), and answers whether there were none.
func (a *accountImport) checkIDs(file *entity.AccountExport) bool {
	bad := func(what string, ids ...int64) {
		if slices.ContainsFunc(ids, func(id int64) bool { return id < 0 }) {
			a.refuse("%s has an id that is not one", what)
		}
	}
	for _, w := range file.Workspaces {
		bad(fmt.Sprintf("workspace %q", w.Name), w.ID, w.ForkOfID)
	}
	for _, p := range file.Presets {
		bad(fmt.Sprintf("preset %q", p.Name), p.WorkspaceID)
	}
	for _, m := range file.Memories {
		bad(fmt.Sprintf("memory %q", m.Name), m.WorkspaceID)
	}
	for _, d := range file.PanoDocs {
		bad(fmt.Sprintf("Pano doc %q", d.Title), d.ID)
	}
	for _, t := range file.Tasks {
		bad(fmt.Sprintf("task %q", t.Title), t.ID, t.WorkspaceID, t.ParentID)
	}
	return len(a.problems) == 0
}

// at is t, or now when the file left it out.
func (a *accountImport) at(t time.Time) time.Time {
	if t.IsZero() {
		return a.now
	}
	return t
}

// hasNUL is whether any of s holds a NUL, which Postgres refuses in text.
func hasNUL(s ...string) bool {
	return slices.ContainsFunc(s, func(v string) bool { return strings.ContainsRune(v, 0) })
}

// isSupervisor is whether w is an account's supervisor workspace.
func isSupervisor(w entity.AccountExportWorkspace) bool {
	return w.Name == supervisorWorkspaceName && w.ForkOfID == 0 && w.ArchivedAt == nil
}

// planWorkspaces gives every workspace of the file its id here, then makes
// the rows of those that come in new.
func (a *accountImport) planWorkspaces(workspaces []entity.AccountExportWorkspace) {
	a.workspaces = make(map[int64]entity.AccountExportWorkspace, len(workspaces))
	a.newIDs = make(map[int64]int64, len(workspaces))
	supervisors := 0
	for i, w := range workspaces {
		switch {
		case w.ID == 0:
			a.refuse("workspace %d of the file has no id", i+1)
			continue
		case a.workspaces[w.ID].ID != 0:
			a.refuse("workspace %q appears twice", w.Name)
			continue
		}
		a.workspaces[w.ID] = w
		if isSupervisor(w) {
			supervisors++
			if a.state.Supervisor.ID != 0 {
				a.merged = w.ID
				a.newIDs[w.ID] = a.state.Supervisor.ID
				continue
			}
		}
		a.newIDs[w.ID] = a.c.idgen.NextID()
	}
	if supervisors > 1 {
		a.refuse("it has %d workspaces named supervisor that are not archived; rename or archive all but one, and export again", supervisors)
	}
	// Parents first: a fork takes its settings from its parent's row.
	planned := map[int64]model.Workspace{}
	for _, forks := range []bool{false, true} {
		for _, w := range workspaces {
			// A duplicate is refused above, so its row is never written.
			if w.ID == 0 || w.ID == a.merged || (w.ForkOfID != 0) != forks {
				continue
			}
			if m, ok := a.planWorkspace(w, planned); ok {
				planned[w.ID] = m
			}
		}
	}
}

// planWorkspace makes the row of a workspace that comes in new; a fork's,
// once its parent's is in planned. ok is false, with the problem added, when
// it cannot come in.
func (a *accountImport) planWorkspace(w entity.AccountExportWorkspace, planned map[int64]model.Workspace) (m model.Workspace, ok bool) {
	label := fmt.Sprintf("workspace %q", w.Name)
	name := strings.TrimSpace(w.Name)
	switch {
	case name == "":
		a.refuse("a workspace has no name")
		return m, false
	case utf8.RuneCountInString(name) > workspaceNameMaxChars:
		a.refuse("%s: the name is longer than %d characters", label, workspaceNameMaxChars)
		return m, false
	case hasNUL(w.Name, w.Description, w.Icon, w.WorkingDirectory, w.SelfLearningLoopNote):
		a.refuse("%s holds a NUL character", label)
		return m, false
	}
	id := a.newIDs[w.ID]
	note := w.SelfLearningLoopNote
	var forkOf int64
	if w.ForkOfID != 0 {
		parent, known := a.workspaces[w.ForkOfID]
		switch {
		case !known:
			a.refuse("%s is a fork of a workspace the file does not have", label)
			return m, false
		case parent.ID == w.ID || parent.ForkOfID != 0:
			a.refuse("%s is a fork of a fork", label)
			return m, false
		case parent.Name == supervisorWorkspaceName:
			a.refuse("%s is a fork of the supervisor workspace", label)
			return m, false
		case w.ArchivedAt != nil:
			a.refuse("%s is an archived fork; a fork is never archived", label)
			return m, false
		case parent.ArchivedAt != nil:
			a.refuse("%s is a fork of an archived workspace; a workspace with forks is never archived", label)
			return m, false
		}
		row, made := planned[parent.ID]
		if !made {
			// Its parent's problem is already named.
			return m, false
		}
		forkOf = row.ID
		// A fork's settings are its parent's, always.
		note = row.SelfLearningLoopNote
	}
	dir, err := normalizeWorkingDirectory(w.WorkingDirectory)
	if err != nil {
		a.refuse("%s: %v", label, err)
		return m, false
	}
	// A folder of the server's own naming names the workspace by its id.
	if dir == "" || dir == DefaultWorkingDirectory(w.ID) {
		dir = DefaultWorkingDirectory(id)
	}
	m = model.Workspace{
		ID:                    id,
		CreatedAt:             a.at(w.CreatedAt),
		UpdatedAt:             a.now,
		UserID:                a.uid,
		Name:                  name,
		Description:           w.Description,
		ArchivedAt:            w.ArchivedAt,
		ClearContextDefault:   true,
		SelfLearningLoopNote:  note,
		InputSendDelaySeconds: defaultInputSendDelaySeconds,
		WorkingDirectory:      dir,
		ForkOfID:              forkOf,
	}
	// An icon that is not an image is left out, as a new workspace's is.
	if w.Icon != "" && a.c.image != nil {
		if icon, err := a.c.image.ResizeBase64(w.Icon, 32, 32); err == nil {
			m.Icon = icon
		}
	}
	a.rows.Workspaces = append(a.rows.Workspaces, m)
	return m, true
}

// keeper is the workspace a preset or memory of the file belongs to here,
// and whether it merges into what the account has: 0, the account's own, or
// the supervisor's. ok is false, with the problem added, when it can be none.
func (a *accountImport) keeper(what string, workspaceID int64) (id int64, merges, ok bool) {
	if workspaceID == 0 {
		return 0, true, true
	}
	w, found := a.workspaces[workspaceID]
	switch {
	case !found:
		a.refuse("%s belongs to a workspace the file does not have", what)
		return 0, false, false
	case w.ForkOfID != 0:
		// A fork keeps its parent's.
		a.refuse("%s belongs to a fork, %q", what, w.Name)
		return 0, false, false
	}
	return a.newIDs[workspaceID], workspaceID == a.merged, true
}

// where names a workspace of the account for a person.
func where(workspaceID int64) string {
	if workspaceID == 0 {
		return "your account"
	}
	return "your supervisor workspace"
}

// planPresets makes the presets' rows; a preset that merges may not take a
// name the account already gives another.
func (a *accountImport) planPresets(presets []entity.AccountExportPreset) {
	type key struct {
		workspace int64
		name      string
	}
	have := map[key]string{}
	counts := map[int64]int{}
	for _, p := range a.state.Presets {
		have[key{p.WorkspaceID, p.Name}] = p.Body
		counts[p.WorkspaceID]++
	}
	seen := map[key]bool{}
	full := map[int64]bool{}
	for _, p := range presets {
		what := fmt.Sprintf("preset %q", p.Name)
		ws, merges, ok := a.keeper(what, p.WorkspaceID)
		if !ok {
			continue
		}
		name, err := validPreset(p.Name, p.Body)
		if err != nil {
			a.refuse("%s: %v", what, err)
			continue
		}
		if hasNUL(p.Body) {
			a.refuse("%s holds a NUL character", what)
			continue
		}
		k := key{ws, name}
		if seen[k] {
			a.refuse("%s appears twice", what)
			continue
		}
		seen[k] = true
		if body, taken := have[k]; taken && merges {
			if body != p.Body {
				a.refuse("%s: %s already has a preset by that name", what, where(p.WorkspaceID))
			}
			continue
		}
		counts[ws]++
		if counts[ws] > MaxPresetsPerWorkspace && !full[ws] {
			full[ws] = true
			a.refuse("a workspace keeps up to %d presets; the file brings more", MaxPresetsPerWorkspace)
		}
		a.rows.Presets = append(a.rows.Presets, model.Preset{
			ID: a.c.idgen.NextID(), CreatedAt: a.at(p.CreatedAt), UserID: a.uid, WorkspaceID: ws, Name: name, Body: p.Body,
		})
	}
}

// planMemories makes the memories' rows; a memory that merges may not take
// a name the account already gives another.
func (a *accountImport) planMemories(memories []entity.AccountExportMemory) {
	type key struct {
		workspace int64
		name      string
	}
	have := map[key]string{}
	for _, m := range a.state.Memories {
		have[key{m.WorkspaceID, m.Name}] = m.Content
	}
	seen := map[key]bool{}
	for _, m := range memories {
		what := fmt.Sprintf("memory %q", m.Name)
		if m.WorkspaceID == 0 {
			// Every memory is a workspace's.
			a.refuse("%s belongs to no workspace", what)
			continue
		}
		ws, merges, ok := a.keeper(what, m.WorkspaceID)
		if !ok {
			continue
		}
		if MemoryRule == nil {
			a.refuse("%s: this server has no rule to check a memory by", what)
			continue
		}
		name, err := MemoryRule(m.Name, m.Content)
		if err != nil {
			a.refuse("%s: %v", what, err)
			continue
		}
		if hasNUL(m.Content) {
			a.refuse("%s holds a NUL character", what)
			continue
		}
		k := key{ws, name}
		if seen[k] {
			a.refuse("%s appears twice", what)
			continue
		}
		seen[k] = true
		if content, taken := have[k]; taken && merges {
			if content != m.Content {
				a.refuse("%s: %s already has a memory by that name", what, where(m.WorkspaceID))
			}
			continue
		}
		at := a.at(m.UpdatedAt)
		a.rows.Memories = append(a.rows.Memories, model.Memory{
			ID: a.c.idgen.NextID(), CreatedAt: at, UpdatedAt: at, UserID: a.uid, WorkspaceID: ws, Name: name, Content: m.Content, Version: 1,
		})
	}
}

// planPanoDocs makes the docs' rows, held to the rules a saved doc is, and
// living from now as a new doc does.
func (a *accountImport) planPanoDocs(docs []entity.AccountExportPanoDoc) {
	seen := map[int64]bool{}
	ttl := min(PanoDefaultTTLDays, PanoMaxTTLDays)
	for _, d := range docs {
		what := fmt.Sprintf("Pano doc %q", d.Title)
		title := strings.TrimSpace(d.Title)
		switch {
		case d.ID == 0:
			a.refuse("%s has no id", what)
			continue
		case seen[d.ID]:
			a.refuse("%s appears twice", what)
			continue
		case title == "":
			a.refuse("a Pano doc has no title")
			continue
		case utf8.RuneCountInString(title) > PanoMaxTitleChars:
			a.refuse("%s: the title is longer than %d characters", what, PanoMaxTitleChars)
			continue
		case strings.TrimSpace(d.Markdown) == "":
			a.refuse("%s has no markdown", what)
			continue
		case len(d.Markdown) > PanoMaxMarkdownBytes:
			a.refuse("%s: the markdown is %d bytes, over the %d byte limit", what, len(d.Markdown), PanoMaxMarkdownBytes)
			continue
		case !utf8.ValidString(d.Markdown) || hasNUL(d.Title, d.Markdown):
			a.refuse("%s holds characters a doc cannot", what)
			continue
		}
		seen[d.ID] = true
		done, total := panoChecklist(d.Markdown)
		a.rows.PanoDocs = append(a.rows.PanoDocs, model.PanoDoc{
			ID: a.c.idgen.NextID(), CreatedAt: a.at(d.CreatedAt), UpdatedAt: a.at(d.UpdatedAt), UserID: a.uid,
			Title: title, Excerpt: panoExcerpt(d.Markdown), Markdown: d.Markdown, SizeBytes: len(d.Markdown),
			TTLDays: ttl, ExpiresAt: a.now.AddDate(0, 0, ttl), ChecklistDone: done, ChecklistTotal: total, Version: 1,
		})
	}
}

// openTaskStatuses are those of work not yet done, which comes in blocked.
var openTaskStatuses = []string{"notstarted", "ongoing", "blocked"}

// planTasks makes the tasks' rows and their messages'. A subtask's parent
// is in the file, in the same workspace, and no task is its own ancestor.
func (a *accountImport) planTasks(tasks []entity.AccountExportTask) {
	byID := make(map[int64]entity.AccountExportTask, len(tasks))
	newIDs := make(map[int64]int64, len(tasks))
	for _, t := range tasks {
		if t.ID == 0 {
			a.refuse("task %q has no id", t.Title)
			continue
		}
		if _, dup := byID[t.ID]; dup {
			a.refuse("task %q appears twice", t.Title)
			continue
		}
		byID[t.ID] = t
		newIDs[t.ID] = a.c.idgen.NextID()
	}
	type run struct {
		parent int64
		at     time.Time
	}
	runs := map[run]bool{}
	for _, t := range tasks {
		// A duplicate is refused above, so its row is never written.
		if t.ID == 0 {
			continue
		}
		m, ok := a.planTask(t, byID)
		if !ok {
			continue
		}
		if t.ParentID != 0 {
			// The scheduler writes a run once per parent and minute.
			r := run{t.ParentID, m.CreatedAt}
			if runs[r] {
				a.refuse("task %q: its parent has another subtask created at the same moment", t.Title)
				continue
			}
			runs[r] = true
			m.ParentID = newIDs[t.ParentID]
		}
		m.ID = newIDs[t.ID]
		a.rows.Tasks = append(a.rows.Tasks, m)
		// Its history starts where the file leaves it, as of its last change.
		a.rows.Transitions = append(a.rows.Transitions, model.TaskStateTransition{
			UserID: a.uid, WorkspaceID: m.WorkspaceID, TaskID: m.ID,
			FromState: model.TaskStateNone, ToState: model.TaskStateFromStatus(m.Status), CreatedAt: m.UpdatedAt,
		})
		for _, msg := range t.Messages {
			if msg.Sender != "human" && msg.Sender != "agent" {
				a.refuse("task %q: a message's sender is %q, not human or agent", t.Title, msg.Sender)
				continue
			}
			if hasNUL(msg.Text) {
				a.refuse("task %q: a message holds a NUL character", t.Title)
				continue
			}
			a.rows.Messages = append(a.rows.Messages, model.Message{
				ID: a.c.idgen.NextID(), CreatedAt: a.at(msg.CreatedAt), TaskID: m.ID, UserID: a.uid, Sender: msg.Sender, Text: msg.Text,
			})
		}
	}
}

// planTask makes a task's row, all but its id and parent; ok is false, with
// the problem added, when it cannot come in.
func (a *accountImport) planTask(t entity.AccountExportTask, byID map[int64]entity.AccountExportTask) (model.Task, bool) {
	what := fmt.Sprintf("task %q", t.Title)
	if _, ok := a.workspaces[t.WorkspaceID]; !ok {
		a.refuse("%s belongs to a workspace the file does not have", what)
		return model.Task{}, false
	}
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = entity.UntitledTaskTitle
	}
	status := t.Status
	switch {
	case utf8.RuneCountInString(title) > taskTitleMaxChars:
		a.refuse("%s: the title is longer than %d characters", what, taskTitleMaxChars)
		return model.Task{}, false
	case hasNUL(t.Title, t.Body, t.CronSchedule):
		a.refuse("%s holds a NUL character", what)
		return model.Task{}, false
	case !isValidTaskStatus(status):
		a.refuse("%s: %q is not a task status", what, status)
		return model.Task{}, false
	case !validAssignee(t.CreatedBy) || !validAssignee(t.Assignee):
		a.refuse("%s: its creator and assignee are each human or agent", what)
		return model.Task{}, false
	}
	if status == "cron" {
		if t.CronSchedule == "" {
			a.refuse("%s is scheduled with no schedule", what)
			return model.Task{}, false
		}
		if err := schedule.ValidateCronSyntax(t.CronSchedule); err != nil {
			a.refuse("%s: %v", what, err)
			return model.Task{}, false
		}
	}
	if slices.Contains(openTaskStatuses, status) {
		status = "blocked"
	}
	if t.ParentID != 0 && !a.validParent(t, byID) {
		return model.Task{}, false
	}
	created := a.at(t.CreatedAt)
	return model.Task{
		CreatedAt:    created,
		UpdatedAt:    a.at(t.UpdatedAt),
		UserID:       a.uid,
		WorkspaceID:  a.newIDs[t.WorkspaceID],
		CreatedBy:    t.CreatedBy,
		Assignee:     t.Assignee,
		Status:       status,
		Title:        title,
		Body:         t.Body,
		CronSchedule: t.CronSchedule,
		SortOrder:    float64(created.UnixMilli()) / 1000.0,
	}, true
}

// validParent is whether t's parent is a task of the file in t's workspace,
// with no task its own ancestor; the problem is added when it is not.
func (a *accountImport) validParent(t entity.AccountExportTask, byID map[int64]entity.AccountExportTask) bool {
	what := fmt.Sprintf("task %q", t.Title)
	parent, ok := byID[t.ParentID]
	switch {
	case !ok:
		a.refuse("%s is a subtask of a task the file does not have", what)
		return false
	case parent.WorkspaceID != t.WorkspaceID:
		a.refuse("%s is a subtask of a task in another workspace", what)
		return false
	}
	seen := map[int64]bool{t.ID: true}
	for p := parent; p.ParentID != 0; p = byID[p.ParentID] {
		if seen[p.ID] {
			a.refuse("%s is its own ancestor", what)
			return false
		}
		seen[p.ID] = true
	}
	return true
}

// planSettings makes the settings' rows: each group the account keeps,
// with the file's values over the account's stored ones. A field the
// account set to another value refuses the import.
func (a *accountImport) planSettings(settings entity.AccountSettings) {
	for _, group := range sortedKeys(settings) {
		rules, ok := accountSettingGroups[group]
		if !ok {
			a.refuse("%q is not a group of account settings", group)
			continue
		}
		stored := storedFields(a.state.Settings, group)
		fields := maps.Clone(stored)
		changed := 0
		for _, field := range sortedKeys(settings[group]) {
			value := settings[group][field]
			rule, ok := rules[field]
			switch {
			case !ok:
				a.refuse("%q is not one of the %s settings", field, group)
				continue
			case !slices.Contains(rule, value):
				a.refuse("setting %s %q is not one of %s", field, value, oneOf(rule))
				continue
			}
			mine, set := stored[field]
			switch {
			case value == rule[0]:
				// An export writes the default for a field never set: that
				// says nothing to keep.
			case set && mine != value:
				a.refuse("setting %s: your account has %q, the file %q", field, mine, value)
			case !set:
				fields[field] = value
				changed++
			}
		}
		if changed == 0 {
			continue
		}
		value, _ := json.Marshal(fields)
		a.rows.Settings = append(a.rows.Settings, model.AccountSetting{UserID: a.uid, Name: group, Value: string(value), UpdatedAt: a.now})
		a.n.Settings += changed
	}
}
