// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Monday's events, and what follows from them.
var (
	evDeployed = mfID(mon09, 101)
	evTested   = mfID(mon09, 102)
	evTrigger  = mfID(mon09, 103)
	evRelease  = mfID(mon09, 104)
	evStep     = mfID(mon09, 105)
	evStep2    = mfID(mon09, 106)
)

func evWork(event, emit, ws int64, title string) entity.AccountExportWork {
	return entity.AccountExportWork{EventID: event, EmitEventID: emit, WorkspaceID: ws, Title: title, Body: "{{EVENT_PAYLOAD}}", Assignee: "agent", CreatedBy: "human"}
}

// eventsFile is Monday's, with two events, a trigger on one that publishes the
// other, and a workflow of two steps.
func eventsFile() *entity.AccountExport {
	f := mondayFile()
	f.HasEvents = true
	f.Events = []entity.AccountExportEvent{{ID: evDeployed, Name: "deployed", PayloadGuidelines: "the version"}, {ID: evTested, Name: "tested"}}
	f.Triggers = []entity.AccountExportTrigger{{ID: evTrigger, AccountExportWork: evWork(evDeployed, evTested, monSite, " Test it ")}}
	f.Workflows = []entity.AccountExportWorkflow{{ID: evRelease, Name: "release", Description: "d", StartEventID: evDeployed}}
	f.WorkflowSteps = []entity.AccountExportWorkflowStep{
		{ID: evStep, WorkflowID: evRelease, AccountExportWork: evWork(evDeployed, evTested, monSite, "Test")},
		{ID: evStep2, WorkflowID: evRelease, AccountExportWork: evWork(evTested, 0, monSup, "Tell")},
	}
	return f
}

