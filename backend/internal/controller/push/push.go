// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	"github.com/agentrq/agentrq/backend/internal/service/egress"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/toolinput"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

type (
	Config struct {
		VAPIDPublicKey  string `yaml:"vapidPublicKey"`
		VAPIDPrivateKey string `yaml:"vapidPrivateKey"`
		Subscriber      string `yaml:"subscriber"`
	}

	Params struct {
		Config     Config
		Repository base.Repository
		PubSub     pubsub.Service
		IDGen      idgen.Service
		// BasePath is cfg.App.BasePath — the reverse-proxy prefix the SPA is
		// served under (e.g. /abc/def), or "" at the root. A notification is
		// opened by the service worker via clients.openWindow, which never
		// goes through Vue Router and has no way to learn this on its own, so
		// the backend has to bake it into the URL it sends.
		BasePath string
		// KeptOut is whether an account is kept from signing in, which is then
		// sent nothing; nil keeps nobody out.
		KeptOut func(ctx context.Context, userID int64) bool
		// Client sends the pushes. Nil is a client that reaches public
		// addresses only.
		Client *http.Client
	}

	Controller interface {
		Start(ctx context.Context) error
		SaveSubscription(ctx context.Context, req entity.SavePushSubscriptionRequest) error
		DeleteSubscription(ctx context.Context, req entity.DeletePushSubscriptionRequest) error
		DeleteSubscriptionByWorkspace(ctx context.Context, req entity.DeletePushSubscriptionByWorkspaceRequest) error
		CheckSubscription(ctx context.Context, req entity.CheckPushSubscriptionRequest) (bool, error)
		VAPIDPublicKey() string
		IsEnabled() bool
	}

	controller struct {
		cfg      Config
		repo     base.Repository
		pubsub   pubsub.Service
		ids      idgen.Service
		basePath string
		vapid    *vapidTokens
		keptOut  func(ctx context.Context, userID int64) bool
	}

	pushPayload struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		URL   string `json:"url"`
		Tag   string `json:"tag"`
	}
)

const (
	PushTypeTaskCreate    = "task_create"
	PushTypeTaskUpdate    = "task_update"
	PushTypeMessageCreate = "message_create"
	// PushTypeAgentNeedsInput is the agent's question waiting on its
	// terminal, sent only when the workspace asks for it.
	PushTypeAgentNeedsInput = "agent_needs_input"
)

func New(p Params) Controller {
	client := p.Client
	if client == nil {
		client = egress.PublicClient(sendTimeout)
	}
	return &controller{
		cfg:      p.Config,
		repo:     p.Repository,
		pubsub:   p.PubSub,
		ids:      p.IDGen,
		basePath: p.BasePath,
		keptOut:  p.KeptOut,
		vapid:    newVAPIDTokens(client),
	}
}

// sendTimeout bounds one push: a push service that is slow or away is given up
// on.
var sendTimeout = 10 * time.Second

// sendsAtOnce is how many of one event's pushes are in flight together, so a
// slow one holds up no other device.
const sendsAtOnce = 8

// checkEndpoint refuses a subscription's address no browser's push service
// has: anything but https on a public host. It reads the address alone; what
// the name resolves to is checked at every send.
func checkEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return entity.ErrPushEndpoint
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if egress.IsLoopback(ip) || egress.IsSpecialUseIP(ip) {
			return entity.ErrPushEndpoint
		}
		return nil
	}
	if !egress.PublicName(u.Hostname()) {
		return entity.ErrPushEndpoint
	}
	return nil
}

func (c *controller) IsEnabled() bool {
	return c.cfg.VAPIDPublicKey != "" && c.cfg.VAPIDPrivateKey != ""
}

func (c *controller) VAPIDPublicKey() string {
	return c.cfg.VAPIDPublicKey
}

