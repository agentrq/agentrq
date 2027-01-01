// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"slices"
	"time"
)

// ErrNotFound is what Host answers for a workspace or resource that is not
// there, or no longer is.
const ErrNotFound err = "not found"

// Refusal is what Host answers, as a *Refusal, for a change the server
// refused for a reason a person should read: an account's limit, a
// workspace that takes no new task, a field that is not valid. Status is
// the HTTP status the server's own REST API answers it with, and Message
// what it says there. Host answers any other error as it is.
//
// A hook answers one too, to refuse a change with a text of its own. A
// Status that is no error's, such as none, is answered as 403.
type Refusal struct {
	Status  int
	Message string
	// Reasons are every reason, each a sentence for the person, when there
	// are several, as AccountData's Check may find; Message sums them up.
	Reasons []string
}

func (r *Refusal) Error() string { return r.Message }

// Event is a change the server made: to a workspace, its tasks and their
// messages, its Pano docs, its agents' sessions. An add-on reads them from
// Host.Events.
type Event struct {
	// Type is the event's name, one of EventTypes: task.created, …
	Type string
	// WorkspaceID is the workspace it happened in, a fork's own id for a
	// fork's; a Pano doc's event names the workspace that last wrote it. A
	// person's pano.deleted names none: the doc is gone by then.
	WorkspaceID int64
	// UserID is the account whose resource it is.
	UserID int64
	// Resource is the kind of resource ResourceID names: task, message,
	// workspace, pano, session, skill, … ; ResourceID is 0 when it names none.
	Resource   string
	ResourceID int64
	// Actor is who did it: human, agent, extension, hook or system.
	Actor string
	// Origin is how it came in: api, mcp, scheduler, slack, or invalid when
	// the server did it of its own accord.
	Origin string
}

// EventType is an event's name and what it means.
type EventType struct {
	Type        string
	Description string
}

// eventTypes are the events, in the order a list of them reads best.
var eventTypes = []EventType{
	{"task.created", "A task was created."},
	{"task.updated", "A task changed: its status, body, assignee, order, or a reply to it."},
	{"task.completed", "A task was completed."},
	{"task.approved", "A task's request was approved."},
	{"task.rejected", "A task's request was rejected."},
	{"task.titleUpdated", "A task was renamed."},
	{"task.allowAllCommandsToggled", "A task's allow-all-commands switch was flipped."},
	{"task.blockersUpdated", "What a task waits for changed."},
	{"task.forked", "A task was forked into a new one."},
	{"task.scheduledRunCreated", "A scheduled task started a run."},
	{"task.deleted", "A task was deleted."},
	{"message.created", "A message was added to a task."},
	{"message.updated", "A task's message changed."},
	{"workspace.updated", "The workspace's settings changed."},
	{"workspace.idReset", "The workspace's id was reset."},
	{"workspace.forked", "The workspace was forked."},
	{"workspace.merged", "A fork was merged into the workspace."},
	{"workspace.shared", "The workspace was shared with a team."},
	{"workspace.deleted", "The workspace was deleted."},
	{"workspace.siteShared", "A website's tools were shared with the workspace."},
	{"workspace.siteUnshared", "A website's tools were unshared."},
	{"workspace.gitSyncUpdated", "The workspace's Git Sync settings changed."},
	{"workspace.gitSyncPushed", "The workspace's skills and memory were pushed by Git Sync."},
	{"pano.created", "A Pano doc was created."},
	{"pano.updated", "A Pano doc was edited."},
	{"pano.commented", "A Pano doc was commented on."},
	{"pano.fileAttached", "A file was attached to a Pano doc."},
	{"pano.linked", "A Pano doc was linked to a task."},
	{"pano.deleted", "A Pano doc was deleted."},
	{"skill.enabled", "A skill was turned on for the workspace."},
	{"skill.disabled", "A skill was turned off for the workspace."},
	{"preset.created", "A preset was added."},
	{"preset.updated", "A preset was changed."},
	{"preset.deleted", "A preset was removed."},
	{"session.created", "An agent was launched on a machine."},
	{"session.started", "A launched agent started running."},
	{"session.resumed", "An agent's session was resumed."},
	{"session.refused", "A machine refused to start an agent."},
	{"session.inputRequested", "An agent is waiting for input in its terminal."},
	{"session.killed", "An agent was stopped by hand."},
	{"session.ended", "An agent's session ended."},
}

// emittable are the events an add-on makes with Host.Emit: listed with the
// server's own, so that triggers and hooks take them as they take those.
var emittable = []string{"workspace.shared"}

// EmittableEventTypes are the events an add-on may make with Host.Emit.
func EmittableEventTypes() []string { return slices.Clone(emittable) }

// EventTypes lists every event Host.Events sends, in the order a list of
// them reads best. A name, once listed, keeps its meaning: an add-on may
// store it.
func EventTypes() []EventType { return slices.Clone(eventTypes) }

