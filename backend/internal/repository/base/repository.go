// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// ErrNotFound is a row that is not there, or not the caller's. It is
	// entity.ErrNotFound too, the same value, which is what handlers test for.
	ErrNotFound = dataerr.ErrNotFound
	// ErrVersionConflict is a write made on a version of a doc or memory that has
	// since changed. It is entity.ErrVersionConflict too, the same value.
	ErrVersionConflict = dataerr.ErrVersionConflict
	// ErrMemoryTooLarge is a memory over model.MaxMemoryContentBytes.
	ErrMemoryTooLarge err = "memory too large"
	// ErrOtherOngoing is a task that was to be its workspace's only ongoing one.
	ErrOtherOngoing err = "another task is ongoing"
	// ErrDocsChanged is a deletion refused because a Pano doc was saved or
	// commented on since the caller looked which files the docs show.
	ErrDocsChanged err = "a Pano doc changed meanwhile"
	// ErrLeaseLost is a write to a hook delivery that another worker has
	// claimed since.
	ErrLeaseLost err = "another worker claimed the delivery"
	// ErrCommit is a change whose commit failed. Its reply alone may be lost,
	// so what it wrote may be stored.
	ErrCommit err = "the commit failed"
)

// gorm's own errors, which some writes and reads answer unwrapped: named here
// so that what reads a repository's answer need not import gorm.
var (
	ErrDuplicatedKey = gorm.ErrDuplicatedKey
	ErrNoRow         = gorm.ErrRecordNotFound
)

