// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"bytes"
	"context"
	"encoding/binary"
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
	// maxResponseRead is how much of an answer is read, so the connection
	// can be reused; maxBodyKept how much the endpoint check looks at.
	maxBodyKept     = 2 << 10
	maxResponseRead = 64 << 10
	maxErrorKept    = 512
	// deliveryRetention is how long a delivery stays in a webhook's log:
	// its status only, never its message.
	deliveryRetention = 3 * 24 * time.Hour
	sweepEvery        = time.Hour
	userAgent         = "AgentRQ-Webhooks/1.0"
	jobHeader         = 28
)

// message is what a delivery sends. It rides in the delivery's queue job,
// on the server's disk, and is gone after the last attempt: the database
// keeps only the delivery's status.
type message struct {
	// id is the delivery's, and the webhook-id header is msg_ and its base62.
	id        int64
	webhookID int64
	event     int16
	payload   []byte
}

// messageID is a message's webhook-id header, the same on every attempt
// so a receiver can drop one it has seen.
func (m message) messageID() string { return "msg_" + idString(m.id) }

// job is a queued attempt of a message: the attempts made before it, and
// when it is due.
type job struct {
	message
	attempts int16
	due      time.Time
}

func (j job) encode() []byte {
	b := make([]byte, jobHeader+len(j.payload))
	binary.BigEndian.PutUint64(b, uint64(j.id))
	binary.BigEndian.PutUint64(b[8:], uint64(j.webhookID))
	binary.BigEndian.PutUint16(b[16:], uint16(j.event))
	binary.BigEndian.PutUint16(b[18:], uint16(j.attempts))
	binary.BigEndian.PutUint64(b[20:], uint64(j.due.UnixNano()))
	copy(b[jobHeader:], j.payload)
	return b
}

func decodeJob(b []byte) (job, bool) {
	if len(b) < jobHeader {
		return job{}, false
	}
	return job{
		message: message{
			id:        int64(binary.BigEndian.Uint64(b)),
			webhookID: int64(binary.BigEndian.Uint64(b[8:])),
			event:     int16(binary.BigEndian.Uint16(b[16:])),
			payload:   b[jobHeader:],
		},
		attempts: int16(binary.BigEndian.Uint16(b[18:])),
		due:      time.Unix(0, int64(binary.BigEndian.Uint64(b[20:]))),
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

// enqueue logs messages as deliveries not yet sent, then queues their first
// attempts.
func (c *controller) enqueue(ctx context.Context, ms []message, at time.Time) error {
	ds := make([]model.WebhookDelivery, len(ms))
	for i, m := range ms {
		ds[i] = model.WebhookDelivery{ID: m.id, WebhookID: m.webhookID, EventType: m.event, Status: model.WebhookDeliveryNotSent, CreatedAt: at}
	}
	if err := c.repo.CreateWebhookDeliveries(ctx, ds); err != nil {
		return err
	}
	for _, m := range ms {
		c.push(ctx, 0, job{message: m, due: at})
	}
	return nil
}

// push queues a job on a tier's queue. The queue is on disk, so a job
// outlives a restart; one that cannot be queued is lost, and its delivery
// says it was never answered.
func (c *controller) push(ctx context.Context, tier int, j job) {
	if err := c.queue.Push(context.WithoutCancel(ctx), uint8(tier+1), j.encode()); err != nil {
		zlog.Error().Err(err).Int64("deliveryID", j.id).Msg("[webhook] failed to queue a delivery")
		c.setStatus(ctx, j.id, model.WebhookDeliveryNoAnswer)
		return
	}
	select {
	case c.wake[tier] <- struct{}{}:
	default:
	}
}

func (c *controller) Start(ctx context.Context) error {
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

// attempt makes one attempt of a delivery, and queues the next if it failed
// and has one left.
func (c *controller) attempt(ctx context.Context, j job) {
	ctx = context.WithoutCancel(ctx)
	w, err := c.repo.GetWebhookByID(ctx, j.webhookID)
	if isNotFound(err) {
		return // deleted, with its log
	}
	if err != nil {
		zlog.Error().Err(err).Int64("webhookID", j.webhookID).Msg("[webhook] failed to read a webhook")
		return
	}
	if !w.Enabled {
		c.setStatus(ctx, j.id, model.WebhookDeliveryNoAnswer)
		return
	}
	at := c.now()
	res := c.send(ctx, w, j.message, at, requestTimeout)
	disabled, err := c.repo.RecordWebhookAttempt(ctx, w.ID, at, res.ok, at.Add(-disableAfter))
	if err != nil {
		zlog.Error().Err(err).Int64("webhookID", w.ID).Msg("[webhook] failed to record an attempt")
	}
	status := model.WebhookDeliveryNoAnswer
	if res.status != 0 {
		status = int16(res.status)
	}
	c.setStatus(ctx, j.id, status)
	if next := j.attempts + 1; !res.ok && int(next) < len(tiers) && !disabled {
		c.push(ctx, int(next), job{message: j.message, attempts: next, due: at.Add(tiers[next])})
	}
	if disabled {
		c.cache.forget(w.WorkspaceID)
		c.emitDisabled(ctx, w)
	}
	c.emitAttempt(ctx, w, res.ok)
}

// setStatus writes a delivery's status, for its log.
func (c *controller) setStatus(ctx context.Context, id int64, status int16) {
	if err := c.repo.SetWebhookDeliveryStatus(context.WithoutCancel(ctx), id, status); err != nil {
		zlog.Error().Err(err).Int64("deliveryID", id).Msg("[webhook] failed to record a delivery")
	}
}

// result is an attempt's outcome. Only the endpoint check reads its body.
type result struct {
	ok     bool
	status int32
	body   string
	err    string
}

// send POSTs a message, signed, to a webhook.
func (c *controller) send(ctx context.Context, w model.Webhook, m message, at time.Time, timeout time.Duration) result {
	secrets, err := c.secrets(w)
	if err != nil {
		return result{err: "the signing secret could not be read"}
	}
	ts := at.Unix()
	sig, err := signatures(secrets, m.messageID(), ts, m.payload)
	if err != nil {
		return result{err: "the signing secret could not be read"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(m.payload))
	if err != nil {
		return result{err: "the URL is not valid"}
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, schemeKey{}, req.URL.Scheme), timeout)
	defer cancel()
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set(headerID, m.messageID())
	req.Header.Set(headerTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(headerSignature, sig)
	resp, err := c.client.Do(req)
	if err != nil {
		return result{err: truncate(describe(err, timeout), maxErrorKept)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyKept))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseRead))
	r := result{status: int32(resp.StatusCode), body: truncate(string(body), maxBodyKept)}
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
		if err := c.repo.DeleteWebhookDeliveriesBefore(ctx, c.now().Add(-deliveryRetention)); err != nil && ctx.Err() == nil {
			zlog.Error().Err(err).Msg("[webhook] failed to delete old deliveries")
		}
		c.checks.sweep(c.now())
		if err := c.repo.DeleteOrphanWebhooks(ctx, c.now().Add(-disableAfter)); err != nil && ctx.Err() == nil {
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
