// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

func FromHTTPRequestToCreateTaskRequestEntity(c fiber.Ctx) *entity.CreateTaskRequest {
	var payload view.CreateTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	// No title is fine: the controller calls the task Untitled.
	blockers, ok := FromTaskIDViewsToTaskIDs(payload.BlockerTaskIDs)
	if workspaceID == 0 || payload.Task.CreatedBy == "" || !ok {
		return nil
	}

	var entityAttachments []entity.Attachment
	if len(payload.Task.Attachments) > 0 {
		for _, a := range payload.Task.Attachments {
			entityAttachments = append(entityAttachments, entity.Attachment{
				Filename: a.Filename,
				MimeType: a.MimeType,
				Data:     a.Data,
			})
		}
	}

	return &entity.CreateTaskRequest{
		Task: entity.Task{
			WorkspaceID:      workspaceID,
			CreatedBy:        payload.Task.CreatedBy,
			Assignee:         payload.Task.Assignee,
			Title:            payload.Task.Title,
			Body:             payload.Task.Body,
			Status:           payload.Task.Status,
			Attachments:      entityAttachments,
			CronSchedule:     payload.Task.CronSchedule,
			SortOrder:        payload.Task.SortOrder,
			AllowAllCommands: payload.Task.AllowAllCommands,
			ClearContext:     payload.Task.ClearContext,
			ChosenAgent:      payload.Task.ChosenAgent,
			ChosenModel:      payload.Task.ChosenModel,
			ChosenEffort:     payload.Task.ChosenEffort,
			ChosenMode:       payload.Task.ChosenMode,
			EventID:          monoflake.IDFromBase62(payload.Task.EventID).Int64(),
			WorkflowID:       monoflake.IDFromBase62(payload.Task.WorkflowID).Int64(),
			BlockerTaskIDs:   blockers,
		},
		PanoDocID: monoflake.IDFromBase62(payload.PanoDocID).Int64(),
	}
}

func FromCreateTaskResponseEntityToHTTPResponse(rs *entity.CreateTaskResponse) []byte {
	payload, _ := json.Marshal(view.CreateTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToGetTaskRequestEntity(c fiber.Ctx) *entity.GetTaskRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.GetTaskRequest{WorkspaceID: workspaceID, TaskID: taskID}
}

func FromHTTPRequestToListTaskToolCallsRequestEntity(c fiber.Ctx) *entity.ListTaskToolCallsRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	var before int64
	if s := c.Query("before"); s != "" {
		if before = monoflake.IDFromBase62(s).Int64(); before == 0 {
			return nil
		}
	}
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.ListTaskToolCallsRequest{WorkspaceID: workspaceID, TaskID: taskID, Before: before, Limit: fiber.Query[int](c, "limit", 0)}
}

func FromHTTPRequestToGetTaskPlanRequestEntity(c fiber.Ctx) *entity.GetTaskPlanRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.GetTaskPlanRequest{WorkspaceID: workspaceID, TaskID: taskID}
}

func FromGetTaskPlanResponseEntityToHTTPResponse(rs *entity.GetTaskPlanResponse) []byte {
	var out view.GetTaskPlanResponse
	if p := rs.Plan; p != nil {
		out.Plan = &view.TaskPlan{
			ID: monoflake.ID(p.ID).String(), Content: p.Content, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		}
	}
	payload, _ := json.Marshal(out)
	return payload
}

// FromTaskPlanEntityToUpdatedView is the taskPlan.updated event for a task's
// plan, or for its withdrawal when p is nil.
func FromTaskPlanEntityToUpdatedView(workspaceID, taskID int64, p *entity.TaskPlan) view.TaskPlanUpdated {
	ev := view.TaskPlanUpdated{WorkspaceID: monoflake.ID(workspaceID).String(), TaskID: monoflake.ID(taskID).String()}
	if p != nil {
		ev.Plan = &view.TaskPlan{
			ID: monoflake.ID(p.ID).String(), Content: p.Content, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		}
	}
	return ev
}

