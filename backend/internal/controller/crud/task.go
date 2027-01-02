// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/datatypes"
)

// AppendSelfLearningNote is an agent task's body as the agent is handed it:
// the body, then the workspace's standing notes. Never stored: a stored copy
// was repeated in every read of the task, by supervisors and agents alike. A
// body that already contains the notes, as one stored before they were moved
// to the hand-off does, is returned unchanged, so the agent sees them once.
func AppendSelfLearningNote(body, note string) string {
	if note == "" || strings.Contains(body, note) {
		return body
	}
	if body != "" {
		return body + "\n\n" + note
	}
	return note
}

func (c *controller) ensureActiveWorkspace(ctx context.Context, id int64, userID string) (model.Workspace, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	w, err := c.repository.GetWorkspace(ctx, id, uid)
	if err != nil {
		return model.Workspace{}, err
	}
	if w.ArchivedAt != nil {
		return model.Workspace{}, entity.ErrWorkspaceArchived
	}
	return w, nil
}

// CreateTaskStoring is where every task is created, by CreateTask or an
// add-on. Creating one is not audited, but a task whose agent may run
// commands without asking is, here, once, whichever way it came.
func (c *controller) CreateTaskStoring(ctx context.Context, req entity.CreateTaskRequest, store TaskStore) (*entity.CreateTaskResponse, error) {
	rs, err := c.createTaskStoring(ctx, req, store)
	if err == nil && rs.Task.AllowAllCommands {
		auditTask(ctx, audit.WorkspaceTaskAllowAllUpdate, req.UserID, rs.Task.WorkspaceID, rs.Task.ID).
			Bool("allow_all", true).Msg("task created with allow-all")
	}
	return rs, err
}

func (c *controller) createTaskStoring(ctx context.Context, req entity.CreateTaskRequest, store TaskStore) (*entity.CreateTaskResponse, error) {
	// Refused before the limiter, so a malformed request costs no quota.
	if !agenttask.ValidAssignee(req.Task.Assignee) {
		return nil, entity.ErrInvalidAssignee
	}
	if req.Task.Status == "cron" && req.Task.CronSchedule == "" {
		return nil, schedule.ErrMissing
	}
	if req.Task.CronSchedule != "" {
		if err := validateCronForContext(ctx, req.Task.CronSchedule); err != nil {
			return nil, err
		}
	}
	userID := monoflake.IDFromBase62(req.UserID).Int64()
	if c.limiter != nil && !c.limiter.AllowTask(userID) {
		return nil, entity.ErrRateLimited
	}

	w, err := c.ensureActiveWorkspace(ctx, req.Task.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	// Only what was asked for: the workspace's own default is the person's.
	if req.Task.AllowAllCommands {
		if err := c.refuseAllowAll(ctx, w.ID, userID); err != nil {
			return nil, err
		}
	}
	// A title is optional here, for the interface's sake: the browser names an
	// untitled task afterwards. MCP and Slack still insist on one, each before
	// it gets here.
	if strings.TrimSpace(req.Task.Title) == "" {
		req.Task.Title = entity.UntitledTaskTitle
	}

	status := req.Task.Status
	if status == "" {
		if req.Task.CronSchedule != "" {
			status = "cron"
		} else {
			status = "notstarted"
		}
	}
	if !isValidTaskStatus(status) {
		return nil, fmt.Errorf("%w: %s", entity.ErrInvalidTaskStatus, status)
	}

	if req.Task.ParentID != 0 {
		if err := c.repository.CheckTaskOwner(ctx, req.Task.ParentID, userID); err != nil {
			return nil, notFoundAs("parent task", err)
		}
	}

	// The supervisor's task is put down to the supervisor workspace, if the
	// account has one.
	ctx, createdByWorkspaceID, err := c.asSupervisor(ctx, req.BySupervisor, userID)
	if err != nil {
		return nil, err
	}

	now := time.Now()

	blockers, err := agenttask.CheckBlockers(ctx, c.repository, entity.Task{UserID: userID, Status: status, CronSchedule: req.Task.CronSchedule}, 0, req.Task.BlockerTaskIDs)
	if err != nil {
		return nil, err
	}

	// The attachments are filed under the task, so it needs its id first.
	taskID := c.idgen.NextID()

	// Save attachments binary to filesystem and clear Data for metadata DB storage
	if _, err := c.saveAttachments(w.ContentID(), taskID, req.Task.Attachments); err != nil {
		return nil, err
	}

	var attachJSON datatypes.JSON
	if len(req.Task.Attachments) > 0 {
		if b, err := json.Marshal(req.Task.Attachments); err == nil {
			attachJSON = datatypes.JSON(b)
		}
	}

	sortOrder := req.Task.SortOrder
	if sortOrder == 0 {
		sortOrder = float64(now.UnixMilli()) / 1000.0
	}

	allowAll := req.Task.AllowAllCommands
	if req.Task.CreatedBy == "agent" && !allowAll {
		allowAll = w.AllowAllCommands
	}

	// Same rule as allowAll above, and for the same reason: a caller that says
	// nothing gets the workspace's preference, and one that says false means
	// false. The form always sends the toggle's real state, so turning this off
	// in a workspace that defaults it on does what it looks like it does.
	clearContext := req.Task.ClearContext
	if req.Task.CreatedBy == "agent" && !clearContext {
		clearContext = w.ClearContextDefault
	}

	// Choosing a workflow means "run this pipeline on completion", which fires
	// the workflow's own start event — so the workflow choice expands into both
	// fields, and the discriminator records which one the author picked.
	eventID := req.Task.EventID
	completionTrigger := entity.CompletionTriggerNone
	if req.Task.WorkflowID != 0 {
		wf, wfErr := c.repository.GetWorkflow(ctx, req.Task.WorkflowID, userID)
		if wfErr != nil {
			return nil, notFoundAs("workflow", wfErr)
		}
		if wf.StartEventID == 0 {
			return nil, fmt.Errorf("workflow %q has no start event yet", wf.Name)
		}
		eventID = wf.StartEventID
		completionTrigger = entity.CompletionTriggerWorkflow
	} else if eventID != 0 {
		completionTrigger = entity.CompletionTriggerEvent
	}

	c.fileTaskChoice(ctx, &req.Task)
	m := model.Task{
		ID:                    taskID,
		CreatedAt:             now,
		UpdatedAt:             now,
		UserID:                userID,
		WorkspaceID:           req.Task.WorkspaceID,
		CreatedBy:             req.Task.CreatedBy,
		Assignee:              req.Task.Assignee,
		Status:                status,
		Title:                 req.Task.Title,
		Body:                  req.Task.Body,
		Attachments:           attachJSON,
		CronSchedule:          req.Task.CronSchedule,
		CronDueAt:             schedule.DueAt(req.Task.CronSchedule, now),
		ParentID:              req.Task.ParentID,
		SortOrder:             sortOrder,
		AllowAllCommands:      allowAll,
		ClearContext:          clearContext,
		EventID:               eventID,
		WorkflowID:            req.Task.WorkflowID,
		CompletionTriggerType: completionTrigger,
		CreatedByWorkspaceID:  createdByWorkspaceID,
		BlockerTaskIDs:        blockers,
	}
	putTaskChoice(&m, req.Task)
	var created model.Task
	if req.PanoDocID != 0 {
		link := model.PanoDocTask{ID: c.idgen.NextID(), CreatedAt: now, UserID: userID, DocID: req.PanoDocID, TaskID: taskID, WorkspaceID: m.WorkspaceID}
		created, err = c.repository.CreateTaskLinkingPanoDoc(ctx, m, link, now.UTC())
	} else if store != nil {
		created, err = c.repository.CreateTaskStoring(ctx, m, store)
	} else {
		created, err = c.repository.CreateTask(ctx, m)
	}
	if err != nil {
		if errors.Is(err, base.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("create task: %w", err)
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskCreate,
		WorkspaceID:  created.WorkspaceID,
		UserID:       created.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   created.ID,
		Actor:        entity.ActorHuman,
	})
	if req.PanoDocID != 0 {
		c.emitPanoEvent(ctx, entity.ActionPanoLink, userID, 0, req.PanoDocID)
	}

	task := modelMapper.FromTaskModelToTaskEntity(created)
	takeTaskChoice(&task, req.Task)
	none := 0
	task.WaitingOn = &none
	if len(blockers) > 0 {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionTaskBlockersUpdate,
			WorkspaceID:  created.WorkspaceID,
			UserID:       created.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   created.ID,
			Actor:        actorOf(ctx),
		})
		// The task is made: a count that fails says all of them hold it, and
		// the next read says better.
		if open, err := c.repository.CountOpenBlockers(ctx, []int64{created.ID}); err == nil {
			*task.WaitingOn = open[created.ID]
		} else {
			*task.WaitingOn = len(blockers)
		}
	}
	return &entity.CreateTaskResponse{Task: task}, nil
}

