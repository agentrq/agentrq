// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/fq"
	zlog "github.com/rs/zerolog/log"
)

// tiers are the delays before each attempt, as Standard Webhooks suggests,
// cut to end within the day after which a failing webhook is turned off:
// the first attempt at once, the last about 17.6 hours after it. Each has
// a queue of its own, so every job in one waits as long, and the queue is
// due in the order it was filled.
var tiers = [...]time.Duration{0, 5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour}

// Queues are the fq queues a controller's Queue must have: one per tier.
var Queues = func() []fq.QueueConfig {
	qs := make([]fq.QueueConfig, len(tiers))
	for i := range tiers {
		qs[i] = fq.QueueConfig{ID: uint8(i + 1), Name: "webhook-" + strconv.Itoa(i)}
	}
	return qs
}()

const (
	// workers send the first attempts; retryWorkers each later tier's.
	workers      = 8
	retryWorkers = 2
	// poll is how often an idle worker looks at its queue when nothing
	// woke it: for jobs another process pushed, and as a fallback.
	poll           = time.Second
	requestTimeout = 15 * time.Second
	// maxResponseKept is how much of an answer the log keeps;
	// maxResponseRead how much is read, so the connection can be reused.
	maxResponseKept = 2 << 10
	maxResponseRead = 64 << 10
	maxErrorKept    = 512
	// recoverPage is how many pending deliveries a start requeues at once.
	recoverPage = 500
	sweepEvery  = time.Hour
	userAgent   = "AgentRQ-Webhooks/1.0"
	jobSize     = 18
)

// job is a queued attempt: the delivery, the attempts it had when queued,
// which its claim must still find, and when it is due.
type job struct {
	id       int64
	attempts int16
	due      time.Time
}

func (j job) encode() []byte {
	b := make([]byte, jobSize)
	binary.BigEndian.PutUint64(b, uint64(j.id))
	binary.BigEndian.PutUint16(b[8:], uint16(j.attempts))
	binary.BigEndian.PutUint64(b[10:], uint64(j.due.UnixNano()))
	return b
}

func decodeJob(b []byte) (job, bool) {
	if len(b) != jobSize {
		return job{}, false
	}
	return job{
		id:       int64(binary.BigEndian.Uint64(b)),
		attempts: int16(binary.BigEndian.Uint16(b[8:])),
		due:      time.Unix(0, int64(binary.BigEndian.Uint64(b[10:]))),
	}, true
}

// httpDoer sends a request; *http.Client is one.
type httpDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// enqueue stores deliveries, then queues their first attempts.
func (c *controller) enqueue(ctx context.Context, ds []model.WebhookDelivery) error {
	if err := c.repo.CreateWebhookDeliveries(ctx, ds); err != nil {
		return err
	}
	for _, d := range ds {
		c.push(ctx, 0, job{id: d.ID, due: d.NextAttemptAt})
	}
	return nil
}

// push queues a job on a tier's queue. A job that cannot be queued is not
// lost: its delivery is pending, and the next start queues it again.
func (c *controller) push(ctx context.Context, tier int, j job) {
	if err := c.queue.Push(context.WithoutCancel(ctx), uint8(tier+1), j.encode()); err != nil {
		zlog.Error().Err(err).Int64("deliveryID", j.id).Msg("[webhook] failed to queue a delivery")
		return
	}
	select {
	case c.wake[tier] <- struct{}{}:
	default:
	}
}

func (c *controller) Start(ctx context.Context) error {
	if err := c.recoverPending(ctx); err != nil {
		return fmt.Errorf("webhook: requeue pending deliveries: %w", err)
	}
	for tier := range tiers {
		n := retryWorkers
		if tier == 0 {
			n = workers
		}
		for range n {
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				c.work(ctx, tier)
			}()
		}
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.sweep(ctx)
	}()
	return c.subscribe(ctx)
}

