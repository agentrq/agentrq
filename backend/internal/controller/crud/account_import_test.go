// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_image "github.com/agentrq/agentrq/backend/internal/service/mocks/image"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The account an import goes into, and its rows already there.
const (
	impUser       int64 = 700
	impSupervisor int64 = 710
)

var (
	impAt = time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	// impExported is when importFile was exported: after every id in it.
	impExported = impAt.Add(24 * time.Hour)
)

// mfID is the id a generator made at at, with seq for its sequence and node.
func mfID(at time.Time, seq int64) int64 {
	return at.Sub(time.Unix(1717200000, 0)).Milliseconds()<<23 | seq
}

// fid is the file's id n, made at impAt; 0 is none.
func fid(n int64) int64 {
	if n == 0 {
		return 0
	}
	return mfID(impAt, n)
}

// testMemoryRule stands in for the memory tool's rule, which this package
// cannot import: lowercase, ending in .md, and short.
func testMemoryRule(t *testing.T) {
	t.Helper()
	before := MemoryRule
	MemoryRule = func(name, content string) (string, error) {
		name = strings.ToLower(strings.TrimSpace(name))
		if !strings.HasSuffix(name, ".md") {
			return "", fmt.Errorf("memory name %q is not usable", name)
		}
		if len(content) > 64 {
			return "", fmt.Errorf("memory is %d bytes; the limit is 64 bytes", len(content))
		}
		return name, nil
	}
	t.Cleanup(func() { MemoryRule = before })
}

type importEnv struct {
	c     *controller
	db    *gorm.DB
	image *mock_image.MockService
}

// newImportEnv is a controller on a real database holding the account, with
// a supervisor when supervised, an account preset "review", a supervisor
// preset "ship", a supervisor memory "memory.md" and the display settings
// it stored.
func newImportEnv(t *testing.T, supervised bool, display string) *importEnv {
	t.Helper()
	testMemoryRule(t)
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "import.db")+"?_pragma=synchronous(0)"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.Memory{}, &model.Preset{}, &model.PanoDoc{}, &model.PanoDocTask{}, &model.TaskBlocker{}, &model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.AccountLeaver{}, &model.AccountDeletion{}, &model.AccountSetting{}, &model.TaskStateTransition{}, &model.AccountImport{}, &model.AccountMove{}, &model.AccountExport{}, &model.AccountImportJob{}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(addontest.Accounts{}.Migrate(db), addontest.Accounts{}.Create(db, addon.Account{ID: impUser, Email: "ada@example.com"})); err != nil {
		t.Fatal(err)
	}
	rows := []any{&model.Preset{ID: fid(1), UserID: impUser, Name: "review", Body: "Review it"}}
	if supervised {
		rows = append(rows,
			&model.Workspace{ID: impSupervisor, UserID: impUser, Name: "supervisor", Description: "mine", CreatedAt: impAt},
			&model.Preset{ID: fid(2), UserID: impUser, WorkspaceID: impSupervisor, Name: "ship", Body: "Ship it"},
			&model.Memory{ID: fid(3), UserID: impUser, WorkspaceID: impSupervisor, Name: "memory.md", Content: "# index", Version: 4},
		)
	}
	if display != "" {
		rows = append(rows, &model.AccountSetting{UserID: impUser, Name: entity.SettingsDisplay, Value: display})
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	img := mock_image.NewMockService(gomock.NewController(t))
	return &importEnv{
		c:     &controller{repository: base.NewWithAccounts(&realDB{db: db}, func() addon.Accounts { return accounts.WithRoot(addontest.Accounts{}) }), idgen: &seqIDGen{n: 90000}, image: img},
		db:    db,
		image: img,
	}
}

// bring imports file into the account uid as its owner, as the job's run.
func (e *importEnv) bring(ctx context.Context, uid, job int64, file *entity.AccountExport) (entity.AccountImported, error) {
	return e.c.ImportAccountData(ctx, entity.AccountImportRequest{UserID: uid, PersonID: uid, JobID: job, File: file, Approved: e.approved(ctx, uid, file)})
}

// approved is what a person would have approved of file, "" once it is refused.
func (e *importEnv) approved(ctx context.Context, uid int64, file *entity.AccountExport) string {
	n, _ := e.check(ctx, uid, file)
	return n.Approval
}

// check is bring's check.
func (e *importEnv) check(ctx context.Context, uid int64, file *entity.AccountExport) (entity.AccountImported, error) {
	return e.c.CheckAccountImport(ctx, entity.AccountImportRequest{UserID: uid, PersonID: uid, File: file})
}

