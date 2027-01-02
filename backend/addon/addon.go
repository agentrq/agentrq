// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addon is how a feature adds itself to the server as an add-on.
//
// An add-on registers itself from an init function. A server links the
// add-ons it imports, and nothing else: each lives in a repository of its
// own, and is built into a server that imports it. The registry starts empty,
// so a server with no add-on behaves exactly as one without this package.
//
// An add-on's config block is seeded, and so listed on the admin's config
// page, like core's. Its enabled field is what turns it on: Build runs only
// then, at start. Its tables are migrated, and its Hooks run, whether it is
// on or not, so its rows stay true to the server's and turning it on needs
// nothing else.
package addon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/agentrq/agentrq/backend/audit"
)

// AddOn is what an add-on gives the server.
type AddOn struct {
	// Name is the add-on's name: lower case letters and digits, starting
	// with a letter. Its tables are addon_<Name>_<table, plural>.
	Name string
	// Block is the config block the add-on reads, at the top level like
	// core's; its enabled field turns the add-on on.
	Block string
	// Defaults is the block's yaml, seeded where the server's config has no
	// such block. enabled is false in it, or left out: Register refuses an
	// add-on that would turn itself on, since an admin turns it on. A
	// ${VAR:default} placeholder is filled in from the environment, as in the
	// server's own yaml. The admin page shows every field in clear but those
	// whose name holds secret, password, token, privateKey or apiKey: name a
	// secret so.
	Defaults []byte
	// EnabledEnv names an env var, such as AGENTRQ_NOTES_ENABLED, that true at
	// start has the add-on on whatever is stored, which stays. Defaults may not
	// fill enabled in from a variable: stored, it would outlive this one.
	EnabledEnv string
	// Adopts are the settings the add-on takes over from other blocks. Until
	// the server has run with the add-on on, its block follows them, but for
	// one an admin has changed there; from then on its block is its own. Of a
	// group it takes the settings Defaults names; settings taken one by one
	// from one group go into one group.
	Adopts []Adoption
	// Models are the add-on's tables, migrated with core's.
	Models []any
	// Sealed says where the add-on keeps what Host.Seal gave it. One that
	// seals nothing says so with &Sealed{}: with nil, the rekey command does
	// not know and refuses to change the server's key.
	Sealed *Sealed
	// Hooks are the add-on's part in the server's own changes. They run
	// whether the add-on is on or not, as its tables are there either way:
	// its rows follow the server's even while it is off.
	Hooks Hooks
	// SignsIn says that Parts has Authn. One add-on that is on may: an admin
	// cannot turn on a second. While one is on but does not run, by
	// ErrNotLicensed or ErrDependencyOff, only root can sign in.
	SignsIn bool
	// Authorizes says that Parts has Authz. One add-on that is on may: an
	// admin cannot turn on a second.
	Authorizes bool
	// Check refuses a config the add-on would not start with; nil accepts
	// any. It runs whether the add-on is on or not, so an admin cannot save
	// a block that would stop the next start.
	Check func(c Config) error
	// Build makes the add-on's parts on the server's services; it runs only
	// when the add-on is on.
	Build func(h Host) (Parts, error)
	// Telemetry are the actions the add-on counts with Host.Count. Each is
	// counted as the server's addon action, labelled <Name>.<action>.
	Telemetry []TelemetryAction
	// FilesLike gives the add-on a file store of its own, Host.Files, kept
	// like one of the server's own kinds of files: artifacts, skills, pano
	// or hooks. It is on S3 when that kind is, under the addon-<Name>
	// namespace, and on disk under <storage.dir>/addon-files/<Name>/
	// otherwise, apart from DataDir; in cluster mode that kind is on S3. It
	// is never served publicly, and nothing of the server's sweeps it.
	// Empty gives none.
	FilesLike string
	// License names the license the add-on is under when it is not the
	// server's own, and LicenseURL, an https link, its terms. The admin's
	// config page warns of it on the add-on's block.
	License    string
	LicenseURL string
	// LicenseEmail is whom to ask for another license, a bare address, and
	// LicenseSubject the subject to ask with. An add-on that names a
	// license names its contact too: the warning offers it as a mail link.
	LicenseEmail   string
	LicenseSubject string
	// LicenseField is the setting at the top of the block that holds the
	// add-on's own license key, such as licenseKey, by a name IsSecret knows,
	// or its key would be shown, and LicensedBy whether the
	// server's license covers the add-on without one: the admin's config page
	// does not show the setting while it does and none is saved there; a saved
	// key is shown, to be changed or removed. An add-on declares both or
	// neither. LicensedBy is given what Host.LicenseEdition, LicenseKey and
	// LicenseNames would be now, not at the start, and is asked each time the
	// page reads the config, by several requests at once: it logs nothing. It
	// is not asked of a server that has no key, or is locked.
	LicenseField string
	LicensedBy   func(edition, key string, names []string) bool
}

// Config reads the server's config.
type Config interface {
	// Populate reads a block into v, as yaml.
	Populate(block string, v any) error
}

// PausedWorkPath is the web app's page of an account's paused work.
const PausedWorkPath = "/tasks/paused"

// AccountMove is everything of an account on its way to another.
type AccountMove struct {
	FromUserID, ToUserID int64
	// SupervisorName is what the supervisor ToUserID has is called from then
	// on. One nobody ever used is deleted instead.
	// It is required, and not the name of a supervisor.
	SupervisorName string
	// OnePerson is whether nobody but the person who moves it works on either
	// account: the browsers that are told of its tasks come along then. Without
	// it they are forgotten, as they may be somebody else's.
	OnePerson bool
	// SupervisorUsed is whether the add-on, or another that is asked through
	// it, keeps something on that supervisor: it is not deleted then. Nil is
	// no.
	SupervisorUsed func(tx *gorm.DB, workspaceID int64) (bool, error)
	// Merges is the list of Host.AccountMerges the person said yes to. It is
	// made again as the move begins and inside the change that moves all: if it
	// differs by then, nothing moves, and the person is to see the new one.
	Merges []WorkspaceMerge
	// Apart answers those of merges, by WorkspaceID, that are not to be: both
	// workspaces stay as they are then, and so do their forks. Say why on the
	// page. It reads through tx alone, and is asked each time the list is made.
	// Nil keeps none apart.
	Apart func(tx *gorm.DB, merges []WorkspaceMerge) ([]int64, error)
}

