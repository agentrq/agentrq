// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/fq"
	"gorm.io/gorm"
)

const (
	owner    = int64(7)
	stranger = int64(8)
	wsID     = int64(1000)
	forkID   = int64(1001)
	otherWS  = int64(1002)
	key      = "0123456789abcdef0123456789abcdef"
)

var errDown = errors.New("database down")

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

// repo is the real repository, with a failure to inject per method.
type repo struct {
	base.Repository
	db   *gorm.DB
	mu   sync.Mutex
	fail map[string]error
	// notClaimed has ClaimWebhookDelivery report another job got it.
	notClaimed bool
}

func (r *repo) err(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fail[name]
}

func (r *repo) failOn(name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[name] = err
}

func (r *repo) SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error) {
	if err := r.err("SystemGetWorkspace"); err != nil {
		return model.Workspace{}, err
	}
	return r.Repository.SystemGetWorkspace(ctx, id)
}

func (r *repo) CreateWebhook(ctx context.Context, w model.Webhook) error {
	if err := r.err("CreateWebhook"); err != nil {
		return err
	}
	return r.Repository.CreateWebhook(ctx, w)
}

func (r *repo) CountWebhooks(ctx context.Context, id int64) (int64, error) {
	if err := r.err("CountWebhooks"); err != nil {
		return 0, err
	}
	return r.Repository.CountWebhooks(ctx, id)
}

func (r *repo) GetWebhookByID(ctx context.Context, id int64) (model.Webhook, error) {
	if err := r.err("GetWebhookByID"); err != nil {
		return model.Webhook{}, err
	}
	return r.Repository.GetWebhookByID(ctx, id)
}

func (r *repo) ListWebhooks(ctx context.Context, id int64) ([]model.Webhook, error) {
	if err := r.err("ListWebhooks"); err != nil {
		return nil, err
	}
	return r.Repository.ListWebhooks(ctx, id)
}

func (r *repo) UpdateWebhook(ctx context.Context, w model.Webhook) error {
	if err := r.err("UpdateWebhook"); err != nil {
		return err
	}
	return r.Repository.UpdateWebhook(ctx, w)
}

func (r *repo) DeleteWebhook(ctx context.Context, id, ws int64) error {
	if err := r.err("DeleteWebhook"); err != nil {
		return err
	}
	return r.Repository.DeleteWebhook(ctx, id, ws)
}

func (r *repo) RecordWebhookAttempt(ctx context.Context, id int64, at time.Time, ok bool, before time.Time) (bool, error) {
	if err := r.err("RecordWebhookAttempt"); err != nil {
		return false, err
	}
	return r.Repository.RecordWebhookAttempt(ctx, id, at, ok, before)
}

func (r *repo) CreateWebhookDeliveries(ctx context.Context, ds []model.WebhookDelivery) error {
	if err := r.err("CreateWebhookDeliveries"); err != nil {
		return err
	}
	return r.Repository.CreateWebhookDeliveries(ctx, ds)
}

func (r *repo) GetWebhookDelivery(ctx context.Context, id int64) (model.WebhookDelivery, error) {
	if err := r.err("GetWebhookDelivery"); err != nil {
		return model.WebhookDelivery{}, err
	}
	return r.Repository.GetWebhookDelivery(ctx, id)
}

func (r *repo) ClaimWebhookDelivery(ctx context.Context, id int64, attempts int16) (bool, error) {
	if err := r.err("ClaimWebhookDelivery"); err != nil || r.notClaimed {
		return false, err
	}
	return r.Repository.ClaimWebhookDelivery(ctx, id, attempts)
}

func (r *repo) FinishWebhookDelivery(ctx context.Context, d model.WebhookDelivery) error {
	if err := r.err("FinishWebhookDelivery"); err != nil {
		return err
	}
	return r.Repository.FinishWebhookDelivery(ctx, d)
}

func (r *repo) ListWebhookDeliveries(ctx context.Context, id, before int64, limit int) ([]model.WebhookDelivery, error) {
	if err := r.err("ListWebhookDeliveries"); err != nil {
		return nil, err
	}
	return r.Repository.ListWebhookDeliveries(ctx, id, before, limit)
}

func (r *repo) ListPendingWebhookDeliveries(ctx context.Context, after int64, limit int) ([]model.WebhookDelivery, error) {
	if err := r.err("ListPendingWebhookDeliveries"); err != nil {
		return nil, err
	}
	return r.Repository.ListPendingWebhookDeliveries(ctx, after, limit)
}

func (r *repo) DeleteWebhookDeliveriesBefore(ctx context.Context, before time.Time) error {
	if err := r.err("DeleteWebhookDeliveriesBefore"); err != nil {
		return err
	}
	return r.Repository.DeleteWebhookDeliveriesBefore(ctx, before)
}

func (r *repo) DeleteOrphanWebhooks(ctx context.Context) error {
	if err := r.err("DeleteOrphanWebhooks"); err != nil {
		return err
	}
	return r.Repository.DeleteOrphanWebhooks(ctx)
}

func (r *repo) PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error) {
	if err := r.err("PanoDocWorkspace"); err != nil {
		return 0, err
	}
	return r.Repository.PanoDocWorkspace(ctx, userID, id)
}

