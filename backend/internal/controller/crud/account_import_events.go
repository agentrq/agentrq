// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

const (
	// eventsCutoff is the cutoff of the events, triggers and workflows, kept
	// beside the add-ons' sections': an account that imported a file from
	// before exports had them still gets them from a later one. No add-on's
	// name has a dot.
	eventsCutoff = "core.events"
	// workflowLayoutMaxBytes is the largest layout an import reads: a larger
	// one is left out, and the page places the boxes itself.
	workflowLayoutMaxBytes = 256 << 10
)

// eventImport is what an import knows of the file's events, triggers and
// workflows once they are planned.
type eventImport struct {
	cutoff time.Time
	// events, triggers, workflows and steps are what each of the file's ids
	// is here; one that is missing is left out.
	events, triggers, workflows, steps map[int64]int64
	// names and flows are the file's events' and workflows', and starts the
	// start event here of each workflow here.
	names, flows map[int64]string
	starts       map[int64]int64
	// told are the events here, each with what it adds to the text of a task
	// that publishes it.
	told map[int64]toldEvent
	// targeted are the triggers into an add-on's target, for its section to
	// bring in.
	targeted []targetedTrigger
	// older are those from before the last file their section came in from.
	older []targetedTrigger
}

// toldEvent is an event, and the bytes as JSON of what it adds to a text. The
// text itself is made once it is shown: a file may have many large ones.
type toldEvent struct {
	entity.AccountExportEvent
	size int
}

// known is whether a record made as its id says is from before the last file
// that had events.
func (e *eventImport) known(id int64) bool {
	return !e.cutoff.IsZero() && !idgen.Time(id).After(e.cutoff)
}

// planEvents makes the rows of the events, triggers and workflows. None of
// them ever refuses the file: what cannot come in is left out and said so,
// and an event or workflow whose name the account has stays as it is, for
// what names it to use.
func (a *accountImport) planEvents(file *entity.AccountExport) {
	a.ev = eventImport{
		events: map[int64]int64{}, triggers: map[int64]int64{}, workflows: map[int64]int64{}, steps: map[int64]int64{},
		names: map[int64]string{}, flows: map[int64]string{}, starts: map[int64]int64{}, told: map[int64]toldEvent{},
	}
	if a.state.Last != nil {
		a.ev.cutoff = a.state.Last.Sections[eventsCutoff]
		a.older = olderImports(a.state.Last.Sections)
	}
	if a.again {
		// Only what each became here is asked: none comes in.
		a.ev.cutoff = a.now
		a.planEventRows(file.Events)
		a.planWorkflows(file.Workflows, nil)
		return
	}
	a.planEventRows(file.Events)
	a.planTriggers(file.Triggers)
	a.planWorkflows(file.Workflows, file.WorkflowSteps)
	a.n.Events, a.n.Triggers, a.n.Workflows = len(a.rows.Events), len(a.rows.Triggers), len(a.rows.Workflows)
}

func (a *accountImport) planEventRows(events []entity.AccountExportEvent) {
	here := make(map[string]entity.AccountExportEvent, len(a.state.Events))
	for _, e := range a.state.Events {
		here[e.Name] = e
		a.ev.tell(e)
	}
	for _, e := range events {
		mine, taken := here[e.Name]
		_, twice := a.ev.names[e.ID]
		a.ev.names[e.ID] = e.Name
		switch {
		case e.ID == 0 || twice:
			a.skip("event %q is left out: its id is missing, or another event's", e.Name)
		case taken:
			a.ev.events[e.ID] = mine.ID
			a.n.Unchanged++
			if mine.PayloadGuidelines != e.PayloadGuidelines && !a.ev.known(e.ID) {
				a.skip("event %q is here already and stays as it is, with your payload guidelines", e.Name)
			}
		case a.ev.known(e.ID):
			// Even when the account deleted it.
			a.n.Unchanged++
		case a.later(e.ID):
			a.skip("event %q is left out: %s", e.Name, madeLater)
		case !isValidResourceName(e.Name):
			a.skip("event %q is left out: it is not a name an event may have", e.Name)
		case hasNUL(e.PayloadGuidelines):
			a.skip("event %q is left out: it holds a NUL character", e.Name)
		default:
			id := a.c.idgen.NextID()
			a.ev.events[e.ID] = id
			e.ID = id
			here[e.Name] = e
			a.ev.tell(e)
			a.rows.Events = append(a.rows.Events, e)
		}
	}
}

