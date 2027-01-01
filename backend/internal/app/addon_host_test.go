// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/addonevent"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// fakeAddOnRepo answers each read with its row, or err.
type fakeAddOnRepo struct {
	err       error
	reads     []string
	user      int64
	ws        model.Workspace
	panoWS    int64
	panoErr   error
	userEmail string
}

func (f *fakeAddOnRepo) SystemListUsers(_ context.Context, ids []int64) ([]model.User, error) {
	var out []model.User
	for _, id := range ids {
		out = append(out, model.User{ID: id, Email: f.userEmail})
	}
	return out, f.err
}

func (f *fakeAddOnRepo) FindUserByEmailFold(_ context.Context, email string) (model.User, error) {
	return model.User{ID: 1, Email: email}, f.err
}

func (f *fakeAddOnRepo) CountUsers(context.Context) (int64, error) { return 1, f.err }

func (*fakeAddOnRepo) CountOpenBlockers(context.Context, []int64) (map[int64]int, error) {
	return nil, nil
}

func (f *fakeAddOnRepo) ListMessages(context.Context, int64) ([]model.Message, error) {
	return nil, f.err
}

func (f *fakeAddOnRepo) ListAccountIDResets(_ context.Context, since time.Time) ([]model.AccountIDReset, error) {
	return []model.AccountIDReset{{OldID: 2, NewID: 1, ResetAt: since}}, f.err
}

func (f *fakeAddOnRepo) ListWorkspaceIDResets(_ context.Context, since time.Time) ([]model.WorkspaceIDReset, error) {
	f.reads = append(f.reads, "resets since "+since.UTC().Format(time.RFC3339))
	return []model.WorkspaceIDReset{{OldID: 1, NewID: 2, UserID: 3, ResetAt: since}}, f.err
}

func (f *fakeAddOnRepo) SystemGetUser(_ context.Context, id int64) (model.User, error) {
	return model.User{ID: id, Email: f.userEmail}, f.err
}

func (f *fakeAddOnRepo) SystemGetTask(_ context.Context, id int64) (model.Task, error) {
	f.reads = append(f.reads, "task")
	return model.Task{ID: id, WorkspaceID: 5, Title: "t"}, f.err
}

func (f *fakeAddOnRepo) SystemGetMessage(_ context.Context, id int64) (model.Message, error) {
	f.reads = append(f.reads, "message")
	return model.Message{ID: id, TaskID: 3, Text: "hi"}, f.err
}

func (f *fakeAddOnRepo) SystemGetWorkspace(_ context.Context, id int64) (model.Workspace, error) {
	f.reads = append(f.reads, "workspace")
	w := f.ws
	w.ID = id
	return w, f.err
}

func (f *fakeAddOnRepo) GetPanoDoc(_ context.Context, userID, id int64, _ time.Time) (model.PanoDoc, error) {
	f.reads, f.user = append(f.reads, "pano"), userID
	return model.PanoDoc{ID: id, UserID: userID, Title: "doc", Markdown: "# body"}, f.err
}

func (f *fakeAddOnRepo) PanoDocWorkspace(_ context.Context, userID, id int64) (int64, error) {
	f.user = userID
	if f.panoErr != nil {
		return 0, f.panoErr
	}
	return f.panoWS, nil
}

func (f *fakeAddOnRepo) GetSession(_ context.Context, id, userID int64) (model.Session, error) {
	f.reads, f.user = append(f.reads, "session"), userID
	return model.Session{ID: id, MachineID: 4}, f.err
}

// fakeBus is the event bus: what is sent on ch is the subscriber's, and
// what is published is kept.
type fakeBus struct {
	ch     chan any
	subErr error

	mu           sync.Mutex
	published    []entity.CRUDEvent
	unsubscribed []int64
}

func newFakeBus() *fakeBus { return &fakeBus{ch: make(chan any)} }

func (b *fakeBus) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.published = append(b.published, req.Event.(entity.CRUDEvent))
	return &pubsub.PublishResponse{}, nil
}

func (b *fakeBus) Subscribe(_ context.Context, req pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error) {
	if b.subErr != nil {
		return nil, b.subErr
	}
	if req.PubSubID != entity.PubSubTopicCRUD {
		return nil, errors.New("not the CRUD topic")
	}
	return &pubsub.SubscribeResponse{ID: 42, Events: b.ch}, nil
}

func (b *fakeBus) Unsubscribe(_ context.Context, req pubsub.UnsubscribeRequest) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.unsubscribed = append(b.unsubscribed, req.ID)
	return nil
}

func (b *fakeBus) unsubscribedIDs() []int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.unsubscribed)
}

// next is the next event out, or fails after a while.
func next(t *testing.T, out <-chan addon.Event) addon.Event {
	t.Helper()
	select {
	case e, ok := <-out:
		if !ok {
			t.Fatal("the events ended")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return addon.Event{}
}

// closed waits for out to close.
func closed(t *testing.T, out <-chan addon.Event) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the events never ended")
		}
	}
}

// An add-on is sent the events it may be, named, each with its workspace:
// a person's Pano edit gets its doc's. The rest never reach it.
func TestAddOnEvents(t *testing.T) { synctest.Test(t, testAddOnEvents) }

