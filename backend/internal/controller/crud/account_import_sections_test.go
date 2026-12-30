// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// sectionRec is an add-on's section, recording what it was handed. Write
// makes a preset, to see its transaction by.
type sectionRec struct {
	checked, written []addon.AccountDataImport
	out              addon.AccountDataResult
	checkErr         error
	writeErr         error
}

func (r *sectionRec) section(name string, version int) AccountDataSection {
	return AccountDataSection{Name: name, AccountData: addon.AccountData{
		Version: version,
		Export: func(_ context.Context, accountID int64) (json.RawMessage, error) {
			return json.RawMessage(`{"of":` + time.Unix(accountID, 0).UTC().Format("5") + `}`), nil
		},
		Check: func(_ *gorm.DB, in addon.AccountDataImport) (addon.AccountDataResult, error) {
			r.checked = append(r.checked, in)
			return r.out, r.checkErr
		},
		Write: func(tx *gorm.DB, in addon.AccountDataImport) (addon.AccountDataResult, error) {
			r.written = append(r.written, in)
			if err := tx.Create(&model.Preset{ID: int64(len(name)) + in.ExportedAt.UnixMilli(), UserID: in.AccountID, Name: name + in.ExportedAt.Format("02"), Body: name}).Error; err != nil {
				return addon.AccountDataResult{}, err
			}
			return r.out, r.writeErr
		},
	}}
}

func withSections(f *entity.AccountExport, sections map[string]entity.AccountExportSection) *entity.AccountExport {
	f.Sections = sections
	return f
}

// Each section comes in with the import: what it is handed, in the order the
// add-ons registered, what it brings in told, and its own cutoff kept.
func TestImportAccountData_Sections(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	teams := &sectionRec{out: addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Teams", N: 2}}, Unchanged: 1, Skipped: []string{"team x is left out"}, Notes: []addon.DataNote{{Text: "Apart", Link: "/t", LinkText: "T"}}, IDs: map[int64]int64{5: 50}}}
	projects := &sectionRec{out: addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Projects", N: 0}}}}
	e.c.addOns.AccountData = []AccountDataSection{teams.section("teams", 2), projects.section("projects", 1)}
	data := json.RawMessage(`{"a":1}`)
	f := withSections(mondayFile(), map[string]entity.AccountExportSection{
		"projects": {Version: 1, Data: data}, "teams": {Version: 1, Data: data}, "zebra": {Version: 1, Data: data},
	})
	n, err := e.check(ctx, impUser, f)
	want := []entity.AccountImportedCount{{Label: "Teams", Count: 2}, {Label: "Projects"}}
	skipped := []string{`section "zebra" is left out: this server does not have what it is for`, "team x is left out"}
	if err != nil || !reflect.DeepEqual(n.AddOns, want) || !reflect.DeepEqual(n.Skipped, skipped) || n.Unchanged != 1 || !reflect.DeepEqual(n.Notes, teams.out.Notes) {
		t.Fatalf("the check answered %+v, %v", n, err)
	}
	if len(teams.checked) != 1 || len(teams.written) != 0 || count(t, e, &model.Preset{}, "body = ?", "teams") != 0 {
		t.Errorf("a check checked %d times and wrote %d", len(teams.checked), len(teams.written))
	}
	n.Older, n.PlainDocs, n.AgentTexts, n.Approval = false, false, nil, "" // what only a check says
	if again, err := e.bring(ctx, impUser, 1, f); err != nil || !reflect.DeepEqual(again, n) {
		t.Fatalf("the import answered %+v, %v; want the check's %+v", again, err, n)
	}
	in := projects.written[0]
	var site model.Workspace
	e.db.Where("user_id = ? AND name = ?", impUser, "Site").Take(&site)
	if in.AccountID != impUser || in.PersonID != impUser || in.Version != 1 || string(in.Data) != string(data) || !in.ExportedAt.Equal(mon10) || !in.Cutoff.IsZero() ||
		in.Workspaces[monSite] != site.ID || in.Workspaces[monSup] != impSupervisor || !in.HasTask(monFix) || in.HasTask(tueNew) {
		t.Errorf("the section was handed %+v", in)
	}
	if id, ok := in.NewID("teams", 5); !ok || id != 50 {
		t.Errorf("team 5 became %d, %v", id, ok)
	}
	if _, ok := in.NewID("zebra", 5); ok {
		t.Error("an unknown section answered an id")
	}
	if count(t, e, &model.Preset{}, "body IN ?", []string{"teams", "projects"}) != 2 {
		t.Error("the sections' rows are missing")
	}

	// Tuesday's file has no projects and a newer teams: teams is left out,
	// both cutoffs stay Monday's.
	n, err = e.bring(ctx, impUser, 2, withSections(tuesdayFile(), map[string]entity.AccountExportSection{"teams": {Version: 3, Data: data}}))
	if err != nil || !reflect.DeepEqual(n.Skipped, []string{`section "teams" is left out: it is version 3, and this server reads up to version 2`}) || n.AddOns != nil {
		t.Fatalf("Tuesday answered %+v, %v", n, err)
	}
	// Wednesday's has nothing new but its projects.
	projects.out.Counts[0].N = 1
	wed := withSections(tuesdayFile(), map[string]entity.AccountExportSection{"projects": {Version: 1, Data: data}})
	wed.ExportedAt = tue10.Add(24 * time.Hour)
	if _, err = e.bring(ctx, impUser, 3, wed); err != nil {
		t.Fatalf("Wednesday: %v", err)
	}
	if last := projects.written[1]; !last.Cutoff.Equal(mon10) || !last.HasTask(monFix) {
		t.Errorf("Wednesday's projects were handed %+v, want Monday's cutoff and the account's tasks", last)
	}
	var row model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&row)
	// None of the three files had events: each is kept until one that has.
	if want := `"projects":"2026-12-09T10:00:00Z","teams":"2026-12-07T10:00:00Z"}`; !strings.HasSuffix(row.Sections, want) || strings.Count(row.Sections, olderImport) != 3 {
		t.Errorf("section cutoffs %s, want %s and three older files", row.Sections, want)
	}
}

// Whatever a section fails with leaves nothing of the import.
func TestImportAccountData_ASectionThatDoesNotComeInStopsTheImport(t *testing.T) {
	failing := errors.New("disk full")
	for name, c := range map[string]struct {
		rec     sectionRec
		panics  bool
		reasons []string
		err     error
	}{
		"refused by the check": {rec: sectionRec{checkErr: &addon.Refusal{Message: "teams: two of a name"}}, reasons: []string{"teams: two of a name"}},
		"refused with reasons": {rec: sectionRec{writeErr: &addon.Refusal{Message: "no", Reasons: []string{"a", "b"}}}, reasons: []string{"a", "b"}},
		"failed at the write":  {rec: sectionRec{writeErr: failing}, err: failing},
		"panicked":             {panics: true, err: ErrAccountSectionPanic},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			s := c.rec.section("teams", 1)
			if c.panics {
				s.Write = func(*gorm.DB, addon.AccountDataImport) (addon.AccountDataResult, error) { panic("no") }
			}
			e.c.addOns.AccountData = []AccountDataSection{s}
			_, err := e.bring(context.Background(), impUser, 1, withSections(mondayFile(), map[string]entity.AccountExportSection{"teams": {Version: 1, Data: json.RawMessage("{}")}}))
			if c.err != nil && !errors.Is(err, c.err) {
				t.Errorf("answered %v, want %v", err, c.err)
			}
			if c.reasons != nil && !reflect.DeepEqual(refusal(t, err), c.reasons) {
				t.Errorf("answered %v, want %q", err, c.reasons)
			}
			if n := count(t, e, &model.Task{}, "1 = 1") + count(t, e, &model.AccountImport{}, "1 = 1") + count(t, e, &model.Preset{}, "body = ?", "teams"); n != 0 {
				t.Errorf("%d rows were left", n)
			}
		})
	}
}

