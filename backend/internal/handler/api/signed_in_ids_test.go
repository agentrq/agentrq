// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	hookctrl "github.com/agentrq/agentrq/backend/internal/controller/hook"
	"github.com/agentrq/agentrq/backend/internal/controller/importfiles"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// The person and the account they work on, given two ids that nothing else
// has, so each use of one can be told from the other.
const (
	personNumber  = int64(987654321001)
	accountNumber = int64(987654321002)

	seededWorkspace = int64(5001)
	seededTask      = int64(5002)
	seededMachine   = int64(5003)
	seededSession   = int64(5004)
	unknownID       = int64(5999)

	seededEvent        = int64(5005)
	seededTrigger      = int64(5006)
	seededWorkflow     = int64(5007)
	seededStep         = int64(5008)
	seededDoc          = int64(5009)
	seededSkill        = int64(5010)
	seededHook         = int64(5011)
	seededRegistration = int64(5012)
)

var (
	personText  = monoflake.ID(personNumber).String()
	accountText = monoflake.ID(accountNumber).String()
)

// seenIDs keeps which of the two ids a request used.
type seenIDs struct {
	mu      sync.Mutex
	person  bool
	account bool
}

func (s *seenIDs) note(values ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range values {
		var text string
		switch x := v.(type) {
		case string:
			text = x
		case []byte:
			text = string(x)
		default:
			text = fmt.Sprint(x)
		}
		s.person = s.person || strings.Contains(text, personText) || strings.Contains(text, fmt.Sprint(personNumber))
		s.account = s.account || strings.Contains(text, accountText) || strings.Contains(text, fmt.Sprint(accountNumber))
	}
}

func (s *seenIDs) take() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	got := ""
	switch {
	case s.person && s.account:
		got = usesBoth
	case s.person:
		got = usesPerson
	case s.account:
		got = usesAccount
	default:
		got = usesNeither
	}
	s.person, s.account = false, false
	return got
}

const (
	usesPerson  = "the person"
	usesAccount = "the account"
	usesBoth    = "both"
	usesNeither = "neither"
)

type idTokens struct {
	auth.TokenService
	seen *seenIDs
}

func (t idTokens) CreateBrowserTicket(personID, accountID string) (string, error) {
	t.seen.note(personID, accountID)
	return "ticket:" + personID + ":" + accountID, nil
}

func (t idTokens) CreateTerminalTicket(personID, accountID, _ string) (string, error) {
	t.seen.note(personID, accountID)
	return "ticket:" + personID + ":" + accountID, nil
}

func (t idTokens) CreateMCPToken(userID string, by auth.Member, _, _ string) (string, error) {
	t.seen.note(string(by), userID)
	return "token", nil
}

func (t idTokens) CreateMCPTokenWithScope(userID, _, _, _ string) (string, error) {
	t.seen.note(userID)
	return "token", nil
}

type idSlack struct {
	slackctrl.Controller
	seen *seenIDs
}

func (s idSlack) SetWorkspaceChannel(_ context.Context, req entity.SetWorkspaceSlackChannelRequest) error {
	s.seen.note(req.UserID)
	return nil
}

func (s idSlack) RemoveWorkspaceChannel(_ context.Context, req entity.RemoveWorkspaceSlackChannelRequest) error {
	s.seen.note(req.UserID)
	return nil
}

func (s idSlack) GetWorkspaceSlackConfig(_ context.Context, _ int64, userID string) (*entity.SlackConfig, error) {
	s.seen.note(userID)
	return nil, nil
}

func (s idSlack) ConnectWorkspace(_ context.Context, req entity.ConnectSlackRequest) error {
	s.seen.note(req.UserID)
	return nil
}

type idLauncher struct{ seen *seenIDs }

