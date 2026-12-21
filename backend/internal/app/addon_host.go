// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"cmp"
	"context"
	"errors"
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
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/telemetry"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelmapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/egress"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/security"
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
}

// addOnPubSub is the event bus an add-on's host reads and counts on.
type addOnPubSub interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
	Subscribe(ctx context.Context, req pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error)
	Unsubscribe(ctx context.Context, req pubsub.UnsubscribeRequest) error
}

// addOnServices are the server's services each add-on's host is made of.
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
	// names names the agents changes are put down to.
	names addOnAgentNames
	// storageDir holds each add-on's DataDir.
	storageDir string
	// tokenKey seals what the add-ons store.
	tokenKey string
}

// addOnDataDir is the storage dir's folder that holds each add-on's own.
const addOnDataDir = "addons"

// host is what an add-on is built from: the server's services, and the
// checks its own routes make.
func (s *addOnServices) host(a addon.AddOn) (addon.Host, error) {
	dir := filepath.Join(s.storageDir, addOnDataDir, a.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return addon.Host{}, err
	}
	return addon.Host{
		Config: s.cfg.ConfigSvc, DB: s.db, NextID: s.nextID,
		Origin:         s.deployment.AppURL(),
		Origins:        s.deployment.AppOrigins(),
		Domain:         s.deployment.LicenseDomain(),
		LicenseNames:   licenseNamesOf(s.cfg.LicenseSvc),
		LicenseKey:     licenseKey(s.cfg.LicenseSvc),
		LicenseEdition: licenseEdition(s.cfg.LicenseSvc),
		UserID:         signedInUserID,
		CanOpenWorkspace: func(ctx context.Context, userID string, workspaceID int64) error {
			return workspaceOpener(s.workspaces)(ctx, userID, workspaceID)
		},
		Events:    s.events,
		Snapshot:  s.snapshot,
		Workspace: s.workspace,
		Email:     s.email,
		Seal:      s.seal,
		Open:      s.open,
		HTTPClient: func(o addon.HTTPOptions) *http.Client {
			return egress.GuardedClient(o.Timeout, o.AllowPrivateNetworks)
		},
		DataDir: dir,
		Count:   func(ctx context.Context, c addon.Count) { s.count(ctx, a.Name, c) },
		Caller:  modelmapper.AddOnCaller,
		CreateTask: func(ctx context.Context, t addon.NewTask, store func(tx *gorm.DB, t addon.Task) error) (addon.Task, error) {
			return createAddOnTask(ctx, s.workspaces, t, store)
		},
		CheckAccountImport: func(ctx context.Context, userID int64, file []byte) (addon.AccountImport, error) {
			return importAccount(ctx, userID, file, s.workspaces.CheckAccountImport)
		},
		ImportAccount: func(ctx context.Context, userID int64, key string, file []byte) (addon.AccountImport, error) {
			return importAccount(ctx, userID, file, func(ctx context.Context, userID int64, f *entity.AccountExport) (entity.AccountImported, error) {
				return s.workspaces.ImportAccountData(ctx, userID, key, f)
			})
		},
		AgentNames:   s.agentNames,
		Live:         s.live,
		Listening:    s.listening,
		AnyListening: s.anyListening,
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

// addOnBus is the bus the users' open pages follow.
type addOnBus interface {
	Publish(workspaceID int64, userID string, evt eventbus.Event)
	Listening(userID string) bool
	AnyListening() bool
}

// live tells the user's open pages of an add-on's change, on their account
// stream.
func (s *addOnServices) live(userID int64, e addon.LiveEvent) {
	team := ""
	if e.TeamID != 0 {
		team = monoflake.ID(e.TeamID).String()
	}
	s.bus.Publish(0, monoflake.ID(userID).String(), eventbus.Event{Type: e.Type, TeamID: team, Payload: e.Payload})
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
	createdBy := "human"
	if t.BySupervisor || entity.GetOrigin(ctx) == entity.OriginMCP {
		createdBy = "agent"
	}
	var saved crud.TaskStore
	var storeErr error
	if store != nil {
		saved = func(tx *gorm.DB, m model.Task) error {
			storeErr = store(tx, modelmapper.FromTaskModelToAddOnTask(m))
			return storeErr
		}
	}
	res, err := tasks.CreateTaskStoring(ctx, entity.CreateTaskRequest{
		UserID: monoflake.ID(t.UserID).String(),
		Task: entity.Task{
			WorkspaceID:      t.WorkspaceID,
			CreatedBy:        createdBy,
			Assignee:         cmp.Or(t.Assignee, "agent"),
			Title:            t.Title,
			Body:             t.Body,
			Status:           "notstarted",
			AllowAllCommands: t.AllowAllCommands,
			ClearContext:     t.ClearContext,
			ChosenAgent:      t.ChosenAgent,
			ChosenModel:      t.ChosenModel,
			ChosenEffort:     t.ChosenEffort,
		},
		BySupervisor: t.BySupervisor,
	}, saved)
	if storeErr != nil && errors.Is(err, storeErr) {
		return addon.Task{}, err
	}
	if err != nil {
		return addon.Task{}, addOnError(err)
	}
	return addon.Task{ID: res.Task.ID, UserID: res.Task.UserID, WorkspaceID: res.Task.WorkspaceID, Title: res.Task.Title,
		Status: res.Task.Status, CreatedAt: res.Task.CreatedAt, UpdatedAt: res.Task.UpdatedAt}, nil
}

// importAccount reads file as an account's data export and hands it to
// run, the controller's check or import: its refusal is a *Refusal with
// every problem in Reasons, a missing account ErrNotFound.
func importAccount(ctx context.Context, userID int64, file []byte, run func(context.Context, int64, *entity.AccountExport) (entity.AccountImported, error)) (addon.AccountImport, error) {
	n, err := run(ctx, userID, mapper.FromAccountImportFileToEntity(file))
	if err == nil {
		return addon.AccountImport(n), nil
	}
	var refused *entity.AccountImportRefused
	switch {
	case errors.As(err, &refused):
		return addon.AccountImport{}, &addon.Refusal{Status: http.StatusUnprocessableEntity, Message: refused.Error(), Reasons: refused.Problems}
	case errors.Is(err, base.ErrNotFound):
		return addon.AccountImport{}, addon.ErrNotFound
	}
	return addon.AccountImport{}, err
}

// addOnError is a server's error as an add-on reads it: not found as
// addon.ErrNotFound, a refusal the REST API words for a person as an
// *addon.Refusal with its status and message, any other as it is.
func addOnError(err error) error {
	code, msg := mapper.FromErrorToStatus(err)
	switch code {
	case http.StatusInternalServerError:
		return err
	case http.StatusNotFound:
		return addon.ErrNotFound
	}
	return &addon.Refusal{Status: code, Message: msg}
}

// signedInUserID is the id the signed-in middleware leaves on the request.
func signedInUserID(c fiber.Ctx) string {
	id, _ := c.Locals("user_id").(string)
	return id
}

// workspaceOpener checks access to a workspace as the server's own routes
// do: owned, shared with the user's team, or a fork of either.
func workspaceOpener(workspaces crud.Controller) func(context.Context, string, int64) error {
	return func(ctx context.Context, userID string, workspaceID int64) error {
		_, err := workspaces.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: userID})
		return err
	}
}

