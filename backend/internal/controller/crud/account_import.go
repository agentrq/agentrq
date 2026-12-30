// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/image"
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
	CheckAccountImport(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	ImportAccountData(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	AddImportedFile(ctx context.Context, f entity.AccountImportFile, data []byte) error
}

// cronScheduleMaxChars is the width of the tasks.cron_schedule column.
const cronScheduleMaxChars = 64

// accountImportClockSkew is how far past this server's clock a file's export
// time may be, for another server's clock: no further, or the account's next
// import would wait on it.
const accountImportClockSkew = time.Hour

// CheckAccountImport holds a file to every rule ImportAccountData does, as the
// account is now, and leaves nothing written: what it would bring in, or an
// *entity.AccountImportRefused naming every problem. ErrNotFound when there is
// no such account.
func (c *controller) CheckAccountImport(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
	a := c.newAccountImport(req)
	a.readSkills() // before the transaction, which others wait for
	err := c.repository.ImportAccount(ctx, base.AccountImportRun{
		UserID: req.UserID, PersonID: req.PersonID, IDs: accountImportIDs(req.File), Check: true,
		Plan:   mapper.FromAccountImportPlannerToModel(a.plan, c.idgen.NextID),
		Finish: a.checkSections,
	})
	if err != nil {
		return entity.AccountImported{}, importRefusal(err)
	}
	n := a.imported()
	n.ActiveTriggerTexts, n.ActiveStepTexts, n.ScheduleTexts = a.triggerTexts, a.stepTexts, a.scheduleTexts
	n.AgentTexts = a.agentTexts()
	if err := tooManyNames(n.AgentTexts); err != nil {
		return entity.AccountImported{}, err
	}
	n.ScheduleTimes, n.CompletedTaskTexts, n.Approval = a.scheduleTimes, a.completedTexts, a.approval(n.AgentTexts)
	n.Older = !req.File.HasEvents
	n.Unlinked = !req.File.HasLinks && n.PanoDocs+n.Tasks > 0
	return n, nil
}

// ImportAccountData brings a file into the account in one transaction, checked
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
// already gives another, or a setting the person set otherwise, refuses the
// import. Tasks that were still open come in blocked, so no agent takes old
// work up by itself; scheduled tasks keep their schedule, and run again from
// their next time, but for one that was paused. Each task's history starts at
// its status, as of when it last changed.
//
// Events, triggers and workflows come in as new, or, of a name the account
// has, stay as they are, and no trigger or step runs commands unasked; see
// planEvents. Skills come in as new, each held to the rules of one saved by
// hand, or, of a name the account has, stay as they are; their files are
// stored first.
//
// Then come the add-ons' sections, each with a cutoff of its own, so one that
// no add-on here read can still come in from a later file.
//
// The first file with events after one with none also completes what the older
// one left short of what was here since; see completeTask and
// completeWorkspaces.
//
// It is refused when it would run a trigger, a step or a schedule, complete
// anything, or bring in a text agents read by themselves, other than as the
// check named by req.Approved showed them: time passes in between, and the
// account changes.
//
// Called with the JobID of the account's last import, it writes nothing and
// answers what that one brought in.
//
// Nobody is told of what it writes but the add-ons' ObjectCreated hooks: no
// event, so no trigger, workflow or webhook runs, and no agent is offered a
// task.
func (c *controller) ImportAccountData(ctx context.Context, req entity.AccountImportRequest) (_ entity.AccountImported, err error) {
	a := c.newAccountImport(req)
	var done *entity.AccountImported
	plan := func(state entity.AccountImportState) (entity.AccountImportPlan, error) {
		if req.JobID != 0 && state.Last != nil && state.Last.JobID == req.JobID {
			// It committed: what it wrote is its answer.
			done = &state.Last.Imported
			return entity.AccountImportPlan{}, nil
		}
		return a.plan(state)
	}
	defer func() { a.dropUnusedSkills(ctx, err) }()
	if err := a.storeSkills(ctx); err != nil {
		return entity.AccountImported{}, err
	}
	err = c.repository.ImportAccount(ctx, base.AccountImportRun{
		UserID: req.UserID, PersonID: req.PersonID, IDs: accountImportIDs(req.File),
		Plan: mapper.FromAccountImportPlannerToModel(plan, c.idgen.NextID),
		Finish: func(tx base.Tx) error {
			if done != nil {
				return nil
			}
			if err := a.checkSections(tx); err != nil {
				return err
			}
			if a.approval(a.agentTexts()) != req.Approved {
				return &entity.AccountImportRefused{Problems: []string{notApproved}}
			}
			return a.writeSections(tx)
		},
	})
	if err != nil {
		return entity.AccountImported{}, importRefusal(err)
	}
	if done != nil {
		return *done, nil
	}
	n := a.imported()
	// The supervisor's memories, and the skills, may be synced to a repository.
	c.GitSyncChanged(ctx, req.UserID)
	return n, nil
}

// importRefusal is an add-on's refusal, a hook's or a section's, as the
// import's own; any other error as it is.
func importRefusal(err error) error {
	var refused *addon.Refusal
	if !errors.As(err, &refused) {
		return err
	}
	problems := refused.Reasons
	if len(problems) == 0 {
		problems = []string{refused.Message}
	}
	return &entity.AccountImportRefused{Problems: problems}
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
			if t.EventID != 0 {
				ids.Starting = append(ids.Starting, t.ID)
			}
		}
	}
	for _, d := range file.PanoDocs {
		if d.ID > 0 {
			ids.PanoDocs = append(ids.PanoDocs, d.ID)
		}
	}
	addFileIDs(&ids, file)
	return ids
}