func (c *controller) SaveSubscription(ctx context.Context, req entity.SavePushSubscriptionRequest) error {
	if err := checkEndpoint(req.Endpoint); err != nil {
		return err
	}
	sub := model.PushSubscription{
		ID:          c.ids.NextID(),
		UserID:      req.UserID,
		WorkspaceID: req.WorkspaceID,
		Endpoint:    req.Endpoint,
		P256dh:      req.P256dh,
		Auth:        req.Auth,
		UserAgent:   column.Fit(req.UserAgent, 255),
		Types:       strings.Join(req.Types, ","),
	}
	if err := c.repo.SavePushSubscription(ctx, sub); err != nil {
		return err
	}
	// The endpoint and keys are the browser's credentials: never logged.
	auditPush(ctx, audit.WorkspacePushSubscribe, req.WorkspaceID).Str("subscription_id", monoflake.ID(sub.ID).String()).Msg("push subscribed")
	return nil
}

func (c *controller) DeleteSubscription(ctx context.Context, req entity.DeletePushSubscriptionRequest) error {
	if err := c.repo.DeletePushSubscription(ctx, req.UserID, req.Endpoint); err != nil {
		return err
	}
	auditPush(ctx, audit.WorkspacePushUnsubscribe, 0).Msg("push unsubscribed")
	return nil
}

func (c *controller) DeleteSubscriptionByWorkspace(ctx context.Context, req entity.DeletePushSubscriptionByWorkspaceRequest) error {
	if err := c.repo.DeletePushSubscriptionByWorkspace(ctx, req.UserID, req.WorkspaceID, req.Endpoint); err != nil {
		return err
	}
	auditPush(ctx, audit.WorkspacePushUnsubscribe, req.WorkspaceID).Msg("push unsubscribed")
	return nil
}

// auditPush starts the audit line of a push subscription change, for a
// workspace or, at 0, every workspace.
func auditPush(ctx context.Context, a audit.Action, workspaceID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if workspaceID != 0 {
		e = e.Str("workspace_id", monoflake.ID(workspaceID).String())
	}
	return e
}

func (c *controller) CheckSubscription(ctx context.Context, req entity.CheckPushSubscriptionRequest) (bool, error) {
	return c.repo.GetPushSubscriptionForWorkspace(ctx, req.UserID, req.WorkspaceID, req.Endpoint)
}

func (c *controller) Start(ctx context.Context) error {
	if !c.IsEnabled() {
		zlog.Info().Msg("[push] VAPID keys not configured — push notifications disabled")
		return nil
	}

	res, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return fmt.Errorf("failed to subscribe to CRUD topic: %w", err)
	}

	zlog.Info().Msg("[push] started controller")

	go func() {
		var handling sync.WaitGroup
		defer func() {
			handling.Wait()
			res.Done()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-res.Events:
				if !ok {
					zlog.Info().Msg("[push] pubsub channel closed")
					return
				}
				ev, ok := msg.(entity.CRUDEvent)
				if !ok {
					continue
				}
				handling.Go(func() { c.processEvent(context.Background(), ev) })
			}
		}
	}()

	return nil
}

