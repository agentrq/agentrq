// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/event"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/mustafaturan/monoflake"
)

func (r *repo) GetHookRegistrationByID(ctx context.Context, id int64) (model.HookRegistration, error) {
	if err := r.err("GetHookRegistrationByID"); err != nil {
		return model.HookRegistration{}, err
	}
	return r.Repository.GetHookRegistrationByID(ctx, id)
}

func (r *repo) CreateHookDelivery(ctx context.Context, d model.HookDelivery) error {
	if err := r.err("CreateHookDelivery"); err != nil {
		return err
	}
	return r.Repository.CreateHookDelivery(ctx, d)
}

func (r *repo) CountQueuedHookDeliveries(ctx context.Context, id int64) (int64, error) {
	if err := r.err("CountQueuedHookDeliveries"); err != nil {
		return 0, err
	}
	return r.Repository.CountQueuedHookDeliveries(ctx, id)
}

func (r *repo) ListDueHookDeliveries(ctx context.Context, now time.Time, busy []int64, limit int) ([]model.DueHookDelivery, error) {
	if err := r.err("ListDueHookDeliveries"); err != nil {
		return nil, err
	}
	return r.Repository.ListDueHookDeliveries(ctx, now, busy, limit)
}

func (r *repo) ReleaseHookDelivery(ctx context.Context, id int64, claims int32, now time.Time) error {
	if err := r.err("ReleaseHookDelivery"); err != nil {
		return err
	}
	return r.Repository.ReleaseHookDelivery(ctx, id, claims, now)
}

func (r *repo) HoldHookDelivery(ctx context.Context, id int64, claims int32, until time.Time) error {
	if err := r.err("HoldHookDelivery"); err != nil {
		return err
	}
	return r.Repository.HoldHookDelivery(ctx, id, claims, until)
}

func (r *repo) PublishHookDelivery(ctx context.Context, d model.HookDelivery, tasks []model.Task) error {
	if err := r.err("PublishHookDelivery"); err != nil {
		return err
	}
	return r.Repository.PublishHookDelivery(ctx, d, tasks)
}

func (r *repo) ListHooksInUse(ctx context.Context, limit int) ([]model.Hook, error) {
	if err := r.err("ListHooksInUse"); err != nil {
		return nil, err
	}
	return r.Repository.ListHooksInUse(ctx, limit)
}

func (r *repo) ClaimHookDelivery(ctx context.Context, id int64, claims int32, now, until time.Time) (bool, error) {
	if err := r.err("ClaimHookDelivery"); err != nil {
		return false, err
	}
	return r.Repository.ClaimHookDelivery(ctx, id, claims, now, until)
}

func (r *repo) GetHookDelivery(ctx context.Context, id int64) (model.HookDelivery, error) {
	if err := r.err("GetHookDelivery"); err != nil {
		return model.HookDelivery{}, err
	}
	return r.Repository.GetHookDelivery(ctx, id)
}

func (r *repo) UpdateHookDelivery(ctx context.Context, d model.HookDelivery) error {
	if err := r.err("UpdateHookDelivery"); err != nil {
		return err
	}
	return r.Repository.UpdateHookDelivery(ctx, d)
}

func (r *repo) DeleteHookDelivery(ctx context.Context, d model.HookDelivery) error {
	if err := r.err("DeleteHookDelivery"); err != nil {
		return err
	}
	return r.Repository.DeleteHookDelivery(ctx, d)
}

func (r *repo) RouteHookDelivery(ctx context.Context, d model.HookDelivery, events []model.HookPendingEvent) ([]model.HookPendingEvent, error) {
	if err := r.err("RouteHookDelivery"); err != nil {
		return nil, err
	}
	return r.Repository.RouteHookDelivery(ctx, d, events)
}

func (r *repo) ListHookDeliveries(ctx context.Context, regID, userID, before int64, limit int) ([]model.HookDelivery, error) {
	if err := r.err("ListHookDeliveries"); err != nil {
		return nil, err
	}
	return r.Repository.ListHookDeliveries(ctx, regID, userID, before, limit)
}

func (r *repo) ListLatestHookDeliveries(ctx context.Context, userID int64) ([]model.HookDelivery, error) {
	if err := r.err("ListLatestHookDeliveries"); err != nil {
		return nil, err
	}
	return r.Repository.ListLatestHookDeliveries(ctx, userID)
}

func (r *repo) DeleteHookDeliveriesBefore(ctx context.Context, before time.Time) (int64, error) {
	if err := r.err("DeleteHookDeliveriesBefore"); err != nil {
		return 0, err
	}
	return r.Repository.DeleteHookDeliveriesBefore(ctx, before)
}

// firer makes a task of every event it is given, and the add-ons' work of
// the triggers in addOns. It records what was made: a task once announced.
type firer struct {
	mu     sync.Mutex
	next   int64
	err    error
	addOns []int64
	made   []int64
	told   []entity.EventPublishedPayload
	// makeErr is what every add-on's Make returns.
	makeErr error
	// during runs inside every add-on's Make.
	during func()
	// preparing runs inside every Prepare.
	preparing func()
}

func (f *firer) Prepare(_ context.Context, ev entity.EventPublishedPayload) ([]event.Work, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.preparing != nil {
		f.preparing()
	}
	if f.err != nil {
		return nil, f.err
	}
	f.next++
	task := entity.Task{ID: 9000 + f.next, UserID: user, Status: "notstarted", Body: ev.Payload}
	works := []event.Work{{TriggerID: 1, Task: &task, Announce: func(context.Context) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.told = append(f.told, ev)
	}}}
	for _, id := range f.addOns {
		works = append(works, event.Work{TriggerID: id, Make: func(context.Context) error {
			f.mu.Lock()
			f.made = append(f.made, id)
			during := f.during
			f.mu.Unlock()
			if during != nil {
				during()
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.makeErr
		}})
	}
	return works, nil
}

// fakeRunner loads the module, as the real one does on a miss, and answers
// with res and err. drain runs it from several workers at once, so mu guards
// what it records.
type fakeRunner struct {
	inspector
	mu         sync.Mutex
	res        hookrunner.Result
	err        error
	calls      int
	got        hookrunner.HandleInput
	wasm       []byte
	prepared   [][32]byte
	prepareErr error
	// preparing runs inside every Prepare.
	preparing func()
	// during runs once, inside the first call, as a slow run would let
	// another worker act.
	during func()
}

func (f *fakeRunner) Handle(ctx context.Context, mod hookrunner.Module, _ hookrunner.Manifest, in hookrunner.HandleInput) (hookrunner.Result, error) {
	f.mu.Lock()
	f.calls++
	f.got = in
	f.mu.Unlock()
	wasm, err := mod.Load(ctx)
	if err != nil {
		return hookrunner.Result{}, err
	}
	f.mu.Lock()
	f.wasm = wasm
	during := f.during
	f.during = nil
	f.mu.Unlock()
	if during != nil {
		during()
	}
	return f.res, f.err
}