func TestExportSections(t *testing.T) {
	rec := &sectionRec{}
	c := &controller{}
	export := func() (map[string]entity.AccountExportSection, error) {
		var out entity.AccountExport
		x := &accountExport{c: c, uid: 7, write: func(part *entity.AccountExport) error { joined(&out, part); return nil }}
		err := x.sections(context.Background())
		return out.Sections, err
	}
	if out, err := export(); err != nil || len(out) != 0 {
		t.Errorf("no add-on exported %v, %v: want nothing", out, err)
	}
	empty := rec.section("empty", 1)
	empty.Export = func(context.Context, int64) (json.RawMessage, error) { return nil, nil }
	c.addOns.AccountData = []AccountDataSection{rec.section("teams", 3), empty}
	out, err := export()
	if err != nil || !reflect.DeepEqual(out, map[string]entity.AccountExportSection{"teams": {Version: 3, Data: json.RawMessage(`{"of":7}`)}}) {
		t.Errorf("exported %v, %v", out, err)
	}
	failing := errors.New("away")
	for want, of := range map[error]func(context.Context, int64) (json.RawMessage, error){
		failing:                func(context.Context, int64) (json.RawMessage, error) { return nil, failing },
		ErrAccountSection:      func(context.Context, int64) (json.RawMessage, error) { return json.RawMessage("{"), nil },
		ErrAccountSectionPanic: func(context.Context, int64) (json.RawMessage, error) { panic("no") },
	} {
		s := rec.section("teams", 1)
		s.Export = of
		c.addOns.AccountData = []AccountDataSection{s}
		if _, err := export(); !errors.Is(err, want) || !strings.Contains(err.Error(), "teams") {
			t.Errorf("exported with %v, want %v naming the section", err, want)
		}
	}
}

// A hook that refuses a workspace refuses the check already, with its words.
func TestCheckAccountImport_AHooksRefusalIsTheChecks(t *testing.T) {
	e := newCutoffEnv(t)
	base.SetHooks([]addon.Hooks{{ObjectCreated: func(_ *gorm.DB, o addon.Object) error {
		return &addon.Refusal{Message: "no more workspaces"}
	}}})
	t.Cleanup(func() { base.SetHooks(nil) })
	_, err := e.check(context.Background(), impUser, mondayFile())
	if p := refusal(t, err); !reflect.DeepEqual(p, []string{"no more workspaces"}) {
		t.Errorf("problems %q", p)
	}
}