// impIcon is an icon as the server keeps them.
var impIcon = func() string {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
		panic(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}()

// importFile is a valid export: the exporting account's supervisor (1), a
// workspace (2) with a fork (3), and one in the server's own folder (4);
// presets, memories, a doc, tasks of every kind and the settings.
func importFile() *entity.AccountExport {
	archived := impAt.Add(time.Hour)
	return &entity.AccountExport{
		Version:    entity.AccountExportVersion,
		ExportedAt: impExported,
		Settings: entity.AccountSettings{
			entity.SettingsDisplay: {entity.SettingTimeFormat: entity.TimeFormat24h},
		},
		Workspaces: []entity.AccountExportWorkspace{
			{ID: fid(1), Name: "supervisor", Description: "theirs", CreatedAt: impAt},
			{ID: fid(3), Name: "Site (fork)", ForkOfID: fid(2), Icon: "not-an-image", WorkingDirectory: DefaultWorkingDirectory(fid(3)), SelfLearningLoopNote: "the fork's own", CreatedAt: impAt},
			{ID: fid(2), Name: " Site ", Description: "d", Icon: impIcon, WorkingDirectory: "/srv/site", SelfLearningLoopNote: "learn", CreatedAt: impAt},
			{ID: fid(4), Name: "Notes", WorkingDirectory: "", CreatedAt: time.Time{}, ArchivedAt: &archived},
		},
		Presets: []entity.AccountExportPreset{
			{WorkspaceID: 0, Name: "review", Body: "Review it", CreatedAt: impAt},
			{WorkspaceID: 0, Name: "Plan", Body: "Plan it", CreatedAt: impAt},
			{WorkspaceID: fid(1), Name: "ship", Body: "Ship it", CreatedAt: impAt},
			{WorkspaceID: fid(1), Name: "land", Body: "Land it", CreatedAt: impAt},
			{WorkspaceID: fid(2), Name: "ship", Body: "Ship the site", CreatedAt: impAt},
		},
		Memories: []entity.AccountExportMemory{
			{WorkspaceID: fid(1), Name: "memory.md", Content: "# index", UpdatedAt: impAt},
			{WorkspaceID: fid(1), Name: "Notes.md", Content: "n", UpdatedAt: impAt},
			{WorkspaceID: fid(2), Name: "memory.md", Content: "# site", UpdatedAt: impAt},
		},
		PanoDocs: []entity.AccountExportPanoDoc{
			{ID: fid(5), Title: " Plan ", Markdown: "# Plan\n- [x] one\n- [ ] two", CreatedAt: impAt, UpdatedAt: impAt},
		},
		Tasks: []entity.AccountExportTask{
			{ID: fid(20), WorkspaceID: fid(1), Title: "Route", Status: "notstarted", CreatedBy: "human", Assignee: "agent", CreatedAt: impAt, UpdatedAt: impAt},
			{ID: fid(21), WorkspaceID: fid(2), Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: impAt, UpdatedAt: impAt,
				Messages: []entity.AccountExportMessage{{Sender: "human", Text: "go", CreatedAt: impAt}, {Sender: "agent", Text: "done", CreatedAt: impAt.Add(time.Minute)}}},
			{ID: fid(22), WorkspaceID: fid(2), ParentID: fid(21), Title: "Part", Status: "ongoing", CreatedBy: "agent", Assignee: "agent", CreatedAt: impAt, UpdatedAt: impAt},
			{ID: fid(23), WorkspaceID: fid(3), Title: "Daily", Status: "cron", CronSchedule: "0 9 * * *", CreatedBy: "human", Assignee: "agent", CreatedAt: impAt, UpdatedAt: impAt},
			{ID: fid(24), WorkspaceID: fid(4), Title: "  ", Status: "blocked", CreatedBy: "human", Assignee: "human"},
			{ID: fid(25), WorkspaceID: fid(4), Title: "No", Status: "rejected", CreatedBy: "agent", Assignee: "human", CreatedAt: impAt, UpdatedAt: impAt},
		},
	}
}

func TestImportAccountData_BringsEverythingInAsTheAccountsOwn(t *testing.T) {
	e := newImportEnv(t, true, "")
	// What is no image, or larger than the server keeps one, is not decoded.
	e.image.EXPECT().ResizeBase64(impIcon, 32, 32).Return("small-icon", nil).Times(2) // checked, and imported

	n, err := e.bring(context.Background(), impUser, 0, importFile())
	if err != nil {
		t.Fatalf("ImportAccountData returned %v", err)
	}
	want := entity.AccountImported{Workspaces: 3, Tasks: 6, Messages: 2, Memories: 2, Presets: 3, PanoDocs: 1, Settings: 1, Schedules: []string{"Daily"}}
	if !reflect.DeepEqual(n, want) {
		t.Errorf("imported %+v, want %+v", n, want)
	}

	var workspaces []model.Workspace
	e.db.Where("user_id = ? AND id <> ?", impUser, impSupervisor).Order("id").Find(&workspaces)
	if len(workspaces) != 3 {
		t.Fatalf("workspaces %+v, want 3 new ones", workspaces)
	}
	byName := map[string]model.Workspace{}
	for _, w := range workspaces {
		if w.ID > 100000 {
			t.Errorf("workspace %q kept the file's id %d", w.Name, w.ID)
		}
		if !w.ClearContextDefault || w.InputSendDelaySeconds != defaultInputSendDelaySeconds {
			t.Errorf("workspace %q has %+v, want a new workspace's defaults", w.Name, w)
		}
		byName[w.Name] = w
	}
	site, fork, notes := byName["Site"], byName["Site (fork)"], byName["Notes"]
	if site.Icon != "small-icon" || site.WorkingDirectory != "/srv/site" || site.SelfLearningLoopNote != "learn" {
		t.Errorf("site %+v, want its icon resized and its folder and note as they were", site)
	}
	if fork.ForkOfID != site.ID || fork.ArchivedAt != nil || fork.Icon != "" || fork.WorkingDirectory != DefaultWorkingDirectory(fork.ID) || fork.SelfLearningLoopNote != "learn" {
		t.Errorf("fork %+v, want a fork of %d with its settings, no icon, in its own folder", fork, site.ID)
	}
	if notes.WorkingDirectory != DefaultWorkingDirectory(notes.ID) || notes.CreatedAt.IsZero() || notes.ArchivedAt == nil {
		t.Errorf("notes %+v, want its own folder, a time, and archived", notes)
	}
	var sup model.Workspace
	e.db.Take(&sup, impSupervisor)
	if sup.Description != "mine" {
		t.Errorf("the supervisor's description is %q: the file's replaced the account's", sup.Description)
	}

	var tasks []model.Task
	e.db.Where("user_id = ?", impUser).Order("id").Find(&tasks)
	got := map[string]model.Task{}
	for _, tk := range tasks {
		got[tk.Title] = tk
	}
	switch {
	case got["Route"].WorkspaceID != impSupervisor || got["Route"].Status != "blocked":
		t.Errorf("Route %+v, want blocked in the account's supervisor", got["Route"])
	case got["Fix"].WorkspaceID != site.ID || got["Fix"].Status != "completed" || got["Fix"].Body != "b":
		t.Errorf("Fix %+v, want completed in the new site", got["Fix"])
	case got["Route"].ID != fid(20) || got["Fix"].ID != fid(21):
		t.Errorf("Route %d and Fix %d, want the file's ids kept", got["Route"].ID, got["Fix"].ID)
	case got["Part"].ParentID != got["Fix"].ID || got["Part"].Status != "blocked":
		t.Errorf("Part %+v, want blocked under Fix %d", got["Part"], got["Fix"].ID)
	case got["Daily"].Status != "cron" || got["Daily"].CronSchedule != "0 9 * * *" || got["Daily"].WorkspaceID != fork.ID:
		t.Errorf("Daily %+v, want its schedule kept in the fork", got["Daily"])
	case got[entity.UntitledTaskTitle].Status != "blocked" || got[entity.UntitledTaskTitle].CreatedAt.IsZero():
		t.Errorf("the untitled task %+v, want blocked, named and timed", got[entity.UntitledTaskTitle])
	case got["No"].Status != "rejected":
		t.Errorf("No %+v, want rejected", got["No"])
	}

	var history []model.TaskStateTransition
	e.db.Where("user_id = ?", impUser).Order("task_id").Find(&history)
	states := map[int64]model.TaskState{}
	for _, h := range history {
		if h.FromState != model.TaskStateNone || h.WorkspaceID == 0 {
			t.Errorf("history %+v, want it to start from none in the task's workspace", h)
		}
		states[h.TaskID] = h.ToState
	}
	if len(history) != 6 || states[got["Route"].ID] != model.TaskStateBlocked || states[got["Daily"].ID] != model.TaskStateCron ||
		!history[0].CreatedAt.Equal(tasks[0].UpdatedAt) {
		t.Errorf("history %+v, want each task's status as of its last change", history)
	}

	var messages []model.Message
	e.db.Where("task_id = ?", got["Fix"].ID).Order("created_at").Find(&messages)
	if len(messages) != 2 || messages[0].Text != "go" || messages[1].Sender != "agent" || messages[0].UserID != impUser {
		t.Errorf("messages %+v, want Fix's two, the account's", messages)
	}

	var presets []model.Preset
	e.db.Where("user_id = ?", impUser).Order("workspace_id, name").Find(&presets)
	var names []string
	for _, p := range presets {
		where := map[int64]string{0: "account", impSupervisor: "supervisor", site.ID: "site"}[p.WorkspaceID]
		names = append(names, where+"/"+p.Name)
	}
	if got := strings.Join(names, ","); got != "account/plan,account/review,supervisor/land,supervisor/ship,site/ship" {
		t.Errorf("presets %s", got)
	}

	var memories []model.Memory
	e.db.Where("user_id = ?", impUser).Order("workspace_id, name").Find(&memories)
	names = nil
	for _, m := range memories {
		names = append(names, fmt.Sprintf("%d/%s/%d", m.WorkspaceID, m.Name, m.Version))
	}
	if got, want := strings.Join(names, ","), fmt.Sprintf("%d/memory.md/4,%d/notes.md/1,%d/memory.md/1", impSupervisor, impSupervisor, site.ID); got != want {
		t.Errorf("memories %s, want %s", got, want)
	}

	var doc model.PanoDoc
	e.db.Where("user_id = ?", impUser).Take(&doc)
	if doc.ID != fid(5) || doc.Title != "Plan" || doc.ChecklistDone != 1 || doc.ChecklistTotal != 2 || doc.Excerpt == "" || doc.SizeBytes != len(doc.Markdown) || doc.Version != 1 {
		t.Errorf("doc %+v", doc)
	}
	if ttl := doc.ExpiresAt.Sub(time.Now()); doc.TTLDays != PanoDefaultTTLDays || ttl < time.Duration(PanoDefaultTTLDays-1)*24*time.Hour {
		t.Errorf("doc lives %d days, to %v: want a new doc's", doc.TTLDays, doc.ExpiresAt)
	}

	var setting model.AccountSetting
	e.db.Where("user_id = ?", impUser).Take(&setting)
	if setting.Value != `{"timeFormat":"24h"}` {
		t.Errorf("settings %q, want the file's", setting.Value)
	}

	var last model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&last)
	if !last.ExportedAt.Equal(impExported) || last.JobID != 0 ||
		last.Result != `{"workspaces":3,"tasks":6,"messages":2,"memories":2,"presets":3,"panoDocs":1,"settings":1,"schedules":["Daily"],"unchanged":0}` {
		t.Errorf("last import %+v, want the file's export time and what it brought", last)
	}
}

