// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
)

type (
	Params struct {
		Repository base.Repository
		PubSub     pubsub.Service
		IDGen      idgen.Service
		// Targets are the add-ons' trigger targets, which make the work of
		// a trigger into one; a trigger into a target none has is skipped.
		Targets []*addon.TriggerTarget
	}

	Controller interface {
		Start(ctx context.Context) error
		// Prepare says what the global triggers of a published event make of
		// it, for the caller to make. With an error, what it returns is not
		// everything.
		Prepare(ctx context.Context, ev entity.EventPublishedPayload) ([]Work, error)
	}

	// Work is what one trigger makes of one published event: a task in a
	// workspace, or an add-on's own work.
	Work struct {
		TriggerID int64
		// Client is who the work is written as.
		Client audit.Client
		// Task is the task to store, nil for an add-on's target; Announce
		// tells of it once stored.
		Task     *model.Task
		Announce func(ctx context.Context)
		// Make has the add-on make its work, nil for a task. Its error is
		// logged already: the add-on refused, or could not.
		Make func(ctx context.Context) error
	}

	controller struct {
		repo    base.Repository
		pubsub  pubsub.Service
		ids     idgen.Service
		targets []*addon.TriggerTarget
	}
)

func New(p Params) Controller {
	return &controller{
		repo:    p.Repository,
		pubsub:  p.PubSub,
		ids:     p.IDGen,
		targets: p.Targets,
	}
}

func (c *controller) Start(ctx context.Context) error {
	res, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicEvents})
	if err != nil {
		return fmt.Errorf("failed to subscribe to events topic: %w", err)
	}

	// Deleting or archiving a workspace removes its triggers and steps, but
	// rows left behind before either did would be drawn and skipped forever.
	if n, err := c.repo.SystemDeleteOrphanedEventRouting(ctx); err != nil {
		zlog.Warn().Err(err).Msg("[event-consumer] failed to delete triggers and steps of deleted or archived workspaces")
	} else if n > 0 {
		zlog.Info().Int64("rows", n).Msg("[event-consumer] deleted triggers and steps of deleted or archived workspaces")
	}

	zlog.Info().Msg("[event-consumer] started controller")

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-res.Events:
				if !ok {
					zlog.Warn().Msg("[event-consumer] pubsub channel closed")
					return
				}
				ev, ok := msg.(entity.EventPublishedPayload)
				if !ok {
					continue
				}
				go c.processEvent(context.Background(), ev)
			}
		}
	}()

	return nil
}

// maxWorkflowDepth bounds how many hops one workflow run may take.
//
// Cycles are rejected when a step is created, so a well-formed graph can never
// reach this. It is a backstop for the cases setup validation cannot see: a
// graph edited mid-run, or rows written before that validation existed. Without
// it, one bad edge spawns tasks forever.
const maxWorkflowDepth = 32

func (c *controller) processEvent(ctx context.Context, ev entity.EventPublishedPayload) {
	faqText := renderFAQ(ev.FAQ)

	// A publish carrying a workflow additionally runs that workflow's steps.
	if ev.WorkflowID != 0 {
		c.processWorkflowEvent(ctx, ev, faqText)
	}

	// Global triggers fire either way: the event was genuinely published, so
	// anything subscribed to it hears about it, workflow or not. A workflow
	// adds routing on top of an event rather than replacing it.
	works, err := c.Prepare(ctx, ev)
	if err != nil {
		zlog.Warn().Err(err).Int64("eventID", ev.EventID).Msg("[event-consumer] failed to read what the event sets off")
	}
	for _, w := range works {
		if w.Task == nil {
			_ = w.Make(ctx) // logged there
			continue
		}
		if _, err := c.repo.CreateTask(audit.ContextWithClient(ctx, w.Client), *w.Task); err != nil {
			zlog.Warn().Err(err).Int64("triggerID", w.TriggerID).Msg("[event-consumer] failed to create task")
			continue
		}
		w.Announce(ctx)
	}
}

