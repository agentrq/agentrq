// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/access"
	"github.com/agentrq/agentrq/backend/internal/controller/addonevent"
	"github.com/agentrq/agentrq/backend/internal/controller/addonread"
	"github.com/agentrq/agentrq/backend/internal/controller/closedaccounts"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	"github.com/agentrq/agentrq/backend/internal/controller/telemetry"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelmapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/egress"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
)

const errNotSealed err = "not a sealed secret"

// addOnRepo is what an add-on's host reads.
type addOnRepo interface {
	SystemGetUser(ctx context.Context, id int64) (model.User, error)
	SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error)
	SystemGetTask(ctx context.Context, id int64) (model.Task, error)
	SystemGetMessage(ctx context.Context, id int64) (model.Message, error)
	GetPanoDoc(ctx context.Context, userID, id int64, now time.Time) (model.PanoDoc, error)
	PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error)
	GetSession(ctx context.Context, id, userID int64) (model.Session, error)
	SystemListUsers(ctx context.Context, ids []int64) ([]model.User, error)
	FindUserByEmailFold(ctx context.Context, email string) (model.User, error)
	CountUsers(ctx context.Context) (int64, error)
	ListMessages(ctx context.Context, taskID int64) ([]model.Message, error)
	CountOpenBlockers(ctx context.Context, taskIDs []int64) (map[int64]int, error)
	ListWorkspaceIDResets(ctx context.Context, since time.Time) ([]model.WorkspaceIDReset, error)
	ListAccountIDResets(ctx context.Context, since time.Time) ([]model.AccountIDReset, error)
}

// addOnPubSub is the event bus an add-on's host reads and counts on.
type addOnPubSub interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
	Subscribe(ctx context.Context, req pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error)
	Unsubscribe(ctx context.Context, req pubsub.UnsubscribeRequest) error
}

// addOnServices are the server's services each add-on's host is made of.
// Its methods take a pointer: three fields are set after the add-ons are built,
// and a copy would read them while an add-on already runs.
type addOnServices struct {
	cfg Config
	// deployment is where the server is served.
	deployment hosts.Deployment
	db         func(context.Context) *gorm.DB
	nextID     func() int64
	// workspaces is the controller, read only once a host's function runs:
	// it is made after the add-ons, from their parts.
	workspaces crud.Controller
	// bus tells the users' open pages of a change.
	bus    addOnBus
	repo   addOnRepo
	pubsub addOnPubSub
	// mailer sends email; nil when the server sends none.
	mailer smtp.Service
	// baseURL is the app's own address: a link to it is an email's button.
	baseURL string
	// names names the agents changes are put down to.
	names addOnAgentNames
	// news is who refused the admin's news.
	news addOnNewsRepo
	// accounts is where the accounts are kept.
	accounts func() addon.Accounts
	// storageDir holds each add-on's DataDir.
	storageDir string
	// tokenKey seals what the add-ons store; otherKey only opens it.
	tokenKey, otherKey string
	// offer offers a task a person made to its agent: the REST handler,
	// set once it is built.
	offer handlerapi.TaskOfferer
	// authn is the server's own check of a session, and sessions starts and
	// ends them: the REST handler, set once it is built.
	authn    auth.Authenticator
	sessions handlerapi.AddOnSignIn
	// authz is what a signed-in person may do, set once the add-ons are
	// built; nil, everything.
	authz *authz.Checker
	// closed are the closed accounts, set once the add-ons are built; nil,
	// none.
	closed *closedaccounts.Accounts
	// numbers ends an account's launched agents' tokens.
	numbers *access.Numbers
}

// addOnDataDir is the storage dir's folder that holds each add-on's own.
const addOnDataDir = "addons"

func connections(renew []addon.Connection) []base.Connection {
	seen := make([]base.Connection, len(renew))
	for i, c := range renew {
		seen[i] = base.Connection(c)
	}
	return seen
}