// maxToolCallsPage caps a page of ListTaskToolCalls.
const maxToolCallsPage = 500

// ListTaskToolCalls pages in the tool calls older than the latest ones a task
// is read with.
func (c *controller) ListTaskToolCalls(ctx context.Context, req entity.ListTaskToolCallsRequest) (*entity.ListTaskToolCallsResponse, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = base.TaskToolCallsPage
	}
	limit = min(limit, maxToolCallsPage)
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if _, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid); err != nil {
		return nil, err
	}
	tcs, err := c.repository.ListToolCalls(ctx, req.TaskID, req.Before, limit)
	if err != nil {
		return nil, err
	}
	return &entity.ListTaskToolCallsResponse{ToolCalls: modelMapper.FromToolCallModelsToToolCallEntities(tcs)}, nil
}

// GetTaskPlan reads the plan of a task of the caller's, nil when the task has
// none.
func (c *controller) GetTaskPlan(ctx context.Context, req entity.GetTaskPlanRequest) (*entity.GetTaskPlanResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if _, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid); err != nil {
		return nil, err
	}
	p, err := c.repository.GetTaskPlan(ctx, req.TaskID)
	if errors.Is(err, base.ErrNotFound) {
		return &entity.GetTaskPlanResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &entity.GetTaskPlanResponse{Plan: &entity.TaskPlan{
		ID: p.ID, Content: p.Content, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}}, nil
}

func (c *controller) GetTask(ctx context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	rows, err := c.repository.ListTaskStateTransitions(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	agents, models, err := c.agentNames(ctx, rows)
	if err != nil {
		return nil, err
	}
	transitions := make([]entity.TaskStateTransition, len(rows))
	for i, r := range rows {
		transitions[i] = entity.TaskStateTransition{
			FromState:  r.FromState.String(),
			ToState:    r.ToState.String(),
			Agent:      agents[r.AgentID],
			AgentModel: models[r.AgentModelID],
			ByUserID:   r.ByUserID,
			CreatedAt:  r.CreatedAt,
		}
	}
	docs, err := c.repository.ListPanoDocsOfTask(ctx, uid, m.ID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	panoDocs := make([]entity.PanoDoc, len(docs))
	for i, d := range docs {
		panoDocs[i] = entity.PanoDoc{ID: d.ID, Title: d.Title}
	}
	named := []entity.Task{modelMapper.FromTaskModelToTaskEntity(m)}
	if err := c.nameTaskChoices(ctx, named); err != nil {
		return nil, err
	}
	task := named[0]
	writers, err := c.MessageWriters(ctx, m.Messages)
	if err != nil {
		return nil, err
	}
	nameMessageWriters(task.Messages, writers)
	// A note that cannot be read leaves the task without one, as a task
	// handed over before notes were recorded is: the page still opens.
	if m.AgentNoteID != 0 {
		if note, err := c.repository.GetAgentNote(ctx, m.AgentNoteID); err == nil {
			task.AgentNote = &note.Text
		}
	}
	blockedBy, blocks, err := c.taskBlockers(ctx, uid, m.ID)
	if err != nil {
		return nil, err
	}
	task.WaitingOn = openBlockers(blockedBy)
	return &entity.GetTaskResponse{
		Task:             task,
		BlockedBy:        blockedBy,
		Blocks:           blocks,
		StateTransitions: transitions,
		Timing:           taskTiming(rows, time.Now()),
		PanoDocs:         panoDocs,
	}, nil
}

// agentNames looks up the names of the agents and models a task's history
// refers to, without a trip to the repository when it refers to none.
func (c *controller) agentNames(ctx context.Context, rows []model.TaskStateTransition) (agents, models map[int64]string, err error) {
	var agentIDs, modelIDs []int64
	seenAgents, seenModels := make(map[int64]bool), make(map[int64]bool)
	for _, r := range rows {
		if r.AgentID != 0 && !seenAgents[r.AgentID] {
			seenAgents[r.AgentID] = true
			agentIDs = append(agentIDs, r.AgentID)
		}
		if r.AgentModelID != 0 && !seenModels[r.AgentModelID] {
			seenModels[r.AgentModelID] = true
			modelIDs = append(modelIDs, r.AgentModelID)
		}
	}
	if len(agentIDs) == 0 {
		return nil, nil, nil
	}
	if c.taskAgents == nil {
		return nil, nil, nil
	}
	return c.taskAgents.Names(ctx, agentIDs, modelIDs)
}

// taskTiming is the entity form of model.TaskTimingOf, which the latency
// statistics are built from too.
func taskTiming(rows []model.TaskStateTransition, now time.Time) entity.TaskTiming {
	t := model.TaskTimingOf(rows, now)
	return entity.TaskTiming{
		StartedAt:           t.StartedAt,
		ClosedAt:            t.ClosedAt,
		StartToCloseSeconds: t.StartToCloseSeconds,
		BlockedSeconds:      t.BlockedSeconds,
		NeedsInputSeconds:   t.NeedsInputSeconds,
		WorkedSeconds:       t.WorkedSeconds,
	}
}

func (c *controller) ListTasks(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	ms, err := c.repository.ListTasks(ctx, taskFilterOf(req), uid)
	if err != nil {
		return nil, err
	}
	return c.taskListResponse(ctx, ms, req.PreloadAgents)
}

// taskFilterOf is the repository's filter for a listing request.
func taskFilterOf(req entity.ListTasksRequest) base.TaskFilter {
	return base.TaskFilter{
		WorkspaceID:          req.WorkspaceID,
		WithForks:            req.WithForks,
		CreatedBy:            req.CreatedBy,
		Assignee:             req.Assignee,
		Status:               req.Status,
		Filter:               req.Filter,
		Search:               req.Search,
		CreatedByWorkspaceID: req.CreatedByWorkspaceID,
		Limit:                req.Limit,
		Offset:               req.Offset,
		PreloadMessages:      req.PreloadMessages,
		AwaitingReply:        req.AwaitingReply,
		PreloadReplyMessages: req.PreloadReplyMessages,
		AsOf:                 req.AsOf,
		WithPaused:           req.WithPaused,
	}
}

// taskChangesFilterOf is the repository's filter for a changes request.
func taskChangesFilterOf(req entity.ListTaskChangesRequest) base.TaskChangesFilter {
	return base.TaskChangesFilter{
		Since:                req.Since,
		WorkspaceID:          req.WorkspaceID,
		CreatedByWorkspaceID: req.CreatedByWorkspaceID,
		Limit:                req.Limit,
	}
}

// taskListResponse is the listed tasks; for cards, each also named with the
// agent that last worked on it and timed, from one history query per page.
func (c *controller) taskListResponse(ctx context.Context, ms []model.Task, forCards bool) (*entity.ListTasksResponse, error) {
	tasks := make([]entity.Task, len(ms))
	for i, m := range ms {
		tasks[i] = modelMapper.FromTaskModelToTaskEntity(m)
	}
	if err := c.nameTaskChoices(ctx, tasks); err != nil {
		return nil, err
	}
	if err := c.countWaitingOn(ctx, tasks); err != nil {
		return nil, err
	}
	if !forCards || len(tasks) == 0 {
		return &entity.ListTasksResponse{Tasks: tasks}, nil
	}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	histories, err := c.repository.ListTaskHistories(ctx, ids)
	if err != nil {
		return nil, err
	}
	last := make(map[int64]model.TaskStateTransition)
	for i := range tasks {
		rows := histories[tasks[i].ID]
		if t := model.TaskListTimingOf(rows, model.TaskStateFromStatus(tasks[i].Status)); t != nil {
			tasks[i].Timing = &entity.TaskListTiming{WorkedSeconds: t.WorkedSeconds, WorkingSince: t.WorkingSince, StatusSince: t.StatusSince}
		}
		for j := len(rows) - 1; j >= 0; j-- {
			if rows[j].AgentID != 0 {
				last[tasks[i].ID] = rows[j]
				break
			}
		}
	}
	agents, err := c.nameTaskAgents(ctx, last)
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		a := agents[tasks[i].ID]
		tasks[i].Agent, tasks[i].AgentModel, tasks[i].AgentEffort = a.Name, a.Model, a.Effort
	}
	return &entity.ListTasksResponse{Tasks: tasks}, nil
}

func (c *controller) ListTaskChanges(ctx context.Context, req entity.ListTaskChangesRequest) (*entity.ListTaskChangesResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	// Leaving out the supervisor's own is leaving out what was put down to
	// its workspace; an account with none has nothing to leave out.
	_, exclude, err := c.asSupervisor(ctx, req.ExcludeSelf, uid)
	if err != nil {
		return nil, err
	}
	ms, err := c.repository.ListTaskChanges(ctx, taskChangesFilterOf(req), uid, exclude)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return &entity.ListTaskChangesResponse{}, nil
	}
	ids := make([]int64, len(ms))
	res := &entity.ListTaskChangesResponse{Tasks: make([]entity.Task, len(ms))}
	for i, m := range ms {
		ids[i] = m.ID
		res.Tasks[i] = modelMapper.FromTaskModelToTaskEntity(m)
	}
	if res.NewMessages, err = c.repository.CountNewMessages(ctx, ids, req.Since, exclude); err != nil {
		return nil, err
	}
	var moved map[int64]time.Time
	if res.StatusChangedAt, moved, err = c.repository.ListStatusChanges(ctx, ids, req.Since, exclude); err != nil {
		return nil, err
	}
	if exclude == 0 {
		return res, nil
	}
	last, err := c.repository.ListNewestMessages(ctx, ids, req.Since, exclude)
	if err != nil {
		return nil, err
	}
	// When the others last changed each task: its newest move or message.
	res.LastMessages, res.ChangedAt = make(map[int64]entity.Message, len(last)), moved
	for id, m := range last {
		res.LastMessages[id] = modelMapper.FromMessageModelToMessageEntity(m)
		if m.CreatedAt.After(moved[id]) {
			res.ChangedAt[id] = m.CreatedAt
		}
	}
	return res, nil
}