func FromListTaskToolCallsResponseEntityToHTTPResponse(rs *entity.ListTaskToolCallsResponse) []byte {
	payload, _ := json.Marshal(view.ListTaskToolCallsResponse{ToolCalls: fromEntityToolCallsToView(rs.ToolCalls)})
	return payload
}

func FromGetTaskResponseEntityToHTTPResponse(rs *entity.GetTaskResponse) []byte {
	v := fromGetTaskResponseEntityToView(rs)
	v.UpdatesKeepOmitted = true
	payload, _ := json.Marshal(v)
	return payload
}

// FromGetTaskResponseEntityToMCPResponse answers the supervisor's task get:
// the task, with whether it awaits a reply.
func FromGetTaskResponseEntityToMCPResponse(rs *entity.GetTaskResponse, state entity.TaskReplyState) []byte {
	payload, _ := json.Marshal(view.SupervisorGetTaskResponse{
		GetTaskResponse: fromGetTaskResponseEntityToView(rs),
		Task:            fromTaskEntityToSupervisorView(rs.Task, state),
	})
	return payload
}

// FromListTasksResponseEntityToMCPResponse answers the supervisor's task list
// and listAll: each task with its state, states[i] being rs.Tasks[i]'s.
func FromListTasksResponseEntityToMCPResponse(rs *entity.ListTasksResponse, states []entity.TaskReplyState) []byte {
	tasks := make([]view.SupervisorTask, len(rs.Tasks))
	for i, t := range rs.Tasks {
		tasks[i] = fromTaskEntityToSupervisorView(t, states[i])
	}
	payload, _ := json.Marshal(view.SupervisorListTasksResponse{Tasks: tasks})
	return payload
}

// FromListTasksResponseEntityToTaskListMCPResponse answers the supervisor's
// task list and listAll unless they ask for includeBody: each task's state,
// without its body; states[i] is rs.Tasks[i]'s.
func FromListTasksResponseEntityToTaskListMCPResponse(rs *entity.ListTasksResponse, states []entity.TaskReplyState) []byte {
	tasks := make([]view.SupervisorTaskListItem, len(rs.Tasks))
	for i, t := range rs.Tasks {
		tasks[i] = view.SupervisorTaskListItem{
			ID:            monoflake.ID(t.ID).String(),
			WorkspaceID:   monoflake.ID(t.WorkspaceID).String(),
			Title:         t.Title,
			Status:        t.Status,
			Assignee:      t.Assignee,
			CreatedAt:     t.CreatedAt,
			UpdatedAt:     t.UpdatedAt,
			LastMessageBy: states[i].LastMessageBy,
			AwaitingReply: states[i].AwaitingReply,
			CronSchedule:  t.CronSchedule,
			MissedAt:      schedule.Missed(t.Status, t.CronSchedule, t.CronDueAt, time.Now()),
		}
		if !states[i].LastMessageAt.IsZero() {
			tasks[i].LastMessageAt = &states[i].LastMessageAt
		}
	}
	payload, _ := json.Marshal(view.SupervisorTaskListResponse{Tasks: tasks})
	return payload
}

func fromTaskEntityToSupervisorView(t entity.Task, state entity.TaskReplyState) view.SupervisorTask {
	v := view.SupervisorTask{
		Task:          FromEntityTaskToView(t),
		AwaitingReply: state.AwaitingReply,
		LastMessageBy: state.LastMessageBy,
	}
	if !state.LastMessageAt.IsZero() {
		v.LastMessageAt = &state.LastMessageAt
	}
	return v
}