// WorkspaceMerge is two workspaces of one name, one in each account, that
// Host.MoveAccount makes one: the one that moves keeps its id and its settings
// and takes in all that is in the other, which is then gone. Names are the same
// when every letter is, case too. Of several with one name in an account, one is
// merged: one that is not archived first, then the oldest. What waits in an
// archived one is paused when the other is in use.
type WorkspaceMerge struct {
	// WorkspaceID moves and stays, and OtherID, in the account it goes to, is
	// taken in.
	WorkspaceID, OtherID int64
	Name                 string
	// ForkOfID is the WorkspaceID of the merge these two are forks in; 0 for
	// two that are no forks.
	ForkOfID int64
	// AllowsAll is whether the one that stays lets its agent run commands
	// without asking, all of them or by its always allowed tools, that the
	// other asks for: it then holds for the other's tasks too. Tell the person.
	AllowsAll bool
}

// The states of an account's move: its agents are being stopped and nothing
// has moved; all has, while its older statistics follow; or nothing did. None
// is no move, or one that is over.
const (
	AccountMoveNone     = ""
	AccountMoveStopping = "stopping"
	AccountMoveMoved    = "moved"
	AccountMoveFailed   = "failed"
)

// AccountMoveStatus is how far an account's move is.
type AccountMoveStatus struct {
	State    string
	ToUserID int64
	// Why is the sentence a person reads, of one that failed.
	Why string
}

// MemberLeft is somebody who no longer works on an account.
type MemberLeft struct {
	// AccountID is the account, and PersonID who left it.
	AccountID, PersonID int64
	// Ask are the account's machines that wait to be confirmed even if they
	// are connected.
	Ask []int64
	// Renew, when somebody decided the removal with the account's machines in
	// front of them, are the connections they saw: only a machine still on one
	// of them gets a new token by itself, and only where it would without
	// Renew. Every other one waits to be confirmed, all of them when the list
	// is empty. Nil leaves the rest as it is.
	Renew *[]Connection
}

// Connection is one connection of a machine: its id, and the connectedSince
// GET /api/v1/machines gave for it, as it was given.
type Connection struct {
	MachineID int64
	Since     time.Time
}