func (c *controller) LastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]entity.TaskAgent, error) {
	if c.taskAgents == nil {
		return nil, nil
	}
	byTask, err := c.repository.ListLastTaskAgents(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	return c.nameTaskAgents(ctx, byTask)
}

// nameTaskAgents names the agent, model and reasoning level of the change
// each task maps to, leaving out the unnamed.
func (c *controller) nameTaskAgents(ctx context.Context, byTask map[int64]model.TaskStateTransition) (map[int64]entity.TaskAgent, error) {
	ids := make(map[int64]entity.TaskAgent, len(byTask))
	for taskID, r := range byTask {
		ids[taskID] = entity.TaskAgent{ID: r.AgentID, ModelID: r.AgentModelID, EffortID: r.AgentEffortID}
	}
	return c.nameAgents(ctx, ids)
}

// resumedByMessage puts a task a message was posted to back to ongoing, even
// with another task ongoing; not a notstarted one, still waiting for its agent,
// nor a schedule, nor a task assigned to the human, whose status changes only
// by hand. It returns the column to write, if any.
func resumedByMessage(m *model.Task) []string {
	if m.Assignee == "human" {
		return nil
	}
	switch m.Status {
	case "ongoing":
		// It may be blocked by the time the message is written.
		return []string{base.ResumeIfBlocked}
	case "blocked", "completed", "rejected":
		m.Status = "ongoing"
		return []string{"Status"}
	}
	return nil
}

// waitsForAgent says whether a person's message on m, as it was before the
// message, is for an agent already on the task. A task not started yet is
// offered whole, until its agent takes it. The supervisor's own reply or
// response is no such message: its agent hears of a followUp alone.
func waitsForAgent(m model.Task) bool {
	return m.Assignee == "agent" && m.Status != "notstarted" && m.Status != "cron" && m.Status != "paused"
}

// reopenedByMessage says whether a message posted to m, as it was before the
// message, puts it back from completed.
func reopenedByMessage(m model.Task) bool {
	return m.Status == "completed" && m.Assignee != "human"
}

// restartedByMessage says whether a message posted to m, as it was before the
// message, puts it back to ongoing.
func restartedByMessage(m model.Task) bool {
	return m.Assignee != "human" && (m.Status == "blocked" || m.Status == "completed" || m.Status == "rejected")
}

func (c *controller) RespondToTask(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	w, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if ctx, _, err = c.asSupervisor(ctx, req.BySupervisor, uid); err != nil {
		return nil, err
	}

	// Its sender never got the answer to the first one: before anything is
	// written, files included.
	if req.ClientKey != "" {
		if sent, err := c.repository.HasMessage(ctx, m.ID, req.ClientKey); err != nil {
			return nil, err
		} else if sent {
			return c.respondedAlready(ctx, req, m, uid)
		}
	}
	// Only a new message counts: refusing one the task has would tell its
	// sender that it failed.
	if c.limiter != nil && !c.limiter.AllowMessage(uid) {
		return nil, entity.ErrRateLimited
	}

	createMsg := false
	msgText := req.Text
	msgSender := "human"
	reopened, resumed := false, false
	// What an approval or a rejection is counted as, once it is made.
	var decided entity.Action
	decision := false

	switch req.Action {
	case "allow", "allow_all":
		// Said before a temporary refusal, which would ask to try again.
		if err := stillOpenTask(m.Status); err != nil {
			return nil, err
		}
		// Enforce single ongoing task per workspace
		uid := monoflake.IDFromBase62(req.UserID).Int64()
		if err := c.anotherOngoing(ctx, m, uid); err != nil {
			return nil, err
		}
		createMsg = true
		if msgText == "" {
			msgText = "Human approved this task."
		}
		decision, decided = true, entity.ActionTaskApproveManual
	case "reject":
		if err := stillOpenTask(m.Status); err != nil {
			return nil, err
		}
		createMsg = true
		if msgText == "" {
			msgText = "Human rejected this task."
		}
		decision, decided = true, entity.ActionTaskRejectManual
	case "text":
		// Just a message, don't necessarily change status unless indicated
		createMsg = true
	default:
		return nil, fmt.Errorf("unknown action: %s", req.Action)
	}

	heard := m
	var msg *model.Message
	unsave := func() {} // removes the files this request saved
	if createMsg && (msgText != "" || len(req.Attachments) > 0) {
		if unsave, err = c.saveAttachments(w.ContentID(), req.TaskID, req.Attachments); err != nil {
			return nil, err
		}

		var attsData []byte
		if len(req.Attachments) > 0 {
			attsData, _ = json.Marshal(req.Attachments)
		}

		msg = &model.Message{
			ID:          c.idgen.NextID(),
			CreatedAt:   time.Now(),
			TaskID:      m.ID,
			UserID:      monoflake.IDFromBase62(req.UserID).Int64(),
			Sender:      msgSender,
			Text:        msgText,
			Attachments: attsData,
			ClientKey:   req.ClientKey,
		}
	}

	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		next.UpdatedAt = time.Now()
		switch {
		case decision:
			// A task closed since is refused by the decision's own write.
			if next.Status, next.IfNoneOngoing = "rejected", false; decided == entity.ActionTaskApproveManual {
				next.Status, next.IfNoneOngoing = "ongoing", true
			}
			return []string{"Status"}, nil
		case msg != nil:
			msg.WaitsForAgent = !req.BySupervisor && waitsForAgent(*next)
			reopened, resumed = reopenedByMessage(*next), restartedByMessage(*next)
			return resumedByMessage(next), nil
		}
		return nil, nil
	}, func(next model.Task, changed []string) (model.Task, error) {
		switch {
		case msg == nil:
			return c.repository.UpdateTask(ctx, next, changed...)
		case decision:
			return c.repository.DecideTask(ctx, *msg, next, changed...)
		}
		return c.repository.PostMessage(ctx, *msg, next, changed...)
	})
	var closed *base.TaskClosedError
	if errors.As(err, &closed) {
		unsave()
		// The same answer, sent twice at once, finds the task closed by itself.
		if msg.ClientKey != "" {
			if sent, herr := c.repository.HasMessage(ctx, m.ID, msg.ClientKey); herr == nil && sent {
				return c.respondedAlready(ctx, req, heard, uid)
			}
		}
		return nil, &entity.TaskClosedError{Status: closed.Status}
	}
	if msg != nil && isUniqueConstraintErr(err) {
		unsave() // refused, so not stored
		// The same message, sent twice at once: the other one is in. Asked,
		// since another row of the transaction, an add-on's, may have clashed.
		if msg.ClientKey != "" {
			if sent, herr := c.repository.HasMessage(ctx, m.ID, msg.ClientKey); herr == nil && sent {
				return c.respondedAlready(ctx, req, heard, uid)
			}
		}
		return nil, err
	}
	if errors.Is(err, entity.ErrAnotherTaskOngoing) || errors.Is(err, entity.ErrTaskPaused) || errors.Is(err, base.ErrVersionConflict) {
		unsave() // refused, so not stored
		return nil, err
	}
	if err != nil {
		c.unsaveIfTaskGone(ctx, req.TaskID, uid, req.Attachments, unsave)
		return nil, err
	}
	// Before the words of a rejection are sent on, which start a turn of their own.
	c.endTurn(ctx, updated)
	if decision {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       decided,
			WorkspaceID:  req.WorkspaceID,
			UserID:       msg.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   req.TaskID,
			Actor:        entity.ActorHuman,
		})
	}
	if msg != nil {
		c.heardMessage(ctx, heard, *msg)
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionMessageCreate,
			WorkspaceID:  req.WorkspaceID,
			UserID:       msg.UserID,
			ResourceType: entity.ResourceMessage,
			ResourceID:   msg.ID,
			Actor:        entity.ActorHuman,
		})
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:        entity.ActionTaskUpdate,
		WorkspaceID:   updated.WorkspaceID,
		UserID:        updated.UserID,
		ResourceType:  entity.ResourceTask,
		ResourceID:    updated.ID,
		Actor:         entity.ActorHuman,
		StatusChanged: updated.StatusChanged,
	})
	c.tellClosedCards(ctx, updated)

	// Fetch latest state with messages
	uid = monoflake.IDFromBase62(req.UserID).Int64()
	rs := &entity.RespondToTaskResponse{Reopened: reopened, Resumed: resumed}
	if msg != nil {
		rs.MessageID = msg.ID
	}
	latest, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		latest = updated
	}
	rs.Task = modelMapper.FromTaskModelToTaskEntity(latest)
	return rs, nil
}