func fromGetTaskResponseEntityToView(rs *entity.GetTaskResponse) view.GetTaskResponse {
	transitions := make([]view.TaskStateTransition, len(rs.StateTransitions))
	for i, tr := range rs.StateTransitions {
		transitions[i] = view.TaskStateTransition{
			FromState:  tr.FromState,
			ToState:    tr.ToState,
			ByUserID:   personID(tr.ByUserID),
			Agent:      tr.Agent,
			AgentModel: tr.AgentModel,
			CreatedAt:  tr.CreatedAt,
		}
	}
	var docs []view.TaskPanoDoc
	for _, d := range rs.PanoDocs {
		docs = append(docs, view.TaskPanoDoc{ID: monoflake.ID(d.ID).String(), Title: d.Title})
	}
	var draft *view.AgentDraft
	if d := rs.AgentDraft; d != nil {
		draft = &view.AgentDraft{Turn: d.Turn, Text: d.Text, Thought: d.Thought}
	}
	return view.GetTaskResponse{
		Task:             FromEntityTaskToView(rs.Task),
		StateTransitions: transitions,
		PanoDocs:         docs,
		BlockedBy:        fromTaskBlockerEntitiesToViews(rs.BlockedBy),
		Blocks:           fromTaskBlockerEntitiesToViews(rs.Blocks),
		AgentDraft:       draft,
		Timing: view.TaskTiming{
			StartedAt:           rs.Timing.StartedAt,
			ClosedAt:            rs.Timing.ClosedAt,
			StartToCloseSeconds: rs.Timing.StartToCloseSeconds,
			BlockedSeconds:      rs.Timing.BlockedSeconds,
			NeedsInputSeconds:   rs.Timing.NeedsInputSeconds,
			WorkedSeconds:       rs.Timing.WorkedSeconds,
		},
	}
}

// FromTaskEntityToTaskSummaryMCPResponse answers a supervisor's task action
// that changed t; messageID, when not 0, is the message a reply posted.
func FromTaskEntityToTaskSummaryMCPResponse(t entity.Task, messageID int64) []byte {
	res := view.TaskSummaryResponse{Task: view.TaskSummary{
		ID:          monoflake.ID(t.ID).String(),
		WorkspaceID: monoflake.ID(t.WorkspaceID).String(),
		Title:       t.Title,
		Status:      t.Status,
		Assignee:    t.Assignee,
		UpdatedAt:   t.UpdatedAt,
	}}
	if messageID != 0 {
		res.MessageID = monoflake.ID(messageID).String()
	}
	payload, _ := json.Marshal(res)
	return payload
}

// FromTaskEntityToTaskMessagesMCPResponse answers the supervisor's task
// messages: msgs, already chosen from t's, and total, how many matched before
// the limit, which cut the oldest.
func FromTaskEntityToTaskMessagesMCPResponse(t entity.Task, msgs []entity.Message, total int) []byte {
	res := view.TaskMessagesResponse{
		Status:    t.Status,
		UpdatedAt: t.UpdatedAt,
		Total:     total,
		HasMore:   total > len(msgs),
		Messages:  fromMessageEntitiesToTaskMessageViews(msgs),
	}
	payload, _ := json.Marshal(res)
	return payload
}

// FromTaskChangeEntitiesToTaskChangesMCPResponse answers the supervisor's
// task changes: changes, and now, the time to ask about next; hasMore says
// the limit cut the list.
func FromTaskChangeEntitiesToTaskChangesMCPResponse(now time.Time, hasMore bool, changes []entity.TaskChange) []byte {
	res := view.TaskChangesResponse{Now: now, HasMore: hasMore, Changes: make([]view.TaskChange, len(changes))}
	for i, c := range changes {
		res.Changes[i] = view.TaskChange{
			TaskID:             monoflake.ID(c.TaskID).String(),
			WorkspaceID:        monoflake.ID(c.WorkspaceID).String(),
			Title:              c.Title,
			Status:             c.Status,
			NewMessages:        c.NewMessages,
			LastMessageBy:      c.LastMessageBy,
			LastMessagePreview: c.LastMessagePreview,
			AwaitingReply:      c.AwaitingReply,
		}
		if !c.StatusChangedAt.IsZero() {
			res.Changes[i].StatusChangedAt = &c.StatusChangedAt
		}
	}
	payload, _ := json.Marshal(res)
	return payload
}

// FromTaskEntityToTaskResourceMCPResponse is a task as the supervisor's task
// resource reads it, with msgs, the end of its conversation.
func FromTaskEntityToTaskResourceMCPResponse(t entity.Task, msgs []entity.Message, awaitingReply bool) []byte {
	payload, _ := json.Marshal(view.TaskResource{
		ID:            monoflake.ID(t.ID).String(),
		WorkspaceID:   monoflake.ID(t.WorkspaceID).String(),
		Title:         t.Title,
		Status:        t.Status,
		UpdatedAt:     t.UpdatedAt,
		AwaitingReply: awaitingReply,
		Messages:      fromMessageEntitiesToTaskMessageViews(msgs),
	})
	return payload
}