// host is what an add-on is built from: the server's services, and the
// checks its own routes make.
func (s *addOnServices) host(a addon.AddOn) (addon.Host, error) {
	dir := filepath.Join(s.storageDir, addOnDataDir, a.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return addon.Host{}, err
	}
	files, err := s.files(a)
	if err != nil {
		return addon.Host{}, err
	}
	reads := s.taskReads()
	return addon.Host{
		Config: s.cfg.ConfigSvc, DB: s.db, NextID: s.nextID,
		ClosedAccountsChanged: func(ctx context.Context) error { return s.closed.Changed(ctx) },
		MemberRemoved: func(ctx context.Context, m addon.MemberLeft) error {
			ctx, done := addon.WithAfterCommit(ctx)
			err := s.db(ctx).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				paused, err := base.PauseTasksOf(tx, m.AccountID, m.PersonID, time.Now())
				addon.AfterCommit(tx, func(ctx context.Context) { s.tellPaused(ctx, paused) })
				return err
			})
			done(err)
			// They are out already: the tokens end whatever became of the pausing,
			// also when that took all the time ctx had.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if m.Renew == nil {
				return errors.Join(err, s.numbers.Raise(ctx, m.AccountID, m.Ask...))
			}
			return errors.Join(err, s.numbers.RaiseSeen(ctx, m.AccountID, m.Ask, connections(*m.Renew)))
		},
		MemberRemovedIn: func(tx *gorm.DB, m addon.MemberLeft) error {
			paused, err := base.PauseTasksOf(tx, m.AccountID, m.PersonID, time.Now())
			if err != nil {
				return err
			}
			err = s.numbers.RaiseIn(tx.Statement.Context, m.AccountID, func(heardSince, calmSince time.Time) (int64, error) {
				if m.Renew == nil {
					return base.RaiseAgentTokenNumberIn(tx, m.AccountID, heardSince, calmSince, m.Ask)
				}
				return base.RaiseAgentTokenNumberSeenIn(tx, m.AccountID, heardSince, calmSince, m.Ask, connections(*m.Renew))
			})
			if err != nil {
				return err
			}
			// Read as soon as the change commits. With nothing to wait for,
			// AfterCommit runs at once, inside tx: left to the next read then.
			queued := false
			addon.AfterCommit(tx, func(ctx context.Context) {
				if queued {
					_, _ = s.numbers.Read(ctx, monoflake.ID(m.AccountID).String())
					s.tellPaused(ctx, paused)
				}
			})
			queued = true
			return nil
		},
		MemberAdded: base.MemberAdded,
		CountWorkToPause: func(ctx context.Context, accountID, personID int64) (int64, error) {
			return base.CountTasksToPause(s.db(ctx), accountID, personID)
		},
		CountPausedWork: func(ctx context.Context, accountID int64) (int64, error) {
			tasks, taskErr := s.workspaces.CountPausedTasks(ctx, accountID)
			automations, err := s.workspaces.CountPausedAutomations(ctx, accountID)
			return tasks + automations, errors.Join(taskErr, err)
		},
		Origin:         s.deployment.AppURL(),
		Origins:        s.deployment.AppOrigins(),
		Domain:         s.deployment.LicenseDomain(),
		LicenseNames:   licenseNamesOf(s.cfg.LicenseSvc),
		LicenseKey:     licenseKey(s.cfg.LicenseSvc),
		LicenseEdition: licenseEdition(s.cfg.LicenseSvc),
		PersonID:       signedin.PersonID,
		AccountID:      signedin.AccountID,
		Identity:       signedInIdentity,
		Authorize:      access.HostAuthorize(func() *authz.Checker { return s.authz }, func() access.Accounts { return s.workspaces }),
		SignIn:         s.signIn(),
		CanOpenWorkspace: func(ctx context.Context, userID string, workspaceID int64) error {
			return workspaceOpener(s.workspaces)(ctx, userID, workspaceID)
		},
		PostTask:     s.PostTask,
		Request:      handlerapi.RequestContext,
		Audit:        handlerapi.AuditOK,
		AuditRefused: handlerapi.AuditRefused,
		SendFile: func(c fiber.Ctx, f addon.File) error {
			return handlerapi.SendFile(c, f.MimeType, f.Filename, f.Data)
		},
		Events:      s.events,
		Snapshot:    s.snapshot,
		Workspace:   s.workspace,
		Tasks:       reads.Tasks,
		Task:        reads.Task,
		TaskPlan:    reads.TaskPlan,
		Attachment:  reads.Attachment,
		TaskStats:   reads.TaskStats,
		Memories:    reads.Memories,
		Memory:      reads.Memory,
		PanoDoc:     reads.PanoDoc,
		PanoFile:    reads.PanoFile,
		Email:       s.email,
		Mail:        s.mail,
		MailOn:      func() bool { return s.mailer != nil },
		SendMail:    s.sendMail,
		MailPage:    func(m addon.Mail) string { return mailhtml.InPage(s.mailHTML(m)) },
		MailText:    mailing.FillIn,
		NewsRefused: func(ctx context.Context) ([]int64, error) { return s.news.ListRefused(ctx) },
		RefuseNews:  s.refuseNews,
		Users:       reads.Users,
		UserByEmail: reads.UserByEmail,
		LockUser: func(tx *gorm.DB, userID int64) error {
			return s.accounts().Lock(tx, userID)
		},
		LockAccounts: accounts.Hold,
		Hooks:        base.Hooks(),
		Seats:        reads.Seats,
		Seal:         s.seal,
		Open:         s.open,
		HTTPClient: func(o addon.HTTPOptions) *http.Client {
			return egress.GuardedClient(o.Timeout, o.AllowPrivateNetworks)
		},
		DataDir:           dir,
		Files:             files,
		Skills:            crud.AddOnSkillRules(),
		ImportSkills:      crud.AddOnSkillImport(func() crud.AddOnSkillImporter { return s.workspaces }),
		EmptyAccount:      crud.AddOnEmptyAccount(func() crud.AccountDeletionController { return s.workspaces }, a.Name),
		MoveWorkspace:     crud.AddOnMoveWorkspace(func() crud.WorkspaceController { return s.workspaces }, a.Name),
		MoveAccount:       crud.AddOnMoveAccount(func() crud.AccountMoveController { return s.workspaces }, a.Name),
		AccountMerges:     crud.AddOnAccountMerges(func() crud.AccountMoveController { return s.workspaces }),
		AccountMove:       crud.AddOnAccountMove(func() crud.AccountMoveController { return s.workspaces }),
		AccountContents:   crud.AddOnAccountContents(func() crud.AccountDeletionController { return s.workspaces }),
		AccountSkills:     crud.AddOnAccountSkills(func() crud.AddOnAccountSkiller { return s.workspaces }, s.nextID),
		WorkspaceIDResets: s.workspaceIDResets,
		AccountIDResets:   s.accountIDResets,
		GitSyncChanged: func(ctx context.Context, userID int64) {
			if s.workspaces != nil {
				s.workspaces.GitSyncChanged(ctx, userID)
			}
		},
		GitTarget:       crud.AddOnGitTarget,
		GitRepositories: crud.AddOnGitRepositories(func() crud.AddOnGitRepositoryLister { return s.workspaces }),
		Count:           func(ctx context.Context, c addon.Count) { s.count(ctx, a.Name, c) },
		Caller:          modelmapper.AddOnCaller,
		CreateTask: func(ctx context.Context, t addon.NewTask, store func(tx *gorm.DB, t addon.Task) error) (addon.Task, error) {
			return createAddOnTask(ctx, s.workspaces, t, store)
		},
		CountFinishedTasks: func(ctx context.Context, userID int64, before time.Time) (int64, error) {
			return s.workspaces.CountFinishedTasks(ctx, entity.FinishedTasksRequest{UserID: userID, Before: before})
		},
		DeleteFinishedTasks: func(ctx context.Context, userID int64, before time.Time, after int64, most int) (int, int64, error) {
			rs, err := s.workspaces.DeleteFinishedTasks(ctx, entity.FinishedTasksRequest{UserID: userID, Before: before, After: after, Most: most})
			return rs.Deleted, rs.Last, err
		},
		AgentNames:   s.agentNames,
		Emit:         s.Emit,
		Live:         s.live,
		Listening:    s.listening,
		AnyListening: s.anyListening,
		LiveTask:     s.liveTask,
	}, nil
}

