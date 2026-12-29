// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
	teams := &sectionRec{out: addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Teams", N: 2}}, Unchanged: 1, Skipped: []string{"team x is left out"}, IDs: map[int64]int64{5: 50}}}
	projects := &sectionRec{out: addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Projects", N: 0}}}}
	e.c.addOns.AccountData = []AccountDataSection{teams.section("teams", 2), projects.section("projects", 1)}
	data := json.RawMessage(`{"a":1}`)
	f := withSections(mondayFile(), map[string]entity.AccountExportSection{
		"projects": {Version: 1, Data: data}, "teams": {Version: 1, Data: data}, "zebra": {Version: 1, Data: data},
	})
	n, err := e.check(ctx, impUser, f)
	want := []entity.AccountImportedCount{{Label: "Teams", Count: 2}, {Label: "Projects"}}
	skipped := []string{`section "zebra" is left out: this server does not have what it is for`, "team x is left out"}
	if err != nil || !reflect.DeepEqual(n.AddOns, want) || !reflect.DeepEqual(n.Skipped, skipped) || n.Unchanged != 1 {
		t.Fatalf("the check answered %+v, %v", n, err)
	}
	if len(teams.checked) != 1 || len(teams.written) != 0 || count(t, e, &model.Preset{}, "body = ?", "teams") != 0 {
		t.Errorf("a check checked %d times and wrote %d", len(teams.checked), len(teams.written))
	}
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
	if want := `{"projects":"2026-12-09T10:00:00Z","teams":"2026-12-07T10:00:00Z"}`; row.Sections != want {
		t.Errorf("section cutoffs %s, want %s", row.Sections, want)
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
	ctx := context.Background()
	if out, err := c.exportSections(ctx, 7); err != nil || out == nil || len(out) != 0 {
		t.Errorf("no add-on exported %v, %v: want an empty object", out, err)
	}
	empty := rec.section("empty", 1)
	empty.Export = func(context.Context, int64) (json.RawMessage, error) { return nil, nil }
	c.addOns.AccountData = []AccountDataSection{rec.section("teams", 3), empty}
	out, err := c.exportSections(ctx, 7)
	if err != nil || !reflect.DeepEqual(out, map[string]entity.AccountExportSection{"teams": {Version: 3, Data: json.RawMessage(`{"of":7}`)}}) {
		t.Errorf("exported %v, %v", out, err)
	}
	failing := errors.New("away")
	for want, export := range map[error]func(context.Context, int64) (json.RawMessage, error){
		failing:                func(context.Context, int64) (json.RawMessage, error) { return nil, failing },
		ErrAccountSection:      func(context.Context, int64) (json.RawMessage, error) { return json.RawMessage("{"), nil },
		ErrAccountSectionPanic: func(context.Context, int64) (json.RawMessage, error) { panic("no") },
	} {
		s := rec.section("teams", 1)
		s.Export = export
		c.addOns.AccountData = []AccountDataSection{s}
		if _, err := c.exportSections(ctx, 7); !errors.Is(err, want) || !strings.Contains(err.Error(), "teams") {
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
	n, err := e.c.ImportAccountData(context.Background(), entity.AccountImportRequest{UserID: impUser, PersonID: person, JobID: 1, File: f})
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

// The schedules named stop at the cap, and the rest are counted.
func TestImportAccountData_CountsTheSchedulesPastTheCap(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	for i := range int64(entity.AccountImportMaxProblems + 3) {
		task := cutoffTask(mfID(mon09, 100+i), monSite, 0, "Daily", mon09)
		task.Status, task.CronSchedule = "cron", "0 9 * * *"
		f.Tasks = append(f.Tasks, task)
	}
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || len(n.Schedules) != entity.AccountImportMaxProblems+1 || n.Schedules[entity.AccountImportMaxProblems] != "and 3 more" {
		t.Errorf("%d schedules, %v", len(n.Schedules), err)
	}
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
	if rs, err := e.controller.ExportAccountData(context.Background(), exportRequest()); !errors.Is(err, failing) || rs != nil {
		t.Errorf("exported %v, %v", rs, err)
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

// A section may bring in the triggers into its add-on's targets: whoever
// approves is shown each that would run, and told of those it does not.
func TestImportAccountData_TriggersIntoAnAddOnsTarget(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if err := e.db.Create(&model.Event{ID: 700, UserID: impUser, Name: "deployed", PayloadGuidelines: "Which build"}).Error; err != nil {
		t.Fatal(err)
	}
	comes, paused, not, later := mfID(mon09, 401), mfID(mon09, 402), mfID(mon09, 403), mfID(mon10.Add(time.Second), 404)
	into := func(id int64, title string) entity.AccountExportTrigger {
		return entity.AccountExportTrigger{ID: id, TargetKind: "project", TargetID: 5, AccountExportWork: entity.AccountExportWork{EventID: evDeployed, Title: title, Paused: id == paused}}
	}
	rec := &sectionRec{out: addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Projects", N: 1}}, Triggers: []int64{comes, paused, 9}}}
	e.c.addOns.AccountData = []AccountDataSection{rec.section("projects", 1)}
	file := func() *entity.AccountExport {
		f := withSections(eventsFile(), map[string]entity.AccountExportSection{"projects": {Version: 1, Data: json.RawMessage("{}")}})
		f.Triggers = []entity.AccountExportTrigger{into(comes, " File\x00 it "+strings.Repeat("x", 300)), into(paused, "Waits"), into(not, "Lost"), into(later, "Late")}
		return f
	}
	n, err := e.check(ctx, impUser, file())
	if want := []string{"File it " + strings.Repeat("x", 246) + ", on event deployed in a project"}; err != nil || !reflect.DeepEqual(n.ActiveTriggers, want) || n.Triggers != 0 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	said := strings.Join(n.Skipped, "\n")
	if !strings.Contains(said, `trigger "Lost" is left out: it starts work in a "project"`) || !strings.Contains(said, `trigger "Late" is left out: it was made while`) || strings.Contains(said, "File") || strings.Contains(said, "Waits") {
		t.Errorf("said %q", said)
	}
	if got := rec.checked[0].Events; got[evDeployed] != 700 || len(got) != len(eventsFile().Events) {
		t.Errorf("the section is given the events %v", got)
	}
	if again, err := e.bring(ctx, impUser, 1, file()); err != nil || !reflect.DeepEqual(again.ActiveTriggers, n.ActiveTriggers) {
		t.Errorf("imported %+v, %v", again, err)
	}
	// Nor is one that no section brings in left out twice.
	f := file()
	f.ExportedAt, rec.out.Triggers = tue10, nil
	f.Triggers = f.Triggers[:3]
	if n, err = e.bring(ctx, impUser, 2, f); err != nil || n.Unchanged < 3 || strings.Contains(strings.Join(n.Skipped, "\n"), "trigger") {
		t.Errorf("imported %+v, %v", n, err)
	}
	// More than a person is shown refuse the file.
	f = file()
	f.ExportedAt = tue10.Add(time.Hour)
	f.Triggers = nil
	for i := range entity.AccountImportMaxTriggers + 1 {
		f.Triggers = append(f.Triggers, into(mfID(mon12, 500+int64(i)), "T"))
		rec.out.Triggers = append(rec.out.Triggers, f.Triggers[i].ID)
	}
	_, err = e.check(ctx, impUser, f)
	if p := refusal(t, err); len(p) != 1 || p[0] != "it has more than 1000 triggers that would run, the most an import brings in" {
		t.Errorf("refused for %q", p)
	}
}
