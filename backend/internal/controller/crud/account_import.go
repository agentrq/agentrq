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
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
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
	ImportAccountData(ctx context.Context, userID int64, key string, file *entity.AccountExport) (entity.AccountImported, error)
}

// accountImportClockSkew is how far past this server's clock a file's export
// time may be, for another server's clock: no further, or the account's next
// import would wait on it.
const accountImportClockSkew = time.Hour

// CheckAccountImport holds file to every rule ImportAccountData does, as
// the account is now, and writes nothing: what it would bring in, or an
// *entity.AccountImportRefused naming every problem. A file that could not
// be read is nil. ErrNotFound when there is no such account.
func (c *controller) CheckAccountImport(ctx context.Context, userID int64, file *entity.AccountExport) (entity.AccountImported, error) {
	state, err := c.repository.AccountImportState(ctx, userID, accountImportIDs(file))
	if err != nil {
		return entity.AccountImported{}, err
	}
	_, n, err := c.planAccountImport(userID, file, state, time.Now().UTC(), "")
	return n, err
}

// ImportAccountData brings file into the account in one transaction, checked
// again inside it, so nothing is written unless all of it is.
//
// Each task and Pano doc comes in once, keeping its id. The account keeps the
// export time of the file it imported last, its cutoff: a file exported no
// later is refused whole, and of a later one, a record from before the cutoff
// (a task by the time its id was made), or one the account already has, is
// left as it is, as are a task's messages with it. A record whose place here
// cannot be told for sure, or whose id another account holds, is left out and
// said so. Every other row is new, with an id of this server's; all are the
// account's. The file's supervisor workspace merges into the account's, and
// a workspace from before the cutoff is the one its tasks here are in: a
// memory or preset there, or an account preset, by a name the account
// already gives another, or a setting the account set otherwise, refuses the
// import. Tasks that were still open come in blocked, so no agent takes old
// work up by itself; scheduled tasks keep their schedule, and run again from
// their next time. Each task's history starts at its status, as of when it
// last changed.
//
// key names the run: called with the key of the account's last import, it
// writes nothing and answers what that one brought in.
//
// Nothing is told of what it writes: no event, so no trigger, workflow,
// hook or add-on runs, and no agent is offered a task.
func (c *controller) ImportAccountData(ctx context.Context, userID int64, key string, file *entity.AccountExport) (entity.AccountImported, error) {
	var n entity.AccountImported
	done := false
	err := c.repository.ImportAccount(ctx, userID, accountImportIDs(file), func(state base.AccountImportState) (base.AccountImportRows, error) {
		if key != "" && state.Last != nil && state.Last.Key == key {
			// It committed: what it wrote is its answer. The row is the
			// server's own JSON, so it reads.
			done = true
			_ = json.Unmarshal([]byte(state.Last.Result), &n)
			return base.AccountImportRows{}, nil
		}
		var rows base.AccountImportRows
		var err error
		rows, n, err = c.planAccountImport(userID, file, state, time.Now().UTC(), key)
		return rows, err
	})
	if err != nil {
		return entity.AccountImported{}, err
	}
	if done {
		return n, nil
	}
	auditedFor(ctx, audit.AccountImport, userID).
		Int("workspaces", n.Workspaces).Int("tasks", n.Tasks).Int("messages", n.Messages).Int("memories", n.Memories).
		Int("presets", n.Presets).Int("pano_docs", n.PanoDocs).Int("settings", n.Settings).
		Int("unchanged", n.Unchanged).Int("skipped", len(n.Skipped)).
		Msg("account data imported")
	// The supervisor's memories may be synced to a repository.
	c.GitSyncChanged(ctx, userID)
	return n, nil
}

