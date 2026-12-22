// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
)

// The team skills' tests run on the server's own schema and Teams'
// (addontest), over a store of the add-on's own, with the server's parts
// the team skills take faked: the skill rules, the file store, the
// accounts' own skills (kept in the server's skills tables, as the store
// reads them) and the requests' workspaces.
//
// Alice (alice) owns the workspaces alpha, beta, gamma and fork (a fork of
// alpha); Bob (bob) owns theirs. Team 1 "core" holds both: its team
// workspace 50 "backend" is the one alpha and theirs are shared into, 52
// "docs" the one beta is. Team 2 "ops", with team workspace 60 "infra",
// holds nobody of theirs. gamma is shared into nothing.
const (
	alice, bob                       = int64(10), int64(11)
	alpha, beta, gamma, fork, theirs = int64(100), int64(101), int64(102), int64(103), int64(200)
	coreTeam, opsTeam                = int64(1), int64(2)
	backendTW, docsTW, infraTW       = int64(50), int64(52), int64(60)
	skillMD                          = "SKILL.md"
	maxNameLength                    = 64
)

var errBroken = errors.New("broken")

// uidStr is an account's id as the requests name it.
func uidStr(uid int64) string { return monoflake.ID(uid).String() }

// md is a SKILL.md naming the skill name, with description.
func md(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n# " + name + "\n"
}

// userRow is a server account, as the tests seed one.
type userRow struct {
	ID    int64
	Name  string
	Email string
}

func (userRow) TableName() string { return "users" }

// ownSkillRow is a server account skill, as the store reads one.
type ownSkillRow struct {
	ID              int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	UserID          int64
	WorkspaceID     int64
	TeamWorkspaceID int64
	Name            string
	Description     string
	SourceType      string
	LinkedSkillID   int64
	FileCount       int
	TotalBytes      int
}

func (ownSkillRow) TableName() string { return "skills" }

// ownSkillFileRow is a file of a server account skill.
type ownSkillFileRow struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
	SkillID   int64
	Path      string
	SizeBytes int
	SHA256    string
	StorageID string
	Version   int64
}

func (ownSkillFileRow) TableName() string { return "skill_files" }

// workspaceSkillRow is a server account skill on in a workspace.
type workspaceSkillRow struct {
	ID          int64
	CreatedAt   time.Time
	UserID      int64
	SkillID     int64
	WorkspaceID int64
}

func (workspaceSkillRow) TableName() string { return "workspace_skills" }

// migrated is a SQLite database file with the server's tables and Teams',
// made once: migrating them for every test would take most of the
// package's time.
var migrated struct {
	once sync.Once
	data []byte
	err  error
}