func rowsOf[T any](t *testing.T, e *importEnv) []T {
	t.Helper()
	var rows []T
	if err := e.db.Order("id asc").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func skipped(t *testing.T, n entity.AccountImported, want ...string) {
	t.Helper()
	if len(n.Skipped) != len(want) {
		t.Fatalf("left out %d:\n%s\nwant %d", len(n.Skipped), strings.Join(n.Skipped, "\n"), len(want))
	}
	for i := range want {
		if !strings.Contains(n.Skipped[i], want[i]) {
			t.Errorf("left out %q, want it to say %q", n.Skipped[i], want[i])
		}
	}
}

func TestImportAccountData_EventsComeInNamingTheAccountsOwn(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	key := func(kind string, id int64) string { return kind + ":" + monoflake.ID(id).String() }
	f.Workflows[0].Layout, _ = json.Marshal(map[string]any{
		key("event", evDeployed): map[string]any{"x": 1.5, "y": 2, "evil": "x"}, key("global-event", evTested): map[string]any{"x": 3, "y": 0},
		key("global", evTrigger): map[string]any{"x": 4, "y": 0}, key("step", evStep2): map[string]any{"x": 5, "y": 0},
		key("step", monFix): map[string]any{"x": 6, "y": 0}, "other": map[string]any{"x": 7, "y": 0},
	})
	f.Tasks[0].CompletionTriggerType, f.Tasks[0].EventID, f.Tasks[0].WorkflowID = entity.CompletionTriggerWorkflow, evDeployed, evRelease
	f.Tasks[1].EventID, f.Tasks[1].CompletionTriggerType, f.Tasks[1].FromEventID, f.Tasks[1].WorkflowDepth = evTested, entity.CompletionTriggerEvent, evDeployed, -3
	n, err := e.c.ImportAccountData(context.Background(), entity.AccountImportRequest{UserID: impUser, PersonID: 77, JobID: 1, File: f, Approved: e.approved(context.Background(), impUser, f)})
	if err != nil {
		t.Fatal(err)
	}
	if n.Events != 2 || n.Triggers != 1 || n.Workflows != 1 || !reflect.DeepEqual(n.ActiveTriggers, []string{`"Test it", on event "deployed", in "Site"`}) {
		t.Errorf("imported %+v", n)
	}
	skipped(t, n)
	events, triggers := rowsOf[model.Event](t, e), rowsOf[model.EventTrigger](t, e)
	flows, steps := rowsOf[model.Workflow](t, e), rowsOf[model.WorkflowStep](t, e)
	var site model.Workspace
	e.db.Where("name = ?", "Site").Take(&site)
	if len(events) != 2 || events[0].ID == evDeployed || events[0].Name != "deployed" || events[0].PayloadGuidelines != "the version" || events[0].UserID != impUser {
		t.Fatalf("events %+v", events)
	}
	deployed, tested := events[0].ID, events[1].ID
	if len(triggers) != 1 || triggers[0].ID == evTrigger {
		t.Fatalf("triggers %+v", triggers)
	}
	got := triggers[0]
	got.CreatedAt, got.UpdatedAt = time.Time{}, time.Time{}
	if want := (model.EventTrigger{ID: got.ID, UserID: impUser, EventID: deployed, EmitEventID: tested, WorkspaceID: site.ID, Title: "Test it", Body: "{{EVENT_PAYLOAD}}",
		Assignee: "agent", CreatedBy: "human", MadeForUserID: 77, ChangedForUserID: 77}); got != want {
		t.Errorf("trigger %+v\nwant %+v", got, want)
	}
	if len(flows) != 1 || flows[0].StartEventID != deployed || flows[0].Description != "d" || flows[0].UserID != impUser {
		t.Fatalf("workflows %+v", flows)
	}
	if len(steps) != 2 || steps[0].WorkflowID != flows[0].ID || steps[0].EventID != deployed || steps[0].EmitEventID != tested || steps[0].WorkspaceID != site.ID ||
		steps[1].WorkspaceID != impSupervisor || steps[1].EventID != tested || steps[1].MadeForUserID != 77 {
		t.Errorf("steps %+v", steps)
	}
	var layout map[string]map[string]float64
	if err := json.Unmarshal(flows[0].Layout, &layout); err != nil {
		t.Fatal(err)
	}
	if want := map[string]map[string]float64{
		key("event", deployed): {"x": 1.5, "y": 2}, key("global-event", tested): {"x": 3, "y": 0}, key("global", got.ID): {"x": 4, "y": 0}, key("step", steps[1].ID): {"x": 5, "y": 0},
	}; !reflect.DeepEqual(layout, want) {
		t.Errorf("layout %v\nwant %v", layout, want)
	}
	if fix := taskNamed(t, e, "Fix"); fix.EventID != deployed || fix.WorkflowID != flows[0].ID || fix.CompletionTriggerType != entity.CompletionTriggerWorkflow {
		t.Errorf("Fix publishes %+v", fix)
	}
	if part := taskNamed(t, e, "Part"); part.EventID != tested || part.WorkflowID != 0 || part.CompletionTriggerType != entity.CompletionTriggerEvent || part.TriggerID != deployed || part.WorkflowDepth != 0 {
		t.Errorf("Part publishes %+v", part)
	}

	// A later file brings in only what is new, on what came in before.
	f = eventsFile()
	f.ExportedAt = tue10
	f.Events = append(f.Events, entity.AccountExportEvent{ID: mfID(mon12, 101), Name: "shipped"})
	f.Triggers = append(f.Triggers, entity.AccountExportTrigger{ID: mfID(mon12, 103), AccountExportWork: evWork(evTested, mfID(mon12, 101), monSite, "Ship")})
	late := cutoffTask(tueNew, monSite, 0, "New", mon12)
	late.EventID, late.WorkflowID, late.CompletionTriggerType = evDeployed, evRelease, entity.CompletionTriggerWorkflow
	f.Tasks = append(f.Tasks, late)
	n, err = e.bring(context.Background(), impUser, 2, f)
	if err != nil || n.Events != 1 || n.Triggers != 1 || n.Workflows != 0 {
		t.Fatalf("Tuesday imported %+v, %v", n, err)
	}
	skipped(t, n)
	if task := taskNamed(t, e, "New"); task.EventID != deployed || task.WorkflowID != flows[0].ID {
		t.Errorf("New publishes %+v, want what Monday's file brought in", task)
	}
}

// A file of a server from before exports had events leaves them to a later
// one.
func TestImportAccountData_EventsHaveACutoffOfTheirOwn(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
		t.Fatal(err)
	}
	f := eventsFile()
	f.ExportedAt = tue10
	n, err := e.bring(ctx, impUser, 2, f)
	if err != nil || n.Events != 2 || n.Triggers != 1 || n.Workflows != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	// What the account deleted since does not come back.
	for _, m := range []any{&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}} {
		e.db.Where("1 = 1").Delete(m)
	}
	f = eventsFile()
	f.ExportedAt = tue10.Add(time.Hour)
	f.Tasks = append(f.Tasks, cutoffTask(mfID(tue10.Add(time.Minute), 1), monSite, 0, "Newest", tue10))
	f.Triggers = append(f.Triggers, entity.AccountExportTrigger{ID: mfID(tue10.Add(time.Minute), 3), AccountExportWork: evWork(evDeployed, 0, monSite, "Late")})
	n, err = e.bring(ctx, impUser, 3, f)
	if err != nil || n.Events+n.Triggers+n.Workflows != 0 || n.Tasks != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `trigger "Late" is left out: its event "deployed" is not in your account`)
}