// addOnAgentNames names agents, those not yet written included.
type addOnAgentNames interface {
	Names(ctx context.Context, agentIDs, modelIDs []int64) (map[int64]string, map[int64]string, error)
}

// agentNames is the agents' names, by id.
func (s *addOnServices) agentNames(ctx context.Context, agentIDs []int64) (map[int64]string, error) {
	names, _, err := s.names.Names(ctx, agentIDs, nil)
	return names, err
}

// tellPaused has open pages, and whoever else follows tasks, hear that these
// are paused.
func (s *addOnServices) tellPaused(ctx context.Context, paused []model.Task) {
	for _, t := range paused {
		crud.EmitEvent(ctx, s.pubsub, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: t.WorkspaceID, UserID: t.UserID,
			ResourceType: entity.ResourceTask, ResourceID: t.ID, Actor: entity.ActorHuman, StatusChanged: true})
	}
}

// addOnBus is the bus the users' open pages follow.
type addOnBus interface {
	Publish(workspaceID int64, userID string, evt eventbus.Event)
	Listening(userID string) bool
	AnyListening() bool
}

// live tells the user's open pages of an add-on's change, on their account
// stream.
func (s *addOnServices) live(userID int64, e addon.LiveEvent) {
	scope := ""
	if e.Scope != 0 {
		scope = monoflake.ID(e.Scope).String()
	}
	s.bus.Publish(0, monoflake.ID(userID).String(), eventbus.Event{Type: e.Type, Scope: scope, Payload: e.Payload})
}