// Paused work comes in blocked, its schedule left out and named, and so does a
// one-time schedule whose minute passed, which the other server may have run,
// and a schedule longer than its column; one still to come is due then; no time is later
// than now; and whose schedules they are is the person's.
func TestImportAccountData_SchedulesAndTimes(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	paused, daily, once, long, next := mfID(mon09, 20), mfID(mon09, 21), mfID(mon09, 22), mfID(mon09, 24), mfID(mon09, 25)
	minutes := "0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25 9 * * *"
	soon := time.Now().UTC().Add(48 * time.Hour)
	nextSpec := fmt.Sprintf("0 9 %d %d *", soon.Day(), soon.Month())
	for _, c := range []struct {
		id              int64
		title, st, spec string
	}{{paused, "Paused", "paused", "0 9 * * *"}, {mfID(mon09, 23), "Paused once", "paused", ""}, {daily, "Daily", "cron", "0 9 * * *"}, {once, "Once", "cron", "0 9 8 12 *"}, {long, "Long", "cron", minutes}, {next, "Next", "cron", nextSpec}} {
		task := cutoffTask(c.id, monSite, 0, c.title, mon09)
		task.Status, task.CronSchedule = c.st, c.spec
		if c.id == next {
			task.UpdatedAt = time.Now()
		}
		f.Tasks = append(f.Tasks, task)
	}
	f.Tasks[0].UpdatedAt = time.Now().Add(100 * 24 * time.Hour)
	const person = impUser + 5
	n, err := e.c.ImportAccountData(context.Background(), entity.AccountImportRequest{UserID: impUser, PersonID: person, JobID: 1, File: f, Approved: e.approved(context.Background(), impUser, f)})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(n.Schedules, []string{"Daily", "Next"}) || !reflect.DeepEqual(n.Skipped, []string{
		`the schedule of task "Paused" is left out, as it was paused: 0 9 * * *`,
		`the schedule of task "Once" is left out, as its time has passed: 0 9 8 12 *`,
		`the schedule of task "Long" is left out, as it is longer than 64 characters: ` + minutes[:64],
	}) {
		t.Errorf("schedules %q, skipped %q", n.Schedules, n.Skipped)
	}
	tasks := map[int64]model.Task{}
	var rows []model.Task
	e.db.Find(&rows)
	for _, r := range rows {
		tasks[r.ID] = r
		if r.MadeForUserID != person || r.ChangedForUserID != person || r.UserID != impUser {
			t.Errorf("task %q is account %d's, made for %d", r.Title, r.UserID, r.MadeForUserID)
		}
		if r.UpdatedAt.After(time.Now()) {
			t.Errorf("task %q changed at %v, still to come", r.Title, r.UpdatedAt)
		}
	}
	for _, id := range []int64{paused, once, long} {
		if p := tasks[id]; p.Status != "blocked" || p.CronSchedule != "" || p.CronDueAt != 0 {
			t.Errorf("%s came in as %+v", p.Title, p)
		}
	}
	if d := tasks[daily]; d.Status != "cron" || d.CronDueAt == 0 {
		t.Errorf("daily came in as %+v", d)
	}
	if o := tasks[next]; o.Status != "cron" || o.CronDueAt != time.Date(soon.Year(), soon.Month(), soon.Day(), 9, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("next came in as %+v", o)
	}
}

// Whoever approves an import reads the title of every task it runs again; the
// schedule of one past the most is left out.
func TestImportAccountData_NamesEverySchedule(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	for i := range int64(entity.AccountImportMaxSchedules + 1) {
		task := cutoffTask(mfID(mon09, 100+i), monSite, 0, "Daily", mon09)
		task.Status, task.CronSchedule = "cron", "0 9 * * *"
		f.Tasks = append(f.Tasks, task)
	}
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || len(n.Schedules) != entity.AccountImportMaxSchedules || n.Tasks != entity.AccountImportMaxSchedules+3 {
		t.Errorf("%d schedules, %v", len(n.Schedules), err)
	}
	skipped(t, n, `the schedule of task "Daily" is left out, as an import brings in up to 1000 schedules`)
}

// What the person agreed to be emailed about elsewhere is not agreed here.
func TestImportAccountData_NoConsentComesIn(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	f.Settings = entity.AccountSettings{entity.SettingsEmail: {"news": "yes"}}
	if n, err := e.bring(context.Background(), impUser, 1, f); err != nil || n.Settings != 0 || count(t, e, &model.AccountSetting{}, "1 = 1") != 0 {
		t.Errorf("imported %+v, %v", n, err)
	}
}

func TestExportAccountData_ASectionThatFailsFailsTheExport(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(nil, nil)
	failing := errors.New("away")
	s := (&sectionRec{}).section("teams", 1)
	s.Export = func(context.Context, int64) (json.RawMessage, error) { return nil, failing }
	e.controller.(*controller).addOns.AccountData = []AccountDataSection{s}
	if rs, err := exportWhole(e.controller, exportRequest()); !errors.Is(err, failing) || rs != nil {
		t.Errorf("exported %v, %v", rs, err)
	}
}

// The add-ons' notes are said with the account's own; one that cannot say its
// fails the export.
func TestExportAccountData_AddOnsNotes(t *testing.T) {
	noExportCap(t)
	failing := errors.New("away")
	for _, fails := range []error{nil, failing} {
		e := newMachineTelemetryEnv(t)
		expectExportReads(e)
		e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(nil, nil)
		note := addon.DataNote{Text: "Teams are not in it", Link: "/teams", LinkText: "Teams"}
		e.controller.(*controller).addOns.ExportNotes = []func(context.Context, int64, int64) ([]addon.DataNote, error){
			func(_ context.Context, accountID, personID int64) ([]addon.DataNote, error) {
				if accountID != testUserID || personID != testUserID {
					t.Errorf("asked of %d and %d", accountID, personID)
				}
				return []addon.DataNote{note}, fails
			}}
		rs, err := e.controller.ExportAccountData(context.Background(), exportRequest(), func(*entity.AccountExport) error { return nil })
		if !errors.Is(err, fails) {
			t.Errorf("exported with %v, want %v", err, fails)
		}
		if fails == nil && !reflect.DeepEqual(rs.Notes, []addon.DataNote{note}) {
			t.Errorf("said %+v", rs.Notes)
		}
	}
}