// What the account has by a name stays as it is, and what names it in the
// file uses it.
func TestImportAccountData_AnEventOrWorkflowOfATakenName(t *testing.T) {
	e := newCutoffEnv(t)
	for _, r := range []any{
		&model.Event{ID: 501, UserID: impUser, Name: "deployed", PayloadGuidelines: "mine"}, &model.Event{ID: 502, UserID: 9, Name: "tested"},
		&model.Workflow{ID: 503, UserID: impUser, Name: "release", StartEventID: 501}, &model.Workflow{ID: 504, UserID: impUser, Name: "empty"},
		&model.EventTrigger{ID: evTrigger, UserID: impUser, EventID: 501, WorkspaceID: impSupervisor, Title: "Test it"},
	} {
		if err := e.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := eventsFile()
	f.Workflows = append(f.Workflows, entity.AccountExportWorkflow{ID: mfID(mon09, 120), Name: "empty", StartEventID: evDeployed})
	for i, workflow := range []int64{evRelease, mfID(mon09, 120)} {
		f.Tasks[i].Status, f.Tasks[i].EventID, f.Tasks[i].WorkflowID, f.Tasks[i].CompletionTriggerType = "ongoing", evTested, workflow, entity.CompletionTriggerWorkflow
	}
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Events != 1 || n.Triggers != 0 || n.Workflows != 0 || n.Unchanged != 4 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `event "deployed" is here already and stays as it is`, `workflow "release" is left out: you have one by that name`, `workflow "empty" is left out`,
		`task "Part" no longer leads on to workflow "empty": it is not in your account, or has no start event here`)
	if got := rowsOf[model.Event](t, e); got[0].PayloadGuidelines != "mine" {
		t.Errorf("the account's event became %+v", got[0])
	}
	if fix := taskNamed(t, e, "Fix"); fix.WorkflowID != 503 || fix.EventID != 501 {
		t.Errorf("Fix publishes %+v, want the account's workflow and its start", fix)
	}
	if part := taskNamed(t, e, "Part"); part.WorkflowID != 0 || part.EventID != rowsOf[model.Event](t, e)[2].ID || part.CompletionTriggerType != entity.CompletionTriggerEvent {
		t.Errorf("Part publishes %+v, want its event still", part)
	}
	if len(rowsOf[model.WorkflowStep](t, e)) != 0 {
		t.Error("steps came into the account's own workflow")
	}
}

// Nothing of a file switches on commands that run unasked, and a trigger
// that waited still waits.
func TestImportAccountData_NoTriggerOrStepComesInWithAllowAll(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	f.Triggers[0].AllowAllCommands, f.Triggers[0].Paused, f.Triggers[0].CreatedBy = true, true, "root"
	f.WorkflowSteps[0].AllowAllCommands, f.WorkflowSteps[1].Paused = true, true
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Triggers != 1 || !reflect.DeepEqual(n.ActiveTriggers, []string{`"Test it", on event "deployed", in "Site", paused`}) {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `Allow all commands of trigger " Test it " is left out`, `trigger " Test it " comes in paused`, `Allow all commands of step "Test" of workflow "release"`, `step "Tell" of workflow "release" comes in paused`)
	trigger, steps := rowsOf[model.EventTrigger](t, e)[0], rowsOf[model.WorkflowStep](t, e)
	if trigger.AllowAllCommands || trigger.Status != "paused" || trigger.CreatedBy != "" || steps[0].AllowAllCommands || steps[0].Status != "" || steps[1].Status != "paused" {
		t.Errorf("trigger %+v, steps %+v", trigger, steps)
	}
}