type Repository interface {
	// Workspace
	CreateWorkspace(ctx context.Context, p model.Workspace) (model.Workspace, error)
	GetWorkspace(ctx context.Context, id int64, userID int64) (model.Workspace, error)
	CheckWorkspaceAccess(ctx context.Context, id int64, userID int64) (bool, error)
	HasObject(ctx context.Context, kind addon.ObjectType, id, userID int64, now time.Time) (bool, error)
	IsSupervisorWorkspace(ctx context.Context, id int64, userID int64) (bool, error)
	PersonSetsAllowAll(ctx context.Context, id int64, userID int64) (bool, error)
	ListWorkspacesByActivity(ctx context.Context, userID int64) ([]model.Workspace, error)
	RedeemOAuthCode(ctx context.Context, redemption model.OAuthCodeRedemption, expired time.Time) (bool, error)
	ListWorkspaces(ctx context.Context, userID int64, includeArchived bool) ([]model.Workspace, error)
	HasArchivedWorkspaces(ctx context.Context, userID int64) (bool, error)
	DeleteWorkspace(ctx context.Context, id int64, userID int64) ([]model.TaskAttachment, error)
	UpdateWorkspace(ctx context.Context, p model.Workspace, columns ...string) (model.Workspace, error)
	UpdateWorkspaceNotifications(ctx context.Context, p model.Workspace, merge func(stored datatypes.JSON) datatypes.JSON, columns ...string) (model.Workspace, error)
	AllowWorkspaceTool(ctx context.Context, id, userID int64, rule string) (model.Workspace, error)
	// SetWorkingDirectory writes a workspace's folder and nothing else.
	SetWorkingDirectory(ctx context.Context, id, userID int64, dir string) error
	// ArchiveWorkspace saves p, which carries its ArchivedAt, and deletes the
	// triggers and workflow steps that create tasks in it, in one transaction.
	ArchiveWorkspace(ctx context.Context, p model.Workspace) (model.Workspace, error)
	// ResetWorkspaceID moves a workspace and every row naming it to newID, in
	// one transaction.
	ResetWorkspaceID(ctx context.Context, oldID, newID, userID int64) ([]model.TaskAttachment, error)
	// The steps of an account's move to another: see account_move.go.
	HoldAccountMove(ctx context.Context, m model.AccountMoveRequest, until time.Time, check AccountCheck) error
	AccountMerges(ctx context.Context, from, to int64, apart model.MergesApart) ([]model.WorkspaceMerge, error)
	// MergedInto is the workspace of userID's that took the workspace id in.
	MergedInto(ctx context.Context, id, userID int64) (int64, error)
	ListMergedWorkspaces(ctx context.Context, userID int64) ([]model.MergedWorkspace, error)
	MergedWorkspaceIDs(ctx context.Context, workspaceID int64) ([]int64, error)
	KeepAccountMove(ctx context.Context, userID int64, holder string, until time.Time) error
	ReleaseAccountMove(ctx context.Context, userID int64, holder, why string) error
	StopAccountAgents(ctx context.Context, userID int64, also []int64) ([]model.AccountAgent, error)
	MoveAccount(ctx context.Context, m model.AccountMoveRequest, quietSince time.Time, check AccountCheck, used func(tx Tx, workspaceID int64) (bool, error)) (model.MovedAccount, error)
	FollowAccountMove(ctx context.Context, userID int64) (done bool, err error)
	ListFollowing(ctx context.Context) ([]int64, error)
	// The files of the skills that came with a moved account: see MovedSkill.
	ListMovedSkills(ctx context.Context) ([]model.MovedSkill, error)
	NextMovedSkillFile(ctx context.Context, skillID int64) (model.SkillFile, error)
	SaveMovedSkillFile(ctx context.Context, read, now model.SkillFile) error
	EndMovedSkills(ctx context.Context, userID int64, skillIDs []int64) error
	GetAccountMove(ctx context.Context, userID int64) (model.AccountMove, error)
	// MoveWorkspace gives a workspace and its forks to another account.
	MoveWorkspace(ctx context.Context, id, from, to int64, check AccountCheck, body func(taskID int64, body string) string) (model.MovedWorkspace, error)
	// ListForks lists a parent's forks; CountForks counts them.
	ListForks(ctx context.Context, parentID, userID int64) ([]model.Workspace, error)
	// ListForksAwaitingTask lists every account's forks made for a task before
	// a time, that never got it and hold no other.
	ListForksAwaitingTask(ctx context.Context, before time.Time) ([]model.Workspace, error)
	CountForks(ctx context.Context, parentID, userID int64) (int64, error)
	// CountUnfinishedTasks counts, per workspace, the tasks that would keep
	// a fork from merging. Workspaces with none are absent from the map.
	CountUnfinishedTasks(ctx context.Context, workspaceIDs []int64) (map[int64]int64, error)
	// MergeForkIntoParent moves every task of a fork, with everything that
	// follows a task, into its parent and deletes the fork, in one
	// transaction. It refuses, moving nothing, while any task is unfinished.
	MergeForkIntoParent(ctx context.Context, forkID, parentID int64) ([]int64, error)

	// Task
	// CreateTaskStoring is CreateTask, calling store in its transaction
	// once the task's row is written; an error from store creates nothing.
	CreateTaskStoring(ctx context.Context, t model.Task, store func(tx *gorm.DB, t model.Task) error) (model.Task, error)
	CreateTask(ctx context.Context, t model.Task) (model.Task, error)
	CreateTasks(ctx context.Context, tasks []model.Task) error
	// CreateTaskWithMessages writes a task and its messages together, or
	// neither.
	CreateTaskWithMessages(ctx context.Context, t model.Task, msgs []model.Message) (model.Task, error)
	GetTask(ctx context.Context, workspaceID, taskID int64, userID int64) (model.Task, error)
	// GetTaskRow is GetTask without the messages and tool calls, for a caller
	// that only changes the task row (#921).
	GetTaskRow(ctx context.Context, workspaceID, taskID int64, userID int64) (model.Task, error)
	ListTasks(ctx context.Context, req TaskFilter, userID int64) ([]model.Task, error)
	ListTasksInWorkspaces(ctx context.Context, req TaskFilter, workspaceIDs []int64) ([]model.Task, error)
	ListTasksInHand(ctx context.Context, workspaceID, userID int64, agentIDs []int64, since, asked time.Time) ([]TaskInHand, error)
	// CheckTaskOwner answers ErrNotFound unless the task is the account's, in
	// whichever workspace it is.
	CheckTaskOwner(ctx context.Context, taskID, userID int64) error
	CountTasks(ctx context.Context, req TaskFilter, userID int64) (int64, error)
	ListTaskChanges(ctx context.Context, req TaskChangesFilter, userID, excludeWorkspaceID int64) ([]model.Task, error)
	CountNewMessages(ctx context.Context, taskIDs []int64, since time.Time, excludeWorkspaceID int64) (map[int64]int, error)
	ListNewestMessages(ctx context.Context, taskIDs []int64, since time.Time, excludeWorkspaceID int64) (map[int64]model.Message, error)
	ListStatusChanges(ctx context.Context, taskIDs []int64, since time.Time, excludeWorkspaceID int64) (changed, moved map[int64]time.Time, err error)
	// UpdateTask writes only the columns of t it names, and UpdatedAt.
	UpdateTask(ctx context.Context, t model.Task, columns ...string) (model.Task, error)
	// UpdateTaskByAgent is UpdateTask for an agent of t's workspace: a
	// *TaskClosedError, and nothing written, for a task somebody else closed,
	// by the row and its history as they are when written.
	UpdateTaskByAgent(ctx context.Context, t model.Task, columns ...string) (model.Task, error)
	// BlockUntouchedTask moves the task to blocked, only while it is ongoing,
	// assigned to the agent and in workspaceID, the workspace is not archived,
	// and the person has written nothing on it since since but the messages in
	// except. False for any other, with nothing written.
	BlockUntouchedTask(ctx context.Context, workspaceID, taskID, userID int64, since time.Time, except []int64) (model.Task, bool, error)
	// EmptyMessageField empties a field of a task's message's metadata, only
	// while the task is still the workspace's and it is not archived.
	EmptyMessageField(ctx context.Context, workspaceID, taskID, userID, messageID int64, field string) error
	DeleteTask(ctx context.Context, workspaceID, taskID int64, userID int64) ([]model.TaskAttachment, error)
	// These read who may still name a file: its task, the runs of it, the
	// runs of a run, and, for one kept flat, any task of the account.
	ListTaskFiles(ctx context.Context, userID int64, ids []int64) ([]model.TaskAttachment, error)
	ListRunFiles(ctx context.Context, userID int64, parentIDs []int64) ([]model.TaskAttachment, error)
	ListStrandedRunFiles(ctx context.Context, userID int64) ([]model.TaskAttachment, error)
	ListAccountFiles(ctx context.Context, userID int64) ([]model.TaskAttachment, error)
	CountFinishedTasks(ctx context.Context, userID int64, before time.Time, except []int64) (int64, error)
	GetPanoDocsStamp(ctx context.Context) (model.DocsStamp, error)
	ListPanoDocVersions(ctx context.Context) ([]model.DocVersion, error)
	ListFilesShownInDocs(ctx context.Context, docIDs []int64) ([]model.ShownFile, error)
	ListTaskOwners(ctx context.Context, ids []int64) (map[int64]int64, error)
	ListFinishedTasks(ctx context.Context, userID int64, before time.Time, afterID int64, limit int) ([]model.Task, error)
	DeleteFinishedTask(ctx context.Context, workspaceID, taskID, userID int64, before time.Time, docs model.DocsStamp) ([]model.TaskAttachment, error)

	// Message
	CreateMessage(ctx context.Context, m model.Message) error
	PostMessage(ctx context.Context, m model.Message, t model.Task, columns ...string) (model.Task, error)
	// DecideTask is PostMessage for an approval or rejection of t: a
	// *TaskClosedError, and nothing written, for a task that is completed or
	// rejected by then.
	DecideTask(ctx context.Context, m model.Message, t model.Task, columns ...string) (model.Task, error)
	HasMessage(ctx context.Context, taskID int64, clientKey string) (bool, error)
	// ListTasksWaitedOn lists the tasks of these workspaces that have a message
	// waiting for their agent, with only what says where they are.
	ListTasksWaitedOn(ctx context.Context, workspaceIDs []int64) ([]model.Task, error)
	// ListWaitingMessages lists a task's messages waiting for its agent,
	// oldest first.
	ListWaitingMessages(ctx context.Context, taskID int64) ([]model.Message, error)
	// AgentHasMessages records that the task's agent has these messages, and
	// returns how many still waited.
	AgentHasMessages(ctx context.Context, taskID int64, ids []int64) (int64, error)
	// HoldWaitingMessages has none of the task's messages wait any more, and
	// marks each as not delivered. It returns how many waited.
	HoldWaitingMessages(ctx context.Context, taskID int64) (int64, error)
	// SendHeldMessage takes the not delivered mark off a message and writes
	// the columns of its task t in one transaction; waits says whether the
	// message now waits for the agent. ErrNotFound, and nothing written, for
	// a message without the mark.
	// It answers ErrVersionConflict when the task is no longer as was.
	SendHeldMessage(ctx context.Context, t, was model.Task, messageID int64, columns ...string) (model.Task, error)
	ListMessages(ctx context.Context, taskID int64) ([]model.Message, error)
	UpdateMessageMetadata(ctx context.Context, taskID int64, messageID int64, metadata []byte) error
	// MergeMessageMetadata changes what a message's metadata holds, with what
	// change does to it, and returns the message as written. It reads and
	// writes under one row lock, so of two changes at once neither undoes the
	// other. ErrNotFound when the task has no such message.
	MergeMessageMetadata(ctx context.Context, taskID, messageID int64, change func(metadata map[string]any) error) (model.Message, error)
	// AnswerCard answers the card in a message in one transaction, holding
	// its row: answer sees the message as it is now and returns the reply to
	// store and the value of the card's "answered" key, which is the only key
	// written. An error from answer changes nothing; ErrNotFound when the
	// task has no such message.
	AnswerCard(ctx context.Context, taskID int64, messageID int64, answer func(model.Message) (model.Message, []byte, error)) error
	// EditMessage replaces a message's text and metadata with what edit
	// makes of the message, holding its row: of two edits at once, the
	// second reads the first's result. An error from edit changes nothing;
	// ErrNotFound when the task has no such message.
	EditMessage(ctx context.Context, taskID int64, messageID int64, edit func(model.Message) (string, []byte, error)) error
	GetWorkspaceAttachments(ctx context.Context, workspaceID int64) ([]model.TaskAttachment, error)

	// Memory — the workspace's own notes, written by agents through the MCP
	// memory tools. Keyed per (owner, workspace, name); see model.Memory.
	GetMemory(ctx context.Context, userID, workspaceID int64, name string) (model.Memory, error)
	SaveMemory(ctx context.Context, m model.Memory) (model.Memory, error)
	ListMemoriesByWorkspace(ctx context.Context, userID, workspaceID int64) ([]model.Memory, error)
	ListPresets(ctx context.Context, userID, workspaceID int64) ([]model.Preset, error)
	CreatePreset(ctx context.Context, p model.Preset) (model.Preset, error)
	UpdatePreset(ctx context.Context, userID, workspaceID int64, name string, p model.Preset) (model.Preset, error)
	DeletePreset(ctx context.Context, userID, workspaceID int64, name string) error
	// An account's settings, a row per group it has saved.
	ListAccountSettings(ctx context.Context, userID int64) ([]model.AccountSetting, error)
	SaveAccountSetting(ctx context.Context, s model.AccountSetting) error
	// What an account's data export reads: everything it owns, in a fixed
	// order; tasks a page at a time. Each download is kept to count them.
	RecordAccountExport(ctx context.Context, e model.AccountExport) error
	ForgetAccountExport(ctx context.Context, id int64) error
	EndAccountExport(ctx context.Context, id int64) error
	ListAccountExportsSince(ctx context.Context, of FileOf, since time.Time) ([]time.Time, error)
	ExportPresets(ctx context.Context, userID int64) ([]model.Preset, error)
	ExportMemories(ctx context.Context, userID, afterWorkspace int64, afterName string, limit int) ([]model.Memory, error)
	ExportPanoFiles(ctx context.Context, docIDs []int64) ([]model.PanoFile, error)
	ExportPanoDocs(ctx context.Context, userID int64, now time.Time, afterID int64, limit int) ([]model.PanoDoc, error)
	ExportEventTriggers(ctx context.Context, userID int64) ([]model.EventTrigger, error)
	ExportWorkflowSteps(ctx context.Context, userID int64) ([]model.WorkflowStep, error)
	ExportTasks(ctx context.Context, userID, afterID int64, limit int) ([]model.Task, error)
	ExportTaskBlockers(ctx context.Context, userID int64) ([]model.TaskBlocker, error)
	ExportPanoDocTasks(ctx context.Context, userID int64) ([]model.PanoDocTask, error)
	ExportMessages(ctx context.Context, taskIDs []int64) ([]model.Message, error)
	ImportAccount(ctx context.Context, run AccountImportRun) error
	ExpectImportFile(ctx context.Context, key string, until time.Time) error
	CreateAccountImportJob(ctx context.Context, j model.AccountImportJob) (bool, error)
	HasAccountImportJob(ctx context.Context, of FileOf) (bool, error)
	LastAccountImportJob(ctx context.Context, of FileOf) (model.AccountImportJob, error)
	CheckDataFile(ctx context.Context, userID int64, check func(tx Tx) error) error
	ImportDataFile(ctx context.Context, run DataFileRun) (kept string, err error)
	AccountImportJobTimes(ctx context.Context, of FileOf, since time.Time) ([]time.Time, error)
	ClaimAccountImportJob(ctx context.Context, now, staleBefore time.Time) (model.AccountImportJob, bool, error)
	FinishAccountImportJob(ctx context.Context, id int64, attempts int, fileKey string, status int16, result string, now time.Time) (bool, error)
	RequeueAccountImportJob(ctx context.Context, id int64, attempts, spent int, now, due time.Time) (bool, error)
	HeartbeatAccountImportJob(ctx context.Context, id int64, attempts int, now time.Time) error
	ClaimAccountImportFile(ctx context.Context, now, until time.Time) (f model.AccountImportFile, ok bool, err error)
	PostponeAccountImportFile(ctx context.Context, f model.AccountImportFile, spent int, due time.Time) (bool, error)
	HostGaveNoAnswer(ctx context.Context, f model.AccountImportFile, spent int, due time.Time, reason string, now time.Time) error
	ImportsWithFilesOver(ctx context.Context) ([]int64, error)
	FailAccountImportFile(ctx context.Context, f model.AccountImportFile, reason string, now time.Time) (bool, error)
	ExpectFile(ctx context.Context, store, key string, until time.Time) error
	TaskWorkspace(ctx context.Context, taskID int64) (model.Workspace, error)
	AddImportedFile(ctx context.Context, in ImportedFile, now time.Time) error
	AccountImportFilesSize(ctx context.Context, userID int64, since time.Time) (int64, error)
	CountAccountImportFiles(ctx context.Context, jobID int64) ([]model.AccountImportFileCount, error)
	AccountImportFilesNow(ctx context.Context, userID, jobID int64) ([]model.AccountImportFileCount, error)
	FailedImportFileNames(ctx context.Context, userID, jobID int64, alone bool, host, reason string, most int) ([]string, error)
	StopAccountImportFiles(ctx context.Context, userID int64, reason string, now time.Time) (int64, error)
	EndAccountImportFiles(ctx context.Context, jobID int64, now time.Time) (j model.AccountImportJob, last bool, err error)
	ForgetFailedImportFiles(ctx context.Context, before time.Time) error
	// GitHub App installations an account imports private skills through.
	ListGitHubInstallations(ctx context.Context, userID int64) ([]model.GitHubInstallation, error)
	ReplaceGitHubInstallations(ctx context.Context, userID int64, rows []model.GitHubInstallation) error
	DeleteGitHubInstallation(ctx context.Context, userID, installationID int64) error
	GetGitLabConnection(ctx context.Context, userID int64) (model.GitLabConnection, error)
	SaveGitLabConnection(ctx context.Context, row model.GitLabConnection) error
	RenewGitLabConnection(ctx context.Context, row model.GitLabConnection, oldRefresh string) (bool, error)
	DeleteGitLabConnection(ctx context.Context, userID int64) error
	GetWorkspaceGitSync(ctx context.Context, userID, workspaceID int64) (model.WorkspaceGitSync, error)
	SaveWorkspaceGitSync(ctx context.Context, row model.WorkspaceGitSync) error
	ListWorkspaceGitSyncs(ctx context.Context, userID int64, also []int64) ([]model.WorkspaceGitSync, error)
	ListFailedGitSyncAccounts(ctx context.Context) ([]int64, error)
	HasFailedGitSync(ctx context.Context, userID int64) (bool, error)
	RecordWorkspaceGitSync(ctx context.Context, row model.WorkspaceGitSync) error
	DeleteWorkspaceGitSync(ctx context.Context, userID, workspaceID int64) error
	DeleteMemory(ctx context.Context, userID, workspaceID int64, name string) error
	// SystemDeleteOrphanedMemories deletes up to limit memories, of any
	// account, whose workspace is gone, and returns them without their text.
	SystemDeleteOrphanedMemories(ctx context.Context, limit int) ([]model.Memory, error)

	// Hook — WebAssembly modules that turn outside requests into events.
	// UserID 0 is a built-in. The module is in storage, never here.
	CreateHook(ctx context.Context, h model.Hook) (bool, error)
	GetHook(ctx context.Context, id, userID int64) (model.Hook, error)
	ListHooks(ctx context.Context, userID int64) ([]model.Hook, error)
	ReplaceHookModule(ctx context.Context, h model.Hook) error
	SetHookEnabled(ctx context.Context, id, userID int64, enabled bool) error
	DeleteHook(ctx context.Context, id, userID int64) (bool, error)
	ListHookRegistrationRoutes(ctx context.Context, hookID int64) ([]string, error)
	CreateHookRegistration(ctx context.Context, reg model.HookRegistration) error
	GetHookRegistration(ctx context.Context, id, userID int64) (model.HookRegistration, error)
	ListHookRegistrations(ctx context.Context, userID int64) ([]model.HookRegistration, error)
	UpdateHookRegistration(ctx context.Context, reg model.HookRegistration, columns ...string) (model.HookRegistration, error)
	SetHookRegistrationTokenHash(ctx context.Context, id, userID int64, hash string) error
	DeleteHookRegistration(ctx context.Context, id, userID int64) error
	GetHookRegistrationByID(ctx context.Context, id int64) (model.HookRegistration, error)
	CreateHookDelivery(ctx context.Context, d model.HookDelivery) error
	CountQueuedHookDeliveries(ctx context.Context, registrationID int64) (int64, error)
	ListDueHookDeliveries(ctx context.Context, now time.Time, busyHooks []int64, limit int) ([]model.DueHookDelivery, error)
	ReleaseHookDelivery(ctx context.Context, id int64, claims int32, now time.Time) error
	HoldHookDelivery(ctx context.Context, id int64, claims int32, until time.Time) error
	PublishHookDelivery(ctx context.Context, d model.HookDelivery, tasks []model.Task) error
	ListHooksInUse(ctx context.Context, limit int) ([]model.Hook, error)
	ClaimHookDelivery(ctx context.Context, id int64, claims int32, now, leaseUntil time.Time) (bool, error)
	ClaimRoutedHookDelivery(ctx context.Context, id int64, claims int32, now, leaseUntil time.Time) (bool, error)
	GetHookDelivery(ctx context.Context, id int64) (model.HookDelivery, error)
	UpdateHookDelivery(ctx context.Context, d model.HookDelivery) error
	DeleteHookDelivery(ctx context.Context, d model.HookDelivery) error
	RouteHookDelivery(ctx context.Context, d model.HookDelivery, events []model.HookPendingEvent) ([]model.HookPendingEvent, error)
	ListHookDeliveries(ctx context.Context, registrationID, userID, beforeID int64, limit int) ([]model.HookDelivery, error)
	ListLatestHookDeliveries(ctx context.Context, userID int64) ([]model.HookDelivery, error)
	ReplayHookDelivery(ctx context.Context, id, registrationID, userID int64, now time.Time) error
	DeleteHookDeliveriesBefore(ctx context.Context, before time.Time) (int64, error)

	// Skill — an account's playbooks, each on in some of its workspaces.
	// Metadata only: file content is in the storage service, and the methods
	// that drop files return the storage ids the caller must purge once the
	// transaction has committed.
	GetSkill(ctx context.Context, userID int64, name string) (model.Skill, error)
	// A link is a row left from when a skill could read a teammate's;
	// ConvertSkillLinks makes each a skill of its own at startup.
	GetSkillByID(ctx context.Context, id int64) (model.Skill, error)
	CanReadLinkedSkill(ctx context.Context, userID, skillID int64) (bool, error)
	ListSkillLinks(ctx context.Context) ([]model.Skill, error)
	ConvertSkillLink(ctx context.Context, link model.Skill, linkedTo int64, files []model.SkillFile) (bool, error)
	DeleteSkillLink(ctx context.Context, link, linkedTo int64) (bool, error)
	SearchSkills(ctx context.Context, userID int64, q string, filter SkillFilter, limit, offset int) ([]model.Skill, int64, error)
	SetSkillDisabled(ctx context.Context, skillID int64, disabled bool) error
	ReplaceSkill(ctx context.Context, s model.Skill, create bool, files []model.SkillFile, on []model.WorkspaceSkill) (model.Skill, []string, error)
	UpsertSkillFile(ctx context.Context, s model.Skill, create bool, f model.SkillFile, on []model.WorkspaceSkill, expect *int64, columns ...string) (model.Skill, model.SkillFile, string, error)
	DeleteSkillFile(ctx context.Context, s model.Skill, path string, columns ...string) (model.Skill, string, error)
	DeleteSkill(ctx context.Context, skillID int64) ([]string, error)
	GetSkillFile(ctx context.Context, skillID int64, path string) (model.SkillFile, error)
	ListSkillFiles(ctx context.Context, skillID int64) ([]model.SkillFile, error)
	ListSkillWorkspaces(ctx context.Context, skillIDs []int64) (map[int64][]int64, error)
	TurnSkillOn(ctx context.Context, on model.WorkspaceSkill) error
	TurnSkillOff(ctx context.Context, skillID, workspaceID int64) (bool, error)
	ListLegacySkills(ctx context.Context) ([]model.Skill, error)
	ListLegacySkillShares(ctx context.Context, skillID int64) ([]int64, error)
	MoveLegacySkill(ctx context.Context, fromWorkspaceID int64, s model.Skill, files []model.SkillFile, on []model.WorkspaceSkill) (bool, error)
	MergeLegacySkill(ctx context.Context, from model.Skill, into int64, on []model.WorkspaceSkill) ([]string, error)

	// Pano — an account's board of markdown docs, written by every workspace
	// of the account. Metadata only, like skills: the methods that drop files
	// return the storage ids the caller must purge once they have committed.
	// A doc expired by now is not there for any of them but the sweep's.
	ListPanoDocs(ctx context.Context, userID int64, now time.Time) ([]model.PanoDoc, error)
	GetPanoDoc(ctx context.Context, userID, id int64, now time.Time) (model.PanoDoc, error)
	// PanoDocWorkspace is the workspace that last wrote a Pano doc of the
	// account's, or wrote it first; 0 when none did.
	PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error)
	ListExpiredPanoDocs(ctx context.Context, now time.Time, limit int) ([]model.PanoDoc, error)
	SavePanoDoc(ctx context.Context, d model.PanoDoc, create bool, add []model.PanoFile, drop []int64, links []model.PanoDocTask) error
	ListPanoFiles(ctx context.Context, docID int64) ([]model.PanoFile, error)
	AddPanoFiles(ctx context.Context, userID, docID int64, files []model.PanoFile) error
	ListPanoComments(ctx context.Context, docID int64) ([]model.PanoComment, error)
	AddPanoComment(ctx context.Context, userID int64, c model.PanoComment) error
	DeletePanoDoc(ctx context.Context, userID, id int64) ([]string, error)
	LinkPanoDocTasks(ctx context.Context, links []model.PanoDocTask) (int64, error)
	ListPanoDocTasks(ctx context.Context, userID int64, docIDs []int64) ([]PanoTaskStatus, error)
	ListPanoTaskStatuses(ctx context.Context, userID int64, ids []int64) ([]PanoTaskStatus, error)
	ClearPanoUnticked(ctx context.Context, userID, taskID int64) error
	ListPanoDocIDsOfTask(ctx context.Context, userID, taskID int64) ([]int64, error)
	ListPanoDocsOfTask(ctx context.Context, userID, taskID int64, now time.Time) ([]model.PanoDoc, error)
	ListOngoingAgentTaskIDs(ctx context.Context, userID, workspaceID int64, limit int) ([]int64, error)
	SetPanoChecklistDone(ctx context.Context, userID, docID int64, done int) error
	ListPanoDocsNamingTasks(ctx context.Context, afterID int64, limit int) ([]model.PanoDoc, error)
	CreateTaskLinkingPanoDoc(ctx context.Context, t model.Task, link model.PanoDocTask, now time.Time) (model.Task, error)

	// SiteShare — a website shared from the Chrome extension into a
	// workspace. Unique on (user, origin): one site, one workspace.
	ConnectSiteBrowser(ctx context.Context, by model.SiteBrowser) error
	UpsertSiteShare(ctx context.Context, s model.SiteShare, connectionID int64, made bool) (model.SiteShare, error)
	DeleteSiteShare(ctx context.Context, by model.SiteBrowser, origin string) (bool, error)
	ForgetSiteShare(ctx context.Context, by model.SiteBrowser, origin string) error
	DeleteSiteShareAsFiled(ctx context.Context, by model.SiteBrowser, origin string, workspaceID int64) (bool, error)
	ListSiteSharesForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.SiteShare, error)
	ListSiteSharesForUser(ctx context.Context, userID int64) ([]model.SiteShare, error)
	GetSiteShare(ctx context.Context, workspaceID, userID int64, origin string) (model.SiteShare, error)
	AllowSiteTool(ctx context.Context, workspaceID, userID int64, origin, tool string) (bool, error)

	// Machine — an enrolled computer running agentrqd, and the short-lived
	// codes used to enrol one. See internal/controller/machine for the rules.
	CreateEnrolmentCode(ctx context.Context, c model.EnrolmentCode) (model.EnrolmentCode, error)
	GetEnrolmentCode(ctx context.Context, codeHash string) (model.EnrolmentCode, error)
	ConsumeEnrolmentCode(ctx context.Context, id, machineID int64, at time.Time) (bool, error)
	CreateMachine(ctx context.Context, m model.Machine) (model.Machine, error)
	GetMachineByTokenHash(ctx context.Context, tokenHash string) (model.Machine, error)
	EndMachineRenewal(ctx context.Context, renewal MachineRenewal) (bool, error)
	SetNextMachineToken(ctx context.Context, renewal MachineRenewal, tokenHash string) (bool, error)
	PromoteMachineToken(ctx context.Context, id int64, current, next string) (bool, error)
	MachineTokenNotKept(ctx context.Context, id, userID int64, sentHash string) (bool, error)
	RecordMachineConnection(ctx context.Context, id int64, from, instanceID string, at, heardSince, confirmedSince time.Time) error
	RecordMachineContested(ctx context.Context, id int64, at time.Time) error
	ConfirmMachine(ctx context.Context, id, userID int64, from string, number int64, confirmedSince time.Time) (bool, error)
	GetMachine(ctx context.Context, id, userID int64) (model.Machine, error)
	ListMachines(ctx context.Context, userID int64) ([]model.Machine, error)
	UpdateMachine(ctx context.Context, m model.Machine, columns ...string) (model.Machine, error)
	DeleteMachine(ctx context.Context, id, userID int64) error
	TouchMachine(ctx context.Context, id int64, from string, since time.Time, held bool, at, heardSince time.Time, instanceID string) error
	ReleaseMachine(ctx context.Context, id int64, instanceID string, since time.Time) error
	CreateSession(ctx context.Context, s model.Session, again bool) (model.Session, error)
	MarkSessionRestarting(ctx context.Context, id, userID int64, holder string, stopAsked bool, now, until time.Time) (bool, error)
	ReplaceSession(ctx context.Context, old int64, holder string, s model.Session) (model.Session, bool, error)
	AbandonSessionRestart(ctx context.Context, id int64, holder string) error
	GetSession(ctx context.Context, id, userID int64) (model.Session, error)
	RecordMachineMetrics(ctx context.Context, m model.Machine) error
	RecordAvailableVersion(ctx context.Context, id int64, version string) error
	RecordMachineVersion(ctx context.Context, id int64, version string) error
	CountLiveSessionsByUser(ctx context.Context, userID int64) (map[int64]int, error)
	ReconcileSessions(ctx context.Context, machineID int64, running []int64, startedAfter time.Time) error
	SessionsOnMachine(ctx context.Context, machineID int64, ids []int64) ([]model.Session, error)
	ResumeSession(ctx context.Context, id, machineID int64) (bool, error)
	DeleteFinishedSession(ctx context.Context, id int64) error
	StaleSessions(ctx context.Context, machineID, userID int64, tokenKey string, since time.Time) ([]model.Session, error)
	KeepSessionForRestart(ctx context.Context, id, machineID int64, exitCode *int, endedAt time.Time, restored bool) error
	RestartingSessions(ctx context.Context, workspaceID, userID int64) ([]model.Session, error)
	ClaimRestart(ctx context.Context, id int64, holder string, now, until time.Time) (bool, error)
	ReleaseRestart(ctx context.Context, id int64, holder string) error
	DeleteSessionStartedAgain(ctx context.Context, id int64) error
	FillSessionTokenKeys(ctx context.Context, tokenKey, otherKey string) error
	RecordStopAsked(ctx context.Context, id, userID int64) error
	MarkStaleSessionsAway(ctx context.Context, seenBefore time.Time) (int64, error)
	DeleteExpiredAwaySessions(ctx context.Context, awayBefore time.Time) (int64, error)
	DeleteFinishedSessions(ctx context.Context) (int64, error)
	ListSessionsByMachine(ctx context.Context, machineID, userID int64) ([]model.Session, error)
	ActiveSessionForWorkspace(ctx context.Context, workspaceID, userID int64) (model.Session, error)
	ActiveSessionsForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.Session, error)
	RecordForkFolder(ctx context.Context, workspaceID, machineID, userID int64) error
	ForkFolderMachines(ctx context.Context, workspaceID, userID int64) ([]int64, error)
	ListWorkspaceIDResets(ctx context.Context, since time.Time) ([]model.WorkspaceIDReset, error)
	ListAccountIDResets(ctx context.Context, since time.Time) ([]model.AccountIDReset, error)
	WorkspaceNamesByID(ctx context.Context, ids []int64, userID int64) (map[int64]string, error)
	UpdateSessionState(ctx context.Context, id, machineID int64, status string, exitCode *int, endedAt *time.Time, restored bool) error
	RecordSessionActivity(ctx context.Context, machineID int64, sessions []model.SessionActivity) error
	RecordSessionOptions(ctx context.Context, id, userID int64, modelID, effort string) error
	RecordSessionAsking(ctx context.Context, id, machineID int64, asking bool) (model.Session, bool, error)
	ListLiveSessionsByUser(ctx context.Context, userID int64) ([]model.Session, error)
	LatestOngoingAgentTasks(ctx context.Context, userID int64) (map[int64]int64, error)
	ListOngoingAgentTasks(ctx context.Context, userID int64, workspaceIDs []int64) ([]model.Task, error)
	TasksAwaitingAPerson(ctx context.Context, userID int64, taskIDs []int64) ([]int64, error)

	// ToolCall
	CreateToolCall(ctx context.Context, tc model.ToolCall, userID int64) (model.ToolCall, error)
	ListToolCalls(ctx context.Context, taskID, before int64, limit int) ([]model.ToolCall, error)
	ListTurnToolCalls(ctx context.Context, taskID, workspaceID int64, since time.Time) ([]model.ToolCall, error)
	UpdateToolCallStatus(ctx context.Context, id int64, status, output string) (model.ToolCall, error)
	UpdateToolCallsWorkspaceID(ctx context.Context, taskID int64, workspaceID int64) error
	SaveTaskPlan(ctx context.Context, p model.TaskPlan, workspaceID, userID int64) (model.TaskPlan, error)
	DeleteTaskPlan(ctx context.Context, taskID, workspaceID, userID int64) error
	GetTaskPlan(ctx context.Context, taskID int64) (model.TaskPlan, error)
	SaveTaskAgentSession(ctx context.Context, s model.TaskAgentSession, workspaceID, userID int64) error
	NameTaskAgent(ctx context.Context, taskID, workspaceID, userID, from, agentID int64) error
	GetTaskAgentSession(ctx context.Context, taskID, workspaceID, userID int64) (model.TaskAgentSession, error)
	DeleteTaskAgentSession(ctx context.Context, taskID int64) error
	SetTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt *time.Time) (bool, error)
	ListCutTaskAgentTurns(ctx context.Context, workspaceID, userID, agentID int64) ([]model.TaskAgentSession, error)
	ListMovableTaskAgentTurns(ctx context.Context, workspaceID, userID, agentID int64) ([]model.TaskAgentSession, error)
	ListMarkedTaskAgentTurns(ctx context.Context, workspaceID, userID int64) ([]model.TaskAgentSession, error)
	StartTaskAgentCarryOn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int, at time.Time) (bool, error)
	RaiseTaskAgentCarryOns(ctx context.Context, taskID, workspaceID, userID int64, atLeast int) error
	TakeOverTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int) (bool, error)
	EndTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int) (bool, error)
	StartTaskAgentQuestion(ctx context.Context, taskID, workspaceID, userID int64, at time.Time) (bool, error)
	ListTaskStateTransitions(ctx context.Context, taskID int64) ([]model.TaskStateTransition, error)
	ListTaskPersonIDs(ctx context.Context, taskID int64) ([]int64, error)
	ListLastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]model.TaskStateTransition, error)
	ListTaskHistories(ctx context.Context, taskIDs []int64) (map[int64][]model.TaskStateTransition, error)
	CreateAgents(ctx context.Context, agents []model.Agent) error
	CreateAgentModels(ctx context.Context, models []model.AgentModel) error
	// RecordAgentNote files the note a task was handed to its agent with and
	// points the task at it; GetAgentNote reads one back.
	RecordAgentNote(ctx context.Context, userID, taskID int64, text string) error
	GetAgentNote(ctx context.Context, id int64) (model.AgentNote, error)
	ListAgents(ctx context.Context, ids []int64) ([]model.Agent, error)
	ListAgentModels(ctx context.Context, ids []int64) ([]model.AgentModel, error)
	CreateAgentEfforts(ctx context.Context, efforts []model.AgentEffort) error
	ListAgentEfforts(ctx context.Context, ids []int64) ([]model.AgentEffort, error)
	CreateAgentModes(ctx context.Context, modes []model.AgentMode) error
	ListAgentModes(ctx context.Context, ids []int64) ([]model.AgentMode, error)

	SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error)
	SystemGetTask(ctx context.Context, id int64) (model.Task, error)
	SystemGetMessage(ctx context.Context, id int64) (model.Message, error)
	SystemGetUser(ctx context.Context, id int64) (model.User, error)

	// Account deletion
	DeleteAccount(ctx context.Context, userID int64, at time.Time) error
	// AccountDeleted reports whether the account was deleted.
	AccountDeleted(ctx context.Context, userID int64) (bool, error)
	ClearDeletedAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error)
	EmptyAccount(ctx context.Context, userID int64, at time.Time, stillDue AccountCheck) (model.DeletedAccount, error)
	CountAccountData(ctx context.Context, userID int64) (map[string]int64, error)
	ListAccountsDeletedSince(ctx context.Context, since time.Time) ([]int64, error)
	RaiseAgentTokenNumber(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error)
	RaiseAgentTokenNumberSeen(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64, seen []Connection) (int64, error)
	AgentTokenNumber(ctx context.Context, userID int64) (int64, error)
	ListAgentTokenNumbers(ctx context.Context) (map[int64]int64, error)
	ListAccountsToClear(ctx context.Context, since, clearedBefore time.Time) ([]int64, error)
	ListDeletedFiles(ctx context.Context, store, after string, limit int) ([]model.DeletedFile, error)
	ForgetDeletedFile(ctx context.Context, f model.DeletedFile) error
	ClaimFlatAttachments(ctx context.Context, files []model.FlatFile) error
	FlatAttachmentOwner(ctx context.Context, id string) (int64, error)
	SystemListTasksByStatus(ctx context.Context, status string) ([]model.Task, error)
	// The tasks PauseTasksOf paused, until StartPausedTasks starts them again.
	ListPausedTasks(ctx context.Context, accountID int64, limit int) ([]PausedTask, error)
	CountPausedTasks(ctx context.Context, accountID int64) (int64, error)
	StartPausedTasks(ctx context.Context, accountID, personID int64, ids []int64, at time.Time, again func(cronSchedule string, dueAt int64, paused time.Time) (string, int64)) ([]model.Task, error)
	// The triggers and steps PauseTasksOf paused too, what an agent made that
	// nobody is known for, and what somebody who left may still reach.
	ListPausedAutomations(ctx context.Context, accountID int64, limit int) (PausedAutomations, error)
	ListAgentAutomations(ctx context.Context, accountID int64, limit int) (PausedAutomations, error)
	ListAgentSchedules(ctx context.Context, accountID int64, limit int) ([]model.Task, error)
	CountPausedAutomations(ctx context.Context, accountID int64) (int64, error)
	StartPausedAutomations(ctx context.Context, accountID, personID int64, triggerIDs, stepIDs []int64, all bool, at time.Time) ([]int64, []int64, error)
	ListLeavers(ctx context.Context, accountID int64) ([]int64, error)
	ListAccountSlackChannels(ctx context.Context, accountID int64) ([]model.SlackChannelLink, error)
	SystemCheckTaskExists(ctx context.Context, workspaceID, parentID int64, status string) (bool, error)
	SystemCreateCronRun(ctx context.Context, t model.Task) (bool, error)
	SystemStartOneTimeTask(ctx context.Context, t, read model.Task) (bool, error)
	// SystemSetCronDue records when the schedule of task id is next due,
	// while it is still that schedule.
	SystemSetCronDue(ctx context.Context, id int64, schedule string, dueAt int64) error
	GetDetailedWorkspaceStats(ctx context.Context, workspaceID int64, startTime, endTime int64) (model.DetailedStats, error)
	// GetDetailedStatsOfWorkspaces is GetDetailedWorkspaceStats summed over
	// the given workspaces, whoever owns them.
	GetDetailedStatsOfWorkspaces(ctx context.Context, workspaceIDs []int64, startTime, endTime int64) (model.DetailedStats, error)
	GetDetailedUserStats(ctx context.Context, userID int64, startTime, endTime int64) (model.UserStats, error)
	GetWorkspaceTaskCounts(ctx context.Context, workspaceID int64) (int64, int64, error)
	GetWorkspaceTaskCountsByCategory(ctx context.Context, workspaceID int64, userID int64) (map[string]int64, error)
	GetTaskCountsWithForks(ctx context.Context, workspaceID int64, userID int64) (map[string]int64, error)
	GetTaskCountsByWorkspace(ctx context.Context, userID int64) (map[int64]map[string]int64, error)
	ListTaskPreviews(ctx context.Context, userID int64, perWorkspace int) ([]model.Task, error)

	// Telemetry aggregation — hourly/daily/monthly rollups (see
	// model.HourlyTelemetry) and the claim row that stops two backend
	// instances aggregating the same period twice.
	ClaimTelemetryAggregation(ctx context.Context, aggregationType, periodKey string) (bool, error)
	AggregateHourlyTelemetry(ctx context.Context, periodStart, periodEnd int64) error
	AggregateDailyTelemetry(ctx context.Context, periodStart, periodEnd int64) error
	AggregateMonthlyTelemetry(ctx context.Context, periodStart, periodEnd int64) error
	LatestTelemetryAggregation(ctx context.Context, aggregationType string) (string, bool, error)

	// Task latency — one row per closed task (model.TaskLatency) and its
	// hourly/daily/monthly rollups, claimed like the telemetry ones.
	AggregateHourlyTaskLatency(ctx context.Context, periodStart, periodEnd int64) error
	AggregateDailyTaskLatency(ctx context.Context, periodStart, periodEnd int64) error
	AggregateMonthlyTaskLatency(ctx context.Context, periodStart, periodEnd int64) error
	ListTaskLatencies(ctx context.Context, workspaceID, userID, start, end int64) ([]model.TaskLatency, error)
	ListTaskLatencyRollups(ctx context.Context, g tasklatency.Granularity, workspaceID, userID, start, end int64) ([]model.TaskLatencyRollup, error)
	BackfillTaskLatency(ctx context.Context, hourCut, dayCut int64) (int, error)
	// MoveForkStatistics gives every fork's statistics to its parent, and
	// answers how many forks had some.
	MoveForkStatistics(ctx context.Context) (int, error)
	FindUserByEmail(ctx context.Context, email string) (model.User, error)
	CreateUser(ctx context.Context, u model.User) (model.User, error)
	CountAccountsWithEmails(ctx context.Context, emails []string) (int64, error)
	SystemListUsers(ctx context.Context, ids []int64) ([]model.User, error)
	FindUserByEmailFold(ctx context.Context, email string) (model.User, error)
	CountUsers(ctx context.Context) (int64, error)
	UpdateUser(ctx context.Context, u model.User) (model.User, error)
	// GetNextTask is the agent task waiting longest to be started among those
	// naming one of agentIDs, 0 standing for no agent.
	GetNextTask(ctx context.Context, workspaceID int64, userID int64, agentIDs []int64) (model.Task, error)
	// ChangeTaskBlockers adds and removes what t waits on, all or nothing. It
	// is ErrVersionConflict when t's status is no longer t.IfStatus, a
	// *dataerr.BlockerLoop when tasks would wait on each other, and
	// dataerr.ErrTooManyBlockers when t would wait on more than limit.
	ChangeTaskBlockers(ctx context.Context, t model.Task, add, remove []int64, limit int64) error
	// ListTaskBlockers is the tasks taskID waits on, and those waiting on it,
	// each with only its id, workspace, title and status.
	ListTaskBlockers(ctx context.Context, userID, taskID int64) (blockedBy, blocks []model.Task, err error)
	// ListWaitingTasks is the unfinished tasks waiting on blockerID, each with
	// only its id, workspace and account.
	ListWaitingTasks(ctx context.Context, blockerID int64) ([]model.Task, error)
	// ListTaskRows is userID's tasks among ids, each with only its id,
	// workspace, status and schedule.
	ListTaskRows(ctx context.Context, userID int64, ids []int64) ([]model.Task, error)
	// CountOpenBlockers is how many tasks not completed each of taskIDs waits
	// on; one that waits on none is left out.
	CountOpenBlockers(ctx context.Context, taskIDs []int64) (map[int64]int, error)
	GetGlobalTaskStats(ctx context.Context, userID int64) (pending, scheduled int64, err error)

	// Slack integration
	// ReplaceSlackWorkspaceLink writes link over old, the link as it was read:
	// ErrNotFound when that one is no longer there, so that one disconnected or
	// changed meanwhile is never written back. A new team or channel is claimed
	// as ClaimSlackWorkspaceLink claims it, and false is one taken.
	ReplaceSlackWorkspaceLink(ctx context.Context, link, old model.SlackWorkspaceLink) (bool, error)
	SetSlackWorkspaceChannel(ctx context.Context, workspaceID int64, channelID, name string, autoCreated bool) error
	// SetSlackWorkspaceTeam gives a link saved without its team or its
	// organisation both, and leaves any other as it is, one that has another
	// token than the one Slack was asked with too.
	SetSlackWorkspaceTeam(ctx context.Context, workspaceID int64, token, teamID, enterpriseID string) error
	GetSlackWorkspaceLink(ctx context.Context, workspaceID int64) (model.SlackWorkspaceLink, error)
	// ClaimSlackWorkspaceLink saves link, unless another account's workspace
	// is linked to its channel in the same Slack team, in the organisation-wide
	// install over it, or in a team not known: then it saves nothing and
	// answers false. Two teams may share a channel.
	ClaimSlackWorkspaceLink(ctx context.Context, link model.SlackWorkspaceLink) (bool, error)
	// ClaimSlackWorkspaceChannel is SetSlackWorkspaceChannel for a channel new
	// to the link, under the rule of ClaimSlackWorkspaceLink. Beside an
	// organisation-wide install, a link whose organisation is not known may be
	// of the same one: the channel is taken then too.
	ClaimSlackWorkspaceChannel(ctx context.Context, workspaceID int64, channelID, name string, autoCreated bool) (bool, error)
	// ListSlackWorkspaceLinksByChannel lists the channel's links whose
	// workspace is still there, the oldest workspace first.
	ListSlackWorkspaceLinksByChannel(ctx context.Context, channelID string) ([]model.SlackChannelLink, error)
	// ListSlackWorkspaceLinks lists every link whose workspace is there.
	ListSlackWorkspaceLinks(ctx context.Context) ([]model.SlackChannelLink, error)
	// ListSlackWorkspaceLinksWithoutWorkspace lists, by workspace id from
	// after, at most limit links whose workspace is gone.
	ListSlackWorkspaceLinksWithoutWorkspace(ctx context.Context, after int64, limit int) ([]model.SlackWorkspaceLink, error)
	// DeleteSlackWorkspaceLinkWithoutWorkspace deletes the link if its
	// workspace is still gone, and reports whether it did.
	DeleteSlackWorkspaceLinkWithoutWorkspace(ctx context.Context, workspaceID int64) (bool, error)
	// DeleteSlackWorkspaceLinkWithToken deletes the workspace's link if it
	// still holds token, as stored, and reports whether it did.
	DeleteSlackWorkspaceLinkWithToken(ctx context.Context, workspaceID int64, token string) (bool, error)
	DeleteSlackWorkspaceLink(ctx context.Context, workspaceID int64) error
	// DeleteSlackWorkspaceLinkTo deletes the workspace's link if it is to the channel.
	DeleteSlackWorkspaceLinkTo(ctx context.Context, workspaceID int64, channelID string) error
	UpsertSlackTaskThread(ctx context.Context, thread model.SlackTaskThread) error
	UpdateSlackTaskThreadWorkspaceID(ctx context.Context, taskID int64, workspaceID int64) error
	// ClaimSlackFilesNotice reports whether the caller is the one to say in
	// the task's thread that files cannot be read: true once a thread.
	ClaimSlackFilesNotice(ctx context.Context, taskID int64) (bool, error)
	// ReleaseSlackFilesNotice gives the claim back, for a notice Slack did not
	// take.
	ReleaseSlackFilesNotice(ctx context.Context, taskID int64) error
	GetSlackTaskThreadByTask(ctx context.Context, taskID int64) (model.SlackTaskThread, error)
	GetSlackTaskThreadByChannel(ctx context.Context, channelID, threadTS string) (model.SlackTaskThread, error)

	// Push subscriptions
	SavePushSubscription(ctx context.Context, sub model.PushSubscription) error
	DeletePushSubscription(ctx context.Context, userID int64, endpoint string) error
	DeletePushSubscriptionByWorkspace(ctx context.Context, userID int64, workspaceID int64, endpoint string) error
	GetPushSubscriptionForWorkspace(ctx context.Context, userID int64, workspaceID int64, endpoint string) (bool, error)
	ListPushSubscriptionsByUserAndWorkspace(ctx context.Context, userID int64, workspaceID int64) ([]model.PushSubscription, error)

	// Events
	CreateEvent(ctx context.Context, e model.Event) (model.Event, error)
	GetEvent(ctx context.Context, id int64, userID int64) (model.Event, error)
	GetEventByName(ctx context.Context, name string, userID int64) (model.Event, error)
	ListEventsByUser(ctx context.Context, userID int64) ([]model.Event, error)
	UpdateEvent(ctx context.Context, id int64, userID int64, payloadGuidelines string) (model.Event, error)
	DeleteEvent(ctx context.Context, id int64, userID int64) error

	// EventTriggers
	CreateEventTrigger(ctx context.Context, t model.EventTrigger) (model.EventTrigger, error)
	GetEventTrigger(ctx context.Context, id int64, userID int64) (model.EventTrigger, error)
	ListEventTriggersByEvent(ctx context.Context, eventID int64, userID int64) ([]model.EventTrigger, error)
	// ListEventTriggerEventIDsByUser returns the event of each of an
	// account's triggers, one row a trigger, with no other field read.
	ListEventTriggerEventIDsByUser(ctx context.Context, userID int64) ([]int64, error)
	SystemListEventTriggersByEventID(ctx context.Context, eventID int64) ([]model.EventTrigger, error)
	ListAllowAllCommandsEventIDs(ctx context.Context, userID int64, eventIDs []int64) ([]int64, error)
	UpdateEventTrigger(ctx context.Context, id int64, userID int64, t model.EventTrigger, columns ...string) (model.EventTrigger, error)
	DeleteEventTrigger(ctx context.Context, id int64, userID int64) error
	// SystemDeleteOrphanedEventRouting deletes the triggers and workflow steps
	// whose workspace is deleted or archived, returning how many rows went.
	SystemDeleteOrphanedEventRouting(ctx context.Context) (int64, error)
	ListTasksByTriggerID(ctx context.Context, triggerID int64, userID int64) ([]model.Task, error)

	// Workflows
	CreateWorkflow(ctx context.Context, w model.Workflow) (model.Workflow, error)
	GetWorkflow(ctx context.Context, id int64, userID int64) (model.Workflow, error)
	ListWorkflowsByUser(ctx context.Context, userID int64) ([]model.Workflow, error)
	UpdateWorkflow(ctx context.Context, w model.Workflow, columns ...string) (model.Workflow, error)
	DeleteWorkflow(ctx context.Context, id int64, userID int64) error

	// WorkflowSteps
	CreateWorkflowStep(ctx context.Context, s model.WorkflowStep, check func(steps []model.WorkflowStep) error) (model.WorkflowStep, error)
	ListWorkflowStepsByWorkflow(ctx context.Context, workflowID int64, userID int64) ([]model.WorkflowStep, error)
	// ListWorkflowStepLinksByUser returns every step of an account's
	// workflows with only its workflow, events and workspace read.
	ListWorkflowStepLinksByUser(ctx context.Context, userID int64) ([]model.WorkflowStep, error)
	DeleteWorkflowStep(ctx context.Context, id int64, userID int64) error
	UpdateWorkflowStep(ctx context.Context, s model.WorkflowStep, columnsOver func(now model.WorkflowStep, others []model.WorkflowStep) ([]string, error)) (model.WorkflowStep, error)
	// SystemListWorkflowStepsByEvent resolves the fan-out for one hop of a
	// workflow run. Deliberately userID-free: the consumer runs outside any
	// request and keys off the workflow the originating task already carried.
	SystemListWorkflowStepsByEvent(ctx context.Context, workflowID int64, eventID int64) ([]model.WorkflowStep, error)
	ListTasksByWorkflowID(ctx context.Context, workflowID int64, userID int64) ([]model.Task, error)
	ReplaceWorkflow(ctx context.Context, w model.Workflow, steps []model.WorkflowStep, check func(model.Workflow, []model.WorkflowStep) error) (model.Workflow, error)
}

