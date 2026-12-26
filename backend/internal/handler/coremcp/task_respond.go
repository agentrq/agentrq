// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// PermissionAnswerer hands an answer to the agent whose request is on a card.
type PermissionAnswerer interface {
	SendPermissionVerdict(ctx context.Context, workspaceID int64, userID string, v entity.PermissionVerdict) error
}

// decidedBySupervisor is who a card says answered it: never the person, whose
// answer nothing else may replace.
const decidedBySupervisor = "supervisor"

const (
	errRequestNotWaiting err = "no permission request with this messageId is waiting on the task: it was answered or closed, or the id is another message's; get shows the task's messages"
	errOwnRequest        err = "a request of the supervisor's own agent is answered by a person, in AgentRQ"
)

const taskRespondHelp = "While a permission request waits, the answer goes to its agent: allow or reject answers that one request, and allow_all turns allow-all on for the task, which allows every request it has now and later. " +
	"With more than one waiting, allow and reject need messageId, the id of the request's message in get. A request of a supervisor workspace is answered only by a person. " +
	"With none waiting, allow and allow_all start the task and reject rejects it. text is posted to the task. A question of the agent (elicit) is answered only on its card in AgentRQ."

// answerPermission answers the permission request a task waits on, false when
// it waits on none and the caller named none.
func (s *WorkspaceServer) answerPermission(ctx context.Context, args RespondToTaskParams) (entity.Task, bool, error) {
	userID, workspaceID, taskID := getUserID(ctx), parseID(args.WorkspaceID), parseID(args.TaskID)
	get := entity.GetTaskRequest{UserID: userID, WorkspaceID: workspaceID, TaskID: taskID}
	res, err := s.crud.GetTask(ctx, get)
	if err != nil {
		return entity.Task{}, false, err
	}
	waiting := waitingRequests(res.Task.Messages)
	if len(waiting) == 0 && args.MessageID == "" {
		return entity.Task{}, false, nil
	}
	if args.MessageID != "" {
		id := parseID(args.MessageID)
		waiting = slices.DeleteFunc(waiting, func(m entity.Message) bool { return m.ID != id })
	}
	if len(waiting) == 0 {
		return entity.Task{}, false, errRequestNotWaiting
	}
	if own, err := s.crud.IsSupervisorWorkspace(ctx, workspaceID, userID); err != nil {
		return entity.Task{}, false, err
	} else if own {
		return entity.Task{}, false, errOwnRequest
	}
	if args.Action == "allow_all" {
		// The switch answers what waits, as it does when a person turns it on.
		_, err = s.crud.UpdateTaskAllowAllCommands(ctx, entity.UpdateTaskAllowAllCommandsRequest{
			UserID: userID, WorkspaceID: workspaceID, TaskID: taskID, AllowAllCommands: true,
		})
	} else if len(waiting) > 1 {
		err = whichRequest(waiting)
	} else {
		behavior := map[string]string{"allow": "allow", "reject": "deny"}[args.Action]
		err = s.permissions.SendPermissionVerdict(ctx, workspaceID, userID, entity.PermissionVerdict{
			TaskID: taskID, CardID: waiting[0].ID, Behavior: behavior, DecidedBy: decidedBySupervisor,
		})
	}
	if err != nil {
		return entity.Task{}, false, err
	}
	if args.Text != "" {
		said, err := s.crud.RespondToTask(ctx, entity.RespondToTaskRequest{
			UserID: userID, WorkspaceID: workspaceID, TaskID: taskID, Action: "text", Text: args.Text, BySupervisor: true,
		})
		if err != nil {
			return entity.Task{}, false, fmt.Errorf("the request was answered, but the text was not posted: %w", err)
		}
		return said.Task, true, nil
	}
	if now, err := s.crud.GetTask(ctx, get); err == nil {
		res = now
	}
	return res.Task, true, nil
}

// waitingRequests are the permission requests among msgs that nobody has
// answered, oldest first.
func waitingRequests(msgs []entity.Message) []entity.Message {
	var out []entity.Message
	for _, m := range msgs {
		if meta, _ := m.Metadata.(map[string]any); meta["type"] == "permission_request" && meta["status"] == "pending" {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b entity.Message) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// whichRequest refuses an answer that could be for any of several requests.
func whichRequest(waiting []entity.Message) error {
	ids := make([]string, len(waiting))
	for i, m := range waiting {
		meta, _ := m.Metadata.(map[string]any)
		ids[i] = fmt.Sprintf("%s (%v)", monoflake.ID(m.ID).String(), meta["toolName"])
	}
	return fmt.Errorf("%d permission requests wait on this task; name one with messageId: %s", len(waiting), strings.Join(ids, ", "))
}