// Host is what the server builds an add-on's parts from.
type Host struct {
	Config Config
	// DB is the server's database, in the transaction ctx carries if any.
	DB func(ctx context.Context) *gorm.DB
	// NextID is a new id, unique across the server's instances.
	NextID func() int64
	// Origin is the web app's address, which the add-on's links start with:
	// its own region's, on a server in one.
	Origin string
	// Origins are the origins of this server's web app, Origin's first: a link
	// whose origin is one of them, under Origin's path, is the server's own.
	// In a region they are the region's and, in the home region, the one with
	// no region too; never another region's. Each is a lowercase
	// scheme://host[:port], with no path. Hosts the app is also allowed at,
	// such as app.allowedHosts, are not among them.
	Origins []string
	// Domain is the server's domain, lowercase: the same in every region, so
	// one license key that names it covers them all. Empty for a local
	// server, which has no domain a key can name.
	Domain string
	// LicenseNames are the names a license key's serverName must equal one
	// of, the very names the server checks its own key against: its web app's
	// host, Domain when that host is in it, and, in a region, always Domain
	// and the region's hosts. Each is lowercase, with no port, and there once.
	LicenseNames []string
	// LicenseKey is the server's own license key, as its admin saved it:
	// the key an add-on whose own key is empty checks instead.
	LicenseKey string
	// LicenseEdition is the license the admin chose the server runs under:
	// agplv3, polyform-noncommercial or commercial, and empty until one is
	// chosen. It says nothing of the key: an add-on that needs a licensed
	// edition checks its key too. Like LicenseKey, it is read when the
	// add-on is built: a change reaches the add-on at the next start.
	LicenseEdition string
	// PersonID is who is signed in, and AccountID the account whose things
	// they work on, base62, in a request to one of the add-on's routes.
	// Personal settings and actor attribution go by
	// PersonID; every other read and write by AccountID.
	PersonID  func(c fiber.Ctx) string
	AccountID func(c fiber.Ctx) string
	// Identity is who is signed in, in a request to one of the add-on's
	// Parts.Routes, with the organization Authn.Authenticate answered.
	Identity func(c fiber.Ctx) Identity
	// SignIn is for the add-on whose Parts.Authn signs people in: the
	// sessions, state and redirect checks the server keeps.
	SignIn SignIn
	// CanOpenWorkspace is nil when the account may open the workspace, by the
	// check the server's own routes make, and an error when not, which a
	// route answers as not found. A route that takes a workspace id makes it
	// before it reads or writes anything of that workspace's.
	CanOpenWorkspace func(ctx context.Context, accountID string, workspaceID int64) error
	// Authorize asks what Authz answers, for a request that names more
	// objects than its path does; true without an add-on that has Authz.
	Authorize func(ctx context.Context, r AuthzRequest) (bool, error)
	// Request is the context a request to one of the add-on's routes runs
	// in, as the server's own routes make it: the request's deadline, the
	// signed-in caller, so Caller reads it, and its audit client, so an
	// audit line from the context names who and from where. Cancel it when
	// the route returns.
	Request func(c fiber.Ctx) (context.Context, context.CancelFunc)
	// Audit starts the audit line of an action the signed-in person took in
	// a request: the server's own trail, with the request's address, user
	// agent and user. Add fields, then Msg.
	Audit func(c fiber.Ctx, a audit.Action) *zerolog.Event
	// AuditRefused starts the audit line of an action the person was
	// refused, for reason, a fixed code such as "not_found"; nil, which
	// writes nothing and takes fields, past the client's limit of refusal
	// lines.
	AuditRefused func(c fiber.Ctx, a audit.Action, reason string) *zerolog.Event
	// SendFile answers a request with a file as the server answers a task's
	// attachment: a type a page could run is sent as a download, and
	// anything shown inline is sandboxed.
	SendFile func(c fiber.Ctx, f File) error
	// Events sends the server's events, as this instance makes them, until
	// ctx ends; the channel is closed then. Read it without pause: an event
	// the add-on is too slow to take is dropped. The add-on's Stop waits for
	// its reader, which may still be busy when the channel closes.
	Events func(ctx context.Context) (<-chan Event, error)
	// Snapshot is the resource an event is about, as the REST API returns
	// it, under its key in an event's data: task, message, workspace,
	// panoDoc or session. It carries no secret, no task's conversation and
	// no Pano doc's markdown. The key is empty when the event names none,
	// or it is gone, as an ended session usually is by its session.ended.
	Snapshot func(ctx context.Context, e Event) (key string, value any, err error)
	// Workspace reads a workspace, whoever owns it; ErrNotFound when there
	// is none, or it was deleted.
	Workspace func(ctx context.Context, id int64) (Workspace, error)

	// The task reads below read as the workspace's owner and check nothing
	// more: an add-on reads only what its own check allowed. Each answers as
	// the owner's REST API does, and ErrNotFound for a workspace, task, plan
	// or file that is not there.
	//
	// Tasks reads the tasks of the workspaces q names, whoever owns them,
	// each as the REST task list returns one, with its messages: newest
	// activity first.
	Tasks func(ctx context.Context, q TaskQuery) ([]json.RawMessage, error)
	// Task reads a task in a workspace as its task page does, the body of
	// GET /workspaces/:id/tasks/:taskId: with its messages, state changes,
	// timing and the owner's Pano docs.
	Task func(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error)
	// TaskPlan reads a task's plan, the body of its plan route;
	// ErrNotFound when it has none.
	TaskPlan func(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error)
	// Attachment reads a file of a task, its own or a message's.
	Attachment func(ctx context.Context, workspaceID, taskID int64, attachmentID string) (File, error)
	// TaskStats sums the task analytics of the workspaces q names, whoever
	// owns them, in the shape of one workspace's analytics.
	TaskStats func(ctx context.Context, q StatsQuery) (json.RawMessage, error)
	// Memories lists a workspace's memories without their content, the
	// body of GET /workspaces/:id/memories; Memory reads one, the body of
	// GET /workspaces/:id/memories/:name. They read as its owner, as the
	// task reads above do.
	Memories func(ctx context.Context, workspaceID int64) (json.RawMessage, error)
	Memory   func(ctx context.Context, workspaceID int64, name string) (json.RawMessage, error)
	// PanoDoc reads a Pano doc of userID's as they read it, the body of
	// GET /pano/:id: with its comments, files and attachments. PanoFile
	// reads one of its files, linked or attached.
	PanoDoc  func(ctx context.Context, userID, docID int64) (json.RawMessage, error)
	PanoFile func(ctx context.Context, userID, docID, fileID int64) (File, error)
	// Email sends a plain text email to an account, when the server sends
	// email and the account has an address; otherwise it does nothing. It
	// returns once the mail server took it.
	Email func(ctx context.Context, userID int64, subject, body string) error
	// Mail sends a plain text email to any address, and returns once the
	// mail server took it: nil when it went, ErrMailOff when the server
	// sends no email. MailOn says whether it does.
	Mail   func(ctx context.Context, to, subject, body string) error
	MailOn func() bool
	// SendMail is Mail for an email with more to it, and MailPage is how that
	// one looks, as an HTML document for a sandboxed frame: "" for one too
	// long, which goes as text alone. An error of SendMail's that is
	// ErrMailUnclear leaves open whether it went.
	SendMail func(ctx context.Context, m Mail) error
	MailPage func(m Mail) string
	// MailText is text, a subject or a body, with the first name of fullName in
	// each {{name}}, as in the server's own emails to accounts: in doubt there is
	// none, and "Hi {{name}}," is "Hi,". Its error is a sentence for who wrote
	// text, such as of another {{...}}, and the same whatever the name.
	MailText func(text, fullName string) (string, error)
	// NewsRefused are the accounts whose person said no to news, in their
	// settings or with the link in one; whoever never chose is not among them.
	// RefuseNews says so for a person, as one who told the add-on.
	NewsRefused func(ctx context.Context) ([]int64, error)
	RefuseNews  func(ctx context.Context, personID int64) error
	// Users reads accounts by id; one that is not there is left out.
	// UserByEmail finds the account with an address, ignoring case;
	// ErrNotFound when there is none.
	Users       func(ctx context.Context, ids []int64) (map[int64]User, error)
	UserByEmail func(ctx context.Context, email string) (User, error)
	// LockUser holds an account's row until tx ends, so two transactions
	// counting what belongs to the account run one after the other;
	// ErrNotFound when there is none.
	LockUser func(tx *gorm.DB, userID int64) error
	// LockAccounts holds every account as it is until tx ends, on all of the
	// server's instances: a sign-up, a change of profile or a deletion waits,
	// and one under way is waited for, as is an instance that migrates. On
	// Postgres it locks AccountsTable too, which holds out a release from
	// before this lock. For an add-on that
	// moves accounts, as tx's first statement: in Build, before the server
	// reads any, and from then reading them on tx alone.
	LockAccounts func(tx *gorm.DB) error
	// Hooks are every registered add-on's hooks, on or off: each runs
	// theirs in turn, in the order they registered, until one fails, as the
	// server's own changes run them. An add-on that makes such a change
	// itself runs the hook in its transaction, so the others hear of it.
	Hooks Hooks
	// ClosedAccountsChanged reads Parts.ClosedAccounts' list at once, and has
	// every instance on the database read it within seconds. Call it once the
	// change is committed, as after an account is opened. An error leaves the
	// list to be read in its time.
	ClosedAccountsChanged func(ctx context.Context) error
	// MemberRemoved is to be called once somebody no longer works on the
	// account accountID, whether they left or were removed, after WorksOn says
	// so. Every token of an agent launched for it so far is then refused, as
	// they may have taken a copy, and the running ones are started again with
	// new ones at their machine's next heartbeat. A machine connected just then
	// gets a new token of its own by itself, unless it is in Ask: that one,
	// like every other, is let in no more until the account's person confirms
	// it. A machine of another account named in Ask is left alone. A code to add a
	// machine that was not used yet adds none any more.
	//
	// The schedules, event triggers and workflow steps they made or changed
	// last there, and the agents' tasks of theirs not begun, are paused with
	// it, and so is what is made for them there from then on. A task under way
	// goes on.
	MemberRemoved func(ctx context.Context, m MemberLeft) error
	// MemberRemovedIn is MemberRemoved as part of tx, the write that ends the
	// membership: nobody is taken out without it, and nothing is raised or
	// paused if it is rolled back. It takes no other connection. It runs the
	// hooks on tasks, so make tx in a context from WithAfterCommit. Use it from
	// Hooks.AccountDeleting, for each account the deleted person worked on,
	// never from AccountDeleted, which runs again. This server reads the number at
	// once after an account's deletion, and after the commit where tx's context
	// is from WithAfterCommit; otherwise within seconds of it.
	MemberRemovedIn func(tx *gorm.DB, m MemberLeft) error
	// MemberAdded is to be called in the transaction in which somebody starts
	// to work on an account, again or for the first time: without it, what
	// somebody who came back makes stays paused. What was paused as they left
	// waits until it is started again.
	MemberAdded func(tx *gorm.DB, accountID, personID int64) error
	// CountWorkToPause is how many MemberRemoved would pause now, and
	// CountPausedWork how many wait in the account, whoever left. The page at
	// PausedWorkPath lists them for its admins.
	CountWorkToPause func(ctx context.Context, accountID, personID int64) (int64, error)
	CountPausedWork  func(ctx context.Context, accountID int64) (int64, error)
	// Seats are the accounts the server's license allows, and those taken.
	Seats func(ctx context.Context) (Seats, error)
	// Seal encrypts a secret the add-on stores and must read back, with the
	// server's key, which never leaves the server; Open decrypts it.
	Seal func(plain string) (string, error)
	Open func(sealed string) (string, error)
	// HTTPClient is a client for URLs an account chose. It dials only an
	// address it checked: never loopback, the server's own addresses, link-local
	// or a cloud's metadata service and, unless allowed, no private or
	// special-use one. It goes through the proxy the environment names, and
	// follows no redirect.
	// Make one and reuse it: each has its own pool of connections.
	HTTPClient func(o HTTPOptions) *http.Client
	// DataDir is a folder of the add-on's own on the server's disk, there
	// across restarts.
	DataDir string
	// Files is the add-on's own file store, as AddOn.FilesLike places it;
	// nil when it names none.
	Files Files
	// Skills are the server's rules for a skill, under its skills.*
	// settings, so a skill an add-on keeps never holds what an account's
	// could not.
	Skills SkillRules
	// ImportSkills reads the skills a GitHub or GitLab link names for
	// userID, as the account's own import does, and stores nothing: under
	// the same rate limit, through the account's GitHub App or GitLab
	// connection for a private repository. A refusal for the person is a
	// *Refusal.
	ImportSkills func(ctx context.Context, userID int64, r SkillImportRequest) (SkillImport, error)
	// AccountSkills are accounts' own skills, read and written as the
	// server's own skill code does, for an add-on that moves skills in and
	// out of accounts.
	AccountSkills AccountSkills
	// GitSyncChanged pushes again, soon, the synced workspaces and the
	// add-ons' own syncs userID's change reaches, as the server does after
	// one of its own changes: those whose content changed since their last
	// push.
	GitSyncChanged func(ctx context.Context, userID int64)
	// GitTarget checks a sync target as the server checks a workspace's:
	// provider is GitProviderGitHub or GitProviderGitLab, repo a
	// repository's path (owner/name on GitHub), branch one a push can make,
	// the server's default when empty. It answers repo and branch as the
	// server keeps them, or a *Refusal the person can act on.
	GitTarget func(provider, repo, branch string) (string, string, error)
	// GitRepositories are the repositories userID's own connections, its
	// GitHub App installations and GitLab connection, can push to: what the
	// server offers for a workspace's sync. One that cannot be listed is
	// left out.
	GitRepositories func(ctx context.Context, userID int64) []GitRepository
	// WorkspaceIDResets are the workspace id resets since since, oldest
	// first, which the server logs: an add-on that was not there for one,
	// whose WorkspaceIDReset hook did not run, moves its rows by them. A
	// workspace that an account's move merged into another is one too, whose
	// NewID the add-on may have rows of already.
	WorkspaceIDResets func(ctx context.Context, since time.Time) ([]WorkspaceIDReset, error)
	// AccountIDResets are the account id resets since since, oldest first:
	// an add-on that was not there for one, whose AccountIDReset hook did
	// not run, moves its rows by them, and what it keeps outside the
	// database under an account's id, such as its Files.
	AccountIDResets func(ctx context.Context, since time.Time) ([]AccountIDReset, error)
	// Count counts one of the add-on's Telemetry actions; a name it does
	// not list is counted as unknown.
	Count func(ctx context.Context, c Count)
	// Caller is who makes the change ctx carries: a request to one of the
	// add-on's routes, a call of one of its tools, or a hook's
	// tx.Statement.Context.
	Caller func(ctx context.Context) Caller
	// CreateTask creates a task as the server creates any, and calls store
	// in the transaction that saves it, the task's row written and held:
	// the add-on's rows that name it are saved with it or not at all, and
	// an error from store is CreateTask's, as it is. Its events follow once
	// it commits. The server's refusal is a *Refusal, a workspace the user
	// may not open ErrNotFound.
	CreateTask func(ctx context.Context, t NewTask, store func(tx *gorm.DB, t Task) error) (Task, error)
	// PostTask creates a task as a person does with the REST API's create
	// route, for a route of the add-on's that a person calls to make one: it
	// is offered to the workspace's agent at once when assigned to it and
	// the agent has room, and answered with that route's body, which the
	// add-on's route answers with 201. The server's refusal is a *Refusal,
	// a workspace the user may not open ErrNotFound.
	PostTask func(ctx context.Context, t NewTask) (PostedTask, error)
	// EmptyAccount deletes everything userID's account owns, with its files,
	// and stops its agents, but keeps the account, its sign-in, picture and
	// settings. It cannot be undone, and never runs by itself. Add-ons hear of
	// it by Hooks.AccountEmptied; AccountDeleted does not run.
	//
	// stillDue is required and runs first inside the same transaction: lock the
	// row that says the account is still to be emptied (SELECT FOR UPDATE, or
	// write it), and answer an error if it no longer is. Nothing is deleted
	// then, and the error is returned. It may run again, when a write under way
	// has the transaction retried. So an account opened again is either found
	// open here, or opened once it is already empty.
	//
	// One that fails has deleted nothing, and may be called again, as may one
	// that succeeded. An account deleted or not there is ErrNotFound, and
	// root's a *Refusal.
	EmptyAccount func(ctx context.Context, userID int64, stillDue func(tx *gorm.DB) error) error
	// MoveWorkspace gives a workspace of fromUserID's, and its forks, to the
	// account toUserID, under the same ids: its tasks with their messages and
	// files, its memory, presets and statistics go with it. What it was joined
	// to there stays behind: machines, skills, Pano docs, event triggers and
	// workflow steps, its Slack channel, Git Sync, shared websites and the
	// browsers it notifies. A task an agent was at is not started any more, and
	// its questions are closed. Add-ons hear of it by Hooks.WorkspaceMoved. The
	// server does not ask whether the person may: the add-on does, for both
	// accounts.
	//
	// allowed is required and runs first inside the same transaction: hold the
	// rows that say so, and answer an error if they no longer do. Nothing
	// moves then, and the error is returned.
	//
	// A workspace that is not fromUserID's, or an account that is not there, is
	// ErrNotFound. A fork alone, the supervisor's, one whose agent still runs and
	// one with an open task that waits on another workspace's, or holds one
	// back, are a *Refusal.
	MoveWorkspace func(ctx context.Context, workspaceID, fromUserID, toUserID int64, allowed func(tx *gorm.DB) error) error
	// MoveAccount gives everything of the account m.FromUserID to the account
	// m.ToUserID, under the same ids: every workspace with all in it, archived
	// ones, forks and the supervisor too, its machines, skills, Pano docs,
	// events, workflows, hooks, presets, Git Sync, Slack channels and shared
	// websites. The account it leaves stays, and is empty. Two things of one
	// name are both kept, one under another name; of a GitLab connection, which
	// an account has one of, the other account's stays. What the person chose
	// for themselves is theirs, and stays.
	// Add-ons hear of it by Hooks.AccountMoved, in the same transaction. The
	// server does not ask whether the person may: the add-on does, for both
	// accounts.
	//
	// It answers once nothing keeps the move from going on. In the background
	// the server then stops the account's agents, starts none of its meanwhile,
	// and moves all at once or, when one does not stop, nothing: AccountMoved
	// says which.
	//
	// allowed is required, and runs inside two transactions: first in the one
	// that holds the account, and last in the one that moves it, which may begin
	// again. Hold the rows that say the person may, and answer an error if they
	// no longer do. The second runs after MoveAccount has answered: use the
	// context of tx, as a request's has ended by then.
	//
	// Two workspaces of one name are merged, as m.Merges says.
	//
	// An account that is not there is ErrNotFound. Root's, one that is moving
	// already, one with an import or an export running, and one whose merges are
	// no longer m.Merges are a *Refusal.
	MoveAccount func(ctx context.Context, m AccountMove, allowed func(tx *gorm.DB) error) error
	// AccountMerges are the workspaces that MoveAccount would merge for m now,
	// each before its forks; it changes nothing. Of m it reads the accounts and
	// Apart. It is a *Refusal while another add-on keeps rows on workspaces and
	// has no Hooks.WorkspaceMerged.
	AccountMerges func(ctx context.Context, m AccountMove) ([]WorkspaceMerge, error)
	// AccountMove is how far the latest move from an account is.
	AccountMove func(ctx context.Context, userID int64) (AccountMoveStatus, error)
	// AccountContents counts what EmptyAccount would delete now, changing
	// nothing: rows by table name, and "files". A kind with none is left out,
	// and what add-ons keep is not counted.
	AccountContents func(ctx context.Context, userID int64) (map[string]int64, error)
	// CountFinishedTasks counts userID's finished tasks: completed or
	// rejected, and touched by nobody since before, by a change, a message, a
	// tool call or its plan. Not among them: one a Pano doc links to or
	// shows a file of, itself or in a comment, and one other tasks sit under,
	// its runs or sub-tasks, until those are gone. before must be a day ago or
	// longer.
	CountFinishedTasks func(ctx context.Context, userID int64, before time.Time) (int64, error)
	// DeleteFinishedTasks deletes those tasks, with their messages and files,
	// as the server deletes a task: the add-ons' hooks run and task.deleted
	// follows. It deletes nothing else, and each in a transaction of its own,
	// so nobody waits for more than one. It tries up to most of them, by id
	// from after the id after on, and answers how many it deleted and the last
	// one it tried, to call it with again: 0 at first, and 0 again once there
	// are no more. One it could not delete is passed over, and named in the
	// error beside the others.
	DeleteFinishedTasks func(ctx context.Context, userID int64, before time.Time, after int64, most int) (deleted int, last int64, err error)
	// AgentNames names the agents a change was put down to (Caller's
	// AgentID, Message's), by id, as the server names them: one just
	// registered too, before its row is written. An id it does not know is
	// left out.
	AgentNames func(ctx context.Context, agentIDs []int64) (map[int64]string, error)
	// Emit tells of a change the add-on made as the server tells of its own:
	// to event triggers, hooks and every add-on's Events. e.Type is one of
	// EmittableEventTypes, and Resource, Actor and Origin are named as
	// Events names them; anything else is refused.
	Emit func(ctx context.Context, e Event) error
	// Live tells the user's open pages of a change, on this instance, as
	// the server tells its own; Listening is whether any page of the user's
	// is open, and AnyListening whether any page at all is, so that an
	// add-on finds whom to tell only when someone listens.
	Live         func(userID int64, e LiveEvent)
	Listening    func(userID int64) bool
	AnyListening func() bool
	// LiveTask is the change of a task e stands for, as the owner's open
	// pages are told of it, for an add-on that tells other users' pages
	// too: a zero LiveTask when e is no change of a task's an open page
	// shows, ErrNotFound when the task is gone.
	LiveTask func(ctx context.Context, e Event) (LiveTask, error)
}