type repository struct {
	db dbconn.DBConn
	// accounts is where the accounts are kept, read at each use: the server
	// sets it once its add-ons are built.
	accounts func() addon.Accounts
}

// New returns the repository on db, with root's account alone.
func New(db dbconn.DBConn) Repository {
	return NewWithAccounts(db, accounts.RootOnly)
}

// NewWithAccounts returns the repository on db, with the accounts in the store
// kept answers.
func NewWithAccounts(db dbconn.DBConn, kept func() addon.Accounts) Repository {
	return &repository{db: db, accounts: kept}
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(ctx)
}

// ── Workspaces ──────────────────────────────────────────────────────────────────

// ErrWorkspaceArchived refuses a fork of a workspace that is archived.
const ErrWorkspaceArchived err = "the workspace is archived"

// CreateWorkspace stores a new workspace as given. GORM leaves a zero value
// out of the INSERT when its column has a default, and reads the default back
// into p, so a false ClearContextDefault would become the column's true; it
// is written back in the same transaction.
//
// A fork takes its parent's settings as they stand, held until it is stored: a
// change to them reaches the forks there are, and this one would miss it.
func (r *repository) CreateWorkspace(ctx context.Context, p model.Workspace) (model.Workspace, error) {
	err := r.change(ctx, func(tx *gorm.DB) error {
		if p.ForkOfID != 0 {
			parent, err := lockWorkspace(tx, p.ForkOfID, p.UserID)
			if err != nil {
				return err
			}
			// Archived since the caller read it.
			if parent.ArchivedAt != nil {
				return ErrWorkspaceArchived
			}
			p.TakeForkSettings(parent)
		}
		clearContext := p.ClearContextDefault
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		if !clearContext {
			p.ClearContextDefault = false
			if err := tx.Model(&model.Workspace{}).Where("id = ?", p.ID).Update("clear_context_default", false).Error; err != nil {
				return err
			}
		}
		return objectCreated(tx, addon.ObjectWorkspace, p.ID, p.UserID)
	})
	if err != nil {
		return model.Workspace{}, err
	}
	return p, nil
}

func (r *repository) GetWorkspace(ctx context.Context, id int64, userID int64) (model.Workspace, error) {
	var p model.Workspace
	err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Workspace{}, ErrNotFound
	}
	return p, err
}

func (r *repository) CheckWorkspaceAccess(ctx context.Context, id int64, userID int64) (bool, error) {
	var count int64
	err := r.conn(ctx).Model(&model.Workspace{}).Where("id = ? AND user_id = ?", id, userID).Count(&count).Error
	return count > 0, err
}

// IsSupervisorWorkspace reports whether a workspace is the user's supervisor or
// a fork of it: the ones whose agent has the account-wide server. One that is
// gone, or another account's, is not.
func (r *repository) IsSupervisorWorkspace(ctx context.Context, id int64, userID int64) (bool, error) {
	return isSupervisor(r.conn(ctx), id, userID)
}

func isSupervisor(tx *gorm.DB, id, userID int64) (bool, error) {
	root, found, err := forkRoot(tx, id, userID)
	return found && root.IsSupervisor(), err
}

// PersonSetsAllowAll reports whether only a person turns on allow-all for a
// workspace's tasks: a supervisor's, or a fork's of one. A fork whose parent
// is gone counts, since it can no longer be told what it was a fork of.
func (r *repository) PersonSetsAllowAll(ctx context.Context, id int64, userID int64) (bool, error) {
	root, found, err := forkRoot(r.conn(ctx), id, userID)
	return err == nil && (!found || root.IsSupervisor()), err
}

// maxForkDepth ends forkRoot's walk on rows that name each other. A fork of a
// fork is refused, so one step is what there is.
const maxForkDepth = 8

// forkRoot is the workspace a fork, or a fork of one, was made from, and the
// workspace itself when it is no fork; not found when any on the way is gone.
func forkRoot(tx *gorm.DB, id, userID int64) (model.Workspace, bool, error) {
	for range maxForkDepth {
		w, err := supervisorFields(tx, id, userID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Workspace{}, false, nil
		}
		if err != nil || w.ForkOfID == 0 {
			return w, err == nil, err
		}
		id = w.ForkOfID
	}
	return model.Workspace{}, false, nil
}

// supervisorFields reads what model.Workspace.IsSupervisor looks at, and not
// the icon and texts: every call to the account-wide server asks.
func supervisorFields(tx *gorm.DB, id, userID int64) (model.Workspace, error) {
	var w model.Workspace
	err := tx.Select("id", "name", "fork_of_id").Where("id = ? AND user_id = ?", id, userID).Take(&w).Error
	return w, err
}

func (r *repository) ListWorkspaces(ctx context.Context, userID int64, includeArchived bool) ([]model.Workspace, error) {
	var workspaces []model.Workspace
	query := r.conn(ctx).Where("user_id = ?", userID)
	if !includeArchived {
		query = query.Where("archived_at IS NULL")
	}
	err := query.Order("created_at desc").Find(&workspaces).Error
	return workspaces, err
}

// HasArchivedWorkspaces reports whether any of the user's workspaces is archived.
func (r *repository) HasArchivedWorkspaces(ctx context.Context, userID int64) (bool, error) {
	var n int64
	err := r.conn(ctx).Model(&model.Workspace{}).Where("user_id = ? AND archived_at IS NOT NULL", userID).Count(&n).Error
	return n > 0, err
}

// ListWorkspacesByActivity lists the user's workspaces that are not archived,
// id and name only, the one whose tasks changed last first; one with no task
// counts from when it was created.
func (r *repository) ListWorkspacesByActivity(ctx context.Context, userID int64) ([]model.Workspace, error) {
	var workspaces []model.Workspace
	err := r.conn(ctx).
		Select("id", "name").
		Where("user_id = ? AND archived_at IS NULL", userID).
		Order("COALESCE((SELECT MAX(tasks.updated_at) FROM tasks WHERE tasks.workspace_id = workspaces.id), workspaces.created_at) DESC, workspaces.id DESC").
		Find(&workspaces).Error
	return workspaces, err
}

// UpdateWorkspace writes the fields of p it names over the workspace that is
// still there, and returns it as it now stands. When it is no fork, the
// settings its forks inherit are written to every one of them in the same
// transaction, so a fork never runs with settings its parent no longer has.
func (r *repository) UpdateWorkspace(ctx context.Context, p model.Workspace, columns ...string) (model.Workspace, error) {
	var out model.Workspace
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		out, err = updateWorkspace(tx, p, columns)
		return err
	})
	if err != nil {
		return model.Workspace{}, err
	}
	return out, nil
}

// UpdateWorkspaceNotifications is UpdateWorkspace for a change of part of the
// notification settings: merge is given them as stored, held meanwhile, and
// answers what to store. Merged with a copy read earlier, a switch turned
// since would be turned back.
func (r *repository) UpdateWorkspaceNotifications(ctx context.Context, p model.Workspace, merge func(stored datatypes.JSON) datatypes.JSON, columns ...string) (model.Workspace, error) {
	var out model.Workspace
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := lockWorkspace(tx, p.ID, p.UserID)
		if err != nil {
			return err
		}
		p.NotificationSettings = merge(now.NotificationSettings)
		out, err = updateWorkspace(tx, p, columns)
		return err
	})
	if err != nil {
		return model.Workspace{}, err
	}
	return out, nil
}

// updateWorkspace is UpdateWorkspace inside tx.
func updateWorkspace(tx *gorm.DB, p model.Workspace, columns []string) (model.Workspace, error) {
	out, err := updateRowIn(tx, p, owned(p.ID, p.UserID), workspaceColumns, columns)
	if err != nil || out.ForkOfID != 0 {
		return out, err
	}
	// From the row as it stands, not p: p was read before this write.
	return out, tx.Model(&model.Workspace{}).
		Where("fork_of_id = ? AND user_id = ?", out.ID, out.UserID).
		Updates(out.ForkSettings()).Error
}

// AllowWorkspaceTool adds rule to what a workspace's agent, and its forks',
// may do without asking, and returns the workspace as it now stands. It adds
// to the list as stored, held meanwhile: written from a copy read earlier, a
// rule removed since would be back.
func (r *repository) AllowWorkspaceTool(ctx context.Context, id, userID int64, rule string) (model.Workspace, error) {
	var out model.Workspace
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if out, err = lockWorkspace(tx, id, userID); err != nil {
			return err
		}
		list, added := withName(string(out.AutoAllowedTools), rule)
		if !added {
			return nil
		}
		out.AutoAllowedTools = datatypes.JSON(list)
		out, err = updateWorkspace(tx, out, []string{"AutoAllowedTools"})
		return err
	})
	if err != nil {
		return model.Workspace{}, err
	}
	return out, nil
}

// lockWorkspace reads a workspace and holds it until tx ends, or is
// ErrNotFound.
func lockWorkspace(tx *gorm.DB, id, userID int64) (model.Workspace, error) {
	var w model.Workspace
	err := owned(id, userID)(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return w, ErrNotFound
	}
	return w, err
}

// withName is a JSON list of names with name in it, and whether it was added.
func withName(list, name string) (string, bool) {
	var names []string
	_ = json.Unmarshal([]byte(list), &names)
	if slices.Contains(names, name) {
		return list, false
	}
	b, _ := json.Marshal(append(names, name))
	return string(b), true
}

// SetWorkingDirectory is a narrow update rather than a full save: a fork's
// folder is recorded while its parent may be saving the settings it copies to
// the fork, and writing every column would put the old ones back.
func (r *repository) SetWorkingDirectory(ctx context.Context, id, userID int64, dir string) error {
	return r.conn(ctx).Model(&model.Workspace{}).
		Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]any{"working_directory": dir, "updated_at": time.Now()}).Error
}

func (r *repository) ListForksAwaitingTask(ctx context.Context, before time.Time) ([]model.Workspace, error) {
	var forks []model.Workspace
	err := r.conn(ctx).Where("fork_of_id <> 0 AND awaits_task = ?", true).
		Where("NOT EXISTS (SELECT 1 FROM tasks WHERE tasks.workspace_id = workspaces.id)").
		Order("id").Find(&forks).Error
	// Compared here: SQLite compares times as text, whatever their zones.
	return slices.DeleteFunc(forks, func(w model.Workspace) bool { return !w.CreatedAt.Before(before) }), err
}

func (r *repository) ListForks(ctx context.Context, parentID, userID int64) ([]model.Workspace, error) {
	var forks []model.Workspace
	err := r.conn(ctx).Where("fork_of_id = ? AND user_id = ?", parentID, userID).
		Order("created_at desc").Find(&forks).Error
	return forks, err
}

func (r *repository) CountForks(ctx context.Context, parentID, userID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&model.Workspace{}).
		Where("fork_of_id = ? AND user_id = ?", parentID, userID).Count(&n).Error
	return n, err
}

// forkFinishedStatuses are the statuses a merge takes back. A cron template
// is not a piece of work, it is a schedule, so it goes back and keeps running;
// a paused task goes back paused, as only an admin could finish it.
var forkFinishedStatuses = []string{"completed", "rejected", "cron", "paused"}

func (r *repository) CountUnfinishedTasks(ctx context.Context, workspaceIDs []int64) (map[int64]int64, error) {
	out := make(map[int64]int64)
	if len(workspaceIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		WorkspaceID int64
		N           int64
	}
	err := r.conn(ctx).Model(&model.Task{}).
		Select("workspace_id, COUNT(*) AS n").
		Where("workspace_id IN ? AND status NOT IN ?", workspaceIDs, forkFinishedStatuses).
		Group("workspace_id").Scan(&rows).Error
	for _, row := range rows {
		out[row.WorkspaceID] = row.N
	}
	return out, err
}