func TestImportAccountData_TheFilesSupervisorComesInWhenTheAccountHasNone(t *testing.T) {
	e := newImportEnv(t, false, `{"timeFormat":"24h"}`)
	e.image.EXPECT().ResizeBase64(gomock.Any(), 32, 32).Return("", nil).AnyTimes()
	file := importFile()
	// No supervisor here, so nothing of it is the account's yet.
	file.Presets = file.Presets[1:]
	n, err := e.bring(context.Background(), impUser, 0, file)
	if err != nil {
		t.Fatalf("ImportAccountData returned %v", err)
	}
	if n.Workspaces != 4 || n.Memories != 3 || n.Settings != 0 {
		t.Errorf("imported %+v, want the supervisor as a fourth workspace with its memories, and no setting", n)
	}
	var sup model.Workspace
	if err := e.db.Where("user_id = ? AND name = ?", impUser, "supervisor").Take(&sup).Error; err != nil || sup.Description != "theirs" {
		t.Errorf("supervisor %+v (%v), want the file's", sup, err)
	}
}

func TestImportAccountData_NoAccountIsNotFound(t *testing.T) {
	e := newImportEnv(t, true, "")
	if _, err := e.bring(context.Background(), impUser+1, 0, &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: impExported}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("ImportAccountData returned %v, want ErrNotFound", err)
	}
}