func testAddOnEvents(t *testing.T) {
	bus := newFakeBus()
	repo := &fakeAddOnRepo{panoWS: 11}
	s := &addOnServices{pubsub: bus, repo: repo}
	ctx, cancel := context.WithCancel(context.Background())
	out, err := s.events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bus.ch <- "not an event"
	bus.ch <- entity.CRUDEvent{Action: entity.ActionUIIssueReport, WorkspaceID: 5}
	bus.ch <- entity.CRUDEvent{Action: entity.ActionGitSyncPush, SubAction: entity.GitSyncPushFailed, WorkspaceID: 5}
	bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: 5, UserID: 7, ResourceType: entity.ResourceTask, ResourceID: 3, Actor: entity.ActorAgent, Origin: entity.OriginMCP}
	want := addon.Event{Type: "task.created", WorkspaceID: 5, UserID: 7, Resource: "task", ResourceID: 3, Actor: "agent", Origin: "mcp"}
	if got := next(t, out); got != want {
		t.Errorf("task = %+v, want %+v", got, want)
	}
	bus.ch <- entity.CRUDEvent{Action: entity.ActionGitSyncPush, SubAction: entity.GitSyncPushSuccess, WorkspaceID: 5}
	if got := next(t, out); got.Type != "workspace.gitSyncPushed" || got.Resource != "" || got.Actor != "system" || got.Origin != "invalid" {
		t.Errorf("push = %+v", got)
	}
	bus.ch <- entity.CRUDEvent{Action: entity.ActionPanoUpdate, UserID: 7, ResourceType: entity.ResourcePano, ResourceID: 9}
	if got := next(t, out); got.Type != "pano.updated" || got.WorkspaceID != 11 || repo.user != 7 {
		t.Errorf("pano = %+v", got)
	}
	// A doc gone by now names no workspace; one that cannot be read is
	// dropped.
	repo.panoErr = entity.ErrNotFound
	bus.ch <- entity.CRUDEvent{Action: entity.ActionPanoDelete, UserID: 7, ResourceType: entity.ResourcePano, ResourceID: 9}
	if got := next(t, out); got.Type != "pano.deleted" || got.WorkspaceID != 0 {
		t.Errorf("gone pano = %+v", got)
	}
	repo.panoErr = errors.New("db down")
	bus.ch <- entity.CRUDEvent{Action: entity.ActionPanoUpdate, UserID: 7, ResourceType: entity.ResourcePano, ResourceID: 9}
	bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskDelete, WorkspaceID: 5, ResourceType: entity.ResourceTask, ResourceID: 3}
	time.Sleep(11 * time.Minute) // the read is made again for 10
	if got := next(t, out); got.Type != "task.deleted" {
		t.Errorf("after a dropped event = %+v", got)
	}
	cancel()
	closed(t, out)
	if got := bus.unsubscribedIDs(); !slices.Equal(got, []int64{42}) {
		t.Errorf("unsubscribed %v", got)
	}
}

// The events end when the bus closes the subscription, and an add-on that
// stops reading holds no goroutine once its ctx ends.
func TestAddOnEventsEnd(t *testing.T) {
	bus := newFakeBus()
	out, err := (&addOnServices{pubsub: bus, repo: &fakeAddOnRepo{}}).events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	close(bus.ch)
	closed(t, out)

	// Nobody reads: the buffer fills, and the reader waits on it.
	bus = newFakeBus()
	ctx, cancel := context.WithCancel(context.Background())
	out, err = (&addOnServices{pubsub: bus, repo: &fakeAddOnRepo{}}).events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range addOnEventBuffer + 2 {
		bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: 5}
	}
	cancel()
	closed(t, out)
	deadline := time.After(5 * time.Second)
	for len(bus.unsubscribedIDs()) == 0 {
		select {
		case <-deadline:
			t.Fatal("never unsubscribed")
		case <-time.After(10 * time.Millisecond):
		}
	}

	bus = newFakeBus()
	bus.subErr = errors.New("no bus")
	if _, err := (&addOnServices{pubsub: bus}).events(context.Background()); !errors.Is(err, bus.subErr) {
		t.Errorf("a bus that refuses = %v", err)
	}
}

// The events an add-on is sent are the ones addon.EventTypes lists, each
// once.
func TestAddOnEventsAreTheListedOnes(t *testing.T) {
	listed := map[string]bool{}
	for _, e := range addon.EventTypes() {
		listed[e.Type] = true
	}
	sent := map[string]entity.Action{gitSyncPushed: entity.ActionGitSyncPush}
	for a, typ := range addOnEvents {
		if prev, ok := sent[typ]; ok {
			t.Errorf("%s is sent for %s and %s", typ, prev, a)
		}
		sent[typ] = a
		if !listed[typ] {
			t.Errorf("%s (%s) is not in addon.EventTypes", typ, a)
		}
	}
	for typ := range listed {
		if _, ok := sent[typ]; !ok {
			t.Errorf("%s is listed but never sent", typ)
		}
	}
}