// Parts are what an add-on adds to the server. Their zero value adds
// nothing.
type Parts struct {
	// Routes registers routes on the signed-in /api/v1 router. Name each with
	// its scope, as in r.Get(path, h).Name("project:read").
	Routes func(r fiber.Router)
	// PublicRoutes registers routes that need no sign-in, on a router at
	// /api/v1/public/addons/<Name>, for requests from outside that prove who
	// sent them, such as by a signature. The route checks that proof itself,
	// over c.BodyRaw(), before it does anything.
	//
	// Nothing of a session reaches it: the request's cookies are removed, as
	// is an Authorization that holds a bearer, or a credential with no scheme,
	// whatever it says, and Host.PersonID and Host.AccountID are empty. A body
	// over 1 MiB is refused with 413 and an encoded one with 415, and the
	// server's rate limits count the request as any other. Its audit lines name
	// an outside service. With the add-on off, the path is not found. In
	// cluster mode any instance may answer, whichever account the request is
	// about: make a task with Host.CreateTask here, not Host.PostTask, which
	// offers it to the agent from the instance it runs on.
	PublicRoutes func(r fiber.Router)
	// AdminRoutes registers routes for the add-on's pages of the admin pages,
	// on a router at /admin/v1/addons/<Name> that only a signed-in admin
	// reaches. An admin is no account: Host.PersonID is the admin's id there,
	// never one to read an account's rows by, Host.AccountID is empty, and
	// Host.Audit names the admin.
	AdminRoutes func(r fiber.Router)
	// Accounts keeps the server's accounts but root's; without it only root
	// has one. One add-on's alone: the server refuses to start with two.
	Accounts Accounts
	// Authn signs people in; without it only root can, and without Accounts
	// too nobody else has an account to sign in to. One add-on's alone: the
	// server refuses to start with two.
	Authn *Authn
	// Authz decides what a signed-in person may do. One add-on's alone: the
	// server refuses to start with two.
	Authz *Authz
	// ClosedAccounts says which accounts are closed; nil closes none. One
	// add-on's alone: the server refuses to start with two.
	ClosedAccounts *ClosedAccounts
	// News asks people about the emails on what is new in place of the server,
	// or beside it; nil leaves it to their settings, off until turned on. One
	// add-on's alone: the server refuses to start with two.
	News *News
	// Start begins the add-on's background work, until ctx ends. A server that
	// starts in maintenance mode calls it once that is over; see Round for the
	// work itself.
	Start func(ctx context.Context) error
	// Stop waits for that work to finish, within ctx.
	Stop func(ctx context.Context) error
	// Messages hears each message saved on a task, once it is: a reply, an
	// edit, or a card updated in place, which carries only the card.
	Messages func(ctx context.Context, m Message)
	// WorkspaceTools are added to every workspace's MCP server, and
	// WorkspaceGet to its workspace tool's get action.
	WorkspaceTools []Tool
	WorkspaceGet   WorkspaceGet
	// SupervisorTools are added to the account's supervisor server, and
	// SupervisorInstructions is a line of that server's instructions' list
	// of tools.
	SupervisorTools        []Tool
	SupervisorInstructions string
	// Triggers let an event trigger make the add-on's work; nil makes none.
	Triggers *TriggerTarget
	// ReservedSeats are the addresses that hold one of the license's seats
	// at now with no account yet, such as those with an open invitation, so
	// a stranger's sign-up does not take it. Sign-up counts each address
	// once, across add-ons, and none with an account or signing up. While the
	// admin takes no new accounts, only these addresses may sign up: reserve
	// them with no limit on the license too, and none that Host.Seats had no
	// room for.
	ReservedSeats func(ctx context.Context, now time.Time) ([]string, error)
	// ConsentLabels are what the OAuth consent page writes beside an
	// account's workspaces; nil writes none.
	ConsentLabels *ConsentLabels
	// WorkspaceTexts are the missions and self-learning notes a workspace's
	// agent may read in place of the workspace's own, such as those of the
	// team workspaces it is shared into; workspaceID is the workspace whose
	// content it is, a fork's parent. The workspace page shows them all; its
	// agent reads the last in use of each.
	WorkspaceTexts func(ctx context.Context, workspaceID int64) ([]WorkspaceText, error)
	// PanoAccess is the owner of a Pano doc userID may read without owning
	// it, such as one shared with a team userID is in; ErrNotFound when the
	// add-on gives no such access. Both MCP servers' pano tools then read it
	// as that owner, less what only the owner sees: its tasks, the
	// workspaces that wrote it, its comments and its file links.
	PanoAccess func(ctx context.Context, userID, docID int64) (ownerID int64, err error)
	// WorkspaceMemory lets a workspace's agent read other workspaces'
	// memory beside its own, as a team workspace's members read each
	// other's. One add-on's alone: the first registered that gives one.
	WorkspaceMemory *WorkspaceMemory
	// WorkspaceSkills are skills a workspace's agent reaches besides the
	// account's, as a team workspace's are its members'. One add-on's
	// alone: the first registered that gives some.
	WorkspaceSkills *WorkspaceSkills
	// GitSync is what the add-on adds to the server's Git Sync; every
	// add-on's that gives one counts.
	GitSync *GitSync
	// AccountData is the add-on's section of an account's data export, and
	// its part in importing one; every add-on's that gives one counts.
	AccountData *AccountData
	// DataFiles are the kinds of files of the add-on's own that a person
	// exports and imports beside their account's.
	DataFiles []DataFile
	// ExportNotes are said to a person beside the export of their account's
	// data, such as what is not in it and where that is exported; nil says
	// nothing. An error fails the export. See ExportWithout.
	ExportNotes func(ctx context.Context, accountID, personID int64) ([]DataNote, error)
}