func (c *controller) processEvent(ctx context.Context, ev entity.CRUDEvent) {
	defer recovery.Log("[push] handling an event")
	ctx = noticerepo.Event(ctx)
	ws, err := c.repo.SystemGetWorkspace(ctx, ev.WorkspaceID)
	if err != nil {
		unread(err, "workspace", ev.WorkspaceID)
		return
	}
	ownerID := ws.UserID

	workspaceIDStr := monoflake.ID(ev.WorkspaceID).String()
	triggers := eventTriggers(ws)

	switch ev.ResourceType {
	case entity.ResourceTask:
		t, err := c.repo.SystemGetTask(ctx, ev.ResourceID)
		if err != nil {
			unread(err, "task", ev.ResourceID)
			return
		}
		// Only notify the workspace owner when the agent creates/updates a task
		if ev.Actor != entity.ActorAgent {
			return
		}
		switch {
		case ev.Action == entity.ActionTaskCreate && triggers.TaskCreated:
			c.sendToUser(ctx, ownerID, ev.WorkspaceID, ws.ContentID(), PushTypeTaskCreate, taskCreatePayload(c.basePath, ws.Name, workspaceIDStr, t))
		// Not ActionTaskComplete: a completion raises ActionTaskUpdate too, and
		// would notify twice.
		case ev.Action == entity.ActionTaskUpdate && ev.StatusChanged && triggers.TaskStatusUpdated:
			c.sendToUser(ctx, ownerID, ev.WorkspaceID, ws.ContentID(), PushTypeTaskUpdate, taskStatusPayload(c.basePath, ws.Name, workspaceIDStr, t))
		}
		return

	case entity.ResourceMessage:
		if ev.Action != entity.ActionMessageCreate {
			return
		}
		m, err := c.repo.SystemGetMessage(ctx, ev.ResourceID)
		if err != nil {
			unread(err, "message", ev.ResourceID)
			return
		}
		// Only notify on agent replies, and not on the agent's own telemetry
		if m.Sender != "agent" || isSilentTelemetry(m) {
			return
		}
		// An approval asked for is the agent needing you, as in email.
		if !triggers.TaskReceivedMessage && !(triggers.AgentNeedsInput && messageType(m) == "permission_request") {
			return
		}
		t, err := c.repo.SystemGetTask(ctx, m.TaskID)
		if err != nil {
			unread(err, "task", m.TaskID)
			return
		}
		c.sendToUser(ctx, ownerID, ev.WorkspaceID, ws.ContentID(), PushTypeMessageCreate, replyPayload(c.basePath, workspaceIDStr, t, m))
		return

	case entity.ResourceSession:
		if ev.Action != entity.ActionSessionAsking || !triggers.AgentNeedsInput {
			return
		}
		var taskID int64
		if tasks, err := c.repo.LatestOngoingAgentTasks(ctx, ownerID); err == nil {
			taskID = tasks[ws.ID]
		}
		c.sendToUser(ctx, ownerID, ev.WorkspaceID, ws.ContentID(), PushTypeAgentNeedsInput, agentAskingPayload(c.basePath, ws.Name, workspaceIDStr, taskID, ev.ResourceID))
		return

	default:
		return
	}
}

// unread logs a notice a failed read lost. A row that is gone has none.
func unread(err error, what string, id int64) {
	if !errors.Is(err, base.ErrNotFound) {
		zlog.Error().Err(err).Int64("id", id).Msg("[push] failed to get " + what + ": notification not sent")
	}
}

// pushTriggers are the workspace's Event Triggers that push follows, as email
// does: an event whose trigger is off is not pushed.
type pushTriggers struct {
	TaskCreated         bool
	TaskStatusUpdated   bool
	TaskReceivedMessage bool
	AgentNeedsInput     bool
}

// eventTriggers reads the workspace's triggers, all off when it has none or
// they cannot be read.
func eventTriggers(ws model.Workspace) pushTriggers {
	var t pushTriggers
	if json.Unmarshal(ws.NotificationSettings, &t) != nil {
		return pushTriggers{}
	}
	return t
}

// silentTelemetryTypes are the agent telemetry message types that never
// notify: the agent working, not saying anything. A notice still does.
var silentTelemetryTypes = map[string]bool{
	"agent_thought": true,
	"agent_plan":    true,
	"agent_usage":   true,
}

// isSilentTelemetry reports whether m is agent telemetry that should not notify.
func isSilentTelemetry(m model.Message) bool {
	return silentTelemetryTypes[messageType(m)]
}

// messageType is the type in m's metadata, "" when it has none.
func messageType(m model.Message) string {
	var meta struct {
		Type string `json:"type"`
	}
	if len(m.Metadata) == 0 || json.Unmarshal(m.Metadata, &meta) != nil {
		return ""
	}
	return meta.Type
}