func (c *controller) SendHeldMessage(ctx context.Context, req entity.SendHeldMessageRequest) (*entity.SendHeldMessageResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if m.Assignee != "agent" {
		return nil, entity.ErrTaskWithPerson
	}
	was := m
	changed := resumedByMessage(&m)
	m.UpdatedAt = time.Now()
	updated, err := c.repository.SendHeldMessage(ctx, m, was, req.MessageID, changed...)
	rs := &entity.SendHeldMessageResponse{}
	switch {
	case errors.Is(err, base.ErrNotFound): // sent already, by another press
	case errors.Is(err, base.ErrVersionConflict):
		return nil, entity.ErrTaskChanged
	case err != nil:
		return nil, err
	default:
		rs.Resumed = restartedByMessage(was)
		for _, action := range []entity.Action{entity.ActionTaskUpdate, entity.ActionMessageSendHeld} {
			c.emitEvent(ctx, entity.CRUDEvent{
				Action:        action,
				WorkspaceID:   req.WorkspaceID,
				UserID:        uid,
				ResourceType:  entity.ResourceTask,
				ResourceID:    req.TaskID,
				Actor:         entity.ActorHuman,
				StatusChanged: action == entity.ActionTaskUpdate && updated.StatusChanged,
			})
		}
	}
	latest, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	rs.Task = modelMapper.FromTaskModelToTaskEntity(latest)
	return rs, nil
}

// stillOpenTask refuses an approval or a rejection of a task that is completed
// or rejected: an old button must not move it. A person reopens one by setting
// its status, or by replying in an agent's one.
func stillOpenTask(status string) error {
	if status == "completed" || status == "rejected" {
		return &entity.TaskClosedError{Status: status}
	}
	return nil
}

// endTurn ends the agent's turn on a task this write completed or rejected.
func (c *controller) endTurn(ctx context.Context, t model.Task) {
	if c.turns != nil && t.StatusChanged && stillOpenTask(t.Status) != nil {
		c.turns.EndTurn(context.WithoutCancel(ctx), t.WorkspaceID, monoflake.ID(t.UserID).String(), t.ID)
	}
}

// tellClosedCards announces the waiting cards a write of t closed. Never as
// Slack's own change, which it does not repeat there: their buttons are to go.
func (c *controller) tellClosedCards(ctx context.Context, t model.Task) {
	for _, id := range t.ClosedCards {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionMessageUpdate,
			WorkspaceID:  t.WorkspaceID,
			UserID:       t.UserID,
			ResourceType: entity.ResourceMessage,
			ResourceID:   id,
			Actor:        entity.ActorHuman,
			Origin:       entity.OriginAPI,
		})
	}
}

// respondedAlready is the answer to a message the task already has.
func (c *controller) respondedAlready(ctx context.Context, req entity.RespondToTaskRequest, m model.Task, uid int64) (*entity.RespondToTaskResponse, error) {
	if latest, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid); err == nil {
		m = latest
	}
	return &entity.RespondToTaskResponse{Task: modelMapper.FromTaskModelToTaskEntity(m), Duplicate: true}, nil
}