// accountImportIDs are the ids file keeps, which an import asks who holds.
func accountImportIDs(file *entity.AccountExport) base.AccountImportIDs {
	var ids base.AccountImportIDs
	if file == nil {
		return ids
	}
	for _, t := range file.Tasks {
		if t.ID > 0 {
			ids.Tasks = append(ids.Tasks, t.ID)
		}
	}
	for _, d := range file.PanoDocs {
		if d.ID > 0 {
			ids.PanoDocs = append(ids.PanoDocs, d.ID)
		}
	}
	return ids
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
	// skips counts the records left out and said so, past those Skipped
	// names.
	skips int

	// exportedAt is the file's export time; cutoff the account's last
	// import's, zero when it has none.
	exportedAt time.Time
	cutoff     time.Time

	// workspaces are the file's by its id; accountWorkspaces the account's.
	workspaces        map[int64]entity.AccountExportWorkspace
	accountWorkspaces map[int64]model.Workspace
	// dest is where each of the file's workspaces lands here; existing,
	// whether that is one the account had. unplaced says why one lands
	// nowhere, and what is in it is left out.
	dest     map[int64]int64
	existing map[int64]bool
	unplaced map[int64]string
}

// refuse adds a problem, up to entity.AccountImportMaxProblems.
func (a *accountImport) refuse(format string, args ...any) {
	if len(a.problems) == entity.AccountImportMaxProblems {
		a.dropped++
		return
	}
	a.problems = append(a.problems, fmt.Sprintf(format, args...))
}

// skip leaves a record out, saying why, up to
// entity.AccountImportMaxProblems.
func (a *accountImport) skip(format string, args ...any) {
	if len(a.n.Skipped) == entity.AccountImportMaxProblems {
		a.skips++
		return
	}
	a.n.Skipped = append(a.n.Skipped, fmt.Sprintf(format, args...))
}

// old is whether a record made, or last changed, at t is from before the
// cutoff, and so left as it is; one with no time is, once there is a cutoff.
func (a *accountImport) old(t time.Time) bool {
	return !a.cutoff.IsZero() && !t.After(a.cutoff)
}

// planAccountImport makes the rows file brings into the account, as state
// says it is, or refuses it with every problem it has. key names the run.
func (c *controller) planAccountImport(uid int64, file *entity.AccountExport, state base.AccountImportState, now time.Time, key string) (base.AccountImportRows, entity.AccountImported, error) {
	a := &accountImport{c: c, uid: uid, now: now, state: state}
	switch {
	case file == nil || file.Version == 0:
		a.refuse("it is not an AgentRQ data export")
	case file.Version != entity.AccountExportVersion:
		a.refuse("it is a version %d export; this server reads version %d", file.Version, entity.AccountExportVersion)
	case !a.checkCutoff(file.ExportedAt):
		// The whole file is refused.
	case !a.checkIDs(file):
		// Rows cannot be told apart, or wired together, by ids that are not.
	default:
		a.planWorkspaces(file.Workspaces, file.Tasks)
		a.planPresets(file.Presets)
		a.planMemories(file.Memories)
		a.planPanoDocs(file.PanoDocs)
		a.planTasks(file.Tasks)
		a.planSettings(file.Settings)
		if !a.cutoff.IsZero() && len(a.problems) == 0 && a.nothing() {
			a.refuseNothing()
		}
	}
	if len(a.problems) > 0 {
		if a.dropped > 0 {
			a.problems = append(a.problems, fmt.Sprintf("and %d more problems", a.dropped))
		}
		return base.AccountImportRows{}, entity.AccountImported{}, &entity.AccountImportRefused{Problems: a.problems, Dropped: a.dropped}
	}
	if a.skips > 0 {
		a.n.Skipped = append(a.n.Skipped, fmt.Sprintf("and %d more left out", a.skips))
	}
	a.n.Workspaces = len(a.rows.Workspaces)
	a.n.Tasks = len(a.rows.Tasks)
	a.n.Messages = len(a.rows.Messages)
	a.n.Memories = len(a.rows.Memories)
	a.n.Presets = len(a.rows.Presets)
	a.n.PanoDocs = len(a.rows.PanoDocs)
	result, _ := json.Marshal(a.n) // ints and strings: it cannot fail
	a.rows.Last = &model.AccountImport{UserID: uid, ExportedAt: a.exportedAt, Key: key, Result: string(result), UpdatedAt: now}
	return a.rows, a.n, nil
}