func TestAddOnSnapshots(t *testing.T) {
	ctx := context.Background()
	ev := func(r entity.ResourceType, id int64) addon.Event {
		return addon.Event{Resource: r.String(), ResourceID: id, UserID: 7, WorkspaceID: 5}
	}
	repo := &fakeAddOnRepo{ws: model.Workspace{UserID: 7, Name: "ws", Icon: "data:icon"}}
	s := &addOnServices{repo: repo}

	key, v, err := s.snapshot(ctx, ev(entity.ResourceTask, 3))
	if tv, ok := v.(view.Task); err != nil || key != "task" || !ok || tv.ID != monoflake.ID(3).String() || tv.Title != "t" {
		t.Errorf("task = %q, %+v, %v", key, v, err)
	}
	key, v, err = s.snapshot(ctx, ev(entity.ResourceMessage, 8))
	if mv, ok := v.(view.Message); err != nil || key != "message" || !ok || mv.ID != monoflake.ID(8).String() || mv.Text != "hi" {
		t.Errorf("message = %q, %+v, %v", key, v, err)
	}
	key, v, err = s.snapshot(ctx, ev(entity.ResourceWorkspace, 6))
	if wv, ok := v.(view.Workspace); err != nil || key != "workspace" || !ok || wv.ID != monoflake.ID(6).String() || wv.Name != "ws" || wv.Icon != "" {
		t.Errorf("workspace = %q, %+v, %v", key, v, err)
	}
	key, v, err = s.snapshot(ctx, ev(entity.ResourcePano, 9))
	if pv, ok := v.(view.PanoDoc); err != nil || key != "panoDoc" || !ok || pv.Title != "doc" || pv.Markdown != "" || repo.user != 7 {
		t.Errorf("pano = %q, %+v, %v", key, v, err)
	}
	repo.user = 0
	key, v, err = s.snapshot(ctx, ev(entity.ResourceSession, 10))
	if sv, ok := v.(entity.SessionView); err != nil || key != "session" || !ok || sv.ID != monoflake.ID(10).String() || repo.user != 7 {
		t.Errorf("session = %q, %+v, %v", key, v, err)
	}

	// A resource no event is about, an event naming none, and a deleted
	// workspace, which has no user, have no snapshot; nothing is read.
	repo.reads = nil
	for name, e := range map[string]addon.Event{
		"a machine": ev(entity.ResourceMachine, 1),
		"no id":     ev(entity.ResourceTask, 0),
	} {
		if key, v, err := s.snapshot(ctx, e); err != nil || key != "" || v != nil {
			t.Errorf("%s = %q, %+v, %v", name, key, v, err)
		}
	}
	if len(repo.reads) != 0 {
		t.Errorf("read %v", repo.reads)
	}
	repo.ws = model.Workspace{}
	if key, v, err := s.snapshot(ctx, ev(entity.ResourceWorkspace, 5)); err != nil || key != "" || v != nil {
		t.Errorf("deleted workspace = %q, %+v, %v", key, v, err)
	}
}

func TestAddOnSnapshotsOfWhatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	failing := errors.New("db down")
	for _, r := range []entity.ResourceType{entity.ResourceTask, entity.ResourceMessage, entity.ResourceWorkspace, entity.ResourcePano, entity.ResourceSession} {
		e := addon.Event{Resource: r.String(), ResourceID: 6, UserID: 7}
		// Gone by now: no snapshot, and no error.
		s := &addOnServices{repo: &fakeAddOnRepo{err: entity.ErrNotFound}}
		if key, v, err := s.snapshot(ctx, e); err != nil || key != "" || v != nil {
			t.Errorf("%s gone = %q, %+v, %v", r, key, v, err)
		}
		s = &addOnServices{repo: &fakeAddOnRepo{err: failing}}
		if key, v, err := s.snapshot(ctx, e); !errors.Is(err, failing) || key != "" || v != nil {
			t.Errorf("%s failing = %q, %+v, %v", r, key, v, err)
		}
	}
}

// cutOffRepo fails its first reads, as those of connections that were cut.
type cutOffRepo struct {
	*fakeAddOnRepo
	fails int
}

func (r *cutOffRepo) PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error) {
	if r.fails--; r.fails >= 0 {
		return 0, errors.New("terminating connection")
	}
	return r.fakeAddOnRepo.PanoDocWorkspace(ctx, userID, id)
}

// An event is told once: a read that fails must not lose a person's Pano edit.
func TestAPanoEditOutlastsALostConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &addOnServices{repo: &cutOffRepo{&fakeAddOnRepo{panoWS: 5}, 2}}
		if e, ok := s.readEvent(t.Context(), entity.CRUDEvent{ResourceType: entity.ResourcePano, ResourceID: 6, UserID: 7}); !ok || e.WorkspaceID != 5 {
			t.Errorf("event = %+v, %v", e, ok)
		}
	})
}

func TestAddOnWorkspace(t *testing.T) {
	ctx := context.Background()
	repo := &fakeAddOnRepo{ws: model.Workspace{UserID: 7, Name: "fork", ForkOfID: 4, Icon: "data:x"}}
	s := &addOnServices{repo: repo}
	if w, err := s.workspace(ctx, 5); err != nil || w != (addon.Workspace{ID: 5, UserID: 7, Name: "fork", ForkOfID: 4}) {
		t.Errorf("workspace = %+v, %v", w, err)
	}
	repo.ws = model.Workspace{}
	if _, err := s.workspace(ctx, 5); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("deleted = %v", err)
	}
	repo.err = entity.ErrNotFound
	if _, err := s.workspace(ctx, 5); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("missing = %v", err)
	}
	repo.err = errors.New("db down")
	if _, err := s.workspace(ctx, 5); !errors.Is(err, repo.err) {
		t.Errorf("failing = %v", err)
	}
}