// accountImport is one import being planned: the rows it makes, and every
// problem it found.
type accountImport struct {
	c      *controller
	uid    int64
	person int64
	job    int64
	file   *entity.AccountExport
	now    time.Time
	state  entity.AccountImportState
	rows   entity.AccountImportPlan
	n      entity.AccountImported

	problems []string
	dropped  int
	// skips counts the records left out and said so, past those Skipped
	// names.
	skips int
	// triggerTexts, stepTexts and scheduleTexts are the texts of what n names
	// as ActiveTriggers, ActiveSteps and Schedules, and shown their bytes as
	// JSON, those of the triggers given to a section among them.
	triggerTexts, stepTexts, scheduleTexts []string
	shown                                  int
	// older are the imports a file with events has yet to complete, and
	// completedTexts those of n's CompletedTasks, completedShown their bytes.
	// unstarted are the tasks not completed, by why.
	older          []olderFile
	completedTexts []string
	completedShown int
	unstarted      map[string][]string
	// scheduleTimes are when and where each of Schedules runs.
	scheduleTimes []string
	// sections are what each add-on's section checked or wrote as, and
	// sectionCutoffs their export times, the account's others with them.
	sections       map[string]addon.AccountDataResult
	sectionCutoffs map[string]time.Time

	// exportedAt is the file's export time; cutoff the account's last
	// import's, zero when it has none.
	exportedAt time.Time
	cutoff     time.Time
	// owed are the ids earlier imports left out as another account had them:
	// they come in though they are from before the cutoff, each from a file no
	// older than the latest that had it, exported then. held are those this one
	// leaves out so. again is whether the file is no later than the last
	// one, and so taken for what it has of owed, and the files missing here,
	// alone: nothing else of it is new, whatever changed here since, and no cutoff moves.
	owed  map[int64]time.Time
	held  []int64
	again bool

	// workspaces are the file's by its id; accountWorkspaces the account's.
	workspaces        map[int64]entity.AccountExportWorkspace
	accountWorkspaces map[int64]entity.AccountImportWorkspace
	// dest is where each of the file's workspaces lands here; existing,
	// whether that is one the account had. unplaced says why one lands
	// nowhere, and what is in it is left out.
	dest     map[int64]int64
	existing map[int64]bool
	unplaced map[int64]string
	files    importFiles
	ev       eventImport
	sk       skillImport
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
	return a.again || !a.cutoff.IsZero() && !t.After(a.cutoff)
}

// hold leaves the task or Pano doc id out, as another account has it or the
// task it is under; h is what is known of that one.
func (a *accountImport) hold(id int64, count *int, h entity.AccountImportHeld) {
	*count++
	a.held = append(a.held, id)
	a.n.HeldLeaving = a.n.HeldLeaving || h.Leaving
}

// newAccountImport is req's, before anything is read.
func (c *controller) newAccountImport(req entity.AccountImportRequest) *accountImport {
	return &accountImport{c: c, uid: req.UserID, person: req.PersonID, job: req.JobID, file: req.File, now: time.Now().UTC()}
}

// plan makes the rows the file brings into the account, as state says it is,
// or refuses it with every problem it has.
func (a *accountImport) plan(state entity.AccountImportState) (entity.AccountImportPlan, error) {
	a.state = state
	a.rows = entity.AccountImportPlan{UserID: a.uid, PersonID: a.person, Now: a.now, Settings: entity.AccountSettings{}, TargetTriggers: a.targetedRows, Last: a.last}
	file := a.file
	switch {
	case state.PersonLeft:
		// They approved it, and left before it began.
		a.refuse("you no longer work on this account")
	case file != nil && file.Kind != "" && file.Kind != addon.AccountFileKind:
		a.refuse("%s", a.c.otherKind(file.Kind))
	case file == nil || file.Version == 0:
		a.refuse("it is not an AgentRQ data export")
	case file.Version != entity.AccountExportVersion:
		a.refuse("it is a version %d export; this server reads version %d", file.Version, entity.AccountExportVersion)
	case file.Records() > entity.AccountImportMaxRecords:
		a.refuse("it holds more than %d records beside its messages, the most an import takes", entity.AccountImportMaxRecords)
	case file.Messages() > entity.AccountImportMaxMessages:
		a.refuse("it holds more than %d messages, the most an import takes", entity.AccountImportMaxMessages)
	case !a.checkCutoff(file.ExportedAt):
		// The whole file is refused.
	case !a.checkIDs(file):
		// Rows cannot be told apart, or wired together, by ids that are not.
	case a.again:
		a.planWorkspaces(file.Workspaces, file.Tasks)
		a.planPanoDocs(file.PanoDocs)
		a.planEvents(file)
		a.planTasks(file.Tasks)
	default:
		a.planWorkspaces(file.Workspaces, file.Tasks)
		a.planPresets(file.Presets)
		a.planMemories(file.Memories)
		a.planPanoDocs(file.PanoDocs)
		a.planEvents(file)
		a.completeWorkspaces(file.Workspaces)
		a.planSkills(file)
		a.planTasks(file.Tasks)
		a.planSettings(file.Settings)
		a.skipUnasked(file.Workspaces)
	}
	if err := a.refusal(); err != nil {
		return entity.AccountImportPlan{}, err
	}
	a.n.Workspaces = len(a.rows.Workspaces)
	a.n.Tasks = len(a.rows.Tasks)
	a.n.Memories = len(a.rows.Memories)
	a.n.Presets = len(a.rows.Presets)
	a.n.PanoDocs = len(a.rows.PanoDocs)
	a.n.Files = a.filesFound()
	return a.rows, nil
}