func (c *controller) Prepare(ctx context.Context, ev entity.EventPublishedPayload) ([]Work, error) {
	triggers, err := c.repo.SystemListEventTriggersByEventID(ctx, ev.EventID)
	if err != nil {
		return nil, fmt.Errorf("list triggers: %w", err)
	}
	faqText := renderFAQ(ev.FAQ)
	var works []Work
	var errs []error
	for _, trigger := range triggers {
		// Whatever the trigger makes is the server's work for its owner, set
		// off by an event: the add-on's too, so its own lines say so.
		client := audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceEvent,
			UserID: monoflake.ID(trigger.UserID).String()}
		// Deliberately not carrying the workflow onto these tasks. A global
		// subscriber is outside the workflow, so its own chain continues
		// through global triggers; inheriting the workflow would drag an
		// unrelated pipeline into a graph that never declared it.
		if trigger.TargetKind != "" {
			works = append(works, Work{TriggerID: trigger.ID, Client: client, Make: func(ctx context.Context) error {
				return c.fireTarget(audit.ContextWithClient(ctx, client), trigger, ev, faqText)
			}})
			continue
		}
		task, ok, err := c.triggeredTask(audit.ContextWithClient(ctx, client), trigger, ev, faqText)
		if err != nil {
			errs = append(errs, err)
		}
		if !ok {
			continue
		}
		works = append(works, Work{TriggerID: trigger.ID, Client: client, Task: &task, Announce: func(ctx context.Context) {
			fired(trigger, ev).Str("workspace_id", monoflake.ID(task.WorkspaceID).String()).
				Str("task_id", monoflake.ID(task.ID).String()).Msg("[event-consumer] event trigger fired")
			c.announce(audit.ContextWithClient(ctx, client), task)
		}})
	}
	return works, errors.Join(errs...)
}

// announce tells of a task an event made.
func (c *controller) announce(ctx context.Context, task model.Task) {
	c.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskCreate,
			WorkspaceID:  task.WorkspaceID,
			UserID:       task.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   task.ID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginAPI,
		},
	})
}

// processWorkflowEvent advances one hop of a workflow run.
func (c *controller) processWorkflowEvent(ctx context.Context, ev entity.EventPublishedPayload, faqText string) {
	if ev.Depth >= maxWorkflowDepth {
		zlog.Warn().
			Int64("workflowID", ev.WorkflowID).
			Int64("eventID", ev.EventID).
			Int("depth", ev.Depth).
			Msg("[event-consumer] workflow hop limit reached, stopping run")
		return
	}

	steps, err := c.repo.SystemListWorkflowStepsByEvent(ctx, ev.WorkflowID, ev.EventID)
	if err != nil || len(steps) == 0 {
		return
	}

	for _, step := range steps {
		sctx := audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceWorkflowStep,
			UserID: monoflake.ID(step.UserID).String()})
		c.createWorkflowTask(sctx, step, ev, faqText)
	}
}

