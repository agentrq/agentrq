// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// The team skills of the Teams add-on over the server's skill store, as the
// server wires them: Alice (skUser) has the workspaces alpha (skWS), beta
// (skWS2) and gamma (skWS3), and Bob (skOther) theirs (skForgn). Team 1
// "core" holds both; team workspace 50 "backend" is the one alpha and
// theirs are shared into, and 52 "docs" the one beta is. Team 2 holds
// nobody of theirs.
const (
	skUser  = int64(482467435371298817)
	skOther = int64(482467435371298818)
	skWS    = int64(1001)
	skWS2   = int64(1002)
	skWS3   = int64(1003)
	skForgn = int64(2001) // belongs to skOther

	tkTeam, tkOtherTeam = int64(1), int64(2)
	tkBackend, tkDocs   = int64(50), int64(52)
	tkInfra             = int64(60) // team 2's

	// The sources an imported skill reads as.
	skillSourceGitHub = "github"
	skillSourceGitLab = "gitlab"
)

var (
	skUserStr  = monoflake.ID(skUser).String()
	skOtherStr = monoflake.ID(skOther).String()
)

// skillIDs numbers the rows the env makes.
type skillIDs struct{ n int64 }

func (s *skillIDs) NextID() int64 { s.n++; return s.n }

// skillChanges records the team skill changes the Teams add-on tells of.
type skillChanges struct{ events []string }

// changed records a team skill change as "action actor team": by an agent
// when it came over MCP, as the Teams add-on tells it, else by a person.
func (p *skillChanges) changed(ctx context.Context, action string, _, _, teamID, _ int64) {
	actor := "human"
	if entity.GetOrigin(ctx) == entity.OriginMCP {
		actor = "agent"
	}
	p.events = append(p.events, fmt.Sprintf("%s %s %d", action, actor, teamID))
}

// line is the changes, in order.
func (p *skillChanges) line() string { return strings.Join(p.events, ", ") }

// quietBus is the server's bus, which nothing here listens to.
type quietBus struct{ pubsub.Service }

func (quietBus) Publish(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	return &pubsub.PublishResponse{}, nil
}

// swapStorage is the skill storage the server and the Teams add-on write
// through: a test swaps what is under it for a failing one.
type swapStorage struct{ storage.Service }

type failingStorage struct {
	storage.Service
	failAfter int
	saves     int
}

func (f *failingStorage) Save(id, data string) error {
	f.saves++
	if f.saves > f.failAfter {
		return errors.New("disk full")
	}
	return f.Service.Save(id, data)
}

// switchLimiter lets everything through, an import too unless denied.
type switchLimiter struct{ deny bool }

func (*switchLimiter) AllowWorkspace(int64) bool     { return true }
func (*switchLimiter) AllowTask(int64) bool          { return true }
func (*switchLimiter) AllowMessage(int64) bool       { return true }
func (*switchLimiter) AllowTelemetry(int64) bool     { return true }
func (s *switchLimiter) AllowSkillImport(int64) bool { return !s.deny }

type fakeImporter struct {
	res   *skillimport.Result
	err   error
	url   string
	only  []string
	token string
	// listed says the last call was a List.
	listed bool
}

func (f *fakeImporter) Fetch(_ context.Context, rawURL string, only []string, token string) (*skillimport.Result, error) {
	f.url, f.only, f.token, f.listed = rawURL, only, token, false
	return f.res, f.err
}

func (f *fakeImporter) List(_ context.Context, rawURL string, token string) (*skillimport.Result, error) {
	f.url, f.only, f.token, f.listed = rawURL, nil, token, true
	return f.res, f.err
}

// Parse reads links as an importer for gitlab.example does.
func (f *fakeImporter) Parse(rawURL string) (skillimport.Source, error) {
	return skillimport.New("gitlab.example").Parse(rawURL)
}

func githubResult(skills ...skillimport.Skill) *skillimport.Result {
	return &skillimport.Result{
		Repo: "obra/superpowers", Ref: "main", Commit: strings.Repeat("a", 40),
		Skills:  skills,
		Skipped: []skillimport.Skip{{Name: "brainstorming", Path: "skills/brainstorming", Reason: "SKILL.md is 100000 bytes; the limit is 98304 bytes (96 KiB)"}},
	}
}