// A file from a server whose clock is ahead comes in, but no id of a time yet
// to come, which this server may still make.
func TestCheckAccountImport_AnotherServersClock(t *testing.T) {
	e := newImportEnv(t, true, "")
	now := time.Now()
	f := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: now.Add(30 * time.Minute), Workspaces: []entity.AccountExportWorkspace{{ID: fid(4), Name: "Notes"}}}
	if _, err := e.check(context.Background(), impUser, f); err != nil {
		t.Errorf("a clock that is ahead: %v", err)
	}
	f.Workspaces[0].ID = mfID(now.Add(20*time.Minute), 1)
	if n, err := e.check(context.Background(), impUser, f); err != nil || n.Workspaces != 0 || len(n.Skipped) != 1 {
		t.Errorf("an id of a time to come: %+v, %v", n, err)
	}
}

// Triggers into the add-on's targets, of the file's own list.
var (
	trgComes  = mfID(mon09, 401)
	trgPaused = mfID(mon09, 402)
	trgNot    = mfID(mon09, 403)
)

// projectsFile is a file whose list has triggers into projects, with a section
// of them.
func projectsFile() *entity.AccountExport {
	f := withSections(eventsFile(), map[string]entity.AccountExportSection{"projects": {Version: 1, Data: json.RawMessage("{}")}})
	f.Triggers = nil
	for id, title := range map[int64]string{trgComes: " File it ", trgPaused: "Waits", trgNot: "Lost"} {
		f.Triggers = append(f.Triggers, intoProject(id, title))
	}
	slices.SortFunc(f.Triggers, func(a, b entity.AccountExportTrigger) int { return cmp.Compare(a.ID, b.ID) })
	return f
}

func intoProject(id int64, title string) entity.AccountExportTrigger {
	return entity.AccountExportTrigger{ID: id, TargetKind: "project", TargetID: 5, AccountExportWork: entity.AccountExportWork{
		EventID: evDeployed, Title: title, Body: "do it", Paused: id == trgPaused, AllowAllCommands: true, WorkspaceID: monSite, EmitEventID: evTested, Assignee: "agent",
	}}
}

// newProjectsEnv is an account with an event of the file's name, and an add-on
// that says check of the triggers it is asked about, and write once it writes.
func newProjectsEnv(t *testing.T, check, write map[int64]addon.AccountDataTarget) (*importEnv, *sectionRec) {
	t.Helper()
	e := newCutoffEnv(t)
	if err := e.db.Create(&model.Event{ID: 700, UserID: impUser, Name: "deployed", PayloadGuidelines: "Which build"}).Error; err != nil {
		t.Fatal(err)
	}
	rec := &sectionRec{}
	s := rec.section("projects", 1)
	s.TriggerKind = "project"
	checked, wrote := s.Check, s.Write
	s.Check = func(tx *gorm.DB, in addon.AccountDataImport) (addon.AccountDataResult, error) {
		rec.out.Triggers = check
		return checked(tx, in)
	}
	s.Write = func(tx *gorm.DB, in addon.AccountDataImport) (addon.AccountDataResult, error) {
		rec.out.Triggers = write
		return wrote(tx, in)
	}
	e.c.addOns.AccountData = []AccountDataSection{(&sectionRec{}).section("teams", 1), s}
	return e, rec
}

