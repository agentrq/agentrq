// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// TestEventType is the event Test sends, which no operation does.
const TestEventType = "webhook.tested"

// AllEvents subscribes a webhook to every event; "<namespace>.*" to every
// event of a namespace.
const AllEvents = "*"

// eventDef names the event an action stands for, and says what it is. Its
// code is what a delivery stores: given once, never changed or reused.
type eventDef struct {
	code int16
	typ  string
	desc string
}

// events maps each action a webhook is sent to its event. An action not
// here is never sent: telemetry, reads, and account-wide changes, which
// belong to no workspace.
var events = map[entity.Action]eventDef{
	entity.ActionTaskCreate:                 {1, "task.created", "A task was created."},
	entity.ActionTaskUpdate:                 {2, "task.updated", "A task changed: its status, body, assignee, order, or a reply to it."},
	entity.ActionTaskComplete:               {3, "task.completed", "A task was completed."},
	entity.ActionTaskApproveManual:          {4, "task.approved", "A task's request was approved."},
	entity.ActionTaskRejectManual:           {5, "task.rejected", "A task's request was rejected."},
	entity.ActionTaskTitleUpdate:            {6, "task.titleUpdated", "A task was renamed."},
	entity.ActionTaskAllowAllCommandsToggle: {7, "task.allowAllCommandsToggled", "A task's allow-all-commands switch was flipped."},
	entity.ActionTaskFork:                   {8, "task.forked", "A task was forked into a new one."},
	entity.ActionTaskFromScheduled:          {9, "task.scheduledRunCreated", "A scheduled task started a run."},
	entity.ActionTaskDelete:                 {10, "task.deleted", "A task was deleted."},
	entity.ActionMessageCreate:              {11, "message.created", "A message was added to a task."},
	entity.ActionMessageUpdate:              {12, "message.updated", "A task's message changed."},
	entity.ActionWorkspaceUpdate:            {13, "workspace.updated", "The workspace's settings changed."},
	entity.ActionWorkspaceResetID:           {14, "workspace.idReset", "The workspace's id was reset."},
	entity.ActionWorkspaceForkCreate:        {15, "workspace.forked", "The workspace was forked."},
	entity.ActionWorkspaceForkMerge:         {16, "workspace.merged", "A fork was merged into the workspace."},
	entity.ActionWorkspaceShare:             {17, "workspace.shared", "The workspace was shared with a team."},
	entity.ActionWorkspaceDelete:            {18, "workspace.deleted", "The workspace was deleted."},
	entity.ActionSiteShare:                  {19, "workspace.siteShared", "A website's tools were shared with the workspace."},
	entity.ActionSiteUnshare:                {20, "workspace.siteUnshared", "A website's tools were unshared."},
	entity.ActionGitSyncSave:                {21, "workspace.gitSyncUpdated", "The workspace's Git Sync settings changed."},
	entity.ActionPanoCreate:                 {22, "pano.created", "A Pano doc was created."},
	entity.ActionPanoUpdate:                 {23, "pano.updated", "A Pano doc was edited."},
	entity.ActionPanoComment:                {24, "pano.commented", "A Pano doc was commented on."},
	entity.ActionPanoAttach:                 {25, "pano.fileAttached", "A file was attached to a Pano doc."},
	entity.ActionPanoLink:                   {26, "pano.linked", "A Pano doc was linked to a task."},
	entity.ActionPanoDelete:                 {27, "pano.deleted", "A Pano doc was deleted."},
	entity.ActionSkillEnable:                {28, "skill.enabled", "A skill was turned on for the workspace."},
	entity.ActionSkillDisable:               {29, "skill.disabled", "A skill was turned off for the workspace."},
	entity.ActionPresetCreate:               {30, "preset.created", "A preset was added."},
	entity.ActionPresetUpdate:               {31, "preset.updated", "A preset was changed."},
	entity.ActionPresetDelete:               {32, "preset.deleted", "A preset was removed."},
	entity.ActionMachineSessionCreate:       {33, "session.created", "An agent was launched on a machine."},
	entity.ActionMachineSessionOpen:         {34, "session.started", "A launched agent started running."},
	entity.ActionMachineSessionResume:       {35, "session.resumed", "An agent's session was resumed."},
	entity.ActionMachineSessionRefuse:       {36, "session.refused", "A machine refused to start an agent."},
	entity.ActionSessionAsking:              {37, "session.inputRequested", "An agent is waiting for input in its terminal."},
	entity.ActionMachineSessionKill:         {38, "session.killed", "An agent was stopped by hand."},
	entity.ActionMachineSessionClose:        {39, "session.ended", "An agent's session ended."},
}