func (l idLauncher) Launch(_ context.Context, rq agentlaunch.Request) (*entity.CreateSessionResponse, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

func (l idLauncher) Restart(_ context.Context, rq agentlaunch.RestartRequest) (*entity.CreateSessionResponse, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

func (l idLauncher) SetClaudeOption(_ context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

func (l idLauncher) SignInWays(_ context.Context, rq agentlaunch.SignInWaysRequest) (*entity.AgentSignIn, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

func (l idLauncher) SaveAgentKey(_ context.Context, rq agentlaunch.SaveAgentKeyRequest) (*entity.AgentSignIn, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

func (l idLauncher) SignIn(_ context.Context, rq agentlaunch.SignInRequest) (*entity.CreateSessionResponse, error) {
	l.seen.note(rq)
	return nil, entity.ErrNotFound
}

// idPubSub counts the account or person an event is told for, which is all a
// sign-out leaves.
type idPubSub struct{ seen *seenIDs }

func (p idPubSub) Create(context.Context, pubsub.CreatePubSubRequest) (*pubsub.CreatePubSubResponse, error) {
	return &pubsub.CreatePubSubResponse{}, nil
}

func (p idPubSub) Delete(context.Context, pubsub.DeletePubSubRequest) error { return nil }

func (p idPubSub) Subscribe(context.Context, pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error) {
	return nil, entity.ErrNotFound
}

func (p idPubSub) Unsubscribe(context.Context, pubsub.UnsubscribeRequest) error { return nil }

func (p idPubSub) Close(context.Context) error { return nil }

func (p idPubSub) Publish(_ context.Context, rq pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	p.seen.note(rq.Event)
	return &pubsub.PublishResponse{}, nil
}

type idHooks struct {
	hookctrl.Controller
	seen *seenIDs
}

func (h idHooks) CreateOwn(_ context.Context, userID int64, _ []byte) (entity.Hook, error) {
	h.seen.note(userID)
	return entity.Hook{}, entity.ErrNotFound
}

func (h idHooks) UpgradeOwn(_ context.Context, userID, _ int64, _ []byte) (entity.Hook, error) {
	h.seen.note(userID)
	return entity.Hook{}, entity.ErrNotFound
}

// idCrud notes the two that stop before any query here: an account deletion,
// which needs an add-on keeping accounts, and a skill import, which needs
// GitHub.
type idCrud struct {
	crud.Controller
	seen *seenIDs
}

func (c idCrud) DeleteAccount(_ context.Context, rq entity.DeleteAccountRequest) error {
	c.seen.note(rq.UserID)
	return entity.ErrNotFound
}

func (c idCrud) ExportDataFile(_ context.Context, rq entity.DataFileRequest, _ entity.DataFileOut) (*entity.DataFileExported, error) {
	c.seen.note(rq.UserID, rq.PersonID)
	return nil, entity.ErrNotFound
}

func (c idCrud) ImportSkills(_ context.Context, rq entity.ImportSkillsRequest) (*entity.ImportSkillsResponse, error) {
	c.seen.note(rq.UserID)
	return nil, entity.ErrNotFound
}

type idGitHub struct {
	githubapp.Service
	seen *seenIDs
}

func (idGitHub) Enabled() bool { return true }
func (g idGitHub) NewState(_ context.Context, userID int64) (string, error) {
	g.seen.note(userID)
	return "", entity.ErrNotFound
}
func (g idGitHub) CheckState(_ context.Context, _ string, userID int64) error {
	g.seen.note(userID)
	return entity.ErrNotFound
}

type idGitLab struct {
	gitlabapp.Service
	seen *seenIDs
}

func (idGitLab) Enabled() bool { return true }
func (idGitLab) Host() string  { return "gitlab.example.invalid" }
func (g idGitLab) NewState(_ context.Context, userID int64) (string, error) {
	g.seen.note(userID)
	return "", entity.ErrNotFound
}
func (g idGitLab) CheckState(_ context.Context, _ string, userID int64) error {
	g.seen.note(userID)
	return entity.ErrNotFound
}

// idImporter stands in for the import, which needs an account that is kept.
type idImporter struct{ seen *seenIDs }

func (i idImporter) CheckAccountImport(_ context.Context, rq entity.AccountImportRequest) (entity.AccountImported, error) {
	i.seen.note(rq.UserID, rq.PersonID)
	return entity.AccountImported{}, nil
}

func (i idImporter) ImportAccountData(ctx context.Context, rq entity.AccountImportRequest) (entity.AccountImported, error) {
	return i.CheckAccountImport(ctx, rq)
}

func (i idImporter) MayImportDataFile(_ context.Context, rq entity.DataFileRequest) error {
	i.seen.note(rq.UserID, rq.PersonID)
	return nil
}

func (i idImporter) CheckDataFile(ctx context.Context, rq entity.DataFileImportRequest) (entity.AccountImported, error) {
	return entity.AccountImported{}, i.MayImportDataFile(ctx, rq.DataFileRequest)
}

func (i idImporter) ImportDataFile(ctx context.Context, rq entity.DataFileImportRequest) (entity.AccountImported, error) {
	return i.CheckDataFile(ctx, rq)
}

func (idImporter) DataFileImported(context.Context, entity.DataFileImportRequest, entity.AccountImported, error) {
}

func (idImporter) DataFileNames(string) (entity.DataFileNames, bool) {
	return entity.DataFileNames{PerDay: 1}, true
}

type idForks struct{ seen *seenIDs }

func (f idForks) Merge(_ context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error) {
	f.seen.note(rq)
	return nil, entity.ErrNotFound
}

type idTerminals struct{ seen *seenIDs }

func (r idTerminals) OfWorkspace(_ context.Context, personID, userID, _, _ int64) entity.TerminalText {
	r.seen.note(userID)
	return entity.TerminalText{}
}

// idMCP is a server with no agent connected.
type idMCP struct{ seen *seenIDs }

func (m idMCP) Get(_ int64, userID string) workspaceServer {
	m.seen.note(userID)
	return idWorkspaceServer{}
}
func (idMCP) Delete(int64)                                     {}
func (idMCP) Remove(int64)                                     {}
func (idMCP) IsAgentConnected(int64) bool                      { return false }
func (idMCP) IsAgentConnectedAs(int64, string) bool            { return false }
func (idMCP) SupportsStop(int64) bool                          { return false }
func (idMCP) EndsTurns(int64) bool                             { return false }
func (idMCP) AgentModels(int64) *agentlink.ModelsSnapshot      { return nil }
func (idMCP) AgentEffort(int64) *agentlink.EffortSnapshot      { return nil }
func (idMCP) AgentCommands(int64) *agentlink.CommandsSnapshot  { return nil }
func (idMCP) AgentDraft(int64, int64) *agentlink.DraftSnapshot { return nil }
func (idMCP) AgentClient(int64) *agentlink.ClientInfo          { return nil }
func (idMCP) Agents(int64) []agentlink.AgentState              { return nil }

// idWorkspaceServer is a workspace with nothing to tell.
type idWorkspaceServer struct{ workspaceServer }

func (idWorkspaceServer) Brief(ctx context.Context, _ entity.Task) (context.Context, string, []entity.Attachment) {
	return ctx, "", nil
}
func (idWorkspaceServer) AgentTaskBody(_ context.Context, _, _ int64, body string) string {
	return body
}
func (idWorkspaceServer) SendChannelNotification(context.Context, int64, string, ...entity.Attachment) {
}
func (idWorkspaceServer) HandOverSoon()                                       {}
func (idWorkspaceServer) HasRoomFor(context.Context, int64) bool              { return false }
func (idWorkspaceServer) HasRoomForFork(context.Context, int64) bool          { return false }
func (idWorkspaceServer) PrepareTerminalForTask(context.Context, int64, bool) {}
func (idWorkspaceServer) UpdateMetadata(string, string, string)               {}
func (idWorkspaceServer) UpdateAutoAllowedTools([]string)                     {}
func (idWorkspaceServer) UpdateArchivedAt(*time.Time)                         {}
func (idWorkspaceServer) ReleaseTask(context.Context, int64)                  {}
func (idWorkspaceServer) RunsTask(int64) bool                                 { return false }
func (idWorkspaceServer) StopTask(context.Context, int64) mcpctrl.StopOutcome {
	return mcpctrl.StopOutcome{}
}
func (idWorkspaceServer) EndTurn(context.Context, int64) mcpctrl.StopOutcome {
	return mcpctrl.StopOutcome{}
}
func (idWorkspaceServer) SetAgentModel(context.Context, string, string) error  { return nil }
func (idWorkspaceServer) SetAgentEffort(context.Context, string, string) error { return nil }
func (idWorkspaceServer) SetAgentMode(context.Context, string, string) error   { return nil }
func (idWorkspaceServer) SendPermissionVerdict(context.Context, entity.PermissionVerdict) error {
	return nil
}
func (idWorkspaceServer) SendCancelNotification(context.Context, int64) mcpctrl.StopOutcome {
	return mcpctrl.StopOutcome{}
}
func (idWorkspaceServer) CloseCutTurn(context.Context, agentlink.CutTurn, bool) {}
func (idWorkspaceServer) RespondToElicitation(context.Context, string, string, map[string]any) error {
	return nil
}
func (idWorkspaceServer) HoldElicitationAnswer(context.Context, int64, string, string, map[string]any) (bool, error) {
	return false, nil
}

// idServer is the server's own signed-in routes over db, with a person signed
// in who works on another account.
func idServer(t *testing.T, db *gorm.DB, asked bool, signIn ...fiber.Handler) (*fiber.App, *seenIDs) {
	t.Helper()
	seen := &seenIDs{}
	note := func(tx *gorm.DB) { seen.note(tx.Statement.Vars...) }
	cb := db.Callback()
	for name, err := range map[string]error{
		"query":  cb.Query().After("gorm:query").Register("ids:query", note),
		"create": cb.Create().After("gorm:create").Register("ids:create", note),
		"update": cb.Update().After("gorm:update").Register("ids:update", note),
		"delete": cb.Delete().After("gorm:delete").Register("ids:delete", note),
		"row":    cb.Row().After("gorm:row").Register("ids:row", note),
		"raw":    cb.Raw().After("gorm:raw").Register("ids:raw", note),
	} {
		if err != nil {
			t.Fatalf("watching %s: %v", name, err)
		}
	}

	repo := base.New(&idDB{db})
	ids, err := idgen.New(1)
	if err != nil {
		t.Fatal(err)
	}
	flat := mustFlat(t, t.TempDir())
	tokens := idTokens{TokenService: auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"}), seen: seen}

	made, err := New(Params{
		Imports:         accountimport.New(accountimport.Params{Repository: repo, Importer: idImporter{seen}, Files: importfiles.New(importfiles.Params{Repository: repo}), Read: mapper.FromAccountImportFileToEntity, ReadDataFile: mapper.FromDataFileToEntity, NextID: ids.NextID, Emit: func(context.Context, entity.CRUDEvent) {}}),
		Router:          fiber.New().Group("/api/v1"),
		Crud:            idCrud{crud.New(crud.Params{IDGen: ids, Repository: repo, Storage: flat, PubSub: idPubSub{seen}, GitHubApp: idGitHub{seen: seen}, GitLabApp: idGitLab{seen: seen}}), seen},
		TokenSvc:        tokens,
		EventBus:        eventbus.New(),
		ForkMerger:      idForks{seen},
		Launcher:        idLauncher{seen},
		SlackCtrl:       idSlack{seen: seen},
		PushCtrl:        pushctrl.New(pushctrl.Params{Repository: repo, IDGen: ids}),
		Hooks:           idHooks{hookctrl.New(hookctrl.Params{Repository: repo, Storage: flat, IDGen: ids, AllowUserHooks: true, TokenKey: strings.Repeat("k", 32)}), seen},
		MachineRegistry: machinectrl.NewRegistry(""),
		Sentry:          Sentry{DSN: "https://key@sentry.example.invalid/1"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := made.(*handler)
	h.mcpManager = idMCP{seen}
	h.terminalTexts = idTerminals{seen}
	// The real one fetches the public catalogue over the network.
	h.acpRegistry = fakeAcpRegistry{body: []byte(`{"agents":[]}`)}

	app := fiber.New()
	given := func(c fiber.Ctx) error {
		signedin.Set(c, personText, accountText)
		c.Locals(_localIdentity, auth.Identity{PersonID: personText})
		return c.Next()
	}
	if len(signIn) > 0 {
		given = signIn[0]
	}
	h.router = app.Group("/api/v1", given)
	// An add-on that allows everything, so what a route's path names is
	// looked up as it is when one decides.
	if asked {
		h.authz = authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return true, nil }}, 0)
		h.router.Use(h.authzMiddleware())
	}
	h.registerPublicAuthRoutes()
	if err := h.registerSignedInRoutes(); err != nil {
		t.Fatal(err)
	}
	// Who is an admin is asked of the add-on, by both ids.
	h.addOnAuthn = &addon.Authn{Admin: func(_ context.Context, person, account int64) (bool, error) {
		seen.note(person, account)
		return true, nil
	}}
	return app, seen
}

type idDB struct{ db *gorm.DB }

func (d *idDB) Conn(ctx context.Context) *gorm.DB { return d.db.WithContext(ctx) }
func (d *idDB) Close(context.Context)             {}

// idDatabases are the databases the routes are walked over: SQLite, and
// Postgres where AGENTRQ_TEST_POSTGRES_DSN names a server.
func idDatabases(t *testing.T) map[string]gorm.Dialector {
	t.Helper()
	out := map[string]gorm.Dialector{"sqlite": sqlite.Open("file::memory:")}
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		return out
	}
	admin, err := gorm.Open(postgres.Open(server), dbconn.GormConfig())
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	name := fmt.Sprintf("signed_in_ids_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		if conn, err := admin.DB(); err == nil {
			_ = conn.Close()
		}
	})
	out["postgres"] = postgres.Open(server + " dbname=" + name)
	return out
}

func openIDDatabase(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, dbconn.GormConfig())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// One connection: SQLite's memory database is one connection's.
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	// seedIDs empties every table: never those of the database the DSN names.
	if db.Dialector.Name() == "postgres" {
		var name string
		if err := db.Raw("SELECT current_database()").Scan(&name).Error; err != nil || !strings.HasPrefix(name, "signed_in_ids_") {
			t.Fatalf("not the test's own database, %q: %v", name, err)
		}
	}
	if err := db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedIDs empties db, then gives the account one of everything a route's path
// can name, so a handler gets past its lookups; the person owns nothing.
func seedIDs(t *testing.T, db *gorm.DB) {
	t.Helper()
	all := model.Migrated()
	slices.Reverse(all)
	for _, m := range all {
		if err := db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(m).Error; err != nil {
			t.Fatalf("emptying %T: %v", m, err)
		}
	}
	now := time.Now()
	for _, row := range []any{
		&model.Workspace{ID: seededWorkspace, UserID: accountNumber, Name: "seeded", CreatedAt: now, UpdatedAt: now},
		&model.Task{ID: seededTask, UserID: accountNumber, WorkspaceID: seededWorkspace, Title: "seeded", Status: "notstarted", Assignee: "human", CreatedBy: "human", CreatedAt: now, UpdatedAt: now},
		&model.Machine{ID: seededMachine, UserID: accountNumber, Name: "seeded", TokenHash: "hash", Enabled: true, CreatedAt: now, UpdatedAt: now},
		&model.Session{ID: seededSession, UserID: accountNumber, MachineID: seededMachine, WorkspaceID: seededWorkspace, Kind: "claude-code", Status: "running", CreatedAt: now, UpdatedAt: now},
		&model.Event{ID: seededEvent, UserID: accountNumber, Name: "seeded", CreatedAt: now, UpdatedAt: now},
		&model.EventTrigger{ID: seededTrigger, UserID: accountNumber, EventID: seededEvent, WorkspaceID: seededWorkspace, Title: "seeded", Assignee: "agent", CreatedAt: now, UpdatedAt: now},
		&model.Workflow{ID: seededWorkflow, UserID: accountNumber, Name: "seeded", StartEventID: seededEvent, CreatedAt: now, UpdatedAt: now},
		&model.WorkflowStep{ID: seededStep, UserID: accountNumber, WorkflowID: seededWorkflow, EventID: seededEvent, WorkspaceID: seededWorkspace, Title: "seeded", Assignee: "agent", CreatedAt: now, UpdatedAt: now},
		&model.PanoDoc{ID: seededDoc, UserID: accountNumber, Title: "seeded", ExpiresAt: now.AddDate(1, 0, 0), CreatedAt: now, UpdatedAt: now},
		&model.Skill{ID: seededSkill, UserID: accountNumber, Name: "notes", Description: "seeded", SourceType: "manual", CreatedAt: now, UpdatedAt: now},
		&model.Preset{ID: 5013, UserID: accountNumber, Name: "notes", Body: "b", CreatedAt: now},
		&model.Preset{ID: 5014, UserID: accountNumber, WorkspaceID: seededWorkspace, Name: "notes", Body: "b", CreatedAt: now},
		&model.Hook{ID: seededHook, UserID: accountNumber, Name: "seeded", Version: "1.0.0", BlobKey: "k", SHA256: strings.Repeat("0", 64), Manifest: "{}", CreatedAt: now, UpdatedAt: now},
		&model.HookRegistration{ID: seededRegistration, UserID: accountNumber, HookID: seededHook, Name: "seeded", TokenHash: "h", Inputs: "", Routes: "{}", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seeding %T: %v", row, err)
		}
	}
}

// idCase is one route: whose id it works by, the body it needs to get that
// far, and its query.
type idCase struct {
	uses  string
	body  string
	query string
	// says is in the answer; {P} is the person's id and {A} the account's.
	// refused makes a credential of the account alone.
	refused bool
	says    string
}

// importFile is an account's data export, with nothing in it.
var importFile = func() string {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(`{"version":1,"exportedAt":"2026-12-01T00:00:00Z","settings":{"display":{"timeFormat":"24h"}}}`))
	_ = w.Close()
	return b.String()
}()

// idCases is every route behind the sign-in, and sign-out. In a body or a
// query, {W} is the seeded workspace's id, {M} the machine's and {E} one
// nothing has.
var idCases = map[string]idCase{
	"DELETE /account":                             {uses: usesPerson, body: `{"confirmation":"DELETE ALL MY DATA"}`},
	"DELETE /account/presets/:name":               {uses: usesAccount},
	"DELETE /events/:id":                          {uses: usesAccount},
	"DELETE /events/:id/triggers/:triggerID":      {uses: usesAccount},
	"DELETE /github/installations/:id":            {uses: usesAccount},
	"DELETE /gitlab/connection":                   {uses: usesAccount},
	"DELETE /hooks/:id":                           {uses: usesAccount},
	"DELETE /hooks/registrations/:id":             {uses: usesAccount},
	"DELETE /machines/:id":                        {uses: usesAccount},
	"DELETE /machines/:id/custom-agents/:agentId": {uses: usesAccount},
	"DELETE /pano/:id":                            {uses: usesAccount},
	"DELETE /push/subscribe":                      {uses: usesAccount, body: `{"endpoint":"https://push.example.invalid/1"}`},
	"DELETE /push/subscription":                   {uses: usesAccount, body: `{"endpoint":"https://push.example.invalid/1","workspaceId":"{W}"}`},
	"DELETE /sessions/:id":                        {uses: usesAccount},
	"DELETE /skills/:name":                        {uses: usesAccount},
	"DELETE /workflows/:id":                       {uses: usesAccount},
	"DELETE /workflows/:id/steps/:stepID":         {uses: usesAccount},
	"DELETE /workspaces/:id":                      {uses: usesAccount},
	"DELETE /workspaces/:id/git-sync":             {uses: usesAccount},
	"DELETE /workspaces/:id/presets/:name":        {uses: usesAccount},
	"DELETE /workspaces/:id/slack":                {uses: usesAccount},
	"DELETE /workspaces/:id/tasks/:taskID":        {uses: usesAccount},
	"GET /account/export":                         {uses: usesBoth},
	"GET /data/:kind/export":                      {uses: usesBoth},
	"GET /data/:kind/import":                      {uses: usesBoth},
	"POST /data/:kind/import":                     {uses: usesBoth, body: importFile},
	"GET /account/import":                         {uses: usesAccount},
	"POST /account/import":                        {uses: usesBoth, body: importFile},
	"POST /account/import/files/stop":             {uses: usesAccount},
	"GET /account/presets":                        {uses: usesAccount},
	"GET /account/paused-tasks":                   {uses: usesBoth},
	"POST /account/paused-tasks/start":            {uses: usesBoth, body: `{"all":true}`},
	"GET /account/paused-work":                    {uses: usesBoth},
	"POST /account/paused-work/start":             {uses: usesBoth, body: `{"all":true}`},
	"GET /account/settings":                       {uses: usesPerson},
	"GET /acp-registry/agents":                    {uses: usesNeither},
	"GET /auth/user":                              {uses: usesBoth},
	"GET /events":                                 {uses: usesAccount},
	"GET /events/:id":                             {uses: usesAccount},
	"GET /events/:id/tasks":                       {uses: usesAccount},
	"GET /events/:id/triggers":                    {uses: usesAccount},
	"GET /github":                                 {uses: usesAccount},
	"GET /gitlab":                                 {uses: usesAccount},
	"GET /hooks":                                  {uses: usesAccount},
	"GET /hooks/registrations":                    {uses: usesAccount},
	"GET /hooks/registrations/:id":                {uses: usesAccount},
	"GET /hooks/registrations/:id/deliveries":     {uses: usesAccount},
	"GET /machines":                               {uses: usesAccount},
	"GET /machines/:id":                           {uses: usesAccount},
	"GET /machines/:id/acp-agents":                {uses: usesAccount},
	"GET /machines/:id/acp-gateway":               {uses: usesAccount},
	"GET /machines/:id/agent-sign-in":             {uses: usesAccount},
	"GET /machines/:id/custom-agents":             {uses: usesAccount},
	"GET /machines/:id/sessions":                  {uses: usesAccount},
	"GET /pano":                                   {uses: usesAccount},
	"GET /pano/:id":                               {uses: usesAccount},
	"GET /pano/:id/files/:fileId":                 {uses: usesAccount},
	"GET /push/subscription":                      {uses: usesAccount, query: `?workspaceId={W}&endpoint=e`},
	"GET /push/vapid-public-key":                  {uses: usesNeither},
	"GET /sentry":                                 {uses: usesNeither},
	"GET /version":                                {uses: usesNeither},
	"GET /sessions/:id":                           {uses: usesAccount},
	"GET /skills":                                 {uses: usesAccount},
	"GET /skills/:name":                           {uses: usesAccount},
	"GET /skills/:name/files/*":                   {uses: usesAccount},
	"GET /stats":                                  {uses: usesAccount},
	"GET /stats/latency":                          {uses: usesAccount},
	"GET /tasks":                                  {uses: usesAccount},
	"GET /tasks/overview":                         {uses: usesAccount},
	"GET /tasks/stats":                            {uses: usesAccount},
	"GET /workflows":                              {uses: usesAccount},
	"GET /workflows/:id":                          {uses: usesAccount},
	"GET /workflows/:id/steps":                    {uses: usesAccount},
	"GET /workflows/:id/tasks":                    {uses: usesAccount},
	"GET /workflows/:id/text":                     {uses: usesAccount},
	"GET /workspaces":                             {uses: usesAccount},
	"GET /workspaces/:id":                         {uses: usesAccount},
	"GET /workspaces/:id/acp-models":              {uses: usesAccount, query: `?agent=codex&machineId={M}`},
	// Never served: app.go's own handler takes this path, and is not walked here.
	"GET /workspaces/:id/events":                                  {uses: usesAccount},
	"GET /workspaces/:id/git-sync":                                {uses: usesAccount},
	"GET /workspaces/:id/memories":                                {uses: usesAccount},
	"GET /workspaces/:id/memories/:name":                          {uses: usesAccount},
	"GET /workspaces/:id/presets":                                 {uses: usesAccount},
	"GET /workspaces/:id/session":                                 {uses: usesAccount},
	"GET /workspaces/:id/skills":                                  {uses: usesAccount},
	"GET /workspaces/:id/skills/:name":                            {uses: usesAccount},
	"GET /workspaces/:id/skills/:name/files/*":                    {uses: usesAccount},
	"GET /workspaces/:id/stats":                                   {uses: usesAccount},
	"GET /workspaces/:id/stats/latency":                           {uses: usesAccount},
	"GET /workspaces/:id/tasks":                                   {uses: usesAccount},
	"GET /workspaces/:id/terminal-text":                           {uses: usesAccount},
	"GET /workspaces/:id/tasks/:taskID":                           {uses: usesAccount},
	"GET /workspaces/:id/tasks/:taskID/attachments/:attachmentID": {uses: usesAccount},
	"GET /workspaces/:id/tasks/:taskID/plan":                      {uses: usesAccount},
	"GET /workspaces/:id/tasks/:taskID/people":                    {uses: usesAccount},
	"GET /workspaces/:id/tasks/:taskID/tool-calls":                {uses: usesAccount},
	"GET /workspaces/:id/tasks/counts":                            {uses: usesAccount},
	"GET /workspaces/:id/token":                                   {uses: usesBoth, says: "token"},
	"PATCH /events/:id":                                           {uses: usesAccount, body: `{"payloadGuidelines":"g"}`},
	"PATCH /events/:id/triggers/:triggerID":                       {uses: usesBoth, body: `{"workspaceId":"{W}","title":"t","body":"b","assignee":"agent"}`},
	"PATCH /hooks/registrations/:id":                              {uses: usesAccount, body: `{"name":"n"}`},
	"PATCH /machines/:id":                                         {uses: usesAccount, body: `{"name":"m"}`},
	"PATCH /skills/:name":                                         {uses: usesAccount, body: `{"enabled":true}`},
	"PATCH /workflows/:id":                                        {uses: usesAccount, body: `{"name":"w"}`},
	"PATCH /workflows/:id/steps/:stepID":                          {uses: usesBoth, body: `{"title":"t"}`},
	"PATCH /workspaces/:id":                                       {uses: usesAccount, body: `{"workspace":{"name":"w"}}`},
	"PATCH /workspaces/:id/skills/:name":                          {uses: usesAccount, body: `{"enabled":true}`},
	"PATCH /workspaces/:id/tasks/:taskID/allow_all":               {uses: usesBoth, body: `{"allowAll":{"value":true}}`},
	"PATCH /workspaces/:id/tasks/:taskID/assignee":                {uses: usesBoth, body: `{"assignee":{"value":"agent"}}`},
	"PATCH /workspaces/:id/tasks/:taskID/blockers":                {uses: usesAccount, body: `{"removeTaskIds":["1"]}`},
	"PATCH /workspaces/:id/tasks/:taskID/order":                   {uses: usesAccount, body: `{"order":{"sortOrder":2}}`},
	"PATCH /workspaces/:id/tasks/:taskID/status":                  {uses: usesBoth, body: `{"status":{"value":"completed"}}`},
	"PATCH /workspaces/:id/tasks/:taskID/title":                   {uses: usesBoth, body: `{"title":{"value":"x"}}`},
	"PATCH /workspaces/:id/tasks/:taskID/workspace":               {uses: usesAccount, body: `{"workspace":{"value":"{E}"}}`},
	"POST /account/presets":                                       {uses: usesAccount, body: `{"name":"p","body":"b"}`},
	"POST /auth/logout":                                           {uses: usesPerson},
	"POST /browser/ticket":                                        {refused: true},
	"POST /events":                                                {uses: usesAccount, body: `{"name":"e_name"}`},
	"POST /events/:id/triggers":                                   {uses: usesBoth, body: `{"workspaceId":"{W}","title":"t","body":"b","assignee":"agent"}`},
	"POST /github/installations":                                  {uses: usesAccount, body: `{"code":"c","state":"s"}`},
	"POST /gitlab/connection":                                     {uses: usesAccount, body: `{"code":"c","state":"s"}`},
	"POST /hooks":                                                 {uses: usesAccount, body: `module`},
	"POST /hooks/registrations":                                   {uses: usesAccount, body: `{"hookId":"{H}","name":"test"}`},
	"POST /hooks/registrations/:id/deliveries/:deliveryId/replay": {uses: usesAccount},
	"POST /hooks/registrations/:id/rotateToken":                   {uses: usesAccount},
	"POST /machines/:id/confirm":                                  {uses: usesAccount, body: `{"connectedFrom":"192.0.2.1"}`},
	"POST /machines/:id/restart":                                  {uses: usesAccount},
	"POST /machines/:id/update":                                   {uses: usesAccount, body: `{"version":"1.0.0"}`},
	"POST /machines/codes":                                        {uses: usesAccount},
	"POST /pano":                                                  {uses: usesAccount, body: `{"title":"t","markdown":"m"}`},
	"POST /pano/:id/attachments":                                  {uses: usesAccount, body: `{"files":[{"filename":"a.txt","mimeType":"text/plain","data":"aGk="}]}`},
	"POST /pano/:id/comments":                                     {uses: usesAccount, body: `{"body":"c"}`},
	"POST /push/subscribe":                                        {uses: usesAccount, body: `{"endpoint":"https://push.example.invalid/1","keys":{"p256dh":"p","auth":"a"},"workspaceId":"{W}"}`},
	"POST /sentry":                                                {uses: usesNeither, body: `{}`},
	"POST /sessions/:id/interrupt":                                {uses: usesAccount},
	"POST /sessions/:id/restart":                                  {uses: usesAccount},
	"POST /sessions/:id/terminal/ticket":                          {uses: usesBoth, says: "ticket:{P}:{A}"},
	"POST /skills/import":                                         {uses: usesAccount, body: `{"url":"https://github.com/a/b"}`},
	"POST /telemetry":                                             {uses: usesAccount, body: `{"action":"ui_search","workspaceId":"{W}"}`},
	"POST /workflows":                                             {uses: usesAccount, body: `{"name":"w"}`},
	"POST /workflows/:id/steps":                                   {uses: usesBoth, body: `{"eventId":"{V}","workspaceId":"{W}","assignee":"agent","title":"t"}`},
	"POST /workspaces":                                            {uses: usesAccount, body: `{"workspace":{"name":"w"}}`},
	"POST /workspaces/:id/agent":                                  {uses: usesAccount, body: `{"machineId":"{M}","kind":"claude-code"}`},
	"POST /workspaces/:id/agent/effort":                           {uses: usesAccount, body: `{"effort":"high"}`},
	"POST /workspaces/:id/agent/mode":                             {uses: usesAccount, body: `{"mode":"m"}`},
	"POST /workspaces/:id/agent/model":                            {uses: usesAccount, body: `{"modelId":"m"}`},
	"POST /workspaces/:id/agent/sign-in":                          {uses: usesAccount, body: `{"machineId":"{M}","agent":"a","way":"w"}`},
	"POST /workspaces/:id/archive":                                {uses: usesAccount},
	"POST /workspaces/:id/forks":                                  {uses: usesAccount},
	"POST /workspaces/:id/merge":                                  {uses: usesAccount},
	"POST /workspaces/:id/presets":                                {uses: usesAccount, body: `{"name":"p","body":"b"}`},
	"POST /workspaces/:id/reset-id":                               {uses: usesAccount},
	"POST /workspaces/:id/slack":                                  {uses: usesAccount, body: `{"code":"c","state":"s"}`},
	"POST /workspaces/:id/tasks":                                  {uses: usesBoth, body: `{"task":{"title":"t","body":"b","createdBy":"human","assignee":"human"}}`},
	"POST /workspaces/:id/tasks/:taskID/a2ui/actions":             {uses: usesAccount, body: `{"messageId":"{E}","surfaceId":"s","name":"n","sourceComponentId":"c"}`},
	"POST /workspaces/:id/tasks/:taskID/elicitation":              {uses: usesAccount, body: `{"requestId":"r","action":"accept"}`},
	"POST /workspaces/:id/tasks/:taskID/fork":                     {uses: usesAccount, body: `{"messageId":"{E}"}`},
	"POST /workspaces/:id/tasks/:taskID/handoff":                  {uses: usesAccount, body: `{"agent":"codex","text":"x"}`},
	"POST /workspaces/:id/tasks/:taskID/permission":               {uses: usesAccount, body: `{"messageId":"{E}","requestId":"r","behavior":"allow"}`},
	"POST /workspaces/:id/tasks/:taskID/messages/:messageID/send": {uses: usesAccount},
	"POST /workspaces/:id/tasks/:taskID/reply":                    {uses: usesBoth, body: `{"reply":{"text":"x"}}`},
	"POST /workspaces/:id/tasks/:taskID/respond":                  {uses: usesBoth, body: `{"response":{"action":"allow"}}`},
	"POST /workspaces/:id/tasks/:taskID/end-turn":                 {uses: usesAccount},
	"POST /workspaces/:id/tasks/:taskID/stop":                     {uses: usesAccount},
	"POST /workspaces/:id/unarchive":                              {uses: usesAccount},
	"POST /workspaces/supervisor":                                 {uses: usesAccount},
	"PUT /account/presets/:name":                                  {uses: usesAccount, body: `{"name":"p","body":"b"}`},
	"PUT /account/settings":                                       {uses: usesPerson, body: `{"display":{"timeFormat":"12h"}}`},
	"PUT /hooks/:id":                                              {uses: usesAccount, body: `module`},
	"PUT /machines/:id/acp-gateway":                               {uses: usesAccount, body: `{"program":"npx"}`},
	"PUT /machines/:id/agent-sign-in/key":                         {uses: usesAccount, body: `{"agent":"claude","way":"apiKey","key":"k"}`},
	"PUT /machines/:id/custom-agents/:agentId":                    {uses: usesAccount, body: `{"name":"n","command":["x"]}`},
	"PUT /pano/:id":                                               {uses: usesAccount, body: `{"version":1,"title":"t","markdown":"m"}`},
	"PUT /workflows/:id/text":                                     {uses: usesAccount, body: `{"text":"x"}`},
	"PUT /workspaces/:id/git-sync":                                {uses: usesAccount, body: `{"provider":"github","repo":"a/b","branch":"main"}`},
	"PUT /workspaces/:id/presets/:name":                           {uses: usesAccount, body: `{"name":"p","body":"b"}`},
	"PUT /workspaces/:id/slack":                                   {uses: usesAccount, body: `{"channelId":"C1","channelName":"c"}`},
	"PUT /workspaces/:id/tasks/:taskID/scheduled":                 {uses: usesBoth, body: `{"task":{"title":"t","body":"b","cronSchedule":"0 0 * * *"}}`},
}

// TestEveryRouteWorksByThePersonOrTheAccount sends each route as a person who
// works on another account, and checks which of the two ids it used. A route
// with no case here fails, so a new one has to say which it is.
func TestEveryRouteWorksByThePersonOrTheAccount(t *testing.T) {
	for name, dialector := range idDatabases(t) {
		// Without an add-on every route reaches its handler; with one, what
		// its path names is looked up first, and the handler of an unknown
		// object never runs.
		for _, asked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/addOnAsked=%v", name, asked), func(t *testing.T) {
				walkIDRoutes(t, openIDDatabase(t, dialector), asked)
			})
		}
	}
}