// The server writes the triggers into an add-on's targets as it checked and
// showed them; the add-on says only where each goes.
func TestImportAccountData_TriggersIntoAnAddOnsTarget(t *testing.T) {
	site := func(id int64) map[int64]addon.AccountDataTarget {
		return map[int64]addon.AccountDataTarget{trgComes: {ID: id, Name: "Site"}, trgPaused: {ID: id}}
	}
	e, rec := newProjectsEnv(t, site(0), site(55))
	ctx := context.Background()
	f := projectsFile()
	late := intoProject(mfID(mon10.Add(time.Second), 404), "Late")
	lost := intoProject(mfID(mon09, 405), "No event")
	lost.EventID = monFix
	bad := intoProject(mfID(mon09, 406), "")
	other := intoProject(mfID(mon09, 407), "Elsewhere")
	other.TargetKind = "crate"
	f.Triggers = append(f.Triggers, late, lost, bad, other)
	n, err := e.check(ctx, impUser, f)
	if want := []string{`"File it", on event "deployed", in project "Site"`, `"Waits", on event "deployed", in a project, paused`}; err != nil || !reflect.DeepEqual(n.ActiveTriggers, want) || n.Triggers != 2 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	said := strings.Join(n.Skipped, "\n")
	for _, want := range []string{`trigger "Lost" is left out: the project it starts work in does not come in`, `trigger "Late" is left out: it was made while`, `trigger "No event" is left out: its event`,
		`trigger "" is left out: its title is empty`, `trigger "Elsewhere" is left out: it starts work in a "crate"`, `trigger "Waits" comes in paused`} {
		if !strings.Contains(said, want) {
			t.Errorf("said %q, not %q", said, want)
		}
	}
	given := addon.AccountDataTrigger{ID: trgComes, EventID: 700, TargetKind: "project", TargetID: 5, Title: "File it", Body: "do it"}
	if !reflect.DeepEqual(n.ActiveTriggerTexts, []string{"do it", "do it"}) {
		t.Errorf("the texts are %q", n.ActiveTriggerTexts)
	}
	if in := rec.checked[0]; len(in.Triggers) != 3 || in.Triggers[0] != given || in.Events[evDeployed] != 700 || len(in.Events) != len(f.Events) {
		t.Errorf("the section is given %+v and the events %v", in.Triggers, in.Events)
	}
	if n := len(rowsOf[model.EventTrigger](t, e)); n != 0 {
		t.Errorf("the check left %d triggers", n)
	}
	again, err := e.bring(ctx, impUser, 1, f)
	if err != nil || !reflect.DeepEqual(again.ActiveTriggers, n.ActiveTriggers) {
		t.Fatalf("imported %+v, %v", again, err)
	}
	rows := rowsOf[model.EventTrigger](t, e)
	slices.SortFunc(rows, func(a, b model.EventTrigger) int { return cmp.Compare(a.Title, b.Title) })
	if len(rows) != 2 {
		t.Fatalf("%d triggers", len(rows))
	}
	r := rows[0]
	if r.ID == trgComes || r.UserID != impUser || r.EventID != 700 || r.TargetKind != "project" || r.TargetID != 55 || r.Title != "File it" || r.Body != "do it" || r.Status == pausedTaskStatus ||
		r.AllowAllCommands || r.WorkspaceID != 0 || r.EmitEventID != 0 || r.Assignee != "" || r.MadeForUserID != impUser {
		t.Errorf("File it is %+v", r)
	}
	if rows[1].Title != "Waits" || rows[1].Status != pausedTaskStatus {
		t.Errorf("Waits is %+v", rows[1])
	}
	// A later file gives the section nothing of before, nor says it again.
	f.ExportedAt = tue10
	f.Triggers = append(f.Triggers, intoProject(mfID(mon12, 400), "New"))
	n, err = e.check(ctx, impUser, f)
	if p := refusal(t, err); len(p) != 1 || !strings.Contains(p[0], "not among the file's triggers") {
		t.Errorf("one from before is refused for %q, %+v", p, n)
	}
	if in := rec.checked[len(rec.checked)-1]; len(in.Triggers) != 2 {
		t.Errorf("a later file gives %+v", in.Triggers)
	}
}

// Whatever an edited file has the section say, no trigger comes in that the
// person was not shown, nor another than they were shown.
func TestImportAccountData_ASectionThatNamesOtherTriggers(t *testing.T) {
	const notGiven, notShown = "its projects name a trigger that is not among the file's triggers", "its projects would bring in other triggers than those shown"
	type said = map[int64]addon.AccountDataTarget
	one := said{trgComes: {ID: 55, Name: "Site"}}
	for name, c := range map[string]struct {
		check, write said
		want         string
	}{
		"an id the list does not have":        {said{trgComes: {Name: "Site"}, 9: {Name: "Site"}}, one, notGiven},
		"an id written that is not in it":     {one, said{trgComes: {ID: 55, Name: "Site"}, 9: {ID: 55, Name: "Site"}}, notGiven},
		"one written that was not checked":    {one, said{trgComes: {ID: 55, Name: "Site"}, trgNot: {ID: 55, Name: "Site"}}, notShown},
		"another written in place of it":      {one, said{trgNot: {ID: 55, Name: "Site"}}, notShown},
		"one checked that is not written":     {one, nil, notShown},
		"another target than the one checked": {one, said{trgComes: {ID: 56, Name: "Prod"}}, notShown},
		"no target":                           {one, said{trgComes: {Name: "Site"}}, notShown},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newProjectsEnv(t, c.check, c.write)
			_, err := e.bring(context.Background(), impUser, 1, projectsFile())
			if p := refusal(t, err); len(p) != 1 || p[0] != c.want {
				t.Errorf("refused for %q", p)
			}
			if n := count(t, e, &model.EventTrigger{}, "1 = 1") + count(t, e, &model.Task{}, "1 = 1") + count(t, e, &model.Preset{}, "body = ?", "projects"); n != 0 {
				t.Errorf("%d rows are left", n)
			}
		})
	}
	// An add-on that answers the same map each time, changed in between, is
	// held to what it was.
	both := said{trgComes: {ID: 55, Name: "Site"}}
	e, _ := newProjectsEnv(t, both, both)
	s := &e.c.addOns.AccountData[1]
	write := s.Write
	s.Write = func(tx *gorm.DB, in addon.AccountDataImport) (addon.AccountDataResult, error) {
		both[trgNot] = addon.AccountDataTarget{ID: 55, Name: "Site"}
		return write(tx, in)
	}
	_, err := e.bring(context.Background(), impUser, 1, projectsFile())
	if p := refusal(t, err); len(p) != 1 || p[0] != notShown {
		t.Errorf("refused for %q", p)
	}
}