// gitSyncPushed is the one event a sub-action names: a push that went
// through, not one that failed.
var gitSyncPushed = eventDef{40, "workspace.gitSyncPushed", "The workspace's skills and memory were pushed by Git Sync."}

var testEvent = eventDef{41, TestEventType, "A test event, sent from the webhook's page."}

var verificationEvent = eventDef{42, VerificationEventType, "Checks the endpoint before the webhook is turned on: answer 2xx with data.challenge."}

// eventOf is the event e stands for; its typ is "" when it is none.
func eventOf(e entity.CRUDEvent) eventDef {
	if e.Action == entity.ActionGitSyncPush {
		if e.SubAction == entity.GitSyncPushSuccess {
			return gitSyncPushed
		}
		return eventDef{}
	}
	return events[e.Action]
}

// eventNames is each event's type by its code, for reading a delivery.
var eventNames = func() map[int16]string {
	m := map[int16]string{gitSyncPushed.code: gitSyncPushed.typ, testEvent.code: testEvent.typ, verificationEvent.code: verificationEvent.typ}
	for _, e := range events {
		m[e.code] = e.typ
	}
	return m
}()

// catalog lists every event, in the order the UI offers them.
var catalog = func() []entity.WebhookEventType {
	order := []entity.Action{
		entity.ActionTaskCreate, entity.ActionTaskUpdate, entity.ActionTaskComplete, entity.ActionTaskApproveManual,
		entity.ActionTaskRejectManual, entity.ActionTaskTitleUpdate, entity.ActionTaskAllowAllCommandsToggle,
		entity.ActionTaskFork, entity.ActionTaskFromScheduled, entity.ActionTaskDelete,
		entity.ActionMessageCreate, entity.ActionMessageUpdate,
		entity.ActionWorkspaceUpdate, entity.ActionWorkspaceResetID, entity.ActionWorkspaceForkCreate,
		entity.ActionWorkspaceForkMerge, entity.ActionWorkspaceShare, entity.ActionWorkspaceDelete,
		entity.ActionSiteShare, entity.ActionSiteUnshare, entity.ActionGitSyncSave,
	}
	tail := []entity.Action{
		entity.ActionPanoCreate, entity.ActionPanoUpdate, entity.ActionPanoComment, entity.ActionPanoAttach,
		entity.ActionPanoLink, entity.ActionPanoDelete,
		entity.ActionSkillEnable, entity.ActionSkillDisable,
		entity.ActionPresetCreate, entity.ActionPresetUpdate, entity.ActionPresetDelete,
		entity.ActionMachineSessionCreate, entity.ActionMachineSessionOpen, entity.ActionMachineSessionResume,
		entity.ActionMachineSessionRefuse, entity.ActionSessionAsking, entity.ActionMachineSessionKill,
		entity.ActionMachineSessionClose,
	}
	out := make([]entity.WebhookEventType, 0, len(events)+2)
	for _, a := range order {
		out = append(out, entity.WebhookEventType{Type: events[a].typ, Description: events[a].desc})
	}
	out = append(out, entity.WebhookEventType{Type: gitSyncPushed.typ, Description: gitSyncPushed.desc})
	for _, a := range tail {
		out = append(out, entity.WebhookEventType{Type: events[a].typ, Description: events[a].desc})
	}
	return append(out,
		entity.WebhookEventType{Type: testEvent.typ, Description: testEvent.desc},
		entity.WebhookEventType{Type: verificationEvent.typ, Description: verificationEvent.desc})
}()

// knownEvents is every event type, for checking a subscription.
var knownEvents = func() map[string]bool {
	m := make(map[string]bool, len(catalog))
	for _, e := range catalog {
		m[e.Type] = true
		ns, _, _ := strings.Cut(e.Type, ".")
		m[ns+".*"] = true
	}
	m[AllEvents] = true
	return m
}()

// subscription is the events a webhook is sent, for matching without
// allocating: every one, whole namespaces, and single events.
type subscription struct {
	all        bool
	namespaces map[string]struct{}
	types      map[string]struct{}
}

func newSubscription(list []string) subscription {
	s := subscription{namespaces: map[string]struct{}{}, types: map[string]struct{}{}}
	for _, t := range list {
		switch {
		case t == AllEvents:
			s.all = true
		case strings.HasSuffix(t, ".*"):
			s.namespaces[strings.TrimSuffix(t, ".*")] = struct{}{}
		default:
			s.types[t] = struct{}{}
		}
	}
	return s
}

// wants reports whether an event of type typ is sent. The webhook events,
// a test and a check, are sent only when asked for, never through it.
func (s subscription) wants(typ string) bool {
	if s.all {
		return true
	}
	if _, ok := s.types[typ]; ok {
		return true
	}
	ns, _, _ := strings.Cut(typ, ".")
	_, ok := s.namespaces[ns]
	return ok
}