func (r *repository) MergeForkIntoParent(ctx context.Context, forkID, parentID int64) ([]int64, error) {
	var moved []int64
	err := r.change(ctx, func(tx *gorm.DB) error {
		fork, err := lockFork(tx, forkID, parentID)
		if err != nil {
			return err
		}

		// Move the finished tasks, then refuse if anything is left. Checking
		// first and moving after would take along a task reopened, or
		// created by the fork's agent, in between.
		if err := tx.Model(&model.Task{}).
			Where("workspace_id = ? AND status IN ?", forkID, forkFinishedStatuses).
			Order("id").Pluck("id", &moved).Error; err != nil {
			return err
		}
		if len(moved) > 0 {
			if err := tx.Model(&model.Task{}).Where("id IN ?", moved).
				Update("workspace_id", parentID).Error; err != nil {
				return err
			}
			// The fork's agent sessions ran in the fork's folder: the
			// parent's agent cannot take them up.
			if err := tx.Where("id IN ?", moved).Delete(&model.TaskAgentSession{}).Error; err != nil {
				return err
			}
		}
		var left int64
		if err := tx.Model(&model.Task{}).Where("workspace_id = ?", forkID).Count(&left).Error; err != nil {
			return err
		}
		if left > 0 {
			return &UnfinishedForkError{Left: left}
		}
		if err := forkTasksMoved(tx, moved, forkID); err != nil {
			return err
		}
		// Nothing of a moved task waits: the fork's agent is stopped.
		for _, id := range moved {
			if _, err := stopWaiting(tx, id); err != nil {
				return err
			}
		}

		// The columns a task move keeps in step (MoveTask, UpdateTask).
		for _, m := range []any{&model.ToolCall{}, &model.SlackTaskThread{}, &model.TaskStateTransition{}} {
			if err := tx.Model(m).Where("workspace_id = ?", forkID).
				Update("workspace_id", parentID).Error; err != nil {
				return err
			}
		}
		if err := movePanoAssignees(tx, fork, parentID); err != nil {
			return err
		}
		if err := moveImportPlace(tx, fork.UserID, forkID, parentID); err != nil {
			return err
		}
		// What a supervisor's fork delegated and wrote, in any workspace, is
		// the parent's: it follows its own up, and leaves them out of what
		// changed, by this id.
		if err := tx.Model(&model.Task{}).Where("created_by_workspace_id = ?", forkID).
			UpdateColumn("created_by_workspace_id", parentID).Error; err != nil {
			return err
		}
		for _, m := range []any{&model.Message{}, &model.TaskStateTransition{}} {
			if err := tx.Model(m).Where("user_id = ? AND by_workspace_id = ?", fork.UserID, forkID).
				UpdateColumn("by_workspace_id", parentID).Error; err != nil {
				return err
			}
		}
		// What an older server still counted under the fork, or the stats page
		// shows it under a deleted workspace.
		if err := moveStatistics(tx, forkID, parentID); err != nil {
			return err
		}
		// What was merged into the fork is in its parent too.
		if err := tx.Model(&model.MergedWorkspace{}).Where("workspace_id = ?", forkID).UpdateColumn("workspace_id", parentID).Error; err != nil {
			return err
		}
		// No task of the fork's is left, so there is no file to remove.
		_, err = deleteWorkspaceRows(tx, forkID, fork.UserID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

// forkTasksMoved runs the TaskMoved hooks for each task of the fork the
// merge moved; with none set, it reads nothing.
func forkTasksMoved(tx *gorm.DB, moved []int64, forkID int64) error {
	if len(hooks.taskMoved) == 0 || len(moved) == 0 {
		return nil
	}
	var tasks []model.Task
	if err := tx.Where("id IN ?", moved).Order("id").Find(&tasks).Error; err != nil {
		return err
	}
	for _, t := range tasks {
		if err := taskMoved(tx, t, forkID); err != nil {
			return err
		}
	}
	return nil
}

// UnfinishedForkError refuses a merge while Left of the fork's tasks are not
// finished; the refused merge has changed nothing.
type UnfinishedForkError struct{ Left int64 }

func (e *UnfinishedForkError) Error() string { return UnfinishedForkMessage(e.Left) }

// UnfinishedForkMessage is why a merge was refused, in words a person reads.
func UnfinishedForkMessage(n int64) string {
	if n == 1 {
		return "1 task in this fork is not finished"
	}
	return fmt.Sprintf("%d tasks in this fork are not finished", n)
}

// ArchiveWorkspace writes p.ArchivedAt, and nothing else of p, over the
// workspace that is still there, and drops what creates tasks in it.
func (r *repository) ArchiveWorkspace(ctx context.Context, p model.Workspace) (model.Workspace, error) {
	var out model.Workspace
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		out, err = updateRowIn(tx, p, owned(p.ID, p.UserID), workspaceColumns, []string{"ArchivedAt"})
		if err != nil {
			return err
		}
		if p.ArchivedAt != nil {
			if err := runHooks(hooks.workspaceArchived, func(f func(*gorm.DB, int64, int64, time.Time) error) error {
				return f(tx, p.ID, p.UserID, *p.ArchivedAt)
			}); err != nil {
				return err
			}
		}
		return deleteEventRouting(tx, p.ID)
	})
	if err != nil {
		return model.Workspace{}, err
	}
	return out, nil
}

// deleteEventRouting deletes the triggers and workflow steps that create tasks
// in a workspace being deleted or archived. Either way nobody would see those
// tasks, and a left-behind row is drawn and fanned out to forever.
func deleteEventRouting(tx *gorm.DB, workspaceID int64) error {
	if err := tx.Where("workspace_id = ?", workspaceID).Delete(&model.EventTrigger{}).Error; err != nil {
		return err
	}
	return tx.Where("workspace_id = ?", workspaceID).Delete(&model.WorkflowStep{}).Error
}

// DeleteWorkspace deletes a workspace and everything in it, and answers the
// files its tasks and their messages named.
func (r *repository) DeleteWorkspace(ctx context.Context, id int64, userID int64) ([]model.TaskAttachment, error) {
	var files []model.TaskAttachment
	err := r.change(ctx, func(tx *gorm.DB) (err error) {
		files, err = deleteWorkspaceRows(tx, id, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// deleteWorkspaceRows deletes a workspace and everything in it, inside tx. A
// test fails on a table naming a workspace that is neither deleted from here
// nor listed there with why its rows stay.
func deleteWorkspaceRows(tx *gorm.DB, id int64, userID int64) ([]model.TaskAttachment, error) {
	// The workspace is held before its tasks, the order a start takes them in.
	// One that is not there is left to what follows.
	if _, err := lockWorkspace(tx, id, userID); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	// 0. What an add-on keeps on it goes first.
	if err := runHooks(hooks.workspaceDeleting, func(f func(*gorm.DB, int64, int64, time.Time) error) error {
		return f(tx, id, userID, time.Now().UTC())
	}); err != nil {
		return nil, err
	}

	// 1. Delete everything that references any task in this workspace.
	//    Tool calls matter as much as messages here: they carry the same
	//    foreign key to tasks.id, so leaving them would refuse the delete
	//    in step 2 exactly as it did for a single task.
	taskIDs := tx.Model(&model.Task{}).Select("id").Where("workspace_id = ?", id)
	var messages []model.Message
	if err := tx.Clauses(messageFiles).Where("task_id IN (?)", taskIDs).Delete(&messages).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id IN (?)", taskIDs).Delete(&model.ToolCall{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("id IN (?)", taskIDs).Delete(&model.TaskPlan{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("id IN (?)", taskIDs).Delete(&model.TaskAgentSession{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", id).Delete(&model.SlackTaskThread{}).Error; err != nil {
		return nil, err
	}
	// With the bot token it holds.
	if err := tx.Where("workspace_id = ?", id).Delete(&model.SlackWorkspaceLink{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id IN (?)", taskIDs).Delete(&model.TaskStateTransition{}).Error; err != nil {
		return nil, err
	}
	// Docs belong to the account and stay; only their links to its tasks go.
	if err := tx.Where("workspace_id = ?", id).Delete(&model.PanoDocTask{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id IN (?) OR blocker_id IN (?)", taskIDs, taskIDs).Delete(&model.TaskBlocker{}).Error; err != nil {
		return nil, err
	}
	if err := runHooks(hooks.tasksDeleted, func(f func(*gorm.DB, any) error) error { return f(tx, taskIDs) }); err != nil {
		return nil, err
	}
	// Skills belong to the account and stay; only their being on here goes.
	if err := tx.Where("workspace_id = ?", id).Delete(&model.WorkspaceSkill{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", id).Delete(&model.SiteShare{}).Error; err != nil {
		return nil, err
	}
	// Made into a fork, a share is its parent's from now on.
	if err := tx.Model(&model.SiteShare{}).Where("fork_workspace_id = ?", id).UpdateColumn("fork_workspace_id", 0).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", id).Delete(&model.ForkFolder{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", id).Delete(&model.Preset{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", id).Delete(&model.WorkspaceGitSync{}).Error; err != nil {
		return nil, err
	}
	for _, m := range []any{&model.Memory{}, &model.PushSubscription{}, &model.SiteShareEnd{}, &model.MergedWorkspace{}} {
		if err := tx.Where("workspace_id = ?", id).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	if err := deleteEventRouting(tx, id); err != nil {
		return nil, err
	}

	// 2. Delete all tasks in this workspace, and the notes only they were
	//    handed with.
	var tasks []model.Task
	if err := tx.Clauses(taskFiles).Where("workspace_id = ?", id).Delete(&tasks).Error; err != nil {
		return nil, err
	}
	// A schedule's run made while the delete above waited for its schedule's
	// row was not in what it saw, nor any other task made meanwhile. With the
	// schedules gone no other run is made.
	var late []int64
	if err := tx.Model(&model.Task{}).Where("workspace_id = ?", id).Pluck("id", &late).Error; err != nil {
		return nil, err
	}
	if len(late) > 0 {
		var said []model.Message
		if err := tx.Clauses(messageFiles).Where("task_id IN ?", late).Delete(&said).Error; err != nil {
			return nil, err
		}
		messages = append(messages, said...)
		for _, m := range []any{&model.ToolCall{}, &model.SlackTaskThread{}, &model.TaskStateTransition{}, &model.PanoDocTask{}} {
			if err := tx.Where("task_id IN ?", late).Delete(m).Error; err != nil {
				return nil, err
			}
		}
		if err := tx.Where("task_id IN ? OR blocker_id IN ?", late, late).Delete(&model.TaskBlocker{}).Error; err != nil {
			return nil, err
		}
		for _, m := range []any{&model.TaskPlan{}, &model.TaskAgentSession{}} {
			if err := tx.Where("id IN ?", late).Delete(m).Error; err != nil {
				return nil, err
			}
		}
		if err := runHooks(hooks.tasksDeleted, func(f func(*gorm.DB, any) error) error { return f(tx, late) }); err != nil {
			return nil, err
		}
		var runs []model.Task
		if err := tx.Clauses(taskFiles).Where("id IN ?", late).Delete(&runs).Error; err != nil {
			return nil, err
		}
		tasks = append(tasks, runs...)
	}
	if err := deleteUnusedAgentNotes(tx, userID); err != nil {
		return nil, err
	}

	// 3. Delete the workspace itself, revoking a supervisor's launch tokens.
	if err := revokeSupervisorID(tx, id, userID); err != nil {
		return nil, err
	}
	res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&model.Workspace{})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	// 4. After the workspace's row, whose lock an add-on's rows may wait on.
	if err := runHooks(hooks.workspaceDeleted, func(f func(*gorm.DB, int64) error) error { return f(tx, id) }); err != nil {
		return nil, err
	}
	return namedFiles(tasks, messages), nil
}

// revokeSupervisorID records, inside tx, that id is about to name no workspace
// any more when it is userID's supervisor or a fork of it, whose agents hold
// launch tokens. Nothing here reads it: it is for an instance on an older
// version, which would take the token until it is updated too. It drops the
// records no launch token can still name, older than its lifetime and an hour
// for clocks that disagree.
func revokeSupervisorID(tx *gorm.DB, id, userID int64) error {
	if ok, err := isSupervisor(tx, id, userID); err != nil || !ok {
		return err
	}
	now := time.Now()
	if err := tx.Where("revoked_at < ?", now.Add(-auth.SupervisorLaunchTokenTTL-time.Hour)).Delete(&model.RevokedWorkspace{}).Error; err != nil {
		return err
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.RevokedWorkspace{ID: id, RevokedAt: now}).Error
}

// ListWorkspaceIDResets lists the workspace id resets since since, oldest
// first, with each workspace merged into another as one whose id became the
// other's: what was written under it meanwhile is found the same way. SQLite compares times as text, and these are stored in UTC, so since
// is read in it.
func (r *repository) ListWorkspaceIDResets(ctx context.Context, since time.Time) ([]model.WorkspaceIDReset, error) {
	out := []model.WorkspaceIDReset{}
	if err := r.conn(ctx).Where("reset_at >= ?", since.UTC()).Find(&out).Error; err != nil {
		return nil, err
	}
	var merged []model.MergedWorkspace
	if err := r.conn(ctx).Select("other_id", "workspace_id", "user_id", "merged_at").Where("merged_at >= ?", since.UTC()).Find(&merged).Error; err != nil {
		return nil, err
	}
	for _, m := range merged {
		out = append(out, model.WorkspaceIDReset{OldID: m.OtherID, NewID: m.WorkspaceID, UserID: m.UserID, ResetAt: m.MergedAt})
	}
	slices.SortFunc(out, func(a, b model.WorkspaceIDReset) int {
		return cmp.Or(a.ResetAt.Compare(b.ResetAt), cmp.Compare(a.OldID, b.OldID))
	})
	return out, nil
}

// ListAccountIDResets lists the account id resets since since, oldest first.
func (r *repository) ListAccountIDResets(ctx context.Context, since time.Time) ([]model.AccountIDReset, error) {
	out := []model.AccountIDReset{}
	err := r.conn(ctx).Where("reset_at >= ?", since.UTC()).Order("reset_at asc, old_id asc").Find(&out).Error
	return out, err
}

// workspaceIDTables are the tables whose workspace_id names the workspace,
// which a reset moves to its new id. A test fails on a model left out.
var workspaceIDTables = []any{
	&model.Task{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{},
	&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
	&model.Memory{}, &model.Skill{}, &model.WorkspaceSkill{}, &model.EventTrigger{}, &model.WorkflowStep{},
	&model.PanoFile{}, &model.PanoComment{}, &model.PanoDocTask{}, &model.Session{}, &model.ForkFolder{},
	&model.SiteShare{}, &model.SiteShareEnd{}, &model.SlackWorkspaceLink{}, &model.SlackTaskThread{}, &model.PushSubscription{},
	&model.Preset{}, &model.WorkspaceGitSync{},
	&model.Telemetry{}, &model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
	&model.MergedWorkspace{},
}

// freshModel is a new, empty model of m's type: UpdateColumn writes the new
// id back into the model it is given, and on a table keyed by workspace_id
// the next reset would then match no rows.
func freshModel(m any) any {
	return reflect.New(reflect.TypeOf(m).Elem()).Interface()
}

// ResetWorkspaceID gives a workspace a new id: its row, its forks' link to
// it, every row naming it, and the attachment links kept under it, all in one
// transaction, which the reset log records. UpdateColumn leaves updated_at
// alone, so nothing reorders. It returns the files the tasks and messages
// listed as their links moved.
func (r *repository) ResetWorkspaceID(ctx context.Context, oldID, newID, userID int64) ([]model.TaskAttachment, error) {
	var files []model.TaskAttachment
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := revokeSupervisorID(tx, oldID, userID); err != nil {
			return err
		}
		res := tx.Model(&model.Workspace{}).Where("id = ? AND user_id = ?", oldID, userID).UpdateColumn("id", newID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if err := tx.Model(&model.Workspace{}).Where("fork_of_id = ?", oldID).UpdateColumn("fork_of_id", newID).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.WorkspaceIDReset{OldID: oldID, NewID: newID, UserID: userID, ResetAt: time.Now().UTC()}).Error; err != nil {
			return err
		}
		for _, m := range workspaceIDTables {
			if err := tx.Model(freshModel(m)).Where("workspace_id = ?", oldID).UpdateColumn("workspace_id", newID).Error; err != nil {
				return err
			}
		}
		if err := moveWorkspaceID(tx, userID, oldID, newID); err != nil {
			return err
		}
		// What its agent wrote, in any workspace's tasks.
		named, err := namesOf(tx, userID)
		if err != nil {
			return err
		}
		if err := tx.Model(&model.Message{}).Where("user_id IN ? AND by_workspace_id = ?", named, oldID).UpdateColumn("by_workspace_id", newID).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.TaskStateTransition{}).Where("user_id IN ? AND by_workspace_id = ?", named, oldID).UpdateColumn("by_workspace_id", newID).Error; err != nil {
			return err
		}
		if err := runHooks(hooks.workspaceIDReset, func(f func(*gorm.DB, int64, int64, int64) error) error {
			return f(tx, userID, oldID, newID)
		}); err != nil {
			return err
		}

		// A public attachment link names its file, kept under the content
		// workspace: this one, for its own tasks and its forks'.
		workspaces := tx.Model(&model.Workspace{}).Select("id").Where("id = ? OR fork_of_id = ?", newID, newID)
		var ids []int64
		if err := tx.Model(&model.Task{}).Where("workspace_id IN (?)", workspaces).Pluck("id", &ids).Error; err != nil {
			return err
		}
		// Only these tasks' files are copied, so only links naming them move.
		here := make(map[string]bool, len(ids))
		for _, id := range ids {
			here[monoflake.ID(id).String()] = true
		}
		listed := tx.Model(&model.Task{}).Select("id, id AS task_id, attachments").Where("workspace_id IN (?)", workspaces)
		if err := moveAttachmentLinks(tx, &model.Task{}, listed, oldID, newID, here, &files); err != nil {
			return err
		}
		tasks := tx.Model(&model.Task{}).Select("id").Where("workspace_id IN (?)", workspaces)
		// A scheduled run moved elsewhere still links its template's files.
		listed = tx.Model(&model.Task{}).Select("id, id AS task_id, attachments").Where("parent_id IN (?) AND workspace_id NOT IN (?)", tasks, workspaces)
		var theirs []model.TaskAttachment // the template's, listed above
		if err := moveAttachmentLinks(tx, &model.Task{}, listed, oldID, newID, here, &theirs); err != nil {
			return err
		}
		// In the order files are first saved, as GetWorkspaceAttachments lists them.
		listed = tx.Model(&model.Message{}).Select("id, task_id, attachments, metadata").Where("task_id IN (?)", tasks).Order("id")
		return moveAttachmentLinks(tx, &model.Message{}, listed, oldID, newID, here, &files)
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// moveWorkspaceID has what names a workspace beside its rows, in the small
// tables, name newID instead.
func moveWorkspaceID(tx *gorm.DB, userID, oldID, newID int64) error {
	if err := tx.Model(&model.SiteShare{}).Where("fork_workspace_id = ?", oldID).UpdateColumn("fork_workspace_id", newID).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.SkillShare{}).Where("target_workspace_id = ?", oldID).UpdateColumn("target_workspace_id", newID).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.PanoDoc{}).Where("created_by_workspace_id = ?", oldID).UpdateColumn("created_by_workspace_id", newID).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.PanoDoc{}).Where("updated_by_workspace_id = ?", oldID).UpdateColumn("updated_by_workspace_id", newID).Error; err != nil {
		return err
	}
	// A Pano item whose task link names the old id loses its assignee.
	if err := movePanoTaskLinks(tx, userID, oldID, newID, "", ""); err != nil {
		return err
	}
	if err := moveImportPlace(tx, userID, oldID, newID); err != nil {
		return err
	}
	return tx.Model(&model.Task{}).Where("created_by_workspace_id = ?", oldID).UpdateColumn("created_by_workspace_id", newID).Error
}

// moveAttachmentLinks moves the file links in the rows listed reads of m's
// table from the workspace oldID to newID. Not in SQL: the lists are jsonb on
// Postgres, and REPLACE on SQLite's text changes file names too. Each file
// the rows list is added to files. here names the tasks whose links move.
func moveAttachmentLinks(tx *gorm.DB, m any, listed *gorm.DB, oldID, newID int64, here map[string]bool, files *[]model.TaskAttachment) error {
	var rows []struct {
		ID, TaskID            int64
		Attachments, Metadata []byte
	}
	// NO KEY UPDATE: a list written meanwhile waits, a new message does not.
	if err := listed.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
		Where("attachments IS NOT NULL").Find(&rows).Error; err != nil {
		return err
	}
	for _, rw := range rows {
		list, links := movedLinks(rw.Attachments, rw.TaskID, oldID, newID, here, files)
		moved := map[string]any{}
		if list != nil {
			moved["attachments"] = list
		}
		if card := movedCard(rw.Metadata, links); card != nil {
			moved["metadata"] = card
		}
		if len(moved) == 0 {
			continue
		}
		if err := tx.Model(freshModel(m)).Where("id = ?", rw.ID).UpdateColumns(moved).Error; err != nil {
			return err
		}
	}
	return nil
}

// movedLinks is an attachments column of the task's with each file's link
// moved from the workspace oldID to newID, all else as it was; nil when no
// link was under oldID, or the column is no list of files. links pairs each
// link a card may hold for one of the files with what it becomes. Each file
// with an id is added to found. A link moves when the task it names is in here.
func movedLinks(column []byte, taskID, oldID, newID int64, here map[string]bool, found *[]model.TaskAttachment) (list datatypes.JSON, links []string) {
	var files []map[string]json.RawMessage
	if json.Unmarshal(column, &files) != nil {
		return nil, nil
	}
	from, to := "/"+storage.AttachmentPrefix(oldID), "/"+storage.AttachmentPrefix(newID)
	changed := false
	for _, f := range files {
		var id, link string
		// A file without one, or with one that is no text, has "".
		_ = json.Unmarshal(f["id"], &id)
		_ = json.Unmarshal(f["url"], &link)
		if id != "" {
			var mimeType string
			_ = json.Unmarshal(f["mimeType"], &mimeType)
			*found = append(*found, model.TaskAttachment{TaskID: taskID, ID: id, MimeType: mimeType})
		}
		switch {
		case link == "" && id != "":
			// Where a card reads a file the store makes no link of.
			links = append(links, storage.AttachmentRoute(oldID, taskID, id), storage.AttachmentRoute(newID, taskID, id))
		case namesOne(link, from, here):
			moved := strings.Replace(link, from, to, 1)
			// The second pair is a card's updated since the bucket's links moved.
			links = append(links, link, moved, storedlink.Read(link), storedlink.Read(moved))
			f["url"], _ = json.Marshal(moved)
			changed = true
		}
	}
	if changed {
		list, _ = json.Marshal(files) // every value was decoded from JSON
	}
	return list, links
}

// namesOne reports whether link names a file under from of a task in here.
func namesOne(link, from string, here map[string]bool) bool {
	_, rest, found := strings.Cut(link, from)
	task, _, _ := strings.Cut(rest, "/")
	return found && here[task]
}

// movedCard is a message's metadata with each link that is a whole string in
// it replaced as links pairs them, nil when it holds none.
func movedCard(metadata []byte, links []string) datatypes.JSON {
	quoted := make([]string, len(links))
	for i, link := range links {
		b, _ := json.Marshal(link)
		quoted[i] = string(b)
	}
	moved := strings.NewReplacer(quoted...).Replace(string(metadata))
	if moved == string(metadata) {
		return nil
	}
	return datatypes.JSON(moved)
}

// ── Tasks ─────────────────────────────────────────────────────────────────────

func (r *repository) CreateTask(ctx context.Context, t model.Task) (model.Task, error) {
	return r.CreateTaskStoring(ctx, t, nil)
}

// CreateTaskStoring is CreateTask, calling store, when not nil, in its
// transaction once the task's row is written: an error from store creates
// nothing.
func (r *repository) CreateTaskStoring(ctx context.Context, t model.Task, store func(tx *gorm.DB, t model.Task) error) (model.Task, error) {
	attributeTask(ctx, &t)
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := createTask(tx, &t); err != nil || store == nil {
			return err
		}
		return store(tx, t)
	})
	if err != nil {
		return model.Task{}, err
	}
	return t, nil
}

// CreateTasks stores every one of tasks, or none; which of the two is not
// known when the error is ErrCommit.
func (r *repository) CreateTasks(ctx context.Context, tasks []model.Task) error {
	var written bool
	err := r.change(ctx, func(tx *gorm.DB) error {
		err := createTasks(tx, tasks)
		written = err == nil
		return err
	})
	return r.inDoubt(ctx, err, written)
}

// inDoubt is err, a change's, as an ErrCommit when all of it was written and
// only its commit failed. SQLite runs in the server, so the reply to its commit
// is never lost: an error is a refusal. A look could even find the rows of a
// refused one, as its transaction may stay open on the connection.
func (r *repository) inDoubt(ctx context.Context, err error, written bool) error {
	if err != nil && written && r.conn(ctx).Dialector.Name() != "sqlite" {
		return errors.Join(ErrCommit, err)
	}
	return err
}

func createTasks(tx *gorm.DB, tasks []model.Task) error {
	for _, t := range tasks {
		if err := createTask(tx, &t); err != nil {
			return err
		}
	}
	return nil
}

// attributeTask puts a new task down to the person whose request creates it.
func attributeTask(ctx context.Context, t *model.Task) {
	if t.CreatedByUserID == 0 {
		t.CreatedByUserID = attribution.Person(ctx)
	}
}

// createTask writes a new task's row, whose work it is and its first state in
// tx.
func createTask(tx *gorm.DB, t *model.Task) error {
	if err := ownedStill(tx, t.UserID, t.WorkspaceID, t.BlockerTaskIDs...); err != nil {
		return err
	}
	// Only the task row: a task copied from a loaded one must not take that
	// task's messages and tool calls (#921).
	if err := tx.Omit(clause.Associations).Create(t).Error; err != nil {
		return err
	}
	if err := namePeople(tx, t); err != nil {
		return err
	}
	if err := addTaskBlockers(tx, t.UserID, t.ID, t.BlockerTaskIDs, t.CreatedAt); err != nil {
		return err
	}
	return recordTaskStateTransition(tx, *t, model.TaskStateNone, model.TaskStateFromStatus(t.Status))
}

func (r *repository) CreateTaskWithMessages(ctx context.Context, t model.Task, msgs []model.Message) (model.Task, error) {
	attributeTask(ctx, &t)
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := createTask(tx, &t); err != nil {
			return err
		}
		if len(msgs) == 0 {
			return nil
		}
		// One INSERT binds 8 values per message, so a single statement passes
		// SQLite's 32,766-variable limit at 4,096 messages (#921).
		return tx.CreateInBatches(&msgs, 500).Error
	})
	if err != nil {
		return model.Task{}, err
	}
	return t, nil
}

// inTheOrderMade sorts msgs by task, and each task's as they were made, the id
// deciding between two of the same time. Here and not in SQL: SQLite keeps a
// time as text with its zone, which orders wrongly across a change of the
// server's clock. Without any order a database answers rows as it finds them.
func inTheOrderMade(msgs []model.Message) {
	slices.SortFunc(msgs, func(a, b model.Message) int {
		return cmp.Or(cmp.Compare(a.TaskID, b.TaskID), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
}

func (r *repository) GetTask(ctx context.Context, workspaceID, taskID int64, userID int64) (model.Task, error) {
	t, err := getTask(r.conn(ctx).Preload("Messages"), workspaceID, taskID, userID)
	if err != nil {
		return t, err
	}
	inTheOrderMade(t.Messages)
	if t.ToolCalls, err = r.ListToolCalls(ctx, taskID, 0, TaskToolCallsPage); err != nil {
		return model.Task{}, err
	}
	// Counted only when the page is full; a shorter page is all of them.
	t.ToolCallCount = int64(len(t.ToolCalls))
	if len(t.ToolCalls) == TaskToolCallsPage {
		if err := r.conn(ctx).Model(&model.ToolCall{}).Where("task_id = ?", taskID).Count(&t.ToolCallCount).Error; err != nil {
			return model.Task{}, err
		}
	}
	return t, nil
}

func (r *repository) GetTaskRow(ctx context.Context, workspaceID, taskID int64, userID int64) (model.Task, error) {
	return getTask(r.conn(ctx), workspaceID, taskID, userID)
}

func getTask(db *gorm.DB, workspaceID, taskID int64, userID int64) (model.Task, error) {
	var t model.Task
	err := db.Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Task{}, ErrNotFound
	}
	return t, err
}

// TaskFilter narrows and pages a task listing; a zero field narrows nothing.
type TaskFilter struct {
	WorkspaceID int64
	// WithForks lists the tasks of WorkspaceID's forks with its own.
	WithForks bool
	CreatedBy string
	Assignee  string
	Status    []string
	// Filter "pending_approval" keeps the open tasks with a card waiting for a
	// person: an approval or a question, whatever was written after it.
	Filter string
	// Search keeps the tasks whose title or body contains it, ignoring case.
	Search               string
	CreatedByWorkspaceID int64
	Limit                int
	Offset               int
	PreloadMessages      bool
	// AwaitingReply keeps the tasks awaiting a reply, as the supervisor tells
	// them; PreloadReplyMessages loads only the messages that rule reads.
	AwaitingReply        bool
	PreloadReplyMessages bool
	// AsOf is when the question's deadlines are judged, for the filters and
	// the cards a list carries alike; zero is now.
	AsOf time.Time
	// WithPaused lists a paused schedule among the scheduled tasks Status asks
	// for, and another paused task among the not started ones.
	WithPaused bool
	// Ready leaves out the tasks waiting on another that is not completed.
	Ready bool
}

// inWorkspaceOrForks keeps the tasks of a workspace, given twice, and its forks.
const inWorkspaceOrForks = "workspace_id IN (SELECT id FROM workspaces WHERE id = ? OR fork_of_id = ?)"

func (r *repository) ListTasks(ctx context.Context, req TaskFilter, userID int64) ([]model.Task, error) {
	return r.listTasks(ctx, r.conn(ctx).Where("user_id = ?", userID), req, "")
}

// ListTasksInWorkspaces is ListTasks over the given workspaces, whoever owns
// them, newest activity first. The caller has already checked who may read
// them; none is an empty list.
func (r *repository) ListTasksInWorkspaces(ctx context.Context, req TaskFilter, workspaceIDs []int64) ([]model.Task, error) {
	if len(workspaceIDs) == 0 {
		return []model.Task{}, nil
	}
	return r.listTasks(ctx, r.conn(ctx).Where("workspace_id IN ?", workspaceIDs), req, "updated_at desc, id desc")
}

// listTasks finds the tasks q scopes, filtered and paged by req, in order,
// or in the order req's filters pick when order is empty.
func (r *repository) listTasks(ctx context.Context, q *gorm.DB, req TaskFilter, order string) ([]model.Task, error) {
	var tasks []model.Task

	if req.WorkspaceID != 0 && req.WithForks {
		q = q.Where(inWorkspaceOrForks, req.WorkspaceID, req.WorkspaceID)
	} else if req.WorkspaceID != 0 {
		q = q.Where("workspace_id = ?", req.WorkspaceID)
	}
	if req.CreatedBy != "" {
		q = q.Where("created_by = ?", req.CreatedBy)
	}
	if req.CreatedByWorkspaceID != 0 {
		q = q.Where("created_by_workspace_id = ?", req.CreatedByWorkspaceID)
	}
	if req.Assignee != "" {
		q = q.Where("assignee = ?", req.Assignee)
	}
	schedules, others := req.WithPaused && slices.Contains(req.Status, "cron"), req.WithPaused && slices.Contains(req.Status, "notstarted")
	if (schedules || others) && !slices.Contains(req.Status, pausedStatus) {
		q = q.Where("status IN ?", append(slices.Clone(req.Status), pausedStatus))
		if !schedules || !others {
			q = q.Where("status <> ? OR (COALESCE(cron_schedule, '') <> '') = ?", pausedStatus, schedules)
		}
	} else if len(req.Status) == 1 {
		q = q.Where("status = ?", req.Status[0])
	} else if len(req.Status) > 0 {
		q = q.Where("status IN ?", req.Status)
	}
	if req.Ready {
		q = q.Where(notHeld)
	}
	if req.Search != "" {
		// LIKE's own wildcards in Search are matched literally.
		pattern := "%" + likeEscaper.Replace(strings.ToLower(req.Search)) + "%"
		q = q.Where(`(LOWER(title) LIKE ? ESCAPE '\' OR LOWER(body) LIKE ? ESCAPE '\')`, pattern, pattern)
	}

	// One cutoff, or a question could expire between choosing its task and
	// loading its card.
	asOf := req.AsOf
	if asOf.IsZero() {
		asOf = time.Now()
	}

	if req.Filter == "pending_approval" {
		q = tasksWithPendingCard(q.Where("status NOT IN ?", finishedStatuses), asOf)
	}
	if req.AwaitingReply {
		q = q.Where(awaitingReplyClause(r.conn(ctx)), append(pendingCardArgs(asOf), endsWithQuestionMark)...)
	}

	orderBy := "created_at desc"
	if req.Filter == "pending_approval" {
		orderBy = "created_at asc"
	} else if len(req.Status) > 1 {
		// Mixed statuses, likely "active" view (ongoing, blocked, notstarted, cron)
		// We prioritize status: ongoing (0) > blocked (1) > cron (2) > notstarted (3)
		orderBy = "CASE WHEN status = 'ongoing' THEN 0 WHEN status = 'blocked' THEN 1 WHEN status = 'cron' THEN 2 ELSE 3 END, updated_at DESC"
	} else if len(req.Status) == 1 {
		status := req.Status[0]
		if status == "notstarted" {
			dialect := r.conn(ctx).Dialector.Name()
			var sortExpr string
			if dialect == "sqlite" {
				sortExpr = "(CASE WHEN sort_order > 0 THEN sort_order ELSE CAST(strftime('%s', created_at) AS REAL) END)"
			} else {
				sortExpr = "(CASE WHEN sort_order > 0 THEN sort_order ELSE EXTRACT(EPOCH FROM created_at) END)"
			}
			orderBy = fmt.Sprintf("%s ASC, id ASC", sortExpr)
		} else if status != "cron" {
			orderBy = "updated_at desc"
		}
	}

	if order != "" {
		orderBy = order
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 100 // Enforce default safety limit to prevent OOM
	}
	if limit > 500 {
		limit = 500 // Hard cap to prevent PostgreSQL / backend overload
	}
	q = q.Limit(limit)

	if req.Offset > 0 {
		q = q.Offset(req.Offset)
	}

	err := q.Order(orderBy).Find(&tasks).Error
	if err != nil {
		return nil, err
	}

	if req.PreloadReplyMessages && len(tasks) > 0 {
		if err := r.awaitingReplyMessages(ctx, tasks); err != nil {
			return nil, err
		}
	}

	if req.PreloadMessages && len(tasks) > 0 {
		args := pendingCardArgs(asOf)

		taskIDs := make([]int64, len(tasks))
		taskMap := make(map[int64]*model.Task, len(tasks))
		for i := range tasks {
			taskIDs[i] = tasks[i].ID
			taskMap[tasks[i].ID] = &tasks[i]
		}

		const chunkSize = 500
		for i := 0; i < len(taskIDs); i += chunkSize {
			end := i + chunkSize
			if end > len(taskIDs) {
				end = len(taskIDs)
			}
			batch := taskIDs[i:end]

			var batchMessages []model.Message
			err := r.conn(ctx).
				Where("task_id IN ?", batch).
				Where(lastOrPendingCardClause(r.conn(ctx)), args...).
				Find(&batchMessages).Error
			if err != nil {
				return nil, err
			}
			inTheOrderMade(batchMessages)

			for _, msg := range batchMessages {
				if t, ok := taskMap[msg.TaskID]; ok {
					t.Messages = append(t.Messages, msg)
				}
			}
		}
	}

	return tasks, nil
}

// CountTasks answers a filtered count without hydrating a single row — for a
// caller that only needs to compare against a threshold (is the agent full?)
// and would otherwise pay to unmarshal bodies, responses and attachments it
// never looks at.
func (r *repository) CountTasks(ctx context.Context, req TaskFilter, userID int64) (int64, error) {
	q := r.conn(ctx).Model(&model.Task{}).Where("user_id = ?", userID)

	if req.WorkspaceID != 0 {
		q = q.Where("workspace_id = ?", req.WorkspaceID)
	}
	if req.CreatedBy != "" {
		q = q.Where("created_by = ?", req.CreatedBy)
	}
	if req.Assignee != "" {
		q = q.Where("assignee = ?", req.Assignee)
	}
	if len(req.Status) == 1 {
		q = q.Where("status = ?", req.Status[0])
	} else if len(req.Status) > 0 {
		q = q.Where("status IN ?", req.Status)
	}

	var count int64
	if err := q.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *repository) GetNextTask(ctx context.Context, workspaceID int64, userID int64, agentIDs []int64) (model.Task, error) {
	var t model.Task
	dialect := r.conn(ctx).Dialector.Name()
	var sortExpr string
	if dialect == "sqlite" {
		sortExpr = "(CASE WHEN sort_order > 0 THEN sort_order ELSE CAST(strftime('%s', created_at) AS REAL) END)"
	} else {
		// Assume Postgres
		sortExpr = "(CASE WHEN sort_order > 0 THEN sort_order ELSE EXTRACT(EPOCH FROM created_at) END)"
	}

	err := r.conn(ctx).
		Where("workspace_id = ? AND user_id = ? AND status = ? AND assignee = ?", workspaceID, userID, "notstarted", "agent").
		// A row older than the column holds NULL: it names no agent.
		Where("COALESCE(agent_id, 0) IN ?", agentIDs).
		Where(notHeld).
		Order(fmt.Sprintf("%s ASC, id ASC", sortExpr)).
		First(&t).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Task{}, ErrNotFound
	}
	return t, err
}

// taskColumns are the fields an UpdateTask may name.
var taskColumns = map[string]bool{
	"Status": true, "SortOrder": true, "Assignee": true, "Body": true, "Title": true,
	"WorkspaceID": true, "AllowAllCommands": true, "GivenBackAt": true, "CronSchedule": true, "CronDueAt": true, "ClearContext": true,
	"AgentID": true, "AgentModelID": true, "AgentEffortID": true, "AgentModeID": true,
}

// UpdateTask writes the columns of t it names, and UpdatedAt, and returns the
// row as it now stands. Never the whole of t: callers read it before this
// transaction, and saving all of it put back whatever changed in between.
//
// When that changes the status, the transition is recorded in the same
// transaction. Every status change in the backend goes through here, which is
// why the history is written here and not by the callers.
func (r *repository) UpdateTask(ctx context.Context, t model.Task, columns ...string) (model.Task, error) {
	return r.updateTask(ctx, t, columns, nil, nil)
}

// holdWorkspace makes every other start in the workspace wait until tx ends.
// NO KEY UPDATE lets what only refers to the workspace go on.
func holdWorkspace(tx *gorm.DB, id, userID int64) error {
	var w model.Workspace
	err := owned(id, userID)(tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})).Select("id").Take(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

// asRead refuses a write of t when stored, held by tx, is no longer what the
// write was decided by.
func asRead(tx *gorm.DB, t, stored model.Task) error {
	if t.IfStatus != "" && stored.Status != t.IfStatus {
		return ErrVersionConflict
	}
	if !t.IfNoneOngoing {
		return nil
	}
	// Moved meanwhile: the workspace held is not the task's.
	if stored.WorkspaceID != t.WorkspaceID {
		return ErrVersionConflict
	}
	var others []int64
	if err := tx.Model(&model.Task{}).Where("workspace_id = ? AND status = ? AND id <> ?", t.WorkspaceID, "ongoing", t.ID).Limit(1).Pluck("id", &others).Error; err != nil {
		return err
	}
	if len(others) > 0 {
		return ErrOtherOngoing
	}
	return nil
}

func (r *repository) UpdateTaskByAgent(ctx context.Context, t model.Task, columns ...string) (model.Task, error) {
	return r.updateTask(ctx, t, columns, notClosedByAnother(t.WorkspaceID), nil)
}

func (r *repository) BlockUntouchedTask(ctx context.Context, workspaceID, taskID, userID int64, since time.Time, except []int64) (model.Task, bool, error) {
	res, err := r.updateTask(ctx, model.Task{ID: taskID, Status: "blocked", UpdatedAt: time.Now()}, []string{"Status"},
		func(_ *gorm.DB, t model.Task) error {
			if t.WorkspaceID != workspaceID || t.UserID != userID || t.Status != "ongoing" || t.Assignee != "agent" {
				return errTaskTouched
			}
			return nil
		},
		// Read in the write's own transaction, which holds the task's row.
		func(tx *gorm.DB) error {
			var archived int64
			if err := tx.Model(&model.Workspace{}).Where("id = ? AND archived_at IS NOT NULL", workspaceID).Count(&archived).Error; err != nil {
				return err
			}
			// The newest message for the agent, a person's on the web or in
			// Slack and no supervisor's comment. Its time is compared here:
			// SQLite compares times as text, whatever their zones.
			q := tx.Model(&model.Message{}).Select("id", "created_at").Where("task_id = ? AND waits_for_agent = ?", taskID, true)
			if len(except) > 0 {
				q = q.Where("id NOT IN ?", except)
			}
			var newest []model.Message
			if err := q.Order("id DESC").Limit(1).Find(&newest).Error; err != nil {
				return err
			}
			if archived > 0 || len(newest) > 0 && newest[0].CreatedAt.After(since) {
				return errTaskTouched
			}
			return nil
		})
	if errors.Is(err, errTaskTouched) || errors.Is(err, ErrNotFound) {
		return model.Task{}, false, nil
	}
	return res, err == nil, err
}

// EmptyMessageField empties a field of the metadata of a task's message, only
// while the task is workspaceID's and userID's and the workspace is not
// archived, all held by the one write. Nothing is written otherwise.
func (r *repository) EmptyMessageField(ctx context.Context, workspaceID, taskID, userID, messageID int64, field string) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		m, err := heldMessage(tx, taskID, messageID)
		if err != nil {
			return err
		}
		// Held so that neither a move nor an archive lands before the write. The
		// workspace first, the order a start takes them in.
		var held, open int64
		err = tx.Model(&model.Workspace{}).Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id = ? AND archived_at IS NULL", workspaceID).
			Select("id").Scan(&open).Error
		if err != nil || open == 0 {
			return err
		}
		err = tx.Model(&model.Task{}).Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID).
			Select("id").Scan(&held).Error
		if err != nil || held == 0 {
			return err
		}
		metadata := map[string]any{}
		if err := json.Unmarshal(m.Metadata, &metadata); err != nil {
			return fmt.Errorf("message %d metadata: %w", messageID, err)
		}
		metadata[field] = ""
		b, err := json.Marshal(metadata)
		if err != nil {
			return err
		}
		if err := tx.Model(&model.Message{}).Where("id = ?", messageID).Update("metadata", datatypes.JSON(b)).Error; err != nil {
			return err
		}
		return messageEdited(tx, taskID)
	})
}

