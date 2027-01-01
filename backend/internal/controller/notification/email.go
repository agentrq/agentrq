// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/toolinput"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

type emailTask struct {
	To      string
	Subject string
	Body    string
	// UserID is the account a workspace's email goes to, sent nothing while it
	// is kept out; 0 for an email about the account itself.
	UserID int64
	// Account is whose address To is.
	Account int64
	// Retries counts the times it was sent again.
	Retries int
}

// retryDelays is how long after each refusal for a while an email is sent
// again; after the last it is given up.
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// maxWaiting bounds the emails held to be sent again, as the queue is bounded:
// a server that refuses at once drains the queue as fast as it fills.
const maxWaiting = 1000

func (c *controller) handleEmailTask(ctx context.Context, t memq.Task) error {
	task, ok := t.Val.(emailTask)
	if !ok {
		return fmt.Errorf("invalid email task payload")
	}
	// Asked here and not when queued: a slow add-on would stall the event loop,
	// which then drops events.
	if task.UserID != 0 && c.keptOut != nil && c.keptOut(ctx, task.UserID) {
		return nil
	}

	// Sent again minutes later, the account may be gone, its address erased.
	if task.Retries > 0 && task.Account != 0 {
		if u, err := c.repo.SystemGetUser(ctx, task.Account); err != nil || u.Email != task.To {
			return nil // one that cannot be read is given up
		}
	}

	err := c.smtp.Send(ctx, smtp.SendRequest{
		To:      []string{task.To},
		Subject: task.Subject,
		Body:    task.Body,
	})
	if err != nil && refusedForAWhile(err) && task.Retries < len(c.retryDelays) {
		c.sendLater(c.retryDelays[task.Retries], task)
	}
	return err
}

