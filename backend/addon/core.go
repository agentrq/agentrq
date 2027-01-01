// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Hooks are an add-on's part in the server's own changes. Each runs inside
// the transaction of the change it follows, on tx, so the add-on's rows move
// with the server's or not at all; an error rolls the change back, and a
// *Refusal is what the person who asked for the change reads. A nil
// hook does nothing. They run for every add-on registered, on or off, in
// the order the add-ons registered: they are set with AddOn, not built.
//
// A hook writes only the add-on's own tables, and reads what it needs in tx:
// it must not start another transaction, nor publish anything itself, since
// the change may still roll back. It tells of its change with AfterCommit.
// With the add-on off there is no Host, and nothing to tell: what f does
// with one, it does only once Build has run.
type Hooks struct {
	// TaskChanged follows a task whose status changed, its row held; a
	// change that leaves the status runs none. t's other fields are as of
	// that change.
	TaskChanged func(tx *gorm.DB, t Task) error
	// TaskMoved follows a task moved to another workspace from
	// fromWorkspaceID, its row held: moved by a person, or by its fork
	// merging into the parent.
	TaskMoved func(tx *gorm.DB, t Task, fromWorkspaceID int64) error
	// TaskDeleting runs first when a task is deleted; tasks selects its row
	// from the tasks table. userID deletes it, at at.
	TaskDeleting func(tx *gorm.DB, tasks *gorm.DB, userID int64, at time.Time) error
	// TasksDeleted runs once the rows naming the deleted tasks are gone,
	// before the tasks' own; taskIDs is a subquery or a slice of their ids.
	TasksDeleted func(tx *gorm.DB, taskIDs any) error
	// WorkspaceArchived follows a workspace archived by userID at at.
	WorkspaceArchived func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error
	// WorkspaceDeleting runs first when a workspace is deleted, and
	// WorkspaceDeleted after its row is gone, whose lock an add-on's change
	// to the workspace may wait on.
	WorkspaceDeleting func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error
	WorkspaceDeleted  func(tx *gorm.DB, workspaceID int64) error
	// WorkspaceIDReset moves what userID's workspace oldID made, in the
	// add-on's tables, to newID.
	WorkspaceIDReset func(tx *gorm.DB, userID, oldID, newID int64) error
	// AccountIDReset moves every account id oldID in the add-on's tables,
	// in any column that names an account, to newID. The server's root
	// account gets one, once, as the server starts: after the add-on's
	// tables are migrated and before Build, so there is no Host yet. newID
	// may hold rows already, under the same unique keys, where an older
	// release ran in between and gave root another id.
	AccountIDReset func(tx *gorm.DB, oldID, newID int64) error
	// PanoDocDeleted follows a Pano doc deleted, after its row is gone,
	// whose lock an add-on's link to it may wait on.
	PanoDocDeleted func(tx *gorm.DB, docID int64) error
	// AccountCreated follows an account created by a sign-up, whichever
	// store keeps it. Root's runs none: no store an add-on reads has it, and
	// the server keeps it for itself.
	AccountCreated func(tx *gorm.DB, a Account) error
	// ObjectCreated follows a top-level object created, whoever made it and
	// however: a person, an agent, an import, a fork, a sign-up's first
	// workspace. One that only changed runs none. An id a workspace gets
	// later comes by WorkspaceIDReset.
	ObjectCreated func(tx *gorm.DB, o Object) error
	// AgentStarting follows the session of an agent about to be started on a
	// machine, its row saved as starting, before the machine is asked: an
	// error leaves no session, and nothing starts. One restarted, or started
	// again after it ended, runs none, since it was let start already, and
	// neither does an agent's sign-in, which is no agent.
	AgentStarting func(tx *gorm.DB, s AgentSession) error
	// AccountDeleting runs as a person deletes their account, before its
	// email address is erased: erase the address, email, from every row that
	// holds it, such as an invitation to it. Nothing knows it afterwards.
	// The person waits for it, so leave the rest to AccountDeleted.
	AccountDeleting func(tx *gorm.DB, userID int64, email string, at time.Time) error
	// AccountDeleted deletes every row the add-on keeps on the account
	// userID, deleted at at: its memberships, what it wrote. The person was
	// told that an anonymous record stays, and what the web add-on's
	// keptAtDeletion says. It runs once the
	// account's workspaces, docs and other rows are gone and their hooks have run,
	// and again in the days after and monthly, for what a request under way wrote
	// behind the first: it must find nothing to do then, not fail.
	AccountDeleted func(tx *gorm.DB, userID int64, at time.Time) error
	// WorkspaceMoved follows a workspace to another account, by
	// Host.MoveWorkspace, once the server's own rows name that one: give it
	// the add-on's rows of the workspace, and delete those that join it to
	// something the account it left keeps, such as a team. Each fork that moves
	// with its parent runs it too, after the parent.
	WorkspaceMoved func(tx *gorm.DB, workspaceID, fromUserID, toUserID int64) error
	// AccountMoved follows everything of an account to another, once the
	// server's own rows name that one: give it the add-on's rows the account
	// owns, and delete those that join them to something other people of the
	// account it left keep, such as a team. What says who the person is and
	// what they belong to, such as their memberships, stays. WorkspaceMoved
	// does not run for the workspaces that go along.
	AccountMoved func(tx *gorm.DB, fromUserID, toUserID int64) error
	// WorkspaceMerged gives the add-on's rows of the workspace otherID to
	// workspaceID, which takes it in, both userID's by now. It follows
	// AccountMoved, once per merge, a workspace before its forks, when the
	// server's own rows name workspaceID and before otherID's row is deleted;
	// WorkspaceDeleting and WorkspaceDeleted run for otherID after it, and must
	// find nothing left. Where both have a row and only one may be, keep
	// workspaceID's. TaskMoved does not run for the tasks that are taken in.
	//
	// An add-on that follows a workspace's id, move or end and has no
	// WorkspaceMerged keeps every merge from being made: its rows would be left
	// behind, or deleted with otherID.
	WorkspaceMerged func(tx *gorm.DB, userID, workspaceID, otherID int64) error
	// AccountEmptied deletes what the add-on keeps that the account userID
	// owns, as Host.EmptyAccount empties it at at. The account stays, so keep
	// what says who the person is and what they belong to, such as their
	// memberships. It runs once the account's workspaces, docs and other rows
	// are gone, and must find nothing to do when run again.
	AccountEmptied func(tx *gorm.DB, userID int64, at time.Time) error
}