// updateTask is UpdateTask, with what first writes, if any, in the same
// transaction. allow, if any, refuses the write by the row as it is stored,
// which no other change moves until this one ends.
func (r *repository) updateTask(ctx context.Context, t model.Task, columns []string, allow func(tx *gorm.DB, stored model.Task) error, first func(tx *gorm.DB) error) (model.Task, error) {
	selected := []string{"UpdatedAt"}
	resume, restart := false, false
	for _, c := range columns {
		if c == ResumeIfBlocked {
			resume = true
			continue
		}
		if c == RestartIfOngoing {
			restart = true
			continue
		}
		if !taskColumns[c] {
			return model.Task{}, fmt.Errorf("update task: %q is not a column it may write", c)
		}
		selected = append(selected, c)
	}
	var res model.Task
	err := r.change(ctx, func(tx *gorm.DB) error {
		// The workspace first, and held: of two tasks started at once, the
		// second then sees the first.
		if t.IfNoneOngoing {
			if err := holdWorkspace(tx, t.WorkspaceID, t.UserID); err != nil {
				return err
			}
		}
		var by people
		var moved bool
		if resume || restart || changesTask(selected) {
			var err error
			if by, moved, err = theirsStill(tx, t, selected); err != nil {
				return err
			}
		}
		var prev model.Task
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", t.ID).Take(&prev).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if allow != nil {
			if err := allow(tx, prev); err != nil {
				return err
			}
		}
		// Moved to another account since the caller read it. The server itself may
		// name none.
		if t.UserID != 0 && prev.UserID != t.UserID {
			return ErrNotFound
		}
		// After allow, which says why a closed task takes no answer.
		if err := asRead(tx, t, prev); err != nil {
			return err
		}
		write := selected
		// Decided by the row as it is held: it may have been blocked since the
		// caller read it.
		if resume && prev.Status == "blocked" && prev.Assignee != "human" {
			t.Status, write = "ongoing", append(slices.Clone(selected), "Status")
		}
		if restart && prev.Status == "ongoing" && prev.Assignee == "agent" {
			t.Status, write = "notstarted", append(slices.Clone(selected), "Status")
		}
		if prev.Status == pausedStatus && t.Status != pausedStatus && slices.Contains(write, "Status") {
			return ErrTaskPaused
		}
		// A message that moves nothing changes nothing.
		if by != (people{}) && changesTask(write) {
			if by.changed != 0 && !moved {
				t.ChangedForUserID, write = by.changed, append(slices.Clone(write), "ChangedForUserID")
				// One still paused is taken over as it is started again.
				if prev.Status != pausedStatus {
					is, err := inherit(tx, prev.UserID, people{created: prev.MadeFor(), changed: by.changed}, by)
					if err != nil {
						return err
					}
					if is.created != prev.MadeFor() {
						t.MadeForUserID, write = is.created, append(write, "MadeForUserID")
					}
				}
			}
			next := prev
			if slices.Contains(write, "Status") {
				next.Status = t.Status
			}
			if slices.Contains(write, "Assignee") {
				next.Assignee = t.Assignee
			}
			if by.gone && waits(next) {
				t.Status, write = pausedStatus, append(write, "Status")
			}
		}
		if err := tx.Model(&model.Task{ID: t.ID}).Select(write).Updates(&t).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", t.ID).Take(&res).Error; err != nil {
			return err
		}
		// Somebody else's close ends the turn what waited was for: kept, marked
		// not delivered, as at Stop. Before
		// first, which writes the words sent with it: those are kept.
		if prev.Status != res.Status && isFinished(res.Status) && attribution.Workspace(tx.Statement.Context) != res.WorkspaceID {
			if err := tx.Model(&model.Message{}).Where("task_id = ?", t.ID).Where(waiting).
				UpdateColumns(map[string]any{"waits_for_agent": false, "not_delivered": true}).Error; err != nil {
				return err
			}
		}
		if first != nil {
			if err := first(tx); err != nil {
				return err
			}
		}
		if prev.WorkspaceID != res.WorkspaceID {
			if err := ownedStill(tx, res.UserID, res.WorkspaceID); err != nil {
				return err
			}
			// A fork made for it is one like any other from here on.
			if err := tx.Model(&model.Workspace{}).Where("id = ? AND awaits_task = ?", res.WorkspaceID, true).
				UpdateColumn("awaits_task", false).Error; err != nil {
				return err
			}
			// A moved task takes its history with it.
			if err := tx.Model(&model.TaskStateTransition{}).
				Where("task_id = ?", t.ID).
				Update("workspace_id", res.WorkspaceID).Error; err != nil {
				return err
			}
			counted, err := statisticsWorkspace(tx, res.WorkspaceID)
			if err != nil {
				return err
			}
			if err := tx.Model(&model.TaskLatency{}).
				Where("task_id = ?", t.ID).
				Update("workspace_id", counted).Error; err != nil {
				return err
			}
			// What the old workspace's agent did is the new one's to answer
			// for: a task it completed is not one a person took from them.
			if err := tx.Model(&model.TaskStateTransition{}).
				Where("task_id = ? AND by_workspace_id = ?", t.ID, prev.WorkspaceID).
				Update("by_workspace_id", res.WorkspaceID).Error; err != nil {
				return err
			}
			// The agent session is the old workspace's agent's: the new one's
			// would take up a stranger's conversation, or be told to carry on a
			// turn it never ran. Here, as the task may be offered to it the
			// moment this write is seen.
			if err := tx.Where("id = ?", t.ID).Delete(&model.TaskAgentSession{}).Error; err != nil {
				return err
			}
			if err := taskMoved(tx, res, prev.WorkspaceID); err != nil {
				return err
			}
			if res.ClosedCards, err = stopWaiting(tx, res.ID); err != nil {
				return err
			}
			if len(res.ClosedCards) > 0 {
				if err := syncNeedsInput(tx, res.ID); err != nil {
					return err
				}
			}
		}
		if prev.Status == res.Status {
			return nil
		}
		res.StatusChanged = true
		if isFinished(res.Status) {
			finished, err := closeWaitingCards(tx, res.ID, res.Status)
			if err != nil {
				return err
			}
			res.ClosedCards = append(res.ClosedCards, finished...)
		}
		from, err := currentTaskState(tx, t.ID, prev.Status)
		if err != nil {
			return err
		}
		return recordTaskStateTransition(tx, res, from, model.TaskStateFromStatus(res.Status))
	})
	if err != nil {
		return model.Task{}, err
	}
	res.Messages, res.ToolCalls, res.ToolCallCount = t.Messages, t.ToolCalls, t.ToolCallCount
	return res, nil
}

// DeleteTask removes a task and everything that points at it.
//
// Every child has to go first, and every child means every child: Task declares
// both Messages and ToolCalls as associations, so AutoMigrate gives each a real
// foreign key back to tasks.id, and a row left in either one refuses the delete
// outright with "violates foreign key constraint". Clearing only the messages
// is what made deleting any task that had run a tool fail.
//
// The Slack thread mapping carries no such constraint, so it cannot block the
// delete — it is cleared anyway, because a row keyed by a task id that no
// longer exists is never going to be read again.
//
// It answers the files the task and its messages named.
func (r *repository) DeleteTask(ctx context.Context, workspaceID, taskID int64, userID int64) ([]model.TaskAttachment, error) {
	var files []model.TaskAttachment
	err := r.change(ctx, func(tx *gorm.DB) (err error) {
		files, err = deleteTask(tx, workspaceID, taskID, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func deleteTask(tx *gorm.DB, workspaceID, taskID, userID int64) ([]model.TaskAttachment, error) {
	// 0. What an add-on keeps on it goes first.
	if err := runHooks(hooks.taskDeleting, func(f func(*gorm.DB, *gorm.DB, int64, time.Time) error) error {
		return f(tx, tx.Model(&model.Task{}).Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID), userID, time.Now().UTC())
	}); err != nil {
		return nil, err
	}

	// 1. Delete everything that references this task
	var messages []model.Message
	if err := tx.Clauses(messageFiles).Where("task_id = ?", taskID).Delete(&messages).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id = ?", taskID).Delete(&model.ToolCall{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("id = ?", taskID).Delete(&model.TaskPlan{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("id = ?", taskID).Delete(&model.TaskAgentSession{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id = ?", taskID).Delete(&model.SlackTaskThread{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id = ?", taskID).Delete(&model.TaskStateTransition{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id = ?", taskID).Delete(&model.PanoDocTask{}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("task_id = ? OR blocker_id = ?", taskID, taskID).Delete(&model.TaskBlocker{}).Error; err != nil {
		return nil, err
	}
	if err := runHooks(hooks.tasksDeleted, func(f func(*gorm.DB, any) error) error { return f(tx, []int64{taskID}) }); err != nil {
		return nil, err
	}

	// 2. Delete the task
	var tasks []model.Task
	res := tx.Clauses(taskFiles).Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID).
		Delete(&tasks)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return namedFiles(tasks, messages), nil
}

// CreateMessage writes a message, put down to the workspace whose agent the
// context says wrote it, unless the message already names one. An agent's
// message is put down to the agent, model and reasoning level the context
// names, likewise.
func (r *repository) CreateMessage(ctx context.Context, m model.Message) error {
	attributeMessage(ctx, &m)
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := ownedStill(tx, m.UserID, 0, m.TaskID); err != nil {
			return err
		}
		if err := tx.Create(&m).Error; err != nil || !hasRequestStatus(m.Metadata) {
			return err
		}
		return syncNeedsInput(tx, m.TaskID)
	})
}

func attributeMessage(ctx context.Context, m *model.Message) {
	if m.ByWorkspaceID == 0 {
		m.ByWorkspaceID = attribution.Workspace(ctx)
	}
	// A person's words, or words written for what they did: an agent's message
	// stays the agent's.
	if m.Sender != "agent" && m.ByUserID == 0 {
		m.ByUserID = attribution.Person(ctx)
	}
	if m.Sender == "agent" && m.AgentID == 0 {
		agent := attribution.AgentOf(ctx)
		m.AgentID, m.AgentModelID, m.AgentEffortID = agent.ID, agent.ModelID, agent.EffortID
	}
}

// PostMessage writes a person's message and what it changes on its task, both
// or neither: a message kept without its task's change would be refused as a
// duplicate when sent again, and the change would never come. A ClientKey the
// task already has is gorm.ErrDuplicatedKey.
func (r *repository) PostMessage(ctx context.Context, m model.Message, t model.Task, columns ...string) (model.Task, error) {
	attributeMessage(ctx, &m)
	return r.updateTask(ctx, t, columns, nil, func(tx *gorm.DB) error { return tx.Create(&m).Error })
}

func (r *repository) DecideTask(ctx context.Context, m model.Message, t model.Task, columns ...string) (model.Task, error) {
	attributeMessage(ctx, &m)
	return r.updateTask(ctx, t, columns, stillOpen, func(tx *gorm.DB) error { return tx.Create(&m).Error })
}

// HasMessage says whether the task has a message its sender gave this key.
func (r *repository) HasMessage(ctx context.Context, taskID int64, clientKey string) (bool, error) {
	var found []int64
	err := r.conn(ctx).Model(&model.Message{}).Where("task_id = ? AND client_key = ? AND client_key <> ''", taskID, clientKey).Limit(1).Pluck("id", &found).Error
	return len(found) > 0, err
}

func (r *repository) ListMessages(ctx context.Context, taskID int64) ([]model.Message, error) {
	var msgs []model.Message
	err := r.conn(ctx).Where("task_id = ?", taskID).Find(&msgs).Error
	inTheOrderMade(msgs)
	return msgs, err
}

func (r *repository) UpdateMessageMetadata(ctx context.Context, taskID int64, messageID int64, metadata []byte) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		res := tx.Model(&model.Message{}).Where("id = ? AND task_id = ?", messageID, taskID).Update("metadata", metadata)
		if res.Error != nil {
			return res.Error
		}
		// A message that is not the task's changes nothing of it.
		if res.RowsAffected > 0 {
			if err := messageEdited(tx, taskID); err != nil {
				return err
			}
		}
		if !hasRequestStatus(metadata) {
			return nil
		}
		return syncNeedsInput(tx, taskID)
	})
}

// heldMessage reads a task's message for tx to change, and keeps every other
// change to it waiting until tx ends. ErrNotFound when the task has none such.
func heldMessage(tx *gorm.DB, taskID, messageID int64) (model.Message, error) {
	if tx.Name() != "postgres" {
		// SQLite locks no row: a write that changes nothing takes the one
		// writer's lock. An operator's own _pragma DSN has no
		// _txlock=immediate, and a read first ends in "database is locked".
		if err := tx.Model(&model.Message{}).Where("1 = 0").UpdateColumn("text", "").Error; err != nil {
			return model.Message{}, err
		}
	}
	var m model.Message
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND task_id = ?", messageID, taskID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, ErrNotFound
	}
	return m, err
}

func (r *repository) MergeMessageMetadata(ctx context.Context, taskID, messageID int64, change func(map[string]any) error) (model.Message, error) {
	var m model.Message
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		if m, err = heldMessage(tx, taskID, messageID); err != nil {
			return err
		}
		var metadata map[string]any
		if len(m.Metadata) > 0 {
			// Not an object: writing over it would lose it.
			if err := json.Unmarshal(m.Metadata, &metadata); err != nil {
				return fmt.Errorf("message %d metadata: %w", messageID, err)
			}
		}
		if metadata == nil {
			metadata = map[string]any{}
		}
		was, _ := metadata["status"].(string)
		if err := change(metadata); err != nil {
			return err
		}
		b, err := json.Marshal(metadata)
		if err != nil {
			return err
		}
		m.Metadata = b
		columns := map[string]any{"metadata": m.Metadata}
		// Who answered the card, written with the answer. A status written by
		// nobody in its place, or a card that waits again, is not their answer.
		now, _ := metadata["status"].(string)
		if by, is := attribution.Answer(ctx); is {
			m.ByUserID, columns["by_user_id"] = by, by
		} else if m.ByUserID != 0 && m.Sender == "agent" && now != was {
			m.ByUserID, columns["by_user_id"] = 0, 0
		}
		if err := tx.Model(&model.Message{}).Where("id = ?", messageID).Updates(columns).Error; err != nil {
			return err
		}
		if err := messageEdited(tx, taskID); err != nil {
			return err
		}
		if !hasRequestStatus(b) {
			return nil
		}
		return syncNeedsInput(tx, taskID)
	})
	if err != nil {
		return model.Message{}, err
	}
	return m, nil
}

func (r *repository) AnswerCard(ctx context.Context, taskID int64, messageID int64, answer func(model.Message) (model.Message, []byte, error)) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := heldMessage(tx, taskID, messageID)
		if err != nil {
			return err
		}
		reply, answered, err := answer(m)
		if err != nil {
			return err
		}
		if err := tx.Model(&model.Message{}).Where("id = ?", messageID).
			Updates(map[string]any{
				"metadata":   gorm.Expr(setAnsweredExpr(tx), string(answered)),
				"by_user_id": attribution.Person(ctx),
			}).Error; err != nil {
			return err
		}
		attributeMessage(ctx, &reply)
		return tx.Create(&reply).Error
	})
}

func (r *repository) EditMessage(ctx context.Context, taskID int64, messageID int64, edit func(model.Message) (string, []byte, error)) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := heldMessage(tx, taskID, messageID)
		if err != nil {
			return err
		}
		text, metadata, err := edit(m)
		if err != nil {
			return err
		}
		if err := tx.Model(&model.Message{}).Where("id = ?", messageID).
			Updates(map[string]any{"text": text, "metadata": datatypes.JSON(metadata)}).Error; err != nil {
			return err
		}
		return messageEdited(tx, taskID)
	})
}

// setAnsweredExpr is the card's metadata with its "answered" key set to the
// JSON in its one value, the rest left as stored.
func setAnsweredExpr(db *gorm.DB) string {
	if db.Dialector.Name() == "postgres" {
		return pgSetAnswered
	}
	return sqliteSetAnswered
}

const (
	pgSetAnswered     = "jsonb_set(metadata, '{answered}', CAST(? AS jsonb))"
	sqliteSetAnswered = "json_set(metadata, '$.answered', json(?))"
)

// CreateToolCall records a tool call on a task of the call's workspace that
// userID owns, ErrNotFound for any other task. The check and the insert are
// one statement: a native agent's run records a row per call it makes.
func (r *repository) CreateToolCall(ctx context.Context, tc model.ToolCall, userID int64) (model.ToolCall, error) {
	res := r.conn(ctx).Exec(`INSERT INTO tool_calls (id, created_at, task_id, workspace_id, tool_name, description, input_preview, status, output, call_id)
		SELECT ?, ?, id, workspace_id, ?, ?, ?, ?, ?, ? FROM tasks WHERE id = ? AND workspace_id = ? AND user_id = ?`,
		tc.ID, tc.CreatedAt, tc.ToolName, tc.Description, tc.InputPreview, tc.Status, trimToolCallOutput(tc.Output), tc.CallID, tc.TaskID, tc.WorkspaceID, userID)
	if res.Error != nil {
		return model.ToolCall{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.ToolCall{}, ErrNotFound
	}
	return tc, nil
}

// TaskToolCallsPage is how many tool calls a task is read with; the rest are
// paged in with ListToolCalls (#921).
const TaskToolCallsPage = 200

// ListToolCalls returns up to limit of a task's tool calls made before the one
// with id before, or its latest when before is 0, oldest first.
func (r *repository) ListToolCalls(ctx context.Context, taskID, before int64, limit int) ([]model.ToolCall, error) {
	q := r.conn(ctx).Where("task_id = ?", taskID)
	if before != 0 {
		q = q.Where("id < ?", before)
	}
	var tcs []model.ToolCall
	if err := q.Order("id desc").Limit(limit).Find(&tcs).Error; err != nil {
		return nil, err
	}
	slices.Reverse(tcs)
	return tcs, nil
}

// ListTurnToolCalls lists the calls a native agent made on a task since since,
// those with an id of the agent's own, oldest first.
func (r *repository) ListTurnToolCalls(ctx context.Context, taskID, workspaceID int64, since time.Time) ([]model.ToolCall, error) {
	// SQLite compares times as text, zone and all: the query only narrows, by
	// more than any two zones differ.
	var tcs []model.ToolCall
	err := r.conn(ctx).Where("task_id = ? AND workspace_id = ? AND created_at >= ? AND call_id <> ''", taskID, workspaceID, since.Add(-48*time.Hour)).Order("id").Find(&tcs).Error
	return slices.DeleteFunc(tcs, func(tc model.ToolCall) bool { return tc.CreatedAt.Before(since) }), err
}

// UpdateToolCallStatus sets a tool call's status and output and returns the
// row, in one statement: a native agent's run updates one per call it makes.
func (r *repository) UpdateToolCallStatus(ctx context.Context, id int64, status, output string) (model.ToolCall, error) {
	var tc model.ToolCall
	db := r.conn(ctx)
	res := db.Model(&tc).Clauses(returning(db, &tc)).Where("id = ?", id).
		Updates(map[string]any{"status": status, "output": trimToolCallOutput(output)})
	if res.Error != nil {
		return model.ToolCall{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.ToolCall{}, ErrNotFound
	}
	return tc, nil
}

// trimToolCallOutput caps output: past ToolCallOutputMaxLen characters, the
// first ones and an ellipsis. It counts characters, never
// bytes, so a cut never splits one into invalid UTF-8.
func trimToolCallOutput(output string) string {
	if utf8.RuneCountInString(output) <= model.ToolCallOutputMaxLen {
		return output
	}
	return string([]rune(output)[:model.ToolCallOutputMaxLen-1]) + "…"
}

// UpdateToolCallsWorkspaceID re-scopes every ToolCall belonging to taskID to
// workspaceID. ToolCall.WorkspaceID is denormalized from the parent Task at
// creation time and is otherwise never touched again, so moving a task to a
// different workspace must reconcile it here or existing tool-call rows keep
// pointing at the task's old workspace.
func (r *repository) UpdateToolCallsWorkspaceID(ctx context.Context, taskID int64, workspaceID int64) error {
	return r.conn(ctx).Model(&model.ToolCall{}).Where("task_id = ?", taskID).Update("workspace_id", workspaceID).Error
}

// SaveTaskPlan writes the plan of a task of workspaceID that userID owns, or
// replaces it and counts the update, and returns the row; ErrNotFound for any
// other task. One statement: an agent revises its plan as it works.
func (r *repository) SaveTaskPlan(ctx context.Context, p model.TaskPlan, workspaceID, userID int64) (model.TaskPlan, error) {
	var saved []model.TaskPlan
	err := r.conn(ctx).Raw(`INSERT INTO task_plans (id, created_at, updated_at, content, version)
		SELECT id, ?, ?, ?, 1 FROM tasks WHERE id = ? AND workspace_id = ? AND user_id = ?
		ON CONFLICT (id) DO UPDATE SET updated_at = excluded.updated_at, content = excluded.content, version = task_plans.version + 1
		RETURNING id, created_at, updated_at, content, version`,
		p.UpdatedAt, p.UpdatedAt, p.Content, p.ID, workspaceID, userID).Scan(&saved).Error
	if err != nil {
		return model.TaskPlan{}, err
	}
	if len(saved) == 0 {
		return model.TaskPlan{}, ErrNotFound
	}
	return saved[0], nil
}

// DeleteTaskPlan removes the plan of a task of workspaceID that userID owns.
// A task with no plan is not an error.
func (r *repository) DeleteTaskPlan(ctx context.Context, taskID, workspaceID, userID int64) error {
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID)
	return r.conn(ctx).Where("id IN (?)", task).Delete(&model.TaskPlan{}).Error
}

// GetTaskPlan returns a task's plan, ErrNotFound when it has none. The caller
// has checked the task is the reader's.
func (r *repository) GetTaskPlan(ctx context.Context, taskID int64) (model.TaskPlan, error) {
	// Find, not Take: most tasks have no plan, and Take logs every miss.
	var ps []model.TaskPlan
	if err := r.conn(ctx).Where("id = ?", taskID).Limit(1).Find(&ps).Error; err != nil {
		return model.TaskPlan{}, err
	}
	if len(ps) == 0 {
		return model.TaskPlan{}, ErrNotFound
	}
	return ps[0], nil
}

// SaveTaskAgentSession writes or replaces the agent session of a task of
// workspaceID that userID owns, in one statement; ErrNotFound for any other
// task.
func (r *repository) SaveTaskAgentSession(ctx context.Context, s model.TaskAgentSession, workspaceID, userID int64) error {
	res := r.conn(ctx).Exec(`INSERT INTO task_agent_sessions (id, updated_at, agent_id, session_id, model_id, effort_id)
		SELECT id, ?, ?, ?, ?, ? FROM tasks WHERE id = ? AND workspace_id = ? AND user_id = ?
		ON CONFLICT (id) DO UPDATE SET updated_at = excluded.updated_at, agent_id = excluded.agent_id,
			session_id = excluded.session_id, model_id = excluded.model_id, effort_id = excluded.effort_id`,
		s.UpdatedAt, s.AgentID, s.SessionID, s.ModelID, s.EffortID, s.ID, workspaceID, userID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// NameTaskAgent records the agent a task of workspaceID that userID owns runs
// on, while the task still names from (0: none yet); a task that names
// another keeps it. The column is NULL on rows from before it existed.
func (r *repository) NameTaskAgent(ctx context.Context, taskID, workspaceID, userID, from, agentID int64) error {
	return r.conn(ctx).Model(&model.Task{}).
		Where("id = ? AND workspace_id = ? AND user_id = ? AND COALESCE(agent_id, 0) = ?", taskID, workspaceID, userID, from).
		Update("agent_id", agentID).Error
}

// GetTaskAgentSession returns the agent session of a task of workspaceID that
// userID owns, ErrNotFound when it has none.
func (r *repository) GetTaskAgentSession(ctx context.Context, taskID, workspaceID, userID int64) (model.TaskAgentSession, error) {
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID)
	// Find, not Take: a miss is ordinary, and Take logs every one.
	var ss []model.TaskAgentSession
	if err := r.conn(ctx).Where("id IN (?)", task).Limit(1).Find(&ss).Error; err != nil {
		return model.TaskAgentSession{}, err
	}
	if len(ss) == 0 {
		return model.TaskAgentSession{}, ErrNotFound
	}
	return ss[0], nil
}

// DeleteTaskAgentSession forgets the agent session a task ran on, as a task
// handed to another agent does. A move forgets it in its own write.
func (r *repository) DeleteTaskAgentSession(ctx context.Context, taskID int64) error {
	return r.conn(ctx).Where("id = ?", taskID).Delete(&model.TaskAgentSession{}).Error
}

// SetTaskAgentTurn marks a turn started on the agent session of a task of
// workspaceID that userID owns, or with nil ended, and forgets the carry-ons
// of the turn before. False for a task with no session kept.
func (r *repository) SetTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt *time.Time) (bool, error) {
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID)
	var promptedAt *time.Time
	if startedAt != nil {
		now := time.Now().UTC()
		promptedAt = &now
	}
	res := r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?)", task).
		Updates(map[string]any{"turn_started_at": startedAt, "carry_ons": 0, "carried_on_at": nil, "prompted_at": promptedAt, "asked": false})
	return res.RowsAffected > 0, res.Error
}