func migratedSQLite(t *testing.T) []byte {
	t.Helper()
	migrated.once.Do(func() {
		dir, err := os.MkdirTemp("", "teamskill-migrated-")
		if err != nil {
			migrated.err = err
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, "agentrq.db")
		db, err := gorm.Open(sqlite.Open("file:"+path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			migrated.err = err
			return
		}
		migrated.err = teamtest.Migrate(db)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if migrated.err == nil {
			migrated.data, migrated.err = os.ReadFile(path)
		}
	})
	if migrated.err != nil {
		t.Fatal(migrated.err)
	}
	return migrated.data
}

// memFiles is a file store in memory: a save fails once failSaveAt saves
// (1-based) are reached, a load of a key in failLoad fails, and onDelete,
// set, runs after each delete.
type memFiles struct {
	mu         sync.Mutex
	data       map[string][]byte
	saves      int
	failSaveAt int
	failLoad   map[string]bool
	deleted    []string
	onDelete   func(key string)
}

func (f *memFiles) Save(key string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves++
	if f.failSaveAt > 0 && f.saves >= f.failSaveAt {
		return errBroken
	}
	f.data[key] = slices.Clone(data)
	return nil
}

func (f *memFiles) Load(key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failLoad[key] {
		return nil, errBroken
	}
	d, ok := f.data[key]
	if !ok {
		return nil, fmt.Errorf("%s: %w", key, os.ErrNotExist)
	}
	return d, nil
}

func (f *memFiles) Delete(key string) error {
	f.mu.Lock()
	delete(f.data, key)
	f.deleted = append(f.deleted, key)
	hook := f.onDelete
	f.mu.Unlock()
	if hook != nil {
		hook(key)
	}
	return nil
}

// keys is the store's keys, sorted.
func (f *memFiles) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.data))
	for k := range f.data {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// rules are skill rules in the spirit of the server's: lowercase names, a
// SKILL.md whose frontmatter names the skill, relative paths, text content.
func rules(maxFiles *int) addon.SkillRules {
	parse := func(content []byte, dirName string) (addon.SkillFrontmatter, error) {
		s := string(content)
		if !strings.HasPrefix(s, "---\n") {
			return addon.SkillFrontmatter{}, errors.New("no frontmatter")
		}
		fm := addon.SkillFrontmatter{Name: dirName}
		head, _, _ := strings.Cut(s[4:], "\n---")
		for _, line := range strings.Split(head, "\n") {
			k, v, _ := strings.Cut(line, ": ")
			switch k {
			case "name":
				fm.Name = v
			case "description":
				fm.Description = v
			}
		}
		if fm.Name == "" {
			return addon.SkillFrontmatter{}, errors.New("the SKILL.md names no skill")
		}
		return fm, nil
	}
	return addon.SkillRules{
		FileName:      skillMD,
		MaxNameLength: maxNameLength,
		MaxFiles:      func() int { return *maxFiles },
		CanonicalName: func(name string) (string, error) {
			n := strings.ToLower(strings.TrimSpace(name))
			if n == "" || len(n) > maxNameLength || strings.Trim(n, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
				return "", fmt.Errorf("%q: %s", name, "a skill name is lowercase letters, digits and hyphens")
			}
			return n, nil
		},
		CleanPath: func(p string) (string, error) {
			if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
				return "", fmt.Errorf("%q %s", p, "is not a path in a skill")
			}
			return p, nil
		},
		CheckContent: func(p string, content []byte) error {
			if slices.Contains(content, 0) {
				return fmt.Errorf("%s %s", p, "is not text")
			}
			return nil
		},
		Parse: parse,
		WithName: func(content []byte, name string) ([]byte, error) {
			fm, err := parse(content, "")
			if err != nil {
				return nil, err
			}
			return []byte(strings.Replace(string(content), "name: "+fm.Name+"\n", "name: "+name+"\n", 1)), nil
		},
		URI: func(name, path string) string { return "skill://" + name + "/" + path },
	}
}

// accounts are the accounts' own skills over the server's skills tables,
// as the store reads them, their files in the team skills' store, as the
// server keeps both. getErr,
// writeErr and sumsErr, set, fail those calls; sumsErr for the names it
// names only.
type accounts struct {
	e        *env
	blobs    *memFiles
	getErr   error
	writeErr error
	sumsErr  map[string]error
	purged   []string
	written  map[int64]addon.NewAccountSkill
}

// ownFiles is an account skill's files' rows.
func ownFiles(tx *gorm.DB, skillID int64) []ownSkillFileRow {
	var files []ownSkillFileRow
	tx.Where("skill_id = ?", skillID).Order("path").Find(&files)
	return files
}

// ownSkillOf is userID's own skill of that name; ok false when none.
func ownSkillOf(tx *gorm.DB, userID int64, name string) (ownSkillRow, bool) {
	var rows []ownSkillRow
	tx.Where("user_id = ? AND workspace_id = 0 AND team_workspace_id = 0 AND name = ?", userID, name).Limit(1).Find(&rows)
	if len(rows) == 0 {
		return ownSkillRow{}, false
	}
	return rows[0], true
}

// sumsOf is an account skill's sums: "+" and its files' for one of its
// own, "link" for a link.
func sumsOf(s ownSkillRow, files []ownSkillFileRow) string {
	if s.LinkedSkillID != 0 {
		return "link"
	}
	tf := make([]teamrepo.SkillFile, len(files))
	for i, f := range files {
		tf[i] = teamrepo.SkillFile{Path: f.Path, SHA256: f.SHA256}
	}
	return "+" + teamrepo.SkillFileSums(tf)
}

