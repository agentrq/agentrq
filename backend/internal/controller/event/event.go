// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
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
		// Start deletes the triggers and steps whose workspace is gone.
		Start(ctx context.Context)
		// Publish makes what an event an agent published sets off. Its tasks
		// are stored, all of them or with an error none, before it returns; with
		// ErrUnknown, all or none.
		Publish(ev entity.EventPublishedPayload) error
		// Prepare says what a published event sets off, its workflow's steps
		// and its global triggers, for the caller to make: everything, or an
		// error.
		Prepare(ctx context.Context, ev entity.EventPublishedPayload) ([]Work, error)
	}

	// Work is what one trigger, or one workflow step, makes of one published
	// event: a task in a workspace, or an add-on's own work.
	Work struct {
		// TriggerID is the trigger's, 0 for a step.
		TriggerID int64
		// Client is who the work is written as.
		Client audit.Client
		// Task is the task to store, nil for an add-on's target; Announce
		// tells of it once stored.
		Task     *entity.Task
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

func (c *controller) Start(ctx context.Context) {
	// Deleting or archiving a workspace removes its triggers and steps, but
	// rows left behind before either did would be drawn and skipped forever.
	if n, err := c.repo.SystemDeleteOrphanedEventRouting(ctx); err != nil {
		zlog.Warn().Err(err).Msg("[event-consumer] failed to delete triggers and steps of deleted or archived workspaces")
	} else if n > 0 {
		zlog.Info().Int64("rows", n).Msg("[event-consumer] deleted triggers and steps of deleted or archived workspaces")
	}
}

// maxWorkflowDepth bounds how many hops one workflow run may take.
//
// Cycles are rejected when a step is created, so a well-formed graph can never
// reach this. It is a backstop for the cases setup validation cannot see: a
// graph edited mid-run, or rows written before that validation existed. Without
// it, one bad edge spawns tasks forever.
const maxWorkflowDepth = 32

// lookTries and lookWait space the looks for tasks whose commit got no reply
// over some eight seconds, which outlasts a dropped connection; each may take
// lookTimeout.
const (
	lookTries   = 5
	lookWait    = 500 * time.Millisecond
	lookTimeout = time.Second
)

// publishTimeout ends the reads and the store of a publish, and then the wait
// for the add-ons' work: a connection that broke unnoticed answers nothing for
// minutes, and an agent that gives up on its answer, often after one,
// publishes again.
const publishTimeout = 15 * time.Second

// Publish answers only once the tasks are stored: made after the answer, a
// stop of the server lost them.
func (c *controller) Publish(ev entity.EventPublishedPayload) error {
	// The server's own work for the triggers' owners: neither the agent's name
	// nor the end of its request comes with it.
	ctx := context.Background()
	storeCtx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	works, err := c.Prepare(storeCtx, ev)
	if err != nil {
		return err
	}
	var tasks []model.Task
	var stored, toMake []Work
	for _, w := range works {
		if w.Task == nil {
			toMake = append(toMake, w)
			continue
		}
		tasks, stored = append(tasks, mapper.FromTaskEntityToTaskModel(*w.Task)), append(stored, w)
	}
	if len(tasks) > 0 {
		// Every trigger and step of an account's event is that account's.
		if err := c.repo.CreateTasks(audit.ContextWithClient(storeCtx, stored[0].Client), tasks); err != nil {
			if !errors.Is(err, base.ErrCommit) {
				return fmt.Errorf("store tasks: %w", err)
			}
			// Asked before the looks, which outlast the deadline themselves.
			cutOff := storeCtx.Err() != nil
			if err := c.settle(ctx, tasks[0].ID, err); err != nil {
				if cutOff {
					// Not refused: the database may still finish it.
					return errors.Join(ErrUnknown, err)
				}
				return err
			}
		}
	}
	for _, w := range stored {
		w.Announce(ctx)
	}
	// After the tasks, so that a failure to store them means nothing was made.
	made := make(chan struct{})
	go func() {
		defer close(made)
		for _, w := range toMake {
			makeWork(ctx, w)
		}
	}()
	select {
	case <-made:
	case <-time.After(publishTimeout):
		zlog.Warn().Int64("eventID", ev.EventID).Msg("[event-consumer] an add-on's work goes on after the answer")
	}
	return nil
}

// makeWork makes one add-on's work; a panic in it leaves the others to be made.
func makeWork(ctx context.Context, w Work) {
	defer recovery.Log("an add-on's work for an event")
	_ = w.Make(ctx) // logged there
}

// settle finds out whether the tasks of a commit that failed with cause are
// stored, by the first of them: only its reply may be lost, and an agent told
// of a failure publishes again. Not there yet says nothing until the last
// look: the database may still be at the commit.
func (c *controller) settle(ctx context.Context, taskID int64, cause error) error {
	var err error
	for try := range lookTries {
		if try > 0 {
			time.Sleep(lookWait << (try - 1))
		}
		if err = c.look(ctx, taskID); err == nil {
			return nil
		}
	}
	if errors.Is(err, base.ErrNotFound) {
		return fmt.Errorf("store tasks: %w", cause)
	}
	return errors.Join(ErrUnknown, cause)
}

// look reads the task, within lookTimeout: a connection that broke unnoticed
// answers nothing for minutes.
func (c *controller) look(ctx context.Context, taskID int64) error {
	ctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	_, err := c.repo.SystemGetTask(ctx, taskID)
	return err
}

func (c *controller) Prepare(ctx context.Context, ev entity.EventPublishedPayload) ([]Work, error) {
	faqText := renderFAQ(ev.FAQ)
	// Global triggers fire either way: the event was genuinely published, so
	// anything subscribed to it hears about it, workflow or not. A workflow
	// adds routing on top of an event rather than replacing it.
	works, err := c.prepareSteps(ctx, ev, faqText)
	if err != nil {
		return nil, err
	}
	triggers, err := c.repo.SystemListEventTriggersByEventID(ctx, ev.EventID)
	if err != nil {
		return nil, fmt.Errorf("list triggers: %w", err)
	}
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
		task, ok, err := c.triggeredTask(audit.ContextWithClient(ctx, client), trigger, "triggerID", ev, faqText)
		if err != nil {
			return nil, err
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
	return works, nil
}

// announce tells of a task an event made.
func (c *controller) announce(ctx context.Context, task entity.Task) {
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

// prepareSteps is one hop of a workflow run: the tasks of the steps ev sets
// off, none for a publish outside a workflow.
func (c *controller) prepareSteps(ctx context.Context, ev entity.EventPublishedPayload, faqText string) ([]Work, error) {
	if ev.WorkflowID == 0 {
		return nil, nil
	}
	if ev.Depth >= maxWorkflowDepth {
		zlog.Warn().
			Int64("workflowID", ev.WorkflowID).
			Int64("eventID", ev.EventID).
			Int("depth", ev.Depth).
			Msg("[event-consumer] workflow hop limit reached, stopping run")
		return nil, nil
	}
	steps, err := c.repo.SystemListWorkflowStepsByEvent(ctx, ev.WorkflowID, ev.EventID)
	if err != nil {
		return nil, fmt.Errorf("list workflow steps: %w", err)
	}
	var works []Work
	for _, step := range steps {
		client := audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceWorkflowStep,
			UserID: monoflake.ID(step.UserID).String()}
		// A step makes its task as a trigger does.
		task, ok, err := c.triggeredTask(audit.ContextWithClient(ctx, client), model.EventTrigger{
			ID: step.ID, UserID: step.UserID, EventID: step.EventID, WorkspaceID: step.WorkspaceID, EmitEventID: step.EmitEventID,
			Title: step.Title, Body: step.Body, Assignee: step.Assignee, AllowAllCommands: step.AllowAllCommands,
			MadeForUserID: step.MadeForUserID, ChangedForUserID: step.ChangedForUserID,
		}, "stepID", ev, faqText)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		// What keeps the run's identity across the task boundary: the agent
		// names the task when it publishes the next event, and the workflow and
		// hop count are read from it.
		task.WorkflowID, task.WorkflowDepth = step.WorkflowID, ev.Depth+1
		works = append(works, Work{Client: client, Task: &task, Announce: func(ctx context.Context) {
			zlog.Debug().Str("user_id", monoflake.ID(step.UserID).String()).Str("workflow_id", monoflake.ID(step.WorkflowID).String()).
				Str("workflow_step_id", monoflake.ID(step.ID).String()).Str("event_id", monoflake.ID(ev.EventID).String()).
				Str("workspace_id", monoflake.ID(step.WorkspaceID).String()).Str("task_id", monoflake.ID(task.ID).String()).
				Msg("[event-consumer] workflow step ran")
			c.announce(audit.ContextWithClient(ctx, client), task)
		}})
	}
	return works, nil
}

// triggeredTask is the task a trigger into a workspace makes of ev, false when
// it makes none; kind is what the log calls the trigger's id. An error is a
// read that failed, which may pass later.
func (c *controller) triggeredTask(ctx context.Context, trigger model.EventTrigger, kind string, ev entity.EventPublishedPayload, faqText string) (entity.Task, bool, error) {
	title := renderTitle(trigger.Title, ev)
	if title == "" {
		zlog.Warn().Int64(kind, trigger.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return entity.Task{}, false, nil
	}
	body := renderTemplate(trigger.Body, ev.Payload, faqText)

	ws, ok, err := c.targetWorkspace(ctx, trigger.WorkspaceID, kind, trigger.ID)
	if !ok {
		return entity.Task{}, false, err
	}
	if ws.UserID != trigger.UserID {
		zlog.Info().Int64("workspaceID", ws.ID).Int64(kind, trigger.ID).Msg("[event-consumer] workspace is another account's, skipping")
		return entity.Task{}, false, nil
	}

	// The ID is claimed before the body is built so the instruction can tell the
	// agent which task it is publishing for.
	taskID := c.ids.NextID()

	// If the trigger chains to another event, append publish instruction to the
	// body, naming the task.
	if trigger.EmitEventID != 0 {
		if emitEv, evErr := c.repo.GetEvent(ctx, trigger.EmitEventID, ws.UserID); evErr == nil {
			body += eventinstruction.Build(eventinstruction.Params{
				EventName:         emitEv.Name,
				TaskID:            monoflake.ID(taskID).String(),
				PayloadGuidelines: emitEv.PayloadGuidelines,
			})
		} else {
			if !errors.Is(evErr, base.ErrNotFound) {
				return entity.Task{}, false, fmt.Errorf("read chained event: %w", evErr)
			}
			zlog.Warn().Err(evErr).Int64("emitEventID", trigger.EmitEventID).Int64(kind, trigger.ID).
				Msg("[event-consumer] failed to resolve chained event, on-completion publishEvent instruction omitted")
		}
	}

	now := time.Now()
	return entity.Task{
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
		MadeForUserID:    trigger.MadeForUserID,
		ChangedForUserID: trigger.ChangedForUserID,
	}, true, nil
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
	// A task the add-on makes for it is work of whoever changed the trigger last.
	ctx = entity.WithAgentPerson(ctx, cmp.Or(trigger.ChangedForUserID, trigger.MadeForUserID))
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
