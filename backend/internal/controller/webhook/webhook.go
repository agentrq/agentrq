// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/mustafaturan/fq"
)

const (
	// MaxPerWorkspace is how many webhooks a workspace may have.
	MaxPerWorkspace = 10
	maxURLLength    = 2048
	maxDescription  = 255
	// rotationOverlap is how long a rotated-out secret still signs, so a
	// receiver can change to the new one without dropping a delivery.
	rotationOverlap = 24 * time.Hour
	// disableAfter is how long a webhook may fail every delivery before it
	// is turned off.
	disableAfter = 24 * time.Hour
	// DisabledFailing is the DisabledReason of a webhook turned off for
	// failing.
	DisabledFailing = "failing"
)

// Controller manages a workspace's webhooks and sends them its events.
type Controller interface {
	// EventTypes lists the events a webhook may be sent.
	EventTypes() []entity.WebhookEventType
	List(ctx context.Context, userID, workspaceID int64) ([]entity.Webhook, error)
	Get(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error)
	// Create returns the webhook with its secret, once its endpoint
	// answered a webhook.verification event with its challenge.
	Create(ctx context.Context, userID, workspaceID int64, req entity.WebhookRequest) (entity.Webhook, error)
	// Update changes the fields req sets. Turning a webhook on starts its
	// failure clock again; turning it on or moving it checks its endpoint
	// as Create does.
	Update(ctx context.Context, userID, workspaceID, id int64, req entity.WebhookRequest) (entity.Webhook, error)
	Delete(ctx context.Context, userID, workspaceID, id int64) error
	// RevealSecret returns the webhook with its secret.
	RevealSecret(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error)
	// RotateSecret replaces the secret, still signing with the old one for
	// a day, and returns the webhook with the new one.
	RotateSecret(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error)
	// Test sends a webhook.tested event, returning its delivery.
	Test(ctx context.Context, userID, workspaceID, id int64) (entity.WebhookDelivery, error)
	// ListDeliveries returns a page of a webhook's log, newest first.
	ListDeliveries(ctx context.Context, userID, workspaceID, id, beforeID int64, limit int) ([]entity.WebhookDelivery, error)
	// Redeliver sends a delivery's message again, with the same webhook-id.
	Redeliver(ctx context.Context, userID, workspaceID, id, deliveryID int64) (entity.WebhookDelivery, error)
	// Start subscribes to the events and runs the delivery workers until
	// ctx ends.
	Start(ctx context.Context) error
	// Wait returns once what Start runs has stopped, after its ctx ended.
	Wait()
}

// Repository is what the controller reads and writes.
type Repository interface {
	SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error)
	CreateWebhook(ctx context.Context, w model.Webhook) error
	CountWebhooks(ctx context.Context, workspaceID int64) (int64, error)
	GetWebhook(ctx context.Context, id, workspaceID int64) (model.Webhook, error)
	GetWebhookByID(ctx context.Context, id int64) (model.Webhook, error)
	ListWebhooks(ctx context.Context, workspaceID int64) ([]model.Webhook, error)
	UpdateWebhook(ctx context.Context, w model.Webhook) error
	DeleteWebhook(ctx context.Context, id, workspaceID int64) error
	// RecordWebhookAttempt notes an attempt's outcome on its webhook, and
	// reports whether a failure turned it off: once, however many
	// instances fail it at the same time.
	RecordWebhookAttempt(ctx context.Context, id int64, at time.Time, ok bool, disableBefore time.Time) (bool, error)
	CreateWebhookDeliveries(ctx context.Context, ds []model.WebhookDelivery) error
	GetWebhookDelivery(ctx context.Context, id int64) (model.WebhookDelivery, error)
	ClaimWebhookDelivery(ctx context.Context, id int64, attempts int16) (bool, error)
	FinishWebhookDelivery(ctx context.Context, d model.WebhookDelivery) error
	ListWebhookDeliveries(ctx context.Context, webhookID, beforeID int64, limit int) ([]model.WebhookDelivery, error)
	ListPendingWebhookDeliveries(ctx context.Context, afterID int64, limit int) ([]model.WebhookDelivery, error)
	DeleteWebhookDeliveriesBefore(ctx context.Context, before time.Time) error
	DeleteOrphanWebhooks(ctx context.Context) error
	// PanoDocWorkspace is the workspace that last wrote a Pano doc of the
	// account's, or wrote it first; 0 when none did.
	PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error)
}

// Snapshotter reads the resource an event is about, as the REST API returns
// it, for the event's data.
type Snapshotter interface {
	// Snapshot returns the resource's key in the data ("task", "message",
	// …) and its value; an empty key when the event carries none or it is
	// gone.
	Snapshot(ctx context.Context, ev entity.CRUDEvent, ws model.Workspace) (string, any, error)
}