// Each thing that cannot come in is left out and said so; none refuses the
// file.
func TestImportAccountData_WhatOfEventsStaysOut(t *testing.T) {
	archived := mon09
	during := mfID(mon10.Add(time.Second), 1)
	fork, old, gone := mfID(mon08, 11), mfID(mon08, 12), mfID(mon08, 13)
	trigger := func(id int64, change func(*entity.AccountExportTrigger)) func(*entity.AccountExport) {
		return func(f *entity.AccountExport) {
			tr := entity.AccountExportTrigger{ID: id, AccountExportWork: evWork(evDeployed, 0, monSite, "X")}
			change(&tr)
			f.Triggers = append(f.Triggers, tr)
		}
	}
	workflow := func(change func(*entity.AccountExportWorkflow)) func(*entity.AccountExport) {
		return func(f *entity.AccountExport) {
			w := entity.AccountExportWorkflow{ID: mfID(mon09, 130), Name: "extra"}
			change(&w)
			f.Workflows = append(f.Workflows, w)
		}
	}
	step := func(change func(*entity.AccountExportWorkflowStep)) func(*entity.AccountExport) {
		return func(f *entity.AccountExport) {
			s := entity.AccountExportWorkflowStep{ID: mfID(mon09, 131), WorkflowID: evRelease, AccountExportWork: evWork(evDeployed, 0, monSite, "X")}
			change(&s)
			f.WorkflowSteps = append(f.WorkflowSteps, s)
		}
	}
	event := func(ev entity.AccountExportEvent) func(*entity.AccountExport) {
		return func(f *entity.AccountExport) { f.Events = append(f.Events, ev) }
	}
	id := mfID(mon09, 132)
	for name, c := range map[string]struct {
		change func(*entity.AccountExport)
		want   string
	}{
		"event with no id":       {event(entity.AccountExportEvent{Name: "x"}), `event "x" is left out: its id is missing`},
		"event twice":            {event(entity.AccountExportEvent{ID: evTested, Name: "x"}), `event "x" is left out: its id is missing, or another`},
		"event made later":       {event(entity.AccountExportEvent{ID: during, Name: "x"}), `event "x" is left out: it was made while`},
		"event of a bad name":    {event(entity.AccountExportEvent{ID: id, Name: "No name"}), `is not a name an event may have`},
		"event with a NUL":       {event(entity.AccountExportEvent{ID: id, Name: "x", PayloadGuidelines: "\x00"}), `event "x" is left out: it holds a NUL`},
		"trigger with no id":     {trigger(0, func(*entity.AccountExportTrigger) {}), `trigger "X" is left out: its id is missing`},
		"trigger twice":          {trigger(evTrigger, func(*entity.AccountExportTrigger) {}), `trigger "X" is left out: its id is missing, or another`},
		"trigger made later":     {trigger(during, func(*entity.AccountExportTrigger) {}), `trigger "X" is left out: it was made while`},
		"trigger to an add-on":   {trigger(id, func(t *entity.AccountExportTrigger) { t.TargetKind = "project" }), `it starts work in a "project", which this server cannot bring in`},
		"trigger of no event":    {trigger(id, func(t *entity.AccountExportTrigger) { t.EventID = monFix }), `trigger "X" is left out: its event is not in your account`},
		"trigger to nowhere":     {trigger(id, func(t *entity.AccountExportTrigger) { t.WorkspaceID = monFix }), `its workspace is not in the file`},
		"trigger to a fork":      {trigger(id, func(t *entity.AccountExportTrigger) { t.WorkspaceID = fork }), `its workspace, "Fork", is a fork`},
		"trigger to an archive":  {trigger(id, func(t *entity.AccountExportTrigger) { t.WorkspaceID = old }), `its workspace, "Old", is archived`},
		"trigger with no title":  {trigger(id, func(t *entity.AccountExportTrigger) { t.Title = " " }), `its title is empty`},
		"trigger with a NUL":     {trigger(id, func(t *entity.AccountExportTrigger) { t.Body = "\x00" }), `it holds a NUL`},
		"trigger for nobody":     {trigger(id, func(t *entity.AccountExportTrigger) { t.Assignee = "root" }), `its assignee is neither`},
		"trigger publishes none": {trigger(id, func(t *entity.AccountExportTrigger) { t.EmitEventID = monFix }), `trigger "X" publishes no event when its task is done`},
		"workflow with no id":    {workflow(func(w *entity.AccountExportWorkflow) { w.ID = 0 }), `workflow "extra" is left out: its id is missing`},
		"workflow twice":         {workflow(func(w *entity.AccountExportWorkflow) { w.ID = evRelease }), `workflow "extra" is left out: its id is missing, or another`},
		"workflow made later":    {workflow(func(w *entity.AccountExportWorkflow) { w.ID = during }), `workflow "extra" is left out: it was made while`},
		"workflow of a bad name": {workflow(func(w *entity.AccountExportWorkflow) { w.Name = "No" }), `is not a name a workflow may have`},
		"workflow with a NUL":    {workflow(func(w *entity.AccountExportWorkflow) { w.Description = "\x00" }), `it holds a NUL`},
		"workflow of no start":   {workflow(func(w *entity.AccountExportWorkflow) { w.StartEventID = monFix }), `workflow "extra" has no start event`},
		"workflow that loops":    {step(func(s *entity.AccountExportWorkflowStep) { s.EventID, s.EmitEventID = evTested, evDeployed }), `its steps go round in a circle`},
		"step with no id":        {step(func(s *entity.AccountExportWorkflowStep) { s.ID = 0 }), `step "X" of workflow "release" is left out: its id is missing`},
		"step made later":        {step(func(s *entity.AccountExportWorkflowStep) { s.ID = during }), `step "X" of workflow "release" is left out: it was made while`},
		"step to nowhere":        {step(func(s *entity.AccountExportWorkflowStep) { s.WorkspaceID = gone }), `step "X" of workflow "release" is left out: its workspace is not`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			f := eventsFile()
			f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: fork, Name: "Fork", ForkOfID: monSite, CreatedAt: mon08},
				entity.AccountExportWorkspace{ID: old, Name: "Old", ArchivedAt: &archived, CreatedAt: mon08})
			c.change(f)
			n, err := e.bring(context.Background(), impUser, 1, f)
			if err != nil || n.Events != 2 || n.Triggers == 0 || n.Tasks != 2 {
				t.Fatalf("imported %+v, %v", n, err)
			}
			skipped(t, n, c.want)
		})
	}
}