func walkIDRoutes(t *testing.T, db *gorm.DB, asked bool) {
	app, seen := idServer(t, db, asked)
	trail, audited := captureAudit(t), 0

	ids := strings.NewReplacer(
		"{W}", monoflake.ID(seededWorkspace).String(),
		"{M}", monoflake.ID(seededMachine).String(),
		"{V}", monoflake.ID(seededEvent).String(),
		"{H}", monoflake.ID(seededHook).String(),
		"{E}", monoflake.ID(unknownID).String())

	// Every route the server serves, but the public ones, which nobody is
	// signed in to; signing out is one that reads who is.
	routes := []string{}
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		route := r.Method + " " + path
		if !under || r.Method == fiber.MethodHead || publicRoutes[route] && route != "POST /auth/logout" {
			continue
		}
		routes = append(routes, route)
	}
	slices.Sort(routes)

	for _, route := range routes {
		tc, listed := idCases[route]
		if !listed {
			t.Errorf("%s has no case in idCases: does it work by the person or the account?", route)
			continue
		}
		// Seeded anew: one route deletes what another reads.
		seedIDs(t, db)
		seen.take()
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, "/api/v1"+fillPath(path)+ids.Replace(tc.query), strings.NewReader(ids.Replace(tc.body)))
		if tc.body != "" {
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		}
		status, body := http.StatusOK, ""
		// A stream never ends: its ids are used before it starts.
		res, err := app.Test(req, fiber.TestConfig{Timeout: 2 * time.Second, FailOnTimeout: false})
		if err == nil && res != nil {
			b, _ := io.ReadAll(res.Body)
			status, body = res.StatusCode, string(b)
		}
		seen.note(body)
		if tc.refused {
			// Whether its object was looked up first depends on the route.
			sentence := cmp.Or(tc.says, auth.ErrOwnAccountOnly.Error())
			if got := seen.take(); status != http.StatusForbidden || !strings.Contains(body, sentence) || got != usesNeither && got != usesAccount {
				t.Errorf("%s answers %d %s and works by %s, want it refused", route, status, body, got)
			}
			trail.buf.Reset()
			continue
		}
		says := strings.NewReplacer("{P}", personText, "{A}", accountText).Replace(tc.says)
		if !strings.Contains(body, says) {
			t.Errorf("%s answers %s, want %q in it", route, body, says)
		}
		if got := seen.take(); got != tc.uses {
			t.Errorf("%s works by %s, want %s (%d %s)", route, got, tc.uses, status, body)
		}
		// The audit log names who did it, the person, and whose account.
		for _, line := range trail.lines() {
			audited++
			if line["user_id"] != personText || line["account_id"] != accountText {
				t.Errorf("%s is audited as %v, want the person and the account", route, line)
			}
		}
		trail.buf.Reset()
	}
	if audited == 0 {
		t.Error("no route wrote an audit line")
	}
	for route := range idCases {
		if !slices.Contains(routes, route) {
			t.Errorf("%s is in idCases and is not served", route)
		}
	}
}