// refuseNothing refuses a file past the cutoff that brings nothing in,
// saying why each record it could have was left out, so the cutoff stays
// for a file that does.
func (a *accountImport) refuseNothing() {
	if len(a.n.Skipped) == 0 {
		a.refuse("nothing in it is newer than the file you imported last")
		return
	}
	a.refuse("nothing in it can be imported")
	for _, why := range a.n.Skipped {
		a.refuse("%s", why)
	}
}

// nothing is whether the plan writes no record.
func (a *accountImport) nothing() bool {
	r := a.rows
	return len(r.Workspaces)+len(r.Tasks)+len(r.Memories)+len(r.Presets)+len(r.PanoDocs)+len(r.Settings) == 0
}

// checkCutoff takes the file's export time, refusing the file when it has
// none, when it is past this server's clock, or when it is no later than the
// account's last import's; it answers whether the file may come in.
func (a *accountImport) checkCutoff(exportedAt time.Time) bool {
	// Ids tell their time to the millisecond.
	a.exportedAt = exportedAt.UTC().Truncate(time.Millisecond)
	if a.state.Last != nil {
		a.cutoff = a.state.Last.ExportedAt.UTC().Truncate(time.Millisecond)
	}
	switch {
	case exportedAt.IsZero():
		a.refuse("it has no export time")
	case a.exportedAt.After(a.now.Add(accountImportClockSkew)):
		a.refuse("it says it was exported at %s, later than this server's clock", stamp(a.exportedAt))
	case !a.cutoff.IsZero() && !a.exportedAt.After(a.cutoff):
		a.refuse("it was exported at %s, no later than the file you imported last, exported at %s; export again", stamp(a.exportedAt), stamp(a.cutoff))
	default:
		return true
	}
	return false
}

// stamp writes t for a person.
func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000 UTC")
}