// fakeMailer keeps what it is given, and answers err.
type fakeMailer struct {
	sent []smtp.SendRequest
	err  error
}

func (m *fakeMailer) Send(_ context.Context, req smtp.SendRequest) error {
	m.sent = append(m.sent, req)
	return m.err
}

func TestAddOnEmail(t *testing.T) {
	ctx := context.Background()
	repo := &fakeAddOnRepo{userEmail: "ada@example.com"}
	// No mailer: the server sends no email, and that is no error.
	if err := (&addOnServices{repo: repo}).email(ctx, 7, "s", "b"); err != nil {
		t.Errorf("no mailer = %v", err)
	}
	m := &fakeMailer{}
	s := &addOnServices{repo: repo, mailer: m}
	if err := s.email(ctx, 7, "Turned off", "body"); err != nil || len(m.sent) != 1 ||
		!slices.Equal(m.sent[0].To, []string{"ada@example.com"}) || m.sent[0].Subject != "Turned off" || m.sent[0].Body != "body" {
		t.Errorf("sent %+v, %v", m.sent, err)
	}
	m.err = errors.New("smtp down")
	if err := s.email(ctx, 7, "s", "b"); !errors.Is(err, m.err) {
		t.Errorf("smtp down = %v", err)
	}
	repo.userEmail = ""
	m.sent, m.err = nil, nil
	if err := s.email(ctx, 7, "s", "b"); err != nil || len(m.sent) != 0 {
		t.Errorf("no address: sent %+v, %v", m.sent, err)
	}
	repo.err = base.ErrNotFound
	if err := s.email(ctx, 7, "s", "b"); err != nil || len(m.sent) != 0 {
		t.Errorf("an account the server does not keep: sent %+v, %v", m.sent, err)
	}
	repo.err = errors.New("db down")
	if err := s.email(ctx, 7, "s", "b"); !errors.Is(err, repo.err) {
		t.Errorf("no user = %v", err)
	}
}

// Mail goes to any address, and says whether it went; with no mailer it is
// ErrMailOff, and MailOn says so first.
func TestAddOnMail(t *testing.T) {
	ctx := context.Background()
	off := &addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}}
	h, err := off.host(addon.AddOn{Name: "teams"})
	if err != nil {
		t.Fatal(err)
	}
	if h.MailOn() || !errors.Is(h.Mail(ctx, "a@example.com", "s", "b"), addon.ErrMailOff) {
		t.Errorf("no mailer: on %v", h.MailOn())
	}
	m := &fakeMailer{}
	on := &addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}, mailer: m}
	if h, err = on.host(addon.AddOn{Name: "teams"}); err != nil {
		t.Fatal(err)
	}
	if err := h.Mail(ctx, "new@example.com", "Join", "body"); err != nil || !h.MailOn() || len(m.sent) != 1 ||
		!slices.Equal(m.sent[0].To, []string{"new@example.com"}) || m.sent[0].Subject != "Join" || m.sent[0].Body != "body" {
		t.Errorf("sent %+v, %v", m.sent, err)
	}
	m.err = errors.New("smtp down")
	if err := h.Mail(ctx, "new@example.com", "s", "b"); !errors.Is(err, m.err) {
		t.Errorf("smtp down = %v", err)
	}
}