func (a *accounts) skills() addon.AccountSkills {
	return addon.AccountSkills{
		Get: func(ctx context.Context, userID int64, name string) (addon.AccountSkill, error) {
			if a.getErr != nil {
				return addon.AccountSkill{}, a.getErr
			}
			db := a.e.db.WithContext(ctx)
			s, ok := ownSkillOf(db, userID, name)
			if !ok {
				return addon.AccountSkill{}, addon.ErrNotFound
			}
			out := addon.AccountSkill{ID: s.ID, Name: s.Name, Description: s.Description, Linked: s.LinkedSkillID != 0}
			files := ownFiles(db, s.ID)
			out.Sums = sumsOf(s, files)
			for _, f := range files {
				content, err := a.blobs.Load(f.StorageID)
				if err != nil {
					return addon.AccountSkill{}, err
				}
				out.Files = append(out.Files, addon.SkillFile{Path: f.Path, Content: content})
			}
			return out, nil
		},
		Write: func(_ context.Context, userID int64, s addon.NewAccountSkill) (addon.WrittenSkill, error) {
			if a.writeErr != nil {
				return addon.WrittenSkill{}, a.writeErr
			}
			w := addon.WrittenSkill{ID: a.e.ids()}
			for _, f := range s.Files {
				key := fmt.Sprintf("u-%d/%d", userID, a.e.ids())
				if err := a.blobs.Save(key, f.Content); err != nil {
					return addon.WrittenSkill{}, err
				}
				w.Keys = append(w.Keys, key)
			}
			w.Rows = userID
			a.written[w.ID] = s
			return w, nil
		},
		Sums: func(tx *gorm.DB, userID int64, name string) (string, error) {
			if err := a.sumsErr[name]; err != nil {
				return "", err
			}
			s, ok := ownSkillOf(tx, userID, name)
			if !ok {
				return "", nil
			}
			return sumsOf(s, ownFiles(tx, s.ID)), nil
		},
		Create: func(tx *gorm.DB, w addon.WrittenSkill) error {
			userID, s := w.Rows.(int64), a.written[w.ID]
			if _, ok := ownSkillOf(tx, userID, s.Name); ok {
				return addon.ErrSkillNameTaken
			}
			if err := tx.Create(&ownSkillRow{ID: w.ID, UserID: userID, Name: s.Name, Description: s.Description, SourceType: s.Source.Type}).Error; err != nil {
				return err
			}
			for i, f := range s.Files {
				sum := sha256.Sum256(f.Content)
				if err := tx.Create(&ownSkillFileRow{ID: a.e.ids(), SkillID: w.ID, Path: f.Path, SizeBytes: len(f.Content),
					SHA256: hex.EncodeToString(sum[:]), StorageID: w.Keys[i], Version: 1}).Error; err != nil {
					return err
				}
			}
			return nil
		},
		TurnOn: func(tx *gorm.DB, userID, skillID, workspaceID int64) error {
			return tx.Create(&workspaceSkillRow{ID: a.e.ids(), UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}).Error
		},
		Delete: func(tx *gorm.DB, userID, skillID int64) ([]string, error) {
			var keys []string
			for _, f := range ownFiles(tx, skillID) {
				keys = append(keys, f.StorageID)
			}
			if err := tx.Where("skill_id = ?", skillID).Delete(&ownSkillFileRow{}).Error; err != nil {
				return nil, err
			}
			return keys, tx.Where("id = ? AND user_id = ?", skillID, userID).Delete(&ownSkillRow{}).Error
		},
		Purge: func(keys []string) {
			a.purged = append(a.purged, keys...)
			for _, k := range keys {
				_ = a.blobs.Delete(k)
			}
		},
	}
}

// env is the team skills over a seeded database, with what they told of.
type env struct {
	t         *testing.T
	ctx       context.Context
	db        *gorm.DB
	store     *teamrepo.Repo
	next      atomic.Int64
	files     *memFiles
	acc       *accounts
	maxFiles  int
	maxSkills int
	// ownOn is the names of each workspace's own skills on there;
	// ownOnErr fails the read.
	ownOn    map[int64]map[string]bool
	ownOnErr error
	// imported is what the importer reads, importErr its failure.
	imported  addon.SkillImport
	importErr error
	imports   []addon.SkillImportRequest
	// events are the changes told of, "action user workspace team"; synced
	// the accounts whose Git Sync was told of a change. onChanged, set,
	// runs after a change is told of.
	events    []string
	synced    []int64
	onChanged func(action string)
	params    Params
	c         Controller
}

// envOption changes an env's Params before its controller is made.
type envOption func(e *env, p *Params)

// noImporter is a server that imports no skills.
func noImporter(_ *env, p *Params) { p.ImportSkills = nil }

// noCounts is a server whose controller tells of no change, and has no
// cap set: the default one.
func noCounts(_ *env, p *Params) { p.Changed, p.MaxSkills = nil, nil }

