// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
)

// EventController defines event operations.
type EventController interface {
	CreateEvent(ctx context.Context, req entity.CreateEventRequest) (*entity.CreateEventResponse, error)
	GetEvent(ctx context.Context, req entity.GetEventRequest) (*entity.GetEventResponse, error)
	ListEvents(ctx context.Context, req entity.ListEventsRequest) (*entity.ListEventsResponse, error)
	UpdateEvent(ctx context.Context, req entity.UpdateEventRequest) (*entity.UpdateEventResponse, error)
	DeleteEvent(ctx context.Context, req entity.DeleteEventRequest) error
}

// EventTriggerController defines event trigger operations.
type EventTriggerController interface {
	CreateEventTrigger(ctx context.Context, req entity.CreateEventTriggerRequest) (*entity.CreateEventTriggerResponse, error)
	GetEventTrigger(ctx context.Context, req entity.GetEventTriggerRequest) (*entity.GetEventTriggerResponse, error)
	ListEventTriggers(ctx context.Context, req entity.ListEventTriggersRequest) (*entity.ListEventTriggersResponse, error)
	UpdateEventTrigger(ctx context.Context, req entity.UpdateEventTriggerRequest) (*entity.UpdateEventTriggerResponse, error)
	DeleteEventTrigger(ctx context.Context, req entity.DeleteEventTriggerRequest) error
	ListTasksFromEvent(ctx context.Context, req entity.ListTasksFromEventRequest) (*entity.ListTasksFromEventResponse, error)
}

// ErrInvalidEventName is returned when an event name breaks the shared
// identifier convention. Exported so the handler can answer 422 with the rule
// itself rather than a generic failure.
var ErrInvalidEventName = fmt.Errorf("invalid event name: must match ^[a-z][a-z0-9_]{0,128}$")

// ── Events ────────────────────────────────────────────────────────────────────

func (c *controller) CreateEvent(ctx context.Context, req entity.CreateEventRequest) (*entity.CreateEventResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	if !isValidResourceName(req.Name) {
		return nil, ErrInvalidEventName
	}

	now := time.Now()
	m := model.Event{
		ID:                c.idgen.NextID(),
		CreatedAt:         now,
		UpdatedAt:         now,
		UserID:            uid,
		Name:              req.Name,
		PayloadGuidelines: req.PayloadGuidelines,
	}

	created, err := c.repository.CreateEvent(ctx, m)
	if err != nil {
		// A duplicate name is the user picking one that is taken, not a server
		// fault. Without this it surfaced as a bare 500, which made a name
		// collision impossible to tell apart from a real failure.
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateName, req.Name)
		}
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountEventCreate, uid).Str("event_id", monoflake.ID(created.ID).String()).Msg("event created")
	return &entity.CreateEventResponse{Event: modelMapper.FromEventModelToEventEntity(created)}, nil
}

