// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/event"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
)

const (
	// maxTokenFailures is how many requests with a wrong token, or to no
	// registration, an address may send in a minute before it is refused
	// without the bcrypt compare, which is what costs.
	maxTokenFailures = 10
	// maxRegistrationRequests is how many requests one registration takes in
	// a minute, so one noisy repository cannot flood the account's tasks.
	maxRegistrationRequests = 120
	// maxQueued is how many of a registration's requests may wait, so a
	// flood cannot fill the database.
	maxQueued = 1000

	// lease is how long a worker owns a delivery it claimed; a crashed
	// worker's is claimed again after it.
	lease        = time.Minute
	pollInterval = 5 * time.Second
	sweepEvery   = time.Hour
	// workers is how many deliveries an instance works at once, and perHook
	// how many of one hook's, so that a slow one leaves room for the others.
	workers = 8
	perHook = 4
	// warmHooks is how many hooks are compiled at the start.
	warmHooks = 16
	// verifiedCap bounds the remembered token checks.
	verifiedCap = 4096
)

// backoff is the wait after each failed attempt; past the last, the delivery
// fails. A hook's own wrong answer fails at once: it would give it again.
var backoff = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

var statusNames = map[int16]string{
	model.HookDeliveryQueued: "queued", model.HookDeliveryProcessing: "processing", model.HookDeliveryRouted: "routed",
	model.HookDeliveryPublished: "published", model.HookDeliveryRejected: "rejected", model.HookDeliveryIgnored: "ignored",
	model.HookDeliveryDuplicate: "duplicate", model.HookDeliveryFailed: "failed",
}

// queue is the ingress's and the workers' state on this instance.
type queue struct {
	wake     chan struct{}
	failures *windows
	requests *windows

	// running are the goroutines Stop waits for.
	running sync.WaitGroup
	// cancel ends the workers Start runs.
	cancel context.CancelFunc

	mu sync.Mutex
	// busy counts the deliveries at work, and byHook those of each hook.
	busy   int
	byHook map[int64]int
	// verified remembers token checks that passed, by the stored hash and
	// the token, so a rotation, which changes the hash, forgets them.
	verified map[[32]byte]struct{}
}

func newQueue() *queue {
	return &queue{
		wake:     make(chan struct{}, 1),
		failures: newWindows(maxTokenFailures, time.Minute),
		requests: newWindows(maxRegistrationRequests, time.Minute),
		verified: map[[32]byte]struct{}{},
		byHook:   map[int64]int{},
	}
}

// room is how many more deliveries may be taken, and the hooks that may have
// no more at work.
func (q *queue) room() (free int, full []int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, n := range q.byHook {
		if n >= perHook {
			full = append(full, id)
		}
	}
	return workers - q.busy, full
}

// take holds a worker for one of a hook's deliveries, if one may be had.
func (q *queue) take(hookID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.busy >= workers || q.byHook[hookID] >= perHook {
		return false
	}
	q.busy++
	q.byHook[hookID]++
	return true
}

func (q *queue) give(hookID int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.busy--
	if q.byHook[hookID]--; q.byHook[hookID] == 0 {
		delete(q.byHook, hookID)
	}
}

// compareHash is bcrypt's compare; a test counts its calls.
var compareHash = bcrypt.CompareHashAndPassword

// dummyHash is what a request to no live registration is compared with, at the
// tokens' own cost.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("agentrq-no-registration"), bcrypt.DefaultCost)
	return h
})

func throttled(format string, a ...any) error {
	return &entity.HookError{Kind: entity.HookThrottled, Message: fmt.Sprintf(format, a...)}
}

// refusedRequest starts the audit line of a request to a hook URL refused for
// reason. The client never learns the reason; the log does.
func refusedRequest(in entity.HookIncoming, reason string) *zerolog.Event {
	return audit.ClientFailure(in.Peer, audit.AccountHookRequestReceive, audit.ActorService, audit.RequestSourceWebhook, reason).
		Str("registration_id", monoflake.ID(in.RegistrationID).String())
}