func TestImportAccountData_ARefusedFileWritesNothing(t *testing.T) {
	e := newImportEnv(t, true, "")
	e.image.EXPECT().ResizeBase64(gomock.Any(), 32, 32).Return("", nil).AnyTimes()
	file := importFile()
	file.Tasks[0].Status = "lost"
	_, err := e.bring(context.Background(), impUser, 0, file)
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) {
		t.Fatalf("ImportAccountData returned %v, want a refusal", err)
	}
	var n int64
	e.db.Model(&model.Workspace{}).Count(&n)
	if n != 1 {
		t.Errorf("%d workspaces, want the account's supervisor only", n)
	}
}

func TestCheckAccountImport_CountsAndWritesNothing(t *testing.T) {
	e := newImportEnv(t, true, `{"timeFormat":"24h"}`)
	e.image.EXPECT().ResizeBase64(gomock.Any(), 32, 32).Return("", nil).AnyTimes()
	n, err := e.check(context.Background(), impUser, importFile())
	if err != nil {
		t.Fatalf("CheckAccountImport returned %v", err)
	}
	if n.Workspaces != 3 || n.Tasks != 6 || n.Settings != 0 {
		t.Errorf("would import %+v", n)
	}
	var count int64
	e.db.Model(&model.Task{}).Count(&count)
	if count != 0 {
		t.Errorf("a check wrote %d tasks", count)
	}
}

