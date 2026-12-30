// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"errors"
	"time"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/mustafaturan/monoflake"
	"github.com/robfig/cron/v3"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

type Service interface {
	// Start runs the schedules until ctx ends, and answers a channel closed
	// once it has: the run under way then is finished first.
	Start(ctx context.Context) <-chan struct{}
}

type scheduler struct {
	repo   base.Repository
	idgen  idgen.Service
	bus    *eventbus.Bus
	pubsub pubsub.Service
	// closed is whether an account is closed, whose schedules make no run;
	// nil, none is.
	closed func(userID int64) bool
	// unreadable is the schedule of each task the last tick skipped, told of
	// already. Only the tick uses it.
	unreadable map[int64]string
}

func New(repo base.Repository, idgen idgen.Service, bus *eventbus.Bus, ps pubsub.Service, closed func(userID int64) bool) Service {
	return &scheduler{repo: repo, idgen: idgen, bus: bus, pubsub: ps, closed: closed}
}

func (s *scheduler) Start(ctx context.Context) <-chan struct{} {
	ticker := time.NewTicker(1 * time.Minute)
	// Counted from the stop, whatever the tick is at then.
	grace, end := context.WithCancel(context.WithoutCancel(ctx))
	wait := stopGrace
	context.AfterFunc(ctx, func() { time.AfterFunc(wait, end) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer ticker.Stop()
		zlog.Info().Msg("scheduler: background poller started (interval: 1m)")
		// At once: an edit before the first read would pass for one made
		// since a missed minute, and the missed run would be dropped.
		s.tick(grace)
		for {
			select {
			case <-ctx.Done():
				zlog.Info().Msg("scheduler: background poller stopped")
				return
			case <-ticker.C:
				s.tick(grace)
			}
		}
	}()
	return done
}

func (s *scheduler) tick(ctx context.Context) {
	defer recovery.Log("scheduler: reading the schedules")
	// The minute is read once maintenance is over: a run missed is made up as
	// after a stop.
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	s.tickAt(ctx, time.Now().UTC().Truncate(time.Minute))
}

// stopGrace is how long a tick under way goes on starting runs once the
// scheduler is told to stop, inside the time a stopping server gives its jobs.
var stopGrace = 4 * time.Second

// tickAt runs the schedules at the minute now. Told to stop, the scheduler
// finishes the minute, as a run left out is not made up while the next one is
// near; only once grace ends does it start on no further schedule. The one it
// is at is never cut short: a run is made and announced, or neither.
func (s *scheduler) tickAt(grace context.Context, now time.Time) {
	ctx := context.WithoutCancel(grace)
	crons, err := s.repo.SystemListTasksByStatus(ctx, "cron")
	if err != nil {
		zlog.Error().Err(err).Msg("scheduler: failed to list crons")
		return
	}

	told := s.unreadable
	s.unreadable = map[int64]string{}
	for _, c := range crons {
		if grace.Err() != nil {
			return
		}
		if c.CronSchedule == "" || s.closed != nil && s.closed(c.UserID) {
			continue
		}

		sched, err := schedule.Parse(c.CronSchedule)
		if err != nil {
			if told[c.ID] != c.CronSchedule {
				zlog.Warn().Err(err).Int64("task_id", c.ID).Str("schedule", c.CronSchedule).Msg("scheduler: skipped a schedule that cannot be read")
			}
			s.unreadable[c.ID] = c.CronSchedule
			continue
		}

		if schedule.OneTime(c.CronSchedule) {
			s.considerOneTime(ctx, c, sched, now)
		} else {
			s.considerRepeating(ctx, c, sched, now)
		}
	}
}

// lateness is how late a tick may come to a minute and it still count as on
// time: the ticker drifts, and then passes over one.
const lateness = time.Minute

// considerOneTime starts a one-time schedule at its minute, or later when no
// server ran then, up to schedule.CatchUp late. Later still, it is missed: it
// stays a schedule with the minute it was due, which the pages show.
func (s *scheduler) considerOneTime(ctx context.Context, t model.Task, sched cron.Schedule, now time.Time) {
	defer recovery.Log("scheduler: reading a one-time schedule")
	due := recorded(t, sched)
	if due.IsZero() {
		// It is still a schedule, so it never started: it is due at its first
		// minute since it was last written.
		due = schedule.Due(sched, t.UpdatedAt)
		if due.IsZero() {
			return
		}
		s.record(ctx, t, due)
	}
	switch late := now.Sub(due); {
	case late < 0:
	case late <= lateness:
		s.spawn(ctx, t, due)
	case late <= schedule.CatchUp:
		if ok, _ := s.inUse(ctx, t.WorkspaceID); ok {
			s.spawn(ctx, t, due)
		}
	}
}

// considerRepeating makes the run due this minute. For those that passed with
// no server running it makes one in all, and only while the next regular run
// is more than an hour away.
func (s *scheduler) considerRepeating(ctx context.Context, t model.Task, sched cron.Schedule, now time.Time) {
	defer recovery.Log("scheduler: reading a repeating schedule")
	next := sched.Next(now)
	switch due := recorded(t, sched); {
	case schedule.Due(sched, now).Equal(now):
		if !s.spawn(ctx, t, now) {
			// What is recorded is left, for the next tick to try again.
			return
		}
	case due.IsZero() || !due.Before(now) || !t.UpdatedAt.Before(due):
		// Nothing was missed. A schedule written since it was due was written
		// by a running server, or was switched off then.
	case next.Sub(now) > time.Hour:
		ok, err := s.inUse(ctx, t.WorkspaceID)
		if err != nil {
			return
		}
		if ok {
			latest := due
			for at := sched.Next(due); !at.IsZero() && at.Before(now); at = sched.Next(at) {
				latest = at
			}
			if !s.spawn(ctx, t, latest) {
				return
			}
		}
	default:
		// The next run is near: only a tick that drifted past a minute is
		// made up.
		if at := schedule.Due(sched, now.Add(-lateness)); at.Before(now) && !at.Before(due) && !s.spawn(ctx, t, at) {
			return
		}
	}
	s.record(ctx, t, next)
}

// recorded is the minute t's schedule was recorded as due, zero when none was
// or it is not a minute of this schedule, as after an older server changed it.
func recorded(t model.Task, sched cron.Schedule) time.Time {
	if t.CronDueAt == 0 {
		return time.Time{}
	}
	due := time.Unix(t.CronDueAt, 0).UTC()
	if !schedule.Due(sched, due).Equal(due) {
		return time.Time{}
	}
	return due
}

// record writes down when t's schedule is next due, when that changed.
func (s *scheduler) record(ctx context.Context, t model.Task, due time.Time) {
	if due.IsZero() || due.Unix() == t.CronDueAt {
		return
	}
	if err := s.repo.SystemSetCronDue(ctx, t.ID, t.CronSchedule, due.Unix()); err != nil {
		zlog.Error().Err(err).Int64("cron_id", t.ID).Msg("scheduler: failed to record when a schedule is due")
	}
}

// inUse reports whether a missed run may be made in workspace id: one that is
// there and not archived.
func (s *scheduler) inUse(ctx context.Context, id int64) (bool, error) {
	w, err := s.repo.SystemGetWorkspace(ctx, id)
	if errors.Is(err, base.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		zlog.Error().Err(err).Int64("workspace_id", id).Msg("scheduler: failed to read the workspace of a missed run")
		return false, err
	}
	return w.ArchivedAt == nil, nil
}

// spawn starts the run of parent scheduled for the minute at. Every backend
// instance ticks that minute, so both ways of starting it let exactly one
// instance through and leave the others with nothing to do or announce.
//
// It answers false when the database failed, and the run is still owed.
func (s *scheduler) spawn(ctx context.Context, parent model.Task, at time.Time) (settled bool) {
	defer recovery.Log("scheduler: starting a scheduled task")
	// A run is the server's work for the schedule's owner, and so is every
	// write it causes.
	ctx = audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceScheduler,
		UserID: monoflake.ID(parent.UserID).String()})
	// A one-time schedule is started as itself, once, so a task filed under it
	// is no run to wait for: held back, it would miss its only minute.
	if schedule.OneTime(parent.CronSchedule) {
		s.startOneTime(ctx, parent, at)
		return true
	}

	// Check if ANY active task with ParentID exists (notstarted OR ongoing)
	// This prevents double-spawning if the first one was already picked up by an agent.
	exists, err := s.repo.SystemCheckTaskExists(ctx, parent.WorkspaceID, parent.ID, "notstarted")
	if err == nil && !exists {
		exists, err = s.repo.SystemCheckTaskExists(ctx, parent.WorkspaceID, parent.ID, "ongoing")
	}

	if err != nil {
		zlog.Error().Err(err).Int64("task_id", parent.ID).Msg("scheduler: error checking existence")
		return false
	}
	if exists {
		return true
	}

	// The ID is claimed before the body is built so the instruction can tell the
	// agent which task it is publishing for.
	taskID := s.idgen.NextID()

	now := time.Now()
	child := model.Task{
		ID: taskID,
		// The scheduled minute, not the clock: it is what every instance
		// writes for this run, so idx_tasks_cron_run lets only one in.
		CreatedAt:        at,
		UpdatedAt:        now,
		UserID:           parent.UserID,
		WorkspaceID:      parent.WorkspaceID,
		CreatedBy:        parent.CreatedBy,
		CreatedByUserID:  parent.CreatedByUserID,
		Assignee:         parent.Assignee,
		Status:           "notstarted",
		Title:            parent.Title,
		Body:             s.runBody(ctx, parent, taskID),
		Attachments:      parent.Attachments,
		ParentID:         parent.ID,
		AllowAllCommands: parent.AllowAllCommands,
		AgentID:          parent.AgentID,
		AgentModelID:     parent.AgentModelID,
		AgentEffortID:    parent.AgentEffortID,
		AgentModeID:      parent.AgentModeID,
		EventID:          parent.EventID,
		// The template carries the whole completion choice, not just the event:
		// WorkflowID is what routes the publish through that workflow's steps
		// instead of the global triggers, and CompletionTriggerType is what lets
		// the UI say "workflow X" rather than mislabelling it as a bare event.
		// Copying EventID alone leaves a scheduled workflow run fanning out to
		// the wrong subscribers.
		//
		// WorkflowDepth stays at zero deliberately: each scheduled run begins a
		// fresh run of the workflow, so it is hop zero, not a continuation of
		// whatever spawned the template.
		WorkflowID:            parent.WorkflowID,
		CompletionTriggerType: parent.CompletionTriggerType,
		MadeForUserID:         parent.MadeForUserID,
		ChangedForUserID:      parent.ChangedForUserID,
	}

	created, err := s.repo.SystemCreateCronRun(ctx, child)
	if err != nil {
		zlog.Error().Err(err).Int64("cron_id", parent.ID).Msg("scheduler: failed to spawn task")
		return false
	}
	if !created {
		// Another instance created this run first.
		return true
	}

	s.publishRun(ctx, child)
	zlog.Info().Int64("task_id", child.ID).Int64("cron_id", parent.ID).Msg("scheduler: spawned task")
	s.bus.Publish(parent.WorkspaceID, monoflake.ID(parent.UserID).String(), eventbus.Event{
		Type:    "task.created",
		Payload: mapper.FromTaskEntityToEventView(modelMapper.FromTaskModelToTaskEntity(child)),
	})
	return true
}