// Receive checks a request to a hook URL and queues it, returning the
// delivery's id. An unknown or turned off registration and a wrong token are
// all ErrNotFound, so a guessed id tells nothing.
func (c *controller) Receive(ctx context.Context, in entity.HookIncoming) (int64, error) {
	if len(in.Body) > MaxRequestBodySize {
		return 0, &entity.HookError{Kind: entity.HookTooLarge, Message: fmt.Sprintf("the body is over %d bytes", MaxRequestBodySize)}
	}
	now := c.now()
	if c.q.failures.full(in.Peer, now) {
		refusedRequest(in, "rate_limited").Msg("hook request refused")
		return 0, throttled("too many requests with a wrong token")
	}
	reg, err := c.repo.GetHookRegistrationByID(ctx, in.RegistrationID)
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		return 0, err
	}
	if err != nil || !reg.Enabled {
		// The compare a live id would cost, so the time tells nothing either.
		_ = compareHash(dummyHash(), []byte(in.Token))
		c.q.failures.add(in.Peer, now)
		refusedRequest(in, "unknown_registration").Msg("hook request refused")
		return 0, base.ErrNotFound
	}
	if !c.tokenMatches(reg.TokenHash, in.Token) {
		c.q.failures.add(in.Peer, now)
		refusedRequest(in, "invalid_token").Str("user_id", monoflake.ID(reg.UserID).String()).Msg("hook request refused")
		return 0, base.ErrNotFound
	}
	// Told only to who has the token.
	if c.accountClosed(reg.UserID) {
		refusedRequest(in, "account_closed").Str("user_id", monoflake.ID(reg.UserID).String()).Msg("hook request refused")
		return 0, &entity.HookError{Kind: entity.HookForbidden, Message: "the account is closed"}
	}
	if !c.q.requests.add(monoflake.ID(reg.ID).String(), now) {
		return 0, throttled("too many requests to this hook URL")
	}
	queued, err := c.repo.CountQueuedHookDeliveries(ctx, reg.ID)
	if err != nil {
		return 0, err
	}
	if queued >= maxQueued {
		return 0, throttled("too many requests to this hook URL are waiting")
	}
	raw, _ := json.Marshal(hookrunner.Request{Method: in.Method, Path: in.Path, Query: in.Query, Headers: in.Headers, Body: in.Body}) // plain data
	sum := sha256.Sum256(in.Body)
	d := model.HookDelivery{
		ID: c.ids.NextID(), RegistrationID: reg.ID, UserID: reg.UserID, ReceivedAt: now, Status: model.HookDeliveryQueued,
		NextAttemptAt: now, Request: raw, BodySHA256: hex.EncodeToString(sum[:]), EventNames: "[]",
	}
	if err := c.repo.CreateHookDelivery(ctx, d); err != nil {
		return 0, err
	}
	// Accepted: a provider's request, which no session carries, so the owner
	// is named here. Its body is the provider's content: only its digest is.
	audit.Success(audit.AccountHookRequestReceive, audit.ActorService, audit.RequestSourceWebhook).Str("ip", in.Peer).
		Str("user_id", monoflake.ID(reg.UserID).String()).Str("registration_id", monoflake.ID(reg.ID).String()).
		Str("delivery_id", monoflake.ID(d.ID).String()).Msg("hook request accepted")
	c.nudge()
	return d.ID, nil
}

// tokenMatches compares a token with its bcrypt hash, remembering a match:
// the compare is slow on purpose, and a provider sends many requests.
func (c *controller) tokenMatches(hash, token string) bool {
	key := sha256.Sum256([]byte(hash + "\x00" + token))
	c.q.mu.Lock()
	_, ok := c.q.verified[key]
	c.q.mu.Unlock()
	if ok {
		return true
	}
	if compareHash([]byte(hash), []byte(token)) != nil {
		return false
	}
	c.q.mu.Lock()
	if len(c.q.verified) >= verifiedCap {
		clear(c.q.verified)
	}
	c.q.verified[key] = struct{}{}
	c.q.mu.Unlock()
	return true
}

func (c *controller) nudge() {
	select {
	case c.q.wake <- struct{}{}:
	default:
	}
}

// ListDeliveries returns a page of a registration's log, newest first.
func (c *controller) ListDeliveries(ctx context.Context, userID, registrationID, beforeID int64, limit int) ([]entity.HookDelivery, error) {
	if _, err := c.repo.GetHookRegistration(ctx, registrationID, userID); err != nil {
		return nil, err
	}
	ds, err := c.repo.ListHookDeliveries(ctx, registrationID, userID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]entity.HookDelivery, len(ds))
	for i, d := range ds {
		out[i] = deliveryEntity(d)
	}
	return out, nil
}