func fromMessageEntitiesToTaskMessageViews(msgs []entity.Message) []view.TaskMessage {
	out := make([]view.TaskMessage, len(msgs))
	for i, m := range msgs {
		meta, _ := m.Metadata.(map[string]any)
		out[i] = view.TaskMessage{
			ID:        monoflake.ID(m.ID).String(),
			CreatedAt: m.CreatedAt,
			Sender:    m.Sender,
			Text:      m.Text,
			UI:        meta["ui"] == true,
		}
		for _, a := range m.Attachments {
			out[i].Attachments = append(out[i].Attachments, a.Filename)
		}
	}
	return out
}

func FromHTTPRequestToListTasksRequestEntity(c fiber.Ctx) *entity.ListTasksRequest {
	var workspaceID int64
	if idParam := c.Params("id"); idParam != "" {
		workspaceID = monoflake.IDFromBase62(idParam).Int64()
		if workspaceID == 0 {
			return nil
		}
	}

	statusStr := c.Query("status")
	var status []string
	if statusStr != "" {
		status = strings.Split(statusStr, ",")
	}

	limitStr := c.Query("limit")
	limit := 10 // default limit
	if limitStr != "" {
		limit, _ = strconv.Atoi(limitStr)
		if limit <= 0 {
			limit = 10
		}
	}
	if limit > 50 {
		limit = 50
	}
	offset, _ := strconv.Atoi(c.Query("offset"))

	return &entity.ListTasksRequest{
		WorkspaceID:     workspaceID,
		WithForks:       c.Query("withForks") == "true",
		CreatedBy:       c.Query("created_by"),
		Status:          status,
		Filter:          c.Query("filter"),
		Limit:           limit,
		Offset:          offset,
		PreloadMessages: true,
		PreloadAgents:   true,
		WithPaused:      true,
	}
}

func FromListTasksResponseEntityToHTTPResponse(rs *entity.ListTasksResponse) []byte {
	tasks := make([]view.Task, len(rs.Tasks))
	for i, t := range rs.Tasks {
		tasks[i] = FromEntityTaskToView(t)
	}
	payload, _ := json.Marshal(view.ListTasksResponse{Tasks: tasks})
	return payload
}

func FromGetTaskOverviewResponseEntityToHTTPResponse(rs *entity.GetTaskOverviewResponse) []byte {
	workspaces := make([]view.WorkspaceTaskOverview, len(rs.Workspaces))
	for i, w := range rs.Workspaces {
		tasks := make([]view.TaskPreview, len(w.Tasks))
		for j, t := range w.Tasks {
			tasks[j] = view.TaskPreview{
				ID:           monoflake.ID(t.ID).String(),
				WorkspaceID:  monoflake.ID(t.WorkspaceID).String(),
				Title:        t.Title,
				Status:       t.Status,
				Assignee:     t.Assignee,
				CronSchedule: t.CronSchedule,
				MissedAt:     schedule.Missed(t.Status, t.CronSchedule, t.CronDueAt, time.Now()),
				CreatedAt:    t.CreatedAt,
				UpdatedAt:    t.UpdatedAt,
			}
		}
		workspaces[i] = view.WorkspaceTaskOverview{
			WorkspaceID: monoflake.ID(w.WorkspaceID).String(),
			Counts:      w.Counts,
			Tasks:       tasks,
		}
	}
	payload, _ := json.Marshal(view.GetTaskOverviewResponse{Workspaces: workspaces})
	return payload
}

// maxClientKey is the length of the column a message's key is kept in.
const maxClientKey = 64