// startOneTime runs a one-time schedule as the template itself, rather than
// as a child of a template that is then deleted: the task keeps its ID, and
// only the instance whose update finds it still as it was read announces it.
func (s *scheduler) startOneTime(ctx context.Context, read model.Task, at time.Time) {
	t := read
	t.Status = "notstarted"
	t.CronSchedule, t.CronDueAt = "", 0
	t.Body = s.runBody(ctx, t, t.ID)
	t.CreatedAt = at
	t.UpdatedAt = time.Now()
	if t.ParentID != 0 {
		// Filed under a task, it is no run of it: a whole minute would take
		// the parent's own run of that minute in idx_tasks_cron_run.
		t.CreatedAt = t.UpdatedAt
	}

	started, err := s.repo.SystemStartOneTimeTask(ctx, t, read)
	if err != nil {
		zlog.Error().Err(err).Int64("cron_id", t.ID).Msg("scheduler: failed to start one-time task")
		return
	}
	if !started {
		// Another instance started it first, or it was changed since it was
		// read: a new time is kept.
		return
	}

	s.publishRun(ctx, t)
	zlog.Info().Int64("task_id", t.ID).Msg("scheduler: started one-time task")
	s.bus.Publish(t.WorkspaceID, monoflake.ID(t.UserID).String(), eventbus.Event{
		Type:    "task.updated",
		Payload: mapper.FromTaskEntityToEventView(modelMapper.FromTaskModelToTaskEntity(t)),
	})
}