// checkIDs refuses every id of the file that is not one AgentRQ made before
// the file was exported, and answers whether there were none. Its reader
// marks one that is not written as AgentRQ writes them (negative); 0 is
// none. An id kept as it is must be one this server will never make.
func (a *accountImport) checkIDs(file *entity.AccountExport) bool {
	bad := func(what string, ids ...int64) {
		if slices.ContainsFunc(ids, func(id int64) bool { return id != 0 && !idgen.Made(id, a.exportedAt) }) {
			a.refuse("%s has an id that is not one AgentRQ made before the file was exported", what)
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

// planWorkspaces finds where each workspace of the file lands here, and
// makes the rows of those that come in new. The file's supervisor merges into
// the account's; a workspace from before the cutoff is the one the file's
// tasks in it that the account has are in, when they are all in one, and
// lands nowhere otherwise; any other is new.
func (a *accountImport) planWorkspaces(workspaces []entity.AccountExportWorkspace, tasks []entity.AccountExportTask) {
	a.workspaces = make(map[int64]entity.AccountExportWorkspace, len(workspaces))
	a.accountWorkspaces = make(map[int64]model.Workspace, len(a.state.Workspaces))
	for _, w := range a.state.Workspaces {
		a.accountWorkspaces[w.ID] = w
	}
	a.dest = make(map[int64]int64, len(workspaces))
	a.existing = map[int64]bool{}
	a.unplaced = map[int64]string{}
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
		}
	}
	if supervisors > 1 {
		a.refuse("it has %d workspaces named supervisor that are not archived; rename or archive all but one, and export again", supervisors)
	}
	// Where the file's tasks the account has are, by the file's workspace.
	here := map[int64]map[int64]bool{}
	for _, t := range tasks {
		if h := a.state.Tasks[t.ID]; h.Mine && a.accountWorkspaces[h.WorkspaceID].ID != 0 {
			if here[t.WorkspaceID] == nil {
				here[t.WorkspaceID] = map[int64]bool{}
			}
			here[t.WorkspaceID][h.WorkspaceID] = true
		}
	}
	// Parents first: a fork takes its settings from its parent's row.
	planned := map[int64]model.Workspace{}
	for _, forks := range []bool{false, true} {
		for _, w := range workspaces {
			// A duplicate is refused above, so its row is never written.
			if w.ID == 0 || a.workspaces[w.ID].Name != w.Name || (w.ForkOfID != 0) != forks {
				continue
			}
			switch {
			case isSupervisor(w) && a.state.Supervisor.ID != 0:
				a.dest[w.ID], a.existing[w.ID] = a.state.Supervisor.ID, true
			case !a.old(w.CreatedAt):
				if m, ok := a.planWorkspace(w, planned); ok {
					planned[w.ID] = m
				}
			case len(here[w.ID]) == 1:
				for id := range here[w.ID] {
					a.dest[w.ID], a.existing[w.ID] = id, true
				}
				a.n.Unchanged++
			default:
				a.n.Unchanged++
				a.unplaced[w.ID] = fmt.Sprintf("workspace %q is from before the file you imported last, and its tasks here do not tell which of your workspaces it is", w.Name)
			}
		}
	}
}

// planWorkspace makes the row of a workspace that comes in new; a fork's,
// once its parent's place is known. ok is false when it cannot come in: with
// the problem added, or, when its parent lands nowhere, said why.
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
		if !made && a.existing[parent.ID] {
			row = a.accountWorkspaces[a.dest[parent.ID]]
			if row.ForkOfID != 0 || row.ArchivedAt != nil || row.Name == supervisorWorkspaceName {
				a.unplaced[w.ID] = fmt.Sprintf("%s is a fork of %q, which is archived, a fork, or a supervisor here", label, row.Name)
				a.skip("%s", a.unplaced[w.ID])
				return m, false
			}
			made = true
		}
		if !made {
			if why, gone := a.unplaced[parent.ID]; gone {
				a.unplaced[w.ID] = why
				a.skip("%s, a fork of it, is left out: %s", label, why)
			}
			// Otherwise its parent's problem is already named.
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
	id := a.c.idgen.NextID()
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
	a.dest[w.ID] = id
	a.rows.Workspaces = append(a.rows.Workspaces, m)
	return m, true
}

// keeper is the workspace a preset or memory of the file belongs to here,
// and whether it merges into what the account has: 0, the account's own, or
// one the account had. ok is false when it can be none: with the problem
// added, or, when its workspace lands nowhere, said why.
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
	if why, gone := a.unplaced[workspaceID]; gone {
		a.skip("%s is left out: %s", what, why)
		return 0, false, false
	}
	id, placed := a.dest[workspaceID]
	// Not placed is a workspace refused, whose problem is already named.
	return id, a.existing[workspaceID], placed
}

// where names a workspace of the account for a person.
func (a *accountImport) where(workspaceID int64) string {
	if workspaceID == 0 {
		return "your account"
	}
	return fmt.Sprintf("your workspace %q", a.accountWorkspaces[workspaceID].Name)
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
		if a.old(p.CreatedAt) {
			a.n.Unchanged++
			continue
		}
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
				a.refuse("%s: %s already has a preset by that name", what, a.where(ws))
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
		if a.old(m.UpdatedAt) {
			a.n.Unchanged++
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
				a.refuse("%s: %s already has a memory by that name", what, a.where(ws))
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
		}
		seen[d.ID] = true
		held, taken := a.state.PanoDocs[d.ID]
		switch {
		case a.old(d.CreatedAt) || held.Mine:
			a.n.Unchanged++
			continue
		case taken:
			a.skip("%s is left out: another account holds its id", what)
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
		done, total := panoChecklist(d.Markdown)
		a.rows.PanoDocs = append(a.rows.PanoDocs, model.PanoDoc{
			ID: d.ID, CreatedAt: a.at(d.CreatedAt), UpdatedAt: a.at(d.UpdatedAt), UserID: a.uid,
			Title: title, Excerpt: panoExcerpt(d.Markdown), Markdown: d.Markdown, SizeBytes: len(d.Markdown),
			TTLDays: ttl, ExpiresAt: a.now.AddDate(0, 0, ttl), ChecklistDone: done, ChecklistTotal: total, Version: 1,
		})
	}
}