// listening is whether any page of the user's is open: in cluster mode, on
// another instance too, where live reaches it through the proxy.
func (s *addOnServices) listening(userID int64) bool {
	return s.bus.Listening(monoflake.ID(userID).String())
}

// anyListening is whether any page at all is open: in cluster mode, on
// another instance too.
func (s *addOnServices) anyListening() bool { return s.bus.AnyListening() }

// addOnTaskCreator creates a task as the server creates any.
type addOnTaskCreator interface {
	CreateTaskStoring(ctx context.Context, req entity.CreateTaskRequest, store crud.TaskStore) (*entity.CreateTaskResponse, error)
}

// createAddOnTask creates an add-on's task as the new task form does, or
// as an agent does when an agent makes the change, store saving the
// add-on's rows with it.
func createAddOnTask(ctx context.Context, tasks addOnTaskCreator, t addon.NewTask, store func(tx *gorm.DB, t addon.Task) error) (addon.Task, error) {
	var saved crud.TaskStore
	var storeErr error
	if store != nil {
		saved = func(tx *gorm.DB, m model.Task) error {
			storeErr = store(tx, modelmapper.FromTaskModelToAddOnTask(m))
			return storeErr
		}
	}
	res, err := tasks.CreateTaskStoring(ctx, modelmapper.FromAddOnNewTaskToCreateTaskRequest(ctx, t), saved)
	if storeErr != nil && errors.Is(err, storeErr) {
		return addon.Task{}, err
	}
	if err != nil {
		return addon.Task{}, addOnError(err)
	}
	return addon.Task{ID: res.Task.ID, UserID: res.Task.UserID, WorkspaceID: res.Task.WorkspaceID, Title: res.Task.Title,
		Status: res.Task.Status, CreatedAt: res.Task.CreatedAt, UpdatedAt: res.Task.UpdatedAt}, nil
}

// PostTask is addon.Host.PostTask: a task made as the REST API's create
// route makes a person's, offered to its agent by the handler once it is
// built, and answered with that route's body.
func (s *addOnServices) PostTask(ctx context.Context, t addon.NewTask) (addon.PostedTask, error) {
	rs, err := s.workspaces.CreateTaskStoring(ctx, modelmapper.FromAddOnNewTaskToCreateTaskRequest(ctx, t), nil)
	if err != nil {
		return addon.PostedTask{}, addOnError(err)
	}
	if s.offer != nil {
		s.offer.OfferTask(ctx, monoflake.ID(t.UserID).String(), rs.Task)
	}
	return addon.PostedTask{ID: rs.Task.ID, Body: mapper.FromCreateTaskResponseEntityToHTTPResponse(rs)}, nil
}

// taskReads are the host's task reads, over the controller as it is when
// one runs: it is made after the hosts. Team mode reads through them too.
func (s *addOnServices) taskReads() addonread.Reads {
	return addonread.New(func() addonread.Owner { return s.workspaces }, s.repo, s.cfg.LicenseSvc, s.cfg.Account.SignUpsOff)
}

// addOnError is a server's error as an add-on reads it: not found as
// addon.ErrNotFound, a refusal the REST API words for a person as an
// *addon.Refusal with its status and message, any other as it is.
func addOnError(err error) error { return addonread.Error(err) }

// workspaceOpener checks access to a workspace as the server's own routes
// do: the account owns it. A fork is its forker's own workspace.
func workspaceOpener(workspaces crud.Controller) func(context.Context, string, int64) error {
	return func(ctx context.Context, accountID string, workspaceID int64) error {
		_, err := workspaces.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: accountID})
		return err
	}
}