func (c *controller) GetEvent(ctx context.Context, req entity.GetEventRequest) (*entity.GetEventResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	e, err := c.repository.GetEvent(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	return &entity.GetEventResponse{Event: modelMapper.FromEventModelToEventEntity(e)}, nil
}

func (c *controller) ListEvents(ctx context.Context, req entity.ListEventsRequest) (*entity.ListEventsResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListEventsByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	events := make([]entity.Event, len(models))
	for i, m := range models {
		events[i] = modelMapper.FromEventModelToEventEntity(m)
	}
	uses, err := c.eventUses(ctx, uid)
	if err != nil {
		return nil, err
	}
	return &entity.ListEventsResponse{Events: events, Uses: uses}, nil
}

// eventUses counts, by event, an account's triggers on it and the workflows
// that name it: as their start event, a step's event or the event a step
// fires, each workflow once however many times it names the event.
func (c *controller) eventUses(ctx context.Context, uid int64) (map[int64]entity.EventUses, error) {
	triggers, err := c.repository.ListEventTriggerEventIDsByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	workflows, err := c.repository.ListWorkflowsByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	steps, err := c.repository.ListWorkflowStepLinksByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	uses := map[int64]entity.EventUses{}
	for _, id := range triggers {
		u := uses[id]
		u.Triggers++
		uses[id] = u
	}
	type pair struct{ event, workflow int64 }
	named := map[pair]bool{}
	for _, w := range workflows {
		named[pair{w.StartEventID, w.ID}] = true
	}
	for _, s := range steps {
		named[pair{s.EventID, s.WorkflowID}] = true
		named[pair{s.EmitEventID, s.WorkflowID}] = true
	}
	for p := range named {
		if p.event == 0 {
			continue
		}
		u := uses[p.event]
		u.Workflows++
		uses[p.event] = u
	}
	return uses, nil
}

func (c *controller) UpdateEvent(ctx context.Context, req entity.UpdateEventRequest) (*entity.UpdateEventResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	updated, err := c.repository.UpdateEvent(ctx, req.ID, uid, req.PayloadGuidelines)
	if err != nil {
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountEventUpdate, uid).Str("event_id", monoflake.ID(req.ID).String()).Msg("event changed")
	return &entity.UpdateEventResponse{Event: modelMapper.FromEventModelToEventEntity(updated)}, nil
}

func (c *controller) DeleteEvent(ctx context.Context, req entity.DeleteEventRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if err := c.repository.DeleteEvent(ctx, req.ID, uid); err != nil {
		return err
	}
	auditOwnedWrite(ctx, audit.AccountEventDelete, uid).Str("event_id", monoflake.ID(req.ID).String()).Msg("event deleted")
	return nil
}

// ── EventTriggers ─────────────────────────────────────────────────────────────

// checkActionWorkspace refuses a trigger or workflow step a workspace that is
// not the user's, or is a fork: a merge deletes the fork, and every trigger
// and step with it.
func (c *controller) checkActionWorkspace(ctx context.Context, id, userID int64) error {
	ws, err := c.repository.GetWorkspace(ctx, id, userID)
	if err != nil {
		return notFoundAs("workspace", err)
	}
	if ws.ForkOfID != 0 {
		return entity.NewForkError(entity.ErrForkTarget, forkTargetMessage(ws.Name))
	}
	return nil
}

// forkTargetMessage is the sentence that refuses the fork named name.
func forkTargetMessage(name string) string {
	return fmt.Sprintf("%q is a workspace fork, which a merge deletes: pick its parent or another workspace", name)
}

func (c *controller) CreateEventTrigger(ctx context.Context, req entity.CreateEventTriggerRequest) (*entity.CreateEventTriggerResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	// Verify the event exists and belongs to this user.
	if _, err := c.repository.GetEvent(ctx, req.EventID, uid); err != nil {
		return nil, notFoundAs("event", err)
	}

	m := targetTrigger(model.EventTrigger{
		EventID:          req.EventID,
		WorkspaceID:      req.WorkspaceID,
		UserID:           uid,
		Title:            req.Title,
		Body:             req.Body,
		Assignee:         req.Assignee,
		CronSchedule:     req.CronSchedule,
		AllowAllCommands: req.AllowAllCommands,
		EmitEventID:      req.EmitEventID,
		TargetKind:       req.TargetKind,
		TargetID:         req.TargetID,
	})
	// Verify the target workspace belongs to this user, or the add-on takes
	// its target.
	if err := c.checkTriggerTarget(ctx, m); err != nil {
		return nil, err
	}
	if m.AllowAllCommands {
		if err := c.refuseAllowAll(ctx, m.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}

	if req.Title == "" {
		return nil, fmt.Errorf("title is required")
	}

	if m.CronSchedule != "" {
		if err := schedule.ValidateCronGranularity(m.CronSchedule); err != nil {
			return nil, err
		}
	}

	if m.EmitEventID != 0 {
		if _, err := c.repository.GetEvent(ctx, m.EmitEventID, uid); err != nil {
			return nil, notFoundAs("emit event", err)
		}
	}

	now := time.Now()
	m.ID, m.CreatedAt, m.UpdatedAt = c.idgen.NextID(), now, now
	created, err := c.repository.CreateEventTrigger(ctx, m)
	if err != nil {
		return nil, err
	}
	auditOwnedWrite(ctx, audit.WorkspaceEventTriggerCreate, uid).Str("event_trigger_id", monoflake.ID(created.ID).String()).
		Str("event_id", monoflake.ID(created.EventID).String()).Bool("allow_all", created.AllowAllCommands).Msg("event trigger created")
	return &entity.CreateEventTriggerResponse{EventTrigger: modelMapper.FromEventTriggerModelToEventTriggerEntity(created)}, nil
}

func (c *controller) GetEventTrigger(ctx context.Context, req entity.GetEventTriggerRequest) (*entity.GetEventTriggerResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	t, err := c.repository.GetEventTrigger(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	return &entity.GetEventTriggerResponse{EventTrigger: modelMapper.FromEventTriggerModelToEventTriggerEntity(t)}, nil
}

func (c *controller) ListEventTriggers(ctx context.Context, req entity.ListEventTriggersRequest) (*entity.ListEventTriggersResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListEventTriggersByEvent(ctx, req.EventID, uid)
	if err != nil {
		return nil, err
	}
	models = c.listedTriggers(models)
	triggers := make([]entity.EventTrigger, len(models))
	for i, m := range models {
		triggers[i] = modelMapper.FromEventTriggerModelToEventTriggerEntity(m)
	}
	return &entity.ListEventTriggersResponse{EventTriggers: triggers}, nil
}

func (c *controller) UpdateEventTrigger(ctx context.Context, req entity.UpdateEventTriggerRequest) (*entity.UpdateEventTriggerResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	if req.Title == "" && !req.Keep.Title {
		return nil, fmt.Errorf("title is required")
	}

	// The stored trigger, for the event it belongs to and what the request
	// leaves alone.
	prev, err := c.repository.GetEventTrigger(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	req = keptTrigger(req, prev)
	t := targetTrigger(model.EventTrigger{
		ID:               req.ID,
		UserID:           uid,
		EventID:          prev.EventID,
		WorkspaceID:      req.WorkspaceID,
		Title:            req.Title,
		Body:             req.Body,
		Assignee:         req.Assignee,
		CronSchedule:     req.CronSchedule,
		AllowAllCommands: req.AllowAllCommands,
		EmitEventID:      req.EmitEventID,
		TargetKind:       req.TargetKind,
		TargetID:         req.TargetID,
	})
	// Verify the target workspace belongs to this user, or the add-on takes
	// its target.
	if err := c.checkTriggerTarget(ctx, t); err != nil {
		return nil, err
	}
	// One the person turned on there stays on through an edit of the rest.
	if t.AllowAllCommands && (!prev.AllowAllCommands || prev.WorkspaceID != t.WorkspaceID) {
		if err := c.refuseAllowAll(ctx, t.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}

	if t.CronSchedule != "" {
		if err := schedule.ValidateCronGranularity(t.CronSchedule); err != nil {
			return nil, err
		}
	}

	if t.EmitEventID != 0 {
		if _, err := c.repository.GetEvent(ctx, t.EmitEventID, uid); err != nil {
			return nil, notFoundAs("emit event", err)
		}
	}

	changed := changedTrigger(prev, t)
	updated, err := c.repository.UpdateEventTrigger(ctx, req.ID, uid, t, changed...)
	if err != nil {
		return nil, err
	}
	e := auditOwnedWrite(ctx, audit.WorkspaceEventTriggerUpdate, uid).Str("event_trigger_id", monoflake.ID(req.ID).String())
	// A write of the place can switch allow-all without naming it: the
	// repository does so for a trigger moved since it was read. Every write
	// that names AllowAllCommands names the place too.
	if slices.Contains(changed, "WorkspaceID") {
		e = e.Bool("allow_all", updated.AllowAllCommands)
	}
	e.Msg("event trigger changed")
	return &entity.UpdateEventTriggerResponse{EventTrigger: modelMapper.FromEventTriggerModelToEventTriggerEntity(updated)}, nil
}

// keptTrigger is an update with what it leaves alone filled in as stored.
// Allow-all was given for a workspace and an agent's task: one not named is not
// carried to another of either.
func keptTrigger(req entity.UpdateEventTriggerRequest, prev model.EventTrigger) entity.UpdateEventTriggerRequest {
	keep := req.Keep
	moved := !keep.Place && (req.WorkspaceID != prev.WorkspaceID || req.TargetKind != prev.TargetKind || req.TargetID != prev.TargetID)
	reassigned := !keep.Assignee && req.Assignee != prev.Assignee
	if keep.Place {
		req.WorkspaceID, req.TargetKind, req.TargetID = prev.WorkspaceID, prev.TargetKind, prev.TargetID
	}
	setUnless(!keep.Title, &req.Title, prev.Title)
	setUnless(!keep.Body, &req.Body, prev.Body)
	setUnless(!keep.Assignee, &req.Assignee, prev.Assignee)
	setUnless(!keep.CronSchedule, &req.CronSchedule, prev.CronSchedule)
	// A target takes none, so a move into one does not carry it over.
	setUnless(!keep.EmitEventID || req.TargetKind != "", &req.EmitEventID, prev.EmitEventID)
	setUnless(!keep.AllowAllCommands, &req.AllowAllCommands, prev.AllowAllCommands && !moved && !reassigned)
	return req
}

// changedTrigger names what differs between a trigger as stored and as asked
// for: the only fields an update writes, so that an emit event deleted in
// between is not named again.
//
// Where it makes its work goes with a change of how it runs there, and all of
// how it runs with a move: an edit that overlaps another never leaves a
// trigger with allow-all where nobody asked for it, nor a target's with an
// assignee or a schedule.
func changedTrigger(prev, next model.EventTrigger) []string {
	moved := prev.WorkspaceID != next.WorkspaceID || prev.TargetKind != next.TargetKind || prev.TargetID != next.TargetID
	assignee := moved || prev.Assignee != next.Assignee
	cron := moved || prev.CronSchedule != next.CronSchedule
	allowAll := moved || prev.AllowAllCommands != next.AllowAllCommands
	var changed []string
	if moved || assignee || cron || allowAll {
		changed = append(changed, "WorkspaceID", "TargetKind", "TargetID")
	}
	for _, f := range []struct {
		column  string
		changed bool
	}{
		{"Title", prev.Title != next.Title},
		{"Body", prev.Body != next.Body},
		{"Assignee", assignee},
		{"CronSchedule", cron},
		{"AllowAllCommands", allowAll},
		{"EmitEventID", prev.EmitEventID != next.EmitEventID},
	} {
		if f.changed {
			changed = append(changed, f.column)
		}
	}
	return changed
}

func (c *controller) DeleteEventTrigger(ctx context.Context, req entity.DeleteEventTriggerRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if err := c.repository.DeleteEventTrigger(ctx, req.ID, uid); err != nil {
		return err
	}
	auditOwnedWrite(ctx, audit.WorkspaceEventTriggerDelete, uid).Str("event_trigger_id", monoflake.ID(req.ID).String()).Msg("event trigger deleted")
	return nil
}

func (c *controller) ListTasksFromEvent(ctx context.Context, req entity.ListTasksFromEventRequest) (*entity.ListTasksFromEventResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListTasksByTriggerID(ctx, req.EventID, uid)
	if err != nil {
		return nil, err
	}
	tasks := make([]entity.Task, len(models))
	for i, m := range models {
		tasks[i] = modelMapper.FromTaskModelToTaskEntity(m)
	}
	return &entity.ListTasksFromEventResponse{Tasks: tasks, Made: c.madeOfEvent(ctx, uid, req.EventID)}, nil
}

// ── Validation helpers ────────────────────────────────────────────────────────

// ErrDuplicateName is returned when a name is already taken by another record
// of the same kind for this user. Exported so handlers can answer 409 with the
// name itself rather than a generic failure.
var ErrDuplicateName = fmt.Errorf("name already exists")

// isUniqueConstraintErr reports whether err is a unique-index violation.
//
// base.ErrDuplicatedKey is the real check: both drivers here open with
// TranslateError, which converts the driver's own error into that sentinel.
// The text matching below is only a fallback for a connection opened without
// translation — which is exactly how an early version of this function's test
// was written, so it passed while production still returned 500.
func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, base.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "unique_violation") ||
		(strings.Contains(msg, "unique") && strings.Contains(msg, "constraint failed"))
}

// isValidResourceName enforces the shared identifier convention for names that
// are referenced textually rather than by id — event names in publishEvent,
// and workflow and agent names in the workflow text format. Anything with a
// space or a colon would be ambiguous to parse there, so the rule is one rule.
func isValidResourceName(name string) bool {
	if len(name) == 0 || len(name) > 129 {
		return false
	}
	for i, ch := range name {
		if i == 0 {
			if ch < 'a' || ch > 'z' {
				return false
			}
		} else {
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_') {
				return false
			}
		}
	}
	return true
}