// Publisher publishes the controller's own events: telemetry, and the
// notice that a webhook was turned off.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
	Subscribe(ctx context.Context, req pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error)
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	Snapshots  Snapshotter
	PubSub     Publisher
	IDGen      idgen.Service
	// Queue holds the deliveries' jobs, on disk; its queues are Queues.
	Queue fq.FileQueue
	// Limiter caps an account's endpoint checks; nil is no account cap.
	Limiter Limiter
	// TokenKey seals the secrets: 32 bytes.
	TokenKey string
	Settings Settings
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

type controller struct {
	repo      Repository
	snapshots Snapshotter
	pubsub    Publisher
	ids       idgen.Service
	queue     fq.FileQueue
	tokenKey  string
	settings  Settings
	now       func() time.Time
	client    httpDoer
	cache     *hookCache
	limiter   Limiter
	checks    hourly
	// wake has a channel per queue, signalled when a job is pushed on it.
	wake [len(tiers)]chan struct{}
	// sleep waits for d or ctx; tests replace it.
	sleep func(ctx context.Context, d time.Duration) bool
	wg    sync.WaitGroup
}

// New returns a controller; Start runs it.
func New(p Params) Controller {
	now := p.Now
	if now == nil {
		now = time.Now
	}
	c := &controller{
		repo: p.Repository, snapshots: p.Snapshots, pubsub: p.PubSub, ids: p.IDGen, queue: p.Queue,
		tokenKey: p.TokenKey, settings: p.Settings, now: now,
		client:  newHTTPClient(requestTimeout, p.Settings.AllowPrivateNetworks),
		sleep:   sleepCtx,
		limiter: p.Limiter, checks: hourly{m: map[int64]window{}},
	}
	c.cache = newHookCache(cacheTTL, now, c.loadHooks)
	for i := range c.wake {
		c.wake[i] = make(chan struct{}, 1)
	}
	return c
}

func (c *controller) Wait() { c.wg.Wait() }

func (c *controller) EventTypes() []entity.WebhookEventType { return catalog }

// workspace returns the workspace whose webhooks a request reads and
// writes: the account's own, and a fork's parent for a fork, which shares
// its parent's settings. Any other is not found, never forbidden, so an id
// tells nothing about a workspace that is not the caller's.
func (c *controller) workspace(ctx context.Context, userID, workspaceID int64) (int64, error) {
	ws, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	if ws.UserID != userID || userID == 0 {
		return 0, entity.ErrNotFound
	}
	return ws.ContentID(), nil
}

func (c *controller) List(ctx context.Context, userID, workspaceID int64) ([]entity.Webhook, error) {
	wsID, err := c.workspace(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	rows, err := c.repo.ListWebhooks(ctx, wsID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Webhook, len(rows))
	for i, w := range rows {
		out[i] = toEntity(w)
	}
	return out, nil
}

func (c *controller) Get(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.Webhook{}, err
	}
	return toEntity(w), nil
}

// own returns one of the workspace's webhooks.
func (c *controller) own(ctx context.Context, userID, workspaceID, id int64) (model.Webhook, error) {
	wsID, err := c.workspace(ctx, userID, workspaceID)
	if err != nil {
		return model.Webhook{}, err
	}
	return c.repo.GetWebhook(ctx, id, wsID)
}

func (c *controller) Create(ctx context.Context, userID, workspaceID int64, req entity.WebhookRequest) (entity.Webhook, error) {
	wsID, err := c.workspace(ctx, userID, workspaceID)
	if err != nil {
		return entity.Webhook{}, err
	}
	if req.URL == nil || req.Events == nil {
		return entity.Webhook{}, &entity.WebhookError{Message: "url and events are required"}
	}
	w := model.Webhook{ID: c.ids.NextID(), WorkspaceID: wsID, UserID: userID, Enabled: true}
	if err := c.apply(&w, req); err != nil {
		return entity.Webhook{}, err
	}
	n, err := c.repo.CountWebhooks(ctx, wsID)
	if err != nil {
		return entity.Webhook{}, err
	}
	if n >= MaxPerWorkspace {
		return entity.Webhook{}, &entity.WebhookError{Message: fmt.Sprintf("a workspace has up to %d webhooks; remove one first", MaxPerWorkspace)}
	}
	secret := newSecret()
	if w.Secret, err = c.seal(secret); err != nil {
		return entity.Webhook{}, err
	}
	if err := c.verify(ctx, userID, w); err != nil {
		return entity.Webhook{}, err
	}
	now := c.now()
	w.CreatedAt, w.UpdatedAt = now, now
	if err := c.repo.CreateWebhook(ctx, w); err != nil {
		return entity.Webhook{}, err
	}
	c.cache.forget(wsID)
	c.emit(ctx, entity.ActionWebhookCreate, w)
	out := toEntity(w)
	out.Secret = secret
	return out, nil
}