// A trigger into a workspace whose place here is not known, or that is
// archived here, stays out.
func TestImportAccountData_ATriggerIntoAWorkspaceThatHasNoPlace(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
		t.Fatal(err)
	}
	e.db.Model(&model.Workspace{}).Where("name = ?", "Site").Update("archived_at", mon12)
	f := eventsFile()
	f.ExportedAt = tue10
	unplaced := mfID(mon08, 9)
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: unplaced, Name: "Lost", CreatedAt: mon08})
	f.Triggers = append(f.Triggers, entity.AccountExportTrigger{ID: mfID(mon09, 140), AccountExportWork: evWork(evDeployed, 0, unplaced, "Y")})
	f.Workflows, f.WorkflowSteps = nil, nil
	n, err := e.bring(ctx, impUser, 2, f)
	if err != nil || n.Events != 2 || n.Triggers != 0 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `its workspace, "Site", is archived`, `trigger "Y" is left out: workspace "Lost" is from before`)
}

// Whoever approves an import reads the name of every trigger it switches on;
// one past the most is left out.
func TestCheckAccountImport_ManyTriggers(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	for i := range entity.AccountImportMaxTriggers {
		f.Triggers = append(f.Triggers, entity.AccountExportTrigger{ID: mfID(mon09, 200+int64(i)), AccountExportWork: evWork(evDeployed, 0, monSite, fmt.Sprint(i))})
	}
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || n.Triggers != entity.AccountImportMaxTriggers || len(n.ActiveTriggers) != n.Triggers {
		t.Errorf("checked %d triggers, %d named, %v", n.Triggers, len(n.ActiveTriggers), err)
	}
	skipped(t, n, `trigger "999" is left out: an import brings in up to 1000 triggers`)
	if len(rowsOf[model.EventTrigger](t, e))+len(rowsOf[model.Event](t, e)) != 0 {
		t.Error("the check left rows")
	}
	// A trigger into a workspace that is refused adds nothing to its problem.
	f = eventsFile()
	f.Workspaces[1].Name = " "
	_, err = e.check(context.Background(), impUser, f)
	if p := refusal(t, err); len(p) != 1 || p[0] != "a workspace has no name" {
		t.Errorf("refused for %q", p)
	}
}