// Task is a task as a hook and Host.CreateTask give it.
type Task struct {
	ID int64
	// UserID is its owner's id, and WorkspaceID its workspace's.
	UserID      int64
	WorkspaceID int64
	Title       string
	// Status is one of notstarted, ongoing, blocked, completed, rejected,
	// cron and paused: a schedule, or a task not begun, of somebody who left.
	// A task made for them while an agent of theirs still runs is so from the
	// start.
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AgentSession is an agent's session on a machine, as the AgentStarting hook
// gives it.
type AgentSession struct {
	ID int64
	// UserID is the account it runs for, in its workspace WorkspaceID.
	UserID      int64
	WorkspaceID int64
	MachineID   int64
}

// NewTask is a task Host.CreateTask creates. It is created as any task is:
// the account's limits, the workspace's checks and defaults, then its
// events.
type NewTask struct {
	// UserID is the account that creates it, in its own workspace,
	// WorkspaceID.
	UserID      int64
	WorkspaceID int64
	Title       string
	Body        string
	// Assignee is agent or human; empty is agent.
	Assignee string
	// BySupervisor creates it as the account's supervisor agent does.
	BySupervisor bool
	// AllowAllCommands lets its agent run commands without asking, and
	// ClearContext starts that agent afresh, as the new task form offers.
	AllowAllCommands bool
	ClearContext     bool
	// ChosenAgent, ChosenModel and ChosenEffort are the agent, model and
	// effort picked for it, by name; empty leaves the workspace's.
	ChosenAgent  string
	ChosenModel  string
	ChosenEffort string
	// Attachments are files the task stores as its own, each typed as one a
	// browser cannot run: a copy of those on a task the add-on read, with
	// Host.Attachment.
	Attachments []File
}

// PostedTask is a task Host.PostTask created: its id, and the body the REST
// API's create route answers it with.
type PostedTask struct {
	ID   int64
	Body json.RawMessage
}

// Message is a message saved on a task, as Parts.Messages hears it.
type Message struct {
	ID     int64
	TaskID int64
	// UserID owns the task, in WorkspaceID.
	UserID      int64
	WorkspaceID int64
	// Sender is human or agent.
	Sender string
	Text   string
	// Card is the message's A2UI card, as JSON, when it has one.
	Card []byte
	// ByWorkspaceID is the workspace whose agent wrote it, and AgentID that
	// agent; 0 when it is none.
	ByWorkspaceID int64
	AgentID       int64
}

// Caller is who makes the change a context carries.
type Caller struct {
	// Origin is how it came in: api, mcp, scheduler, slack, or invalid when
	// the server did it of its own accord.
	Origin string
	// WorkspaceID is the workspace whose agent makes it, and AgentID that
	// agent; 0 when a person does.
	WorkspaceID int64
	AgentID     int64
}

// FromAgent is whether an agent makes the change: over MCP, or named.
func (c Caller) FromAgent() bool { return c.Origin == "mcp" || c.AgentID != 0 }

// LiveEvent is a change a user's open pages are told of, over the stream
// they follow.
type LiveEvent struct {
	// Type names the change, for the page to act on: name an add-on's so
	// that no core event has it, as team.project.updated.
	Type string
	// Scope is the group it is in, if any, such as a team, for a page of
	// that group: pages read it as teamId.
	Scope int64
	// Payload is sent as JSON.
	Payload any
}

// LiveTask is a task's change as the owner's open pages are told of it:
// Type is task.created, task.updated, status.updated, reply.received or
// task.deleted, and Payload the task as the page reads it then, with its
// messages and the agent behind it; a deleted task's is its id and its
// workspaceId.
// WorkspaceID is the task's workspace now, which differs from the event's
// once the task moved, as a fork's merge moves one.
type LiveTask struct {
	Type        string
	WorkspaceID int64
	Payload     json.RawMessage
}

// WorkspaceIDReset is a workspace of UserID's that got NewID in place of
// OldID at At.
type WorkspaceIDReset struct {
	OldID  int64
	NewID  int64
	UserID int64
	At     time.Time
}

// AccountIDReset is an account that got NewID in place of OldID at At: the
// server's root account, which is NewID everywhere since.
type AccountIDReset struct {
	OldID int64
	NewID int64
	At    time.Time
}