// recoverPending queues again every delivery still pending: one whose job
// was held by a worker that stopped is in no queue. One still queued is
// queued twice, and the claim lets only one of them through.
func (c *controller) recoverPending(ctx context.Context) error {
	var after int64
	for {
		ds, err := c.repo.ListPendingWebhookDeliveries(ctx, after, recoverPage)
		if err != nil {
			return err
		}
		for _, d := range ds {
			tier := min(int(d.Attempts), len(tiers)-1)
			c.push(ctx, tier, job{id: d.ID, attempts: d.Attempts, due: d.NextAttemptAt})
			after = d.ID
		}
		if len(ds) < recoverPage {
			return nil
		}
	}
}

// work runs one worker of a tier until ctx ends.
func (c *controller) work(ctx context.Context, tier int) {
	for ctx.Err() == nil {
		b, err := c.queue.Pop(ctx, uint8(tier+1))
		if err != nil {
			if !errors.Is(err, fq.ErrEmpty) && ctx.Err() == nil {
				zlog.Error().Err(err).Int("tier", tier).Msg("[webhook] failed to read the queue")
			}
			select {
			case <-ctx.Done():
				return
			case <-c.wake[tier]:
			case <-time.After(poll):
			}
			continue
		}
		j, ok := decodeJob(b)
		if !ok {
			continue
		}
		if !c.sleep(ctx, j.due.Sub(c.now())) {
			// Stopping: put it back, so the next start has it.
			c.push(context.WithoutCancel(ctx), tier, j)
			return
		}
		c.attempt(ctx, j)
	}
}

// attempt claims and makes one attempt of a delivery.
func (c *controller) attempt(ctx context.Context, j job) {
	ctx = context.WithoutCancel(ctx)
	ok, err := c.repo.ClaimWebhookDelivery(ctx, j.id, j.attempts)
	if err != nil {
		zlog.Error().Err(err).Int64("deliveryID", j.id).Msg("[webhook] failed to claim a delivery")
		return
	}
	if !ok {
		return // made already, by this or another copy of the job
	}
	d, err := c.repo.GetWebhookDelivery(ctx, j.id)
	if err != nil {
		zlog.Error().Err(err).Int64("deliveryID", j.id).Msg("[webhook] failed to read a delivery")
		return
	}
	d.Attempts = j.attempts + 1
	w, err := c.repo.GetWebhookByID(ctx, d.WebhookID)
	if isNotFound(err) {
		return // deleted, with its log
	}
	if err != nil {
		zlog.Error().Err(err).Int64("webhookID", d.WebhookID).Msg("[webhook] failed to read a webhook")
		return
	}
	at := c.now()
	if !w.Enabled {
		d.Status, d.Error = model.WebhookDeliveryFailed, "the webhook is off"
		c.finish(ctx, d, model.WebhookAttempt{At: at, Error: d.Error})
		return
	}
	res := c.send(ctx, w, d, at, requestTimeout)
	disabled, err := c.repo.RecordWebhookAttempt(ctx, w.ID, at, res.ok, at.Add(-disableAfter))
	if err != nil {
		zlog.Error().Err(err).Int64("webhookID", w.ID).Msg("[webhook] failed to record an attempt")
	}
	d.ResponseStatus, d.ResponseBody, d.Error, d.DurationMs = res.status, res.body, res.err, res.ms
	switch {
	case res.ok:
		d.Status = model.WebhookDeliverySucceeded
	case int(d.Attempts) < len(tiers) && !disabled:
		d.Status = model.WebhookDeliveryPending
		d.NextAttemptAt = at.Add(tiers[d.Attempts])
	default:
		d.Status = model.WebhookDeliveryFailed
	}
	if c.finish(ctx, d, model.WebhookAttempt{At: at, Status: res.status, DurationMs: res.ms, Error: res.err}) &&
		d.Status == model.WebhookDeliveryPending {
		c.push(ctx, int(d.Attempts), job{id: d.ID, attempts: d.Attempts, due: d.NextAttemptAt})
	}
	if disabled {
		c.cache.forget(w.WorkspaceID)
		c.emitDisabled(ctx, w)
	}
	c.emitAttempt(ctx, w, res.ok)
}