// taskURL is the path a task-related notification opens on click. It must
// point at the task, not just its workspace, or the notification is a
// dead end the user has to re-navigate from.
//
// basePath is prepended raw (no separator): it is already normalized to ""
// or a leading-slash, no-trailing-slash prefix by app.go, the same value the
// SPA itself is served under. This URL is opened by the service worker's
// clients.openWindow, a browser API with no notion of the app's router or its
// base — unlike a client-side router.push, it resolves an absolute path
// against the origin root, so a deployment served under a reverse-proxy
// prefix needs that prefix baked in here or the notification 404s.
func taskURL(basePath, workspaceIDStr string, taskID int64) string {
	return fmt.Sprintf("%s/workspaces/%s/tasks/%s", basePath, workspaceIDStr, monoflake.ID(taskID).String())
}

func taskCreatePayload(basePath, wsName, workspaceIDStr string, t model.Task) pushPayload {
	return pushPayload{
		Title: fmt.Sprintf("New task: %s", truncate(t.Title, 60)),
		Body:  wsName,
		URL:   taskURL(basePath, workspaceIDStr, t.ID),
		Tag:   fmt.Sprintf("task-create-%d", t.ID),
	}
}

func taskStatusPayload(basePath, wsName, workspaceIDStr string, t model.Task) pushPayload {
	return pushPayload{
		Title: fmt.Sprintf("Task %s: %s", strings.ToUpper(t.Status), truncate(t.Title, 50)),
		Body:  wsName,
		URL:   taskURL(basePath, workspaceIDStr, t.ID),
		Tag:   fmt.Sprintf("task-status-%d", t.ID),
	}
}

// replyPayload is an agent's message. An approval names the tool alone: the
// message's text is the agent's description, which is not what will run.
func replyPayload(basePath, workspaceIDStr string, t model.Task, m model.Message) pushPayload {
	title, body := "Reply on: ", truncate(m.Text, 100)
	if messageType(m) == "permission_request" {
		title = "Approval needed: "
		body = fmt.Sprintf("The agent asks to use %s. Open the task to see what will run.", truncate(toolinput.OfCard(m.Metadata).Tool, 40))
	}
	return pushPayload{
		Title: title + truncate(t.Title, 55),
		Body:  body,
		URL:   taskURL(basePath, workspaceIDStr, t.ID),
		Tag:   fmt.Sprintf("reply-%d", m.ID),
	}
}

// agentAskingPayload says the agent's question waits on its terminal, opening
// the task it works on, or its workspace when taskID is 0.
func agentAskingPayload(basePath, wsName, workspaceIDStr string, taskID, sessionID int64) pushPayload {
	url := fmt.Sprintf("%s/workspaces/%s", basePath, workspaceIDStr)
	if taskID != 0 {
		url = taskURL(basePath, workspaceIDStr, taskID)
	}
	return pushPayload{
		Title: "Agent needs you",
		Body:  fmt.Sprintf("%s: a question is waiting in the terminal", truncate(wsName, 60)),
		URL:   url,
		Tag:   fmt.Sprintf("agent-asking-%d", sessionID),
	}
}