// SendMail says everything twice, in the text and in the HTML, and MailPage is
// that HTML.
func TestAddOnSendMail(t *testing.T) {
	ctx := context.Background()
	h, err := (&addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}}).host(addon.AddOn{Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SendMail(ctx, addon.Mail{To: "ada@example.com"}); !errors.Is(err, addon.ErrMailOff) {
		t.Errorf("no mailer = %v", err)
	}
	m := &fakeMailer{}
	on := &addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}, mailer: m, baseURL: "https://app.example.com"}
	if h, err = on.host(addon.AddOn{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	letter := addon.Mail{
		To: "ada@example.com", Subject: "Hello", Body: "Hi Ada,\n\nPlans: https://app.example.com/billing\n",
		Footer: "Example Ltd, 1 Example Street.", ReplyTo: "help@example.com", Unsubscribe: "https://app.example.com/u?token=x",
	}
	if err := h.SendMail(ctx, letter); err != nil || len(m.sent) != 1 {
		t.Fatalf("sent %+v, %v", m.sent, err)
	}
	got := m.sent[0]
	if want := "Hi Ada,\n\nPlans: https://app.example.com/billing\n\n-- \nExample Ltd, 1 Example Street.\nUnsubscribe: https://app.example.com/u?token=x\n"; got.Body != want {
		t.Errorf("the text is %q, want %q", got.Body, want)
	}
	if !slices.Equal(got.To, []string{"ada@example.com"}) || got.Subject != "Hello" || got.ReplyTo != letter.ReplyTo || got.Unsubscribe != letter.Unsubscribe {
		t.Errorf("sent %+v", got)
	}
	for _, want := range []string{`class="button"`, "Example Ltd, 1 Example Street. <a href=\"https://app.example.com/u?token=x\""} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("no %q in\n%s", want, got.HTML)
		}
	}
	// A page has the icon in it, and is the same but for that.
	if page := h.MailPage(letter); page != mailhtml.InPage(got.HTML) || page == got.HTML {
		t.Errorf("the page is\n%s", page)
	}

	// A copy for somebody else still says who the email is to.
	if err := h.SendMail(ctx, addon.Mail{To: "ada@example.com", DeliverTo: "copies@example.com", Subject: "s", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if got := m.sent[1]; !slices.Equal(got.To, []string{"ada@example.com"}) || got.DeliverTo != "copies@example.com" || strings.Contains(got.Body+got.HTML, "copies") {
		t.Errorf("the copy is %+v", got)
	}
	m.sent = m.sent[:1]

	// One with nothing more to it is as Mail sends it.
	if err := h.SendMail(ctx, addon.Mail{To: "ada@example.com", Subject: "s", Body: "b\n"}); err != nil || m.sent[1].Body != "b\n" {
		t.Errorf("sent %+v, %v", m.sent, err)
	}
	m.err = errors.New("smtp down")
	if err := h.SendMail(ctx, letter); !errors.Is(err, m.err) || !errors.Is(err, addon.ErrMailUnclear) {
		t.Errorf("nobody knows whether it went = %v", err)
	}
	// Nothing listens there, so it did not go.
	on.mailer = smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: 1, Username: "u", Password: "p", From: "no-reply@example.com"})
	if h, err = on.host(addon.AddOn{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if err := h.SendMail(ctx, letter); err == nil || errors.Is(err, addon.ErrMailUnclear) {
		t.Errorf("no mail server = %v", err)
	}
}

func TestAddOnMailText(t *testing.T) {
	h, err := (&addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}}).host(addon.AddOn{Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.MailText("Hi {{name}},", "Ada Lovelace"); got != "Hi Ada," || err != nil {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := h.MailText("Hi {{email}},", "Ada Lovelace"); got != "" || err == nil {
		t.Errorf("%q, %v", got, err)
	}
}

// LockUser holds an account's row; one there is none of is not found.
func TestAddOnLockUser(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := (addontest.Accounts{}).Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := testAccounts().Create(db, addon.Account{ID: 7, Email: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	h, err := (&addOnServices{storageDir: t.TempDir(), accounts: testAccounts}).host(addon.AddOn{Name: "teams"})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := h.LockUser(tx, 7); err != nil {
			return err
		}
		return h.LockUser(tx, 8)
	})
	if !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("locking 7 then 8: %v, want 8 not found", err)
	}
}

func TestAddOnSealAndOpen(t *testing.T) {
	s := &addOnServices{tokenKey: "0123456789abcdef0123456789abcdef"}
	sealed, err := s.seal("whsec_x")
	if err != nil || sealed == "whsec_x" {
		t.Fatalf("seal = %q, %v", sealed, err)
	}
	if plain, err := s.open(sealed); err != nil || plain != "whsec_x" {
		t.Errorf("open = %q, %v", plain, err)
	}
	if _, err := s.open("no-nonce"); err == nil {
		t.Error("opened what was never sealed")
	}
	if _, err := (&addOnServices{tokenKey: "short"}).seal("x"); err == nil {
		t.Error("sealed with a key too short")
	}
}

// The host's task reads read the controller as it is when they run: it is
// made after the host.
func TestAddOnTaskReadsReadTheLateController(t *testing.T) {
	s := &addOnServices{repo: &fakeAddOnRepo{ws: model.Workspace{UserID: 7}}, storageDir: t.TempDir()}
	h, err := s.host(addon.AddOn{Name: "teams"})
	if err != nil {
		t.Fatal(err)
	}
	late := &lateTasks{}
	s.workspaces = late
	if _, err := h.Task(context.Background(), 5, 9); !errors.Is(err, addon.ErrNotFound) || late.read != 9 {
		t.Errorf("task %d: %v", late.read, err)
	}
}

// lateTasks is a controller made after the host; it has no task.
type lateTasks struct {
	crud.Controller
	read    int64
	created entity.CreateTaskRequest
	refuse  error
}

func (l *lateTasks) CreateTaskStoring(ctx context.Context, rq entity.CreateTaskRequest, store crud.TaskStore) (*entity.CreateTaskResponse, error) {
	l.created = rq
	if l.refuse != nil {
		return nil, l.refuse
	}
	return &entity.CreateTaskResponse{Task: entity.Task{ID: 9}}, nil
}

func (l *lateTasks) GetTask(_ context.Context, rq entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	l.read = rq.TaskID
	return nil, entity.ErrNotFound
}

// Team mode's clone creates its task as the host does, through the
// controller made after the hosts, with its files typed as ones a browser
// cannot run.
// A refused create answers no task at all, its refusal as an add-on reads
// it, and offers nothing.
func TestAddOnPostTaskRefused(t *testing.T) {
	offer := &offers{}
	s := &addOnServices{workspaces: &lateTasks{refuse: &entity.TriggerError{Message: "no"}}, offer: offer}
	rs, err := s.PostTask(context.Background(), addon.NewTask{UserID: 2, WorkspaceID: 201, Title: "ship it"})
	var rf *addon.Refusal
	if rs.ID != 0 || rs.Body != nil || !errors.As(err, &rf) || rf.Status != http.StatusUnprocessableEntity || len(offer.tasks) != 0 {
		t.Errorf("a refused create answered %+v, %v, offered %v", rs, err, offer.tasks)
	}
}

// offers keeps the tasks the handler is asked to offer.
type offers struct{ tasks []string }

func (o *offers) OfferTask(_ context.Context, userID string, t entity.Task) {
	o.tasks = append(o.tasks, userID+"/"+monoflake.ID(t.ID).String())
}

func TestAddOnPostTask(t *testing.T) {
	offer := &offers{}
	s := &addOnServices{offer: offer}
	late := &lateTasks{}
	s.workspaces = late
	rs, err := s.PostTask(context.Background(), addon.NewTask{UserID: 2, WorkspaceID: 201, Title: "ship it", Assignee: "human",
		Attachments: []addon.File{{Filename: "a.html", MimeType: "text/html", Data: []byte("x")}, {Filename: "p.png", MimeType: "image/png", Data: []byte("y")}}})
	task := late.created.Task
	if want := mapper.FromCreateTaskResponseEntityToHTTPResponse(&entity.CreateTaskResponse{Task: entity.Task{ID: 9}}); string(rs.Body) != string(want) {
		t.Errorf("body %s, want the create route's %s", rs.Body, want)
	}
	if want := []string{monoflake.ID(2).String() + "/" + monoflake.ID(9).String()}; !slices.Equal(offer.tasks, want) {
		t.Errorf("offered %v, want %v", offer.tasks, want)
	}
	if err != nil || rs.ID != 9 || late.created.UserID != monoflake.ID(2).String() || task.WorkspaceID != 201 ||
		task.Status != "notstarted" || task.CreatedBy != "human" || task.Assignee != "human" || task.Title != "ship it" {
		t.Errorf("created %+v, %v", late.created, err)
	}
	if len(task.Attachments) != 2 || task.Attachments[0] != (entity.Attachment{Filename: "a.html", MimeType: "application/octet-stream", Data: "eA=="}) ||
		task.Attachments[1] != (entity.Attachment{Filename: "p.png", MimeType: "image/png", Data: "eQ=="}) {
		t.Errorf("files %+v", task.Attachments)
	}
}

// An add-on's event goes on the bus as the server's own, and Events reads
// it back as it was emitted; one no add-on makes is refused.
func TestAddOnEmit(t *testing.T) {
	bus := newFakeBus()
	s := &addOnServices{storageDir: t.TempDir(), pubsub: bus}
	h, err := s.host(addon.AddOn{Name: "teams"})
	if err != nil {
		t.Fatal(err)
	}
	e := addon.Event{Type: "workspace.shared", WorkspaceID: 5, UserID: 7, Resource: "team", ResourceID: 9, Actor: "human", Origin: "api"}
	if err := h.Emit(context.Background(), e); err != nil || len(bus.published) != 1 {
		t.Fatalf("emit: %v, published %+v", err, bus.published)
	}
	if got, err := s.toAddOnEvent(context.Background(), bus.published[0]); err != nil || got != e {
		t.Errorf("read back %+v, %v; want %+v", got, err, e)
	}
	if err := h.Emit(context.Background(), addon.Event{Type: "task.created"}); !errors.Is(err, addonevent.ErrNotEmittable) || len(bus.published) != 1 {
		t.Errorf("emitting a task.created: %v, published %+v", err, bus.published)
	}
}

// An add-on's count is the server's addon action, under the add-on's label,
// on the CRUD bus.
func TestAddOnCount(t *testing.T) {
	bus := newFakeBus()
	s := &addOnServices{pubsub: bus}
	s.count(context.Background(), "notes", addon.Count{Action: "add", UserID: 7, WorkspaceID: 5, Actor: "human"})
	s.count(entity.WithOrigin(context.Background(), entity.OriginMCP), "notes", addon.Count{Action: "sync"})
	s.count(context.Background(), "notes", addon.Count{Action: "push", Outcome: "failed", NotStored: true})
	want := []entity.CRUDEvent{
		{Action: entity.ActionAddOn, SubAction: "notes.add", UserID: 7, WorkspaceID: 5, ResourceType: entity.ResourceAddOn, Actor: entity.ActorHuman, Origin: entity.OriginAPI},
		{Action: entity.ActionAddOn, SubAction: "notes.sync", ResourceType: entity.ResourceAddOn, Origin: entity.OriginMCP},
		{Action: entity.ActionAddOn, SubAction: "notes.push.failed", ResourceType: entity.ResourceAddOn, Origin: entity.OriginAPI, NotStored: true},
	}
	if !slices.Equal(bus.published, want) {
		t.Errorf("published %+v", bus.published)
	}
}

func TestAddOnActors(t *testing.T) {
	for a, name := range map[entity.Actor]string{
		entity.ActorHuman: "human", entity.ActorAgent: "agent", entity.ActorExtension: "extension", entity.ActorHook: "hook", 0: "system",
	} {
		if got := addonevent.ActorName(a); got != name {
			t.Errorf("ActorName(%d) = %q", a, got)
		}
		if got := actorOf(name); got != a {
			t.Errorf("actorOf(%q) = %d", name, got)
		}
	}
	if actorOf("") != 0 {
		t.Error("no actor is someone")
	}
}

// Each add-on has a folder of its own, made for it; a storage dir that
// cannot hold one stops it.
func TestAddOnHostDataDir(t *testing.T) {
	dir := t.TempDir()
	h, err := (&addOnServices{storageDir: dir}).host(addon.AddOn{Name: "notes"})
	if err != nil || h.DataDir != filepath.Join(dir, "addons", "notes") {
		t.Fatalf("data dir %q, %v", h.DataDir, err)
	}
	if fi, err := os.Stat(h.DataDir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data dir: %v, %v", fi, err)
	}
	if c := h.HTTPClient(addon.HTTPOptions{Timeout: time.Second}); c == nil || c.Timeout != time.Second || c.CheckRedirect == nil {
		t.Errorf("client %+v", c)
	}
	if h.Events == nil || h.Snapshot == nil || h.Workspace == nil || h.Email == nil || h.Seal == nil || h.Open == nil {
		t.Errorf("host %+v", h)
	}
	bus := newFakeBus()
	h, _ = (&addOnServices{storageDir: dir, pubsub: bus}).host(addon.AddOn{Name: "notes"})
	h.Count(context.Background(), addon.Count{Action: "add"})
	if len(bus.published) != 1 || bus.published[0].SubAction != "notes.add" {
		t.Errorf("counted %+v", bus.published)
	}

	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&addOnServices{storageDir: file}).host(addon.AddOn{Name: "notes"}); err == nil {
		t.Error("a storage dir that is a file")
	}
}