// planWork is w as it comes in, naming the account's own event and workspace,
// or why it stays out. It runs no command unasked, whatever the file says.
func (a *accountImport) planWork(what string, w entity.AccountExportWork) (out entity.AccountExportWork, why string) {
	event, ok := a.ev.events[w.EventID]
	if !ok {
		return out, fmt.Sprintf("its event%s is not in your account", a.eventName(w.EventID))
	}
	workspace, why := a.workPlace(w.WorkspaceID)
	if why != "" {
		return out, why
	}
	title := strings.TrimSpace(w.Title)
	if why := badWork(title, w.Body); why != "" {
		return out, why
	}
	if !agenttask.ValidAssignee(w.Assignee) {
		return out, "its assignee is neither human nor agent"
	}
	if !agenttask.ValidAssignee(w.CreatedBy) {
		// Not known, as on older rows.
		w.CreatedBy = ""
	}
	if w.EmitEventID != 0 {
		emit, ok := a.ev.events[w.EmitEventID]
		if !ok {
			a.skip("%s publishes no event when its task is done: event%s is not in your account", what, a.eventName(w.EmitEventID))
		}
		w.EmitEventID = emit
	}
	if w.AllowAllCommands {
		a.skip("Allow all commands of %s is left out: turn it on here if you want it", what)
	}
	if w.Paused {
		a.skip("%s comes in paused, as whoever it worked for had left", what)
	}
	w.EventID, w.WorkspaceID, w.Title, w.AllowAllCommands = event, workspace, title, false
	return w, ""
}

// eventName names an event of the file in a sentence, "" for one it does not
// have.
func (a *accountImport) eventName(id int64) string {
	if name, ok := a.ev.names[id]; ok {
		return fmt.Sprintf(" %q", name)
	}
	return ""
}

// workPlace is where the tasks made in a workspace of the file are made here,
// or why they are not: an archived workspace and a fork take none.
func (a *accountImport) workPlace(id int64) (workspace int64, why string) {
	w, found := a.workspaces[id]
	if !found {
		return 0, "its workspace is not in the file"
	}
	if why, gone := a.unplaced[id]; gone {
		return 0, why
	}
	workspace, placed := a.dest[id]
	row := a.accountWorkspaces[workspace]
	switch {
	case !placed:
		// Its workspace is refused, and so is the file.
		return 0, "its workspace cannot come in"
	case w.ForkOfID != 0 || row.ForkOfID != 0:
		return 0, fmt.Sprintf("its workspace, %q, is a fork", w.Name)
	case w.ArchivedAt != nil || row.Archived:
		return 0, fmt.Sprintf("its workspace, %q, is archived", w.Name)
	}
	return workspace, ""
}

// tooManyTriggers is why a trigger past those a person is shown stays out.
var tooManyTriggers = fmt.Sprintf("an import brings in up to %d triggers", entity.AccountImportMaxTriggers)

// tooManySteps is the same of a workflow's step.
var tooManySteps = fmt.Sprintf("an import brings in up to %d workflow steps", entity.AccountImportMaxSteps)

// tooMuchText is why what runs here stays out when its text cannot be shown.
var tooMuchText = fmt.Sprintf("the texts of an import's triggers, workflow steps and scheduled tasks are up to %d MB together", entity.AccountImportMaxShownText>>20)

// notApproved is why an import that would run, or bring in, other than what was
// approved is refused.
const notApproved = "what it would run here, or tell your agents, is not what you approved: time has passed, or your account has changed. Import the file again, and read what it says"

// publishing is what an agent is told of publishing e, as the scheduler and
// the event's triggers write it. The task has no id yet.
func publishing(e entity.AccountExportEvent) string {
	return eventinstruction.Build(eventinstruction.Params{EventName: e.Name, TaskID: "the task's id", PayloadGuidelines: e.PayloadGuidelines})
}