// deliveryEntity is a delivery as its log shows it.
func deliveryEntity(d model.HookDelivery) entity.HookDelivery {
	names := []string{}
	_ = json.Unmarshal([]byte(d.EventNames), &names) // written by the queue
	return entity.HookDelivery{
		ID: d.ID, RegistrationID: d.RegistrationID, ReceivedAt: d.ReceivedAt, Status: statusNames[d.Status],
		Attempts: int(d.Attempts), EventNames: names, Error: d.Error, DurationMs: int(d.DurationMs),
		Replayable: d.Status == model.HookDeliveryFailed,
	}
}

// ReplayDelivery queues a failed delivery again, unless its registration is
// turned off.
func (c *controller) ReplayDelivery(ctx context.Context, userID, registrationID, id int64) error {
	reg, err := c.repo.GetHookRegistration(ctx, registrationID, userID)
	if err != nil {
		return err
	}
	if !reg.Enabled {
		return &entity.HookError{Kind: entity.HookConflict, Message: "the registration is turned off; turn it on to replay its deliveries"}
	}
	if err := c.repo.ReplayHookDelivery(ctx, id, registrationID, userID, c.now()); err != nil {
		return err
	}
	c.nudge()
	return nil
}

// Start runs this instance's workers, and the sweep that deletes deliveries
// past the retention, until ctx ends or Stop is called.
func (c *controller) Start(ctx context.Context) {
	ctx, c.q.cancel = context.WithCancel(ctx)
	c.q.running.Add(2)
	go func() {
		defer c.q.running.Done()
		t := time.NewTicker(pollInterval)
		defer t.Stop()
		for {
			c.dispatch(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-c.q.wake:
			}
		}
	}()
	go func() {
		defer c.q.running.Done()
		t := time.NewTicker(sweepEvery)
		defer t.Stop()
		for {
			c.sweep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	// Not waited for: a compile cannot be cut short, and writes nothing.
	go c.warm(ctx)
}

// Stop ends the workers and waits for them until ctx ends. A hook still
// compiling or running is cut short and its delivery released; one already
// publishing finishes.
func (c *controller) Stop(ctx context.Context) {
	if c.q.cancel == nil {
		return
	}
	c.q.cancel()
	done := make(chan struct{})
	go func() {
		c.q.running.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		zlog.Warn().Msg("hooks: stopped with deliveries still in work")
	}
}

// warm compiles the hooks in use, one at a time, so that their first request
// after a start does not wait for it.
func (c *controller) warm(ctx context.Context) {
	defer recovery.Log("hooks: compiling the hooks in use")
	hooks, err := c.repo.ListHooksInUse(ctx, warmHooks)
	if err != nil {
		zlog.Warn().Err(err).Msg("hooks: list hooks to compile")
		return
	}
	for _, h := range hooks {
		if h.UserID != builtIn && !c.allowUserHooks {
			continue
		}
		if err := c.runner.Prepare(ctx, c.moduleOf(h)); err != nil {
			if ctx.Err() != nil {
				return
			}
			zlog.Warn().Err(err).Int64("hook", h.ID).Msg("hooks: compile")
		}
	}
}

// moduleOf is a stored hook's module, as the runner takes it.
func (c *controller) moduleOf(h model.Hook) hookrunner.Module {
	var sum [32]byte
	_, _ = hex.Decode(sum[:], []byte(h.SHA256)) // written by the upload, from a digest
	return hookrunner.Module{SHA256: sum, Load: func(context.Context) ([]byte, error) {
		return c.blobs.LoadRaw(h.BlobKey)
	}}
}

func (c *controller) sweep(ctx context.Context) {
	defer recovery.Log("hooks: deleting old deliveries")
	n, err := c.repo.DeleteHookDeliveriesBefore(ctx, c.now().Add(-c.retention))
	if err != nil {
		zlog.Error().Err(err).Msg("hooks: delete old deliveries")
	}
	// The deliveries are gone even when their dedup keys were not.
	if n > 0 {
		audit.SuccessFromContext(ctx, audit.AccountHookDeliverySweep).Int64("deleted", n).Msg("old hook deliveries deleted")
	}
}

// dispatch starts a worker for every delivery that is due while there is room,
// and returns how many it started. A worker that ends wakes it again, so none
// waits for another's. A delivery is claimed here, before its worker starts,
// so the next list does not return it.
func (c *controller) dispatch(ctx context.Context) (started int) {
	defer recovery.Log("hooks: listing due deliveries")
	for ctx.Err() == nil {
		free, full := c.q.room()
		if free <= 0 {
			break
		}
		// Not cut short by a stop, which would only log a failed query.
		due, err := c.repo.ListDueHookDeliveries(context.WithoutCancel(ctx), c.now(), full, free)
		if err != nil {
			zlog.Error().Err(err).Msg("hooks: list due deliveries")
			break
		}
		// Asked again after the list: what a stop has released since the
		// check above is listed, and is the next server's to take.
		if ctx.Err() != nil {
			break
		}
		n := 0
		for _, d := range due {
			if !c.q.take(d.HookID) {
				continue
			}
			// Before the claim, whose lease would run out in maintenance.
			end, ok := writepass.Begin(ctx)
			if !ok || !c.claim(context.WithoutCancel(ctx), d) {
				if ok {
					end()
				}
				c.q.give(d.HookID)
				continue
			}
			n++
			c.q.running.Add(1)
			go func() {
				defer func() { end(); c.q.give(d.HookID); c.q.running.Done(); c.nudge() }()
				defer recovery.Log("hooks: working a delivery")
				c.work(ctx, d)
			}()
		}
		started += n
		// Nothing taken: none is due, or none of these can be.
		if n == 0 {
			break
		}
	}
	return started
}

// claim takes a delivery for this instance until the lease ends. A panic
// leaves it false, so dispatch gives the worker back.
func (c *controller) claim(ctx context.Context, d model.DueHookDelivery) bool {
	defer recovery.Log("hooks: claiming a delivery")
	now := c.now()
	claim := c.repo.ClaimHookDelivery
	if d.Status == model.HookDeliveryRouted {
		claim = c.repo.ClaimRoutedHookDelivery
	}
	ok, err := claim(ctx, d.ID, d.Claims, now, now.Add(lease))
	if err != nil {
		zlog.Error().Err(err).Int64("delivery", d.ID).Msg("hooks: claim")
	}
	return ok
}

// work takes a claimed delivery a step on: a routed one is published, any
// other run through its hook. stop ends when this instance stops, which cuts
// a hook short but never a write.
func (c *controller) work(stop context.Context, d model.DueHookDelivery) {
	ctx := context.WithoutCancel(stop)
	claims := d.Claims + 1 // ours
	if d.Status == model.HookDeliveryRouted {
		if routed, ok := c.claimed(ctx, d.ID, claims); ok && !c.wait(ctx, routed) {
			c.publish(ctx, stop, routed)
		}
		return
	}
	c.process(ctx, stop, d.ID, claims)
}

// process runs a claimed delivery through its hook and commits the events it
// routes. Whatever stops it short leaves the lease to expire, so another
// attempt picks it up; a stop of this instance releases it at once.
func (c *controller) process(ctx, stop context.Context, id int64, claims int32) {
	d, ok := c.claimed(ctx, id, claims)
	if !ok || c.wait(ctx, d) {
		return
	}
	start := c.now()
	// A panic counts as a failed attempt, so a delivery that panics every
	// time ends failed. Once routed, the retry is refused, and the delivery
	// is published when its lease ends.
	defer recovery.Log("hooks: running a delivery", func() { c.retry(ctx, d, start, recovery.ErrPanicked) })
	reg, err := c.repo.GetHookRegistrationByID(ctx, d.RegistrationID)
	if err != nil {
		// A registration deleted takes its deliveries with it.
		c.retry(ctx, d, start, err)
		return
	}
	if !reg.Enabled {
		c.fail(ctx, d, start, "its registration is turned off")
		return
	}
	h, err := c.usableHook(ctx, reg.UserID, reg.HookID, false)
	if errors.Is(err, base.ErrNotFound) {
		c.fail(ctx, d, start, "its hook is gone or turned off")
		return
	}
	if err != nil {
		c.retry(ctx, d, start, err)
		return
	}
	c.rememberHook(reg.ID, h)
	inputs, err := c.inputsOf(reg)
	if err != nil {
		c.fail(ctx, d, start, "its inputs cannot be read; save the registration again")
		return
	}
	var req hookrunner.Request
	_ = json.Unmarshal(d.Request, &req) // written by Receive
	res, err := c.runner.Handle(stop, c.moduleOf(h), manifestOf(h), hookrunner.HandleInput{
		RegistrationID: monoflake.ID(reg.ID).String(), Request: req, Inputs: declaredInputs(manifestOf(h), inputs), Now: start,
	})
	var outErr *hookrunner.OutputError
	var invalid *hookrunner.InvalidModuleError
	switch {
	case errors.As(err, &outErr), errors.As(err, &invalid):
		c.fail(ctx, d, start, err.Error())
		return
	case err != nil && stop.Err() != nil:
		c.release(ctx, d)
		return
	case err != nil:
		c.retry(ctx, d, start, err)
		return
	case !res.Accept:
		c.finish(ctx, d, start, model.HookDeliveryRejected, res.Reason)
		c.emitAction(ctx, entity.ActionHookReject, entity.ActorHook, d.UserID, d.RegistrationID)
		return
	}
	routes := routesOf(reg)
	var events []model.HookPendingEvent
	for _, e := range res.Events {
		eventID, ok := routes[e.Name]
		if !ok {
			continue
		}
		faq := make([]model.HookPendingFAQ, len(e.FAQ))
		for i, f := range e.FAQ {
			faq[i] = model.HookPendingFAQ{Q: f.Q, A: f.A}
		}
		events = append(events, model.HookPendingEvent{HookEvent: e.Name, EventID: eventID, DedupKey: e.DedupKey, Subject: e.Subject, Payload: e.Payload, FAQ: faq})
	}
	if len(events) == 0 {
		// Nothing to do, so nothing is kept: a provider sends far more
		// requests than a registration routes. Counted once deleted, since
		// a failed delete is run again at the lease's end.
		if err := c.repo.DeleteHookDelivery(ctx, d); err != nil {
			zlog.Error().Err(err).Int64("delivery", d.ID).Msg("hooks: delete ignored delivery")
			return
		}
		c.received(ctx, d, model.HookDeliveryIgnored)
		return
	}
	d.Error, d.DurationMs = "", c.since(start)
	kept, err := c.repo.RouteHookDelivery(ctx, d, events)
	if errors.Is(err, base.ErrLeaseLost) {
		zlog.Warn().Int64("delivery", d.ID).Msg("hooks: lease lost before routing")
		return
	}
	if err != nil {
		c.retry(ctx, d, start, err)
		return
	}
	if len(kept) == 0 {
		c.received(ctx, d, model.HookDeliveryDuplicate)
		return
	}
	// Read again for what routing wrote.
	if routed, ok := c.claimed(ctx, d.ID, claims); ok {
		c.publish(ctx, stop, routed)
	}
}

// claimed reads a delivery while claims is still its latest claim: a read
// after a later one would carry that claim past the fence on every write.
func (c *controller) claimed(ctx context.Context, id int64, claims int32) (model.HookDelivery, bool) {
	d, err := c.repo.GetHookDelivery(ctx, id)
	if err != nil {
		zlog.Error().Err(err).Int64("delivery", id).Msg("hooks: read delivery")
		return d, false
	}
	if d.Claims != claims {
		zlog.Warn().Int64("delivery", id).Msg("hooks: lease lost")
		return d, false
	}
	return d, true
}

// makeWork makes one add-on's work. A panic in it is that work's failure, so
// that it holds back neither the other work nor the tasks.
func makeWork(ctx context.Context, w event.Work) (err error) {
	defer recovery.Into(&err, "hooks: an add-on's work for an event")
	return w.Make(ctx)
}

// publish makes what a routed delivery's pending events set off, and marks it
// published. Everything is read before anything is made. Add-ons make their
// work first, each noted as it does; the tasks are stored with the mark, so a
// stop or a failure at any point is retried without losing or doubling one.
func (c *controller) publish(ctx, stop context.Context, d model.HookDelivery) {
	var pending []model.HookPendingEvent
	_ = json.Unmarshal(d.Pending, &pending) // written by RouteHookDelivery
	// Left routed, so that nothing half published is taken for published.
	defer recovery.Log("hooks: publishing a delivery", func() {
		c.republish(ctx, d, pending, "the server failed while publishing it", recovery.ErrPanicked)
	})
	type addOnWork struct {
		event int
		work  event.Work
	}
	var tasks []model.Task
	var stored []event.Work
	var toMake []addOnWork
	fired := []int64{}
	for i, e := range pending {
		ev, err := c.events.GetEvent(ctx, e.EventID, d.UserID)
		if errors.Is(err, base.ErrNotFound) {
			continue // deleted since it was routed
		}
		if err != nil {
			c.republish(ctx, d, pending, "its event could not be read", err)
			return
		}
		faq := make([]entity.EventFAQ, len(e.FAQ))
		for i, f := range e.FAQ {
			faq[i] = entity.EventFAQ{Q: f.Q, A: f.A}
		}
		works, err := c.firer.Prepare(ctx, entity.EventPublishedPayload{EventID: ev.ID, Name: ev.Name, Subject: e.Subject, Payload: e.Payload, FAQ: faq, DeliveryID: d.ID})
		if err != nil {
			c.republish(ctx, d, pending, "what its event sets off could not be read", err)
			return
		}
		fired = append(fired, ev.ID)
		for _, w := range works {
			switch {
			case w.Task != nil:
				tasks, stored = append(tasks, mapper.FromTaskEntityToTaskModel(*w.Task)), append(stored, w)
			case !slices.Contains(e.Made, w.TriggerID):
				toMake = append(toMake, addOnWork{i, w})
			}
		}
	}
	for _, m := range toMake {
		// Work that fails while this instance stops may have failed for that:
		// it is not noted, so the next to publish asks again.
		if err := makeWork(ctx, m.work); err != nil && stop.Err() != nil {
			c.release(ctx, d)
			return
		}
		pending[m.event].Made = append(pending[m.event].Made, m.work.TriggerID)
		d.Pending, _ = json.Marshal(pending) // plain structs
		if !c.saveDelivery(ctx, d) {
			return
		}
	}
	wctx := ctx
	if len(stored) > 0 {
		// Every trigger of an account's event is that account's.
		wctx = audit.ContextWithClient(ctx, stored[0].Client)
	}
	err := c.repo.PublishHookDelivery(wctx, d, tasks)
	if errors.Is(err, base.ErrLeaseLost) {
		zlog.Warn().Int64("delivery", d.ID).Msg("hooks: lease lost before publishing")
		return
	}
	if err != nil {
		c.republish(ctx, d, pending, "its tasks could not be stored", err)
		return
	}
	for _, w := range stored {
		w.Announce(ctx)
	}
	// A run, not audited (the request that brought it is): logged with the
	// delivery's id, which the trigger it fires carries too.
	for _, eventID := range fired {
		zlog.Debug().Str("user_id", monoflake.ID(d.UserID).String()).
			Str("registration_id", monoflake.ID(d.RegistrationID).String()).Str("delivery_id", monoflake.ID(d.ID).String()).
			Str("event_id", monoflake.ID(eventID).String()).Msg("hooks: event published")
	}
	c.emitAction(ctx, entity.ActionHookPublish, entity.ActorHook, d.UserID, d.RegistrationID)
	c.received(ctx, d, model.HookDeliveryPublished)
}

// republish leaves a routed delivery to be published later, later each time,
// with why in its log; cause, which may name the server's insides, goes only
// to the server's. Its events are kept until then, or until the retention
// deletes it.
func (c *controller) republish(ctx context.Context, d model.HookDelivery, pending []model.HookPendingEvent, why string, cause error) {
	zlog.Warn().Err(cause).Int64("delivery", d.ID).Msg("hooks: publish failed: " + why)
	pending[0].Failed++                  // a routed delivery has one
	d.Pending, _ = json.Marshal(pending) // plain structs
	d.NextAttemptAt, d.Error = c.now().Add(backoff[min(pending[0].Failed, len(backoff))-1]), why
	c.saveDelivery(ctx, d)
}

// closedWait is how long a delivery of a closed account waits before it is
// looked at again.
const closedWait = time.Minute

func (c *controller) accountClosed(userID int64) bool {
	return c.closed != nil && c.closed(userID)
}

// wait puts a delivery of a closed account back for later, as no attempt, and
// reports whether it did.
func (c *controller) wait(ctx context.Context, d model.HookDelivery) bool {
	if !c.accountClosed(d.UserID) {
		return false
	}
	if err := c.repo.HoldHookDelivery(ctx, d.ID, d.Claims, c.now().Add(closedWait)); err != nil {
		zlog.Error().Err(err).Int64("delivery", d.ID).Msg("hooks: hold delivery")
	}
	return true
}

// release gives up a delivery this instance is too near its stop to finish.
func (c *controller) release(ctx context.Context, d model.HookDelivery) {
	if err := c.repo.ReleaseHookDelivery(ctx, d.ID, d.Claims, c.now()); err != nil {
		zlog.Error().Err(err).Int64("delivery", d.ID).Msg("hooks: release delivery")
	}
}

// retry queues a delivery for its next attempt, or fails it past the last.
func (c *controller) retry(ctx context.Context, d model.HookDelivery, start time.Time, cause error) {
	zlog.Warn().Err(cause).Int64("delivery", d.ID).Int16("attempt", d.Attempts).Msg("hooks: attempt failed")
	if int(d.Attempts) > len(backoff) {
		c.fail(ctx, d, start, cause.Error())
		return
	}
	d.Status, d.NextAttemptAt, d.Error, d.DurationMs = model.HookDeliveryQueued, c.now().Add(backoff[d.Attempts-1]), cause.Error(), c.since(start)
	c.saveDelivery(ctx, d)
}

// fail ends a delivery as failed, keeping its request so it can be replayed.
func (c *controller) fail(ctx context.Context, d model.HookDelivery, start time.Time, reason string) {
	d.Status, d.Error, d.DurationMs = model.HookDeliveryFailed, reason, c.since(start)
	if c.saveDelivery(ctx, d) {
		c.received(ctx, d, model.HookDeliveryFailed)
	}
}

// finish ends a delivery the hook decided, clearing its request.
func (c *controller) finish(ctx context.Context, d model.HookDelivery, start time.Time, status int16, reason string) {
	d.Status, d.Request, d.Error, d.DurationMs = status, nil, reason, c.since(start)
	if c.saveDelivery(ctx, d) {
		c.received(ctx, d, status)
	}
}

// received counts a request to a hook URL once its delivery has ended, under
// its outcome; on Prometheus only.
func (c *controller) received(ctx context.Context, d model.HookDelivery, status int16) {
	c.emitSubAction(ctx, entity.ActionHookReceive, statusNames[status], entity.ActorHook, d.UserID, d.RegistrationID)
}

// saveDelivery writes d, and reports whether it was written.
func (c *controller) saveDelivery(ctx context.Context, d model.HookDelivery) bool {
	if err := c.repo.UpdateHookDelivery(ctx, d); err != nil {
		zlog.Error().Err(err).Int64("delivery", d.ID).Msg("hooks: save delivery")
		return false
	}
	return true
}

func (c *controller) since(start time.Time) int32 {
	return int32(c.now().Sub(start).Milliseconds())
}

// windows counts events per key in fixed windows, up to a limit.
type windows struct {
	limit int
	per   time.Duration
	mu    sync.Mutex
	m     map[string]*window
}

type window struct {
	start time.Time
	n     int
}

func newWindows(limit int, per time.Duration) *windows {
	return &windows{limit: limit, per: per, m: map[string]*window{}}
}

// current returns key's window at now, starting a new one when the last has
// ended. Ended windows are dropped once there are many keys.
func (w *windows) current(key string, now time.Time) *window {
	win, ok := w.m[key]
	if !ok || now.Sub(win.start) >= w.per {
		if len(w.m) >= verifiedCap {
			for k, old := range w.m {
				if now.Sub(old.start) >= w.per {
					delete(w.m, k)
				}
			}
		}
		win = &window{start: now}
		w.m[key] = win
	}
	return win
}

// full reports whether key has reached the limit.
func (w *windows) full(key string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current(key, now).n >= w.limit
}

// add counts one for key, and reports whether it was within the limit.
func (w *windows) add(key string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	win := w.current(key, now)
	win.n++
	return win.n <= w.limit
}