// addOnEventBuffer is how many events wait for an add-on to read them. The
// reader of the bus never queries, so the bus drops an event, after its
// timeout, only while this is full.
const addOnEventBuffer = 1024

// events reads the bus into a buffer, and the buffer, once each event is
// named and its workspace known, into the add-on's channel.
func (s *addOnServices) events(ctx context.Context) (<-chan addon.Event, error) {
	res, err := s.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return nil, err
	}
	buf := make(chan entity.CRUDEvent, addOnEventBuffer)
	out := make(chan addon.Event)
	go func() {
		defer close(buf)
		defer func() {
			_ = s.pubsub.Unsubscribe(context.Background(), pubsub.UnsubscribeRequest{PubSubID: entity.PubSubTopicCRUD, ID: res.ID})
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-res.Events:
				if !ok {
					return
				}
				// Most events are no add-on's: drop those before queueing.
				if ev, ok := msg.(entity.CRUDEvent); ok && addOnEventType(ev) != "" {
					select {
					case buf <- ev:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	go func() {
		defer res.Done()
		defer close(out)
		for ev := range buf {
			e, ok := s.readEvent(ctx, ev)
			if !ok {
				continue
			}
			select {
			case out <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// readEvent is toAddOnEvent, false when the event cannot be read.
func (s *addOnServices) readEvent(ctx context.Context, ev entity.CRUDEvent) (e addon.Event, ok bool) {
	defer recovery.Log("[addon] reading an event")
	e, err := s.toAddOnEvent(ctx, ev)
	if err != nil {
		zlog.Error().Err(err).Str("action", ev.Action.String()).Msg("[addon] failed to read an event's workspace")
		return e, false
	}
	return e, true
}

// toAddOnEvent is a bus event as an add-on reads it. A person's Pano edit
// names no workspace: it is given the doc's.
func (s *addOnServices) toAddOnEvent(ctx context.Context, ev entity.CRUDEvent) (addon.Event, error) {
	wsID := ev.WorkspaceID
	if wsID == 0 && ev.ResourceType == entity.ResourcePano {
		id, err := noticerepo.Read(noticerepo.Event(ctx), func() (int64, error) { return s.repo.PanoDocWorkspace(ctx, ev.UserID, ev.ResourceID) })
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return addon.Event{}, err
		}
		wsID = id
	}
	e := addon.Event{
		Type: addOnEventType(ev), WorkspaceID: wsID, UserID: ev.UserID,
		ResourceID: ev.ResourceID, Actor: addonevent.ActorName(ev.Actor), Origin: ev.Origin.String(),
	}
	if ev.ResourceType != 0 {
		e.Resource = ev.ResourceType.String()
	}
	return e, nil
}

// actorOf is the actor an add-on names.
func actorOf(name string) entity.Actor {
	switch name {
	case "human":
		return entity.ActorHuman
	case "agent":
		return entity.ActorAgent
	case "extension":
		return entity.ActorExtension
	case "hook":
		return entity.ActorHook
	}
	return 0
}

// snapshot reads the resource an event is about, as the REST API returns
// it; an empty key when it names none, or it is gone.
func (s *addOnServices) snapshot(ctx context.Context, e addon.Event) (string, any, error) {
	key, v, err := s.readSnapshot(ctx, e)
	if errors.Is(err, entity.ErrNotFound) {
		// Gone by now, as a deleted task is: the event names its id.
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return key, v, nil
}

func (s *addOnServices) readSnapshot(ctx context.Context, e addon.Event) (string, any, error) {
	if e.ResourceID == 0 {
		return "", nil, nil
	}
	switch e.Resource {
	case entity.ResourceTask.String():
		t, err := s.repo.SystemGetTask(ctx, e.ResourceID)
		if err != nil {
			return "", nil, err
		}
		return "task", mapper.FromTaskEntityToSnapshotView(modelmapper.FromTaskModelToTaskEntity(t)), nil
	case entity.ResourceMessage.String():
		m, err := s.repo.SystemGetMessage(ctx, e.ResourceID)
		if err != nil {
			return "", nil, err
		}
		return "message", mapper.FromMessageEntityToSnapshotView(modelmapper.FromMessageModelToMessageEntity(m)), nil
	case entity.ResourceWorkspace.String():
		w, err := s.repo.SystemGetWorkspace(ctx, e.ResourceID)
		if err != nil {
			return "", nil, err
		}
		if w.UserID == 0 {
			return "", nil, entity.ErrNotFound // deleted
		}
		return "workspace", mapper.FromWorkspaceEntityToSnapshotView(modelmapper.FromWorkspaceModelToWorkspaceEntity(w)), nil
	case entity.ResourcePano.String():
		d, err := s.repo.GetPanoDoc(ctx, e.UserID, e.ResourceID, time.Now())
		if err != nil {
			return "", nil, err
		}
		return "panoDoc", mapper.FromPanoDocEntityToSnapshotView(crud.FromPanoDocModelToPanoDocEntity(d)), nil
	case entity.ResourceSession.String():
		sess, err := s.repo.GetSession(ctx, e.ResourceID, e.UserID)
		if err != nil {
			return "", nil, err
		}
		return "session", crud.FromSessionModelToSessionViewEntity(sess), nil
	}
	return "", nil, nil
}

// workspace reads a workspace, whoever owns it.
func (s *addOnServices) workspace(ctx context.Context, id int64) (addon.Workspace, error) {
	w, err := s.repo.SystemGetWorkspace(ctx, id)
	if errors.Is(err, entity.ErrNotFound) || err == nil && w.UserID == 0 {
		return addon.Workspace{}, addon.ErrNotFound
	}
	if err != nil {
		return addon.Workspace{}, err
	}
	return addon.Workspace{ID: w.ID, UserID: w.UserID, Name: w.Name, ForkOfID: w.ForkOfID}, nil
}

// email sends an account a plain text email, when the server sends email
// and the account has an address.
func (s *addOnServices) email(ctx context.Context, userID int64, subject, body string) error {
	if s.mailer == nil {
		return nil
	}
	u, err := s.repo.SystemGetUser(ctx, userID)
	// An account the server does not keep has no address.
	if errors.Is(err, base.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if u.Email == "" {
		return nil
	}
	return s.mailer.Send(ctx, smtp.SendRequest{To: []string{u.Email}, Subject: subject, Body: body})
}

// mail sends a plain text email to any address; addon.ErrMailOff when the
// server sends none.
func (s *addOnServices) mail(ctx context.Context, to, subject, body string) error {
	if s.mailer == nil {
		return addon.ErrMailOff
	}
	return s.mailer.Send(ctx, smtp.SendRequest{To: []string{to}, Subject: subject, Body: body})
}

// sendMail sends m; addon.ErrMailOff when the server sends no email.
func (s *addOnServices) sendMail(ctx context.Context, m addon.Mail) error {
	if s.mailer == nil {
		return addon.ErrMailOff
	}
	text := m.Body
	if footer := mailFooter(m); len(footer) > 0 {
		text = strings.TrimRight(text, "\r\n") + "\n\n-- \n"
		for _, span := range footer {
			text += strings.TrimSpace(span.Text)
			if span.Href != "" {
				text += ": " + span.Href
			}
			text += "\n"
		}
	}
	err := s.mailer.Send(ctx, smtp.SendRequest{
		To: []string{m.To}, Subject: m.Subject, Body: text, HTML: s.mailHTML(m), DeliverTo: m.DeliverTo, ReplyTo: m.ReplyTo, Unsubscribe: m.Unsubscribe,
	})
	if err != nil && smtp.OutcomeOf(err) == smtp.Unclear {
		return fmt.Errorf("%w: %w", addon.ErrMailUnclear, err)
	}
	return err
}

func (s *addOnServices) mailHTML(m addon.Mail) string {
	return mailhtml.OfText(m.Subject, m.Body, s.baseURL, mailFooter(m)...)
}

// mailFooter is m's footer, its words and then its link; none for neither.
func mailFooter(m addon.Mail) mailhtml.Line {
	var out mailhtml.Line
	if m.Footer != "" {
		out = append(out, mailhtml.Span{Text: m.Footer + " "})
	}
	if m.Unsubscribe != "" {
		out = append(out, mailhtml.Span{Text: "Unsubscribe", Href: m.Unsubscribe})
	}
	return out
}

// seal encrypts a secret with the server's key, its nonce in front.
func (s *addOnServices) seal(plain string) (string, error) {
	sealed, nonce, err := s.keys().Encrypt(plain)
	if err != nil {
		return "", err
	}
	return nonce + ":" + sealed, nil
}

// open decrypts what seal sealed.
func (s *addOnServices) open(stored string) (string, error) {
	nonce, sealed, ok := strings.Cut(stored, ":")
	if !ok {
		return "", errNotSealed
	}
	return s.keys().Decrypt(sealed, nonce)
}

func (s *addOnServices) keys() security.Keys {
	return security.Keys{Current: s.tokenKey, Other: s.otherKey}
}

// count counts an add-on's action as the server's addon action, under its
// label.
func (s *addOnServices) count(ctx context.Context, name string, c addon.Count) {
	origin := entity.GetOrigin(ctx)
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	label := name + "." + c.Action
	if c.Outcome != "" {
		label += "." + c.Outcome
	}
	_, _ = s.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionAddOn, SubAction: label, UserID: c.UserID, WorkspaceID: c.WorkspaceID,
		ResourceType: entity.ResourceAddOn, Actor: actorOf(c.Actor), Origin: origin, NotStored: c.NotStored,
	}})
}

// addOnTelemetry are the add-ons' telemetry actions, under their labels:
// every linked add-on's, on or off, so the stored names keep their ids.
func addOnTelemetry() []telemetry.AddOnAction {
	var out []telemetry.AddOnAction
	for _, a := range addon.Registered() {
		for _, t := range a.Telemetry {
			out = append(out, telemetry.AddOnAction{Label: a.Name + "." + t.Name, NotStored: t.NotStored, Outcomes: t.Outcomes})
		}
	}
	return out
}

// licenseKey is the server's license key as its admin saved it; none
// without a license.
func licenseKey(l license.Service) string {
	if l == nil {
		return ""
	}
	return l.Key(context.Background())
}

// licenseNamesOf are the names l checks a key against; none without a
// license.
func licenseNamesOf(l license.Service) []string {
	if l == nil {
		return nil
	}
	return l.Names(context.Background())
}

// licenseEdition is the edition the admin chose; none without a license.
func licenseEdition(l license.Service) string {
	if l == nil {
		return ""
	}
	return string(l.State(context.Background()).Edition)
}

// workspaceIDResets is Host.WorkspaceIDResets.
func (s *addOnServices) workspaceIDResets(ctx context.Context, since time.Time) ([]addon.WorkspaceIDReset, error) {
	rows, err := s.repo.ListWorkspaceIDResets(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]addon.WorkspaceIDReset, len(rows))
	for i, r := range rows {
		out[i] = addon.WorkspaceIDReset{OldID: r.OldID, NewID: r.NewID, UserID: r.UserID, At: r.ResetAt}
	}
	return out, nil
}

// accountIDResets is Host.AccountIDResets.
func (s *addOnServices) accountIDResets(ctx context.Context, since time.Time) ([]addon.AccountIDReset, error) {
	rows, err := s.repo.ListAccountIDResets(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]addon.AccountIDReset, len(rows))
	for i, r := range rows {
		out[i] = modelmapper.FromAccountIDResetModelToAddOnAccountIDReset(r)
	}
	return out, nil
}

// liveTask is Host.LiveTask: e's change of a task as the owner's open pages
// are told of it, which the server's own stream sends them.
func (s *addOnServices) liveTask(ctx context.Context, e addon.Event) (addon.LiveTask, error) {
	action, ok := addOnEventAction(e.Type)
	res, known := addonevent.ResourceNamed(e.Resource)
	if !ok || !known {
		return addon.LiveTask{}, nil
	}
	var agents livestream.LastTaskAgents
	if s.workspaces != nil {
		agents = s.workspaces
	}
	evt, ws, err := livestream.TaskEvent(ctx, s.repo, agents, entity.CRUDEvent{
		Action: action, WorkspaceID: e.WorkspaceID, UserID: e.UserID, ResourceType: res, ResourceID: e.ResourceID,
	})
	if errors.Is(err, base.ErrNotFound) || errors.Is(err, entity.ErrNotFound) {
		return addon.LiveTask{}, addon.ErrNotFound
	}
	if err != nil || evt.Type == "" {
		return addon.LiveTask{}, err
	}
	payload, err := json.Marshal(evt.Payload)
	if err != nil {
		return addon.LiveTask{}, err
	}
	return addon.LiveTask{Type: evt.Type, WorkspaceID: ws, Payload: payload}, nil
}