// WorkspaceMemory is how a workspace's agent reads other workspaces' memory
// beside its own, through its memory tool and its Git Sync.
type WorkspaceMemory struct {
	// Peers are the workspaces whose memory the agent of userID's workspace
	// reads, its own among them; workspaceID is the workspace whose content
	// it is, a fork's parent. With none, its memory is its own alone. With
	// some, memory.md loads as Index builds it and cannot be saved, and Git
	// Sync pushes each peer's memory with the workspace's.
	Peers func(ctx context.Context, userID, workspaceID int64) ([]MemoryPeer, error)
	// Index is memory.md built from peers; own is the agent's own workspace.
	Index func(peers []MemoryPeer, own int64) string
	// Readable is the peer, by its workspace id, whose memory the agent of
	// userID's workspace may read now as "<workspaceId>/<name>";
	// ErrNotFound when it may not.
	Readable func(ctx context.Context, userID, workspaceID, peerID int64) (MemoryPeer, error)
	// NotPeer refuses a read Readable refuses, and ReadOnly a write to
	// another workspace's memory. IndexBuilt refuses a save of memory.md
	// where Index builds it, given the agent's own index's name,
	// "<workspaceId>/memory.md".
	NotPeer    string
	ReadOnly   string
	IndexBuilt func(own string) string
	// LoadName and SaveName end the help of the memory tool's name field,
	// for load and save; SaveDetails is a sentence save's help adds about
	// memory.md.
	LoadName    string
	SaveName    string
	SaveDetails string
}