func gitlabResult(skills ...skillimport.Skill) *skillimport.Result {
	return &skillimport.Result{Host: "gitlab", Repo: "grp/sub/proj", Ref: "main", Commit: strings.Repeat("b", 40), Skills: skills}
}

func importedSkill(name, description string, extra ...skillimport.File) skillimport.Skill {
	files := append([]skillimport.File{{Path: "SKILL.md", Content: []byte(md(name, description))}}, extra...)
	return skillimport.Skill{Name: name, Description: description, Dir: "skills/" + name, Files: files}
}

func md(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n# " + name + "\n"
}

func ptr(v int64) *int64 { return &v }

type teamSkillEnv struct {
	db  *gorm.DB
	dir string
	ctx context.Context
	ids *skillIDs
	// c is the server's controller; params what it was made of.
	c      crud.Controller
	params crud.Params
	// files is the skill storage under both, and disk the one it starts
	// as; importer, limiter and importC what an import goes through.
	files    *swapStorage
	disk     storage.Service
	importer *fakeImporter
	limiter  *switchLimiter
	importC  crud.AddOnSkillImporter
	events   *skillChanges
	deployID int64
	// ts is the Teams add-on's team skills over this controller, as the
	// server builds them; maxSkills is their cap per team workspace.
	ts        teamskill.Controller
	maxSkills int
	accounts  addon.AccountSkills
	// written are the account skills the Teams add-on had written, by id.
	written map[int64]addon.NewAccountSkill
}

// newTeamSkillEnv is the fixture, the server's controller made of its
// params once opts have changed them.
func newTeamSkillEnv(t *testing.T, opts ...func(*teamSkillEnv)) *teamSkillEnv {
	t.Helper()
	// A file, not memory: the Git Sync workers read it on connections of
	// their own.
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "skills.db")+"?_pragma=busy_timeout(5000)&_pragma=synchronous(OFF)&_pragma=journal_mode(MEMORY)"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(append([]any{&model.User{}, &model.Workspace{}, &model.Skill{}, &model.SkillFile{}, &model.SkillShare{}, &model.WorkspaceSkill{},
		&model.GitHubInstallation{}, &model.GitLabConnection{}, &model.Memory{}, &model.WorkspaceGitSync{}}, teammodel.Models()...)...); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Workspace{ID: skWS, UserID: skUser, Name: "alpha"},
		&model.Workspace{ID: skWS2, UserID: skUser, Name: "beta"},
		&model.Workspace{ID: skWS3, UserID: skUser, Name: "gamma"},
		&model.Workspace{ID: skForgn, UserID: skOther, Name: "theirs"},
		&teammodel.Team{ID: tkTeam, Name: "core", Version: 1}, &teammodel.Team{ID: tkOtherTeam, Name: "ops", Version: 1},
		&teammodel.TeamMember{ID: 1, TeamID: tkTeam, UserID: skUser}, &teammodel.TeamMember{ID: 2, TeamID: tkTeam, UserID: skOther},
		&teammodel.TeamWorkspace{ID: tkBackend, TeamID: tkTeam, Name: "backend", NameKey: "backend", Version: 1},
		&teammodel.TeamWorkspace{ID: tkDocs, TeamID: tkTeam, Name: "docs", NameKey: "docs", Version: 1},
		&teammodel.TeamWorkspace{ID: tkInfra, TeamID: tkOtherTeam, Name: "infra", NameKey: "infra", Version: 1},
		&teammodel.WorkspaceShare{ID: 1, TeamID: tkTeam, WorkspaceID: skWS, UserID: skUser, TeamWorkspaceID: tkBackend},
		&teammodel.WorkspaceShare{ID: 2, TeamID: tkTeam, WorkspaceID: skForgn, UserID: skOther, TeamWorkspaceID: tkBackend},
		&teammodel.WorkspaceShare{ID: 3, TeamID: tkTeam, WorkspaceID: skWS2, UserID: skUser, TeamWorkspaceID: tkDocs},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	disk, err := storage.NewNested(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Attachments get a store of their own, so a skill blob written to the
	// wrong one shows up in blobs as missing.
	attachments, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &teamSkillEnv{db: db, dir: dir, ctx: context.Background(), ids: &skillIDs{n: 5000}, files: &swapStorage{Service: disk}, disk: disk,
		importer: &fakeImporter{}, limiter: &switchLimiter{}, events: &skillChanges{}, maxSkills: teamskill.DefaultSkillsPerWorkspace,
		written: map[int64]addon.NewAccountSkill{}}
	e.params = crud.Params{IDGen: e.ids, Repository: base.New(sqliteConn{db}), Storage: attachments, SkillStorage: e.files,
		PubSub: quietBus{}, Limiter: e.limiter, SkillImport: e.importer}
	for _, o := range opts {
		o(e)
	}
	e.c = crud.New(e.params)
	e.importC = e.c
	e.accounts = crud.AddOnAccountSkills(func() crud.AddOnAccountSkiller { return e.c }, e.ids.NextID)
	write := e.accounts.Write
	e.accounts.Write = func(ctx context.Context, userID int64, s addon.NewAccountSkill) (addon.WrittenSkill, error) {
		w, err := write(ctx, userID, s)
		if err == nil {
			e.written[w.ID] = s
		}
		return w, err
	}
	e.ts = teamskill.New(teamskill.Params{
		Store: teamStore(sqliteConn{db}), NextID: e.ids.NextID, Rules: crud.AddOnSkillRules(), Files: crud.AddOnSkillFiles(e.files),
		ImportSkills: crud.AddOnSkillImport(func() crud.AddOnSkillImporter { return e.importC }), Accounts: e.accounts,
		GitSyncChanged: e.c.GitSyncChanged, Owner: e.c.SkillOwner, OwnOn: e.c.OwnSkillsOn,
		Changed:   e.events.changed,
		MaxSkills: func() int { return e.maxSkills },
	})
	return e
}