// TestEveryRouteRefusesAPageOfAnotherAccount sends each signed-in route as a
// person who works on another account, from a page that names none or the
// person's own: only /auth/user and a file opened by its address answer.
func TestEveryRouteRefusesAPageOfAnotherAccount(t *testing.T) {
	databases := idDatabases(t)
	db := openIDDatabase(t, databases["sqlite"])
	signer := &handler{
		authn:    onAccount{},
		tokenSvc: auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"}),
	}
	token, err := signer.tokenSvc.CreateToken(personText, personText, "p@example.com", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	// The server's own sign-in, which holds the guard.
	app, seen := idServer(t, db, false, signer.authMiddleware())
	seedIDs(t, db)
	refused, answered := 0, []string{}
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		route := r.Method + " " + path
		if !under || r.Method == fiber.MethodHead || publicRoutes[route] {
			continue
		}
		for _, named := range []string{"", personText} {
			req := httptest.NewRequest(r.Method, "/api/v1"+fillPath(path), nil)
			req.AddCookie(&http.Cookie{Name: "at", Value: token})
			if named != "" {
				req.Header.Set(auth.PageAccountHeader, named)
			}
			seen.take()
			res, err := app.Test(req, fiber.TestConfig{Timeout: 2 * time.Second, FailOnTimeout: false})
			if err != nil || res == nil {
				t.Fatalf("%s: %v", route, err)
			}
			if res.StatusCode != http.StatusConflict || res.Header.Get(auth.RefusalHeader) != auth.ErrPageAccount.Error() || res.Header.Get(auth.PageAccountHeader) != "account" {
				answered = append(answered, route+" naming "+cmp.Or(named, "none"))
				continue
			}
			refused++
			if got := seen.take(); got != usesNeither {
				t.Errorf("%s is refused and still works by %s", route, got)
			}
		}
	}
	slices.Sort(answered)
	want := []string{
		"GET /auth/user naming " + personText,
		"GET /auth/user naming none",
		"GET /pano/:id/files/:fileId naming none",
		"GET /skills/:name/files/* naming none",
		"GET /workspaces/:id/skills/:name/files/* naming none",
		"GET /workspaces/:id/tasks/:taskID/attachments/:attachmentID naming none",
	}
	slices.Sort(want)
	if !slices.Equal(answered, want) {
		t.Errorf("answered %q, want %q", answered, want)
	}
	if refused == 0 {
		t.Error("no route was walked")
	}
}