// MemoryPeer is a workspace whose memory another workspace's agent reads,
// with its owner.
type MemoryPeer struct {
	WorkspaceID int64
	UserID      int64
	OwnerName   string
}

// WorkspaceText is a mission and self-learning note a workspace's agent may
// read in place of the workspace's own, with where they come from as the
// workspace page names it: a source, such as a team workspace, in a group,
// such as its team.
type WorkspaceText struct {
	GroupID              int64
	GroupName            string
	SourceID             int64
	SourceName           string
	Mission              string
	SelfLearningLoopNote string
	// MissionInUse and SelfLearningLoopNoteInUse are what the agent reads
	// in place of the workspace's own.
	MissionInUse              bool
	SelfLearningLoopNoteInUse bool
}

// ConsentLabels are what the OAuth consent page writes beside each of an
// account's workspaces, such as the teams it is shared with.
type ConsentLabels struct {
	// Labels are the names written beside each workspace of userID that has
	// any, by workspace id. The page shows a name that could mislead as
	// Unnamed, such as "a team".
	Labels  func(ctx context.Context, userID int64) (map[int64][]string, error)
	Unnamed string
	// Find is what the labels name, for the picker's search: with "team" it
	// reads "Find a workspace or team".
	Find string
}

var (
	mu       sync.Mutex
	registry []AddOn
)

// ErrNotLicensed is what Build answers, wrapped with the reason, when the
// server's license does not cover the add-on: the server starts without it
// and logs why, where any other error from Build stops the start.
const ErrNotLicensed err = "not licensed"

// ErrDependencyOff is what Build answers, wrapped with the reason, when an
// add-on it needs is not on in this start: the server starts without it
// and logs why, as for ErrNotLicensed. Its rows wait, and its Hooks still
// run. Check must not refuse that case: it runs at every start, where a
// refusal stops the server.
const ErrDependencyOff err = "an add-on it needs is off"

var (
	namePattern      = regexp.MustCompile(`^[a-z][a-z0-9]{0,30}$`)
	envPattern       = regexp.MustCompile(`^AGENTRQ(_[A-Z0-9]+)+$`)
	telemetryPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
)