func (c *controller) UpdateTaskStatus(ctx context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if _, err := agenttask.CheckStatusChange(m.Status, req.Status); err != nil {
		return nil, err
	}
	if ctx, _, err = c.asSupervisor(ctx, req.BySupervisor, uid); err != nil {
		return nil, err
	}

	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		// As it is stored: the rules below compare it.
		status, err := agenttask.CheckStatusChange(next.Status, req.Status)
		if err != nil {
			return nil, err
		}
		if status == "ongoing" {
			// Enforce single ongoing task per workspace
			if err := c.anotherOngoing(ctx, *next, uid); err != nil {
				return nil, err
			}
			next.IfNoneOngoing = true
		}
		next.Status, next.UpdatedAt = status, time.Now()
		return []string{"Status"}, nil
	}, func(next model.Task, columns []string) (model.Task, error) {
		return c.repository.UpdateTask(ctx, next, columns...)
	})
	if err != nil {
		return nil, err
	}

	c.endTurn(ctx, updated)
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:        entity.ActionTaskUpdate,
		WorkspaceID:   updated.WorkspaceID,
		UserID:        updated.UserID,
		ResourceType:  entity.ResourceTask,
		ResourceID:    updated.ID,
		Actor:         entity.ActorHuman,
		StatusChanged: updated.StatusChanged,
	})
	c.tellClosedCards(ctx, updated)

	if updated.Status == "completed" || updated.Status == "done" {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionTaskComplete,
			WorkspaceID:  updated.WorkspaceID,
			UserID:       updated.UserID,
			ResourceType: entity.ResourceTask,
			ResourceID:   updated.ID,
			Actor:        entity.ActorHuman,
		})
	}

	return &entity.UpdateTaskStatusResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

func (c *controller) UpdateTaskOrder(ctx context.Context, req entity.UpdateTaskOrderRequest) (*entity.UpdateTaskOrderResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}

	m.SortOrder = req.SortOrder
	m.UpdatedAt = time.Now()

	updated, err := c.repository.UpdateTask(ctx, m, "SortOrder")
	if err != nil {
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskUpdate,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
	})
	return &entity.UpdateTaskOrderResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

// assign assigns a task, noting when the human gave it back to the agent, and
// returns the columns to write.
func assign(m *model.Task, to string) []string {
	from := m.Assignee
	m.Assignee = to
	if from != "human" || to != "agent" {
		return []string{"Assignee"}
	}
	now := time.Now()
	m.GivenBackAt = &now
	return []string{"Assignee", "GivenBackAt"}
}

func (c *controller) UpdateTaskAssignee(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}

	if !agenttask.ValidAssignee(req.Assignee) {
		return nil, entity.ErrInvalidAssignee
	}

	columns := assign(&m, req.Assignee)
	m.UpdatedAt = time.Now()

	updated, err := c.repository.UpdateTask(ctx, m, columns...)
	if err != nil {
		return nil, err
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskUpdate,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
	})

	return &entity.UpdateTaskAssigneeResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

// UpdateTaskTitle renames a task in any status, but only within
// entity.TaskTitleEditWindow of its creation.
func (c *controller) UpdateTaskTitle(ctx context.Context, req entity.UpdateTaskTitleRequest) (*entity.UpdateTaskTitleResponse, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if time.Since(m.CreatedAt) > entity.TaskTitleEditWindow {
		return nil, entity.ErrTaskTitleLocked
	}

	m.Title = title
	m.UpdatedAt = time.Now()

	updated, err := c.repository.UpdateTask(ctx, m, "Title")
	if err != nil {
		return nil, err
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskTitleUpdate,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
	})

	return &entity.UpdateTaskTitleResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

func (c *controller) MoveTask(ctx context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	if req.DestinationWorkspaceID == req.WorkspaceID {
		return nil, fmt.Errorf("task is already in this workspace")
	}
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	// Ownership of the destination is checked independently of the source so a
	// task can never be moved into a workspace the caller doesn't own.
	if _, err := c.ensureActiveWorkspace(ctx, req.DestinationWorkspaceID, req.UserID); err != nil {
		return nil, err
	}

	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}

	left, err := c.markedTurn(ctx, req.TaskID, req.WorkspaceID, uid) // read as the old workspace's
	if err != nil {
		return nil, err
	}
	if c.turns != nil {
		c.turns.TaskGoing(req.WorkspaceID, modelMapper.FromTaskModelToTaskEntity(m))
	}
	m.WorkspaceID = req.DestinationWorkspaceID
	m.UpdatedAt = time.Now()

	updated, err := c.repository.UpdateTask(ctx, m, "WorkspaceID", base.RestartIfOngoing)
	if err != nil {
		return nil, err
	}
	// The agent that had started it stays behind: the new one is offered it.
	restarted := updated.StatusChanged && updated.Status == "notstarted"
	// Ahead of the writes below, so that it ends even if one fails.
	goesOn := c.turns != nil && c.turns.EndMovedTurn(context.WithoutCancel(ctx), req.WorkspaceID, req.UserID, updated.ID)
	// The requests the move cancelled: their agent is told, and open pages,
	// even if a write below fails.
	defer c.tellClosedCards(ctx, updated)

	// ToolCall.WorkspaceID is denormalized from the task at creation time and
	// is never touched again otherwise, so it must be reconciled here or
	// existing tool-call rows keep pointing at the task's old workspace.
	if err := c.repository.UpdateToolCallsWorkspaceID(ctx, updated.ID, updated.WorkspaceID); err != nil {
		return nil, err
	}

	// SlackTaskThread.WorkspaceID is denormalized the same way and is used to
	// route inbound Slack replies (see HandleSlackEvent) — reconcile it too so
	// a moved task doesn't strand its thread pointing at the old workspace.
	if err := c.repository.UpdateSlackTaskThreadWorkspaceID(ctx, updated.ID, updated.WorkspaceID); err != nil {
		return nil, err
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskUpdate,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
		// An ongoing one is not started where it now is.
		StatusChanged: updated.StatusChanged,
	})

	return &entity.MoveTaskResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated), LeftTurn: left,
		Restarted: restarted, TurnGoesOn: restarted && goesOn}, nil
}

func (c *controller) updateTaskAllowAllCommands(ctx context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if req.AllowAllCommands {
		if err := c.refuseAllowAll(ctx, m.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}

	m.AllowAllCommands = req.AllowAllCommands
	m.UpdatedAt = time.Now()
	columns := []string{"AllowAllCommands"}
	if req.AllowAllCommands { // answers what waits, whoever had the task
		m.GivenBackAt = nil
		columns = append(columns, "GivenBackAt")
	}

	updated, err := c.repository.UpdateTask(ctx, m, columns...)
	if err != nil {
		return nil, err
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskAllowAllCommandsToggle,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        actorOf(ctx),
	})

	return &entity.UpdateTaskAllowAllCommandsResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

// UpdateTaskBody replaces a not started task's body, for a supervisor.
func (c *controller) UpdateTaskBody(ctx context.Context, req entity.UpdateTaskBodyRequest) (*entity.UpdateTaskBodyResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if m.Status != "notstarted" {
		return nil, fmt.Errorf("%w; this one is %s", entity.ErrTaskStarted, m.Status)
	}
	m.Body = req.Body

	updated, err := c.repository.UpdateTask(ctx, m, "Body")
	if err != nil {
		return nil, err
	}

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskUpdate,
		WorkspaceID:  updated.WorkspaceID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
	})

	return &entity.UpdateTaskBodyResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated)}, nil
}