func (f *fakeRunner) Prepare(ctx context.Context, mod hookrunner.Module) error {
	wasm, err := mod.Load(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepared, f.wasm = append(f.prepared, mod.SHA256), wasm
	if f.preparing != nil {
		f.preparing()
	}
	if f.prepareErr != nil {
		return f.prepareErr
	}
	return err
}

// shaOf is the digest a module of these bytes has.
func (f *fakeRunner) shaOf(wasm string) [32]byte { return sha256.Sum256([]byte(wasm)) }

type qFixture struct {
	regFixture
	run   *fakeRunner
	clock *time.Time
	reg   entity.HookRegistration
	token string
}

var start = time.Date(2026, 11, 12, 7, 0, 0, 0, time.UTC)

func qSetup(t *testing.T) qFixture {
	t.Helper()
	return qSetupOn(t, regSetup(t, false))
}

func qSetupOn(t *testing.T, f regFixture) qFixture {
	t.Helper()
	run := &fakeRunner{inspector: modules, res: hookrunner.Result{Accept: true}}
	clock := start
	f.c = New(Params{Repository: f.repo, Storage: f.blobs, Runner: run, IDGen: &ids{n: 1000}, Events: f.events, PubSub: f.pub, Firer: f.fire,
		TokenKey: key, BaseURL: "https://rq.example", DeliveryRetention: 24 * time.Hour, Now: func() time.Time { return clock }})
	reg := f.create(t)
	f.pub.got = nil
	return qFixture{regFixture: f, run: run, clock: &clock, reg: reg, token: reg.URLWithToken[strings.LastIndex(reg.URLWithToken, "=")+1:]}
}

func (f qFixture) ctl() *controller { return f.c.(*controller) }

func (f qFixture) incoming(token string) entity.HookIncoming {
	return entity.HookIncoming{RegistrationID: f.reg.ID, Token: token, Peer: "203.0.113.9", Method: "POST", Path: "/api/v1/hooks/in/x",
		Query: map[string][]string{"a": {"1"}}, Headers: map[string][]string{"x-github-event": {"workflow_run"}}, Body: []byte(`{"ok":true}`)}
}

func (f qFixture) receive(t *testing.T) int64 {
	t.Helper()
	id, err := f.c.Receive(context.Background(), f.incoming(f.token))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f qFixture) delivery(t *testing.T, id int64) model.HookDelivery {
	t.Helper()
	d, err := f.repo.Repository.GetHookDelivery(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// gone reports whether the delivery is no longer stored.
func (f qFixture) gone(t *testing.T, id int64) bool {
	t.Helper()
	_, err := f.repo.Repository.GetHookDelivery(context.Background(), id)
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		t.Fatal(err)
	}
	return err != nil
}

// published returns the events whose tasks were stored and told of, and the
// telemetry actions sent.
func (f qFixture) published() (events []entity.EventPublishedPayload, actions []entity.Action) {
	f.fire.mu.Lock()
	events = slices.Clone(f.fire.told)
	f.fire.mu.Unlock()
	f.pub.mu.Lock()
	defer f.pub.mu.Unlock()
	for _, req := range f.pub.got {
		if e, ok := req.Event.(entity.CRUDEvent); ok {
			actions = append(actions, e.Action)
		}
	}
	return events, actions
}

// tasks counts the tasks stored.
func (f qFixture) tasks(t *testing.T) (n int64) {
	t.Helper()
	if err := f.repo.db.Model(&model.Task{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// drain works everything that is due, and waits for it. Rounds are bounded, so
// a row that cannot be written does not keep a test going.
func (c *controller) drain(ctx context.Context) {
	for range 10 {
		if c.dispatch(ctx) == 0 {
			return
		}
		c.q.running.Wait()
	}
}

// another is a second instance on the same database, runner and topic.
func (f qFixture) another() *controller {
	c := f.ctl()
	return New(Params{Repository: f.repo, Storage: f.blobs, Runner: f.run, IDGen: c.ids, Events: f.events, PubSub: f.pub, Firer: f.fire,
		TokenKey: key, BaseURL: "https://rq.example", DeliveryRetention: c.retention, Now: c.now}).(*controller)
}

// outcomes returns the outcomes hook_receive was sent with, in order.
func (f qFixture) outcomes() (out []string) {
	f.pub.mu.Lock()
	defer f.pub.mu.Unlock()
	for _, req := range f.pub.got {
		if e, ok := req.Event.(entity.CRUDEvent); ok && e.Action == entity.ActionHookReceive {
			out = append(out, e.SubAction)
		}
	}
	return out
}

func TestReceiveQueuesARequest(t *testing.T) {
	f := qSetup(t)
	id := f.receive(t)
	d := f.delivery(t, id)
	var req hookrunner.Request
	_ = json.Unmarshal(d.Request, &req)
	if d.Status != model.HookDeliveryQueued || d.UserID != user || d.RegistrationID != f.reg.ID || !d.NextAttemptAt.Equal(start) ||
		req.Method != "POST" || string(req.Body) != `{"ok":true}` || req.Headers["x-github-event"][0] != "workflow_run" ||
		d.BodySHA256 != "4062edaf750fb8074e7e83e0c9028c94e32468a8b6f1614774328ef045150f93" || d.EventNames != "[]" {
		t.Errorf("delivery = %+v, request %+v", d, req)
	}
	// Counted once it ends, not as it arrives.
	if _, actions := f.published(); len(actions) != 0 {
		t.Errorf("telemetry = %v", actions)
	}
	select {
	case <-f.ctl().q.wake:
	default:
		t.Error("the workers were not woken")
	}
	// A second request finds the token remembered, and wakes nothing twice.
	f.receive(t)
	f.receive(t)
	if len(f.ctl().q.verified) != 1 || len(f.ctl().q.wake) != 1 {
		t.Errorf("verified %d, wake %d", len(f.ctl().q.verified), len(f.ctl().q.wake))
	}
}

func TestReceiveAnswersEveryRefusalAlike(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	other := f.incoming(f.token)
	other.RegistrationID = 999
	if _, err := f.c.Receive(ctx, other); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("no registration = %v", err)
	}
	if _, err := f.c.Receive(ctx, f.incoming("wrongtkn")); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("wrong token = %v", err)
	}
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.Receive(ctx, f.incoming(f.token)); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("turned off = %v", err)
	}

	big := f.incoming(f.token)
	big.Body = make([]byte, MaxRequestBodySize+1)
	_, err := f.c.Receive(ctx, big)
	wantHookError(t, err, entity.HookTooLarge, "over 1048576 bytes")
}

func TestReceiveComparesAHashForEveryRefusal(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	var hashes [][]byte
	compareHash = func(hash, token []byte) error {
		hashes = append(hashes, hash)
		return bcrypt.CompareHashAndPassword(hash, token)
	}
	t.Cleanup(func() { compareHash = bcrypt.CompareHashAndPassword })

	unknown := f.incoming(f.token)
	unknown.RegistrationID = 999
	_, _ = f.c.Receive(ctx, unknown)
	_, _ = f.c.Receive(ctx, f.incoming("wrongtkn"))
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	_, _ = f.c.Receive(ctx, f.incoming(f.token))

	stored := mustGet(t, f.regFixture, f.reg.ID).TokenHash
	want := []string{string(dummyHash()), stored, string(dummyHash())}
	if len(hashes) != len(want) {
		t.Fatalf("%d compares, want %d", len(hashes), len(want))
	}
	for i, h := range hashes {
		if string(h) != want[i] {
			t.Errorf("compare %d used the wrong hash", i)
		}
	}
	if cost, err := bcrypt.Cost(dummyHash()); err != nil || cost != bcrypt.DefaultCost {
		t.Errorf("dummy hash cost = %d, %v", cost, err)
	}
}

func TestReceiveThrottlesWrongTokens(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	for range maxTokenFailures - 1 {
		if _, err := f.c.Receive(ctx, f.incoming("wrongtkn")); !errors.Is(err, base.ErrNotFound) {
			t.Fatal(err)
		}
	}
	// The right token still passes until the limit is reached.
	f.receive(t)
	if _, err := f.c.Receive(ctx, f.incoming("wrongtkn")); !errors.Is(err, base.ErrNotFound) {
		t.Fatal(err)
	}
	_, err := f.c.Receive(ctx, f.incoming(f.token))
	wantHookError(t, err, entity.HookThrottled, "wrong token")

	// Another address is not held to this one's failures.
	in := f.incoming(f.token)
	in.Peer = "198.51.100.1"
	if _, err := f.c.Receive(ctx, in); err != nil {
		t.Errorf("another address = %v", err)
	}
	// A minute on, the address may try again.
	*f.clock = f.clock.Add(time.Minute)
	f.receive(t)
}

func TestReceiveThrottlesARegistration(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	for range maxRegistrationRequests {
		f.receive(t)
	}
	_, err := f.c.Receive(ctx, f.incoming(f.token))
	wantHookError(t, err, entity.HookThrottled, "too many requests to this hook URL")

	// A backlog: the minute passed, but too many are waiting.
	*f.clock = f.clock.Add(time.Minute)
	for i := range maxQueued - maxRegistrationRequests {
		d := model.HookDelivery{ID: int64(10000 + i), RegistrationID: f.reg.ID, UserID: user, ReceivedAt: start, Status: model.HookDeliveryQueued,
			NextAttemptAt: start, BodySHA256: "0", EventNames: "[]"}
		if err := f.repo.db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.c.Receive(ctx, f.incoming(f.token))
	wantHookError(t, err, entity.HookThrottled, "are waiting")
}

func TestReceiveFails(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"GetHookRegistrationByID", "CountQueuedHookDeliveries", "CreateHookDelivery"} {
		f := qSetup(t)
		f.repo.fail[method] = errBoom
		if _, err := f.c.Receive(ctx, f.incoming(f.token)); !errors.Is(err, errBoom) {
			t.Errorf("%s: err = %v", method, err)
		}
	}
}

func TestTokenMatchesForgetsWhenFull(t *testing.T) {
	f := qSetup(t)
	c := f.ctl()
	hash := mustGet(t, f.regFixture, f.reg.ID).TokenHash
	for i := range verifiedCap {
		c.q.verified[[32]byte{byte(i), byte(i >> 8)}] = struct{}{}
	}
	if !c.tokenMatches(hash, f.token) || len(c.q.verified) != 1 {
		t.Errorf("verified = %d", len(c.q.verified))
	}
	// A rotated token's hash is another key: the old token no longer passes.
	if _, err := f.c.RotateToken(context.Background(), user, f.reg.ID); err != nil {
		t.Fatal(err)
	}
	if c.tokenMatches(mustGet(t, f.regFixture, f.reg.ID).TokenHash, f.token) {
		t.Error("the old token still passes")
	}
}

func TestDeliveryPublished(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{
		{Name: "ci.failed", DedupKey: "run-1", Subject: "CI failed on main: test", Payload: `{"run":1}`, FAQ: []hookrunner.FAQ{{Q: "which branch?", A: "main"}}},
		{Name: "push", Payload: "pushed"},
		{Name: "ci.failed", DedupKey: "run-1", Payload: "the same run, sent twice"},
	}}
	id := f.receive(t)
	f.ctl().drain(ctx)

	d := f.delivery(t, id)
	if d.Status != model.HookDeliveryPublished || d.Request != nil || d.Pending != nil || d.EventNames != `["ci.failed","push"]` || d.Attempts != 1 || d.Error != "" {
		t.Errorf("delivery = %+v", d)
	}
	if f.run.got.RegistrationID != monoflake.ID(f.reg.ID).String() || f.run.got.Inputs["webhookSecret"] != "s3cret" ||
		string(f.run.got.Request.Body) != `{"ok":true}` || !f.run.got.Now.Equal(start) || string(f.run.wasm) != "github-1" {
		t.Errorf("hook input = %+v, module %q", f.run.got, f.run.wasm)
	}
	events, actions := f.published()
	if len(events) != 2 || events[0].EventID != ciFailed || events[0].Name != "event-500" || events[0].Payload != `{"run":1}` ||
		events[0].FAQ[0].A != "main" || events[1].EventID != pushed || events[1].Payload != "pushed" {
		t.Errorf("published = %+v", events)
	}
	if events[0].Subject != "CI failed on main: test" || events[1].Subject != "" {
		t.Errorf("the events were published with the subjects %q and %q, want the hook's %q and none", events[0].Subject, events[1].Subject, "CI failed on main: test")
	}
	if !slices.Equal(actions, []entity.Action{entity.ActionHookPublish, entity.ActionHookReceive}) || !slices.Equal(f.outcomes(), []string{"published"}) {
		t.Errorf("telemetry = %v, outcomes %v", actions, f.outcomes())
	}

	// The provider sends it again: the keyed event is a duplicate, the
	// other is published again.
	id = f.receive(t)
	f.ctl().drain(ctx)
	if d = f.delivery(t, id); d.Status != model.HookDeliveryPublished || d.EventNames != `["push"]` {
		t.Errorf("retry = %+v", d)
	}
	f.run.res.Events = f.run.res.Events[:1]
	id = f.receive(t)
	f.ctl().drain(ctx)
	if d = f.delivery(t, id); d.Status != model.HookDeliveryDuplicate || d.Request != nil {
		t.Errorf("duplicate = %+v", d)
	}
	if got := f.outcomes(); !slices.Equal(got, []string{"published", "published", "duplicate"}) {
		t.Errorf("outcomes = %v", got)
	}
}

// A hook is given only the inputs it declares: one an upgrade dropped stays
// stored until the registration is saved, but never reaches the hook.
func TestDeliveryGivesTheHookOnlyItsInputs(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	if _, err := f.c.UpgradeBuiltIn(ctx, f.github, []byte("github-no-branches")); err != nil {
		t.Fatal(err)
	}
	f.receive(t)
	f.ctl().drain(ctx)
	if f.run.calls != 1 || len(f.run.got.Inputs) != 1 || f.run.got.Inputs["webhookSecret"] != "s3cret" {
		t.Errorf("hook inputs = %v", f.run.got.Inputs)
	}
}

func TestDeliveryDecidedByTheHook(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		res    hookrunner.Result
		status int16
		reason string
		action entity.Action
	}{
		"rejected": {hookrunner.Result{Reason: "bad signature"}, model.HookDeliveryRejected, "bad signature", entity.ActionHookReject},
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			f.run.res = tc.res
			id := f.receive(t)
			f.ctl().drain(ctx)
			d := f.delivery(t, id)
			if d.Status != tc.status || d.Error != tc.reason || d.Request != nil {
				t.Errorf("delivery = %+v", d)
			}
			events, actions := f.published()
			if len(events) != 0 || (tc.action != 0) != slices.Contains(actions, tc.action) || !slices.Equal(f.outcomes(), []string{"rejected"}) {
				t.Errorf("published %v, telemetry %v, outcomes %v", events, actions, f.outcomes())
			}
		})
	}
}