func TestAddOnTelemetry(t *testing.T) {
	withAddOns(t,
		addon.AddOn{Name: "notes", Block: "notes", Build: probeBuild, Telemetry: []addon.TelemetryAction{{Name: "add"}, {Name: "sync", NotStored: true, Outcomes: []string{"ok"}}}},
		addon.AddOn{Name: "quiet", Block: "quiet", Build: probeBuild},
	)
	got := addOnTelemetry()
	if len(got) != 2 || got[0].Label != "notes.add" || got[0].NotStored || got[1].Label != "notes.sync" || !got[1].NotStored || !slices.Equal(got[1].Outcomes, []string{"ok"}) {
		t.Errorf("telemetry %+v", got)
	}
}

func TestSMTPMailer(t *testing.T) {
	svc := &fakeMailer{}
	if smtpMailer(smtp.Config{}, svc) != nil || smtpMailer(smtp.Config{Enabled: true}, svc) != nil {
		t.Error("a mailer with SMTP off")
	}
	if smtpMailer(smtp.Config{Enabled: true, Host: "mail"}, svc) != svc {
		t.Error("no mailer with SMTP on")
	}
}

// fakeAgentNames names agent 7 and fails when asked to.
type fakeAgentNames struct{ err error }

func (f fakeAgentNames) Names(_ context.Context, agentIDs, modelIDs []int64) (map[int64]string, map[int64]string, error) {
	if f.err != nil {
		return nil, nil, f.err
	}
	if len(agentIDs) != 1 || agentIDs[0] != 7 || modelIDs != nil {
		return nil, nil, fmt.Errorf("asked for %v and %v", agentIDs, modelIDs)
	}
	return map[int64]string{7: "Claude Code"}, nil, nil
}