// refusedForAWhile reports whether err says the email surely did not go out
// and may later: a 4xx reply, or a server that could not be reached. A 5xx
// reply refuses it for good, and any other failure may come after the server
// took it.
func refusedForAWhile(err error) bool {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return reply.Code >= 400 && reply.Code < 500
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// sendLater queues task again after delay. One waiting when the server stops
// is lost, as the queue is.
func (c *controller) sendLater(delay time.Duration, task emailTask) {
	task.Retries++
	if c.waiting.Add(1) > maxWaiting {
		c.waiting.Add(-1)
		zlog.Warn().Msg("[notification] too many emails wait to be sent again, one is given up")
		return
	}
	time.AfterFunc(delay, func() {
		defer recovery.Log("[notification] sending an email again")
		c.waiting.Add(-1)
		err := c.memq.AddTask(context.Background(), memq.AddTaskRequest{QueueID: c.queueID, Task: memq.Task{Val: task}})
		if err != nil && !errors.Is(err, memq.ErrQueueClosed) {
			zlog.Error().Err(err).Msg("[notification] failed to enqueue email")
		}
	})
}

func (c *controller) NotifyTaskCreated(workspace entity.Workspace, task entity.Task) {
	settings := workspace.NotificationSettings
	if settings == nil || !settings.TaskCreated || !c.hasChannel(settings, "email") {
		return
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("New Task: %s [%s]", task.Title, workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nA new task has been created in your workspace:\n\nTitle: %s\nDetails: %s\n\nView Task: %s",
			workspace.Name, task.Title, task.Body, c.taskURL(workspace, task)))
}

func (c *controller) NotifyTaskStatusUpdated(workspace entity.Workspace, task entity.Task) {
	settings := workspace.NotificationSettings
	if settings == nil || !settings.TaskStatusUpdated || !c.hasChannel(settings, "email") {
		return
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("Task Status Updated: %s [%s]", task.Title, workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nThe status of task %s has been updated to: %s.\n\nView Task: %s",
			workspace.Name, task.Title, task.Status, c.taskURL(workspace, task)))
}

func (c *controller) NotifyTaskAllowAllCommandsToggled(workspace entity.Workspace, task entity.Task) {
	settings := workspace.NotificationSettings
	if settings == nil || !settings.TaskStatusUpdated || !c.hasChannel(settings, "email") {
		return
	}

	state := "OFF"
	if task.AllowAllCommands {
		state = "ON"
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("Auto-Allow Commands Toggled: %s [%s]", task.Title, workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nThe Auto-Allow Commands (YOLO) setting for task %s has been turned %s.\n\nView Task: %s",
			workspace.Name, task.Title, state, c.taskURL(workspace, task)))
}

func (c *controller) NotifyTaskReceivedMessage(workspace entity.Workspace, task entity.Task, msg entity.Message) {
	settings := workspace.NotificationSettings
	text := msg.Text
	if isPermissionRequest(msg) {
		text = approvalText(msg)
	}
	// An approval asked for is the one email, not a second beside the message's.
	if isPermissionRequest(msg) && c.emailsAgentNeedsInput(settings) {
		c.enqueueEmail(workspace.UserID, fmt.Sprintf("Approval Needed: %s [%s]", task.Title, workspace.Name),
			fmt.Sprintf("Workspace: %s\n\nThe agent is waiting for your approval in task %s:\n\n%s\n\nAllow or deny: %s",
				workspace.Name, task.Title, text, c.taskURL(workspace, task)))
		return
	}
	if settings == nil || !settings.TaskReceivedMessage || !c.hasChannel(settings, "email") || msg.Sender == "human" {
		return
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("New Message in Task: %s [%s]", task.Title, workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nAn agent sent a new message in task %s:\n\n%s\n\nReply to Task: %s",
			workspace.Name, task.Title, text, c.taskURL(workspace, task)))
}

// NotifyAgentAsking emails that the workspace's agent has a question waiting
// on its terminal, linking to the task it works on, task nil for none. The
// caller has checked the workspace asks for it.
func (c *controller) NotifyAgentAsking(workspace entity.Workspace, task *entity.Task) {
	link := c.workspaceURL(workspace)
	if task != nil {
		link = c.taskURL(workspace, *task)
	}
	c.enqueueEmail(workspace.UserID, fmt.Sprintf("Agent Needs You [%s]", workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nThe agent has a question waiting for you in its terminal.\n\nAnswer it: %s",
			workspace.Name, link))
}

func (c *controller) NotifyWorkspaceArchived(workspace entity.Workspace) {
	settings := workspace.NotificationSettings
	if settings == nil || !settings.WorkspaceArchived || !c.hasChannel(settings, "email") {
		return
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("Mission Vaulted [%s]", workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nYour workspace has been archived and is now read-only.\n\nGo to Dashboard: %s/",
			workspace.Name, c.baseURL))
}

func (c *controller) NotifyWorkspaceUnarchived(workspace entity.Workspace) {
	settings := workspace.NotificationSettings
	if settings == nil || !settings.WorkspaceUnarchived || !c.hasChannel(settings, "email") {
		return
	}

	c.enqueueEmail(workspace.UserID, fmt.Sprintf("Mission Restored [%s]", workspace.Name),
		fmt.Sprintf("Workspace: %s\n\nYour workspace has been restored and is now active for operations.\n\nView Mission: %s",
			workspace.Name, c.workspaceURL(workspace)))
}

// The app routes by base62 ID, so a raw int64 in a link is a page not found.
func (c *controller) workspaceURL(workspace entity.Workspace) string {
	return fmt.Sprintf("%s/workspaces/%s", c.baseURL, monoflake.ID(workspace.ID).String())
}

func (c *controller) taskURL(workspace entity.Workspace, task entity.Task) string {
	return fmt.Sprintf("%s/tasks/%s", c.workspaceURL(workspace), monoflake.ID(task.ID).String())
}

// emailsAgentNeedsInput reports whether the settings email an agent waiting on
// a person.
func (c *controller) emailsAgentNeedsInput(ns *entity.NotificationSettings) bool {
	return ns != nil && ns.AgentNeedsInput && c.hasChannel(ns, "email")
}

// approvalText is a permission request in an email, which can only be answered in
// the app: its description is the agent's words, not what will run.
func approvalText(msg entity.Message) string {
	in := toolinput.OfCard(msg.Metadata)
	text := "Tool: " + in.Tool
	if in.Agent != "" {
		text += "\nThe agent's own words: " + in.Agent
	}
	return text + "\nWhat will run is shown in the task, not here."
}

// isPermissionRequest reports whether msg is the agent asking to use a tool.
func isPermissionRequest(msg entity.Message) bool {
	meta, _ := msg.Metadata.(map[string]any)
	return msg.Sender == "agent" && meta["type"] == "permission_request"
}

func (c *controller) hasChannel(ns *entity.NotificationSettings, channel string) bool {
	if ns == nil {
		return false
	}
	for _, c := range ns.Channels {
		if c == channel {
			return true
		}
	}
	return false
}

// enqueueEmail queues an email to the account. One the server does not keep,
// or with no address, gets none.
func (c *controller) enqueueEmail(userID int64, subject, body string) {
	u, err := c.repo.SystemGetUser(noticerepo.Event(context.Background()), userID)
	if errors.Is(err, entity.ErrNotFound) || err == nil && u.Email == "" {
		return
	}
	if err != nil {
		zlog.Error().Err(err).Int64("userID", userID).Msg("[notification] failed to get user")
		return
	}

	err = c.memq.AddTask(context.Background(), memq.AddTaskRequest{
		QueueID: c.queueID,
		Task: memq.Task{
			Val: emailTask{
				To:      u.Email,
				Subject: "[AgentRQ] " + subject,
				Body:    body,
				UserID:  userID,
				Account: userID,
			},
		},
	})
	if err != nil {
		zlog.Error().Err(err).Msg("[notification] failed to enqueue email")
	}
}