// A delivery with nothing to fire is not kept, and counted as ignored.
func TestDeliveryIgnoredIsNotKept(t *testing.T) {
	ctx := context.Background()
	for name, res := range map[string]hookrunner.Result{
		"nothing to fire": {Accept: true, Reason: "a ping"},
		"nothing routed":  {Accept: true, Events: []hookrunner.EventOut{{Name: "release.published"}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			f.run.res = res
			id := f.receive(t)
			f.ctl().drain(ctx)
			if !f.gone(t, id) {
				t.Errorf("delivery kept: %+v", f.delivery(t, id))
			}
			ds, err := f.c.ListDeliveries(ctx, user, f.reg.ID, 0, 10)
			if err != nil || len(ds) != 0 {
				t.Errorf("log = %+v, %v", ds, err)
			}
			events, actions := f.published()
			if len(events) != 0 || !slices.Equal(actions, []entity.Action{entity.ActionHookReceive}) || !slices.Equal(f.outcomes(), []string{"ignored"}) {
				t.Errorf("published %v, telemetry %v, outcomes %v", events, actions, f.outcomes())
			}
		})
	}
}

func TestDeliveryFailsAtOnce(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		setup  func(f qFixture)
		reason string
	}{
		"a wrong answer":          {func(f qFixture) { f.run.err = &hookrunner.OutputError{} }, "hook output"},
		"a module that can't run": {func(f qFixture) { f.run.err = &hookrunner.InvalidModuleError{} }, "invalid hook"},
		"its hook off": {func(f qFixture) {
			if _, err := f.c.SetBuiltInEnabled(ctx, f.github, false); err != nil {
				panic(err)
			}
		}, "its hook is gone or turned off"},
		"its registration off": {func(f qFixture) {
			if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
				panic(err)
			}
		}, "its registration is turned off"},
		"its inputs unreadable": {func(f qFixture) { f.ctl().tokenKey = strings.Repeat("k", 32) }, "its inputs cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			id := f.receive(t)
			tc.setup(f)
			f.ctl().drain(ctx)
			d := f.delivery(t, id)
			if d.Status != model.HookDeliveryFailed || !strings.Contains(d.Error, tc.reason) || d.Request == nil || d.Attempts != 1 {
				t.Fatalf("delivery = %+v", d)
			}
			if got := f.outcomes(); !slices.Equal(got, []string{"failed"}) {
				t.Errorf("outcomes = %v", got)
			}
			ds, err := f.c.ListDeliveries(ctx, user, f.reg.ID, 0, 10)
			if err != nil || len(ds) != 1 || ds[0].Status != "failed" || !ds[0].Replayable || ds[0].EventNames == nil {
				t.Errorf("listed = %+v, %v", ds, err)
			}
		})
	}
}