func (c *controller) Update(ctx context.Context, userID, workspaceID, id int64, req entity.WebhookRequest) (entity.Webhook, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.Webhook{}, err
	}
	wasEnabled, oldURL := w.Enabled, w.URL
	if err := c.apply(&w, req); err != nil {
		return entity.Webhook{}, err
	}
	// Turned on, or pointed elsewhere while on: the endpoint is checked.
	if w.Enabled && (!wasEnabled || w.URL != oldURL) {
		if err := c.verify(ctx, userID, w); err != nil {
			return entity.Webhook{}, err
		}
	}
	if w.Enabled != wasEnabled {
		// Off by hand is not failing, and on again starts afresh.
		w.DisabledReason = ""
		w.FailingSince = nil
	}
	w.UpdatedAt = c.now()
	if err := c.repo.UpdateWebhook(ctx, w); err != nil {
		return entity.Webhook{}, err
	}
	c.cache.forget(w.WorkspaceID)
	c.emit(ctx, entity.ActionWebhookUpdate, w)
	return toEntity(w), nil
}

// apply checks and sets the fields req sets.
func (c *controller) apply(w *model.Webhook, req entity.WebhookRequest) error {
	if req.URL != nil {
		u := strings.TrimSpace(*req.URL)
		if err := c.checkURL(u); err != nil {
			return err
		}
		w.URL = u
	}
	if req.Description != nil {
		d := strings.TrimSpace(*req.Description)
		if utf8.RuneCountInString(d) > maxDescription {
			return &entity.WebhookError{Message: fmt.Sprintf("description is longer than %d characters", maxDescription)}
		}
		w.Description = d
	}
	if req.Events != nil {
		list, err := checkEvents(*req.Events)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(list)
		w.Events = string(b)
	}
	if req.Enabled != nil {
		w.Enabled = *req.Enabled
	}
	return nil
}

// checkURL refuses a URL a delivery could not, or must not, be sent to.
// Its address is checked again on every connection, where it counts.
func (c *controller) checkURL(raw string) error {
	if raw == "" || len(raw) > maxURLLength {
		return &entity.WebhookError{Message: fmt.Sprintf("url must be 1 to %d characters", maxURLLength)}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return &entity.WebhookError{Message: "url is not a valid URL"}
	}
	if u.User != nil {
		return &entity.WebhookError{Message: "url must not carry a user name or password; check the signature instead"}
	}
	if u.Fragment != "" {
		return &entity.WebhookError{Message: "url must not have a fragment"}
	}
	if isLoopbackHost(u.Hostname()) {
		return &entity.WebhookError{Message: "url must not point at localhost or a loopback address: that is the server's own machine"}
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && c.settings.AllowPrivateNetworks:
	default:
		return &entity.WebhookError{Message: "url must start with https://"}
	}
	return nil
}

// checkEvents returns the subscription sorted and without repeats, or
// refuses an event no webhook is sent.
func checkEvents(list []string) ([]string, error) {
	if len(list) == 0 {
		return nil, &entity.WebhookError{Message: "pick at least one event"}
	}
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, e := range list {
		if !knownEvents[e] || e == TestEventType || e == VerificationEventType {
			return nil, &entity.WebhookError{Message: fmt.Sprintf("%q is not an event", e)}
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, nil
}

func (c *controller) Delete(ctx context.Context, userID, workspaceID, id int64) error {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return err
	}
	if err := c.repo.DeleteWebhook(ctx, w.ID, w.WorkspaceID); err != nil {
		return err
	}
	c.cache.forget(w.WorkspaceID)
	c.emit(ctx, entity.ActionWebhookDelete, w)
	return nil
}

func (c *controller) RevealSecret(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.Webhook{}, err
	}
	out := toEntity(w)
	if out.Secret, err = c.open(w.Secret); err != nil {
		return entity.Webhook{}, err
	}
	return out, nil
}

func (c *controller) RotateSecret(ctx context.Context, userID, workspaceID, id int64) (entity.Webhook, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.Webhook{}, err
	}
	secret := newSecret()
	sealed, err := c.seal(secret)
	if err != nil {
		return entity.Webhook{}, err
	}
	until := c.now().Add(rotationOverlap)
	w.PrevSecret, w.PrevSecretUntil, w.Secret = w.Secret, &until, sealed
	w.UpdatedAt = c.now()
	if err := c.repo.UpdateWebhook(ctx, w); err != nil {
		return entity.Webhook{}, err
	}
	c.emit(ctx, entity.ActionWebhookUpdate, w)
	out := toEntity(w)
	out.Secret = secret
	return out, nil
}