func (c *controller) ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	// A reply from Slack skips the per-person limit: Slack signs and caps its
	// own events, and a reply refused after Slack's event was acknowledged is
	// lost without a trace, as Slack never sends it again. Only the Slack
	// controller sets this origin, after Slack's signature was checked.
	if entity.GetOrigin(ctx) != entity.OriginSlack && c.limiter != nil && !c.limiter.AllowMessage(uid) {
		return nil, entity.ErrRateLimited
	}

	w, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if ctx, _, err = c.asSupervisor(ctx, req.BySupervisor, uid); err != nil {
		return nil, err
	}

	unsave, err := c.saveAttachments(w.ContentID(), req.TaskID, req.Attachments)
	if err != nil {
		return nil, err
	}

	var attsData []byte
	if len(req.Attachments) > 0 {
		attsData, _ = json.Marshal(req.Attachments)
	}

	sender := "human"
	var metadataJSON datatypes.JSON
	if entity.GetOrigin(ctx) == entity.OriginSlack {
		sender = "slack"
		if req.SlackUser != "" {
			metaMap := map[string]any{
				"slack_user": req.SlackUser,
			}
			b, _ := json.Marshal(metaMap)
			metadataJSON = datatypes.JSON(b)
		}
	}

	// Create a new message from human/slack
	msg := model.Message{
		ID:          c.idgen.NextID(),
		CreatedAt:   time.Now(),
		TaskID:      m.ID,
		UserID:      monoflake.IDFromBase62(req.UserID).Int64(),
		Sender:      sender,
		Text:        req.Text,
		Attachments: datatypes.JSON(attsData),
		Metadata:    metadataJSON,

		WaitsForAgent: !req.BySupervisor && waitsForAgent(m),
	}
	if err := c.repository.CreateMessage(ctx, msg); err != nil {
		c.unsaveIfTaskGone(ctx, req.TaskID, uid, req.Attachments, unsave)
		return nil, err
	}
	t, reopened, resumed, err := c.humanMessagePosted(ctx, req.WorkspaceID, m, msg)
	if err != nil {
		return nil, err
	}
	return &entity.ReplyToTaskResponse{Task: t, MessageID: msg.ID, Reopened: reopened, Resumed: resumed}, nil
}

// humanMessagePosted announces the person's stored message and resumes its
// task, saying whether that reopened it, and whether it was not ongoing.
func (c *controller) humanMessagePosted(ctx context.Context, workspaceID int64, m model.Task, msg model.Message) (t entity.Task, reopened, resumed bool, err error) {
	c.heardMessage(ctx, m, msg)
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMessageCreate,
		WorkspaceID:  workspaceID,
		UserID:       msg.UserID,
		ResourceType: entity.ResourceMessage,
		ResourceID:   msg.ID,
		Actor:        entity.ActorHuman,
	})

	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		next.UpdatedAt = time.Now()
		reopened, resumed = reopenedByMessage(*next), restartedByMessage(*next)
		return resumedByMessage(next), nil
	}, func(next model.Task, columns []string) (model.Task, error) {
		return c.repository.UpdateTask(ctx, next, columns...)
	})
	if err != nil {
		return entity.Task{}, false, false, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:        entity.ActionTaskUpdate,
		WorkspaceID:   updated.WorkspaceID,
		UserID:        updated.UserID,
		ResourceType:  entity.ResourceTask,
		ResourceID:    updated.ID,
		Actor:         entity.ActorHuman,
		StatusChanged: updated.StatusChanged,
	})

	// Fetch latest state with messages
	latest, err := c.repository.GetTask(ctx, workspaceID, m.ID, msg.UserID)
	if err != nil {
		return modelMapper.FromTaskModelToTaskEntity(updated), reopened, resumed, nil
	}
	return modelMapper.FromTaskModelToTaskEntity(latest), reopened, resumed, nil
}

func (c *controller) deleteTask(ctx context.Context, req entity.DeleteTaskRequest) (*entity.DeleteTaskResponse, error) {
	w, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}

	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if err := c.deleteTaskOf(ctx, w, req.TaskID, uid, entity.ActorHuman, func() ([]entity.TaskFile, error) {
		files, err := c.repository.DeleteTask(ctx, req.WorkspaceID, req.TaskID, uid)
		return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
	}); err != nil {
		return nil, err
	}
	return &entity.DeleteTaskResponse{}, nil
}

// deleteTaskOf deletes w's task by remove, which deletes its rows and answers
// the files they named, removes those nothing names any more, and tells of it
// as actor's.
func (c *controller) deleteTaskOf(ctx context.Context, w model.Workspace, taskID, uid int64, actor entity.Actor, remove func() ([]entity.TaskFile, error)) error {
	// The delete unlinks the task from its Pano docs, so read them first.
	// Best effort: a doc's count is recounted on its next save anyway.
	docIDs, err := c.repository.ListPanoDocIDsOfTask(ctx, uid, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("taskID", taskID).Msg("could not list the task's docs: their counts wait for their next save")
	}
	// Nor can anyone tell who waited on it once the links are gone.
	waiting, err := c.repository.ListWaitingTasks(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("taskID", taskID).Msg("could not list the tasks waiting on a deleted one: open pages show it until they load again")
	}

	// Ahead of the delete, or what waits because of the task could be answered
	// in between.
	if c.turns != nil {
		going, err := c.repository.GetTaskRow(ctx, w.ID, taskID, uid)
		if err != nil {
			return err
		}
		c.turns.TaskGoing(w.ID, modelMapper.FromTaskModelToTaskEntity(going))
	}

	files, err := remove()
	if err != nil {
		return err
	}
	// Its items lose their assignee, so their docs' counts are recounted.
	_, _ = c.syncPanoDocs(ctx, uid, docIDs)
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskDelete,
		WorkspaceID:  w.ID,
		UserID:       uid,
		ResourceType: entity.ResourceTask,
		ResourceID:   taskID,
		Actor:        actor,
	})
	for _, t := range waiting {
		c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: t.WorkspaceID, UserID: t.UserID, ResourceType: entity.ResourceTask, ResourceID: t.ID, Actor: actor})
	}

	c.deleteNamedFiles(ctx, uid, w.ContentID(), files)
	return nil
}

func (c *controller) UpdateMessageMetadata(ctx context.Context, req entity.UpdateMessageMetadataRequest) error {
	// Let's verify task access
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	t, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return err
	}

	b, err := json.Marshal(req.Metadata)
	if err != nil {
		return err
	}

	if err := c.repository.UpdateMessageMetadata(ctx, req.TaskID, req.MessageID, b); err != nil {
		return err
	}
	// A card changed in place, by the person: it carries only the card,
	// since its text was heard when it was written. Another task's message
	// changed nothing.
	if modelMapper.AddOnCard(b) != nil {
		if m, err := c.repository.SystemGetMessage(ctx, req.MessageID); err != nil {
			if !errors.Is(err, base.ErrNotFound) {
				zlog.Error().Err(err).Int64("messageID", req.MessageID).Msg("failed to get message: its change is not heard")
			}
		} else if m.TaskID == req.TaskID {
			c.heardMessage(ctx, t, model.Message{ID: req.MessageID, TaskID: req.TaskID, Sender: "human", Metadata: b})
		}
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMessageUpdate,
		WorkspaceID:  req.WorkspaceID,
		UserID:       uid,
		ResourceType: entity.ResourceMessage,
		ResourceID:   req.MessageID,
		Actor:        entity.ActorHuman,
	})
	return nil
}

func (c *controller) GetAttachment(ctx context.Context, req entity.GetAttachmentRequest) (*entity.GetAttachmentResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()

	// Load task with messages — also verifies the user owns the task (GetTask filters by user_id).
	t, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid)
	if errors.Is(err, base.ErrNotFound) {
		// A card's address keeps naming a workspace that was merged into another.
		var into int64
		if into, err = c.repository.MergedInto(ctx, req.WorkspaceID, uid); err == nil {
			t, err = c.repository.GetTask(ctx, into, req.TaskID, uid)
		}
	}
	if err != nil {
		return nil, err
	}

	lists := []datatypes.JSON{t.Attachments}
	for _, m := range t.Messages {
		lists = append(lists, m.Attachments)
	}
	for _, raw := range lists {
		if len(raw) == 0 {
			continue
		}
		var atts []entity.Attachment
		if json.Unmarshal(raw, &atts) != nil {
			continue
		}
		for _, a := range atts {
			if a.ID != req.AttachmentID {
				continue
			}
			res := &entity.GetAttachmentResponse{Filename: a.Filename, MimeType: a.MimeType, URL: storedlink.Read(a.URL)}
			if req.LinkOnly && a.URL != "" {
				return res, nil
			}
			contentID, err := c.ContentWorkspaceID(ctx, t.WorkspaceID, uid)
			if err != nil {
				return nil, err
			}
			data, err := storage.LoadAttachment(c.storage, t.UserID, contentID, storage.AttachmentRef{TaskID: t.ID, ParentID: t.ParentID, ID: a.ID, Link: a.URL})
			// Only a file that is not there is not found: the app says it is
			// gone for good. A bucket's refusal does not say that.
			if storage.NoFile(err) {
				return nil, base.ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			res.Data = data
			return res, nil
		}
	}

	return nil, base.ErrNotFound
}