// Even a matching page and signed session cannot authorize a stranger's account.
func TestEveryAccountActionRequiresAccessToTheSelectedAccount(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	signer := &handler{tokenSvc: tokens, authn: auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
		return auth.Identity{PersonID: personText}, nil
	}, func(context.Context, string, string) (bool, error) { return false, nil })}
	token, err := tokens.CreateToken(personText, accountText, "p@example.com", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	app, seen := idServer(t, openIDDatabase(t, idDatabases(t)["sqlite"]), false, signer.authMiddleware())
	for route, tc := range idCases {
		if tc.uses != usesAccount {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, "/api/v1"+fillPath(path), strings.NewReader(tc.body))
		req.AddCookie(&http.Cookie{Name: "at", Value: token})
		req.Header.Set(auth.PageAccountHeader, accountText)
		seen.take()
		res, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || res.Header.Get(auth.RefusalHeader) != auth.ErrAccountNotAllowed.Error() || seen.take() != usesNeither {
			t.Errorf("%s: want account refusal, got %d", route, res.StatusCode)
		}
	}
}

// TestEveryRouteRefusesSomebodyWithNoAccount sends each signed-in route as a
// person with no account of their own: only what is theirs alone answers.
func TestEveryRouteRefusesSomebodyWithNoAccount(t *testing.T) {
	db := openIDDatabase(t, idDatabases(t)["sqlite"])
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	signer := &handler{
		authn: auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
			return auth.Identity{PersonID: personText}, nil
		}, nil, func(context.Context, string) (bool, error) { return true, nil }),
		tokenSvc: tokens,
		// Named like an add-on's, a route of the server's own is not opened.
		addOnAuthn: &addon.Authn{NoAccount: &addon.NoAccount{Pages: []string{"/none"}, Open: []string{"workspace:list"}}},
	}
	token, err := tokens.CreateToken(personText, personText, "p@example.com", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	app, seen := idServer(t, db, false, signer.authMiddleware())
	answered, refused := []string{}, 0
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		route := r.Method + " " + path
		if !under || r.Method == fiber.MethodHead || publicRoutes[route] {
			continue
		}
		seedIDs(t, db)
		req := httptest.NewRequest(r.Method, "/api/v1"+fillPath(path), nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: token})
		seen.take()
		res, err := app.Test(req, fiber.TestConfig{Timeout: 2 * time.Second, FailOnTimeout: false})
		if err != nil || res == nil {
			t.Fatalf("%s: %v", route, err)
		}
		if res.StatusCode != http.StatusForbidden || res.Header.Get(auth.RefusalHeader) != auth.ErrNoAccount.Error() {
			answered = append(answered, route)
			continue
		}
		refused++
		if got := seen.take(); got != usesNeither {
			t.Errorf("%s is refused and still works by %s", route, got)
		}
	}
	slices.Sort(answered)
	if want := []string{"DELETE /account", "GET /account/export", "GET /auth/user"}; !slices.Equal(answered, want) || refused < 100 {
		t.Errorf("answered %q and refused %d, want %q", answered, refused, want)
	}
}