// openTaskStatuses are those of work not yet done, which comes in blocked.
var openTaskStatuses = []string{"notstarted", "ongoing", "blocked"}

// taskFate is what an import does with a task of the file.
type taskFate int

const (
	// taskNew comes in, keeping its id.
	taskNew taskFate = iota + 1
	// taskHere is the account's already, and left as it is.
	taskHere
	// taskGone is from before the cutoff, and not the account's: it stays
	// out.
	taskGone
	// taskSkipped is left out, said why.
	taskSkipped
	// taskRefused refuses the import, its problem added.
	taskRefused
)

// taskPlan plans the file's tasks, each once, a parent before its subtasks.
type taskPlan struct {
	a     *accountImport
	byID  map[int64]entity.AccountExportTask
	fates map[int64]taskFate
	// runs are when the subtasks coming in under each parent were made.
	runs map[int64][]time.Time
}

// planTasks makes the rows of the tasks that come in, and their messages'.
// A subtask's parent is in the file, in the same workspace, and no task is its
// own ancestor.
func (a *accountImport) planTasks(tasks []entity.AccountExportTask) {
	p := &taskPlan{a: a, byID: make(map[int64]entity.AccountExportTask, len(tasks)), fates: map[int64]taskFate{}, runs: map[int64][]time.Time{}}
	var order []int64
	for _, t := range tasks {
		if t.ID == 0 {
			a.refuse("task %q has no id", t.Title)
			continue
		}
		if _, dup := p.byID[t.ID]; dup {
			a.refuse("task %q appears twice", t.Title)
			continue
		}
		p.byID[t.ID] = t
		order = append(order, t.ID)
	}
	for _, id := range order {
		p.fate(p.byID[id])
	}
}

// fate decides what comes of t, once, and of its parent first.
func (p *taskPlan) fate(t entity.AccountExportTask) taskFate {
	if f, done := p.fates[t.ID]; done {
		return f
	}
	f := p.decide(t)
	p.fates[t.ID] = f
	return f
}