// An add-on names agents as the server does, and is told when it cannot.
func TestAddOnAgentNames(t *testing.T) {
	s := &addOnServices{names: fakeAgentNames{}, storageDir: t.TempDir()}
	h, err := s.host(addon.AddOn{Name: "names"})
	if err != nil {
		t.Fatal(err)
	}
	if names, err := h.AgentNames(context.Background(), []int64{7}); err != nil || names[7] != "Claude Code" {
		t.Errorf("named %v, %v", names, err)
	}
	failing := errors.New("down")
	s.names = fakeAgentNames{err: failing}
	if _, err := h.AgentNames(context.Background(), []int64{7}); !errors.Is(err, failing) {
		t.Errorf("the failure is %v", err)
	}
}

// An add-on reads the reset log, to move its rows by a reset it missed.
func TestAddOnWorkspaceIDResets(t *testing.T) {
	repo := &fakeAddOnRepo{}
	s := &addOnServices{repo: repo}
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := s.workspaceIDResets(context.Background(), since)
	if err != nil || len(got) != 1 || got[0] != (addon.WorkspaceIDReset{OldID: 1, NewID: 2, UserID: 3, At: since}) {
		t.Fatalf("resets %+v, %v", got, err)
	}
	repo.err = errors.New("boom")
	if _, err := s.workspaceIDResets(context.Background(), since); err == nil {
		t.Fatal("a failed read answered no error")
	}
}

// An add-on reads the accounts' reset log, to move its rows by a reset it
// missed.
func TestAddOnAccountIDResets(t *testing.T) {
	repo := &fakeAddOnRepo{}
	s := &addOnServices{repo: repo}
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := s.accountIDResets(context.Background(), since)
	if err != nil || len(got) != 1 || got[0] != (addon.AccountIDReset{OldID: 2, NewID: 1, At: since}) {
		t.Fatalf("resets %+v, %v", got, err)
	}
	repo.err = errors.New("boom")
	if _, err := s.accountIDResets(context.Background(), since); err == nil {
		t.Fatal("a failed read answered no error")
	}
}