// ListMarkedTaskAgentTurns lists the agent sessions of every task of
// workspaceID that userID owns with a turn marked started, whatever became of
// the task since.
func (r *repository) ListMarkedTaskAgentTurns(ctx context.Context, workspaceID, userID int64) ([]model.TaskAgentSession, error) {
	tasks := r.conn(ctx).Model(&model.Task{}).Select("id").Where("workspace_id = ? AND user_id = ?", workspaceID, userID)
	var marked []model.TaskAgentSession
	err := r.conn(ctx).Where("turn_started_at IS NOT NULL AND id IN (?)", tasks).Order("turn_started_at").Find(&marked).Error
	return marked, err
}

// ListCutTaskAgentTurns lists the ongoing tasks of workspaceID that userID
// owns, still assigned to the agent, whose agent session, agentID's, has a
// turn marked started: one cut off before it could end, or still running.
func (r *repository) ListCutTaskAgentTurns(ctx context.Context, workspaceID, userID, agentID int64) ([]model.TaskAgentSession, error) {
	tasks := r.conn(ctx).Model(&model.Task{}).Select("id").Where("workspace_id = ? AND user_id = ? AND status = ? AND assignee = ?", workspaceID, userID, "ongoing", "agent")
	return r.markedTurns(ctx, agentID, tasks)
}

// ListMovableTaskAgentTurns is ListCutTaskAgentTurns for the turns another
// connection may take over while they run (movableTasks).
func (r *repository) ListMovableTaskAgentTurns(ctx context.Context, workspaceID, userID, agentID int64) ([]model.TaskAgentSession, error) {
	return r.markedTurns(ctx, agentID, r.movableTasks(ctx, workspaceID, userID))
}

// markedTurns lists agentID's sessions of these tasks with a turn marked
// started, the first started first.
func (r *repository) markedTurns(ctx context.Context, agentID int64, tasks *gorm.DB) ([]model.TaskAgentSession, error) {
	var marked []model.TaskAgentSession
	err := r.conn(ctx).Where("turn_started_at IS NOT NULL AND agent_id = ? AND id IN (?)", agentID, tasks).
		Order("turn_started_at").Find(&marked).Error
	return marked, err
}

// notTaken is a task closed last by its own workspace's agent, or by nobody
// known: what the agenttask controller's Taken calls not taken from it.
const notTaken = `COALESCE((SELECT by_workspace_id FROM task_state_transitions
	WHERE task_id = tasks.id AND to_state IN ? ORDER BY id DESC LIMIT 1), tasks.workspace_id) = tasks.workspace_id`

// movableTasks picks the ids of the tasks whose running turn may change hands:
// still the agent's, whatever status it has set in the turn itself, and not
// closed by somebody else, whose close ends the turn.
func (r *repository) movableTasks(ctx context.Context, workspaceID, userID int64) *gorm.DB {
	closed := []model.TaskState{model.TaskStateCompleted, model.TaskStateRejected}
	return r.conn(ctx).Model(&model.Task{}).Select("id").
		Where("workspace_id = ? AND user_id = ? AND assignee = ?", workspaceID, userID, "agent").
		Where("status IN ? OR (status IN ? AND "+notTaken+")", []string{"ongoing", "blocked"}, []string{"completed", "rejected"}, closed)
}

// StartTaskAgentCarryOn counts one more carry-on of a task's cut turn, and
// reports whether it is the caller's to run: not when the turn has ended, the
// task is no longer the agent's or ongoing, its workspace is archived, or
// another turn started or somebody counted one since startedAt and carryOns
// were read.
func (r *repository) StartTaskAgentCarryOn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int, at time.Time) (bool, error) {
	open := r.conn(ctx).Model(&model.Workspace{}).Select("id").Where("id = ? AND archived_at IS NULL", workspaceID)
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id IN (?) AND user_id = ? AND status = ? AND assignee = ?", taskID, open, userID, "ongoing", "agent")
	res := r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?) AND turn_started_at = ? AND carry_ons = ?", task, startedAt, carryOns).
		Updates(map[string]any{"carry_ons": carryOns + 1, "carried_on_at": at})
	return res.RowsAffected == 1, res.Error
}

// RaiseTaskAgentCarryOns counts a cut turn's carry-ons as at least atLeast.
func (r *repository) RaiseTaskAgentCarryOns(ctx context.Context, taskID, workspaceID, userID int64, atLeast int) error {
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID)
	return r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?) AND turn_started_at IS NOT NULL AND carry_ons < ?", task, atLeast).
		Update("carry_ons", atLeast).Error
}

// TakeOverTaskAgentTurn moves a running turn to the caller, false when it is
// not the caller's to take: it ended, its task is not one of movableTasks any
// more, or somebody took it or carried it on since startedAt and carryOns
// were read. It counts as StartTaskAgentCarryOn does, so the two never both
// win, but leaves carried_on_at alone: the agent was asked nothing again.
func (r *repository) TakeOverTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int) (bool, error) {
	task := r.movableTasks(ctx, workspaceID, userID).Where("id = ?", taskID)
	res := r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?) AND turn_started_at = ? AND carry_ons = ?", task, startedAt, carryOns).
		Update("carry_ons", carryOns+1)
	return res.RowsAffected == 1, res.Error
}

// EndTaskAgentTurn clears the mark of the turn started at startedAt and handed
// on carryOns times, as SetTaskAgentTurn does with nil, and reports whether
// that was the turn marked.
func (r *repository) EndTaskAgentTurn(ctx context.Context, taskID, workspaceID, userID int64, startedAt time.Time, carryOns int) (bool, error) {
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID)
	res := r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?) AND turn_started_at = ? AND carry_ons = ?", task, startedAt, carryOns).
		Updates(map[string]any{"turn_started_at": nil, "carry_ons": 0, "carried_on_at": nil, "prompted_at": nil, "asked": false})
	return res.RowsAffected == 1, res.Error
}

// StartTaskAgentQuestion marks the server's own question as the turn running
// on a task's agent session, and reports whether it is the caller's to ask: not
// while a turn is marked, nor when the task is no longer the agent's or
// ongoing, or its workspace is archived.
func (r *repository) StartTaskAgentQuestion(ctx context.Context, taskID, workspaceID, userID int64, at time.Time) (bool, error) {
	open := r.conn(ctx).Model(&model.Workspace{}).Select("id").Where("id = ? AND archived_at IS NULL", workspaceID)
	task := r.conn(ctx).Model(&model.Task{}).Select("id").Where("id = ? AND workspace_id IN (?) AND user_id = ? AND status = ? AND assignee = ?", taskID, open, userID, "ongoing", "agent")
	res := r.conn(ctx).Model(&model.TaskAgentSession{}).Where("id IN (?) AND turn_started_at IS NULL", task).
		Updates(map[string]any{"turn_started_at": at, "carry_ons": 0, "carried_on_at": nil, "prompted_at": at, "asked": true})
	return res.RowsAffected == 1, res.Error
}

// storedAttachment is an entry of a task's or message's attachments column.
// Every field is typed, so a column with a malformed entry is skipped whole.
type storedAttachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
	URL      string `json:"url"`
}

// GetWorkspaceAttachments lists the attachments of every task in a workspace
// and of its messages, each with the task it belongs to.
func (r *repository) GetWorkspaceAttachments(ctx context.Context, workspaceID int64) ([]model.TaskAttachment, error) {
	type row struct {
		TaskID      int64
		Attachments string
	}
	var rows []row
	if err := r.conn(ctx).Model(&model.Task{}).Select("id AS task_id, attachments").
		Where("workspace_id = ?", workspaceID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	var msgRows []row
	if err := r.conn(ctx).Model(&model.Message{}).Select("messages.task_id, messages.attachments").
		Joins("JOIN tasks ON tasks.id = messages.task_id").
		Where("tasks.workspace_id = ?", workspaceID).Order("messages.id").Scan(&msgRows).Error; err != nil {
		return nil, err
	}
	var out []model.TaskAttachment
	for _, rw := range append(rows, msgRows...) {
		if rw.Attachments == "" {
			continue
		}
		var atts []storedAttachment
		if json.Unmarshal([]byte(rw.Attachments), &atts) != nil {
			continue
		}
		for _, a := range atts {
			if a.ID != "" {
				out = append(out, model.TaskAttachment{TaskID: rw.TaskID, ID: a.ID, MimeType: a.MimeType})
			}
		}
	}
	return out, nil
}

func (r *repository) SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error) {
	var p model.Workspace
	err := r.conn(ctx).First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Workspace{}, ErrNotFound
	}
	return p, err
}

func (r *repository) SystemGetTask(ctx context.Context, id int64) (model.Task, error) {
	var t model.Task
	err := r.conn(ctx).First(&t, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Task{}, ErrNotFound
	}
	return t, err
}

func (r *repository) SystemGetMessage(ctx context.Context, id int64) (model.Message, error) {
	var m model.Message
	err := r.conn(ctx).First(&m, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Message{}, ErrNotFound
	}
	return m, err
}

func (r *repository) SystemGetUser(ctx context.Context, id int64) (model.User, error) {
	a, err := r.accounts().Get(r.conn(ctx), id)
	return accounts.ToModel(a), err
}

func (r *repository) SystemListTasksByStatus(ctx context.Context, status string) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Where("status = ?", status).Find(&tasks).Error
	return tasks, err
}

func (r *repository) SystemCheckTaskExists(ctx context.Context, workspaceID, parentID int64, status string) (bool, error) {
	var count int64
	err := r.conn(ctx).Model(&model.Task{}).
		Where("workspace_id = ? AND parent_id = ? AND status = ?", workspaceID, parentID, status).
		Count(&count).Error
	return count > 0, err
}

func (r *repository) CheckTaskOwner(ctx context.Context, taskID, userID int64) error {
	var count int64
	err := r.conn(ctx).Model(&model.Task{}).Where("id = ? AND user_id = ?", taskID, userID).Count(&count).Error
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

// SystemCreateCronRun creates t, a scheduled run of the cron t.ParentID, unless
// that run already exists: idx_tasks_cron_run allows one task per (parent_id,
// created_at), and every backend instance ticking a minute writes the same
// pair, so exactly one of them gets true. Losing is not an error, so the
// conflict is skipped rather than raised and logged.
func (r *repository) SystemCreateCronRun(ctx context.Context, t model.Task) (bool, error) {
	created := false
	err := r.change(ctx, func(tx *gorm.DB) error {
		// An error, not a run made elsewhere: the next tick makes it there.
		if err := ownedStill(tx, t.UserID, t.WorkspaceID); err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&t)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		// The schedule is held while its run is made: its deletion waits, then
		// sees the run among those naming its files. One deleted, or no longer
		// scheduled, has no run. Read after the insert: a SQLite transaction
		// that reads before it writes is refused while another writes.
		var parent model.Task
		if err := tx.Clauses(clause.Locking{Strength: "KEY SHARE"}).Select("id").
			Where("id = ? AND status = ?", t.ParentID, "cron").Take(&parent).Error; err != nil {
			return err
		}
		created = true
		return recordTaskStateTransition(tx, t, model.TaskStateNone, model.TaskStateFromStatus(t.Status))
	})
	// Not found is the schedule's: the run was taken back with the insert.
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return created && err == nil, err
}

// SystemStartOneTimeTask turns a one-time cron template into its own run: it
// becomes notstarted with no schedule, keeping its ID, and takes t's timestamps
// and, when it differs, body. read is the task as the scheduler read it: only
// one still in cron, on that schedule and its account's, is changed, so a time given to it since
// is kept, and of several backend instances exactly one gets true. A body to be
// written goes only over the one it was made from.
func (r *repository) SystemStartOneTimeTask(ctx context.Context, t, read model.Task) (bool, error) {
	started := false
	err := r.change(ctx, func(tx *gorm.DB) error {
		q := tx.Model(&model.Task{}).
			Where("id = ? AND user_id = ? AND status = ? AND cron_schedule = ?", t.ID, read.UserID, "cron", read.CronSchedule)
		columns := map[string]any{
			"status":        "notstarted",
			"cron_schedule": "",
			"cron_due_at":   0,
			"created_at":    t.CreatedAt,
			"updated_at":    t.UpdatedAt,
		}
		if t.Body != read.Body {
			columns["body"] = t.Body
			q = q.Where("body = ?", read.Body)
		}
		res := q.Updates(columns)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		started = true
		from, err := currentTaskState(tx, t.ID, "cron")
		if err != nil {
			return err
		}
		return recordTaskStateTransition(tx, t, from, model.TaskStateFromStatus("notstarted"))
	})
	return started && err == nil, err
}

// SystemSetCronDue leaves updated_at alone: it says when a person, or their
// agent, last wrote the task.
func (r *repository) SystemSetCronDue(ctx context.Context, id int64, schedule string, dueAt int64) error {
	return r.conn(ctx).Model(&model.Task{}).
		Where("id = ? AND status = ? AND cron_schedule = ?", id, "cron", schedule).
		UpdateColumn("cron_due_at", dueAt).Error
}

func (r *repository) GetDetailedWorkspaceStats(ctx context.Context, workspaceID int64, startTime, endTime int64) (model.DetailedStats, error) {
	return r.detailedStats(ctx, "workspace_id = ?", workspaceID, startTime, endTime)
}

func (r *repository) GetDetailedStatsOfWorkspaces(ctx context.Context, workspaceIDs []int64, startTime, endTime int64) (model.DetailedStats, error) {
	return r.detailedStats(ctx, "workspace_id IN ?", workspaceIDs, startTime, endTime)
}

// GetDetailedUserStats is the same five aggregations summed over every
// workspace the user owns, plus the per-workspace breakdown.
//
// It scopes on telemetries.user_id, which every writer sets and which carries
// its own index, rather than joining through the workspace list. The one
// difference that follows from scoping this way is that rows belonging to no
// workspace (user creation, action 18) are in scope — none of them are actions
// the summary buckets, so the account totals still add up to exactly the sum of
// the per-workspace views.
func (r *repository) GetDetailedUserStats(ctx context.Context, userID int64, startTime, endTime int64) (model.UserStats, error) {
	var res model.UserStats

	base, err := r.detailedStats(ctx, "user_id = ?", userID, startTime, endTime)
	if err != nil {
		return res, err
	}
	res.Summary = base.Summary
	res.Timeseries = base.Timeseries
	res.Heatmap = base.Heatmap

	// Conditional sums keep this to one pass over the window instead of one
	// query per metric. The LEFT JOIN is what supplies the name; a workspace
	// that has since been deleted still has telemetry rows, and those come back
	// with an empty name rather than being dropped — dropping them would make
	// the breakdown quietly fail to add up to the summary above.
	//
	// workspace_id = 0 is excluded because it is not a workspace: those are the
	// account-level rows described above, and they have no row to join to.
	res.Workspaces = make([]model.WorkspaceStatsRow, 0)
	err = r.conn(ctx).Model(&model.Telemetry{}).
		Select(
			"telemetries.workspace_id as workspace_id,"+
				" COALESCE(workspaces.name, '') as name,"+
				" SUM(CASE WHEN telemetries.action = ? THEN 1 ELSE 0 END) as tasks_completed,"+
				" SUM(CASE WHEN telemetries.action = ? THEN 1 ELSE 0 END) as messages",
			model.ActionIDTaskComplete, model.ActionIDMessageCreate).
		Joins("LEFT JOIN workspaces ON workspaces.id = telemetries.workspace_id").
		Where("telemetries.user_id = ?", userID).
		Where("telemetries.occurred_at >= ? AND telemetries.occurred_at <= ?", startTime, endTime).
		Where("telemetries.workspace_id <> 0").
		// Postgres requires every non-aggregated column in the GROUP BY, so the
		// name is grouped alongside the ID rather than merely selected.
		Group("telemetries.workspace_id, workspaces.name").
		// A workspace with neither a completion nor a message in the window has
		// nothing to say on this panel — it would still be listed, because
		// other action types (a rename, a permission prompt) put a row in
		// range. The expressions are repeated rather than referenced by alias:
		// Postgres allows a select alias in ORDER BY but not in HAVING.
		Having(
			"SUM(CASE WHEN telemetries.action = ? THEN 1 ELSE 0 END) > 0"+
				" OR SUM(CASE WHEN telemetries.action = ? THEN 1 ELSE 0 END) > 0",
			model.ActionIDTaskComplete, model.ActionIDMessageCreate).
		Order("tasks_completed DESC, messages DESC, telemetries.workspace_id ASC").
		Scan(&res.Workspaces).Error

	return res, err
}

// detailedStats runs the five aggregations behind both statistics endpoints.
//
// scopeClause is a parameterised predicate ("workspace_id = ?",
// "workspace_id IN ?" or "user_id = ?") rather than a column name pasted
// into a string, so widening the scope cannot become a way to inject SQL.
func (r *repository) detailedStats(ctx context.Context, scopeClause string, scopeValue any, startTime, endTime int64) (model.DetailedStats, error) {
	var res model.DetailedStats

	// Dialect specific date formatting
	dialect := r.conn(ctx).Dialector.Name()
	var dateExpr, hourExpr string
	if dialect == "sqlite" {
		dateExpr = "strftime('%Y-%m-%d', datetime(occurred_at, 'unixepoch', 'localtime'))"
		hourExpr = "strftime('%Y-%m-%d %H:00', datetime(occurred_at, 'unixepoch', 'localtime'))"
	} else {
		// Assume Postgres
		dateExpr = "TO_CHAR(TO_TIMESTAMP(occurred_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD')"
		hourExpr = "TO_CHAR(TO_TIMESTAMP(occurred_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:00')"
	}

	// 1. Get Summary Stats
	type countResult struct {
		Action uint8
		Count  int64
	}
	var summaryResults []countResult
	err := r.conn(ctx).Model(&model.Telemetry{}).
		Select("action, count(*) as count").
		Where(scopeClause, scopeValue).
		Where("occurred_at >= ? AND occurred_at <= ?", startTime, endTime).
		Group("action").
		Scan(&summaryResults).Error
	if err != nil {
		return res, err
	}

	for _, row := range summaryResults {
		switch row.Action {
		case model.ActionIDTaskComplete:
			res.Summary.TasksCompleted = row.Count
		case model.ActionIDTaskFromScheduled:
			res.Summary.TasksScheduled = row.Count
		case model.ActionIDMessageCreate:
			res.Summary.Messages = row.Count
		case model.ActionIDTaskApproveManual, model.ActionIDMCPPermissionManual:
			res.Summary.ManualApprovals += row.Count
		case model.ActionIDMCPPermissionAuto:
			res.Summary.AutoApprovals += row.Count
		case model.ActionIDTaskRejectManual, model.ActionIDMCPPermissionDeny:
			res.Summary.Denies += row.Count
		}
	}

	// 2. Get Timeseries for Tasks Completed
	err = r.conn(ctx).Model(&model.Telemetry{}).
		Select(dateExpr+" as date, count(*) as count").
		Where(scopeClause, scopeValue).
		Where("occurred_at >= ? AND occurred_at <= ? AND action = ?", startTime, endTime, model.ActionIDTaskComplete).
		Group("date").
		Order("date ASC").
		Scan(&res.Timeseries.TasksCompleted).Error
	if err != nil {
		return res, err
	}

	// 3. Get Timeseries for Messages
	err = r.conn(ctx).Model(&model.Telemetry{}).
		Select(dateExpr+" as date, count(*) as count").
		Where(scopeClause, scopeValue).
		Where("occurred_at >= ? AND occurred_at <= ? AND action = ?", startTime, endTime, model.ActionIDMessageCreate).
		Group("date").
		Order("date ASC").
		Scan(&res.Timeseries.Messages).Error
	if err != nil {
		return res, err
	}

	// 4. Heatmap: hourly buckets for windows of a week or less, daily buckets otherwise
	const heatmapHourlyThresholdSeconds = 7 * 24 * 3600
	bucketExpr := dateExpr
	res.Heatmap.Granularity = "day"
	if endTime > startTime && endTime-startTime <= heatmapHourlyThresholdSeconds {
		bucketExpr = hourExpr
		res.Heatmap.Granularity = "hour"
	}
	res.Heatmap.RangeStart = startTime
	res.Heatmap.RangeEnd = endTime

	err = r.conn(ctx).Model(&model.Telemetry{}).
		Select(bucketExpr+" as bucket, count(*) as count").
		Where(scopeClause, scopeValue).
		Where("occurred_at >= ? AND occurred_at <= ? AND action = ?", startTime, endTime, model.ActionIDTaskComplete).
		Group("bucket").
		Order("bucket ASC").
		Scan(&res.Heatmap.TasksCompleted).Error
	if err != nil {
		return res, err
	}

	err = r.conn(ctx).Model(&model.Telemetry{}).
		Select(bucketExpr+" as bucket, count(*) as count").
		Where(scopeClause, scopeValue).
		Where("occurred_at >= ? AND occurred_at <= ? AND action = ?", startTime, endTime, model.ActionIDMessageCreate).
		Group("bucket").
		Order("bucket ASC").
		Scan(&res.Heatmap.Messages).Error

	return res, err
}

func (r *repository) GetWorkspaceTaskCounts(ctx context.Context, workspaceID int64) (int64, int64, error) {
	var total, active int64
	err := r.conn(ctx).Model(&model.Task{}).
		Where("workspace_id = ?", workspaceID).
		Count(&total).Error
	if err != nil {
		return 0, 0, err
	}

	err = r.conn(ctx).Model(&model.Task{}).
		Where("workspace_id = ? AND status NOT IN ?", workspaceID, []string{"completed", "archived"}).
		Count(&active).Error
	return active, total, err
}

// ClaimTelemetryAggregation is the distributed lock for the telemetry
// aggregator: it inserts the claim row and reports whether *this* call
// created it. With several backend instances polling the same schedule, only
// the one whose INSERT wins the unique index gets true; every other sees
// RowsAffected == 0 from the ON CONFLICT DO NOTHING and skips the run.
func (r *repository) ClaimTelemetryAggregation(ctx context.Context, aggregationType, periodKey string) (bool, error) {
	result := r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.TelemetryAggregation{
		CreatedAt:       time.Now(),
		AggregationType: aggregationType,
		PeriodKey:       periodKey,
	})
	return result.RowsAffected > 0, result.Error
}

// telemetryCount is one grouped row out of a telemetry rollup source query.
type telemetryCount struct {
	UserID      int64
	WorkspaceID int64
	Action      uint8
	SubActionID uint8
	Actor       uint8
	Count       int64
}

// telemetryCounts groups source rows in [periodStart, periodEnd) by the
// dimensions every rollup shares. table names the model to scan ("telemetries"
// for the hourly source, "hourly_telemetries" for the daily source, and so
// on), which is safe to interpolate because it is always one of our own
// constant table names, never caller input.
func (r *repository) telemetryCounts(ctx context.Context, table string, periodStart, periodEnd int64) ([]telemetryCount, error) {
	var counts []telemetryCount
	err := r.conn(ctx).Table(table).
		Select("user_id, workspace_id, action, sub_action_id, actor, sum(count) as count").
		Where("period_start >= ? AND period_start < ?", periodStart, periodEnd).
		Group("user_id, workspace_id, action, sub_action_id, actor").
		Scan(&counts).Error
	return counts, err
}