func TestDeliveryWaitingOnARetryFailsOnceItsRegistrationIsOff(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.err = errBoom
	id := f.receive(t)
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryQueued || d.Attempts != 1 {
		t.Fatalf("first attempt = %+v", d)
	}
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	f.run.err = nil
	calls := f.run.calls
	*f.clock = f.clock.Add(backoff[0])
	f.ctl().drain(ctx)
	d := f.delivery(t, id)
	if d.Status != model.HookDeliveryFailed || d.Error != "its registration is turned off" || d.Attempts != 2 || d.Request == nil {
		t.Errorf("after turning it off = %+v", d)
	}
	if f.run.calls != calls {
		t.Error("the hook ran for a turned-off registration")
	}
	if events, _ := f.published(); len(events) != 0 {
		t.Errorf("published %v", events)
	}
}

func TestReplayRefusedWhileTheRegistrationIsOff(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.err = &hookrunner.OutputError{}
	id := f.receive(t)
	f.ctl().drain(ctx)
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	err := f.c.ReplayDelivery(ctx, user, f.reg.ID, id)
	wantHookError(t, err, entity.HookConflict, "turned off")
	if d := f.delivery(t, id); d.Status != model.HookDeliveryFailed || d.Attempts != 1 {
		t.Errorf("refused replay changed the delivery: %+v", d)
	}
	if err := f.c.ReplayDelivery(ctx, user+1, f.reg.ID, id); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("another account's registration = %v", err)
	}

	// Turned on again, it replays.
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if err := f.c.ReplayDelivery(ctx, user, f.reg.ID, id); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryRetriedThenFailed(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.err = errBoom
	id := f.receive(t)
	for i, wait := range backoff {
		f.ctl().drain(ctx)
		d := f.delivery(t, id)
		if d.Status != model.HookDeliveryQueued || d.Attempts != int16(i+1) || d.Error != "boom" || !d.NextAttemptAt.Equal(f.clock.Add(wait)) || d.Request == nil {
			t.Fatalf("attempt %d = %+v", i+1, d)
		}
		// Not due yet: nothing runs.
		calls := f.run.calls
		f.ctl().drain(ctx)
		if f.run.calls != calls {
			t.Fatalf("attempt %d ran before its time", i+1)
		}
		*f.clock = f.clock.Add(wait)
	}
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryFailed || d.Attempts != int16(len(backoff)+1) || d.Error != "boom" {
		t.Errorf("last = %+v", d)
	}

	// Replayed, it runs again, from its first attempt.
	f.run.err = nil
	if err := f.c.ReplayDelivery(ctx, user, f.reg.ID, id); err != nil {
		t.Fatal(err)
	}
	f.ctl().drain(ctx)
	if !f.gone(t, id) {
		t.Errorf("replayed = %+v", f.delivery(t, id))
	}
	if err := f.c.ReplayDelivery(ctx, user, f.reg.ID, id); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("replay of a deleted delivery = %v", err)
	}
}