// Two events of the file may be one here, by their name: steps in a line
// between them go round.
func TestImportAccountData_AWorkflowThatLoopsOnlyHere(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	f.Events[1].Name = "deployed"
	f.Triggers = nil
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Events != 1 || n.Workflows != 0 || len(rowsOf[model.WorkflowStep](t, e)) != 0 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `event "deployed" is here already`, `workflow "release" is left out: its steps go round in a circle`)
}

// A task of a workflow's last step names the workflow alone, and one whose
// workflow or event is gone keeps the other.
func TestImportAccountData_ATaskKeepsWhatIsHereOfItsLinks(t *testing.T) {
	const none, onEvent, onFlow = entity.CompletionTriggerNone, entity.CompletionTriggerEvent, entity.CompletionTriggerWorkflow
	bad := mfID(mon09, 150)
	for name, c := range map[string]struct {
		status                        string
		event, flow                   int64
		kind                          int16
		wantEvent, wantFlow, wantKind any
		skipped                       []string
	}{
		"a last step's":           {"completed", 0, evRelease, none, false, true, none, nil},
		"a deleted workflow's":    {"cron", evDeployed, monFix, onEvent, true, false, onEvent, nil},
		"to start a deleted one":  {"blocked", evDeployed, monFix, onFlow, true, false, onEvent, nil},
		"a workflow left out":     {"blocked", evDeployed, bad, onEvent, true, false, onEvent, []string{`no longer leads on to workflow "Bad"`}},
		"an event left out":       {"blocked", bad, evRelease, onEvent, false, true, none, []string{`no longer publishes event "Bad"`}},
		"an event left out, over": {"rejected", bad, bad, onEvent, false, false, none, nil},
		"a trigger of no kind":    {"blocked", evDeployed, 0, 9, true, false, none, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			f := eventsFile()
			f.Events = append(f.Events, entity.AccountExportEvent{ID: bad, Name: "Bad"})
			f.Workflows = append(f.Workflows, entity.AccountExportWorkflow{ID: bad, Name: "Bad"})
			f.Tasks[0].Status, f.Tasks[0].EventID, f.Tasks[0].WorkflowID, f.Tasks[0].CompletionTriggerType = c.status, c.event, c.flow, c.kind
			if c.status == "cron" {
				f.Tasks[0].CronSchedule = "0 9 * * *"
			}
			n, err := e.bring(context.Background(), impUser, 1, f)
			if err != nil {
				t.Fatal(err)
			}
			skipped(t, n, append([]string{`event "Bad" is left out`, `workflow "Bad" is left out`}, c.skipped...)...)
			if fix := taskNamed(t, e, "Fix"); (fix.EventID != 0) != c.wantEvent || (fix.WorkflowID != 0) != c.wantFlow || fix.CompletionTriggerType != c.wantKind {
				t.Errorf("Fix names event %d, workflow %d, kind %d", fix.EventID, fix.WorkflowID, fix.CompletionTriggerType)
			}
		})
	}
}