// refusal is the problems found, nil when there are none.
func (a *accountImport) refusal() error {
	if len(a.problems) == 0 {
		return nil
	}
	if a.dropped > 0 {
		a.problems = append(a.problems, fmt.Sprintf("and %d more problems", a.dropped))
	}
	return &entity.AccountImportRefused{Problems: a.problems, Dropped: a.dropped}
}

// imported is what came in, or would, with how many more lines each list
// that was cut would have.
func (a *accountImport) imported() entity.AccountImported {
	n := a.n
	if a.skips > 0 {
		n.Skipped = append(slices.Clone(n.Skipped), fmt.Sprintf("and %d more left out", a.skips))
	}
	return n
}

// last is what the account keeps of the import.
func (a *accountImport) last() entity.AccountImportLast {
	last := entity.AccountImportLast{ExportedAt: a.exportedAt, Sections: a.sectionCutoffs, JobID: a.job, Imported: a.imported()}
	if a.again {
		last.ExportedAt = a.cutoff
	}
	last.Held = a.heldBack()
	return last
}

// heldBack is what is still owed once this import is done: what it leaves out
// so, and what was owed and did not come in, as a file of another server says
// nothing of it.
func (a *accountImport) heldBack() entity.AccountImportHeldBack {
	settled := map[int64]bool{}
	for _, t := range a.rows.Tasks {
		settled[t.ID] = true
	}
	for _, d := range a.rows.PanoDocs {
		settled[d.ID] = true
	}
	for _, id := range a.held {
		settled[id] = true
	}
	var out entity.AccountImportHeldBack
	if len(a.held) > 0 {
		out.Files = append(out.Files, entity.AccountImportHeldFile{ExportedAt: a.exportedAt, IDs: a.held})
	}
	places := maps.Clone(a.dest)
	if last := a.state.Last; last != nil {
		for _, f := range last.Held.Files {
			ids := slices.DeleteFunc(slices.Clone(f.IDs), func(id int64) bool { return settled[id] })
			if len(ids) > 0 {
				out.Files = append(out.Files, entity.AccountImportHeldFile{ExportedAt: f.ExportedAt, IDs: ids})
			}
		}
		// Where one landed first is known; where its tasks are now is a guess.
		for theirs := range last.Held.Workspaces {
			if here := a.landed(theirs); here != 0 {
				places[theirs] = here
			}
		}
	}
	if len(out.Files) > 0 {
		out.Workspaces = places
	}
	return out
}

// refuseNothing refuses a file past the cutoff that brings nothing in,
// saying why each record it could have was left out, so the cutoff stays
// for a file that does.
func (a *accountImport) refuseNothing() {
	held := a.n.HeldBack()
	if len(a.n.Skipped) == 0 && held == "" {
		a.refuse("nothing in it is newer than the file you imported last")
		return
	}
	a.refuse("nothing in it can be imported")
	if held != "" {
		a.refuse("%s", held)
	}
	for _, why := range a.n.Skipped {
		a.refuse("%s", why)
	}
}

// nothing is whether the plan writes no record, the sections' among them.
func (a *accountImport) nothing() bool {
	r := a.rows
	for _, c := range a.n.AddOns {
		if c.Count > 0 {
			return false
		}
	}
	return len(r.Workspaces)+len(r.Tasks)+len(r.Memories)+len(r.Presets)+len(r.PanoDocs)+len(r.Settings)+len(r.Events)+a.n.Triggers+len(r.Workflows)+len(r.Skills)+len(r.TaskStarts)+len(r.WorkspaceSettings)+len(r.Files) == 0
}