// addOnEventBuffer is how many events wait for an add-on to read them. The
// reader of the bus never queries, so the bus drops an event, after its
// timeout, only while this is full.
const addOnEventBuffer = 1024

// events reads the bus into a buffer, and the buffer, once each event is
// named and its workspace known, into the add-on's channel.
func (s addOnServices) events(ctx context.Context) (<-chan addon.Event, error) {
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
		defer close(out)
		for ev := range buf {
			e, err := s.toAddOnEvent(ctx, ev)
			if err != nil {
				zlog.Error().Err(err).Str("action", ev.Action.String()).Msg("[addon] failed to read an event's workspace")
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

// toAddOnEvent is a bus event as an add-on reads it. A person's Pano edit
// names no workspace: it is given the doc's.
func (s addOnServices) toAddOnEvent(ctx context.Context, ev entity.CRUDEvent) (addon.Event, error) {
	wsID := ev.WorkspaceID
	if wsID == 0 && ev.ResourceType == entity.ResourcePano {
		id, err := s.repo.PanoDocWorkspace(ctx, ev.UserID, ev.ResourceID)
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return addon.Event{}, err
		}
		wsID = id
	}
	e := addon.Event{
		Type: addOnEventType(ev), WorkspaceID: wsID, UserID: ev.UserID,
		ResourceID: ev.ResourceID, Actor: actorName(ev.Actor), Origin: ev.Origin.String(),
	}
	if ev.ResourceType != 0 {
		e.Resource = ev.ResourceType.String()
	}
	return e, nil
}

// actorName is an actor as an add-on reads it.
func actorName(a entity.Actor) string {
	switch a {
	case entity.ActorHuman:
		return "human"
	case entity.ActorAgent:
		return "agent"
	case entity.ActorExtension:
		return "extension"
	case entity.ActorHook:
		return "hook"
	}
	return "system"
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
func (s addOnServices) snapshot(ctx context.Context, e addon.Event) (string, any, error) {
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

func (s addOnServices) readSnapshot(ctx context.Context, e addon.Event) (string, any, error) {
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
func (s addOnServices) workspace(ctx context.Context, id int64) (addon.Workspace, error) {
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
func (s addOnServices) email(ctx context.Context, userID int64, subject, body string) error {
	if s.mailer == nil {
		return nil
	}
	u, err := s.repo.SystemGetUser(ctx, userID)
	if err != nil {
		return err
	}
	if u.Email == "" {
		return nil
	}
	return s.mailer.Send(ctx, smtp.SendRequest{To: []string{u.Email}, Subject: subject, Body: body})
}

// seal encrypts a secret with the server's key, its nonce in front.
func (s addOnServices) seal(plain string) (string, error) {
	sealed, nonce, err := security.Encrypt(plain, s.tokenKey)
	if err != nil {
		return "", err
	}
	return nonce + ":" + sealed, nil
}

// open decrypts what seal sealed.
func (s addOnServices) open(stored string) (string, error) {
	nonce, sealed, ok := strings.Cut(stored, ":")
	if !ok {
		return "", errNotSealed
	}
	return security.Decrypt(sealed, s.tokenKey, nonce)
}

// count counts an add-on's action as the server's addon action, under its
// label.
func (s addOnServices) count(ctx context.Context, name string, c addon.Count) {
	origin := entity.GetOrigin(ctx)
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	_, _ = s.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionAddOn, SubAction: name + "." + c.Action, UserID: c.UserID, WorkspaceID: c.WorkspaceID,
		ResourceType: entity.ResourceAddOn, Actor: actorOf(c.Actor), Origin: origin,
	}})
}

// addOnTelemetry are the add-ons' telemetry actions, under their labels.
func addOnTelemetry() []telemetry.AddOnAction {
	var out []telemetry.AddOnAction
	for _, a := range addon.Registered() {
		for _, t := range a.Telemetry {
			out = append(out, telemetry.AddOnAction{Label: a.Name + "." + t.Name, NotStored: t.NotStored})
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