// fillPath puts the seeded objects' ids, or one nothing has, into a route's
// path.
func fillPath(path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		switch {
		case s == "*":
			segments[i] = "SKILL.md"
		case !strings.HasPrefix(s, ":"):
		case segments[i-1] == "workspaces":
			segments[i] = monoflake.ID(seededWorkspace).String()
		case segments[i-1] == "tasks":
			segments[i] = monoflake.ID(seededTask).String()
		case segments[i-1] == "machines":
			segments[i] = monoflake.ID(seededMachine).String()
		case segments[i-1] == "sessions":
			segments[i] = monoflake.ID(seededSession).String()
		case segments[i-1] == "events":
			segments[i] = monoflake.ID(seededEvent).String()
		case segments[i-1] == "triggers":
			segments[i] = monoflake.ID(seededTrigger).String()
		case segments[i-1] == "workflows":
			segments[i] = monoflake.ID(seededWorkflow).String()
		case segments[i-1] == "steps":
			segments[i] = monoflake.ID(seededStep).String()
		case segments[i-1] == "pano":
			segments[i] = monoflake.ID(seededDoc).String()
		case segments[i-1] == "registrations":
			segments[i] = monoflake.ID(seededRegistration).String()
		case segments[i-1] == "hooks":
			segments[i] = monoflake.ID(seededHook).String()
		case segments[i-1] == "installations":
			segments[i] = "1"
		case s == ":name":
			segments[i] = "notes"
		default:
			segments[i] = monoflake.ID(unknownID).String()
		}
	}
	return strings.Join(segments, "/")
}