// checkCutoff takes the file's export time, refusing the file when it has
// none, when it is past this server's clock, or when it is no later than the
// account's last import's, unless it has what is owed, or files to fetch for
// what is here; it answers whether the file may come in.
func (a *accountImport) checkCutoff(exportedAt time.Time) bool {
	// Ids tell their time to the millisecond.
	a.exportedAt = exportedAt.UTC().Truncate(time.Millisecond)
	if a.state.Last != nil {
		a.cutoff = a.state.Last.ExportedAt.UTC().Truncate(time.Millisecond)
		a.owed = map[int64]time.Time{}
		for _, f := range a.state.Last.Held.Files {
			for _, id := range f.IDs {
				a.owed[id] = f.ExportedAt
			}
		}
	}
	a.planFilesHere()
	past := !a.cutoff.IsZero() && !a.exportedAt.After(a.cutoff)
	// newer is the latest file that has something of this one that is missing.
	var newer time.Time
	if past {
		a.again = len(a.rows.Files) > 0
		look := func(id int64) {
			a.again = a.again || a.missing(id)
			if at := a.owed[id]; at.After(newer) {
				newer = at
			}
		}
		for _, t := range a.file.Tasks {
			look(t.ID)
		}
		for _, d := range a.file.PanoDocs {
			look(d.ID)
		}
	}
	switch {
	case exportedAt.IsZero():
		a.refuse("it has no export time")
	case a.exportedAt.After(a.now.Add(accountImportClockSkew)):
		a.refuse("it says it was exported at %s, later than this server's clock", stamp(a.exportedAt))
	case past && newer.After(a.exportedAt):
		a.refuse("the file exported at %s has what is missing here as it was later: import that one again", stamp(newer))
	case past && !a.again:
		a.refuse("it was exported at %s, no later than the file you imported last, exported at %s; export again", stamp(a.exportedAt), stamp(a.cutoff))
	default:
		return true
	}
	return false
}

// missing is whether id is owed, and this file has it as well as any.
func (a *accountImport) missing(id int64) bool {
	at, owed := a.owed[id]
	return owed && !a.exportedAt.Before(at)
}

// stamp writes t for a person.
func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000 UTC")
}

// later is whether id was made after the file was exported: an export of
// v0.35.1 or before has what was made while it read. Such a record stays out,
// as a later file brings it in, and no id of this server's future is kept.
func (a *accountImport) later(id int64) bool {
	until := a.exportedAt
	if until.After(a.now) {
		// The hour a file's export time may be ahead by is no id's.
		until = a.now
	}
	return idgen.Time(id).After(until)
}

// madeLater is why a later record stays out.
const madeLater = "it was made while the file was exported; a later export has it"