func TestCheckAccountImport_AFailedReadIsItsError(t *testing.T) {
	e := newImportEnv(t, true, "")
	if err := e.db.Migrator().DropTable(&model.Preset{}); err != nil {
		t.Fatal(err)
	}
	_, err := e.check(context.Background(), impUser, importFile())
	var refused *entity.AccountImportRefused
	if err == nil || errors.As(err, &refused) {
		t.Errorf("CheckAccountImport returned %v, want the read's error", err)
	}
}

// What an account still has of a workspace deleted long ago refuses no file:
// it stays out, said in a line for each kind, and all else comes in.
func TestImportAccountData_LeavesOutWhatIsLeftOfADeletedWorkspace(t *testing.T) {
	e := newImportEnv(t, true, "")
	e.image.EXPECT().ResizeBase64(impIcon, 32, 32).Return("small-icon", nil).AnyTimes()
	f := importFile()
	f.Presets = append(f.Presets, entity.AccountExportPreset{WorkspaceID: fid(99), Name: "old", Body: "b", CreatedAt: impAt})
	for i := range entity.AccountImportMaxProblems + 5 {
		f.Memories = append(f.Memories, entity.AccountExportMemory{WorkspaceID: fid(99), Name: fmt.Sprintf("m%d.md", i), Content: "x", UpdatedAt: impAt})
	}

	n, err := e.bring(context.Background(), impUser, 0, f)
	if err != nil {
		t.Fatalf("ImportAccountData returned %v", err)
	}
	if n.Presets != 3 || n.Memories != 2 || n.Tasks != 6 {
		t.Errorf("imported %+v, want 3 presets, 2 memories and 6 tasks", n)
	}
	if len(n.Skipped) != 2 || n.Skipped[0] != `Presets of workspaces that are not in the file are left out: "old"` ||
		!strings.HasPrefix(n.Skipped[1], `Memories of workspaces that are not in the file are left out: "m0.md", "m1.md", `) || !strings.HasSuffix(n.Skipped[1], " more") {
		t.Errorf("left out %q, want a line for the preset and one for the memories", n.Skipped)
	}
	var came int64
	e.db.Model(&model.Memory{}).Where("name LIKE ?", "m_.md").Count(&came)
	if came != 0 {
		t.Errorf("%d memories of no workspace came in", came)
	}
}