// AggregateHourlyTelemetry rolls the raw telemetries table up into one
// hourly_telemetries row per (user, workspace, action, sub-action, actor) for
// [periodStart, periodEnd) — normally one complete hour. OnConflict DoNothing
// makes a re-run over the same period a no-op rather than doubling counts;
// ClaimTelemetryAggregation is what stops that re-run from happening at all
// under normal operation.
func (r *repository) AggregateHourlyTelemetry(ctx context.Context, periodStart, periodEnd int64) error {
	var counts []telemetryCount
	err := r.conn(ctx).Model(&model.Telemetry{}).
		Select("user_id, workspace_id, action, sub_action_id, actor, count(*) as count").
		Where("occurred_at >= ? AND occurred_at < ?", periodStart, periodEnd).
		Group("user_id, workspace_id, action, sub_action_id, actor").
		Scan(&counts).Error
	if err != nil || len(counts) == 0 {
		return err
	}

	rows := make([]model.HourlyTelemetry, len(counts))
	for i, c := range counts {
		rows[i] = model.HourlyTelemetry{
			PeriodStart: periodStart,
			UserID:      c.UserID,
			WorkspaceID: c.WorkspaceID,
			Action:      c.Action,
			SubActionID: c.SubActionID,
			Actor:       c.Actor,
			Count:       c.Count,
		}
	}
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// AggregateDailyTelemetry rolls hourly_telemetries up into one
// daily_telemetries row per dimension set for [periodStart, periodEnd) —
// normally one complete day — so the raw event log is never rescanned for a
// day-or-wider report.
func (r *repository) AggregateDailyTelemetry(ctx context.Context, periodStart, periodEnd int64) error {
	counts, err := r.telemetryCounts(ctx, "hourly_telemetries", periodStart, periodEnd)
	if err != nil || len(counts) == 0 {
		return err
	}

	rows := make([]model.DailyTelemetry, len(counts))
	for i, c := range counts {
		rows[i] = model.DailyTelemetry{
			PeriodStart: periodStart,
			UserID:      c.UserID,
			WorkspaceID: c.WorkspaceID,
			Action:      c.Action,
			SubActionID: c.SubActionID,
			Actor:       c.Actor,
			Count:       c.Count,
		}
	}
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// AggregateMonthlyTelemetry rolls daily_telemetries up into
// monthly_telemetries for [periodStart, periodEnd) — periodStart is the
// month's first instant and periodEnd is "today", so the sum only ever covers
// complete days. Unlike the hourly/daily rollups this one runs once a day for
// as long as the month is open, so the row for a given dimension set is
// upserted (its count replaced with the freshly summed total) rather than
// inserted once.
func (r *repository) AggregateMonthlyTelemetry(ctx context.Context, periodStart, periodEnd int64) error {
	counts, err := r.telemetryCounts(ctx, "daily_telemetries", periodStart, periodEnd)
	if err != nil || len(counts) == 0 {
		return err
	}

	rows := make([]model.MonthlyTelemetry, len(counts))
	for i, c := range counts {
		rows[i] = model.MonthlyTelemetry{
			PeriodStart: periodStart,
			UserID:      c.UserID,
			WorkspaceID: c.WorkspaceID,
			Action:      c.Action,
			SubActionID: c.SubActionID,
			Actor:       c.Actor,
			Count:       c.Count,
		}
	}
	return r.conn(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "period_start"}, {Name: "user_id"}, {Name: "workspace_id"},
			{Name: "action"}, {Name: "sub_action_id"}, {Name: "actor"},
		},
		DoUpdates: clause.AssignmentColumns([]string{"count"}),
	}).Create(&rows).Error
}

// telemetryRollupTables are the telemetry rollups, finest first.
var telemetryRollupTables = []string{"hourly_telemetries", "daily_telemetries", "monthly_telemetries"}

// moveTelemetry gives a workspace's telemetry to another, inside tx: its
// events, and each rollup row added into the other's row for the same period
// and dimensions, since the workspace is part of the rollup's unique key.
func moveTelemetry(tx *gorm.DB, fromID, toID int64) error {
	if err := tx.Model(&model.Telemetry{}).Where("workspace_id = ?", fromID).
		Update("workspace_id", toID).Error; err != nil {
		return err
	}
	for _, table := range telemetryRollupTables {
		// The WHERE is also what lets SQLite parse ON CONFLICT after a SELECT.
		if err := tx.Exec("INSERT INTO "+table+" (period_start, user_id, workspace_id, action, sub_action_id, actor, count) "+
			"SELECT period_start, user_id, ?, action, sub_action_id, actor, count FROM "+table+" WHERE workspace_id = ? "+
			"ON CONFLICT (period_start, user_id, workspace_id, action, sub_action_id, actor) "+
			"DO UPDATE SET count = "+table+".count + excluded.count", toID, fromID).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM "+table+" WHERE workspace_id = ?", fromID).Error; err != nil {
			return err
		}
	}
	return nil
}

// ── Users ─────────────────────────────────────────────────────────────────────

func (r *repository) FindUserByEmail(ctx context.Context, email string) (model.User, error) {
	a, err := r.accounts().ByEmail(r.conn(ctx), email)
	return accounts.ToModel(a), err
}

func (r *repository) CreateUser(ctx context.Context, u model.User) (model.User, error) {
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		a := accounts.FromModel(u)
		if err := r.accounts().Create(tx, a); err != nil {
			return err
		}
		if u.ID == rootaccount.ID {
			return nil // no account an add-on could read
		}
		return runHooks(hooks.accountCreated, func(f func(*gorm.DB, addon.Account) error) error { return f(tx, a) })
	})
	if err != nil {
		return model.User{}, err
	}
	return u, nil
}

// SystemListUsers reads the accounts with these ids, in no order; an id
// with none is left out.
func (r *repository) SystemListUsers(ctx context.Context, ids []int64) ([]model.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	as, err := r.accounts().List(r.conn(ctx), ids)
	if err != nil {
		return nil, err
	}
	us := make([]model.User, len(as))
	for i, a := range as {
		us[i] = accounts.ToModel(a)
	}
	return us, nil
}

// FindUserByEmailFold is the account with email, ignoring case;
// ErrNotFound when there is none.
func (r *repository) FindUserByEmailFold(ctx context.Context, email string) (model.User, error) {
	a, err := r.accounts().ByEmailFold(r.conn(ctx), email)
	return accounts.ToModel(a), err
}

// CountUsers counts the server's accounts.
func (r *repository) CountUsers(ctx context.Context) (int64, error) {
	return r.accounts().Count(r.conn(ctx))
}

// CountAccountsWithEmails counts the addresses among emails, lowercase,
// that an account has, ignoring case.
func (r *repository) CountAccountsWithEmails(ctx context.Context, emails []string) (int64, error) {
	if len(emails) == 0 {
		return 0, nil
	}
	return r.accounts().CountEmails(r.conn(ctx), emails)
}

// UpdateUser writes an account's profile, or is ErrNotFound when the account
// is gone.
func (r *repository) UpdateUser(ctx context.Context, u model.User) (model.User, error) {
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		return r.accounts().UpdateProfile(tx, accounts.FromModel(u))
	})
	if err != nil {
		return model.User{}, err
	}
	return u, nil
}

// ── Slack Integration ─────────────────────────────────────────────────────────

// SetSlackWorkspaceChannel changes the channel of a workspace's link and
// leaves its token alone; ErrNotFound when the link is gone.
func (r *repository) SetSlackWorkspaceChannel(ctx context.Context, workspaceID int64, channelID, name string, autoCreated bool) error {
	return setSlackChannel(r.conn(ctx), workspaceID, channelID, name, autoCreated)
}

func setSlackChannel(db *gorm.DB, workspaceID int64, channelID, name string, autoCreated bool) error {
	res := db.Model(&model.SlackWorkspaceLink{}).Where("workspace_id = ?", workspaceID).
		Updates(map[string]any{"slack_channel_id": channelID, "slack_channel_name": name, "auto_created": autoCreated})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

func (r *repository) SetSlackWorkspaceTeam(ctx context.Context, workspaceID int64, token, teamID, enterpriseID string) error {
	return r.conn(ctx).Model(&model.SlackWorkspaceLink{}).Where("workspace_id = ? AND access_token = ? AND (team_id = ? OR enterprise_id IS NULL)", workspaceID, token, "").
		Updates(map[string]any{"team_id": teamID, "enterprise_id": enterpriseID}).Error
}

func (r *repository) GetSlackWorkspaceLink(ctx context.Context, workspaceID int64) (model.SlackWorkspaceLink, error) {
	return slackLinkOf(r.conn(ctx), workspaceID)
}

func slackLinkOf(db *gorm.DB, workspaceID int64) (model.SlackWorkspaceLink, error) {
	var l model.SlackWorkspaceLink
	err := db.First(&l, "workspace_id = ?", workspaceID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SlackWorkspaceLink{}, ErrNotFound
	}
	return l, err
}

// slackLinksLockKey is the Postgres advisory lock a claim holds, so that two
// accounts claiming one channel at once wait for each other. It must never
// change: instances of two releases have to agree on it.
const slackLinksLockKey int64 = 0x736c61636b6c6e // "slackln"

func (r *repository) ClaimSlackWorkspaceLink(ctx context.Context, link model.SlackWorkspaceLink) (bool, error) {
	return r.claimSlackChannel(ctx, func(tx *gorm.DB) (bool, error) {
		if taken, err := slackChannelTaken(tx, link, false); taken || err != nil {
			return false, err
		}
		if err := ownedStill(tx, link.OwnerID, link.WorkspaceID); err != nil {
			return false, err
		}
		return true, tx.Save(&link).Error
	})
}

func (r *repository) ClaimSlackWorkspaceChannel(ctx context.Context, workspaceID int64, channelID, name string, autoCreated bool) (bool, error) {
	return r.claimSlackChannel(ctx, func(tx *gorm.DB) (bool, error) {
		link, err := slackLinkOf(tx, workspaceID)
		if err != nil {
			return false, err
		}
		link.SlackChannelID = channelID
		if taken, err := slackChannelTaken(tx, link, true); taken || err != nil {
			return false, err
		}
		return true, setSlackChannel(tx, workspaceID, channelID, name, autoCreated)
	})
}

// claimSlackChannel runs claim while no other claim runs.
func (r *repository) claimSlackChannel(ctx context.Context, claim func(tx *gorm.DB) (bool, error)) (bool, error) {
	claimed := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		// On SQLite a write that changes nothing takes the one writer's lock.
		lock := tx.Model(&model.SlackWorkspaceLink{}).Where("1 = 0").UpdateColumn("team_id", "")
		if tx.Name() == "postgres" {
			lock = tx.Exec("SELECT pg_advisory_xact_lock(?)", slackLinksLockKey)
		}
		if lock.Error != nil {
			return lock.Error
		}
		var err error
		claimed, err = claim(tx)
		return err
	})
	return claimed && err == nil, err
}

func (r *repository) ReplaceSlackWorkspaceLink(ctx context.Context, link, old model.SlackWorkspaceLink) (bool, error) {
	claims := link.TeamID != old.TeamID || link.SlackChannelID != old.SlackChannelID
	return r.claimSlackChannel(ctx, func(tx *gorm.DB) (bool, error) {
		if claims {
			if taken, err := slackChannelTaken(tx, link, false); taken || err != nil {
				return false, err
			}
		}
		res := tx.Model(&model.SlackWorkspaceLink{}).
			Where("workspace_id = ? AND access_token = ? AND slack_channel_id = ?", old.WorkspaceID, old.AccessToken, old.SlackChannelID).
			Updates(map[string]any{
				"access_token": link.AccessToken, "token_nonce": link.TokenNonce, "team_id": link.TeamID,
				"enterprise_id": link.EnterpriseID, "bot_user_id": link.BotUserID, "slack_channel_id": link.SlackChannelID,
				"slack_channel_name": link.SlackChannelName, "auto_created": link.AutoCreated,
			})
		if res.Error == nil && res.RowsAffected == 0 {
			return false, ErrNotFound
		}
		return true, res.Error
	})
}

// slackChannelTaken reports whether another account has link's channel; with
// unknown, also when an organisation not known is all that leaves it open.
func slackChannelTaken(tx *gorm.DB, link model.SlackWorkspaceLink, unknown bool) (bool, error) {
	org := ""
	if link.EnterpriseID != nil {
		org = *link.EnterpriseID
	}
	var others int64
	taken := slackLinksOn(tx, link.SlackChannelID).
		Where("workspaces.user_id <> (SELECT user_id FROM workspaces WHERE id = ?)", link.WorkspaceID)
	if link.TeamID != "" {
		// An organisation-wide install has its organisation's id for a team.
		taken = taken.Where("slack_workspace_links.team_id IN ? OR slack_workspace_links.enterprise_id = ? OR (? AND slack_workspace_links.enterprise_id IS NULL) OR (? AND slack_workspace_links.team_id = slack_workspace_links.enterprise_id)",
			[]string{link.TeamID, org, ""}, link.TeamID, unknown && link.TeamID == org, unknown && link.EnterpriseID == nil)
	}
	err := taken.Count(&others).Error
	return others > 0, err
}

func (r *repository) ListSlackWorkspaceLinksByChannel(ctx context.Context, channelID string) ([]model.SlackChannelLink, error) {
	db := r.conn(ctx)
	return channelLinks(db, slackLinksOn(db, channelID))
}

func (r *repository) ListSlackWorkspaceLinks(ctx context.Context) ([]model.SlackChannelLink, error) {
	db := r.conn(ctx)
	return channelLinks(db, slackLinksThere(db))
}

// channelLinks reads the links query selects, each with its workspace's
// account and archiving.
func channelLinks(db, query *gorm.DB) ([]model.SlackChannelLink, error) {
	var links []model.SlackChannelLink
	var selected []string
	for _, c := range columnsOf(db, &model.SlackWorkspaceLink{}) {
		selected = append(selected, "slack_workspace_links."+c)
	}
	err := query.Select(append(selected, "workspaces.user_id", "workspaces.archived_at")).Order("slack_workspace_links.workspace_id").Find(&links).Error
	return links, err
}

// noWorkspace holds for a link whose workspace is gone.
const noWorkspace = "NOT EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = slack_workspace_links.workspace_id)"

func (r *repository) ListSlackWorkspaceLinksWithoutWorkspace(ctx context.Context, after int64, limit int) ([]model.SlackWorkspaceLink, error) {
	var links []model.SlackWorkspaceLink
	err := r.conn(ctx).Where("workspace_id > ?", after).Where(noWorkspace).Order("workspace_id").Limit(limit).Find(&links).Error
	return links, err
}

func (r *repository) DeleteSlackWorkspaceLinkWithoutWorkspace(ctx context.Context, workspaceID int64) (bool, error) {
	res := r.conn(ctx).Where("workspace_id = ?", workspaceID).Where(noWorkspace).Delete(&model.SlackWorkspaceLink{})
	return res.RowsAffected > 0, res.Error
}

func (r *repository) DeleteSlackWorkspaceLinkWithToken(ctx context.Context, workspaceID int64, token string) (bool, error) {
	res := r.conn(ctx).Delete(&model.SlackWorkspaceLink{}, "workspace_id = ? AND access_token = ?", workspaceID, token)
	return res.RowsAffected > 0, res.Error
}

// slackLinksOn is the channel's links whose workspace is still there: older
// releases left a deleted workspace's link.
func slackLinksOn(db *gorm.DB, channelID string) *gorm.DB {
	return slackLinksThere(db).Where("slack_workspace_links.slack_channel_id = ?", channelID)
}

// slackLinksThere is every link whose workspace is there.
func slackLinksThere(db *gorm.DB) *gorm.DB {
	return db.Model(&model.SlackWorkspaceLink{}).
		Joins("JOIN workspaces ON workspaces.id = slack_workspace_links.workspace_id")
}

func (r *repository) DeleteSlackWorkspaceLink(ctx context.Context, workspaceID int64) error {
	return r.conn(ctx).Delete(&model.SlackWorkspaceLink{}, "workspace_id = ?", workspaceID).Error
}

func (r *repository) DeleteSlackWorkspaceLinkTo(ctx context.Context, workspaceID int64, channelID string) error {
	return r.conn(ctx).Delete(&model.SlackWorkspaceLink{}, "workspace_id = ? AND slack_channel_id = ?", workspaceID, channelID).Error
}

func (r *repository) UpsertSlackTaskThread(ctx context.Context, thread model.SlackTaskThread) error {
	return r.conn(ctx).Save(&thread).Error
}

// UpdateSlackTaskThreadWorkspaceID re-scopes the task's Slack thread (if any)
// to workspaceID. SlackTaskThread.WorkspaceID is denormalized from the task
// at creation time; inbound Slack replies are routed using this stale value
// (see HandleSlackEvent), so it must be reconciled when a task moves or a
// reply on the old thread will look up the wrong workspace's bot token and
// then 404 trying to find the task in a workspace it no longer belongs to.
func (r *repository) UpdateSlackTaskThreadWorkspaceID(ctx context.Context, taskID int64, workspaceID int64) error {
	return r.conn(ctx).Model(&model.SlackTaskThread{}).Where("task_id = ?", taskID).Update("workspace_id", workspaceID).Error
}

func (r *repository) ClaimSlackFilesNotice(ctx context.Context, taskID int64) (bool, error) {
	res := r.conn(ctx).Model(&model.SlackTaskThread{}).Where("task_id = ? AND files_notice_sent = ?", taskID, false).Update("files_notice_sent", true)
	// A row counted by a write that did not commit is nobody's claim.
	return res.RowsAffected == 1 && res.Error == nil, res.Error
}

func (r *repository) ReleaseSlackFilesNotice(ctx context.Context, taskID int64) error {
	return r.conn(ctx).Model(&model.SlackTaskThread{}).Where("task_id = ?", taskID).Update("files_notice_sent", false).Error
}

func (r *repository) GetSlackTaskThreadByTask(ctx context.Context, taskID int64) (model.SlackTaskThread, error) {
	var t model.SlackTaskThread
	err := r.conn(ctx).First(&t, "task_id = ?", taskID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SlackTaskThread{}, ErrNotFound
	}
	return t, err
}

func (r *repository) GetSlackTaskThreadByChannel(ctx context.Context, channelID, threadTS string) (model.SlackTaskThread, error) {
	var t model.SlackTaskThread
	err := r.conn(ctx).Where("slack_channel_id = ? AND thread_ts = ?", channelID, threadTS).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SlackTaskThread{}, ErrNotFound
	}
	return t, err
}

// GetGlobalTaskStats counts the user's tasks still to finish and its
// scheduled ones, what is paused among them as in the lists.
func (r *repository) GetGlobalTaskStats(ctx context.Context, userID int64) (pending, scheduled int64, err error) {
	err = r.conn(ctx).Model(&model.Task{}).
		Where("user_id = ? AND (status IN ? OR (status = ? AND COALESCE(cron_schedule, '') = ''))", userID, []string{"notstarted", "ongoing", "blocked"}, pausedStatus).
		Count(&pending).Error
	if err != nil {
		return 0, 0, err
	}

	err = r.conn(ctx).Model(&model.Task{}).
		Where("user_id = ? AND (status = ? OR (status = ? AND COALESCE(cron_schedule, '') <> ''))", userID, "cron", pausedStatus).
		Count(&scheduled).Error
	if err != nil {
		return 0, 0, err
	}
	return pending, scheduled, nil
}

func (r *repository) GetWorkspaceTaskCountsByCategory(ctx context.Context, workspaceID int64, userID int64) (map[string]int64, error) {
	byWorkspace, err := r.taskCountsByCategory(ctx, userID, workspaceID, false)
	if err != nil {
		return nil, err
	}
	if counts, ok := byWorkspace[workspaceID]; ok {
		return counts, nil
	}
	return newTaskCategoryCounts(), nil
}

// GetTaskCountsWithForks is GetWorkspaceTaskCountsByCategory over a workspace
// and its forks together.
func (r *repository) GetTaskCountsWithForks(ctx context.Context, workspaceID int64, userID int64) (map[string]int64, error) {
	byWorkspace, err := r.taskCountsByCategory(ctx, userID, workspaceID, true)
	if err != nil {
		return nil, err
	}
	total := newTaskCategoryCounts()
	for _, counts := range byWorkspace {
		for category, n := range counts {
			total[category] += n
		}
	}
	return total, nil
}

// GetTaskCountsByWorkspace is GetWorkspaceTaskCountsByCategory for every
// workspace of the user at once. A workspace with no tasks has no entry.
func (r *repository) GetTaskCountsByWorkspace(ctx context.Context, userID int64) (map[int64]map[string]int64, error) {
	return r.taskCountsByCategory(ctx, userID, 0, false)
}

func newTaskCategoryCounts() map[string]int64 {
	return map[string]int64{
		"ongoing":    0,
		"notstarted": 0,
		"scheduled":  0,
		"completed":  0,
		"pending":    0,
		"blocked":    0,
		"queued":     0,
	}
}

// taskCountsByCategory counts the user's tasks by workspace and category, in
// one workspace, with its forks if asked, or, when workspaceID is 0, in all of
// them. Categories collapse statuses the way the task feed groups them, and pending counts the
// open tasks with a card waiting for a person. Blocked (also counted in
// ongoing) and queued, the not started tasks the agent will pick up, are what
// the sidebar marks a workspace with. A paused task counts where the lists
// show it: a schedule as scheduled, another as not started, and not as queued.
func (r *repository) taskCountsByCategory(ctx context.Context, userID, workspaceID int64, withForks bool) (map[int64]map[string]int64, error) {
	scope := func() *gorm.DB {
		q := r.conn(ctx).Model(&model.Task{}).Where("user_id = ?", userID)
		if workspaceID != 0 && withForks {
			q = q.Where(inWorkspaceOrForks, workspaceID, workspaceID)
		} else if workspaceID != 0 {
			q = q.Where("workspace_id = ?", workspaceID)
		}
		return q
	}
	byWorkspace := map[int64]map[string]int64{}
	countsOf := func(id int64) map[string]int64 {
		if byWorkspace[id] == nil {
			byWorkspace[id] = newTaskCategoryCounts()
		}
		return byWorkspace[id]
	}

	type statusCount struct {
		WorkspaceID int64
		Status      string
		Assignee    string
		Scheduled   bool
		Count       int64
	}
	var results []statusCount
	if err := scope().
		Select("workspace_id, status, assignee, COALESCE(cron_schedule, '') <> '' as scheduled, count(*) as count").
		Group("workspace_id, status, assignee, COALESCE(cron_schedule, '') <> ''").
		Scan(&results).Error; err != nil {
		return nil, err
	}

	for _, res := range results {
		counts := countsOf(res.WorkspaceID)
		switch res.Status {
		case "ongoing":
			counts["ongoing"] += res.Count
		case "blocked":
			counts["ongoing"] += res.Count
			counts["blocked"] += res.Count
		case "notstarted":
			counts["notstarted"] += res.Count
			if res.Assignee == "agent" {
				counts["queued"] += res.Count
			}
		case "cron":
			counts["scheduled"] += res.Count
		case "paused":
			if res.Scheduled {
				counts["scheduled"] += res.Count
			} else {
				counts["notstarted"] += res.Count
			}
		case "completed", "rejected":
			counts["completed"] += res.Count
		}
	}

	// Pending (Action Required)
	var pending []statusCount
	if err := tasksWithPendingCard(scope().Where("status NOT IN ?", finishedStatuses), time.Now()).
		Select("workspace_id, count(*) as count").
		Group("workspace_id").
		Scan(&pending).Error; err != nil {
		return nil, err
	}
	for _, res := range pending {
		countsOf(res.WorkspaceID)["pending"] = res.Count
	}

	return byWorkspace, nil
}

// ListTaskPreviews returns up to perWorkspace tasks of every workspace of the
// user, in the order the workspace page's Active tab lists them: ongoing,
// blocked, not started in queue order, scheduled, then the most recently
// finished. Only the columns a preview shows are read, ordered by workspace
// and then by that rank.
func (r *repository) ListTaskPreviews(ctx context.Context, userID int64, perWorkspace int) ([]model.Task, error) {
	// A not-started task's place in the queue, as ListTasks sorts it.
	queueExpr := "CAST(strftime('%s', created_at) AS REAL)"
	if r.conn(ctx).Dialector.Name() == "postgres" {
		queueExpr = "EXTRACT(EPOCH FROM created_at)"
	}
	var tasks []model.Task
	err := r.conn(ctx).Raw(`SELECT tasks.id, tasks.workspace_id, tasks.title, tasks.status, tasks.assignee,
		tasks.cron_schedule, tasks.cron_due_at, tasks.created_at, tasks.updated_at
		FROM tasks JOIN (
			SELECT id, ROW_NUMBER() OVER (PARTITION BY workspace_id ORDER BY
				CASE status WHEN 'ongoing' THEN 0 WHEN 'blocked' THEN 1 WHEN 'notstarted' THEN 2 WHEN 'cron' THEN 3 WHEN 'paused' THEN 4 ELSE 5 END,
				CASE WHEN status = 'notstarted' THEN (CASE WHEN sort_order > 0 THEN sort_order ELSE `+queueExpr+` END) END ASC,
				updated_at DESC, id DESC) AS rn
			FROM tasks WHERE user_id = ?
		) ranked ON ranked.id = tasks.id
		WHERE ranked.rn <= ?
		ORDER BY tasks.workspace_id, ranked.rn`, userID, perWorkspace).
		Scan(&tasks).Error
	return tasks, err
}

// ── Push Subscriptions ──────────────────────────────────────────────────────────

func (r *repository) SavePushSubscription(ctx context.Context, sub model.PushSubscription) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ownedStill(tx, sub.UserID, sub.WorkspaceID); err != nil {
			return err
		}
		// A browser that subscribes again has its row replaced, id included.
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "workspace_id"}, {Name: "endpoint"}},
			DoUpdates: clause.AssignmentColumns([]string{"id", "user_id", "p256dh", "auth", "user_agent", "types"}),
		}).Create(&sub).Error
	})
}

func (r *repository) DeletePushSubscription(ctx context.Context, userID int64, endpoint string) error {
	return r.conn(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		Delete(&model.PushSubscription{}).Error
}

func (r *repository) DeletePushSubscriptionByWorkspace(ctx context.Context, userID int64, workspaceID int64, endpoint string) error {
	return r.conn(ctx).
		Where("user_id = ? AND workspace_id = ? AND endpoint = ?", userID, workspaceID, endpoint).
		Delete(&model.PushSubscription{}).Error
}

func (r *repository) GetPushSubscriptionForWorkspace(ctx context.Context, userID int64, workspaceID int64, endpoint string) (bool, error) {
	var count int64
	err := r.conn(ctx).Model(&model.PushSubscription{}).
		Where("user_id = ? AND workspace_id = ? AND endpoint = ?", userID, workspaceID, endpoint).
		Count(&count).Error
	return count > 0, err
}

func (r *repository) ListPushSubscriptionsByUserAndWorkspace(ctx context.Context, userID int64, workspaceID int64) ([]model.PushSubscription, error) {
	var subs []model.PushSubscription
	err := r.conn(ctx).Where("user_id = ? AND workspace_id = ?", userID, workspaceID).Find(&subs).Error
	return subs, err
}

// ── Events ─────────────────────────────────────────────────────────────────────

// ── Memories ──────────────────────────────────────────────────────────────────

func (r *repository) GetMemory(ctx context.Context, userID, workspaceID int64, name string) (model.Memory, error) {
	return getMemory(r.conn(ctx), userID, workspaceID, name)
}

// getMemory is GetMemory through db, which may be a transaction.
func getMemory(db *gorm.DB, userID, workspaceID int64, name string) (model.Memory, error) {
	var m model.Memory
	err := db.
		Where("user_id = ? AND workspace_id = ? AND name = ?", userID, workspaceID, name).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Memory{}, ErrNotFound
	}
	return m, err
}