// finish writes an attempt's outcome, reporting whether it was written.
func (c *controller) finish(ctx context.Context, d model.WebhookDelivery, a model.WebhookAttempt) bool {
	var hist []model.WebhookAttempt
	_ = json.Unmarshal([]byte(d.History), &hist) // written here, a JSON list
	hist = append(hist, a)
	b, _ := json.Marshal(hist)
	d.History = string(b)
	if err := c.repo.FinishWebhookDelivery(ctx, d); err != nil {
		zlog.Error().Err(err).Int64("deliveryID", d.ID).Msg("[webhook] failed to record a delivery")
		return false
	}
	return true
}

// result is an attempt's outcome.
type result struct {
	ok     bool
	status int32
	body   string
	err    string
	ms     int32
}

// send POSTs a delivery's message, signed, to its webhook.
func (c *controller) send(ctx context.Context, w model.Webhook, d model.WebhookDelivery, at time.Time, timeout time.Duration) result {
	secrets, err := c.secrets(w)
	if err != nil {
		return result{err: "the signing secret could not be read"}
	}
	ts := at.Unix()
	sig, err := signatures(secrets, d.MessageID, ts, d.Payload)
	if err != nil {
		return result{err: "the signing secret could not be read"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return result{err: "the URL is not valid"}
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, schemeKey{}, req.URL.Scheme), timeout)
	defer cancel()
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set(headerID, d.MessageID)
	req.Header.Set(headerTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(headerSignature, sig)
	start := c.now()
	resp, err := c.client.Do(req)
	ms := int32(c.now().Sub(start).Milliseconds())
	if err != nil {
		return result{err: truncate(describe(err, timeout), maxErrorKept), ms: ms}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseKept))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseRead))
	r := result{status: int32(resp.StatusCode), body: truncate(string(body), maxResponseKept), ms: ms}
	r.ok = resp.StatusCode >= 200 && resp.StatusCode < 300
	if !r.ok {
		r.err = fmt.Sprintf("the endpoint answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			r.err += "; redirects are not followed"
		}
	}
	return r
}

// describe says what went wrong with a request, without Go's wrapping.
func describe(err error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("no answer within %s", timeout)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

// truncate cuts s to at most n bytes, at a rune's start.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// sweep deletes, hourly, deliveries past their retention and the webhooks
// of deleted workspaces.
func (c *controller) sweep(ctx context.Context) {
	for {
		if err := c.repo.DeleteWebhookDeliveriesBefore(ctx, c.now().Add(-c.settings.DeliveryRetention)); err != nil && ctx.Err() == nil {
			zlog.Error().Err(err).Msg("[webhook] failed to delete old deliveries")
		}
		c.checks.sweep(c.now())
		if err := c.repo.DeleteOrphanWebhooks(ctx); err != nil && ctx.Err() == nil {
			zlog.Error().Err(err).Msg("[webhook] failed to delete the webhooks of deleted workspaces")
		}
		if !c.sleep(ctx, sweepEvery) {
			return
		}
	}
}

// emitDisabled tells the owner a failing webhook was turned off.
func (c *controller) emitDisabled(ctx context.Context, w model.Webhook) {
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionWebhookDisable, WorkspaceID: w.WorkspaceID, UserID: w.UserID,
		ResourceType: entity.ResourceWebhook, ResourceID: w.ID, Origin: entity.OriginScheduler,
	}})
}

// emitAttempt counts an attempt by its outcome.
func (c *controller) emitAttempt(ctx context.Context, w model.Webhook, ok bool) {
	sub := "failed"
	if ok {
		sub = "success"
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionWebhookDeliver, WorkspaceID: w.WorkspaceID, UserID: w.UserID,
		ResourceType: entity.ResourceWebhook, ResourceID: w.ID, Origin: entity.OriginScheduler, SubAction: sub,
	}})
}