// saveAttachments is SaveAttachments, and returns what removes the files it
// stored again, for a write that did not come: never an attachment that came
// with no data and an id of its own, which may be another message's.
func (c *controller) saveAttachments(workspaceID, taskID int64, atts []entity.Attachment) (unsave func(), err error) {
	var stored []int
	for i := range atts {
		if atts[i].Data != "" || atts[i].Raw != nil {
			stored = append(stored, i)
		}
	}
	if err := SaveAttachments(c.storage, c.idgen, workspaceID, taskID, atts); err != nil {
		return nil, err
	}
	return func() {
		for _, i := range stored {
			_ = c.storage.Delete(storage.AttachmentKey(workspaceID, taskID, atts[i].ID))
		}
	}, nil
}

// unsaveIfTaskGone removes the files of a message that failed to be stored
// when its task is gone, which has no message then. Any other failure leaves
// them: one that came as the database committed may have stored the message.
func (c *controller) unsaveIfTaskGone(ctx context.Context, taskID, userID int64, atts []entity.Attachment, unsave func()) {
	if len(atts) == 0 {
		return
	}
	if err := c.repository.CheckTaskOwner(context.WithoutCancel(ctx), taskID, userID); errors.Is(err, base.ErrNotFound) {
		unsave()
	}
}

// decodedSize is how many bytes data, base64, is; as decoding does, it reads
// past the ends of lines.
func decodedSize(data string) int64 {
	data = strings.TrimRight(data, "=\r\n")
	return int64(base64.RawStdEncoding.DecodedLen(len(data) - strings.Count(data, "\n") - strings.Count(data, "\r")))
}

// AttachmentStoredWithin is how long the largest attachment may take to or from
// a bucket: longer on a server that takes larger ones, so none needs a faster line.
func AttachmentStoredWithin() time.Duration {
	return time.Duration(max(entity.AttachmentMaxMB, entity.DefaultAttachmentMaxMB)) * 30 * time.Second / entity.DefaultAttachmentMaxMB
}

// SaveAttachments stores each attachment of a task that carries data, and
// records its size, and its public link when the store makes one. What the
// caller sent of either is dropped: only the store makes links, so nobody can
// plant one. It stores all of them or none: not with one over the limit, and
// when one fails those before it are removed.
func SaveAttachments(store storage.Service, ids idgen.Service, workspaceID, taskID int64, atts []entity.Attachment) error {
	for _, a := range atts {
		size := decodedSize(a.Data)
		if a.Raw != nil {
			size = int64(len(*a.Raw))
		}
		if size > int64(entity.AttachmentMaxBytes()) {
			return &entity.AttachmentTooLargeError{Name: a.Filename, Size: size}
		}
	}
	var stored []string
	for i := range atts {
		atts[i].URL, atts[i].Size = "", 0
		if atts[i].Data != "" || atts[i].Raw != nil {
			// Always generate a server-controlled ID; never trust caller-provided IDs.
			// This prevents slug-keyed files that break the download path.
			atts[i].ID = monoflake.ID(ids.NextID()).String()
			var err error
			if atts[i].Raw != nil {
				atts[i].Size = int64(len(*atts[i].Raw))
				atts[i].URL, err = storage.SaveRawAttachment(store, workspaceID, taskID, atts[i].ID, *atts[i].Raw, atts[i].MimeType)
				atts[i].Raw = nil
			} else {
				atts[i].Size = decodedSize(atts[i].Data)
				atts[i].URL, err = storage.SaveAttachment(store, workspaceID, taskID, atts[i].ID, atts[i].Data, atts[i].MimeType)
			}
			atts[i].Data = "" // clear from metadata
			// One that failed may be there all the same: its answer was lost.
			stored = append(stored, storage.AttachmentKey(workspaceID, taskID, atts[i].ID))
			if err != nil {
				for _, key := range stored {
					_ = store.Delete(key)
				}
				var corrupt base64.CorruptInputError
				if errors.As(err, &corrupt) {
					return entity.ErrAttachmentNotBase64
				}
				zlog.Error().Err(err).Int64("workspaceID", workspaceID).Int64("taskID", taskID).Msg("could not store an attachment")
				return entity.ErrAttachmentNotStored
			}
		}
	}
	return nil
}
func (c *controller) UpdateScheduledTask(ctx context.Context, req entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if m.Status == "paused" {
		return nil, entity.ErrTaskPaused
	}
	if m.Status != "cron" && m.Status != "notstarted" {
		return nil, entity.ErrTaskNotEditable
	}
	// An agent's tool may still empty a title, as it always could.
	if !req.KeepRunSettings && !req.Keep.Title && req.Title == "" {
		return nil, entity.ErrTitleRequired
	}
	if !req.KeepRunSettings && !req.Keep.Assignee && req.Assignee != "" && !agenttask.ValidAssignee(req.Assignee) {
		return nil, entity.ErrInvalidAssignee
	}
	if req.Keep.CronSchedule {
		req.CronSchedule = m.CronSchedule
	}
	// Each run copies the task's allow-all, which was given for one.
	if m.AllowAllCommands && schedule.Repeats(req.CronSchedule) && !schedule.Repeats(m.CronSchedule) {
		if err := c.refuseAllowAll(ctx, m.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}

	var columns []string
	if !req.Keep.CronSchedule && req.CronSchedule != "" {
		if err := validateCronForContext(ctx, req.CronSchedule); err != nil {
			return nil, err
		}
	}
	if schedule.Repeats(req.CronSchedule) && !schedule.Repeats(m.CronSchedule) {
		if err := agenttask.CheckRepeats(ctx, c.repository, modelMapper.FromTaskModelToTaskEntity(m)); err != nil {
			return nil, err
		}
	}
	if !req.Keep.Title {
		m.Title = req.Title
		columns = append(columns, "Title")
	}
	if !req.Keep.Body {
		m.Body = req.Body
		columns = append(columns, "Body")
	}
	var choice entity.Task
	keptChoice := req.KeepRunSettings || req.Keep.Choice
	if !req.KeepRunSettings {
		if !req.Keep.Assignee {
			// What changes hands stops running commands unprompted unless the
			// update says otherwise.
			if req.Keep.AllowAllCommands && req.Assignee != m.Assignee {
				req.Keep.AllowAllCommands, req.AllowAllCommands = false, false
			}
			columns = append(columns, assign(&m, req.Assignee)...)
		}
		if !req.Keep.AllowAllCommands {
			m.AllowAllCommands = req.AllowAllCommands
			columns = append(columns, "AllowAllCommands")
		}
		if !req.Keep.ClearContext {
			m.ClearContext = req.ClearContext
			columns = append(columns, "ClearContext")
		}
	}
	if !keptChoice {
		choice = entity.Task{ChosenAgent: req.ChosenAgent, ChosenModel: req.ChosenModel, ChosenEffort: req.ChosenEffort, ChosenMode: req.ChosenMode}
		c.fileTaskChoice(ctx, &choice)
		putTaskChoice(&m, choice)
		columns = append(columns, "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID")
	}
	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		// The rule again: a task taken up meanwhile is not edited.
		if next.Status != "cron" && next.Status != "notstarted" {
			return nil, entity.ErrTaskNotEditable
		}
		next.UpdatedAt = time.Now()
		switch {
		case req.Keep.CronSchedule:
			return columns, nil
		case req.CronSchedule == "":
			next.Status = "notstarted"
			next.CronSchedule, next.CronDueAt = "", 0
			return append([]string{"Status", "CronSchedule", "CronDueAt"}, columns...), nil
		}
		changed := next.Status != "cron" || next.CronSchedule != req.CronSchedule
		next.Status = "cron"
		next.CronSchedule = req.CronSchedule
		scheduled := []string{"Status", "CronSchedule"}
		// Sent as it was, a schedule keeps when it is due, or was missed.
		if changed {
			next.CronDueAt = schedule.DueAt(req.CronSchedule, time.Now())
			scheduled = append(scheduled, "CronDueAt")
		}
		return append(scheduled, columns...), nil
	}, func(next model.Task, columns []string) (model.Task, error) {
		return c.repository.UpdateTask(ctx, next, columns...)
	})
	if err != nil {
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:        entity.ActionTaskUpdate,
		WorkspaceID:   updated.WorkspaceID,
		UserID:        updated.UserID,
		ResourceType:  entity.ResourceTask,
		ResourceID:    updated.ID,
		Actor:         entity.ActorHuman,
		StatusChanged: updated.StatusChanged,
	})
	task := modelMapper.FromTaskModelToTaskEntity(updated)
	if keptChoice {
		// Best effort: the change is written, and the names only describe it.
		named := []entity.Task{task}
		_ = c.nameTaskChoices(ctx, named)
		task = named[0]
	} else {
		takeTaskChoice(&task, choice)
	}
	return &entity.UpdateScheduledTaskResponse{Task: task}, nil
}