// teamGitSync is the Teams add-on's part in Git Sync over e's server, as
// the server wires it with Teams on; count counts its pushes.
func teamGitSync(e *teamSkillEnv, count func(context.Context, addon.Count)) *addon.GitSync {
	return teamparts.GitSync(teamStore(sqliteConn{e.db}), func(ctx context.Context, skillID int64) ([]addon.SkillFile, error) {
		return e.ts.GitFiles(ctx, skillID)
	}, func(ctx context.Context, userID, _ int64, outcome string) {
		if count != nil {
			count(ctx, addon.Count{Action: teamentity.CountTeamGitSyncPush, UserID: userID, Outcome: outcome})
		}
	})
}

// teamGit is the Teams add-on's team workspace git sync over e's server,
// as the server wires it; count counts what it does.
func teamGit(e *teamSkillEnv, count func(context.Context, addon.Count)) teamgit.Controller {
	if count == nil {
		count = func(context.Context, addon.Count) {}
	}
	return teamgit.New(teamgit.Params{
		Store: teamStore(sqliteConn{e.db}), NextID: e.ids.NextID, GitTarget: crud.AddOnGitTarget,
		GitRepositories: crud.AddOnGitRepositories(func() crud.AddOnGitRepositoryLister { return e.c }), GitSyncChanged: e.c.GitSyncChanged,
		Count: count,
	})
}

// noImporter makes the imports go through a server that has no importer.
func (e *teamSkillEnv) noImporter() {
	p := e.params
	p.SkillImport = nil
	e.importC = crud.New(p)
}

func (e *teamSkillEnv) member(user int64) teamentity.TeamSkillsRequest {
	return teamentity.TeamSkillsRequest{UserID: user, TeamID: tkTeam, TeamWorkspaceID: tkBackend}
}

// agentSave saves a file from a workspace, as its agent's skills tool does.
func (e *teamSkillEnv) agentSave(ws int64, user, name, path, content string, version *int64) (*teamentity.TeamSkillFileResponse, error) {
	return e.ts.SaveWorkspaceTeamSkillFile(entity.WithOrigin(e.ctx, entity.OriginMCP), teamentity.SaveWorkspaceTeamSkillFileRequest{
		WorkspaceID: ws, UserID: user, Name: name, Path: path, Content: content, Version: version, TeamWorkspaceID: tkBackend})
}