// An add-on reads a task's change as the owner's pages are told of it: the
// page's own event names, the task's workspace now, and ErrNotFound once
// the task is gone; an event of no task's is no change of one.
func TestAddOnLiveTask(t *testing.T) {
	repo := &fakeAddOnRepo{}
	s := &addOnServices{repo: repo}
	ctx := context.Background()
	for _, c := range []struct {
		e        addon.Event
		typ      string
		wantTask bool
	}{
		{addon.Event{Type: "task.created", WorkspaceID: 5, Resource: "task", ResourceID: 3}, "task.created", true},
		{addon.Event{Type: "task.completed", WorkspaceID: 5, Resource: "task", ResourceID: 3}, "status.updated", true},
		{addon.Event{Type: "task.titleUpdated", WorkspaceID: 5, Resource: "task", ResourceID: 3}, "task.updated", true},
		{addon.Event{Type: "task.blockersUpdated", WorkspaceID: 5, Resource: "task", ResourceID: 3}, "task.updated", true},
		{addon.Event{Type: "message.created", WorkspaceID: 5, Resource: "message", ResourceID: 8}, "reply.received", true},
		{addon.Event{Type: "task.deleted", WorkspaceID: 5, Resource: "task", ResourceID: 3}, "task.deleted", false},
		{addon.Event{Type: "message.updated", WorkspaceID: 5, Resource: "message", ResourceID: 8}, "", false},
		{addon.Event{Type: "pano.updated", Resource: "pano", ResourceID: 8}, "", false},
		{addon.Event{Type: "no.such", Resource: "task"}, "", false},
		{addon.Event{Type: "task.updated", Resource: "no such"}, "", false},
	} {
		lt, err := s.liveTask(ctx, c.e)
		if err != nil || lt.Type != c.typ {
			t.Errorf("%s: %+v, %v; want %q", c.e.Type, lt, err, c.typ)
			continue
		}
		var task struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if c.wantTask && (lt.WorkspaceID != 5 || json.Unmarshal(lt.Payload, &task) != nil || task.ID != monoflake.ID(3).String() || task.Title != "t") {
			t.Errorf("%s: %s in %d", c.e.Type, lt.Payload, lt.WorkspaceID)
		}
	}
	if lt, _ := s.liveTask(ctx, addon.Event{Type: "task.deleted", WorkspaceID: 5, Resource: "task", ResourceID: 3}); string(lt.Payload) != `{"id":"`+monoflake.ID(3).String()+`","workspaceId":"`+monoflake.ID(5).String()+`"}` {
		t.Errorf("a delete carries %s", lt.Payload)
	}
	repo.err = entity.ErrNotFound
	if _, err := s.liveTask(ctx, addon.Event{Type: "task.updated", WorkspaceID: 5, Resource: "task", ResourceID: 3}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a task gone: %v", err)
	}
	repo.err = errors.New("boom")
	if _, err := s.liveTask(ctx, addon.Event{Type: "task.updated", WorkspaceID: 5, Resource: "task", ResourceID: 3}); err == nil || errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a failed read: %v", err)
	}
}

// An add-on's route runs as the server's own: in a context with the
// request's audit client, writing audit lines, and answering a file as an
// attachment is answered.
func TestAddOnRoutesRunAsTheServersOwn(t *testing.T) {
	h, err := (&addOnServices{storageDir: t.TempDir()}).host(addon.AddOn{Name: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		signedin.Set(c, "u7", "u7")
		return c.Next()
	})
	var client audit.Client
	var audited, refused bool
	app.Get("/file", func(c fiber.Ctx) error {
		ctx, cancel := h.Request(c)
		defer cancel()
		client, _ = audit.ClientFromContext(ctx)
		audited = h.Audit(c, audit.AccountSettingsUpdate) != nil
		refused = h.AuditRefused(c, audit.AccountSettingsUpdate, "not_found") != nil
		return h.SendFile(c, addon.File{Filename: "page.html", MimeType: "text/html", Data: []byte("<p>")})
	})
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/file", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if client.UserID != "u7" || client.RequestSource != audit.RequestSourceAPI || !audited || !refused {
		t.Errorf("audit client %+v, audited %v, refused %v", client, audited, refused)
	}
	if string(body) != "<p>" || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") ||
		!strings.Contains(res.Header.Get("Content-Disposition"), `filename="page.html"`) {
		t.Errorf("file answered %q with %v", body, res.Header)
	}
}

// A sync target is checked as a workspace's is: kept as the server keeps
// it, or refused for the person.
func TestAddOnGitTarget(t *testing.T) {
	h, err := (&addOnServices{storageDir: t.TempDir()}).host(addon.AddOn{Name: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	if repo, branch, err := h.GitTarget(addon.GitProviderGitHub, " acme/skills.git ", ""); err != nil || repo != "acme/skills" || branch != crud.DefaultGitSyncBranch {
		t.Errorf("target %q %q, %v", repo, branch, err)
	}
	var rf *addon.Refusal
	if _, _, err := h.GitTarget("svn", "a/b", ""); !errors.As(err, &rf) || rf.Status != http.StatusUnprocessableEntity {
		t.Errorf("an unknown host: %v", err)
	}
	if h.GitRepositories == nil {
		t.Error("no repositories")
	}
}