// runBody is the template's body plus, when it is linked to an event, the
// instruction to publish it naming runID. The publish instruction must live
// in the body because scheduled runs reach the agent via getTask/poller
// notifications, which have no event-aware path of their own.
func (s *scheduler) runBody(ctx context.Context, parent model.Task, runID int64) string {
	if parent.EventID == 0 {
		return parent.Body
	}
	ev, err := s.repo.GetEvent(ctx, parent.EventID, parent.UserID)
	if err != nil {
		zlog.Warn().Err(err).Int64("cron_id", parent.ID).Int64("event_id", parent.EventID).
			Msg("scheduler: linked event not found, on-completion publishEvent instruction omitted")
		return parent.Body
	}
	return parent.Body + eventinstruction.Build(eventinstruction.Params{
		EventName:         ev.Name,
		TaskID:            monoflake.ID(runID).String(),
		PayloadGuidelines: ev.PayloadGuidelines,
	})
}

func (s *scheduler) publishRun(ctx context.Context, run model.Task) {
	if s.pubsub == nil {
		return
	}
	_, _ = s.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskFromScheduled,
			WorkspaceID:  run.WorkspaceID,
			UserID:       run.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   run.ID,
			Actor:        entity.ActorHuman, // System acting on behalf of human
			Origin:       entity.OriginScheduler,
		},
	})
}