// Files is an add-on's own file store. A key is a slash-separated path of
// letters, digits, '-', '_' and '.', each part neither empty nor a dot or
// two. Save replaces what is there. Load of a key with nothing saved answers
// an error that is fs.ErrNotExist, on disk or S3 alike; any other error is
// one of reading, and says nothing of whether the file is there.
type Files interface {
	Save(key string, data []byte) error
	Load(key string) ([]byte, error)
	Delete(key string) error
}

// ErrMailOff is what Host.Mail answers when the server sends no email.
const ErrMailOff err = "the server sends no email"

// ErrMailUnclear is in what Host.SendMail answers when the email may have gone
// out all the same, such as when the connection was lost at its end: sent
// again, it may come twice. After any other error it did not go.
const ErrMailUnclear err = "the email may have gone out"

// Mail is an email Host.SendMail sends to one address and Host.MailPage shows.
type Mail struct {
	To, Subject string
	// DeliverTo is the one address it goes to in To's place, "" for To: a copy
	// for somebody else, whose header still names To. The email does not say it.
	// Leave Unsubscribe out of a copy: it would take off whoever To is.
	DeliverTo string
	// Body is plain text, which gets the look of the server's emails: its web
	// addresses are links, and the last paragraph that is only
	// "Label: address", with an address of the app, is a button.
	Body string
	// Footer is one line under the body, in small: who sends it and why.
	Footer string
	// ReplyTo is where an answer goes, "" for the server's own sender.
	ReplyTo string
	// Unsubscribe is the address that takes whoever it goes to off such emails,
	// "" for none. It is a link at the end of the footer, and a mail program's
	// own button sends it a POST with no sign-in (RFC 8058). Opening it must
	// only ask, as mail scanners open every link. At "/unsubscribe" among the
	// add-on's PublicRoutes it works while the server's license is locked too.
	Unsubscribe string
}

// User is an account as an add-on reads it.
type User struct {
	ID      int64
	Name    string
	Email   string
	Picture string
}

// Seats are the accounts the server's license allows, and those taken. While
// the admin takes no new accounts they are 1 of 1, so none is free.
type Seats struct {
	// Max is the license's user limit; 0 is none.
	Max int
	// Taken counts the server's accounts; it is 0, uncounted, when there
	// is no limit.
	Taken int64
}

// TaskQuery is which tasks Host.Tasks reads.
type TaskQuery struct {
	// WorkspaceIDs are the workspaces read, whoever owns them; none reads
	// none.
	WorkspaceIDs []int64
	// Status keeps the tasks in any of these statuses; none keeps them all.
	// As in the REST list, a paused schedule is among the cron ones and any
	// other paused task among the notstarted.
	Status []string
	// Limit and Offset page them, as the REST task list's do.
	Limit, Offset int
}

// StatsQuery is whose task analytics Host.TaskStats sums, and over when.
type StatsQuery struct {
	// WorkspaceIDs are the workspaces summed, whoever owns them.
	WorkspaceIDs []int64
	// Range, From and To are the window, as the analytics route's range,
	// from and to name it.
	Range    string
	From, To int64
}

// File is a file a task holds.
type File struct {
	Filename string
	MimeType string
	Data     []byte
}

// Workspace is a workspace as an add-on reads it.
type Workspace struct {
	ID int64
	// UserID is its owner's id.
	UserID int64
	Name   string
	// ForkOfID is the workspace it is a fork of; 0 when it is none.
	ForkOfID int64
}

// HTTPOptions shape the client Host.HTTPClient makes.
type HTTPOptions struct {
	// Timeout bounds each request, from dialling to the end of the body;
	// zero is 30 seconds.
	Timeout time.Duration
	// AllowPrivateNetworks lets a request reach a private or special-use
	// address. Loopback, the server's own addresses, link-local and the other
	// addresses of clouds' metadata services stay out of reach either way.
	AllowPrivateNetworks bool
}

// Count is one occurrence of an add-on's telemetry action.
type Count struct {
	// Action is one of the add-on's Telemetry names.
	Action string
	// UserID is the account it is counted for.
	UserID      int64
	WorkspaceID int64
	// Actor is who did it, as in Event; system when empty.
	Actor string
	// Outcome is how it went, one of the action's Outcomes: counted on
	// Prometheus under <add-on>.<action>.<outcome>, and stored as the
	// action alone. One the action does not list is counted as unknown.
	Outcome string
	// NotStored counts this one on Prometheus only, as a failed push is,
	// so that a stored count is always one that happened.
	NotStored bool
}

// TelemetryAction is an action an add-on counts with Host.Count.
type TelemetryAction struct {
	// Name is lower case letters, digits and underscores, starting with a
	// letter.
	Name string
	// NotStored counts it on Prometheus only, never in the database: for an
	// action so frequent that a row each would outgrow what it tells.
	NotStored bool
	// Outcomes are the outcomes a Count of it may carry, the same rules as
	// Name; each is counted from 0 on Prometheus.
	Outcomes []string
}