func TestDeliveryRetriedOnAnInstanceError(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]func(f qFixture){
		"reading the registration": func(f qFixture) { f.repo.fail["GetHookRegistrationByID"] = errBoom },
		"reading the hook":         func(f qFixture) { f.repo.fail["GetHook"] = errBoom },
		"loading the module":       func(f qFixture) { clear(f.blobs.m) },
		"routing":                  func(f qFixture) { f.repo.fail["RouteHookDelivery"] = errBoom },
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push"}}}
			id := f.receive(t)
			setup(f)
			f.ctl().drain(ctx)
			if d := f.delivery(t, id); d.Status != model.HookDeliveryQueued || d.Attempts != 1 || d.Error != "boom" || d.Request == nil {
				t.Errorf("delivery = %+v", d)
			}
		})
	}
}

// A run that outlasts its lease loses the delivery to the worker that claims
// it next: its outcome is not written, and its events are not published again.
func TestDeliveryOutlastingItsLease(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		res hookrunner.Result
		err error
	}{
		"routed":  {res: hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}},
		"decided": {res: hookrunner.Result{Reason: "bad signature"}},
		"retried": {err: errBoom},
		"failed":  {err: &hookrunner.OutputError{}},
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			f.run.res, f.run.err = tc.res, tc.err
			id := f.receive(t)
			// Another worker claims it once the lease is over, and routes it.
			dispatched := make(chan struct{})
			f.run.during = func() {
				<-dispatched // the first is done reading the clock
				*f.clock = f.clock.Add(lease)
				res, err := f.run.res, f.run.err
				f.run.res, f.run.err = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}, nil
				f.another().drain(ctx)
				f.run.res, f.run.err = res, err
			}
			f.ctl().dispatch(ctx)
			close(dispatched)
			f.ctl().q.running.Wait()

			d := f.delivery(t, id)
			if d.Status != model.HookDeliveryPublished || d.Attempts != 2 || d.Error != "" {
				t.Errorf("delivery = %+v", d)
			}
			if events, _ := f.published(); len(events) != 1 {
				t.Errorf("published %d times", len(events))
			}
		})
	}
}

// A routed delivery whose worker died before publishing is published when
// its lease ends; one whose publish could not finish stays routed, with why,
// and is tried again later each time. Nothing is stored until all of it is.
func TestRoutedDeliveryRecovered(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}, {Name: "ci.failed", Payload: "c"}}}
	id := f.receive(t)
	left := func(wait time.Duration, why string) {
		t.Helper()
		d := f.delivery(t, id)
		if d.Status != model.HookDeliveryRouted || d.Pending == nil || !d.NextAttemptAt.Equal(f.clock.Add(wait)) || !strings.Contains(d.Error, why) {
			t.Fatalf("delivery = %+v", d)
		}
		if events, actions := f.published(); len(events) != 0 || f.tasks(t) != 0 || slices.Index(actions, entity.ActionHookPublish) >= 0 {
			t.Fatalf("published half: %v", events)
		}
	}

	f.events.getErr = errBoom
	f.ctl().drain(ctx)
	left(backoff[0], "its event could not be read")

	// Not before it is due.
	f.events.getErr = nil
	f.ctl().drain(ctx)
	if f.tasks(t) != 0 {
		t.Fatal("published before it was due")
	}
	*f.clock = f.clock.Add(backoff[0])
	f.fire.err = errBoom
	f.ctl().drain(ctx)
	left(backoff[1], "what its event sets off could not be read")

	*f.clock = f.clock.Add(backoff[1])
	f.fire.err = nil
	f.repo.fail["PublishHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	left(backoff[2], "its tasks could not be stored")

	delete(f.repo.fail, "PublishHookDelivery")
	*f.clock = f.clock.Add(backoff[2])
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished || d.Pending != nil || d.Error != "" {
		t.Errorf("recovered = %+v", d)
	}
	if events, actions := f.published(); len(events) != 2 || f.tasks(t) != 2 || slices.Index(actions, entity.ActionHookPublish) < 0 {
		t.Errorf("published %d, telemetry %v", len(events), actions)
	}
}

// However often the hook had to be run, or the delivery replayed, the first
// failed publish is retried soon; and no log line carries the error itself.
func TestAPublishIsSpacedOutByItsOwnFailures(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	if err := f.repo.db.Model(&model.HookDelivery{}).Where("id = ?", id).Update("claims", 40).Error; err != nil {
		t.Fatal(err)
	}
	f.repo.fail["PublishHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); !d.NextAttemptAt.Equal(start.Add(backoff[0])) || strings.Contains(d.Error, errBoom.Error()) {
		t.Errorf("delivery = %+v", d)
	}
	for range len(backoff) + 2 {
		*f.clock = f.clock.Add(backoff[len(backoff)-1])
		f.ctl().drain(ctx)
	}
	if d := f.delivery(t, id); !d.NextAttemptAt.Equal(f.clock.Add(backoff[len(backoff)-1])) {
		t.Errorf("delivery = %+v", d)
	}
}

// An add-on's work that fails as this instance stops is asked for again by
// the next; a refusal at any other time is not.
func TestAnAddOnFailingDuringAStopIsAskedAgain(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.fire.addOns, f.fire.makeErr = []int64{7}, errBoom
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	stopping, stop := context.WithCancel(ctx)
	f.fire.during = stop
	f.ctl().dispatch(stopping)
	f.ctl().q.running.Wait()
	d := f.delivery(t, id)
	var pending []model.HookPendingEvent
	_ = json.Unmarshal(d.Pending, &pending)
	if d.Status != model.HookDeliveryRouted || len(pending[0].Made) != 0 || !d.NextAttemptAt.Equal(start) || f.tasks(t) != 0 {
		t.Fatalf("delivery = %+v, pending %+v", d, pending)
	}

	// Refused while nothing is stopping: noted, and the tasks are stored.
	f.fire.during = nil
	f.ctl().drain(ctx)
	if d = f.delivery(t, id); d.Status != model.HookDeliveryPublished || f.tasks(t) != 1 || !slices.Equal(f.fire.made, []int64{7, 7}) {
		t.Errorf("delivery = %+v, made %v", d, f.fire.made)
	}
}