// tell keeps e, an event here, for show.
func (ev *eventImport) tell(e entity.AccountExportEvent) {
	size := len(e.PayloadGuidelines)
	if size <= entity.AccountImportMaxShownText {
		size = entity.ShownSize(publishing(e))
	}
	ev.told[e.ID] = toldEvent{AccountExportEvent: e, size: size}
}

// show is all an agent is told by work of that body that publishes the event,
// 0 for none, and whether the person can be shown it with all before it.
func (a *accountImport) show(body string, event int64) (string, bool) {
	return a.showOf(&a.shown, entity.AccountImportMaxShownText, body, event)
}

// showOf is show with a limit of its own, of which shown bytes are taken.
func (a *accountImport) showOf(shown *int, limit int, body string, event int64) (string, bool) {
	added := a.ev.told[event]
	size := entity.ShownSize(body) + added.size
	if *shown+size > limit {
		return "", false
	}
	*shown += size
	return body + publishing(added.AccountExportEvent), true
}

// approval stands for all that would run here, or be completed, and for texts,
// what agentTexts answers, as the person is shown them, "" for nothing.
func (a *accountImport) approval(texts []entity.AccountImportText) string {
	if len(a.n.ActiveTriggers)+len(a.n.ActiveSteps)+len(a.n.Schedules)+len(a.n.CompletedTasks)+len(a.n.CompletedWorkspaces)+len(texts) == 0 {
		return ""
	}
	// Written to the sum one by one: together they may be most of the file.
	sum := sha256.New()
	out := json.NewEncoder(sum)
	_ = out.Encode([][]string{a.n.ActiveTriggers, a.triggerTexts, a.n.ActiveSteps, a.stepTexts, a.n.Schedules, a.scheduleTimes, a.scheduleTexts, a.n.CompletedTasks, a.completedTexts, a.n.CompletedWorkspaces}) // strings cannot fail
	for _, t := range texts {
		_ = out.Encode([]string{string(t.Kind), t.Title})
		_, _ = fmt.Fprintf(sum, "%x\n", sha256.Sum256([]byte(t.Text)))
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}

// placeName is the name here of a workspace of the file, which the file may
// give another.
func (a *accountImport) placeName(id int64) string {
	if row := a.accountWorkspaces[a.dest[id]]; row.ID != 0 {
		return row.Name
	}
	return a.workspaces[id].Name
}

func (a *accountImport) planTriggers(triggers []entity.AccountExportTrigger) {
	seen := make(map[int64]bool, len(triggers))
	for _, t := range triggers {
		what := fmt.Sprintf("trigger %q", t.Title)
		twice := seen[t.ID]
		seen[t.ID] = true
		switch {
		case t.ID == 0 || twice:
			a.skip("%s is left out: its id is missing, or another trigger's", what)
			continue
		case t.TargetKind != "":
			a.planTargeted(what, t)
			continue
		case a.state.Triggers[t.ID] || a.ev.known(t.ID):
			a.n.Unchanged++
			continue
		case a.later(t.ID):
			a.skip("%s is left out: %s", what, madeLater)
			continue
		}
		w, why := a.planWork(what, t.AccountExportWork)
		if why != "" {
			a.skip("%s is left out: %s", what, why)
			continue
		}
		if len(a.n.ActiveTriggers) == entity.AccountImportMaxTriggers {
			a.skip("%s is left out: %s", what, tooManyTriggers)
			continue
		}
		text, ok := a.show(w.Body, w.EmitEventID)
		if !ok {
			a.skip("%s is left out: %s", what, tooMuchText)
			continue
		}
		a.triggerTexts = append(a.triggerTexts, text)
		a.n.ActiveTriggers = append(a.n.ActiveTriggers, runs(w.Title, a.ev.names[t.EventID], "", a.placeName(t.WorkspaceID))+waits(w.Paused))
		id := a.c.idgen.NextID()
		a.ev.triggers[t.ID] = id
		a.rows.Triggers = append(a.rows.Triggers, entity.AccountExportTrigger{ID: id, AccountExportWork: w})
	}
}

// targetedTrigger is a trigger of the file into an add-on's target: checked,
// with its own id and its target's as the file has them. The add-on's section
// says only where it goes, so what is shown is what is written.
type targetedTrigger struct {
	entity.AccountExportTrigger
	// event is its event's name.
	event string
	// section is the one it is given to.
	section string
}

// planTargeted keeps t for its add-on's section, or says why it stays out.
func (a *accountImport) planTargeted(what string, t entity.AccountExportTrigger) {
	event, ok := a.ev.events[t.EventID]
	title := strings.TrimSpace(t.Title)
	why := badWork(title, t.Body)
	if !ok {
		why = fmt.Sprintf("its event%s is not in your account", a.eventName(t.EventID))
	}
	switch {
	case a.state.Triggers[t.ID] || why != "" && a.ev.known(t.ID):
		a.n.Unchanged++
	case a.later(t.ID):
		a.skip("%s is left out: %s", what, madeLater)
	case why != "":
		a.skip("%s is left out: %s", what, why)
	default:
		a.ev.targeted = append(a.ev.targeted, targetedTrigger{event: a.ev.names[t.EventID], AccountExportTrigger: entity.AccountExportTrigger{
			ID: t.ID, TargetKind: t.TargetKind, TargetID: t.TargetID,
			AccountExportWork: entity.AccountExportWork{EventID: event, Title: title, Body: t.Body, Paused: t.Paused},
		}})
	}
}

// giveTargeted has each trigger into an add-on's target go to its section,
// but for one from before the last file that section came in from.
func (a *accountImport) giveTargeted(cutoffs map[string]time.Time) {
	running := len(a.n.ActiveTriggers)
	given := a.ev.targeted[:0]
	for _, t := range a.ev.targeted {
		what := fmt.Sprintf("trigger %q", t.Title)
		for _, s := range a.c.addOns.AccountData {
			if _, read := a.section(s); read && s.TriggerKind == t.TargetKind {
				t.section = s.Name
			}
		}
		switch cutoff := cutoffs[t.section]; {
		case t.section == "" && a.ev.known(t.ID):
			a.n.Unchanged++
			continue
		case t.section != "" && !cutoff.IsZero() && !idgen.Time(t.ID).After(cutoff):
			a.ev.older = append(a.ev.older, t)
			continue
		case t.section == "":
			a.skip("%s is left out: it starts work in a %.32q, which this server cannot bring in; make it again here", what, t.TargetKind)
			continue
		case running == entity.AccountImportMaxTriggers:
			a.skip("%s is left out: %s", what, tooManyTriggers)
			continue
		}
		if _, ok := a.show(t.Body, 0); !ok {
			a.skip("%s is left out: %s", what, tooMuchText)
			continue
		}
		running++
		given = append(given, t)
	}
	a.ev.targeted = given
}

// triggersOf are the triggers given to the section of that name.
func (a *accountImport) triggersOf(section string) []addon.AccountDataTrigger {
	var out []addon.AccountDataTrigger
	for _, t := range a.ev.targeted {
		if t.section == section {
			out = append(out, addon.AccountDataTrigger{ID: t.ID, EventID: t.EventID, TargetKind: t.TargetKind, TargetID: t.TargetID, Title: t.Title, Body: t.Body, Paused: t.Paused})
		}
	}
	return out
}

// settleTargeted takes the triggers a section brings in, once all are checked,
// into what the person is shown, and leaves the others out.
func (a *accountImport) settleTargeted() {
	for _, t := range a.ev.older {
		// A target this import makes was not here for the trigger to come in to.
		if idgen.Time(a.sections[t.section].IDs[t.TargetID]).Before(a.now.Truncate(time.Millisecond)) {
			a.n.Unchanged++
			continue
		}
		a.skip("trigger %q does not come in: it is older than a file you imported before, and the %s it starts work in comes in only now; make it again, unless you have it here already", t.Title, t.TargetKind)
	}
	for _, t := range a.ev.targeted {
		what := fmt.Sprintf("trigger %q", t.Title)
		target, comes := a.sections[t.section].Triggers[t.ID]
		if !comes {
			a.skip("%s is left out: the %s it starts work in does not come in; make it again once the %s is here, as no later file brings it in", what, t.TargetKind, t.TargetKind)
			continue
		}
		a.n.Triggers++
		if t.Paused {
			a.skip("%s comes in paused, as whoever it worked for had left", what)
		}
		a.triggerTexts = append(a.triggerTexts, t.Body)
		a.n.ActiveTriggers = append(a.n.ActiveTriggers, runs(t.Title, t.event, t.TargetKind, target.Name)+waits(t.Paused))
	}
}

// holdTargeted is why what a section answers of its triggers cannot be: one
// it was not given, or, once it was checked, not what the person was shown.
func (a *accountImport) holdTargeted(section string, checked, answered map[int64]addon.AccountDataTarget, writing bool) error {
	given := map[int64]bool{}
	for _, t := range a.ev.targeted {
		if t.section == section {
			given[t.ID] = true
		}
	}
	same := !writing || len(checked) == len(answered)
	for id, target := range answered {
		if !given[id] {
			return &entity.AccountImportRefused{Problems: []string{fmt.Sprintf("its %s name a trigger that is not among the file's triggers", section)}}
		}
		was, shown := checked[id]
		if writing && (!shown || was.Name != target.Name || target.ID == 0) {
			same = false
		}
	}
	if !same {
		return &entity.AccountImportRefused{Problems: []string{fmt.Sprintf("its %s would bring in other triggers than those shown", section)}}
	}
	return nil
}

// targetedRows are the triggers that came in with the sections, as they are
// written.
func (a *accountImport) targetedRows() []entity.AccountExportTrigger {
	var out []entity.AccountExportTrigger
	for _, t := range a.ev.targeted {
		if target, comes := a.sections[t.section].Triggers[t.ID]; comes {
			row := t.AccountExportTrigger
			row.ID, row.TargetID = a.c.idgen.NextID(), target.ID
			out = append(out, row)
		}
	}
	return out
}

// runs is a trigger that makes work here, as whoever approves the import
// reads it: quoted, so no title passes for another place.
func runs(title, event, kind, place string) string {
	where := fmt.Sprintf("%.*q", workspaceNameMaxChars, place)
	switch {
	case place == "":
		where = "a " + kind
	case kind != "":
		where = kind + " " + where
	}
	return fmt.Sprintf("%q, on event %q, in %s", title, event, where)
}

// waits is what is said of work that comes in paused: somebody may start it
// later, by its title alone.
func waits(paused bool) string {
	if paused {
		return ", paused"
	}
	return ""
}

// badWork is why the title and body of what makes work cannot be, "" when
// they can.
func badWork(title, body string) string {
	switch {
	case title == "" || utf8.RuneCountInString(title) > taskTitleMaxChars:
		return fmt.Sprintf("its title is empty, or longer than %d characters", taskTitleMaxChars)
	case hasNUL(title, body):
		return "it holds a NUL character"
	}
	return ""
}

func (a *accountImport) planWorkflows(workflows []entity.AccountExportWorkflow, steps []entity.AccountExportWorkflowStep) {
	here := make(map[string]entity.AccountExportWorkflow, len(a.state.Workflows))
	for _, w := range a.state.Workflows {
		here[w.Name] = w
		a.ev.starts[w.ID] = w.StartEventID
	}
	of := map[int64][]entity.AccountExportWorkflowStep{}
	for _, s := range steps {
		of[s.WorkflowID] = append(of[s.WorkflowID], s)
	}
	for _, w := range workflows {
		what := fmt.Sprintf("workflow %q", w.Name)
		mine, taken := here[w.Name]
		_, twice := a.ev.flows[w.ID]
		a.ev.flows[w.ID] = w.Name
		switch {
		case w.ID == 0 || twice:
			a.skip("%s is left out: its id is missing, or another workflow's", what)
			continue
		case taken:
			a.ev.workflows[w.ID] = mine.ID
			a.n.Unchanged++
			if !a.ev.known(w.ID) {
				a.skip("%s is left out: you have one by that name, which stays as it is", what)
			}
			continue
		case a.ev.known(w.ID):
			a.n.Unchanged++
			continue
		case a.later(w.ID):
			a.skip("%s is left out: %s", what, madeLater)
			continue
		case !isValidResourceName(w.Name):
			a.skip("%s is left out: it is not a name a workflow may have", what)
			continue
		case hasNUL(w.Description):
			a.skip("%s is left out: it holds a NUL character", what)
			continue
		case a.ev.loops(of[w.ID]):
			a.skip("%s is left out: its steps go round in a circle", what)
			continue
		}
		start, ok := a.ev.events[w.StartEventID]
		if !ok && w.StartEventID != 0 {
			a.skip("%s has no start event: event%s is not in your account", what, a.eventName(w.StartEventID))
		}
		id := a.c.idgen.NextID()
		if why := a.planSteps(what, id, of[w.ID]); why != "" {
			a.skip("%s is left out, with its steps: %s", what, why)
			continue
		}
		a.ev.workflows[w.ID], a.ev.starts[id] = id, start
		w.ID, w.StartEventID, w.Layout = id, start, a.planLayout(w.Layout)
		here[w.Name] = w
		a.rows.Workflows = append(a.rows.Workflows, w)
	}
}

// planSteps makes the rows of the steps of the workflow here. When one cannot
// be shown it makes none, and says why: a chain short of a link would stop
// there, and its name be taken here.
func (a *accountImport) planSteps(of string, workflow int64, steps []entity.AccountExportWorkflowStep) (why string) {
	rows, active, shown := len(a.rows.WorkflowSteps), len(a.n.ActiveSteps), a.shown
	for _, s := range steps {
		if why := a.planStep(of, workflow, s); why != "" {
			a.rows.WorkflowSteps, a.n.ActiveSteps, a.stepTexts, a.shown = a.rows.WorkflowSteps[:rows], a.n.ActiveSteps[:active], a.stepTexts[:active], shown
			return why
		}
	}
	return ""
}

// planStep makes the row of a step, or says why it cannot be shown.
func (a *accountImport) planStep(of string, workflow int64, s entity.AccountExportWorkflowStep) (unshown string) {
	what := fmt.Sprintf("step %q of %s", s.Title, of)
	if s.ID == 0 || a.ev.steps[s.ID] != 0 {
		a.skip("%s is left out: its id is missing, or another step's", what)
		return ""
	}
	if a.later(s.ID) {
		a.skip("%s is left out: %s", what, madeLater)
		return ""
	}
	w, why := a.planWork(what, s.AccountExportWork)
	if why != "" {
		a.skip("%s is left out: %s", what, why)
		return ""
	}
	if len(a.n.ActiveSteps) == entity.AccountImportMaxSteps {
		return tooManySteps
	}
	text, ok := a.show(w.Body, w.EmitEventID)
	if !ok {
		return tooMuchText
	}
	a.stepTexts = append(a.stepTexts, text)
	a.n.ActiveSteps = append(a.n.ActiveSteps, runs(w.Title, a.ev.names[s.EventID], "", a.placeName(s.WorkspaceID))+", of "+of+waits(w.Paused))
	id := a.c.idgen.NextID()
	a.ev.steps[s.ID] = id
	a.rows.WorkflowSteps = append(a.rows.WorkflowSteps, entity.AccountExportWorkflowStep{ID: id, WorkflowID: workflow, AccountExportWork: w})
	return ""
}

// loops is whether a run through steps, which name the file's events, could
// come back to one it was at, which no workflow may: by the events here, as
// two of the file's may be one. It takes away each event nothing leads to,
// until none is left or the rest go round.
func (e *eventImport) loops(steps []entity.AccountExportWorkflowStep) bool {
	into, next := map[int64]int{}, map[int64][]int64{}
	for _, s := range steps {
		if on, emits := e.events[s.EventID], e.events[s.EmitEventID]; on != 0 && emits != 0 {
			into[emits]++
			next[on] = append(next[on], emits)
		}
	}
	var free []int64
	for event := range next {
		if into[event] == 0 {
			free = append(free, event)
		}
	}
	for len(free) > 0 {
		event := free[len(free)-1]
		free = free[:len(free)-1]
		for _, to := range next[event] {
			if into[to]--; into[to] == 0 {
				free = append(free, to)
			}
		}
		delete(next, event)
	}
	return len(next) > 0
}

// planLayout is a workflow's layout with the ids here, nil for none: what it
// says of a box that stayed out goes, and the page places the rest itself.
func (a *accountImport) planLayout(layout json.RawMessage) json.RawMessage {
	type place struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	var boxes map[string]place
	if len(layout) > workflowLayoutMaxBytes || json.Unmarshal(layout, &boxes) != nil {
		return nil
	}
	became := map[string]map[int64]int64{"event": a.ev.events, "global-event": a.ev.events, "global": a.ev.triggers, "step": a.ev.steps}
	out := map[string]place{}
	for key, at := range boxes {
		kind, id, _ := strings.Cut(key, ":")
		if here := became[kind][monoflake.IDFromBase62(id).Int64()]; here != 0 {
			out[kind+":"+monoflake.ID(here).String()] = at
		}
	}
	if len(out) == 0 {
		return nil
	}
	b, _ := json.Marshal(out) // finite numbers, as JSON has no other: it cannot fail
	return b
}

// linkTask has t name the events and the workflow here, each by itself: a
// task made by a workflow's last step names it with no event, and one whose
// workflow is gone still publishes its event. A task still to be done that
// loses either says so; of one that is over it is history.
func (a *accountImport) linkTask(what string, t *entity.AccountExportTask) {
	event, workflow, kind := t.EventID, t.WorkflowID, t.CompletionTriggerType
	eventHere, workflowHere := a.ev.events[event], a.ev.workflows[workflow]
	if kind == entity.CompletionTriggerWorkflow {
		// It starts the workflow, with whatever event that starts on here.
		if start := a.ev.starts[workflowHere]; start != 0 {
			eventHere = start
		} else {
			workflowHere, kind = 0, entity.CompletionTriggerEvent
		}
	}
	t.FromEventID, t.EventID, t.WorkflowID = a.ev.events[t.FromEventID], eventHere, workflowHere
	t.CompletionTriggerType, t.WorkflowDepth = entity.CompletionTriggerNone, max(t.WorkflowDepth, 0)
	if eventHere != 0 && (kind == entity.CompletionTriggerEvent || kind == entity.CompletionTriggerWorkflow) {
		t.CompletionTriggerType = kind
	}
	if isOver(t.Status) {
		return
	}
	// What the file does not have did nothing there either.
	if _, named := a.ev.names[event]; named && eventHere == 0 {
		a.skip("%s no longer publishes event%s when it is done: it is not in your account", what, a.eventName(event))
	}
	if name, named := a.ev.flows[workflow]; named && workflowHere == 0 {
		a.skip("%s no longer leads on to workflow %q: it is not in your account, or has no start event here", what, name)
	}
}

// eventIDsMade holds the file's ids of events, triggers and workflows, and
// those a task names, to bad, as checkIDs does all others.
func eventIDsMade(file *entity.AccountExport, bad func(what string, ids ...int64)) {
	for _, e := range file.Events {
		bad(fmt.Sprintf("event %q", e.Name), e.ID)
	}
	work := func(what string, w entity.AccountExportWork, ids ...int64) {
		bad(fmt.Sprintf("%s %q", what, w.Title), append(ids, w.EventID, w.EmitEventID, w.WorkspaceID)...)
	}
	for _, t := range file.Triggers {
		work("trigger", t.AccountExportWork, t.ID)
	}
	for _, w := range file.Workflows {
		bad(fmt.Sprintf("workflow %q", w.Name), w.ID, w.StartEventID)
	}
	for _, s := range file.WorkflowSteps {
		work("workflow step", s.AccountExportWork, s.ID, s.WorkflowID)
	}
}