// Register adds an add-on to the server. It panics on an add-on that is not
// valid, or whose name or block another has: like a package that registers
// a database driver twice, that is a mistake in the build, not at run time.
func Register(a AddOn) {
	mu.Lock()
	defer mu.Unlock()
	if err := check(a, registry); err != nil {
		panic("addon: " + err.Error())
	}
	registry = append(registry, a)
}

// Registered lists the add-ons, in the order they registered.
func Registered() []AddOn {
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(registry)
}

// Reset empties the registry, for a test.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = nil
}

// Enabled is whether an add-on is on: its block's enabled field.
func Enabled(c Config, a AddOn) (bool, error) {
	var b struct {
		Enabled bool `yaml:"enabled"`
	}
	if err := c.Populate(a.Block, &b); err != nil {
		return false, fmt.Errorf("%s: %w", a.Block, err)
	}
	return b.Enabled, nil
}

// TablePrefix is the prefix every table of the add-on's carries.
func TablePrefix(name string) string { return "addon_" + name + "_" }

// check refuses an add-on that is not valid, or that clashes with one of
// those registered before it.
func check(a AddOn, before []AddOn) error {
	if !namePattern.MatchString(a.Name) {
		return fmt.Errorf("%q is not an add-on name: lower case letters and digits, starting with a letter", a.Name)
	}
	if a.Block == "" {
		return fmt.Errorf("%s names no config block", a.Name)
	}
	if a.Build == nil {
		return fmt.Errorf("%s has no Build", a.Name)
	}
	for _, b := range before {
		if b.Name == a.Name {
			return fmt.Errorf("%s is registered twice", a.Name)
		}
		if b.Block == a.Block {
			return fmt.Errorf("%s and %s both read the %s block", b.Name, a.Name, a.Block)
		}
	}
	def := map[string]any{}
	if a.Defaults != nil {
		// A map, not a bool: enabled may be a placeholder, which the
		// environment fills in; the server checks it at start.
		if err := yaml.Unmarshal(a.Defaults, &def); err != nil {
			return fmt.Errorf("%s's defaults: %w", a.Name, err)
		}
		if def["enabled"] == true {
			return fmt.Errorf("%s's defaults turn it on: an admin does that", a.Name)
		}
	}
	if err := checkEnabledEnv(a, def); err != nil {
		return err
	}
	if err := checkAdopts(a, def); err != nil {
		return err
	}
	if a.LicenseURL != "" {
		u, err := url.Parse(a.LicenseURL)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("%s's license link %q is not an https URL", a.Name, a.LicenseURL)
		}
		if a.License == "" {
			return fmt.Errorf("%s links a license it does not name", a.Name)
		}
	}
	if err := checkLicenseContact(a); err != nil {
		return err
	}
	if err := checkLicenseField(a, def); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, t := range a.Telemetry {
		if !telemetryPattern.MatchString(t.Name) {
			return fmt.Errorf("%s's telemetry action %q is not a name: lower case letters, digits and underscores, starting with a letter", a.Name, t.Name)
		}
		if seen[t.Name] {
			return fmt.Errorf("%s counts %s twice", a.Name, t.Name)
		}
		seen[t.Name] = true
		outcomes := map[string]bool{}
		for _, o := range t.Outcomes {
			if !telemetryPattern.MatchString(o) || outcomes[o] {
				return fmt.Errorf("%s's telemetry action %s has an outcome %q that is not a name, or twice", a.Name, t.Name, o)
			}
			outcomes[o] = true
		}
	}
	prefix := TablePrefix(a.Name)
	cache := &sync.Map{}
	for _, m := range a.Models {
		s, err := schema.Parse(m, cache, schema.NamingStrategy{})
		if err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		if !strings.HasPrefix(s.Table, prefix) || len(s.Table) == len(prefix) {
			return fmt.Errorf("%s's table %s does not start with %s", a.Name, s.Table, prefix)
		}
	}
	_, err := SealedTables(a)
	return err
}

// checkEnabledEnv refuses an EnabledEnv that names no variable of the
// server's, or whose value def, the add-on's Defaults, would store.
func checkEnabledEnv(a AddOn, def map[string]any) error {
	if a.EnabledEnv == "" {
		return nil
	}
	if !envPattern.MatchString(a.EnabledEnv) {
		return fmt.Errorf("%s is turned on by %q, which is not a variable's name: AGENTRQ_ and upper case letters, digits and underscores", a.Name, a.EnabledEnv)
	}
	if on, ok := def["enabled"]; ok && on != false {
		return fmt.Errorf("%s is turned on by %s, so its defaults' enabled must be false, not %v", a.Name, a.EnabledEnv, on)
	}
	return nil
}

// maxLicenseSubject is the longest subject a license contact may suggest.
const maxLicenseSubject = 200

// checkLicenseContact refuses an add-on under a license of its own with no
// one to ask for another, and a contact that would not make a mail link.
func checkLicenseContact(a AddOn) error {
	if a.License == "" {
		if a.LicenseEmail != "" || a.LicenseSubject != "" {
			return fmt.Errorf("%s names a license contact but no license", a.Name)
		}
		return nil
	}
	if a.LicenseEmail == "" {
		return fmt.Errorf("%s names a license but no license email to ask for another", a.Name)
	}
	if addr, err := mail.ParseAddress(a.LicenseEmail); err != nil || addr.Address != a.LicenseEmail || addr.Name != "" ||
		strings.ContainsAny(a.LicenseEmail, "?&") {
		return fmt.Errorf("%s's license email %q is not a bare address", a.Name, a.LicenseEmail)
	}
	if len(a.LicenseSubject) > maxLicenseSubject || strings.ContainsAny(a.LicenseSubject, "\r\n") {
		return fmt.Errorf("%s's license subject is not one line of up to %d bytes", a.Name, maxLicenseSubject)
	}
	return nil
}

// checkLicenseField refuses a LicenseField without its LicensedBy, or the other
// way round, and one that is no text setting of def, the add-on's Defaults.
func checkLicenseField(a AddOn, def map[string]any) error {
	if a.LicenseField == "" {
		if a.LicensedBy != nil {
			return fmt.Errorf("%s says when the server's license covers it but not which setting holds its own key", a.Name)
		}
		return nil
	}
	if a.LicensedBy == nil {
		return fmt.Errorf("%s names the license setting %s but not when the server's license covers it", a.Name, a.LicenseField)
	}
	v, ok := def[a.LicenseField]
	if _, text := v.(string); !ok || !text && v != nil || a.LicenseField == "enabled" {
		return fmt.Errorf("%s names %q for its license key, which is no text setting at the top of its defaults", a.Name, a.LicenseField)
	}
	if !IsSecret(a.LicenseField) {
		return fmt.Errorf("%s names %q for its license key, which the config page and the audit log would show: end it in LicenseKey", a.Name, a.LicenseField)
	}
	return nil
}