// The dispatcher may still be listing as a stop cuts a publish short. What is
// released then is the next server's, not this one's to take again.
func TestAStoppingServerDoesNotTakeBackWhatItReleased(t *testing.T) {
	onEachDB(t, func(t *testing.T, f qFixture) {
		ctx := context.Background()
		f.fire.addOns, f.fire.makeErr = []int64{7}, errBoom
		f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
		id := f.receive(t)
		stopping, stop := context.WithCancel(ctx)
		r := &listsLate{Repository: f.repo, t: t, listing: make(chan struct{}), released: make(chan struct{})}
		f.ctl().repo = r
		f.fire.during = func() { await(t, r.listing); stop() }
		f.ctl().dispatch(stopping)
		f.ctl().q.running.Wait()
		if d := f.delivery(t, id); d.Claims != 1 || !slices.Equal(f.fire.made, []int64{7}) {
			t.Fatalf("delivery = %+v, made %v", d, f.fire.made)
		}

		// The next server takes it at once.
		f.fire.during, f.fire.makeErr = nil, nil
		f.another().drain(ctx)
		if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished || f.tasks(t) != 1 || !slices.Equal(f.fire.made, []int64{7, 7}) {
			t.Errorf("delivery = %+v, %d tasks, made %v", d, f.tasks(t), f.fire.made)
		}
	})
}

// await waits for a step of an order a test forces, and fails the test rather
// than hang it when that step no longer happens.
func await(t *testing.T, step <-chan struct{}) {
	select {
	case <-step:
	case <-time.After(10 * time.Second):
		t.Error("the forced order did not happen")
	}
}

// listsLate holds the dispatcher's second list until a delivery has been
// released, as a dispatcher slower than its own worker would.
type listsLate struct {
	Repository
	t                 *testing.T
	lists             int // the dispatcher's alone
	listing, released chan struct{}
	once              sync.Once
}

func (r *listsLate) ListDueHookDeliveries(ctx context.Context, now time.Time, busy []int64, limit int) ([]model.DueHookDelivery, error) {
	if r.lists++; r.lists == 2 {
		close(r.listing)
		await(r.t, r.released)
	}
	return r.Repository.ListDueHookDeliveries(ctx, now, busy, limit)
}

func (r *listsLate) ReleaseHookDelivery(ctx context.Context, id int64, claims int32, now time.Time) error {
	err := r.Repository.ReleaseHookDelivery(ctx, id, claims, now)
	r.once.Do(func() { close(r.released) })
	return err
}

// A task that cannot be stored keeps the mark off too: a second try stores
// them all, once.
func TestPublishStoresTheTasksWithTheMarkOrNothing(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "1"}, {Name: "push", Payload: "2"}}}
	// The second task's id is taken.
	if err := f.repo.db.Create(&model.Task{ID: 9002}).Error; err != nil {
		t.Fatal(err)
	}
	id := f.receive(t)
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryRouted || f.tasks(t) != 1 {
		t.Fatalf("delivery = %+v, %d tasks", d, f.tasks(t))
	}
	*f.clock = f.clock.Add(backoff[0])
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished || f.tasks(t) != 3 {
		t.Errorf("delivery = %+v, %d tasks", d, f.tasks(t))
	}
}