// noPurge is a server whose account skills purge nothing.
func noPurge(_ *env, p *Params) { p.Accounts.Purge = nil }

func newEnv(t *testing.T, opts ...envOption) *env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	if err := os.WriteFile(path, migratedSQLite(t), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open("file:"+path+"?_pragma=busy_timeout(5000)"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	e := &env{t: t, ctx: context.Background(), db: db, files: &memFiles{data: map[string][]byte{}},
		maxFiles: 4, maxSkills: 10, ownOn: map[int64]map[string]bool{}}
	e.next.Store(5000)
	e.acc = &accounts{e: e, blobs: &memFiles{data: map[string][]byte{}}, sumsErr: map[string]error{}, written: map[int64]addon.NewAccountSkill{}}
	e.store = teamrepo.New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, teamrepo.Deps{})
	e.seed()
	owners := map[int64][2]int64{alpha: {alice, alpha}, beta: {alice, beta}, gamma: {alice, gamma}, fork: {alice, alpha}, theirs: {bob, theirs}}
	e.params = Params{
		Store: e.store, NextID: e.ids, Rules: rules(&e.maxFiles), Files: e.files,
		ImportSkills: func(_ context.Context, _ int64, r addon.SkillImportRequest) (addon.SkillImport, error) {
			e.imports = append(e.imports, r)
			return e.imported, e.importErr
		},
		Accounts:       e.acc.skills(),
		GitSyncChanged: func(_ context.Context, userID int64) { e.synced = append(e.synced, userID) },
		Owner: func(_ context.Context, workspaceID int64, userID string) (int64, int64, error) {
			o, ok := owners[workspaceID]
			if !ok || uidStr(o[0]) != userID {
				return 0, 0, addon.ErrNotFound
			}
			return o[0], o[1], nil
		},
		OwnOn: func(_ context.Context, _, workspaceID int64) (map[string]bool, error) {
			return e.ownOn[workspaceID], e.ownOnErr
		},
		Changed: func(_ context.Context, action string, userID, workspaceID, teamID, _ int64) {
			e.events = append(e.events, fmt.Sprintf("%s %d %d %d", action, userID, workspaceID, teamID))
			if e.onChanged != nil {
				e.onChanged(action)
			}
		},
		MaxSkills: func() int { return e.maxSkills },
	}
	for _, o := range opts {
		o(e, &e.params)
	}
	e.c = New(e.params)
	return e
}

func (e *env) ids() int64 { return e.next.Add(1) }

func (e *env) seed() {
	e.t.Helper()
	for _, row := range []any{
		&userRow{ID: alice, Name: "Alice", Email: "alice@x.io"}, &userRow{ID: bob, Name: "Bob", Email: "bob@x.io"},
		&teamrepo.Workspace{ID: alpha, UserID: alice, Name: "alpha"},
		&teamrepo.Workspace{ID: beta, UserID: alice, Name: "beta"},
		&teamrepo.Workspace{ID: gamma, UserID: alice, Name: "gamma"},
		&teamrepo.Workspace{ID: fork, UserID: alice, Name: "fork", ForkOfID: alpha},
		&teamrepo.Workspace{ID: theirs, UserID: bob, Name: "theirs"},
		&teammodel.Team{ID: coreTeam, Name: "core", Version: 1}, &teammodel.Team{ID: opsTeam, Name: "ops", Version: 1},
		&teammodel.TeamMember{ID: 1, TeamID: coreTeam, UserID: alice}, &teammodel.TeamMember{ID: 2, TeamID: coreTeam, UserID: bob},
		&teammodel.TeamWorkspace{ID: backendTW, TeamID: coreTeam, Name: "backend", NameKey: "backend", Version: 1},
		&teammodel.TeamWorkspace{ID: docsTW, TeamID: coreTeam, Name: "docs", NameKey: "docs", Version: 1},
		&teammodel.TeamWorkspace{ID: infraTW, TeamID: opsTeam, Name: "infra", NameKey: "infra", Version: 1},
		&teammodel.WorkspaceShare{ID: 1, TeamID: coreTeam, WorkspaceID: alpha, UserID: alice, TeamWorkspaceID: backendTW},
		&teammodel.WorkspaceShare{ID: 2, TeamID: coreTeam, WorkspaceID: theirs, UserID: bob, TeamWorkspaceID: backendTW},
		&teammodel.WorkspaceShare{ID: 3, TeamID: coreTeam, WorkspaceID: beta, UserID: alice, TeamWorkspaceID: docsTW},
	} {
		if err := e.db.Create(row).Error; err != nil {
			e.t.Fatal(err)
		}
	}
}