// ValidTaskStatuses is every status a task may be moved to.
//
// Exported because it is also what the MCP tool schemas advertise to agents,
// and those are struct tags — which the compiler will not let us build from a
// slice, so they have to repeat the list by hand. This is the list they are
// tested against (see TestToolSchemaEnumsMatchTheValidators), so the copy in a
// tag cannot drift from what the server actually accepts. It has: an agent was
// once told it could use `done` and `failed`, neither of which validates, and
// never told about `blocked`, which is how it asks a human for help.
var ValidTaskStatuses = agenttask.Statuses

// ValidTaskResponseActions is every action RespondToTask accepts. Kept here
// beside the statuses, and tested against the tool schema, for the same reason.
//
// Note `reject` rather than `deny`: the schema advertised `deny` for a while,
// which the switch in RespondToTask has never handled.
var ValidTaskResponseActions = []string{
	"allow",
	"allow_all",
	"reject",
	"text",
}

// asItStands writes m as decide makes it of the status it has. A change that
// gets in first has it decided again, of the status that change left.
func (c *controller) asItStands(ctx context.Context, m model.Task, decide func(*model.Task) ([]string, error), write func(model.Task, []string) (model.Task, error)) (model.Task, error) {
	for tries := 0; ; tries++ {
		next := m
		next.IfStatus = m.Status
		columns, err := decide(&next)
		if err != nil {
			return model.Task{}, err
		}
		updated, err := write(next, columns)
		if errors.Is(err, base.ErrOtherOngoing) {
			// Named, unless it has moved on since. This one counts by the status
			// it has, not the one refused.
			refused := next
			refused.Status = m.Status
			if err := c.anotherOngoing(ctx, refused, next.UserID); err != nil {
				return model.Task{}, err
			}
			return model.Task{}, entity.ErrAnotherTaskOngoing
		}
		if !errors.Is(err, base.ErrVersionConflict) || tries == 3 {
			return updated, err
		}
		now, err := c.repository.GetTaskRow(ctx, m.WorkspaceID, m.ID, m.UserID)
		if err != nil {
			return model.Task{}, err
		}
		// What decide reads.
		m.Status, m.Assignee, m.CronSchedule = now.Status, now.Assignee, now.CronSchedule
	}
}

// anotherOngoing refuses task while another of its workspace is ongoing,
// naming the one that changed last. It lists ongoing tasks alone: a list of
// every task holds only the newest 100.
func (c *controller) anotherOngoing(ctx context.Context, task model.Task, uid int64) error {
	filter := base.TaskFilter{WorkspaceID: task.WorkspaceID, Status: []string{"ongoing"}, Limit: 2}
	tasks, err := c.repository.ListTasks(ctx, filter, uid)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(tasks, func(t model.Task) bool { return t.ID != task.ID })
	if i < 0 {
		return nil
	}
	// The refusal stands without its count.
	ongoing, err := c.repository.CountTasks(ctx, filter, uid)
	if err != nil {
		zlog.Warn().Err(err).Int64("taskID", task.ID).Msg("could not count the ongoing tasks: the refusal names one alone")
	}
	// The count holds the named task, and task's own if it is ongoing already.
	more := ongoing - 1
	if task.Status == "ongoing" {
		more--
	}
	return &entity.OngoingTaskError{WorkspaceID: task.WorkspaceID, TaskID: tasks[i].ID, Title: tasks[i].Title, More: max(more, 0)}
}

func isValidTaskStatus(status string) bool {
	return slices.Contains(ValidTaskStatuses, status)
}

func validateCronForContext(ctx context.Context, cronSchedule string) error {
	if auth.ContextHasAudience(ctx, auth.ActorHumanAudience) {
		return schedule.ValidateCronSyntax(cronSchedule)
	}
	return schedule.ValidateCronGranularity(cronSchedule)
}

func (c *controller) GetGlobalTaskStats(ctx context.Context, userID string) (*entity.GlobalTaskStatsResponse, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	pending, scheduled, err := c.repository.GetGlobalTaskStats(ctx, uid)
	if err != nil {
		return nil, err
	}
	return &entity.GlobalTaskStatsResponse{PendingTasks: pending, ScheduledTasks: scheduled}, nil
}

// taskOverviewSize is how many tasks the workspaces page shows on a card.
const taskOverviewSize = 4

func (c *controller) GetTaskOverview(ctx context.Context, userID string) (*entity.GetTaskOverviewResponse, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	counts, err := c.repository.GetTaskCountsByWorkspace(ctx, uid)
	if err != nil {
		return nil, err
	}
	tasks, err := c.repository.ListTaskPreviews(ctx, uid, taskOverviewSize)
	if err != nil {
		return nil, err
	}
	previews := map[int64][]entity.TaskPreview{}
	for _, t := range tasks {
		previews[t.WorkspaceID] = append(previews[t.WorkspaceID], entity.TaskPreview{
			ID:           t.ID,
			WorkspaceID:  t.WorkspaceID,
			Title:        t.Title,
			Status:       t.Status,
			Assignee:     t.Assignee,
			CronSchedule: t.CronSchedule,
			CronDueAt:    t.CronDueAt,
			CreatedAt:    t.CreatedAt,
			UpdatedAt:    t.UpdatedAt,
		})
	}
	res := &entity.GetTaskOverviewResponse{Workspaces: make([]entity.WorkspaceTaskOverview, 0, len(counts))}
	for id, n := range counts {
		res.Workspaces = append(res.Workspaces, entity.WorkspaceTaskOverview{WorkspaceID: id, Counts: n, Tasks: previews[id]})
	}
	sort.Slice(res.Workspaces, func(i, j int) bool { return res.Workspaces[i].WorkspaceID < res.Workspaces[j].WorkspaceID })
	return res, nil
}

func (c *controller) GetWorkspaceTaskCounts(ctx context.Context, req entity.GetWorkspaceTaskCountsRequest) (map[string]int64, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if req.WithForks {
		return c.repository.GetTaskCountsWithForks(ctx, req.WorkspaceID, uid)
	}
	return c.repository.GetWorkspaceTaskCountsByCategory(ctx, req.WorkspaceID, uid)
}
