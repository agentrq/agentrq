// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

type (
	Params struct {
		Repository base.Repository
		PubSub     pubsub.Service
		IDGen      idgen.Service
		// Issues creates the issues of triggers into a project. Nil skips
		// those triggers.
		Issues IssueCreator
	}

	// IssueCreator creates an issue for a trigger into a project, as
	// issue.Triggers does.
	IssueCreator interface {
		CreateTriggeredIssue(ctx context.Context, req entity.TriggeredIssueRequest) (entity.Issue, error)
	}

	Controller interface {
		Start(ctx context.Context) error
	}

	controller struct {
		repo   base.Repository
		pubsub pubsub.Service
		ids    idgen.Service
		issues IssueCreator
	}
)

func New(p Params) Controller {
	return &controller{
		repo:   p.Repository,
		pubsub: p.PubSub,
		ids:    p.IDGen,
		issues: p.Issues,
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
		zlog.Warn().Err(err).Msg("[event-consumer] failed to delete orphaned triggers and steps")
	} else if n > 0 {
		zlog.Info().Int64("rows", n).Msg("[event-consumer] deleted orphaned triggers and steps")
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
	triggers, err := c.repo.SystemListEventTriggersByEventID(ctx, ev.EventID)
	if err != nil || len(triggers) == 0 {
		return
	}

	for _, trigger := range triggers {
		// Deliberately not carrying the workflow onto these tasks. A global
		// subscriber is outside the workflow, so its own chain continues
		// through global triggers; inheriting the workflow would drag an
		// unrelated pipeline into a graph that never declared it.
		if trigger.ProjectID != 0 {
			c.createTriggeredIssue(ctx, trigger, ev, faqText)
			continue
		}
		c.createTriggeredTask(ctx, trigger, ev, faqText)
	}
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
		c.createWorkflowTask(ctx, step, ev, faqText)
	}
}

func (c *controller) createTriggeredTask(ctx context.Context, trigger model.EventTrigger, ev entity.EventPublishedPayload, faqText string) {
	title := renderTitle(trigger.Title, ev)
	if title == "" {
		zlog.Warn().Int64("triggerID", trigger.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return
	}
	body := renderTemplate(trigger.Body, ev.Payload, faqText)

	ws, ok := c.targetWorkspace(ctx, trigger.WorkspaceID, "triggerID", trigger.ID)
	if !ok {
		return
	}

	// The ID is claimed before the body is built so the instruction can tell the
	// agent which task it is publishing for.
	taskID := c.ids.NextID()

	// If the trigger chains to another event, append publish instruction to the
	// body. A global subscriber is outside any workflow, so no workflow is named.
	if trigger.EmitEventID != 0 {
		if emitEv, evErr := c.repo.GetEvent(ctx, trigger.EmitEventID, ws.UserID); evErr == nil {
			body += eventinstruction.Build(eventinstruction.Params{
				EventName:         emitEv.Name,
				TaskID:            monoflake.ID(taskID).String(),
				PayloadGuidelines: emitEv.PayloadGuidelines,
			})
		} else {
			zlog.Warn().Err(evErr).Int64("emitEventID", trigger.EmitEventID).Int64("triggerID", trigger.ID).
				Msg("[event-consumer] failed to resolve chained event, on-completion publishEvent instruction omitted")
		}
	}

	now := time.Now()
	task := model.Task{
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
	}

	created, err := c.repo.CreateTask(ctx, task)
	if err != nil {
		zlog.Warn().Err(err).Int64("triggerID", trigger.ID).Msg("[event-consumer] failed to create task")
		return
	}

	c.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskCreate,
			WorkspaceID:  trigger.WorkspaceID,
			UserID:       ws.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   created.ID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginAPI,
		},
	})
}

// createTriggeredIssue creates the issue of a trigger into a project, as its
// owner, with the event's id in its trigger id as a triggered task has. It
// takes no "emit an event on completion": events are one account's, and the
// member who picks the issue up may be someone else. An archived project, or
// one whose team the owner left, is refused and skipped.
func (c *controller) createTriggeredIssue(ctx context.Context, trigger model.EventTrigger, ev entity.EventPublishedPayload, faqText string) {
	title := issueTitle(renderTitle(trigger.Title, ev))
	if title == "" {
		zlog.Warn().Int64("triggerID", trigger.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return
	}
	if c.issues == nil {
		zlog.Warn().Int64("triggerID", trigger.ID).Msg("[event-consumer] issues are not wired, skipping a trigger into a project")
		return
	}
	_, err := c.issues.CreateTriggeredIssue(ctx, entity.TriggeredIssueRequest{
		UserID:      trigger.UserID,
		ProjectID:   trigger.ProjectID,
		TriggerID:   trigger.EventID,
		Title:       title,
		Description: renderTemplate(trigger.Body, ev.Payload, faqText),
	})
	if err != nil {
		zlog.Info().Err(err).Int64("triggerID", trigger.ID).Int64("projectID", trigger.ProjectID).
			Msg("[event-consumer] no issue created, skipping")
	}
}

// targetWorkspace resolves the workspace a trigger or step creates its task in.
// SystemGetWorkspace does not filter archived workspaces, and a task created in
// one is seen by nobody, so an archived target is skipped like a missing one.
// Archiving deletes a workspace's triggers and steps; this covers a publish
// that read them just before.
func (c *controller) targetWorkspace(ctx context.Context, id int64, kind string, sourceID int64) (model.Workspace, bool) {
	ws, err := c.repo.SystemGetWorkspace(ctx, id)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", id).Int64(kind, sourceID).Msg("[event-consumer] workspace not found")
		return model.Workspace{}, false
	}
	if ws.ArchivedAt != nil {
		zlog.Info().Int64("workspaceID", id).Int64(kind, sourceID).Msg("[event-consumer] workspace is archived, skipping")
		return model.Workspace{}, false
	}
	return ws, true
}

// createWorkflowTask creates one task for a workflow step and, when the step
// chains onward, arms that task to publish the next event.
//
// Mirrors createTriggeredTask, but stamps the workflow and its hop count onto
// the task so the run keeps its identity across the task boundary.
func (c *controller) createWorkflowTask(ctx context.Context, step model.WorkflowStep, ev entity.EventPublishedPayload, faqText string) {
	title := renderTitle(step.Title, ev)
	if title == "" {
		zlog.Warn().Int64("stepID", step.ID).Msg("[event-consumer] rendered title is empty, skipping")
		return
	}
	body := renderTemplate(step.Body, ev.Payload, faqText)

	ws, ok := c.targetWorkspace(ctx, step.WorkspaceID, "stepID", step.ID)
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

	c.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskCreate,
			WorkspaceID:  step.WorkspaceID,
			UserID:       ws.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   created.ID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginAPI,
		},
	})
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

// issueTitle puts a rendered title on one line, as an issue's title must be:
// control characters, from the trigger or a hook's subject, become spaces,
// and it is cut to maxTitleLength. A title the issue refused would lose
// every event the trigger hears.
func issueTitle(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
	if runes := []rune(s); len(runes) > maxTitleLength {
		s = strings.TrimSpace(string(runes[:maxTitleLength-1])) + "…"
	}
	return s
}

// renderTemplate substitutes {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} in s.
func renderTemplate(s string, payload string, faqText string) string {
	s = strings.ReplaceAll(s, "{{EVENT_PAYLOAD}}", payload)
	s = strings.ReplaceAll(s, "{{EVENT_FAQ}}", faqText)
	return strings.TrimSpace(s)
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