func (e *teamSkillEnv) mustCreate(t *testing.T, name string) *teamentity.TeamSkillFileResponse {
	t.Helper()
	rs, err := e.agentSave(skWS, skUserStr, name, "", md(name, "About "+name+"."), nil)
	if err != nil {
		t.Fatalf("creating %s: %v", name, err)
	}
	return rs
}

// save saves a file of one of Alice's own skills, as the server does.
func (e *teamSkillEnv) save(t *testing.T, ws int64, name, path, content string) *entity.SaveSkillFileResponse {
	t.Helper()
	rs, err := e.c.SaveSkillFile(e.ctx, entity.SaveSkillFileRequest{WorkspaceID: ws, UserID: skUserStr, Name: name, Path: path, Content: content})
	if err != nil {
		t.Fatalf("save %s/%s: %v", name, path, err)
	}
	return rs
}

// teamBlobs is the paths of the skills' blobs, the team skills' under t-.
func (e *teamSkillEnv) teamBlobs(t *testing.T) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

// blobs is how many files are in the storage directory: the check that
// nothing leaked, and nothing was lost.
func (e *teamSkillEnv) blobs(t *testing.T) int {
	t.Helper()
	return len(e.teamBlobs(t))
}

// skillRefusal is the kind and message of a skill refusal: the server's
// *crud.SkillError, or the Teams add-on's *addon.Refusal of the status the
// server answers a kind with.
func skillRefusal(err error) (crud.SkillErrorKind, string, bool) {
	var se *crud.SkillError
	if errors.As(err, &se) {
		return se.Kind, se.Message, true
	}
	var rf *addon.Refusal
	if errors.As(err, &rf) {
		for _, kind := range []crud.SkillErrorKind{crud.SkillInvalid, crud.SkillConflict, crud.SkillUpstream} {
			if refusalStatus(kind) == rf.Status {
				return kind, rf.Message, true
			}
		}
	}
	return 0, "", false
}

// refusalStatus is the status the server answers a skill refusal of kind
// with.
func refusalStatus(kind crud.SkillErrorKind) int {
	var rf *addon.Refusal
	errors.As(crud.AddOnSkillError(&crud.SkillError{Kind: kind}), &rf)
	return rf.Status
}

func isSkillRefusal(err error) bool {
	_, _, ok := skillRefusal(err)
	return ok
}

func wantSkillErr(t *testing.T, err error, kind crud.SkillErrorKind, contains string) {
	t.Helper()
	var rf *addon.Refusal
	if !errors.As(err, &rf) || rf.Status != refusalStatus(kind) || !strings.Contains(rf.Message, contains) || err.Error() != rf.Message {
		t.Fatalf("want a refusal of status %d containing %q, got %v", refusalStatus(kind), contains, err)
	}
}

// failTeamSQL makes the statements of kind ("query" or "row") whose SQL
// holds text fail, after letting the first skip of them through.
func failTeamSQL(db *gorm.DB, kind, text string, skip int) {
	seen := 0
	fail := func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), text) {
			if seen++; seen > skip {
				_ = tx.AddError(errors.New("injected failure on " + text))
			}
		}
	}
	name := fmt.Sprintf("test:team-sql:%s:%s:%d", kind, text, time.Now().UnixNano())
	if kind == "row" {
		_ = db.Callback().Row().After("gorm:row").Register(name, fail)
		return
	}
	_ = db.Callback().Query().After("gorm:query").Register(name, fail)
}

// failDeletesOn makes the deletes from table fail, for the paths where
// the database itself goes wrong.
func failDeletesOn(db *gorm.DB, table string) {
	name := "test:fail:delete:" + table + fmt.Sprint(time.Now().UnixNano())
	_ = db.Callback().Delete().Before("gorm:delete").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			_ = tx.AddError(errors.New("injected delete failure on " + table))
		}
	})
}