// agentSave saves a file from a workspace of Alice's, as its agent does,
// a new skill going to backend.
func (e *env) agentSave(ws int64, name, path, content string, version *int64) (*entity.TeamSkillFileResponse, error) {
	return e.c.SaveWorkspaceTeamSkillFile(e.ctx, entity.SaveWorkspaceTeamSkillFileRequest{
		WorkspaceID: ws, UserID: uidStr(alice), Name: name, Path: path, Content: content, Version: version, TeamWorkspaceID: backendTW})
}

// mustCreate makes the team skill name in backend from alpha.
func (e *env) mustCreate(name string) *entity.TeamSkillFileResponse {
	e.t.Helper()
	rs, err := e.agentSave(alpha, name, "", md(name, "About "+name+"."), nil)
	if err != nil {
		e.t.Fatalf("creating %s: %v", name, err)
	}
	return rs
}

// mustSave writes a file of an existing team skill from alpha.
func (e *env) mustSave(name, path, content string, version *int64) *entity.TeamSkillFileResponse {
	e.t.Helper()
	rs, err := e.agentSave(alpha, name, path, content, version)
	if err != nil {
		e.t.Fatalf("saving %s/%s: %v", name, path, err)
	}
	return rs
}

// member is a request of a member of core about backend.
func member(user int64) entity.TeamSkillsRequest {
	return entity.TeamSkillsRequest{UserID: user, TeamID: coreTeam, TeamWorkspaceID: backendTW}
}

// giveOwn seeds Alice's own skill of that name with the files given, by
// path, their blobs in the accounts' store; it returns its id.
func (e *env) giveOwn(userID int64, name string, linked int64, files map[string]string) int64 {
	e.t.Helper()
	id := e.ids()
	if err := e.db.Create(&ownSkillRow{ID: id, UserID: userID, Name: name, Description: "Own " + name + ".", SourceType: "manual", LinkedSkillID: linked}).Error; err != nil {
		e.t.Fatal(err)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		key := fmt.Sprintf("u-%d/%d", userID, e.ids())
		if err := e.acc.blobs.Save(key, []byte(files[p])); err != nil {
			e.t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(files[p]))
		if err := e.db.Create(&ownSkillFileRow{ID: e.ids(), SkillID: id, Path: p, SizeBytes: len(files[p]), SHA256: hex.EncodeToString(sum[:]), StorageID: key, Version: 1}).Error; err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

// teamSkillCount counts the team skills of a team workspace.
func (e *env) teamSkillCount(tw int64) int64 {
	var n int64
	e.db.Model(&teammodel.TeamSkill{}).Where("team_workspace_id = ?", tw).Count(&n)
	return n
}

// teamBlobs is the team skills' file keys in the store.
func (e *env) teamBlobs() []string { return blobs(e.files, "t-") }

// ownBlobs is the account skills' file keys in the store.
func (e *env) ownBlobs() []string { return blobs(e.acc.blobs, "u-") }

func blobs(in *memFiles, prefix string) []string {
	var out []string
	for _, k := range in.keys() {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}

// failStatement makes the statements of kind on table fail with errBroken,
// after letting the first skip of them through.
func (e *env) failStatement(kind, table string, skip int) {
	e.t.Helper()
	var seen atomic.Int64
	fail := func(tx *gorm.DB) {
		if tx.Statement.Table == table && seen.Add(1) > int64(skip) {
			_ = tx.AddError(errBroken)
		}
	}
	name := fmt.Sprintf("test:fail-%s-%s-%d", kind, table, e.ids())
	var err error
	switch kind {
	case "query":
		err = e.db.Callback().Query().Before("gorm:query").Register(name, fail)
	case "row":
		err = e.db.Callback().Row().Before("gorm:row").Register(name, fail)
	case "delete":
		err = e.db.Callback().Delete().Before("gorm:delete").Register(name, fail)
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

// closeDB closes the database: every read and write after fails.
func (e *env) closeDB() {
	if sqlDB, err := e.db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// isRefusal reports whether err is a refusal with that status whose
// message holds text.
func isRefusal(err error, status int, text string) bool {
	var r *addon.Refusal
	return errors.As(err, &r) && r.Status == status && strings.Contains(r.Message, text)
}

func ptr(v int64) *int64 { return &v }