// ids hands out increasing ids.
type ids struct {
	mu sync.Mutex
	n  int64
}

func (i *ids) NextID() int64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	return i.n
}

// bus records what the controller publishes, and is the subscription it
// reads.
type bus struct {
	mu        sync.Mutex
	published []entity.CRUDEvent
	ch        chan any
	subErr    error
}

func (b *bus) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e, ok := req.Event.(entity.CRUDEvent); ok {
		b.published = append(b.published, e)
	}
	return &pubsub.PublishResponse{}, nil
}

func (b *bus) Subscribe(context.Context, pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error) {
	if b.subErr != nil {
		return nil, b.subErr
	}
	return &pubsub.SubscribeResponse{Events: b.ch}, nil
}

func (b *bus) actions() []entity.Action {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]entity.Action, len(b.published))
	for i, e := range b.published {
		out[i] = e.Action
	}
	return out
}

func (b *bus) has(a entity.Action) bool {
	for _, x := range b.actions() {
		if x == a {
			return true
		}
	}
	return false
}

// snapshots answers every event with its resource id, or fails.
type snapshots struct {
	err   error
	empty bool
}

func (s snapshots) Snapshot(_ context.Context, ev entity.CRUDEvent, ws model.Workspace) (string, any, error) {
	if s.err != nil {
		return "", nil, s.err
	}
	if s.empty {
		return "", nil, nil
	}
	return "thing", map[string]any{"id": ev.ResourceID, "owner": ws.ID}, nil
}

// clock is a settable time.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fixture struct {
	c     *controller
	repo  *repo
	bus   *bus
	clock *clock
	queue fq.FileQueue
}

func setup(t *testing.T) fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// Every pooled connection to ":memory:" is a database of its own.
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Workspace{}, &model.Webhook{}, &model.WebhookDelivery{}, &model.PanoDoc{}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.Workspace{
		{ID: wsID, UserID: owner, Name: "main"},
		{ID: forkID, UserID: owner, Name: "fork", ForkOfID: wsID},
		{ID: otherWS, UserID: stranger, Name: "theirs"},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close(context.Background()) })
	r := &repo{Repository: base.New(sqliteConn{db}), db: db, fail: map[string]error{}}
	b := &bus{ch: make(chan any)}
	clk := &clock{t: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	c := New(Params{
		Repository: r, Snapshots: snapshots{}, PubSub: b, IDGen: &ids{n: 100}, Queue: q, TokenKey: key,
		Settings: Settings{AllowPrivateNetworks: true, DeliveryRetention: defaultDeliveryRetention}, Now: clk.now,
	}).(*controller)
	// Every host but the test's own servers is an endpoint that verifies.
	c.client = &http.Client{Transport: echoTransport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Waits are instant: the clock is what moves.
	c.sleep = func(ctx context.Context, d time.Duration) bool {
		if d > 0 {
			clk.add(d)
		}
		return ctx.Err() == nil
	}
	return fixture{c: c, repo: r, bus: b, clock: clk, queue: q}
}

func ptr[T any](v T) *T { return &v }

// receiverHost names the test's own servers. A webhook may not name
// loopback, so they are addressed by it, and echoTransport takes it there.
const receiverHost = "receiver.test"

// asReceiver is a test server's URL, by receiverHost.
func asReceiver(u string) string {
	return strings.Replace(u, "127.0.0.1", receiverHost, 1)
}

// echoTransport answers a check with its challenge, and anything else with
// 204, except to receiverHost, which it reaches on loopback.
type echoTransport struct{}

func (echoTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == receiverHost {
		local := req.Clone(req.Context())
		local.URL.Host = "127.0.0.1:" + req.URL.Port()
		return http.DefaultTransport.RoundTrip(local)
	}
	return echo(req), nil
}

// echo answers a request as an endpoint that verifies does.
func echo(req *http.Request) *http.Response {
	var body struct {
		Type string            `json:"type"`
		Data map[string]string `json:"data"`
	}
	b, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(b, &body)
	if body.Type != VerificationEventType {
		return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: req}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"challenge":"` + body.Data["challenge"] + `"}`)), Header: http.Header{}, Request: req}
}

// create adds a webhook to the owner's workspace.
func (f fixture) create(t *testing.T, url string, events ...string) entity.Webhook {
	t.Helper()
	w, err := f.c.Create(context.Background(), owner, wsID, entity.WebhookRequest{URL: &url, Events: &events})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (f fixture) delivery(t *testing.T, id int64) model.WebhookDelivery {
	t.Helper()
	d, err := f.repo.Repository.GetWebhookDelivery(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f fixture) webhook(t *testing.T, id int64) model.Webhook {
	t.Helper()
	w, err := f.repo.Repository.GetWebhookByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// pop takes the next job off a tier's queue.
func (f fixture) pop(t *testing.T, tier int) (job, bool) {
	t.Helper()
	b, err := f.queue.Pop(context.Background(), uint8(tier+1))
	if errors.Is(err, fq.ErrEmpty) {
		return job{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	j, ok := decodeJob(b)
	if !ok {
		t.Fatalf("bad job %x", b)
	}
	return j, true
}