// Whoever left the account after approving an import brings nothing into it,
// nor does it say so of one that was done before they left.
func TestImportAccountData_OfAPersonWhoLeft(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	req := entity.AccountImportRequest{UserID: impUser, PersonID: 77, JobID: 1, File: eventsFile(), Approved: e.approved(ctx, impUser, eventsFile())}
	if _, err := e.c.ImportAccountData(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Create(&model.AccountLeaver{UserID: impUser, MemberUserID: 77, LeftAt: mon12}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := e.c.ImportAccountData(ctx, req); err != nil || n.Triggers != 1 {
		t.Errorf("the retry answered %+v, %v", n, err)
	}
	req.JobID, req.File = 2, tuesdayFile()
	_, err := e.c.ImportAccountData(ctx, req)
	if p := refusal(t, err); len(p) != 1 || p[0] != "you no longer work on this account" {
		t.Errorf("refused for %q", p)
	}
}

// An id no server makes refuses the file here as everywhere in it.
func TestCheckAccountImport_EventIDsThatAreNotAgentRQs(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	f.Events[0].ID, f.Triggers[0].EmitEventID, f.Workflows[0].StartEventID, f.WorkflowSteps[1].WorkflowID, f.Tasks[0].FromEventID = -1, -1, -1, -1, -1
	_, err := e.check(context.Background(), impUser, f)
	if p := refusal(t, err); len(p) != 5 {
		t.Errorf("refused for %q", p)
	}
}

func TestLoops(t *testing.T) {
	steps := func(edges ...[2]int64) (out []entity.AccountExportWorkflowStep) {
		for _, e := range edges {
			out = append(out, entity.AccountExportWorkflowStep{AccountExportWork: entity.AccountExportWork{EventID: e[0], EmitEventID: e[1]}})
		}
		return out
	}
	long := make([][2]int64, 100_000)
	for i := range long {
		long[i] = [2]int64{int64(i + 1), int64(i + 2)}
	}
	e := eventImport{events: map[int64]int64{}}
	for i := range int64(len(long) + 1) {
		e.events[i+1] = i + 1
	}
	for name, c := range map[string]struct {
		steps []entity.AccountExportWorkflowStep
		want  bool
	}{
		"none": {nil, false}, "a leaf": {steps([2]int64{1, 0}), false}, "itself": {steps([2]int64{1, 1}), true},
		"a rejoin":       {steps([2]int64{1, 2}, [2]int64{1, 3}, [2]int64{2, 4}, [2]int64{3, 4}, [2]int64{4, 0}), false},
		"behind a start": {steps([2]int64{1, 2}, [2]int64{2, 3}, [2]int64{3, 2}), true}, "a long line": {steps(long...), false},
		"a long circle": {steps(append(long, [2]int64{100_001, 1})...), true},
	} {
		if got := e.loops(c.steps); got != c.want {
			t.Errorf("%s: loops = %v", name, got)
		}
	}
}

// A layout that is no layout, or too large to be one, is none.
func TestPlanLayout(t *testing.T) {
	a := &accountImport{ev: eventImport{events: map[int64]int64{1: 2}}}
	one := `"event:` + monoflake.ID(1).String() + `":{"x":1,"y":1}`
	for _, layout := range []string{"", "null", "[]", "{}", `{"event:!":{"x":1,"y":1}}`, `{` + one + `,"a":"` + strings.Repeat("x", workflowLayoutMaxBytes) + `"}`} {
		if got := a.planLayout(json.RawMessage(layout)); got != nil {
			t.Errorf("%.40s: %s", layout, got)
		}
	}
	if got := string(a.planLayout(json.RawMessage(`{` + one + `}`))); got != `{"event:`+monoflake.ID(2).String()+`":{"x":1,"y":1}}` {
		t.Errorf("kept %s", got)
	}
}

func TestImportAccountData_AWorkspacesSettings(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	no, ten, odd := false, 10, 7
	f.Workspaces[1].ClearContextDefault, f.Workspaces[1].InputSendDelaySeconds = &no, &ten
	f.Workspaces[1].Notifications = &entity.AccountExportNotifications{TaskCreated: true, Email: true}
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: mfID(mon08, 9), Name: "Odd", InputSendDelaySeconds: &odd, Notifications: &entity.AccountExportNotifications{AgentNeedsInput: true}, CreatedAt: mon08},
		entity.AccountExportWorkspace{ID: mfID(mon08, 10), Name: "Old", CreatedAt: mon08})
	if _, err := e.bring(context.Background(), impUser, 1, f); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, w := range rowsOf[model.Workspace](t, e) {
		got[w.Name] = fmt.Sprintf("%v %d %s", w.ClearContextDefault, w.InputSendDelaySeconds, w.NotificationSettings)
	}
	settings := `{"TaskCreated":%v,"TaskStatusUpdated":false,"TaskReceivedMessage":false,"WorkspaceArchived":false,"WorkspaceUnarchived":false,"AgentNeedsInput":%v,"Channels":%s}`
	for name, want := range map[string]string{
		"Site": "false 10 " + fmt.Sprintf(settings, true, false, `["email"]`), "Odd": "true 5 " + fmt.Sprintf(settings, false, true, `[]`), "Old": "true 5 ",
	} {
		if got[name] != want {
			t.Errorf("%s has %s, want %s", name, got[name], want)
		}
	}
}

// A workspace or task of a file never points to a machine, whatever its row
// comes to have.
func TestImportAccountData_NothingPointsToAMachine(t *testing.T) {
	for _, row := range []any{model.Workspace{}, model.Task{}, entity.AccountExportWorkspace{}, entity.AccountExportTask{}} {
		for _, f := range reflect.VisibleFields(reflect.TypeOf(row)) {
			if strings.Contains(strings.ToLower(f.Name), "machine") {
				t.Errorf("%T has %s: an import must leave it out, and the page say so", row, f.Name)
			}
		}
	}
}