// triggeredTask is the task a trigger into a workspace makes of ev, false when
// it makes none. An error is a read that failed, which may pass later; the
// task may still be returned, without what that read would have added.
func (c *controller) triggeredTask(ctx context.Context, trigger model.EventTrigger, ev entity.EventPublishedPayload, faqText string) (model.Task, bool, error) {
	title := renderTitle(trigger.Title, ev)
	if title == "" {
		zlog.Warn().Int64("triggerID", trigger.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return model.Task{}, false, nil
	}
	body := renderTemplate(trigger.Body, ev.Payload, faqText)

	ws, ok, err := c.targetWorkspace(ctx, trigger.WorkspaceID, "triggerID", trigger.ID)
	if !ok {
		return model.Task{}, false, err
	}

	// The ID is claimed before the body is built so the instruction can tell the
	// agent which task it is publishing for.
	taskID := c.ids.NextID()

	// If the trigger chains to another event, append publish instruction to the
	// body. A global subscriber is outside any workflow, so no workflow is named.
	var readErr error
	if trigger.EmitEventID != 0 {
		if emitEv, evErr := c.repo.GetEvent(ctx, trigger.EmitEventID, ws.UserID); evErr == nil {
			body += eventinstruction.Build(eventinstruction.Params{
				EventName:         emitEv.Name,
				TaskID:            monoflake.ID(taskID).String(),
				PayloadGuidelines: emitEv.PayloadGuidelines,
			})
		} else {
			if !errors.Is(evErr, base.ErrNotFound) {
				readErr = fmt.Errorf("read chained event: %w", evErr)
			}
			zlog.Warn().Err(evErr).Int64("emitEventID", trigger.EmitEventID).Int64("triggerID", trigger.ID).
				Msg("[event-consumer] failed to resolve chained event, on-completion publishEvent instruction omitted")
		}
	}

	now := time.Now()
	return model.Task{
		ID:               taskID,
		CreatedAt:        now,
		UpdatedAt:        now,
		WorkspaceID:      trigger.WorkspaceID,
		UserID:           ws.UserID,
		CreatedBy:        "agent",
		Assignee:         trigger.Assignee,
		Status:           "notstarted",
		Title:            title,
		Body:             body,
		AllowAllCommands: trigger.AllowAllCommands,
		ClearContext:     ws.ClearContextDefault,
		TriggerID:        trigger.EventID,
		EventID:          trigger.EmitEventID,
	}, true, readErr
}

// fireTarget has the add-on whose target a trigger names make its work, as
// the trigger's owner; it is skipped when no add-on that is on has the
// target, or the add-on refuses.
func (c *controller) fireTarget(ctx context.Context, trigger model.EventTrigger, ev entity.EventPublishedPayload, faqText string) error {
	i := slices.IndexFunc(c.targets, func(t *addon.TriggerTarget) bool { return t.Kind == trigger.TargetKind })
	if i < 0 {
		return nil
	}
	title := renderTitle(trigger.Title, ev)
	if title == "" {
		zlog.Warn().Int64("triggerID", trigger.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return nil
	}
	t := addon.Trigger{ID: trigger.ID, UserID: trigger.UserID, EventID: trigger.EventID, TargetID: trigger.TargetID, Title: trigger.Title, Body: trigger.Body}
	if err := c.targets[i].Fire(ctx, t, title, renderTemplate(trigger.Body, ev.Payload, faqText)); err != nil {
		zlog.Info().Err(err).Int64("triggerID", trigger.ID).Str("target", trigger.TargetKind).Msg("[event-consumer] nothing made, skipping")
		return err
	}
	fired(trigger, ev).Str("target_kind", trigger.TargetKind).
		Str("target_id", monoflake.ID(trigger.TargetID).String()).Msg("[event-consumer] event trigger fired")
	return nil
}

// fired is the log line of trigger fired by ev, naming the hook delivery
// that published ev when one did. A run is not audited (its trigger is),
// but its ids let a delivery be followed to the task it made.
func fired(trigger model.EventTrigger, ev entity.EventPublishedPayload) *zerolog.Event {
	e := zlog.Debug().Str("user_id", monoflake.ID(trigger.UserID).String()).Str("event_trigger_id", monoflake.ID(trigger.ID).String()).
		Str("event_id", monoflake.ID(ev.EventID).String())
	if ev.DeliveryID != 0 {
		e = e.Str("delivery_id", monoflake.ID(ev.DeliveryID).String())
	}
	return e
}

// targetWorkspace resolves the workspace a trigger or step creates its task in.
// SystemGetWorkspace does not filter archived workspaces, and a task created in
// one is seen by nobody, so an archived target is skipped like a missing one.
// Archiving deletes a workspace's triggers and steps; this covers a publish
// that read them just before. A fork is skipped too: none may be a target,
// but one saved before that rule may still name one. An error is a read that
// failed, not a workspace that is gone.
func (c *controller) targetWorkspace(ctx context.Context, id int64, kind string, sourceID int64) (model.Workspace, bool, error) {
	ws, err := c.repo.SystemGetWorkspace(ctx, id)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", id).Int64(kind, sourceID).Msg("[event-consumer] workspace not found")
		if errors.Is(err, base.ErrNotFound) {
			err = nil
		}
		return model.Workspace{}, false, err
	}
	if ws.ArchivedAt != nil {
		zlog.Info().Int64("workspaceID", id).Int64(kind, sourceID).Msg("[event-consumer] workspace is archived, skipping")
		return model.Workspace{}, false, nil
	}
	if ws.ForkOfID != 0 {
		zlog.Info().Int64("workspaceID", id).Int64(kind, sourceID).Msg("[event-consumer] workspace is a fork, skipping")
		return model.Workspace{}, false, nil
	}
	return ws, true, nil
}

// createWorkflowTask creates one task for a workflow step and, when the step
// chains onward, arms that task to publish the next event.
//
// Like triggeredTask, but it also stores and announces the task, and stamps the workflow and its hop count onto
// the task so the run keeps its identity across the task boundary.
func (c *controller) createWorkflowTask(ctx context.Context, step model.WorkflowStep, ev entity.EventPublishedPayload, faqText string) {
	title := renderTitle(step.Title, ev)
	if title == "" {
		zlog.Warn().Int64("stepID", step.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return
	}
	body := renderTemplate(step.Body, ev.Payload, faqText)

	ws, ok, _ := c.targetWorkspace(ctx, step.WorkspaceID, "stepID", step.ID) // logged there
	if !ok {
		return
	}

	// The ID is claimed before the body is built so the instruction can tell the
	// agent which task it is publishing for.
	taskID := c.ids.NextID()

	// Naming the task in the instruction is what keeps the run identifiable: the
	// agent echoes it back on publish, and the workflow and hop count are read
	// from that task, so the next hop no longer depends on the server resolving
	// which task was publishing.
	if step.EmitEventID != 0 {
		if emitEv, evErr := c.repo.GetEvent(ctx, step.EmitEventID, ws.UserID); evErr == nil {
			body += eventinstruction.Build(eventinstruction.Params{
				EventName:         emitEv.Name,
				TaskID:            monoflake.ID(taskID).String(),
				PayloadGuidelines: emitEv.PayloadGuidelines,
			})
		} else {
			zlog.Warn().Err(evErr).Int64("emitEventID", step.EmitEventID).Int64("stepID", step.ID).
				Msg("[event-consumer] failed to resolve chained event, on-completion publishEvent instruction omitted")
		}
	}

	now := time.Now()
	task := model.Task{
		ID:               taskID,
		CreatedAt:        now,
		UpdatedAt:        now,
		WorkspaceID:      step.WorkspaceID,
		UserID:           ws.UserID,
		CreatedBy:        "agent",
		Assignee:         step.Assignee,
		Status:           "notstarted",
		Title:            title,
		Body:             body,
		AllowAllCommands: step.AllowAllCommands,
		ClearContext:     ws.ClearContextDefault,
		TriggerID:        step.EventID,
		EventID:          step.EmitEventID,
		WorkflowID:       step.WorkflowID,
		WorkflowDepth:    ev.Depth + 1,
	}

	created, err := c.repo.CreateTask(ctx, task)
	if err != nil {
		zlog.Warn().Err(err).Int64("stepID", step.ID).Msg("[event-consumer] failed to create task")
		return
	}
	zlog.Debug().Str("user_id", monoflake.ID(step.UserID).String()).Str("workflow_id", monoflake.ID(step.WorkflowID).String()).
		Str("workflow_step_id", monoflake.ID(step.ID).String()).Str("event_id", monoflake.ID(ev.EventID).String()).
		Str("workspace_id", monoflake.ID(step.WorkspaceID).String()).Str("task_id", monoflake.ID(created.ID).String()).
		Msg("[event-consumer] workflow step ran")

	c.announce(ctx, created)
}

// maxTitleLength is the longest task title, in characters: the column's size.
const maxTitleLength = 255

// renderTitle is a trigger's or step's title for one event: {{EVENT_SUBJECT}}
// becomes the event's subject, and nothing else is substituted, since a
// payload may be 64 KiB. A title that is only the placeholder, for an event
// without a subject, is the event's name; a title left blank stays blank.
func renderTitle(s string, ev entity.EventPublishedPayload) string {
	if !strings.Contains(s, "{{EVENT_SUBJECT}}") {
		return strings.TrimSpace(s)
	}
	title := strings.Join(strings.Fields(strings.ReplaceAll(s, "{{EVENT_SUBJECT}}", ev.Subject)), " ")
	if title == "" {
		title = ev.Name
	}
	if runes := []rune(title); len(runes) > maxTitleLength {
		title = strings.TrimSpace(string(runes[:maxTitleLength-1])) + "…"
	}
	return title
}

// renderTemplate substitutes {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} in s. A NUL
// is dropped: Postgres refuses one, so the task could never be stored.
func renderTemplate(s string, payload string, faqText string) string {
	s = strings.ReplaceAll(s, "{{EVENT_PAYLOAD}}", payload)
	s = strings.ReplaceAll(s, "{{EVENT_FAQ}}", faqText)
	return strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
}

// renderFAQ formats FAQ items as human-readable Q/A text.
func renderFAQ(faq []entity.EventFAQ) string {
	if len(faq) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, f := range faq {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString("Q: ")
		sb.WriteString(f.Q)
		sb.WriteString("\nA: ")
		sb.WriteString(f.A)
	}
	return sb.String()
}