// sendToUser notifies the user's subscriptions for workspaceID. A fork has
// none of its own — the browser subscribed on the parent's page — so when it has
// no subscription, those of fallbackID (the parent; 0 or equal means none) are used.
func (c *controller) sendToUser(ctx context.Context, userID int64, workspaceID, fallbackID int64, eventType string, payload pushPayload) {
	subs, err := c.repo.ListPushSubscriptionsByUserAndWorkspace(ctx, userID, workspaceID)
	if err != nil {
		unread(err, "subscriptions", workspaceID)
		return
	}
	if len(subs) == 0 && fallbackID != 0 && fallbackID != workspaceID {
		subs, err = c.repo.ListPushSubscriptionsByUserAndWorkspace(ctx, userID, fallbackID)
		if err != nil {
			unread(err, "subscriptions", fallbackID)
			return
		}
	}
	if len(subs) == 0 || c.keptOut != nil && c.keptOut(ctx, userID) {
		return
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return
	}

	subscriber := vapidSubscriber(c.cfg.Subscriber)
	// The library pads the message in its own buffer: clipped, each send pads a copy.
	data = slices.Clip(data)

	var wg sync.WaitGroup
	slots := make(chan struct{}, sendsAtOnce)
	for _, sub := range subs {
		if !subscriptionAllowsType(sub.Types, eventType) {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		recovery.Go("[push] sending a notification", func() {
			defer func() { <-slots; wg.Done() }()
			c.send(ctx, userID, sub, data, subscriber)
		})
	}
	wg.Wait()
}

// send pushes data to one subscription, and deletes one its push service says
// is gone.
func (c *controller) send(ctx context.Context, userID int64, sub model.PushSubscription, data []byte, subscriber string) {
	wpSub := &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys: webpush.Keys{
			P256dh: sub.P256dh,
			Auth:   sub.Auth,
		},
	}
	resp, err := webpush.SendNotification(data, wpSub, &webpush.Options{
		VAPIDPublicKey:  c.cfg.VAPIDPublicKey,
		VAPIDPrivateKey: c.cfg.VAPIDPrivateKey,
		Subscriber:      subscriber,
		TTL:             3600,
		HTTPClient:      c.vapid,
	})
	if err != nil {
		// The client's error quotes the whole address: only its cause is logged.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		logged(zlog.Warn().Err(err), sub).Msg("[push] failed to send notification")
		return
	}
	reason, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	resp.Body.Close()

	// webpush.SendNotification only returns a non-nil error for transport-level
	// failures; a delivered-but-rejected request comes back here with err == nil and
	// the failure encoded in the status code. Per RFC 8030 §7.3 the push service
	// returns 404 Not Found or 410 Gone once a subscription no longer exists, so
	// prune it — otherwise it lingers in the DB and every future event re-attempts
	// delivery to a dead endpoint.
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		if c.repo.DeletePushSubscription(ctx, userID, sub.Endpoint) == nil {
			// The server's own work for the owner, whoever's write sent the
			// push; the endpoint is a URL only its browser should know.
			audit.Success(audit.WorkspacePushUnsubscribe, audit.ActorSystem, audit.RequestSourceInternal).
				Str("user_id", monoflake.ID(userID).String()).Str("push_subscription_id", monoflake.ID(sub.ID).String()).
				Str("cause", "gone").Int("status", resp.StatusCode).Msg("dead push subscription deleted")
		}
	case resp.StatusCode >= 300:
		// Any other refusal is ours to fix, such as Apple's 403 BadJwtToken.
		logged(zlog.Warn().Int("status", resp.StatusCode).Str("reason", string(reason)), sub).
			Msg("[push] push service refused notification")
	}
}

// logged names sub in a line by its id and its push service: the rest of its
// address lets its holder send to the browser.
func logged(e *zerolog.Event, sub model.PushSubscription) *zerolog.Event {
	return e.Str("push_subscription_id", monoflake.ID(sub.ID).String()).Str("endpoint", svclog.Origin(sub.Endpoint))
}

// defaultSubscriber is the VAPID contact used when none is configured.
const defaultSubscriber = "hi@example.com"

// vapidSubscriber is the subscriber as webpush-go wants it. The library adds
// "mailto:" to anything that is not an https URL, so a configured "mailto:"
// must go or the JWT's sub reads "mailto:mailto:…", which Apple's push service
// refuses with 403 BadJwtToken (Chrome's and Firefox's accept it).
func vapidSubscriber(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= len("mailto:") && strings.EqualFold(s[:len("mailto:")], "mailto:") {
		s = strings.TrimSpace(s[len("mailto:"):])
	}
	if s == "" {
		return defaultSubscriber
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// subscriptionAllowsType returns true when the subscription has opted into the
// given event type. An empty stored types string means all types are allowed.
func subscriptionAllowsType(storedTypes string, eventType string) bool {
	if storedTypes == "" {
		return true
	}
	for _, t := range strings.Split(storedTypes, ",") {
		if strings.TrimSpace(t) == eventType {
			return true
		}
	}
	return false
}