// The content is the list's: a file whose list was edited is shown as edited,
// and written as shown, whatever its section holds.
func TestImportAccountData_ATriggersContentIsTheListsOwn(t *testing.T) {
	to := map[int64]addon.AccountDataTarget{trgComes: {ID: 55}}
	e, _ := newProjectsEnv(t, to, to)
	f := projectsFile()
	f.Triggers = f.Triggers[:1]
	f.Triggers[0].Title, f.Triggers[0].Body = "Tidy up\", on event \"x\", in \"Sandbox\u202e", "edited"
	f.Sections["projects"] = entity.AccountExportSection{Version: 1, Data: json.RawMessage(`{"triggers":[{"title":"Another","body":"another","paused":true}]}`)}
	n, err := e.bring(context.Background(), impUser, 1, f)
	if want := []string{`"Tidy up\", on event \"x\", in \"Sandbox\u202e", on event "deployed", in a project`}; err != nil || !reflect.DeepEqual(n.ActiveTriggers, want) {
		t.Fatalf("imported %q, %v", n.ActiveTriggers, err)
	}
	if rows := rowsOf[model.EventTrigger](t, e); len(rows) != 1 || rows[0].Body != "edited" || rows[0].Status == pausedTaskStatus {
		t.Errorf("the triggers are %+v", rows)
	}
}

// The most triggers a person is shown counts those into targets, and one past
// them is not given to its section.
func TestCheckAccountImport_ManyTriggersIntoTargets(t *testing.T) {
	e, rec := newProjectsEnv(t, nil, nil)
	f := projectsFile()
	f.Triggers = nil
	for i := range int64(entity.AccountImportMaxTriggers + 1) {
		f.Triggers = append(f.Triggers, intoProject(mfID(mon09, 500+i), fmt.Sprint("T", i)))
	}
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || len(rec.checked[0].Triggers) != entity.AccountImportMaxTriggers || !strings.Contains(strings.Join(n.Skipped, "\n"), `trigger "T1000" is left out: an import brings in up to 1000 triggers`) {
		t.Errorf("given %d, %v", len(rec.checked[0].Triggers), err)
	}
}

// A trigger into a workspace that is here already is shown by its name here,
// not the one the file gives it.
func TestImportAccountData_ATriggersWorkspaceIsShownByItsNameHere(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&model.Workspace{}).Where("name = ?", "Site").Update("name", "Production").Error; err != nil {
		t.Fatal(err)
	}
	f := eventsFile()
	f.ExportedAt = tue10
	f.Workspaces[1].Name = "Sandbox"
	n, err := e.check(ctx, impUser, f)
	if want := []string{`"Test it", on event "deployed", in "Production"`}; err != nil || !reflect.DeepEqual(n.ActiveTriggers, want) {
		t.Errorf("shown %q, %v", n.ActiveTriggers, err)
	}
}