// An add-on makes its work once, however often the delivery is tried.
func TestAddOnWorkIsMadeOnce(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.fire.addOns = []int64{7, 8}
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	f.repo.fail["PublishHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	var pending []model.HookPendingEvent
	_ = json.Unmarshal(f.delivery(t, id).Pending, &pending)
	if len(pending) != 1 || !slices.Equal(pending[0].Made, []int64{7, 8}) {
		t.Fatalf("pending = %+v", pending)
	}
	delete(f.repo.fail, "PublishHookDelivery")
	*f.clock = f.clock.Add(backoff[0])
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished || !slices.Equal(f.fire.made, []int64{7, 8}) || f.tasks(t) != 1 {
		t.Errorf("delivery = %+v, made %v", d, f.fire.made)
	}
}

// A note of an add-on's work that cannot be written stops there: another
// claim has it, or the lease brings it back.
func TestAddOnWorkThatCannotBeNoted(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.fire.addOns = []int64{7, 8}
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	f.repo.fail["UpdateHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryRouted || !slices.Equal(f.fire.made, []int64{7}) || f.tasks(t) != 0 {
		t.Errorf("delivery = %+v, made %v", d, f.fire.made)
	}
}

// A publish that another instance took over stores nothing.
func TestPublishOutlastingItsLease(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	f.ctl().repo = &stolen{Repository: f.repo, f: f}
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryRouted || f.tasks(t) != 0 {
		t.Errorf("delivery = %+v, %d tasks", d, f.tasks(t))
	}
}

// A worker whose lease ended as it routed leaves the delivery to the one that
// claimed it, whether that one has published it yet or not.
func TestADeliveryTakenOverAfterRoutingIsNotPublishedAgain(t *testing.T) {
	ctx := context.Background()
	for _, published := range []bool{false, true} {
		f := qSetup(t)
		f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
		id := f.receive(t)
		f.ctl().repo = &takenAfterRouting{Repository: f.repo, f: f, published: published}
		f.repo.fail["PublishHookDelivery"] = errBoom // a publish would leave its mark
		f.ctl().drain(ctx)
		want := int16(model.HookDeliveryRouted)
		if published {
			want = model.HookDeliveryPublished
		}
		if d := f.delivery(t, id); d.Status != want || d.Error != "" || f.tasks(t) != 0 {
			t.Errorf("published %v: delivery = %+v, %d tasks", published, d, f.tasks(t))
		}
	}
}

type takenAfterRouting struct {
	Repository
	f         qFixture
	published bool
}

func (r *takenAfterRouting) RouteHookDelivery(ctx context.Context, d model.HookDelivery, events []model.HookPendingEvent) ([]model.HookPendingEvent, error) {
	kept, err := r.Repository.RouteHookDelivery(ctx, d, events)
	later := r.f.clock.Add(lease)
	if ok, cerr := r.Repository.ClaimRoutedHookDelivery(ctx, d.ID, d.Claims, later, later.Add(lease)); !ok || cerr != nil {
		return nil, errBoom
	}
	if r.published {
		d, gerr := r.Repository.GetHookDelivery(ctx, d.ID)
		if gerr != nil {
			return nil, gerr
		}
		d.Status, d.Pending = model.HookDeliveryPublished, nil
		if uerr := r.Repository.UpdateHookDelivery(ctx, d); uerr != nil {
			return nil, uerr
		}
	}
	return kept, err
}

// A worker that stalls past its lease before its first read works nothing:
// the read would carry the new claim.
func TestAWorkerThatLostItsClaimBeforeReadingDoesNothing(t *testing.T) {
	ctx := context.Background()
	for _, routed := range []bool{false, true} {
		f := qSetup(t)
		f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
		id := f.receive(t)
		if routed {
			f.repo.fail["PublishHookDelivery"] = errBoom
			f.ctl().drain(ctx)
			delete(f.repo.fail, "PublishHookDelivery")
			*f.clock = f.clock.Add(backoff[0])
		}
		before := f.delivery(t, id)
		runs := f.run.calls
		f.ctl().repo = &takenBeforeReading{Repository: f.repo, f: f}
		f.ctl().drain(ctx)
		if d := f.delivery(t, id); d.Claims != before.Claims+2 || d.Status == model.HookDeliveryPublished || f.tasks(t) != 0 || f.run.calls != runs || d.Error != before.Error {
			t.Errorf("routed %v: delivery = %+v, %d tasks, %d runs", routed, d, f.tasks(t), f.run.calls-runs)
		}
	}
}

type takenBeforeReading struct {
	Repository
	f qFixture
}

func (r *takenBeforeReading) GetHookDelivery(ctx context.Context, id int64) (model.HookDelivery, error) {
	later := r.f.clock.Add(lease)
	claim := r.Repository.ClaimHookDelivery
	d, err := r.Repository.GetHookDelivery(ctx, id)
	if err != nil {
		return d, err
	}
	if d.Status == model.HookDeliveryRouted {
		claim = r.Repository.ClaimRoutedHookDelivery
	}
	if ok, err := claim(ctx, id, d.Claims, later, later.Add(lease)); !ok || err != nil {
		return model.HookDelivery{}, errBoom
	}
	return r.Repository.GetHookDelivery(ctx, id)
}

// stolen claims a delivery again just before it is published.
type stolen struct {
	Repository
	f qFixture
}

func (s *stolen) PublishHookDelivery(ctx context.Context, d model.HookDelivery, tasks []model.Task) error {
	later := s.f.clock.Add(lease)
	if ok, err := s.Repository.ClaimRoutedHookDelivery(ctx, d.ID, d.Claims, later, later.Add(lease)); !ok || err != nil {
		return errBoom
	}
	return s.Repository.PublishHookDelivery(ctx, d, tasks)
}

func TestPublishSkipsAnEventGone(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	id := f.receive(t)
	// The event is deleted after it was routed.
	d := f.delivery(t, id)
	pending, _ := json.Marshal([]model.HookPendingEvent{{HookEvent: "push", EventID: 777}, {HookEvent: "push", EventID: pushed}})
	d.Status, d.Pending, d.NextAttemptAt = model.HookDeliveryRouted, pending, start
	if err := f.repo.Repository.UpdateHookDelivery(ctx, d); err != nil {
		t.Fatal(err)
	}
	f.ctl().drain(ctx)
	events, _ := f.published()
	if d = f.delivery(t, id); d.Status != model.HookDeliveryPublished || len(events) != 1 || events[0].EventID != pushed {
		t.Errorf("delivery = %+v, published %+v", d, events)
	}
}

func TestDrainSurvivesTheRepository(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"ListDueHookDeliveries", "ClaimHookDelivery", "GetHookDelivery"} {
		f := qSetup(t)
		id := f.receive(t)
		f.repo.fail[method] = errBoom
		f.ctl().drain(ctx)
		if f.run.calls != 0 {
			t.Errorf("%s: the hook ran", method)
		}
		if d := f.delivery(t, id); d.Status != model.HookDeliveryQueued && d.Status != model.HookDeliveryProcessing {
			t.Errorf("%s: delivery = %+v", method, d)
		}
	}
	// A failed write of the outcome is logged; the lease brings it back.
	f := qSetup(t)
	id := f.receive(t)
	f.repo.fail["DeleteHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryProcessing {
		t.Errorf("delivery = %+v", d)
	}
	if outcomes := f.outcomes(); len(outcomes) != 0 {
		t.Errorf("counted before it was deleted: %v", outcomes)
	}
	// A routed delivery that cannot be read is left for its lease.
	f = qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push"}}}
	id = f.receive(t)
	calls := 0
	f.ctl().repo = &failNthDelivery{Repository: f.repo, n: 2, calls: &calls}
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryRouted {
		t.Errorf("delivery = %+v", d)
	}
}

// failNthDelivery fails the nth GetHookDelivery.
type failNthDelivery struct {
	Repository
	n     int
	calls *int
}

func (f *failNthDelivery) GetHookDelivery(ctx context.Context, id int64) (model.HookDelivery, error) {
	*f.calls++
	if *f.calls == f.n {
		return model.HookDelivery{}, errBoom
	}
	return f.Repository.GetHookDelivery(ctx, id)
}

func TestDrainTakesEveryDelivery(t *testing.T) {
	f := qSetup(t)
	ids := make([]int64, 2*workers+3)
	for i := range ids {
		ids[i] = f.receive(t)
	}
	f.ctl().drain(context.Background())
	for _, id := range ids {
		if !f.gone(t, id) {
			t.Fatalf("%d = %+v", id, f.delivery(t, id))
		}
	}
	// Claimed already: another worker's, left alone.
	if f.ctl().claim(context.Background(), model.DueHookDelivery{ID: ids[0], Status: model.HookDeliveryQueued}) {
		t.Error("claimed a delivery that is gone")
	}
}

// One hook has at most perHook deliveries at work, so while they all wait
// another hook's is still taken, and every worker freed takes the next.
func TestASlowHookLeavesRoomForTheOthers(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	other, err := f.c.SetBuiltInEnabled(ctx, f.generic, true)
	if err != nil {
		t.Fatal(err)
	}
	slowHook, block := f.run, make(chan struct{})
	gate := &gatedRunner{Runner: slowHook, slow: slowHook.shaOf("github-1"), block: block, ran: make(chan string, 100)}
	f.ctl().runner = gate
	for range workers + 2 {
		f.receive(t)
	}
	otherReg, err := f.c.CreateRegistration(ctx, user, entity.HookRegistrationRequest{HookID: other.ID, Name: ptr("other"), Inputs: map[string]any{"webhookSecret": "s"}})
	if err != nil {
		t.Fatal(err)
	}
	token := otherReg.URLWithToken[strings.LastIndex(otherReg.URLWithToken, "=")+1:]
	in := f.incoming(token)
	in.RegistrationID = otherReg.ID
	id, err := f.c.Receive(ctx, in)
	if err != nil {
		t.Fatal(err)
	}

	if n := f.ctl().dispatch(ctx); n != perHook+1 {
		t.Errorf("started %d, want %d", n, perHook+1)
	}
	// The other hook's runs while the slow one's are all still at work.
	deadline := time.After(5 * time.Second)
	for !f.gone(t, id) {
		select {
		case <-deadline:
			t.Fatal("the other hook waited")
		case <-time.After(5 * time.Millisecond):
		}
	}
	// With every worker busy, nothing is even listed.
	held := func(n int) {
		f.ctl().q.mu.Lock()
		defer f.ctl().q.mu.Unlock()
		f.ctl().q.busy += n
	}
	held(workers)
	if n := f.ctl().dispatch(ctx); n != 0 {
		t.Errorf("started %d with no room", n)
	}
	held(-workers)
	close(block)
	f.ctl().q.running.Wait()
	f.ctl().drain(ctx)
	if free, full := f.ctl().q.room(); free != workers || len(full) != 0 {
		t.Errorf("room = %d, %v", free, full)
	}
}