// decide is fate's: it makes t's rows when t comes in.
func (p *taskPlan) decide(t entity.AccountExportTask) taskFate {
	a := p.a
	what := fmt.Sprintf("task %q", t.Title)
	held, taken := a.state.Tasks[t.ID]
	switch {
	case held.Mine:
		a.n.Unchanged++
		return taskHere
	case a.old(idgen.Time(t.ID)):
		// Even when the account deleted it.
		a.n.Unchanged++
		return taskGone
	case taken:
		a.skip("%s is left out: another account holds its id", what)
		return taskSkipped
	}
	if _, ok := a.workspaces[t.WorkspaceID]; !ok {
		a.refuse("%s belongs to a workspace the file does not have", what)
		return taskRefused
	}
	if why, gone := a.unplaced[t.WorkspaceID]; gone {
		a.skip("%s is left out: %s", what, why)
		return taskSkipped
	}
	ws, placed := a.dest[t.WorkspaceID]
	if !placed {
		// Its workspace is refused, its problem already named.
		return taskRefused
	}
	m, ok := a.planTask(t)
	if !ok {
		return taskRefused
	}
	m.ID, m.WorkspaceID = t.ID, ws
	if t.ParentID != 0 {
		if f := p.parent(t, ws); f != taskNew {
			return f
		}
		// The scheduler writes a run once per parent and moment.
		if slices.ContainsFunc(p.runs[t.ParentID], m.CreatedAt.Equal) {
			a.refuse("%s: its parent has another subtask created at the same moment", what)
			return taskRefused
		}
		if slices.ContainsFunc(a.state.Runs[t.ParentID], m.CreatedAt.Equal) {
			a.skip("%s is left out: its parent here has another subtask created at the same moment", what)
			return taskSkipped
		}
		p.runs[t.ParentID] = append(p.runs[t.ParentID], m.CreatedAt)
		m.ParentID = t.ParentID
	}
	a.rows.Tasks = append(a.rows.Tasks, m)
	// Its history starts where the file leaves it, as of its last change.
	a.rows.Transitions = append(a.rows.Transitions, model.TaskStateTransition{
		UserID: a.uid, WorkspaceID: m.WorkspaceID, TaskID: m.ID,
		FromState: model.TaskStateNone, ToState: model.TaskStateFromStatus(m.Status), CreatedAt: m.UpdatedAt,
	})
	for _, msg := range t.Messages {
		if msg.Sender != "human" && msg.Sender != "agent" {
			a.refuse("%s: a message's sender is %q, not human or agent", what, msg.Sender)
			continue
		}
		if hasNUL(msg.Text) {
			a.refuse("%s: a message holds a NUL character", what)
			continue
		}
		a.rows.Messages = append(a.rows.Messages, model.Message{
			ID: a.c.idgen.NextID(), CreatedAt: a.at(msg.CreatedAt), TaskID: m.ID, UserID: a.uid, Sender: msg.Sender, Text: msg.Text,
		})
	}
	return taskNew
}

// parent decides t's parent, which t lands in ws under: taskNew when t may
// come in under it, a coming task or one of the account's in ws; any other
// fate is t's, its problem added or said.
func (p *taskPlan) parent(t entity.AccountExportTask, ws int64) taskFate {
	a := p.a
	what := fmt.Sprintf("task %q", t.Title)
	parent, ok := p.byID[t.ParentID]
	switch {
	case !ok:
		a.refuse("%s is a subtask of a task the file does not have", what)
		return taskRefused
	case parent.WorkspaceID != t.WorkspaceID:
		a.refuse("%s is a subtask of a task in another workspace", what)
		return taskRefused
	}
	seen := map[int64]bool{t.ID: true}
	for q := parent; q.ParentID != 0; q = p.byID[q.ParentID] {
		if seen[q.ID] {
			a.refuse("%s is its own ancestor", what)
			return taskRefused
		}
		seen[q.ID] = true
	}
	switch p.fate(parent) {
	case taskNew:
		return taskNew
	case taskHere:
		if a.state.Tasks[parent.ID].WorkspaceID == ws {
			return taskNew
		}
		a.skip("%s is left out: its parent task is in another of your workspaces", what)
	case taskGone:
		a.skip("%s is left out: its parent task is not in your account", what)
	case taskSkipped:
		a.skip("%s is left out: its parent task is", what)
	default:
		// Its parent's problem is already named.
		return taskRefused
	}
	return taskSkipped
}

// planTask makes a task's row, all but its id, workspace and parent; ok is
// false, with the problem added, when it cannot come in.
func (a *accountImport) planTask(t entity.AccountExportTask) (model.Task, bool) {
	what := fmt.Sprintf("task %q", t.Title)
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
	created := a.at(t.CreatedAt)
	return model.Task{
		CreatedAt:    created,
		UpdatedAt:    a.at(t.UpdatedAt),
		UserID:       a.uid,
		CreatedBy:    t.CreatedBy,
		Assignee:     t.Assignee,
		Status:       status,
		Title:        title,
		Body:         t.Body,
		CronSchedule: t.CronSchedule,
		SortOrder:    float64(created.UnixMilli()) / 1000.0,
	}, true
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