// One trigger into a target that is here already is enough for a later file,
// and one that stays out is not.
func TestImportAccountData_ALaterFileOfATriggerIntoATarget(t *testing.T) {
	id := mfID(mon12, 400)
	to := map[int64]addon.AccountDataTarget{id: {ID: 55, Name: "Site"}}
	for name, c := range map[string]struct {
		to   map[int64]addon.AccountDataTarget
		want int
	}{"that comes in": {to, 1}, "that does not": {nil, 0}} {
		t.Run(name, func(t *testing.T) {
			e, _ := newProjectsEnv(t, c.to, c.to)
			ctx := context.Background()
			f := eventsFile()
			f.Triggers = nil
			if _, err := e.bring(ctx, impUser, 1, f); err != nil {
				t.Fatal(err)
			}
			f = projectsFile()
			f.ExportedAt = tue10
			f.Triggers = []entity.AccountExportTrigger{intoProject(id, "New")}
			n, err := e.bring(ctx, impUser, 2, f)
			if n.Triggers != c.want || len(rowsOf[model.EventTrigger](t, e)) != c.want {
				t.Errorf("imported %+v, %v", n, err)
			}
			if c.want == 0 {
				refusal(t, err)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
}

// Whoever approves an import can open the text of all it has run here; what
// there is no room to show stays out, whichever kind it is.
func TestCheckAccountImport_ShowsTheTextOfWhatRuns(t *testing.T) {
	to := map[int64]addon.AccountDataTarget{trgComes: {ID: 55, Name: "Site"}}
	daily := func(i int64, body string) entity.AccountExportTask {
		task := cutoffTask(mfID(mon09, 600+i), monSite, 0, fmt.Sprint("Daily ", i), mon09)
		task.Status, task.CronSchedule, task.Body = "cron", "0 9 * * *", body
		return task
	}
	file := func(own, first, second, target int) *entity.AccountExport {
		f := projectsFile()
		f.WorkflowSteps = nil // whose texts count too
		mine := eventsFile().Triggers[0]
		mine.EmitEventID = 0 // which would add to its text
		mine.Body, f.Triggers[0].Body = strings.Repeat("a", own), strings.Repeat("d", target)
		f.Triggers = append(f.Triggers[:1:1], mine)
		f.Tasks = append(f.Tasks, daily(1, strings.Repeat("b", first)), daily(2, strings.Repeat("c", second)))
		return f
	}
	const all = entity.AccountImportMaxShownText
	for name, c := range map[string]struct {
		file                *entity.AccountExport
		triggers, schedules string
		skipped             string
	}{
		"all fit":                    {file(1, 1, 1, all-11), "ad", "bc", ""},
		"a trigger does not":         {file(all+1, 1, 1, 1), "d", "bc", `Test it " is left out: the texts of an import's triggers`},
		"a schedule does not":        {file(1, 1, all, 1), "ad", "b", `the schedule of task "Daily 2" is left out, as the texts of an import's triggers, workflow steps and scheduled tasks are up to 2 MB together`},
		"a trigger to a target does": {file(1, 1, 1, all-2), "a", "bc", `trigger "File it" is left out: the texts`},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newProjectsEnv(t, to, to)
			if c.triggers == "a" {
				e, _ = newProjectsEnv(t, nil, nil)
			}
			n, err := e.check(context.Background(), impUser, c.file)
			if err != nil {
				t.Fatal(err)
			}
			letters := func(texts []string) (out string) {
				for _, s := range texts {
					out += s[:1]
				}
				return out
			}
			if letters(n.ActiveTriggerTexts) != c.triggers || letters(n.ScheduleTexts) != c.schedules || len(n.ActiveTriggers) != len(n.ActiveTriggerTexts) || len(n.Schedules) != len(n.ScheduleTexts) {
				t.Errorf("texts of triggers %q and schedules %q; %q, %q", letters(n.ActiveTriggerTexts), letters(n.ScheduleTexts), n.ActiveTriggers, n.Schedules)
			}
			if said := strings.Join(n.Skipped, "\n"); !strings.Contains(said, c.skipped) || c.skipped == "" && strings.Contains(said, "the texts of") {
				t.Errorf("said %q", said)
			}
		})
	}
}

// The texts are for the approval alone: the account's record of an import
// has none.
func TestImportAccountData_KeepsNoText(t *testing.T) {
	e := newCutoffEnv(t)
	f := eventsFile()
	f.Triggers[0].Body = "do not keep"
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.ActiveTriggerTexts != nil || len(n.ActiveTriggers) != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	var last model.AccountImport
	if err := e.db.Take(&last).Error; err != nil || !strings.Contains(last.Result, "Test it") || strings.Contains(last.Result, "do not keep") {
		t.Errorf("kept %q, %v", last.Result, err)
	}
}

// A project left out of one import may come in with a later file. Its older
// triggers do not, and the person is told so then, and only then.
func TestCheckAccountImport_ATargetThatComesInLaterThanItsTrigger(t *testing.T) {
	made := func(ago time.Duration) map[int64]int64 { return map[int64]int64{5: mfID(time.Now().Add(-ago), 1)} }
	for name, c := range map[string]struct {
		ids  map[int64]int64
		told bool
	}{
		"comes in now":     {made(-time.Second), true},
		"was here already": {made(time.Minute), false},
		"stays out":        {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, rec := newProjectsEnv(t, nil, nil)
			ctx := context.Background()
			first := projectsFile()
			first.Triggers = []entity.AccountExportTrigger{intoProject(trgComes, "File it")}
			n, err := e.bring(ctx, impUser, 1, first)
			if said := strings.Join(n.Skipped, "\n"); err != nil || !strings.Contains(said, "make it again once the project is here, as no later file brings it in") {
				t.Fatalf("said %q, %v", said, err)
			}
			later := projectsFile()
			later.ExportedAt, later.Triggers = tue10, first.Triggers
			later.Tasks = append(later.Tasks, cutoffTask(mfID(mon12, 700), monSite, 0, "New", mon12))
			rec.out.IDs = c.ids
			n, err = e.check(ctx, impUser, later)
			if err != nil {
				t.Fatal(err)
			}
			unchanged := n.Unchanged
			if told := strings.Contains(strings.Join(n.Skipped, "\n"), `trigger "File it" does not come in: it is older than a file you imported before, and the project it starts work in comes in only now; make it again, unless you have it here already`); told != c.told {
				t.Errorf("told %v, want %v: %q", told, c.told, n.Skipped)
			}
			later.Triggers = nil
			if n, err = e.check(ctx, impUser, later); err != nil || (unchanged == n.Unchanged) != c.told {
				t.Errorf("%d unchanged with the trigger and %d without, %v", unchanged, n.Unchanged, err)
			}
		})
	}
}

// An agent is also told how to publish the event its work leads on to, with
// that event's guidelines: they are the file's words too, and shown.
func TestCheckAccountImport_ShowsTheGuidelinesAnAgentIsGiven(t *testing.T) {
	e := newCutoffEnv(t)
	if err := e.db.Create(&model.Event{ID: 700, UserID: impUser, Name: "deployed", PayloadGuidelines: "words of mine"}).Error; err != nil {
		t.Fatal(err)
	}
	f := eventsFile()
	for i := range f.Events {
		f.Events[i].PayloadGuidelines = "words of the file"
	}
	f.Triggers[0].EmitEventID = evTested
	daily := cutoffTask(mfID(mon09, 601), monSite, 0, "Daily", mon09)
	daily.Status, daily.CronSchedule, daily.Body = "cron", "0 9 * * *", "write it"
	daily.EventID, daily.CompletionTriggerType = evDeployed, entity.CompletionTriggerEvent
	f.Tasks = append(f.Tasks, daily)
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || len(n.ActiveTriggerTexts) != 1 || len(n.ScheduleTexts) != 1 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	if text := n.ActiveTriggerTexts[0]; !strings.HasPrefix(text, f.Triggers[0].Body) || !strings.Contains(text, `name: "tested"`) || !strings.HasSuffix(text, "Payload guidelines: words of the file") {
		t.Errorf("the trigger's text is %q", text)
	}
	if want := []string{`0 9 * * *, in "Site"`}; !reflect.DeepEqual(n.ScheduleTimes, want) {
		t.Errorf("the schedule runs %q", n.ScheduleTimes)
	}
	at := n.Approval
	f.Tasks[len(f.Tasks)-1].CronSchedule = "30 * * * *"
	if again, err := e.check(context.Background(), impUser, f); err != nil || again.Approval == at {
		t.Errorf("another time has the same approval, %v", err)
	}
	if text := n.ScheduleTexts[0]; !strings.HasPrefix(text, "write it") || !strings.Contains(text, `name: "deployed"`) || !strings.HasSuffix(text, "Payload guidelines: words of mine") {
		t.Errorf("the schedule's text is %q", text)
	}

	// Guidelines count as text too, by what they take as JSON.
	for i := range f.Events {
		f.Events[i].PayloadGuidelines = strings.Repeat("<", entity.AccountImportMaxShownText/6)
	}
	n, err = e.check(context.Background(), impUser, f)
	if err != nil || len(n.ActiveTriggers) != 0 || len(n.Schedules) != 1 {
		t.Errorf("checked %q and %q, %v", n.ActiveTriggers, n.Schedules, err)
	}
}

// What was approved is what runs: an import that would run anything else,
// whatever changed since, is refused whole.
func TestImportAccountData_RunsOnlyWhatWasApproved(t *testing.T) {
	ctx := context.Background()
	bring := func(e *importEnv, f *entity.AccountExport, approved string) error {
		_, err := e.c.ImportAccountData(ctx, entity.AccountImportRequest{UserID: impUser, PersonID: impUser, JobID: 1, File: f, Approved: approved})
		return err
	}
	e := newCutoffEnv(t)
	f := eventsFile()
	approved := e.approved(ctx, impUser, f)
	if len(approved) != 64 {
		t.Fatalf("the approval is %q", approved)
	}
	f.Triggers[0].Body += " and more"
	for _, a := range []string{approved, ""} {
		if r := refusal(t, bring(e, f, a)); !reflect.DeepEqual(r, []string{notApproved}) || len(rowsOf[model.EventTrigger](t, e)) != 0 {
			t.Errorf("approved %q, refused with %q", a, r)
		}
	}
	if err := bring(e, f, e.approved(ctx, impUser, f)); err != nil {
		t.Error(err)
	}
	// What runs nothing, and tells agents nothing, needs no approval's name.
	e, f = newCutoffEnv(t), mondayFile()
	f.Workspaces, f.Memories, f.Presets, f.PanoDocs = f.Workspaces[:1], nil, nil, nil
	f.Tasks = []entity.AccountExportTask{cutoffTask(mfID(mon09, 77), f.Workspaces[0].ID, 0, "Fix", mon09)}
	if a := e.approved(ctx, impUser, f); a != "" {
		t.Errorf("nothing runs, and the approval is %q", a)
	}
	if err := bring(e, f, ""); err != nil {
		t.Error(err)
	}
}

// A scheduled task can start a workflow by itself, so its steps are shown as
// triggers are, and held to the same limits.
func TestCheckAccountImport_ShowsWhatTheStepsOfAWorkflowSay(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	check := func(f *entity.AccountExport) entity.AccountImported {
		t.Helper()
		n, err := e.check(ctx, impUser, f)
		if err != nil || len(n.ActiveSteps) != len(n.ActiveStepTexts) {
			t.Fatalf("checked %+v, %v", n, err)
		}
		return n
	}
	f := eventsFile()
	f.Triggers = nil
	f.WorkflowSteps[0].Body, f.WorkflowSteps[1].Body = "test it", "tell them"
	n := check(f)
	if len(n.ActiveSteps) != 2 || n.ActiveSteps[0] != `"Test", on event "deployed", in "Site", of workflow "release"` {
		t.Fatalf("named %q", n.ActiveSteps)
	}
	if texts := n.ActiveStepTexts; !strings.HasPrefix(texts[0], "test it") || !strings.Contains(texts[0], `name: "tested"`) || texts[1] != "tell them" {
		t.Errorf("the texts are %q", texts)
	}
	// What the steps say is approved too.
	f.WorkflowSteps[1].Body = "tell nobody"
	if check(f).Approval == n.Approval {
		t.Error("another text has the same approval")
	}

	// Somebody may start a paused one later, by its title alone.
	f.WorkflowSteps[1].Paused = true
	if n = check(f); len(n.ActiveSteps) != 2 || !strings.HasSuffix(n.ActiveSteps[1], `of workflow "release", paused`) || n.ActiveStepTexts[1] != "tell nobody" {
		t.Errorf("named %q", n.ActiveSteps)
	}

	// A workflow comes in with all its steps, or not at all.
	f.WorkflowSteps[1].Body = strings.Repeat("a", entity.AccountImportMaxShownText)
	if n = check(f); len(n.ActiveSteps) != 0 || n.Workflows != 0 || !strings.Contains(strings.Join(n.Skipped, "\n"), `workflow "release" is left out, with its steps: the texts of`) {
		t.Errorf("named %q, said %q", n.ActiveSteps, n.Skipped)
	}

	f.WorkflowSteps = nil
	for i := range int64(entity.AccountImportMaxSteps + 1) {
		f.WorkflowSteps = append(f.WorkflowSteps, entity.AccountExportWorkflowStep{ID: mfID(mon09, 1000+i), WorkflowID: evRelease, AccountExportWork: evWork(evDeployed, 0, monSite, fmt.Sprint(i))})
	}
	if n = check(f); len(n.ActiveSteps) != 0 || !strings.Contains(strings.Join(n.Skipped, "\n"), `workflow "release" is left out, with its steps: an import brings in up to 1000 workflow steps`) {
		t.Errorf("named %d, said %q", len(n.ActiveSteps), n.Skipped)
	}
}