// gatedRunner holds the runs of one module until block is closed.
type gatedRunner struct {
	Runner
	slow  [32]byte
	block chan struct{}
	ran   chan string
}

func (g *gatedRunner) Handle(ctx context.Context, mod hookrunner.Module, m hookrunner.Manifest, in hookrunner.HandleInput) (hookrunner.Result, error) {
	if mod.SHA256 == g.slow {
		select {
		case <-g.block:
		case <-ctx.Done():
			return hookrunner.Result{}, ctx.Err()
		}
	}
	return g.Runner.Handle(ctx, mod, m, in)
}

// A stop cuts a hook short and leaves its delivery due at once, the attempt
// not counted; a routed one is released too.
func TestStopReleasesWhatItCutShort(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	gate := &gatedRunner{Runner: f.run, slow: f.run.shaOf("github-1"), block: make(chan struct{})}
	f.ctl().runner = gate
	id := f.receive(t)
	f.c.Stop(ctx) // not started: nothing to stop
	f.c.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for f.delivery(t, id).Status != model.HookDeliveryProcessing {
		if time.Now().After(deadline) {
			t.Fatal("not taken")
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.c.Stop(ctx)
	d := f.delivery(t, id)
	if d.Status != model.HookDeliveryQueued || d.Attempts != 0 || !d.NextAttemptAt.Equal(start) {
		t.Errorf("delivery = %+v", d)
	}

	// A release that fails is left to the lease.
	f.repo.fail["ReleaseHookDelivery"] = errBoom
	f.c.Start(ctx)
	for f.delivery(t, id).Status != model.HookDeliveryProcessing {
		time.Sleep(5 * time.Millisecond)
	}
	f.c.Stop(ctx)
	if d = f.delivery(t, id); d.Status != model.HookDeliveryProcessing {
		t.Errorf("delivery = %+v", d)
	}
}

// Stop gives up waiting when its context ends.
func TestStopWaitsOnlyAsLongAsItMay(t *testing.T) {
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
	f.fire.addOns = []int64{7}
	in, block := make(chan struct{}), make(chan struct{})
	f.fire.during = func() { close(in); <-block }
	f.receive(t)
	f.c.Start(context.Background())
	<-in
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.c.Stop(ctx)
	close(block)
	f.c.Stop(context.Background())
	if f.tasks(t) != 1 {
		t.Errorf("%d tasks: what was publishing finishes", f.tasks(t))
	}
}

// The hooks in use are compiled at the start, the accounts' own only while
// they may run.
func TestWarmCompilesTheHooksInUse(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.ctl().warm(ctx)
	if got := f.run.prepared; len(got) != 1 || got[0] != f.run.shaOf("github-1") || string(f.run.wasm) != "github-1" {
		t.Errorf("prepared %d, module %q", len(got), f.run.wasm)
	}
	// An account's own hook, which may not run here.
	if err := f.repo.db.Model(&model.Hook{}).Where("id = ?", f.github).Update("user_id", user).Error; err != nil {
		t.Fatal(err)
	}
	f.ctl().warm(ctx)
	if len(f.run.prepared) != 1 {
		t.Error("compiled a hook that may not run")
	}
	f.ctl().allowUserHooks = true
	f.run.prepareErr = errBoom
	f.ctl().warm(ctx) // logged
	done, cancel := context.WithCancel(ctx)
	cancel()
	f.ctl().warm(done)
	f.repo.fail["ListHooksInUse"] = errBoom
	f.ctl().warm(ctx)
	delete(f.repo.fail, "ListHooksInUse")
	// A stop in the middle of a compile ends the warming.
	stopped, stop := context.WithCancel(ctx)
	f.run.preparing = stop
	f.ctl().warm(stopped)
}

func TestStartWorksTheQueueAndSweeps(t *testing.T) {
	f := qSetup(t)
	old := f.receive(t)
	if err := f.repo.db.Model(&model.HookDelivery{}).Where("id = ?", old).
		Updates(map[string]any{"received_at": start.Add(-48 * time.Hour), "status": model.HookDeliveryPublished}).Error; err != nil {
		t.Fatal(err)
	}
	id := f.receive(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.c.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int64
		f.repo.db.Model(&model.HookDelivery{}).Where("id = ?", old).Count(&n)
		if f.gone(t, id) && n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the queue was not worked, or not swept")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Woken by a new request.
	id = f.receive(t)
	for !f.gone(t, id) {
		if time.Now().After(deadline) {
			t.Fatal("a new request was not worked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	f.repo.fail["DeleteHookDeliveriesBefore"] = errBoom
	f.ctl().sweep(context.Background()) // logged
}

func TestListDeliveries(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push"}}}
	first := f.receive(t)
	f.ctl().drain(ctx)
	second := f.receive(t)

	ds, err := f.c.ListDeliveries(ctx, user, f.reg.ID, 0, 10)
	if err != nil || len(ds) != 2 || ds[0].ID != second || ds[0].Status != "queued" || ds[1].ID != first ||
		ds[1].Status != "published" || !slices.Equal(ds[1].EventNames, []string{"push"}) || ds[1].Replayable || ds[1].Attempts != 1 {
		t.Errorf("list = %+v, %v", ds, err)
	}
	if ds, err = f.c.ListDeliveries(ctx, user, f.reg.ID, second, 10); err != nil || len(ds) != 1 || ds[0].ID != first {
		t.Errorf("page = %+v, %v", ds, err)
	}
	if _, err := f.c.ListDeliveries(ctx, user+1, f.reg.ID, 0, 10); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("another account's = %v", err)
	}
	f.repo.fail["ListHookDeliveries"] = errBoom
	if _, err := f.c.ListDeliveries(ctx, user, f.reg.ID, 0, 10); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestWindowsDropEndedOnesWhenMany(t *testing.T) {
	w := newWindows(1, time.Minute)
	for i := range verifiedCap {
		w.m[string(rune(i))] = &window{start: start.Add(-time.Hour), n: 1}
	}
	w.m["live"] = &window{start: start, n: 1}
	if !w.add("new", start) || w.add("new", start) || !w.full("live", start) || len(w.m) != 2 {
		t.Errorf("windows = %d", len(w.m))
	}
}