func (c *controller) seal(secret string) (string, error) {
	sealed, nonce, err := security.Encrypt(secret, c.tokenKey)
	if err != nil {
		return "", fmt.Errorf("webhook: seal secret: %w", err)
	}
	return nonce + ":" + sealed, nil
}

func (c *controller) open(stored string) (string, error) {
	nonce, sealed, _ := strings.Cut(stored, ":")
	s, err := security.Decrypt(sealed, c.tokenKey, nonce)
	if err != nil {
		return "", fmt.Errorf("webhook: open secret: %w", err)
	}
	return s, nil
}

// secrets are the ones a delivery is signed with now: the current one, and
// the one a rotation replaced until it retires.
func (c *controller) secrets(w model.Webhook) ([]string, error) {
	cur, err := c.open(w.Secret)
	if err != nil {
		return nil, err
	}
	out := []string{cur}
	if w.PrevSecret != "" && w.PrevSecretUntil != nil && c.now().Before(*w.PrevSecretUntil) {
		prev, err := c.open(w.PrevSecret)
		if err != nil {
			return nil, err
		}
		out = append(out, prev)
	}
	return out, nil
}

func (c *controller) Test(ctx context.Context, userID, workspaceID, id int64) (entity.WebhookDelivery, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.WebhookDelivery{}, err
	}
	if !w.Enabled {
		return entity.WebhookDelivery{}, &entity.WebhookError{Message: "turn the webhook on to send it a test event"}
	}
	now := c.now()
	data := map[string]any{
		"workspaceId": idString(w.WorkspaceID),
		"webhookId":   idString(w.ID),
		"message":     "A test event from AgentRQ. Your endpoint received and can verify it.",
	}
	payload, _ := envelope(TestEventType, now, data) // strings only: it cannot fail
	d := c.newDelivery(w.ID, TestEventType, now, payload, "")
	if err := c.enqueue(ctx, []model.WebhookDelivery{d}); err != nil {
		return entity.WebhookDelivery{}, err
	}
	return toDeliveryEntity(d), nil
}

func (c *controller) ListDeliveries(ctx context.Context, userID, workspaceID, id, beforeID int64, limit int) ([]entity.WebhookDelivery, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return nil, err
	}
	rows, err := c.repo.ListWebhookDeliveries(ctx, w.ID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]entity.WebhookDelivery, len(rows))
	for i, d := range rows {
		out[i] = toDeliveryEntity(d)
	}
	return out, nil
}

func (c *controller) Redeliver(ctx context.Context, userID, workspaceID, id, deliveryID int64) (entity.WebhookDelivery, error) {
	w, err := c.own(ctx, userID, workspaceID, id)
	if err != nil {
		return entity.WebhookDelivery{}, err
	}
	if !w.Enabled {
		return entity.WebhookDelivery{}, &entity.WebhookError{Message: "turn the webhook on to redeliver"}
	}
	old, err := c.repo.GetWebhookDelivery(ctx, deliveryID)
	if err != nil {
		return entity.WebhookDelivery{}, err
	}
	if old.WebhookID != w.ID {
		return entity.WebhookDelivery{}, entity.ErrNotFound
	}
	if old.Status == model.WebhookDeliveryPending {
		return entity.WebhookDelivery{}, &entity.WebhookError{Message: "the delivery is still being tried"}
	}
	d := c.newDelivery(w.ID, old.EventType, c.now(), old.Payload, old.MessageID)
	if err := c.enqueue(ctx, []model.WebhookDelivery{d}); err != nil {
		return entity.WebhookDelivery{}, err
	}
	return toDeliveryEntity(d), nil
}

// newDelivery is a pending delivery of payload to a webhook; messageID is
// a redelivery's, empty for a new message.
func (c *controller) newDelivery(webhookID int64, typ string, at time.Time, payload []byte, messageID string) model.WebhookDelivery {
	id := c.ids.NextID()
	if messageID == "" {
		messageID = "msg_" + idString(id)
	}
	return model.WebhookDelivery{
		ID: id, WebhookID: webhookID, MessageID: messageID, EventType: typ, CreatedAt: at,
		Payload: payload, Status: model.WebhookDeliveryPending, NextAttemptAt: at, History: "[]",
	}
}

// emit publishes a change to a webhook, for telemetry and notices.
func (c *controller) emit(ctx context.Context, action entity.Action, w model.Webhook) {
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, WorkspaceID: w.WorkspaceID, UserID: w.UserID,
		ResourceType: entity.ResourceWebhook, ResourceID: w.ID, Actor: entity.ActorHuman, Origin: entity.OriginAPI,
	}})
}

// isNotFound reports a row that is gone.
func isNotFound(err error) bool { return errors.Is(err, entity.ErrNotFound) }