// checkIDs refuses every id of the file that is not one AgentRQ makes, and
// answers whether there were none. Its reader marks one that is not written
// as AgentRQ writes them (negative); 0 is none.
func (a *accountImport) checkIDs(file *entity.AccountExport) bool {
	bad := func(what string, ids ...int64) {
		if slices.ContainsFunc(ids, func(id int64) bool { return id != 0 && !idgen.Made(id, idgen.Time(id)) }) {
			a.refuse("%s has an id that is not one AgentRQ makes", what)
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
		bad(fmt.Sprintf("task %q", t.Title), t.ID, t.WorkspaceID, t.ParentID, t.EventID, t.WorkflowID, t.FromEventID)
	}
	eventIDsMade(file, bad)
	skillIDsMade(file, bad)
	return len(a.problems) == 0
}

// at is t, or now when the file left it out or says one still to come.
func (a *accountImport) at(t time.Time) time.Time {
	if t.IsZero() || t.After(a.now) {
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
	return strings.TrimSpace(w.Name) == entity.SupervisorWorkspaceName && w.ForkOfID == 0 && w.ArchivedAt == nil
}

// planWorkspaces finds where each workspace of the file lands here, and
// makes the rows of those that come in new. The file's supervisor merges into
// the account's, and a fork of it into it, as a merge would: a file makes no
// supervisor beside the account's. A workspace from before the cutoff is the one the file's
// tasks in it that the account has are in, when they are all in one, and
// lands nowhere otherwise; any other is new.
func (a *accountImport) planWorkspaces(workspaces []entity.AccountExportWorkspace, tasks []entity.AccountExportTask) {
	a.workspaces = make(map[int64]entity.AccountExportWorkspace, len(workspaces))
	a.accountWorkspaces = make(map[int64]entity.AccountImportWorkspace, len(a.state.Workspaces))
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
	// Parents first: a fork's row names its parent's.
	for _, forks := range []bool{false, true} {
		for _, w := range workspaces {
			// A duplicate is refused above, so its row is never written.
			if w.ID == 0 || a.workspaces[w.ID].Name != w.Name || (w.ForkOfID != 0) != forks {
				continue
			}
			switch {
			case isSupervisor(w) && a.state.SupervisorID != 0:
				a.dest[w.ID], a.existing[w.ID] = a.state.SupervisorID, true
			case a.mergedFork(w):
				a.dest[w.ID], a.existing[w.ID] = a.dest[w.ForkOfID], a.existing[w.ForkOfID]
				a.skip("workspace %q is left out, as a fork of the supervisor: its tasks come into the supervisor", w.Name)
			case a.later(w.ID):
				a.unplaced[w.ID] = fmt.Sprintf("workspace %q: %s", w.Name, madeLater)
				a.skip("%s", a.unplaced[w.ID])
			case !a.old(w.CreatedAt):
				a.planWorkspace(w)
			case a.landed(w.ID) != 0 && (a.again || len(here[w.ID]) != 1):
				// Known, wherever its tasks were moved to since; but what is new
				// in it goes where they are.
				a.dest[w.ID], a.existing[w.ID] = a.landed(w.ID), true
				a.n.Unchanged++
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

// landed is where an earlier import, which there was, put a workspace of the
// file; 0 when it kept none, or the account has it no more.
func (a *accountImport) landed(id int64) int64 {
	return a.accountWorkspaces[a.state.Last.Held.Workspaces[id]].ID
}

// mergedFork is whether w is a fork of the file's supervisor, whose place here
// is known.
func (a *accountImport) mergedFork(w entity.AccountExportWorkspace) bool {
	_, placed := a.dest[w.ForkOfID]
	return placed && isSupervisor(a.workspaces[w.ForkOfID])
}

// planWorkspace makes the row of a workspace that comes in new; a fork's,
// once its parent's place is known. One that cannot come in gets none: its
// problem is added, or, when its parent lands nowhere, said why.
func (a *accountImport) planWorkspace(w entity.AccountExportWorkspace) {
	label := fmt.Sprintf("workspace %q", w.Name)
	name := strings.TrimSpace(w.Name)
	switch {
	case name == "":
		a.refuse("a workspace has no name")
		return
	case utf8.RuneCountInString(name) > workspaceNameMaxChars:
		a.refuse("%s: the name is longer than %d characters", label, workspaceNameMaxChars)
		return
	case hasNUL(w.Name, w.Description, w.Icon, w.WorkingDirectory, w.SelfLearningLoopNote):
		a.refuse("%s holds a NUL character", label)
		return
	}
	var forkOf int64
	if w.ForkOfID != 0 {
		parent, known := a.workspaces[w.ForkOfID]
		switch {
		case !known:
			a.refuse("%s is a fork of a workspace the file does not have", label)
			return
		case parent.ID == w.ID || parent.ForkOfID != 0:
			a.refuse("%s is a fork of a fork", label)
			return
		case w.ArchivedAt != nil:
			a.refuse("%s is an archived fork; a fork is never archived", label)
			return
		case parent.ArchivedAt != nil:
			a.refuse("%s is a fork of an archived workspace; a workspace with forks is never archived", label)
			return
		}
		if a.existing[parent.ID] {
			if row := a.accountWorkspaces[a.dest[parent.ID]]; row.ForkOfID != 0 || row.Archived || row.Name == entity.SupervisorWorkspaceName {
				a.unplaced[w.ID] = fmt.Sprintf("%s is a fork of %q, which is archived, a fork, or a supervisor here", label, row.Name)
				a.skip("%s", a.unplaced[w.ID])
				return
			}
		}
		placed := false
		if forkOf, placed = a.dest[parent.ID]; !placed {
			if why, gone := a.unplaced[parent.ID]; gone {
				a.unplaced[w.ID] = why
				a.skip("%s, a fork of it, is left out: %s", label, why)
			}
			// Otherwise its parent's problem is already named.
			return
		}
	}
	dir, err := normalizeWorkingDirectory(w.WorkingDirectory)
	if err != nil {
		a.refuse("%s: %v", label, err)
		return
	}
	id := a.c.idgen.NextID()
	// A folder of the server's own naming names the workspace by its id.
	if dir == "" || dir == DefaultWorkingDirectory(w.ID) {
		dir = DefaultWorkingDirectory(id)
	}
	// A fork's settings are its parent's, which its row takes as it is written.
	m := entity.Workspace{
		ID:                    id,
		CreatedAt:             a.at(w.CreatedAt),
		UpdatedAt:             a.now,
		UserID:                a.uid,
		Name:                  name,
		Description:           w.Description,
		ArchivedAt:            w.ArchivedAt,
		ClearContextDefault:   true,
		SelfLearningLoopNote:  w.SelfLearningLoopNote,
		InputSendDelaySeconds: defaultInputSendDelaySeconds,
		WorkingDirectory:      dir,
		ForkOfID:              forkOf,
	}
	if w.ClearContextDefault != nil {
		m.ClearContextDefault = *w.ClearContextDefault
	}
	if s := w.InputSendDelaySeconds; s != nil && validInputSendDelaySeconds[*s] {
		m.InputSendDelaySeconds = *s
	}
	m.NotificationSettings = importedNotifications(w.Notifications)
	// An icon that is not an image is left out, as a new workspace's is.
	// One the server exported is no larger than it keeps them.
	if w.Icon != "" && a.c.image != nil && image.Within(w.Icon, 32) {
		if icon, err := a.c.image.ResizeBase64(w.Icon, 32, 32); err == nil {
			m.Icon = icon
		}
	}
	a.dest[w.ID] = id
	a.rows.Workspaces = append(a.rows.Workspaces, m)
}

// skipUnasked names the workspaces whose agents could do more unasked where the
// file is from than they may here, as a file turns none of it on: a line for
// each kind, after all else that is left out, or they would push that out. A
// workspace that was here is named only beside something that comes in.
func (a *accountImport) skipUnasked(workspaces []entity.AccountExportWorkspace) {
	var all, tools []string
	seen, nothing := map[int64]bool{}, a.nothing()
	for _, w := range workspaces {
		id, placed := a.dest[w.ID]
		// A fork has its parent's.
		if !placed || w.ForkOfID != 0 || seen[id] || a.existing[w.ID] && nothing {
			continue
		}
		seen[id] = true
		here, name := a.accountWorkspaces[id], strings.TrimSpace(w.Name)
		if a.existing[w.ID] {
			name = here.Name
		}
		if w.AllowAllCommands && !here.AllowAllCommands {
			all = append(all, fmt.Sprintf("%q", name))
		}
		if w.AllowedTools && !here.AllowedTools {
			tools = append(tools, fmt.Sprintf("%q", name))
		}
	}
	if len(all) > 0 {
		a.skip("Allow all commands is off here, and was on there, in workspaces: %s. Turn it on where you want it", listed(all))
	}
	if len(tools) > 0 {
		a.skip("No tools are allowed here, and some were there, in workspaces: %s. Allow them where you want them", listed(tools))
	}
}

// orphan is whether a preset or memory of the file is left of a workspace that
// is gone: an account may still have some of one deleted long ago. Not one of a
// workspace made while the file was written, nor of a file with none, which is
// damaged: those lose what a refusal keeps, as a later file does not bring in
// what is from before this one. No task outlives its workspace.
func (a *accountImport) orphan(workspaceID int64) bool {
	_, found := a.workspaces[workspaceID]
	return workspaceID != 0 && !found && len(a.workspaces) > 0 && !a.later(workspaceID)
}

// skipOrphans names what of kind is left of workspaces that are gone, in one
// line, or it would push out what else is left out.
func (a *accountImport) skipOrphans(kind string, names []string) {
	if len(names) > 0 {
		a.skip("%s of workspaces that are not in the file are left out: %s", kind, listed(names))
	}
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
	var orphans []string
	defer func() { a.skipOrphans("Presets", orphans) }()
	for _, p := range presets {
		what := fmt.Sprintf("preset %q", p.Name)
		if a.old(p.CreatedAt) {
			a.n.Unchanged++
			continue
		}
		if a.orphan(p.WorkspaceID) {
			orphans = append(orphans, fmt.Sprintf("%q", p.Name))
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
		a.rows.Presets = append(a.rows.Presets, entity.AccountImportPreset{
			ID:                  a.c.idgen.NextID(),
			AccountExportPreset: entity.AccountExportPreset{WorkspaceID: ws, Name: name, Body: p.Body, CreatedAt: a.at(p.CreatedAt)},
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
	var orphans []string
	defer func() { a.skipOrphans("Memories", orphans) }()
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
		if a.orphan(m.WorkspaceID) {
			orphans = append(orphans, fmt.Sprintf("%q", m.Name))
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
		a.rows.Memories = append(a.rows.Memories, entity.AccountImportMemory{
			ID:                  a.c.idgen.NextID(),
			AccountExportMemory: entity.AccountExportMemory{WorkspaceID: ws, Name: name, Content: m.Content, UpdatedAt: a.at(m.UpdatedAt)},
		})
	}
}

// planPanoDocs makes the docs' rows, held to the rules a saved doc is, and
// living from now as long as they did, or as a new doc does.
func (a *accountImport) planPanoDocs(docs []entity.AccountExportPanoDoc) {
	seen := map[int64]bool{}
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
		case held.Mine:
			a.n.Unchanged++
			continue
		case a.old(d.CreatedAt) && !a.missing(d.ID):
			a.n.Unchanged++
			continue
		case taken:
			a.hold(d.ID, &a.n.HeldPanoDocs, held)
			continue
		case a.later(d.ID):
			a.skip("%s is left out: %s", what, madeLater)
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
		d.Title, d.CreatedAt, d.UpdatedAt = title, a.at(d.CreatedAt), a.at(d.UpdatedAt)
		if d.TTLDays <= 0 {
			d.TTLDays = PanoDefaultTTLDays
		}
		d.TTLDays = min(d.TTLDays, PanoMaxTTLDays)
		a.rows.PanoDocs = append(a.rows.PanoDocs, entity.AccountImportPanoDoc{
			AccountExportPanoDoc: d, FileMarkdown: d.Markdown, Excerpt: panoExcerpt(d.Markdown), ChecklistDone: done, ChecklistTotal: total,
			ExpiresAt: a.now.AddDate(0, 0, d.TTLDays),
		})
		a.planFiles(entity.AccountImportFileKey{DocID: d.ID}, 0, d.Files, nil)
	}
}

// openTaskStatuses are those of work not yet done, which comes in blocked.
var openTaskStatuses = []string{"notstarted", "ongoing", "blocked"}

// pausedTaskStatus is the server's alone to set, and comes in as blocked.
const pausedTaskStatus = "paused"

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
	// taskHeld is left out as another account has it, or a task above it.
	taskHeld
	// taskRefused refuses the import, its problem added.
	taskRefused
)

// taskPlan plans the file's tasks, each once, a parent before its subtasks.
type taskPlan struct {
	a     *accountImport
	byID  map[int64]entity.AccountExportTask
	fates map[int64]taskFate
	// runs are when each parent's subtasks were made, to the microsecond, as
	// Postgres keeps it: true for one the account has.
	runs map[int64]map[int64]bool
}

// planTasks makes the rows of the tasks that come in, and their messages'.
// No task is its own ancestor.
func (a *accountImport) planTasks(tasks []entity.AccountExportTask) {
	p := &taskPlan{a: a, byID: make(map[int64]entity.AccountExportTask, len(tasks)), fates: map[int64]taskFate{}, runs: map[int64]map[int64]bool{}}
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
		p.settle(id)
	}
	a.skipUnstarted()
	a.planLinks(p)
}

// parentOf is the task of the file t is under, 0 for none: one that was
// deleted, or that is in another workspace, is no parent of t's here.
func (p *taskPlan) parentOf(t entity.AccountExportTask) int64 {
	if parent, ok := p.byID[t.ParentID]; ok && parent.WorkspaceID == t.WorkspaceID {
		return t.ParentID
	}
	return 0
}

// runsOf is p.runs of parent, with those the account has.
func (p *taskPlan) runsOf(parent int64) map[int64]bool {
	runs, ok := p.runs[parent]
	if !ok {
		runs = map[int64]bool{}
		for _, at := range p.a.state.Runs[parent] {
			runs[at.UnixMicro()] = true
		}
		p.runs[parent] = runs
	}
	return runs
}

// settle decides what comes of the task id, and first of its ancestors, from
// the top: each once, and in a loop, however deep a file nests them.
func (p *taskPlan) settle(id int64) {
	var line []int64
	seen := map[int64]bool{}
	for ; id != 0 && p.fates[id] == 0; id = p.parentOf(p.byID[id]) {
		if seen[id] {
			p.a.refuse("task %q is its own ancestor", p.byID[id].Title)
			for _, member := range line {
				p.fates[member] = taskRefused
			}
			return
		}
		seen[id] = true
		line = append(line, id)
	}
	for _, id := range slices.Backward(line) {
		p.fates[id] = p.decide(p.byID[id])
	}
}

// decide is what comes of t, its parent's fate known: it makes t's rows when
// t comes in.
func (p *taskPlan) decide(t entity.AccountExportTask) taskFate {
	a := p.a
	what := fmt.Sprintf("task %q", t.Title)
	held, taken := a.state.Tasks[t.ID]
	switch {
	case held.Mine:
		if !a.completeTask(t) {
			a.n.Unchanged++
		}
		return taskHere
	case a.old(idgen.Time(t.ID)) && !a.missing(t.ID):
		// Even when the account deleted it.
		a.n.Unchanged++
		return taskGone
	case a.later(t.ID):
		a.skip("%s is left out: %s", what, madeLater)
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
	// Held only when it would come in once it can.
	if taken {
		if p.parentOf(t) != 0 {
			if f := p.under(t, ws); f != taskNew {
				return f
			}
		}
		a.hold(t.ID, &a.n.HeldTasks, held)
		return taskHeld
	}
	m, unscheduled, ok := a.planTask(t)
	if !ok {
		return taskRefused
	}
	m.WorkspaceID, m.ParentID = ws, p.parentOf(t)
	if m.ParentID != 0 {
		if f := p.under(t, ws); f != taskNew {
			return f
		}
		// The scheduler writes a run once per parent and moment.
		runs, moment := p.runsOf(m.ParentID), m.CreatedAt.UnixMicro()
		switch here, twice := runs[moment]; {
		case here:
			a.skip("%s is left out: its parent here has another subtask created at the same moment", what)
			return taskSkipped
		case twice:
			a.refuse("%s: its parent has another subtask created at the same moment", what)
			return taskRefused
		}
		runs[moment] = false
	}
	if m.Status == "cron" {
		if text, ok := a.show(m.Body, m.EventID); ok {
			a.n.Schedules, a.scheduleTexts = append(a.n.Schedules, m.Title), append(a.scheduleTexts, text)
			a.scheduleTimes = append(a.scheduleTimes, fmt.Sprintf("%s, in %.*q", m.CronSchedule, workspaceNameMaxChars, a.placeName(t.WorkspaceID)))
		} else {
			m.Status, m.CronSchedule, m.CronDueAt, unscheduled = "blocked", "", 0, tooMuchText
		}
	}
	a.rows.Tasks = append(a.rows.Tasks, m)
	switch {
	case m.Status == "cron":
	case unscheduled != "":
		a.skip("the schedule of %s is left out, as %s: %.64s", what, unscheduled, t.CronSchedule)
	}
	for _, msg := range t.Messages {
		if msg.Sender != "human" && msg.Sender != "agent" {
			a.refuse("%s: a message's sender is %q, not human or agent", what, msg.Sender)
			continue
		}
		if hasNUL(msg.Text) {
			a.refuse("%s: a message holds a NUL character", what)
		}
	}
	a.n.Messages += len(t.Messages)
	a.planTaskFiles(t, p.parentOf(t))
	return taskNew
}

// under decides by t's parent, which has one, whether t may come into ws:
// taskNew under a coming task, or one of the account's in ws; any other fate
// is t's, said why.
func (p *taskPlan) under(t entity.AccountExportTask, ws int64) taskFate {
	a := p.a
	what := fmt.Sprintf("task %q", t.Title)
	switch p.fates[t.ParentID] {
	case taskNew:
		return taskNew
	case taskHere:
		if a.state.Tasks[t.ParentID].WorkspaceID == ws {
			return taskNew
		}
		a.skip("%s is left out: its parent task is in another of your workspaces", what)
	case taskGone:
		a.skip("%s is left out: its parent task is not in your account", what)
	case taskSkipped:
		a.skip("%s is left out: its parent task is", what)
	case taskHeld:
		a.hold(t.ID, &a.n.HeldTasks, a.state.Tasks[t.ParentID])
		return taskHeld
	default:
		// Its parent's problem is already named.
		return taskRefused
	}
	return taskSkipped
}

// planTask is t as it comes in, all but its workspace and parent, and why its
// schedule stays out, if it does; ok is false, with the problem added, when it
// cannot.
func (a *accountImport) planTask(t entity.AccountExportTask) (m entity.AccountImportTask, unscheduled string, ok bool) {
	what := fmt.Sprintf("task %q", t.Title)
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = entity.UntitledTaskTitle
	}
	status, cronSchedule := t.Status, t.CronSchedule
	if status == pausedTaskStatus {
		// Who it worked for had left, and nobody started it again.
		status = "blocked"
		if cronSchedule != "" {
			unscheduled = "it was paused"
		}
	}
	if len(cronSchedule) > cronScheduleMaxChars {
		// SQLite kept what Postgres has no room for.
		unscheduled = fmt.Sprintf("it is longer than %d characters", cronScheduleMaxChars)
	}
	switch {
	case utf8.RuneCountInString(title) > taskTitleMaxChars:
		a.refuse("%s: the title is longer than %d characters", what, taskTitleMaxChars)
		return m, "", false
	case hasNUL(t.Title, t.Body, t.CronSchedule):
		a.refuse("%s holds a NUL character", what)
		return m, "", false
	case !isValidTaskStatus(status):
		a.refuse("%s: %q is not a task status", what, status)
		return m, "", false
	case !agenttask.ValidAssignee(t.CreatedBy) || !agenttask.ValidAssignee(t.Assignee):
		a.refuse("%s: its creator and assignee are each human or agent", what)
		return m, "", false
	}
	if status == "cron" && unscheduled == "" && len(a.n.Schedules) == entity.AccountImportMaxSchedules {
		unscheduled = fmt.Sprintf("an import brings in up to %d schedules", entity.AccountImportMaxSchedules)
	}
	var due int64
	if status == "cron" && unscheduled == "" {
		if cronSchedule == "" {
			a.refuse("%s is scheduled with no schedule", what)
			return m, "", false
		}
		if err := schedule.ValidateCronSyntax(cronSchedule); err != nil {
			a.refuse("%s: %v", what, err)
			return m, "", false
		}
		// The minute it is now is the other server's to run.
		from := a.now.Add(time.Minute)
		if schedule.OneTime(cronSchedule) {
			// Its one minute may have passed: it is not due again in a year.
			from = a.at(t.UpdatedAt)
		}
		due = schedule.DueAt(cronSchedule, from)
		if due != 0 && due <= a.now.Unix() {
			// The other server ran it, or missed it: it must not run here too.
			due, unscheduled = 0, "its time has passed"
		}
	}
	if unscheduled != "" {
		cronSchedule = ""
		if status == "cron" {
			status = "blocked"
		}
	}
	if slices.Contains(openTaskStatuses, status) {
		status = "blocked"
	}
	t.Title, t.Status, t.CronSchedule = title, status, cronSchedule
	t.CreatedAt, t.UpdatedAt = a.at(t.CreatedAt), a.at(t.UpdatedAt)
	a.linkTask(what, &t)
	return entity.AccountImportTask{AccountExportTask: t, CronDueAt: due}, unscheduled, true
}

// planSettings makes the settings' rows: each group the importing person
// keeps, with the file's values for what they never set. A field they set to
// another value refuses a first import; after one it stays, and is named, as
// they may have changed what that import brought. What they agreed to be emailed about, they
// agreed to on another server: it stays out.
func (a *accountImport) planSettings(settings entity.AccountSettings) {
	for _, group := range sortedKeys(settings) {
		if group == entity.SettingsEmail {
			continue
		}
		rules, ok := accountSettingGroups[group]
		if !ok {
			a.refuse("%q is not a group of account settings", group)
			continue
		}
		stored := a.state.Settings[group]
		fields := map[string]string{}
		maps.Copy(fields, stored)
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
			case set && mine != value && !a.cutoff.IsZero():
				a.skip("your setting %s stays %q, not the file's %q", field, mine, value)
			case set && mine != value:
				a.refuse("setting %s: you have %q, the file %q", field, mine, value)
			case !set:
				fields[field] = value
				changed++
			}
		}
		if changed == 0 {
			continue
		}
		a.rows.Settings[group] = fields
		a.n.Settings += changed
	}
}