func FromHTTPRequestToRespondToTaskRequestEntity(c fiber.Ctx) *entity.RespondToTaskRequest {
	var payload view.RespondToTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 || payload.Response.Action == "" || len(payload.Response.ClientKey) > maxClientKey {
		return nil
	}
	var entityAttachments []entity.Attachment
	for _, a := range payload.Response.Attachments {
		entityAttachments = append(entityAttachments, entity.Attachment{
			ID:       a.ID,
			Filename: a.Filename,
			MimeType: a.MimeType,
			Data:     a.Data,
		})
	}

	return &entity.RespondToTaskRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Action:      payload.Response.Action,
		Text:        payload.Response.Text,
		Attachments: entityAttachments,
		ClientKey:   payload.Response.ClientKey,
	}
}

func FromHTTPRequestToSendHeldMessageRequestEntity(c fiber.Ctx) *entity.SendHeldMessageRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	messageID := monoflake.IDFromBase62(c.Params("messageID")).Int64()
	if workspaceID == 0 || taskID == 0 || messageID == 0 {
		return nil
	}
	return &entity.SendHeldMessageRequest{WorkspaceID: workspaceID, TaskID: taskID, MessageID: messageID}
}

func FromSendHeldMessageResponseEntityToHTTPResponse(rs *entity.SendHeldMessageResponse) []byte {
	payload, _ := json.Marshal(view.RespondToTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToForkTaskRequestEntity(c fiber.Ctx) *entity.ForkTaskRequest {
	var payload view.ForkTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	messageID := monoflake.IDFromBase62(payload.MessageID).Int64()
	if workspaceID == 0 || taskID == 0 || messageID == 0 {
		return nil
	}
	return &entity.ForkTaskRequest{WorkspaceID: workspaceID, TaskID: taskID, MessageID: messageID}
}

func FromForkTaskResponseEntityToHTTPResponse(rs *entity.ForkTaskResponse) []byte {
	payload, _ := json.Marshal(view.ForkTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromRespondToTaskResponseEntityToHTTPResponse(rs *entity.RespondToTaskResponse) []byte {
	payload, _ := json.Marshal(view.RespondToTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToUpdateTaskStatusRequestEntity(c fiber.Ctx) *entity.UpdateTaskStatusRequest {
	var payload view.UpdateTaskStatusRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 || payload.Status.Value == "" {
		return nil
	}
	return &entity.UpdateTaskStatusRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Status:      payload.Status.Value,
	}
}

func FromUpdateTaskStatusResponseEntityToHTTPResponse(rs *entity.UpdateTaskStatusResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskStatusResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToUpdateTaskOrderRequestEntity(c fiber.Ctx) *entity.UpdateTaskOrderRequest {
	var payload view.UpdateTaskOrderRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.UpdateTaskOrderRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		SortOrder:   payload.Order.Value,
	}
}

func FromUpdateTaskOrderResponseEntityToHTTPResponse(rs *entity.UpdateTaskOrderResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskOrderResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToUpdateTaskAssigneeRequestEntity(c fiber.Ctx) *entity.UpdateTaskAssigneeRequest {
	var payload view.UpdateTaskAssigneeRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 || payload.Assignee.Value == "" {
		return nil
	}
	return &entity.UpdateTaskAssigneeRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Assignee:    payload.Assignee.Value,
	}
}

func FromUpdateTaskAssigneeResponseEntityToHTTPResponse(rs *entity.UpdateTaskAssigneeResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskAssigneeResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToHandOffTaskRequestEntity(c fiber.Ctx) *entity.HandOffTaskRequest {
	var payload view.HandOffTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.HandOffTaskRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Agent:       payload.Agent,
		Model:       payload.Model,
		Effort:      payload.Effort,
		Text:        payload.Text,
	}
}

func FromHandOffTaskResponseEntityToHTTPResponse(rs *entity.HandOffTaskResponse) []byte {
	payload, _ := json.Marshal(view.HandOffTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToUpdateTaskTitleRequestEntity(c fiber.Ctx) *entity.UpdateTaskTitleRequest {
	var payload view.UpdateTaskTitleRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	title := strings.TrimSpace(payload.Title.Value)
	if workspaceID == 0 || taskID == 0 || title == "" {
		return nil
	}
	return &entity.UpdateTaskTitleRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Title:       title,
	}
}

func FromUpdateTaskTitleResponseEntityToHTTPResponse(rs *entity.UpdateTaskTitleResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskTitleResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToMoveTaskRequestEntity(c fiber.Ctx) *entity.MoveTaskRequest {
	var payload view.MoveTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	destinationWorkspaceID := monoflake.IDFromBase62(payload.Workspace.Value).Int64()
	if workspaceID == 0 || taskID == 0 || destinationWorkspaceID == 0 {
		return nil
	}
	return &entity.MoveTaskRequest{
		WorkspaceID:            workspaceID,
		TaskID:                 taskID,
		DestinationWorkspaceID: destinationWorkspaceID,
	}
}

func FromMoveTaskResponseEntityToHTTPResponse(rs *entity.MoveTaskResponse) []byte {
	payload, _ := json.Marshal(view.MoveTaskResponse{Task: FromEntityTaskToView(rs.Task), TurnGoesOn: rs.TurnGoesOn})
	return payload
}

func FromHTTPRequestToUpdateTaskAllowAllCommandsRequestEntity(c fiber.Ctx) *entity.UpdateTaskAllowAllCommandsRequest {
	var payload view.UpdateTaskAllowAllCommandsRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.UpdateTaskAllowAllCommandsRequest{
		WorkspaceID:      workspaceID,
		TaskID:           taskID,
		AllowAllCommands: payload.AllowAll.Value,
	}
}

func FromUpdateTaskAllowAllCommandsResponseEntityToHTTPResponse(rs *entity.UpdateTaskAllowAllCommandsResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskAllowAllCommandsResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromUpdateTaskBodyResponseEntityToHTTPResponse(rs *entity.UpdateTaskBodyResponse) []byte {
	payload, _ := json.Marshal(view.UpdateTaskBodyResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToReplyToTaskRequestEntity(c fiber.Ctx) *entity.ReplyToTaskRequest {
	var payload view.ReplyToTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 || payload.Reply.Text == "" {
		return nil
	}
	var entityAttachments []entity.Attachment
	for _, a := range payload.Reply.Attachments {
		entityAttachments = append(entityAttachments, entity.Attachment{
			ID:       a.ID,
			Filename: a.Filename,
			MimeType: a.MimeType,
			Data:     a.Data,
		})
	}

	return &entity.ReplyToTaskRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Text:        payload.Reply.Text,
		Attachments: entityAttachments,
	}
}

func FromReplyToTaskResponseEntityToHTTPResponse(rs *entity.ReplyToTaskResponse) []byte {
	payload, _ := json.Marshal(view.ReplyToTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToSendA2uiActionRequestEntity(c fiber.Ctx) *entity.SendA2uiActionRequest {
	var payload view.A2uiActionRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	messageID := monoflake.IDFromBase62(payload.MessageID).Int64()
	if workspaceID == 0 || taskID == 0 || messageID == 0 || payload.SurfaceID == "" || payload.Name == "" || payload.SourceComponentID == "" {
		return nil
	}
	dataModel, ok := cardDataModel(payload.DataModel)
	if !ok {
		return nil
	}
	return &entity.SendA2uiActionRequest{
		WorkspaceID:       workspaceID,
		TaskID:            taskID,
		MessageID:         messageID,
		SurfaceID:         payload.SurfaceID,
		Name:              payload.Name,
		SourceComponentID: payload.SourceComponentID,
		Context:           payload.Context,
		UserMessage:       payload.UserMessage,
		DataModel:         dataModel,
	}
}

// cardDataModel is a click's data model: none when left out or null, else
// it must be a JSON object.
func cardDataModel(raw json.RawMessage) (json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	return raw, raw[0] == '{'
}

func FromSendA2uiActionResponseEntityToHTTPResponse(rs *entity.SendA2uiActionResponse) []byte {
	payload, _ := json.Marshal(view.A2uiActionResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

func FromHTTPRequestToDeleteTaskRequestEntity(c fiber.Ctx) *entity.DeleteTaskRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	return &entity.DeleteTaskRequest{WorkspaceID: workspaceID, TaskID: taskID}
}

func FromEntityTaskToView(t entity.Task) view.Task {
	var workspaceID string
	if t.WorkspaceID != 0 {
		workspaceID = monoflake.ID(t.WorkspaceID).String()
	}
	res := view.Task{
		ID:               monoflake.ID(t.ID).String(),
		CreatedAt:        t.CreatedAt,
		UpdatedAt:        t.UpdatedAt,
		WorkspaceID:      workspaceID,
		CreatedBy:        t.CreatedBy,
		Assignee:         t.Assignee,
		Status:           t.Status,
		Title:            t.Title,
		Body:             t.Body,
		Response:         t.Response,
		ReplyText:        t.ReplyText,
		Attachments:      fromEntityAttachmentsToView(t.Attachments),
		Messages:         fromEntityMessagesToView(t.Messages),
		ToolCalls:        fromEntityToolCallsToView(t.ToolCalls),
		ToolCallCount:    t.ToolCallCount,
		CronSchedule:     t.CronSchedule,
		MissedAt:         schedule.Missed(t.Status, t.CronSchedule, t.CronDueAt, time.Now()),
		SortOrder:        t.SortOrder,
		AllowAllCommands: t.AllowAllCommands,
		ClearContext:     t.ClearContext,
		Agent:            t.Agent,
		AgentModel:       t.AgentModel,
		AgentEffort:      t.AgentEffort,
		ChosenAgent:      t.ChosenAgent,
		ChosenModel:      t.ChosenModel,
		ChosenEffort:     t.ChosenEffort,
		ChosenMode:       t.ChosenMode,
	}
	if t.Timing != nil {
		res.Timing = &view.TaskListTiming{WorkedSeconds: t.Timing.WorkedSeconds, WorkingSince: t.Timing.WorkingSince, StatusSince: t.Timing.StatusSince}
	}
	if t.ParentID != 0 {
		res.ParentID = monoflake.ID(t.ParentID).String()
	}
	if t.EventID != 0 {
		res.EventID = monoflake.ID(t.EventID).String()
	}
	// Both are needed to label the task: a workflow choice also sets EventID to
	// that workflow's start event, so the id alone cannot say which was picked.
	if t.WorkflowID != 0 {
		res.WorkflowID = monoflake.ID(t.WorkflowID).String()
	}
	res.CompletionTriggerType = t.CompletionTriggerType
	if t.CreatedByWorkspaceID != 0 {
		res.CreatedByWorkspaceID = monoflake.ID(t.CreatedByWorkspaceID).String()
	}
	res.CreatedByUserID = personID(t.CreatedByUserID)
	res.AgentNote = t.AgentNote
	res.WaitingOn = t.WaitingOn
	return res
}

func fromEntityToolCallsToView(tcs []entity.ToolCall) []view.ToolCall {
	res := make([]view.ToolCall, len(tcs))
	for i, tc := range tcs {
		res[i] = view.ToolCall{
			ID:           monoflake.ID(tc.ID).String(),
			CreatedAt:    tc.CreatedAt,
			TaskID:       monoflake.ID(tc.TaskID).String(),
			ToolName:     tc.ToolName,
			Description:  tc.Description,
			InputPreview: tc.InputPreview,
			Status:       tc.Status,
			Output:       tc.Output,
		}
	}
	return res
}

func fromEntityMessagesToView(msgs []entity.Message) []view.Message {
	res := make([]view.Message, len(msgs))
	for i, m := range msgs {
		res[i] = view.Message{
			ID:          monoflake.ID(m.ID).String(),
			CreatedAt:   m.CreatedAt,
			TaskID:      monoflake.ID(m.TaskID).String(),
			UserID:      monoflake.ID(m.UserID).String(),
			Sender:      m.Sender,
			ByUserID:    personID(m.ByUserID),
			Text:        m.Text,
			Attachments: fromEntityAttachmentsToView(m.Attachments),
			Metadata:    m.Metadata,
			Agent:       m.Agent,
			AgentModel:  m.AgentModel,
			AgentEffort: m.AgentEffort,
			ClientKey:   m.ClientKey,

			WaitsForAgent: m.WaitsForAgent,
			NotDelivered:  m.NotDelivered,
		}
	}
	return res
}

func fromEntityAttachmentsToView(atts []entity.Attachment) []view.Attachment {
	res := make([]view.Attachment, len(atts))
	for i, a := range atts {
		res[i] = view.Attachment{
			ID:       a.ID,
			Filename: a.Filename,
			MimeType: a.MimeType,
			Data:     a.Data,
			URL:      a.URL,
		}
	}
	return res
}

// FromToolCallEntityToUpdatedView is the toolCall.updated event for a call.
func FromToolCallEntityToUpdatedView(workspaceID int64, tc entity.ToolCall) view.ToolCallUpdated {
	return view.ToolCallUpdated{
		WorkspaceID: monoflake.ID(workspaceID).String(),
		ToolCall:    fromEntityToolCallsToView([]entity.ToolCall{tc})[0],
	}
}

// FromTaskEntityToEventView is a task as a live event carries it: as the API
// returns it, but with each message's metadata exactly as stored, and null
// when it has none. A page keeps what an event sends, so re-encoding it here
// would reorder its keys, round its numbers and drop the null.
func FromTaskEntityToEventView(t entity.Task) view.Task {
	v := FromEntityTaskToView(t)
	for i, m := range t.Messages {
		v.Messages[i].Metadata = json.RawMessage(m.MetadataJSON)
	}
	return v
}
func FromHTTPRequestToUpdateScheduledTaskRequestEntity(c fiber.Ctx) *entity.UpdateScheduledTaskRequest {
	var payload view.UpdateScheduledTaskRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID == 0 || taskID == 0 {
		return nil
	}
	rq := &entity.UpdateScheduledTaskRequest{WorkspaceID: workspaceID, TaskID: taskID}
	task := payload.Task
	var keep entity.KeptSchedule
	keep.Title = leftOut(&rq.Title, task.Title)
	keep.Body = leftOut(&rq.Body, task.Body)
	keep.Assignee = leftOut(&rq.Assignee, task.Assignee)
	keep.CronSchedule = leftOut(&rq.CronSchedule, task.CronSchedule)
	keep.AllowAllCommands = leftOut(&rq.AllowAllCommands, task.AllowAllCommands)
	keep.ClearContext = leftOut(&rq.ClearContext, task.ClearContext)
	agent := leftOut(&rq.ChosenAgent, task.ChosenAgent)
	model := leftOut(&rq.ChosenModel, task.ChosenModel)
	effort := leftOut(&rq.ChosenEffort, task.ChosenEffort)
	mode := leftOut(&rq.ChosenMode, task.ChosenMode)
	keep.Choice = agent && model && effort && mode
	if payload.KeepOmitted {
		rq.Keep = keep
	} else if rq.Title == "" {
		return nil
	}
	return rq
}

func FromUpdateScheduledTaskResponseEntityToHTTPResponse(rs *entity.UpdateScheduledTaskResponse) []byte {
	payload, _ := json.Marshal(view.UpdateScheduledTaskResponse{Task: FromEntityTaskToView(rs.Task)})
	return payload
}

// personID is a person's id as the API gives it, "" for none.
func personID(id int64) string {
	if id == 0 {
		return ""
	}
	return monoflake.ID(id).String()
}

// FromHTTPRequestToGetTaskPeopleRequestEntity reads which task's people are
// asked for; nil for no such path.
func FromHTTPRequestToGetTaskPeopleRequestEntity(c fiber.Ctx) *entity.GetTaskPeopleRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	if workspaceID <= 0 || taskID <= 0 {
		return nil
	}
	return &entity.GetTaskPeopleRequest{WorkspaceID: workspaceID, TaskID: taskID}
}

func FromGetTaskPeopleResponseEntityToHTTPResponse(rs *entity.GetTaskPeopleResponse) []byte {
	res := view.TaskPeopleResponse{People: make([]view.TaskPerson, len(rs.People))}
	for i, p := range rs.People {
		res.People[i] = view.TaskPerson{ID: personID(p.ID), Name: p.Name, Picture: p.Picture, Former: p.Former}
	}
	payload, _ := json.Marshal(res)
	return payload
}