// SealedTables are the columns a.Sealed names; an error for one that is not a
// text column of a table of the add-on's with a primary key.
func SealedTables(a AddOn) ([]SealedTable, error) {
	if a.Sealed == nil {
		return nil, nil
	}
	cache := &sync.Map{}
	parse := func(m any) (*schema.Schema, error) { return schema.Parse(m, cache, schema.NamingStrategy{}) }
	tables := map[string]bool{}
	for _, m := range a.Models {
		s, err := parse(m)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		tables[s.Table] = true
	}
	var out []SealedTable
	for _, c := range a.Sealed.Columns {
		s, err := parse(c.Model)
		if err != nil {
			return nil, fmt.Errorf("%s's sealed column %s: %w", a.Name, c.Column, err)
		}
		if !tables[s.Table] {
			return nil, fmt.Errorf("%s's sealed column %s is in %s, which is not one of its Models", a.Name, c.Column, s.Table)
		}
		f := s.FieldsByDBName[c.Column]
		// GORMDataType is the Go field's: a `type:` tag replaces DataType. A
		// serializer calls any field a string, and stores it its own way.
		if f == nil || f.GORMDataType != schema.String || f.Serializer != nil {
			return nil, fmt.Errorf("%s's table %s has no text column %s to hold what is sealed", a.Name, s.Table, c.Column)
		}
		if len(s.PrimaryFieldDBNames) == 0 {
			return nil, fmt.Errorf("%s's table %s holds sealed values and has no primary key", a.Name, s.Table)
		}
		out = append(out, SealedTable{Table: s.Table, Keys: s.PrimaryFieldDBNames, Column: c.Column})
	}
	return out, nil
}

// AccountData is an add-on's section of an account's data export, named
// after the add-on, and how an import brings it back. All three functions are
// required.
type AccountData struct {
	// Version is the shape of what Export answers, from 1. Raise it when a
	// field changes meaning or goes, not when one is added. An import hands
	// over sections of this version and older ones; a newer one is left out.
	Version int
	// Export answers the account's section, as JSON, or nil when there is
	// nothing to export. It never holds a secret, sealed or not, nor what
	// ExportWithout names. An error fails the whole export, so no file is
	// short of a section unnoticed.
	Export func(ctx context.Context, accountID int64) (json.RawMessage, error)
	// Check says what Write would do, and writes nothing. It runs before the
	// person approves the import, on a transaction that is rolled back, and
	// again before anything of a section is written. A *Refusal refuses the
	// whole file, with its Reasons, or its Message when it has none; any other
	// error is the server's failure.
	Check func(tx *gorm.DB, in AccountDataImport) (AccountDataResult, error)
	// Write brings the section in, on tx, the import's transaction, once the
	// server's own rows are written: an error, as Check's, leaves nothing of
	// the whole import. It may run again after a failure.
	Write func(tx *gorm.DB, in AccountDataImport) (AccountDataResult, error)
}

// DataFile is a kind of file an add-on owns, such as all there is of a team: a
// person exports one thing of the add-on's to it, and imports it on another
// server. The server writes, sends, takes, checks and keeps the file, and runs
// the import, all as it does an account's; the add-on says who may, and reads
// and writes its own rows. Every field is required but Store, Drop,
// Exported and Imported.
//
// The file is gzipped JSON:
//
//	{"kind":"team","version":1,"exportedAt":"…","data":{…}}
//
// Its routes, for the signed-in person, are
//
//	GET  /api/v1/data/{kind}/export?of={id}
//	POST /api/v1/data/{kind}/import?of={id}   as POST /api/v1/account/import
//	GET  /api/v1/data/{kind}/import?of={id}   the newest import
//
// where of is the thing's id, as the API writes ids; an import that makes a
// new thing leaves it out.
type DataFile struct {
	// Kind names the file: lower case letters and digits, starting with a
	// letter, and neither another add-on's nor AccountFileKind. It stands in
	// every file and never changes.
	Kind string
	// Version is the shape of data, as AccountData.Version.
	Version int
	// Name is what a person calls such a file, "a team's export", and Where the
	// place it is imported, "in the settings of a team": who brings it anywhere
	// else is told both.
	Name  string
	Where string
	// PerDay is how many exports, and how many imports, of one thing are taken
	// in any 24 hours. Imports that make a new one are counted for the account.
	PerDay int

	// MayExport and MayImport say whether the person may: nil, ErrNotFound for
	// a thing they are not to know of, or a *Refusal. Any other error is the
	// server's failure, not a no. MayImport is asked again before the import is
	// written, which may be minutes after the person approved it.
	MayExport func(ctx context.Context, q DataFileQuery) error
	MayImport func(ctx context.Context, q DataFileQuery) error
	// Export writes the file's data to w, a portion at a time: read a page of
	// rows, write it, and keep nothing of it. No secret goes into it, sealed or
	// not. An error fails the export, and nobody gets part of a file. What it
	// answers are notes for the person beside the file, such as what is
	// missing from it. It leaves out what ExportWithout names.
	Export func(ctx context.Context, q DataFileQuery, w DataFileWriter) ([]DataNote, error)
	// Exported is told how each export ended, for the add-on's audit lines;
	// nil when it keeps none.
	Exported func(ctx context.Context, q DataFileQuery, r DataFileExported)

	// Check and Write are as AccountData's: Check says what Write would do and
	// writes nothing, before the person approves and again before the import is
	// written; Write brings it in on tx. The import is refused when what Check
	// answers then is not what the person was shown.
	Check func(tx *gorm.DB, in DataFileImport) (DataFileResult, error)
	Write func(tx *gorm.DB, in DataFileImport) (DataFileResult, error)
	// Store puts the files of the import into the server's store before its
	// transaction, which everybody else waits for, each time under new keys, and
	// Drop deletes them once this run did not write them: both, or neither. What
	// Store answers is Stored of Check and Write from then on, and Drop gets it
	// even when Store failed half way. Neither runs before the person approved,
	// and Store runs again for an import that is tried again, though that may be
	// in already. A server that ends in between leaves the files behind, and a
	// failed commit, which may yet count, too.
	Store func(ctx context.Context, in DataFileImport) (stored any, err error)
	Drop  func(ctx context.Context, q DataFileQuery, stored any)
	// Imported is told how each approved import ended, once and after its
	// commit, for the add-on's audit lines. An import a server ended right after
	// is told to nobody.
	Imported func(ctx context.Context, q DataFileQuery, r DataFileImported)
}