// Every refusal, each from one change to a valid file, against an account
// with a supervisor and the 12h time format stored.
func TestCheckAccountImport_RefusesWithEveryProblem(t *testing.T) {
	cases := []struct {
		name   string
		change func(f *entity.AccountExport)
		want   string
	}{
		{"another version", func(f *entity.AccountExport) { f.Version = 2 }, "it is a version 2 export; this server reads version 1"},
		{"no file", func(f *entity.AccountExport) { *f = entity.AccountExport{} }, "it is not an AgentRQ data export"},
		{"an id that is not one", func(f *entity.AccountExport) { f.Tasks[5].ParentID = -1 }, `task "No" has an id that is not one AgentRQ makes`},
		{"an archived fork", func(f *entity.AccountExport) { f.Workspaces[1].ArchivedAt = &impAt }, `workspace "Site (fork)" is an archived fork`},
		{"a fork of an archived workspace", func(f *entity.AccountExport) { f.Workspaces[2].ArchivedAt = &impAt }, `workspace "Site (fork)" is a fork of an archived workspace`},
		{"a workspace with no id", func(f *entity.AccountExport) { f.Workspaces[1].ID = 0 }, "workspace 2 of the file has no id"},
		{"a workspace twice", func(f *entity.AccountExport) { f.Workspaces = append(f.Workspaces, f.Workspaces[3]) }, `workspace "Notes" appears twice`},
		{"two supervisors", func(f *entity.AccountExport) {
			f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: fid(9), Name: "supervisor"})
		}, "it has 2 workspaces named supervisor that are not archived; rename or archive all but one, and export again"},
		{"a workspace with no name", func(f *entity.AccountExport) { f.Workspaces[3].Name = " " }, "a workspace has no name"},
		{"a fork's parent that cannot come in", func(f *entity.AccountExport) { f.Workspaces[2].Name = "" }, "a workspace has no name"},
		{"a long workspace name", func(f *entity.AccountExport) { f.Workspaces[3].Name = strings.Repeat("é", 129) }, "the name is longer than 128 characters"},
		{"a NUL in a workspace", func(f *entity.AccountExport) { f.Workspaces[3].Description = "a\x00b" }, `workspace "Notes" holds a NUL character`},
		{"a fork of nothing", func(f *entity.AccountExport) { f.Workspaces[2].ForkOfID = fid(99) }, "is a fork of a workspace the file does not have"},
		{"a fork of a fork", func(f *entity.AccountExport) { f.Workspaces[3].ForkOfID = fid(3) }, `workspace "Notes" is a fork of a fork`},
		{"a fork of itself", func(f *entity.AccountExport) { f.Workspaces[3].ForkOfID = fid(4) }, `workspace "Notes" is a fork of a fork`},
		{"a folder that is not absolute", func(f *entity.AccountExport) { f.Workspaces[3].WorkingDirectory = "notes" }, "working directory must be an absolute path"},
		{"a preset of a workspace made since", func(f *entity.AccountExport) { f.Presets[1].WorkspaceID = mfID(impExported.Add(time.Minute), 99) }, `preset "Plan" belongs to a workspace the file does not have`},
		{"a memory of a file with no workspace", func(f *entity.AccountExport) { f.Workspaces, f.Tasks, f.Presets = nil, nil, nil }, `memory "memory.md" belongs to a workspace the file does not have`},
		{"a preset of a fork", func(f *entity.AccountExport) { f.Presets[1].WorkspaceID = fid(3) }, `preset "Plan" belongs to a fork, "Site (fork)"`},
		{"a preset name", func(f *entity.AccountExport) { f.Presets[1].Name = "a b" }, `preset "a b": preset name "a b" is not usable`},
		{"a NUL in a preset", func(f *entity.AccountExport) { f.Presets[1].Body = "a\x00" }, `preset "Plan" holds a NUL character`},
		{"a preset twice", func(f *entity.AccountExport) { f.Presets = append(f.Presets, f.Presets[4]) }, `preset "ship" appears twice`},
		{"an account preset taken", func(f *entity.AccountExport) { f.Presets[0].Body = "Review it again" }, `preset "review": your account already has a preset by that name`},
		{"a supervisor preset taken", func(f *entity.AccountExport) { f.Presets[2].Body = "Ship it now" }, `preset "ship": your workspace "supervisor" already has a preset by that name`},
		{"too many presets", func(f *entity.AccountExport) {
			for i := range MaxPresetsPerWorkspace {
				f.Presets = append(f.Presets, entity.AccountExportPreset{WorkspaceID: fid(2), Name: fmt.Sprintf("p%d", i), Body: "b"})
			}
		}, "a workspace keeps up to 100 presets; the file brings more"},
		{"a memory of no workspace", func(f *entity.AccountExport) { f.Memories[2].WorkspaceID = 0 }, `memory "memory.md" belongs to no workspace`},
		{"a memory of a fork", func(f *entity.AccountExport) { f.Memories[2].WorkspaceID = fid(3) }, `memory "memory.md" belongs to a fork`},
		{"a memory name", func(f *entity.AccountExport) { f.Memories[2].Name = "notes" }, `memory "notes": memory name "notes" is not usable`},
		{"a NUL in a memory", func(f *entity.AccountExport) { f.Memories[2].Content = "\x00" }, `memory "memory.md" holds a NUL character`},
		{"a memory twice", func(f *entity.AccountExport) { f.Memories = append(f.Memories, f.Memories[2]) }, `memory "memory.md" appears twice`},
		{"a supervisor memory taken", func(f *entity.AccountExport) { f.Memories[0].Content = "# other" }, `memory "memory.md": your workspace "supervisor" already has a memory by that name`},
		{"a doc with no id", func(f *entity.AccountExport) { f.PanoDocs[0].ID = 0 }, `Pano doc " Plan " has no id`},
		{"a doc twice", func(f *entity.AccountExport) { f.PanoDocs = append(f.PanoDocs, f.PanoDocs[0]) }, `Pano doc " Plan " appears twice`},
		{"a doc with no title", func(f *entity.AccountExport) { f.PanoDocs[0].Title = "" }, "a Pano doc has no title"},
		{"a long doc title", func(f *entity.AccountExport) { f.PanoDocs[0].Title = strings.Repeat("t", PanoMaxTitleChars+1) }, "the title is longer than 200 characters"},
		{"a doc with no markdown", func(f *entity.AccountExport) { f.PanoDocs[0].Markdown = " " }, `Pano doc " Plan " has no markdown`},
		{"a long doc", func(f *entity.AccountExport) { f.PanoDocs[0].Markdown = strings.Repeat("m", PanoMaxMarkdownBytes+1) }, "over the 262144 byte limit"},
		{"a doc that is not UTF-8", func(f *entity.AccountExport) { f.PanoDocs[0].Markdown = "\xff" }, `Pano doc " Plan " holds characters a doc cannot`},
		{"a NUL in a doc", func(f *entity.AccountExport) { f.PanoDocs[0].Title = "a\x00" }, "holds characters a doc cannot"},
		{"a task with no id", func(f *entity.AccountExport) { f.Tasks[5].ID = 0 }, `task "No" has no id`},
		{"a task twice", func(f *entity.AccountExport) { f.Tasks = append(f.Tasks, f.Tasks[5]) }, `task "No" appears twice`},
		{"a task of no workspace here", func(f *entity.AccountExport) { f.Tasks[5].WorkspaceID = fid(99) }, `task "No" belongs to a workspace the file does not have`},
		{"a long task title", func(f *entity.AccountExport) { f.Tasks[5].Title = strings.Repeat("t", 256) }, "the title is longer than 255 characters"},
		{"a NUL in a task", func(f *entity.AccountExport) { f.Tasks[5].Body = "\x00" }, `task "No" holds a NUL character`},
		{"a task status", func(f *entity.AccountExport) { f.Tasks[5].Status = "lost" }, `task "No": "lost" is not a task status`},
		{"a task assignee", func(f *entity.AccountExport) { f.Tasks[5].Assignee = "bot" }, `task "No": its creator and assignee are each human or agent`},
		{"a task creator", func(f *entity.AccountExport) { f.Tasks[5].CreatedBy = "" }, `task "No": its creator and assignee are each human or agent`},
		{"a schedule missing", func(f *entity.AccountExport) { f.Tasks[3].CronSchedule = "" }, `task "Daily" is scheduled with no schedule`},
		{"a schedule wrong", func(f *entity.AccountExport) { f.Tasks[3].CronSchedule = "every day" }, `task "Daily": invalid cron schedule`},
		{"its own parent", func(f *entity.AccountExport) { f.Tasks[2].ParentID = fid(22) }, `task "Part" is its own ancestor`},
		{"a parent refused", func(f *entity.AccountExport) { f.Tasks[1].Status = "lost" }, `task "Fix": "lost" is not a task status`},
		{"its own ancestor", func(f *entity.AccountExport) { f.Tasks[1].ParentID = fid(22) }, `task "Fix" is its own ancestor`},
		{"two runs at once", func(f *entity.AccountExport) {
			f.Tasks = append(f.Tasks, entity.AccountExportTask{ID: fid(30), WorkspaceID: fid(2), ParentID: fid(21), Title: "Again", Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: impAt})
		}, `task "Again": its parent has another subtask created at the same moment`},
		{"a message's sender", func(f *entity.AccountExport) { f.Tasks[1].Messages[0].Sender = "system" }, `task "Fix": a message's sender is "system", not human or agent`},
		{"a NUL in a message", func(f *entity.AccountExport) { f.Tasks[1].Messages[1].Text = "\x00" }, `task "Fix": a message holds a NUL character`},
		{"a settings group", func(f *entity.AccountExport) { f.Settings["sound"] = map[string]string{"on": "yes"} }, `"sound" is not a group of account settings`},
		{"a setting", func(f *entity.AccountExport) { f.Settings[entity.SettingsDisplay]["theme"] = "dark" }, `"theme" is not one of the `},
		{"a setting's value", func(f *entity.AccountExport) { f.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] = "36h" }, `setting timeFormat "36h" is not one of`},
		{"a setting the account set otherwise", func(f *entity.AccountExport) {
			f.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] = entity.TimeFormat24h
		}, `setting timeFormat: you have "12h", the file "24h"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newImportEnv(t, true, `{"timeFormat":"12h"}`)
			e.image.EXPECT().ResizeBase64(gomock.Any(), 32, 32).Return("", nil).AnyTimes()
			file := importFile()
			file.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] = entity.TimeFormat12h
			tc.change(file)
			_, err := e.check(context.Background(), impUser, file)
			var refused *entity.AccountImportRefused
			if !errors.As(err, &refused) {
				t.Fatalf("CheckAccountImport returned %v, want a refusal", err)
			}
			if !strings.Contains(strings.Join(refused.Problems, "\n"), tc.want) {
				t.Errorf("problems %q, want one with %q", refused.Problems, tc.want)
			}
		})
	}
}

func TestCheckAccountImport_NamesSoManyProblemsAndCountsTheRest(t *testing.T) {
	e := newImportEnv(t, true, "")
	file := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: impExported}
	for i := range entity.AccountImportMaxProblems + 7 {
		file.Tasks = append(file.Tasks, entity.AccountExportTask{ID: fid(int64(i + 1)), WorkspaceID: fid(99), Title: fmt.Sprint(i)})
	}
	_, err := e.check(context.Background(), impUser, file)
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) {
		t.Fatalf("CheckAccountImport returned %v, want a refusal", err)
	}
	if len(refused.Problems) != entity.AccountImportMaxProblems+1 || refused.Problems[entity.AccountImportMaxProblems] != "and 7 more problems" || refused.Dropped != 7 {
		t.Errorf("%d problems ending %q", len(refused.Problems), refused.Problems[len(refused.Problems)-1])
	}
}

func TestCheckAccountImport_AStoredSettingTheFileAgreesWithIsNoChange(t *testing.T) {
	e := newImportEnv(t, true, `{"timeFormat":"24h"}`)
	file := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: impExported, Settings: entity.AccountSettings{
		entity.SettingsDisplay: {entity.SettingTimeFormat: entity.TimeFormat24h},
	}}
	n, err := e.check(context.Background(), impUser, file)
	if err != nil || n.Settings != 0 {
		t.Errorf("CheckAccountImport answered %+v, %v: want no setting to change", n, err)
	}
	file.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] = entity.TimeFormatBrowser
	e = newImportEnv(t, true, "")
	if n, err := e.check(context.Background(), impUser, file); err != nil || n.Settings != 0 {
		t.Errorf("CheckAccountImport answered %+v, %v: the default is no change", n, err)
	}
}

func TestCheckAccountImport_TheDefaultInTheFileIsNoClash(t *testing.T) {
	e := newImportEnv(t, true, `{"timeFormat":"24h"}`)
	// An export of an account that never set its clock says "browser".
	file := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: impExported, Settings: entity.AccountSettings{
		entity.SettingsDisplay: {entity.SettingTimeFormat: entity.TimeFormatBrowser},
	}}
	if n, err := e.check(context.Background(), impUser, file); err != nil || n.Settings != 0 {
		t.Errorf("CheckAccountImport answered %+v, %v: want no clash and no change", n, err)
	}
}

func TestCheckAccountImport_NoAccountIsNotFound(t *testing.T) {
	e := newImportEnv(t, true, "")
	if _, err := e.check(context.Background(), impUser+1, importFile()); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("CheckAccountImport returned %v, want ErrNotFound", err)
	}
}

func TestCheckAccountImport_RefusesMemoriesWithNoRuleToCheckThem(t *testing.T) {
	e := newImportEnv(t, true, "")
	MemoryRule = nil
	file := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: impExported,
		Workspaces: []entity.AccountExportWorkspace{{ID: fid(2), Name: "Site"}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: fid(2), Name: "memory.md"}},
	}
	_, err := e.check(context.Background(), impUser, file)
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) || refused.Problems[0] != `memory "memory.md": this server has no rule to check a memory by` {
		t.Errorf("CheckAccountImport returned %v", err)
	}
}