// ErrWorkspaceGone refuses a memory for a workspace that is not there. It is
// not ErrNotFound, which tells an agent to create the memory again.
const ErrWorkspaceGone err = "this workspace no longer exists"

// SaveMemory writes a memory only if it is still at m.Version, the version its
// writer read, and moves it to the next; a Version of 0 creates it at 1. Two
// agents sharing a workspace otherwise overwrite each other's learnings: a
// memory another writer got to first, or created first, is ErrVersionConflict,
// and one deleted since it was read is ErrNotFound. An agent may outlive its
// workspace: what it saves then is ErrWorkspaceGone.
//
// The caller supplies a fresh ID for the create case. An update keeps the ID
// the row already had, so a memory's identity survives being rewritten.
func (r *repository) SaveMemory(ctx context.Context, m model.Memory) (model.Memory, error) {
	if len(m.Content) > model.MaxMemoryContentBytes {
		return model.Memory{}, fmt.Errorf("%w: %d bytes; the limit is %d", ErrMemoryTooLarge, len(m.Content), model.MaxMemoryContentBytes)
	}
	var saved model.Memory
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := touchWorkspace(tx, m.WorkspaceID, m.UserID); err != nil {
			return err
		}
		var err error
		saved, err = saveMemory(tx, m)
		return err
	})
	if err != nil {
		return model.Memory{}, err
	}
	return saved, nil
}

// touchWorkspace holds a workspace until tx ends, changing nothing of it, or
// is ErrWorkspaceGone. It writes the row rather than locking it: the clearing
// of an account reads one moment, and only a write makes it start again and
// find what tx adds.
func touchWorkspace(tx *gorm.DB, id, userID int64) error {
	res := owned(id, userID)(tx.Model(&model.Workspace{})).UpdateColumn("user_id", userID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWorkspaceGone
	}
	return nil
}

// saveMemory is SaveMemory inside tx, which holds the workspace.
func saveMemory(tx *gorm.DB, m model.Memory) (model.Memory, error) {
	if m.Version == 0 {
		m.Version = 1
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&m)
		if res.Error != nil {
			return model.Memory{}, res.Error
		}
		if res.RowsAffected == 0 {
			return model.Memory{}, ErrVersionConflict
		}
		return m, nil
	}
	res := tx.Model(&model.Memory{}).
		Where("user_id = ? AND workspace_id = ? AND name = ? AND version = ?", m.UserID, m.WorkspaceID, m.Name, m.Version).
		Updates(map[string]any{
			"content":    m.Content,
			"updated_at": m.UpdatedAt,
			"version":    gorm.Expr("version + 1"),
		})
	if res.Error != nil {
		return model.Memory{}, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := getMemory(tx, m.UserID, m.WorkspaceID, m.Name); err != nil {
			return model.Memory{}, err
		}
		return model.Memory{}, ErrVersionConflict
	}
	// Read back: the row keeps the ID and creation time it already had.
	return getMemory(tx, m.UserID, m.WorkspaceID, m.Name)
}

// ListMemoriesByWorkspace returns every memory in a workspace, ordered by name.
//
// Content comes back with them: the rows are capped at 128 KiB and a workspace
// holds a handful, so a second query per memory would cost more than it saves.
// Callers that only need the index — the settings list — drop it themselves.
func (r *repository) ListMemoriesByWorkspace(ctx context.Context, userID, workspaceID int64) ([]model.Memory, error) {
	var memories []model.Memory
	err := r.conn(ctx).
		Where("user_id = ? AND workspace_id = ?", userID, workspaceID).
		Order("name asc").
		Find(&memories).Error
	return memories, err
}

// DeleteMemory removes one named memory. Deleting a name nobody wrote under
// is reported as ErrNotFound rather than silently succeeding, so a caller can
// tell "removed" apart from "was never there" the same way GetMemory does.
func (r *repository) DeleteMemory(ctx context.Context, userID, workspaceID int64, name string) error {
	res := r.conn(ctx).
		Where("user_id = ? AND workspace_id = ? AND name = ?", userID, workspaceID, name).
		Delete(&model.Memory{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// SystemDeleteOrphanedMemories takes a memory whose workspace has no row for a
// deleted workspace's: an id is never given again. One under an id that was
// reset stays: an agent may have saved it there just after the reset, and its
// workspace may still be there under the new id. A row another server is
// deleting is left to it, so of several at once none waits for another.
func (r *repository) SystemDeleteOrphanedMemories(ctx context.Context, limit int) ([]model.Memory, error) {
	var orphans []model.Memory
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Name() != "postgres" {
			// SQLite locks no row; see heldMessage.
			if err := tx.Model(&model.Memory{}).Where("1 = 0").UpdateColumn("content", "").Error; err != nil {
				return err
			}
		}
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Select("id", "user_id", "workspace_id", "name").
			Where("NOT EXISTS (SELECT 1 FROM workspaces w WHERE w.id = memories.workspace_id)").
			Where("NOT EXISTS (SELECT 1 FROM workspace_id_resets i WHERE i.old_id = memories.workspace_id)").
			Order("id").Limit(limit).Find(&orphans).Error
		if err != nil || len(orphans) == 0 {
			return err
		}
		ids := make([]int64, len(orphans))
		for i, m := range orphans {
			ids[i] = m.ID
		}
		return tx.Where("id IN ?", ids).Delete(&model.Memory{}).Error
	})
	if err != nil {
		return nil, err
	}
	return orphans, nil
}

func (r *repository) CreateEvent(ctx context.Context, e model.Event) (model.Event, error) {
	err := r.create(ctx, &e, func() addon.Object { return addon.Object{Type: addon.ObjectEvent, ID: e.ID, UserID: e.UserID} })
	if err != nil {
		return model.Event{}, err
	}
	return e, nil
}

func (r *repository) GetEvent(ctx context.Context, id int64, userID int64) (model.Event, error) {
	var e model.Event
	err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Event{}, ErrNotFound
	}
	return e, err
}

func (r *repository) GetEventByName(ctx context.Context, name string, userID int64) (model.Event, error) {
	var e model.Event
	err := r.conn(ctx).Where("name = ? AND user_id = ?", name, userID).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Event{}, ErrNotFound
	}
	return e, err
}

func (r *repository) ListEventsByUser(ctx context.Context, userID int64) ([]model.Event, error) {
	var events []model.Event
	err := r.conn(ctx).Where("user_id = ?", userID).Order("created_at desc").Find(&events).Error
	return events, err
}

func (r *repository) UpdateEvent(ctx context.Context, id int64, userID int64, payloadGuidelines string) (model.Event, error) {
	return updateRow(r.conn(ctx), model.Event{PayloadGuidelines: payloadGuidelines}, owned(id, userID), eventColumns, []string{"PayloadGuidelines"})
}

func (r *repository) DeleteEvent(ctx context.Context, id int64, userID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&model.Event{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}

		if err := tx.Where("event_id = ? AND user_id = ?", id, userID).Delete(&model.EventTrigger{}).Error; err != nil {
			return err
		}

		if err := tx.Model(&model.EventTrigger{}).
			Where("emit_event_id = ? AND user_id = ?", id, userID).
			Update("emit_event_id", 0).Error; err != nil {
			return err
		}

		// Workflow steps need the same cleanup as triggers. A step whose source
		// event no longer exists can never fire, and one still naming the
		// deleted event as its emit target would arm a task to publish
		// something gone — both would sit invisibly in a workflow that looks
		// intact.
		if err := tx.Where("event_id = ? AND user_id = ?", id, userID).Delete(&model.WorkflowStep{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.WorkflowStep{}).
			Where("emit_event_id = ? AND user_id = ?", id, userID).
			Update("emit_event_id", 0).Error; err != nil {
			return err
		}

		// A workflow that started on this event has no entry point left.
		// Clearing it surfaces the "Pick a start event" prompt instead of
		// rendering an empty canvas with no explanation.
		return tx.Model(&model.Workflow{}).
			Where("start_event_id = ? AND user_id = ?", id, userID).
			Update("start_event_id", 0).Error
	})
}

func (r *repository) SystemDeleteOrphanedEventRouting(ctx context.Context) (int64, error) {
	var deleted int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		workspaceIDs := tx.Model(&model.Workspace{}).Select("id").Where("archived_at IS NULL")
		// A trigger into an add-on's target names no workspace: the add-on
		// deletes it with its target.
		for _, m := range []any{&model.EventTrigger{}, &model.WorkflowStep{}} {
			q := tx.Where("workspace_id NOT IN (?)", workspaceIDs)
			if _, ok := m.(*model.EventTrigger); ok {
				q = q.Where("target_kind = ''")
			}
			res := q.Delete(m)
			if res.Error != nil {
				return res.Error
			}
			deleted += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// ── EventTriggers ──────────────────────────────────────────────────────────────

func (r *repository) CreateEventTrigger(ctx context.Context, t model.EventTrigger) (model.EventTrigger, error) {
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		by, err := peopleBehind(tx, t.UserID)
		if err != nil {
			return err
		}
		t.CreatedBy, t.MadeForUserID, t.ChangedForUserID = madeBy(ctx), by.created, by.changed
		if by.gone {
			t.Status = pausedStatus
		}
		return tx.Create(&t).Error
	})
	if err != nil {
		return model.EventTrigger{}, err
	}
	return t, nil
}

func (r *repository) GetEventTrigger(ctx context.Context, id int64, userID int64) (model.EventTrigger, error) {
	var t model.EventTrigger
	err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.EventTrigger{}, ErrNotFound
	}
	return t, err
}

func (r *repository) ListEventTriggersByEvent(ctx context.Context, eventID int64, userID int64) ([]model.EventTrigger, error) {
	var triggers []model.EventTrigger
	err := r.conn(ctx).Where("event_id = ? AND user_id = ?", eventID, userID).Order("created_at desc").Find(&triggers).Error
	return triggers, err
}

// ListAllowAllCommandsEventIDs returns which of eventIDs have a trigger of
// the account's that runs every command without asking, in one query.
func (r *repository) ListAllowAllCommandsEventIDs(ctx context.Context, userID int64, eventIDs []int64) ([]int64, error) {
	ids := []int64{}
	if len(eventIDs) == 0 {
		return ids, nil
	}
	err := r.conn(ctx).Model(&model.EventTrigger{}).
		Where("user_id = ? AND event_id IN ? AND allow_all_commands = ?", userID, eventIDs, true).
		Distinct().Pluck("event_id", &ids).Error
	return ids, err
}

// ListEventTriggerEventIDsByUser returns the event of each of an account's
// triggers, one id a trigger, so a list of events can say how many each has.
func (r *repository) ListEventTriggerEventIDsByUser(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := r.conn(ctx).Model(&model.EventTrigger{}).Where("user_id = ?", userID).Pluck("event_id", &ids).Error
	return ids, err
}

func (r *repository) SystemListEventTriggersByEventID(ctx context.Context, eventID int64) ([]model.EventTrigger, error) {
	var triggers []model.EventTrigger
	err := r.conn(ctx).Where("event_id = ? AND status <> ?", eventID, pausedStatus).Find(&triggers).Error
	return triggers, err
}

// UpdateEventTrigger writes the fields of t it names over the trigger that is
// still there, and returns it as it now stands. A write that moves it, from
// where it is now and not where the caller read it, names how it runs too: it
// takes no allow-all along that was turned on for another place.
func (r *repository) UpdateEventTrigger(ctx context.Context, id int64, userID int64, t model.EventTrigger, columns ...string) (model.EventTrigger, error) {
	var out model.EventTrigger
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		by, err := peopleBehind(tx, userID)
		if err != nil {
			return err
		}
		var now model.EventTrigger
		err = owned(id, userID)(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&now).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if slices.Contains(columns, "WorkspaceID") &&
			(now.WorkspaceID != t.WorkspaceID || now.TargetKind != t.TargetKind || now.TargetID != t.TargetID) {
			columns = append(slices.Clone(columns), "Assignee", "CronSchedule", "AllowAllCommands")
		}
		if by.changed != 0 {
			is := people{created: now.MadeForUserID, changed: by.changed}
			// A paused one is taken over as it is started again.
			if now.Status != pausedStatus {
				if is, err = inherit(tx, userID, is, by); err != nil {
					return err
				}
			}
			t.MadeForUserID, t.ChangedForUserID = is.created, is.changed
			columns = append(slices.Clone(columns), "MadeForUserID", "ChangedForUserID")
			if by.gone {
				t.Status, columns = pausedStatus, append(columns, "Status")
			}
		}
		out, err = updateRowIn(tx, t, owned(id, userID), eventTriggerColumns, columns)
		return err
	})
	if err != nil {
		return model.EventTrigger{}, err
	}
	return out, nil
}

func (r *repository) DeleteEventTrigger(ctx context.Context, id int64, userID int64) error {
	res := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&model.EventTrigger{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repository) ListTasksByTriggerID(ctx context.Context, triggerID int64, userID int64) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Where("trigger_id = ? AND user_id = ?", triggerID, userID).Order("created_at desc").Find(&tasks).Error
	return tasks, err
}

// ── Workflows ──────────────────────────────────────────────────────────────────

func (r *repository) CreateWorkflow(ctx context.Context, w model.Workflow) (model.Workflow, error) {
	err := r.create(ctx, &w, func() addon.Object { return addon.Object{Type: addon.ObjectWorkflow, ID: w.ID, UserID: w.UserID} })
	if err != nil {
		return model.Workflow{}, err
	}
	return w, nil
}

func (r *repository) GetWorkflow(ctx context.Context, id int64, userID int64) (model.Workflow, error) {
	var w model.Workflow
	err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Workflow{}, ErrNotFound
	}
	return w, err
}

func (r *repository) ListWorkflowsByUser(ctx context.Context, userID int64) ([]model.Workflow, error) {
	var workflows []model.Workflow
	err := r.conn(ctx).Where("user_id = ?", userID).Order("created_at desc").Find(&workflows).Error
	return workflows, err
}

// UpdateWorkflow writes the fields of w it names over the workflow that is
// still there, and returns it as it now stands.
func (r *repository) UpdateWorkflow(ctx context.Context, w model.Workflow, columns ...string) (model.Workflow, error) {
	return updateRow(r.conn(ctx), w, owned(w.ID, w.UserID), workflowColumns, columns)
}

// DeleteWorkflow removes a workflow and its steps together. Tasks already
// spawned by past runs keep their workflow_id: they are historical records, and
// blanking them would lose the only trace of why they exist.
func (r *repository) DeleteWorkflow(ctx context.Context, id int64, userID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&model.Workflow{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return tx.Where("workflow_id = ? AND user_id = ?", id, userID).Delete(&model.WorkflowStep{}).Error
	})
}

// ── WorkflowSteps ──────────────────────────────────────────────────────────────

// holdWorkflow reads a workflow for tx, and keeps it from being written until
// tx ends. Its steps are written only while it is held, so what a text save
// compares with is what it replaces. ErrNotFound when the user has none such.
func holdWorkflow(tx *gorm.DB, id, userID int64) (model.Workflow, error) {
	var w model.Workflow
	err := owned(id, userID)(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return w, ErrNotFound
	}
	return w, err
}

// CreateWorkflowStep adds s to its workflow. check is given the workflow's
// steps as stored, with the workflow held meanwhile, and may refuse.
func (r *repository) CreateWorkflowStep(ctx context.Context, s model.WorkflowStep, check func(steps []model.WorkflowStep) error) (model.WorkflowStep, error) {
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		by, err := peopleBehind(tx, s.UserID)
		if err != nil {
			return err
		}
		if _, err := holdWorkflow(tx, s.WorkflowID, s.UserID); err != nil {
			return err
		}
		var steps []model.WorkflowStep
		if err := tx.Where("workflow_id = ? AND user_id = ?", s.WorkflowID, s.UserID).Find(&steps).Error; err != nil {
			return err
		}
		if err := check(steps); err != nil {
			return err
		}
		s.CreatedBy, s.MadeForUserID, s.ChangedForUserID = madeBy(ctx), by.created, by.changed
		if by.gone {
			s.Status = pausedStatus
		}
		return tx.Create(&s).Error
	})
	if err != nil {
		return model.WorkflowStep{}, err
	}
	return s, nil
}

// UpdateWorkflowStep writes fields of s over the step that is still there, and
// returns it as it now stands. columnsOver is given the step and the
// workflow's others as stored, held meanwhile, and names the fields to write,
// or refuses.
func (r *repository) UpdateWorkflowStep(ctx context.Context, s model.WorkflowStep, columnsOver func(now model.WorkflowStep, others []model.WorkflowStep) ([]string, error)) (model.WorkflowStep, error) {
	var out model.WorkflowStep
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		by, err := peopleBehind(tx, s.UserID)
		if err != nil {
			return err
		}
		if _, err := holdWorkflow(tx, s.WorkflowID, s.UserID); err != nil {
			return err
		}
		var others []model.WorkflowStep
		// Held too: a step is deleted without holding the workflow.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workflow_id = ? AND user_id = ?", s.WorkflowID, s.UserID).Find(&others).Error; err != nil {
			return err
		}
		at := slices.IndexFunc(others, func(o model.WorkflowStep) bool { return o.ID == s.ID })
		if at < 0 {
			return ErrNotFound
		}
		now := others[at]
		columns, err := columnsOver(now, slices.Delete(others, at, at+1))
		if err != nil {
			return err
		}
		if by.changed != 0 {
			is := people{created: now.MadeForUserID, changed: by.changed}
			// A paused one is taken over as it is started again.
			if now.Status != pausedStatus {
				if is, err = inherit(tx, s.UserID, is, by); err != nil {
					return err
				}
			}
			s.MadeForUserID, s.ChangedForUserID = is.created, is.changed
			columns = append(slices.Clone(columns), "MadeForUserID", "ChangedForUserID")
			if by.gone {
				s.Status, columns = pausedStatus, append(columns, "Status")
			}
		}
		out, err = updateRowIn(tx, s, owned(s.ID, s.UserID), workflowStepColumns, columns)
		return err
	})
	if err != nil {
		return model.WorkflowStep{}, err
	}
	return out, nil
}

func (r *repository) ListWorkflowStepsByWorkflow(ctx context.Context, workflowID int64, userID int64) ([]model.WorkflowStep, error) {
	var steps []model.WorkflowStep
	err := r.conn(ctx).Where("workflow_id = ? AND user_id = ?", workflowID, userID).Order("created_at asc").Find(&steps).Error
	return steps, err
}

// ListWorkflowStepLinksByUser returns every step of an account's workflows,
// reading only what links it: its workflow, its events and its workspace.
func (r *repository) ListWorkflowStepLinksByUser(ctx context.Context, userID int64) ([]model.WorkflowStep, error) {
	var steps []model.WorkflowStep
	err := r.conn(ctx).Select("id", "workflow_id", "event_id", "emit_event_id", "workspace_id").
		Where("user_id = ?", userID).Order("id asc").Find(&steps).Error
	return steps, err
}

func (r *repository) DeleteWorkflowStep(ctx context.Context, id int64, userID int64) error {
	res := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&model.WorkflowStep{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repository) SystemListWorkflowStepsByEvent(ctx context.Context, workflowID int64, eventID int64) ([]model.WorkflowStep, error) {
	var steps []model.WorkflowStep
	err := r.conn(ctx).Where("workflow_id = ? AND event_id = ? AND status <> ?", workflowID, eventID, pausedStatus).Find(&steps).Error
	return steps, err
}

func (r *repository) ListTasksByWorkflowID(ctx context.Context, workflowID int64, userID int64) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Where("workflow_id = ? AND user_id = ?", workflowID, userID).Order("created_at desc").Find(&tasks).Error
	return tasks, err
}

// nameSteps says whose work each of steps is, which replace were, and whether
// it is paused, and answers which of them are as one of were was. Those are left
// as they were. The others are by's, unless the pause of one of were passes to
// them, or a save of the text would start what waits. The text carries no words,
// so what a step is goes by its event, workspace and next event first.
func nameSteps(steps, were []model.WorkflowStep, by people, createdBy string) (kept []bool) {
	left := slices.Clone(were)
	kept, done := make([]bool, len(steps)), make([]bool, len(steps))
	take := func(like func(model.WorkflowStep) bool) (model.WorkflowStep, bool) {
		at := slices.IndexFunc(left, like)
		if at < 0 {
			return model.WorkflowStep{}, false
		}
		old := left[at]
		left = slices.Delete(left, at, at+1)
		return old, true
	}
	paused := func(i int, old model.WorkflowStep) {
		s := &steps[i]
		s.CreatedBy, s.MadeForUserID, s.Status = old.CreatedBy, old.MadeForUserID, old.Status
		s.ChangedForUserID, done[i] = cmp.Or(by.changed, old.ChangedForUserID), true
	}
	sameRoute := func(a, b model.WorkflowStep) bool {
		return a.EventID == b.EventID && a.WorkspaceID == b.WorkspaceID && a.EmitEventID == b.EmitEventID
	}
	// The unchanged ones first, so that an edited one takes none of their places.
	for i := range steps {
		s := &steps[i]
		s.CreatedBy, s.MadeForUserID, s.ChangedForUserID = createdBy, by.created, by.changed
		old, ok := take(func(o model.WorkflowStep) bool {
			return sameRoute(o, *s) && o.Title == s.Title && o.Body == s.Body && o.Assignee == s.Assignee && o.AllowAllCommands == s.AllowAllCommands
		})
		if ok {
			s.CreatedBy, s.MadeForUserID, s.ChangedForUserID, s.Status = old.CreatedBy, old.MadeForUserID, old.ChangedForUserID, old.Status
			kept[i], done[i] = true, true
		}
	}
	// Then those with other words: a running one runs, a paused one waits.
	for i := range steps {
		if done[i] {
			continue
		}
		if old, ok := take(func(o model.WorkflowStep) bool { return sameRoute(o, steps[i]) }); ok {
			done[i] = true
			if old.Status == pausedStatus {
				paused(i, old)
			}
		}
	}
	// A new one beside a paused one, on its event in its workspace, waits too.
	for i := range steps {
		if done[i] {
			continue
		}
		beside := func(o model.WorkflowStep) bool {
			return o.Status == pausedStatus && o.EventID == steps[i].EventID && o.WorkspaceID == steps[i].WorkspaceID
		}
		if old, ok := take(beside); ok {
			paused(i, old)
		} else if at := slices.IndexFunc(were, beside); at >= 0 {
			paused(i, were[at])
		}
	}
	// A paused one that is gone was moved: a new one on its event or in its
	// workspace takes its pause, once.
	for i := range steps {
		if done[i] {
			continue
		}
		old, ok := take(func(o model.WorkflowStep) bool {
			return o.Status == pausedStatus && (o.EventID == steps[i].EventID || o.WorkspaceID == steps[i].WorkspaceID)
		})
		if ok {
			paused(i, old)
		}
	}
	return kept
}

// holdPeopleOfSteps keeps those a workflow's steps name from leaving until tx
// ends.
func holdPeopleOfSteps(tx *gorm.DB, workflowID, accountID int64) error {
	var steps []model.WorkflowStep
	if err := tx.Where("workflow_id = ? AND user_id = ?", workflowID, accountID).Find(&steps).Error; err != nil {
		return err
	}
	for _, s := range steps {
		if _, err := withLeft(tx, accountID, people{created: s.MadeForUserID, changed: s.ChangedForUserID}); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceWorkflow swaps a workflow's name, start event and whole edge set in
// one transaction. check, when given, sees the workflow and its steps as they
// stand, held until the write, and refuses it with an error.
//
// Text mode edits the graph as a document, so the save is a replace rather than
// a diff. Doing it transactionally matters: a partial apply would leave a
// half-rewired graph live, and the consumer reads these rows the moment an
// event fires.
func (r *repository) ReplaceWorkflow(ctx context.Context, w model.Workflow, steps []model.WorkflowStep, check func(model.Workflow, []model.WorkflowStep) error) (model.Workflow, error) {
	var out model.Workflow
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		// The people are held before any step is, as PauseTasksOf holds the
		// person first: it would miss the steps this writes anew.
		by, err := peopleBehind(tx, w.UserID)
		if err != nil {
			return err
		}
		if err := holdPeopleOfSteps(tx, w.ID, w.UserID); err != nil {
			return err
		}
		// A workflow deleted meanwhile must not get its steps back.
		now, err := holdWorkflow(tx, w.ID, w.UserID)
		if err != nil {
			return err
		}
		// Again for a step made meanwhile: with the workflow held, no more can be.
		if err := holdPeopleOfSteps(tx, w.ID, w.UserID); err != nil {
			return err
		}
		ofIt := func(db *gorm.DB) *gorm.DB { return db.Where("workflow_id = ? AND user_id = ?", w.ID, w.UserID) }
		var was []model.WorkflowStep
		// Held too: a step is deleted without holding the workflow.
		if err := ofIt(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Find(&was).Error; err != nil {
			return err
		}
		if check != nil {
			if err := check(now, was); err != nil {
				return err
			}
		}
		kept := nameSteps(steps, was, by, madeBy(ctx))
		for i := range steps {
			s := &steps[i]
			if s.Status == pausedStatus {
				continue
			}
			is, err := inherit(tx, w.UserID, people{created: s.MadeForUserID, changed: s.ChangedForUserID}, by)
			if err != nil {
				return err
			}
			s.MadeForUserID, s.ChangedForUserID = is.created, is.changed
			// Saved by somebody gone: what it adds or changes waits.
			if by.gone && !kept[i] {
				s.Status = pausedStatus
			}
		}
		if err := ofIt(tx).Delete(&model.WorkflowStep{}).Error; err != nil {
			return err
		}
		if len(steps) > 0 {
			if err := tx.Create(&steps).Error; err != nil {
				return err
			}
		}
		out, err = updateRowIn(tx, w, owned(w.ID, w.UserID), workflowColumns, []string{"Name", "StartEventID"})
		return err
	})
	if err != nil {
		return model.Workflow{}, err
	}
	return out, nil
}
