// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
)

// AccountImportMaxProblems is how many problems a refused import names; the
// rest are counted in one more line.
const AccountImportMaxProblems = 50

// AccountImportMaxTriggers is how many triggers that make tasks an import
// brings in: whoever approves it is shown every one.
const AccountImportMaxTriggers = 1000

// AccountImportMaxSteps is the same of the workflow steps that make tasks.
const AccountImportMaxSteps = 1000

// AccountImportMaxSchedules is the same of the scheduled tasks that run again.
const AccountImportMaxSchedules = 1000

// AccountImportMaxCompleted is the same of the tasks here already that a later
// file has start something when they are done.
const AccountImportMaxCompleted = 1000

// AccountImportMaxCompletedText is AccountImportMaxShownText for those tasks:
// text of their own, so that none of them costs new work its place.
const AccountImportMaxCompletedText = 1 << 20

// AccountImportMaxShownText is how much text, in bytes as JSON, those triggers,
// steps and scheduled tasks have together: whoever approves can open each, and a
// check's answer holds them all.
const AccountImportMaxShownText = 2 << 20

// AccountImportMaxNames is how much the names of the texts for agents take, in
// bytes as JSON, whose texts are read one by one past the limit below.
const AccountImportMaxNames = 8 << 20

// ShownSize is how much of AccountImportMaxShownText text takes: past it
// already when it is too long to encode.
func ShownSize(text string) int {
	if len(text) > AccountImportMaxShownText {
		return len(text)
	}
	b, _ := json.Marshal(text) // a string cannot fail
	return len(b)
}

const (
	// DefaultAccountImportMaxMB is the AccountImportMaxMB a server starts with,
	// and MostAccountImportMaxMB the most it may be set to.
	DefaultAccountImportMaxMB = 16
	MostAccountImportMaxMB    = 256
	// accountImportUnpacks is how many times its upload's limit a file may
	// unpack to, up to accountImportUnpacksMB, as short messages pack five
	// times; and accountImportUnpacksLarge past it, which costs less memory.
	accountImportUnpacks      = 8
	accountImportUnpacksMB    = 128
	accountImportUnpacksLarge = 4
	// AccountImportMaxMessages is how many messages a file may hold, and
	// AccountImportMaxRecords how many of everything else: each costs the
	// server memory beside its text, a message a tenth of a task.
	AccountImportMaxMessages = 500_000
	AccountImportMaxRecords  = 100_000
	// AccountImportMaxLinks is how many links between tasks, and of docs to
	// tasks, an import reads: more are left out, and refuse no file.
	AccountImportMaxLinks = 200_000
	// DefaultAccountImportMaxFiles is how many files of tasks, messages and
	// Pano docs an import has fetched, and MostAccountImportMaxFiles the most
	// it may be set to: their links are held in memory.
	DefaultAccountImportMaxFiles = 20_000
	// AccountImportMaxListedFiles is how many files an import reads of a file's
	// lists: more than it fetches, as many may be here already.
	AccountImportMaxListedFiles = 200_000
	MostAccountImportMaxFiles   = 100_000
	// DefaultAccountImportFilesMaxMB is how much of them an account gets a day.
	DefaultAccountImportFilesMaxMB = 1024
	// AccountImportMaxFileHosts is how many hosts an answer names.
	AccountImportMaxFileHosts = 20
	// AccountImportMaxFileNames is how many files that did not come it names of
	// each host and reason.
	AccountImportMaxFileNames = 50
	// AccountImportMaxSkillFiles is how many files of skills an import
	// stores: past it, a skill is left out. Each may be a request to a bucket.
	AccountImportMaxSkillFiles = 10_000
	// AccountImportMaxRecordBytes is about how much JSON one record may be, a
	// task's messages counted one by one: it is held whole to be read.
	AccountImportMaxRecordBytes = 16 << 20
	// AccountImportMaxSectionBytes is how much JSON an add-on's section may
	// be: a larger one is left out, and the rest of the file comes in.
	AccountImportMaxSectionBytes = 64 << 20
)

// AttachmentMaxBytes is the most an attachment that comes in from another server
// may be, as a request that uploads one may be no larger.
const AttachmentMaxBytes = 4 << 20

// AccountImportMaxMB is account.importMaxMb: the most an upload may be, gzipped
// as it comes. An import's memory follows it.
var AccountImportMaxMB = DefaultAccountImportMaxMB

// account.importFileHosts, .importMaxFiles and .importFilesMaxMb: the hosts the
// files are fetched from, none being fetched without one, how many an import
// has at most, and how many MB of them an account gets in 24 hours.
var (
	AccountImportFileHosts  []string
	AccountImportMaxFiles   = DefaultAccountImportMaxFiles
	AccountImportFilesMaxMB = DefaultAccountImportFilesMaxMB
)

// AccountImportMaxUpload is AccountImportMaxMB in bytes.
func AccountImportMaxUpload() int { return AccountImportMaxMB << 20 }

// AccountImportMaxUnpacked is the most an upload may unpack to.
func AccountImportMaxUnpacked() int { return accountImportUnpacked(AccountImportMaxMB) << 20 }

// accountImportUnpacked is how many MB a file may unpack to at a limit of mb.
func accountImportUnpacked(mb int) int {
	return max(min(accountImportUnpacks*mb, accountImportUnpacksMB), accountImportUnpacksLarge*mb)
}

// AccountImportNeeds is the AccountImportMaxMB that takes a file of size bytes
// which unpacks to unpacked.
func AccountImportNeeds(size, unpacked int) int {
	times := accountImportUnpacks
	if unpacked > accountImportUnpacksMB<<20 {
		times = accountImportUnpacksLarge
	}
	return (max(size, (unpacked+times-1)/times) + 1<<20 - 1) >> 20
}

// AccountImportTooLarge says what a file of an export needs of the server it is
// to be imported on, which is most likely one with the default limit; "" for
// nothing.
func AccountImportTooLarge(size, unpacked int) string {
	switch needs := AccountImportNeeds(size, unpacked); {
	case needs <= DefaultAccountImportMaxMB:
		return ""
	case needs > MostAccountImportMaxMB:
		return "This file cannot be imported: it is larger than any server takes"
	default:
		is := fmt.Sprintf("is larger than %d MB", DefaultAccountImportMaxMB)
		if size <= DefaultAccountImportMaxMB<<20 {
			is = fmt.Sprintf("unpacks to more than %d MB", accountImportUnpacked(DefaultAccountImportMaxMB))
		}
		return fmt.Sprintf("This file %s, which is as much as a server takes unless its admin has raised it: ask the admin of the new server to set AGENTRQ_ACCOUNT_IMPORT_MAX_MB to %d or more before you import it", is, needs)
	}
}

// AccountImportRefused is an import refused before anything was written:
// every problem the file has, or the account has with it, each a sentence
// for the person, in the file's order.
// When there are more than AccountImportMaxProblems, the last line counts
// the Dropped rest.
type AccountImportRefused struct {
	Problems []string
	Dropped  int
	// Reason is why, in a word, for an add-on's file; "" for its rules.
	Reason addon.DataFileReason
}

// Error names the first problem, and says how many more there are.
func (e *AccountImportRefused) Error() string {
	more := len(e.Problems) - 1 + e.Dropped
	if e.Dropped > 0 {
		// The line that counts them is not one of them.
		more--
	}
	if more == 0 {
		return "This file cannot be imported: " + e.Problems[0]
	}
	return fmt.Sprintf("This file cannot be imported: %s (and %d more)", e.Problems[0], more)
}

// AccountImportRequest asks to bring File into the account UserID; a File
// that could not be read is nil. PersonID is who asked, whose settings the
// file's become. JobID names the run, 0 for a check.
type AccountImportRequest struct {
	UserID   int64
	PersonID int64
	JobID    int64
	File     *AccountExport
	// Approved is the Approval of the check whose answer the person approved.
	Approved string
}

// AccountImportMaxInlineText is how much of the AgentTexts, in bytes as JSON, a
// check answers with their names; a longer one after it is asked for by itself.
const AccountImportMaxInlineText = 2 << 20

// AccountImportTextKind is what an AccountImportText is. The API answers these
// words, which never change; of an add-on's own file it is a label.
type AccountImportTextKind string

const (
	// AccountImportTextWorkspace is a workspace's description, its mission,
	// and AccountImportTextNote what its agent is told to do after each task.
	AccountImportTextWorkspace AccountImportTextKind = "workspace"
	AccountImportTextNote      AccountImportTextKind = "note"
	AccountImportTextMemory    AccountImportTextKind = "memory"
	// AccountImportTextSkill is one file of a skill.
	AccountImportTextSkill    AccountImportTextKind = "skill"
	AccountImportTextPreset   AccountImportTextKind = "preset"
	AccountImportTextPanoDoc  AccountImportTextKind = "panoDoc"
	AccountImportTextEvent    AccountImportTextKind = "event"
	AccountImportTextWorkflow AccountImportTextKind = "workflow"
)

// AccountImportText is a text an import brings in that agents may read by
// themselves.
type AccountImportText struct {
	Kind  AccountImportTextKind
	Title string
	Text  string
	// Apart is whether the text is too long for the check's answer, and asked
	// for by itself.
	Apart bool
}

// AccountImportedCount is how many of a kind an add-on's section brings in.
type AccountImportedCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// AccountImportedList is a list shown under its label.
type AccountImportedList struct {
	Label string   `json:"label"`
	Items []string `json:"items"`
}

// AccountImportFiles are the files of tasks, messages and Pano docs an import
// has links to, those that are here already aside. The server keeps it as JSON.
type AccountImportFiles struct {
	// Fetch is how many are fetched once the import is done.
	Fetch int `json:"fetch,omitempty"`
	// Hosts are where the files are, up to AccountImportMaxFileHosts, and
	// OtherHosts counts the files at the rest, none of them allowed.
	Hosts      []AccountImportFileHost `json:"hosts,omitempty"`
	OtherHosts int                     `json:"otherHosts,omitempty"`
	// NoLink counts the files the old server gave no link to that can be
	// followed, and TooMany those past AccountImportMaxFiles.
	NoLink  int `json:"noLink,omitempty"`
	TooMany int `json:"tooMany,omitempty"`
}

// From are the hosts files are fetched from.
func (f AccountImportFiles) From() []string {
	var hosts []string
	for _, h := range f.Hosts {
		if h.Allowed {
			hosts = append(hosts, h.Name)
		}
	}
	return hosts
}

// Left says of the files that are not fetched where they are and why, and what
// to do.
func (f AccountImportFiles) Left() []string {
	var left []string
	files := func(n int, rest string) {
		if n == 1 {
			left = append(left, "1 file "+strings.Replace(rest, "download them", "download it", 1))
		} else if n > 1 {
			left = append(left, fmt.Sprintf("%d files %s", n, rest))
		}
	}
	for _, h := range f.Hosts {
		if !h.Allowed {
			files(h.Files, "at "+h.Name+", which this server may not fetch files from")
		}
	}
	files(f.OtherHosts, "at other hosts, which this server may not fetch files from")
	if len(left) > 0 {
		left = append(left, "To get the files at these hosts, ask the people who run this server to allow them. Then import this file once more: only what is missing comes in")
	}
	files(f.NoLink, "without a link this server can follow: download them from the old server")
	files(f.TooMany, fmt.Sprintf("more than the %d this server fetches for one import: download them from the old server", AccountImportMaxFiles))
	return left
}

// AccountImportFileHost is how many of the files are at a host, and whether the
// server may fetch them from there.
type AccountImportFileHost struct {
	Name    string `json:"name"`
	Files   int    `json:"files"`
	Allowed bool   `json:"allowed,omitempty"`
}

// More is how many of the files Names leaves out.
func (f AccountImportFilesFailed) More() int { return f.Files - len(f.Names) }

// AccountImported counts what an import brings in, or would. The server keeps
// it as JSON, so a field is never renamed.
type AccountImported struct {
	Workspaces int `json:"workspaces"`
	Tasks      int `json:"tasks"`
	Messages   int `json:"messages"`
	Memories   int `json:"memories"`
	Presets    int `json:"presets"`
	PanoDocs   int `json:"panoDocs"`
	Settings   int `json:"settings"`
	Events     int `json:"events,omitempty"`
	Triggers   int `json:"triggers,omitempty"`
	Workflows  int `json:"workflows,omitempty"`
	Skills     int `json:"skills,omitempty"`
	// Files are the files that are to follow.
	Files AccountImportFiles `json:"files,omitzero"`
	// Shown are what an add-on's file has the person see by name.
	Shown []AccountImportedList `json:"shown,omitempty"`
	// ActiveTriggers name every trigger, those that come in paused too, each with its
	// event and workspace.
	ActiveTriggers []string `json:"activeTriggers,omitempty"`
	// ActiveSteps name every workflow step in the same way, each with
	// its event, workspace and workflow.
	ActiveSteps []string `json:"activeSteps,omitempty"`
	// AddOns are what the add-ons' sections bring in.
	AddOns []AccountImportedCount `json:"addOns,omitempty"`
	// Schedules are the titles of all the scheduled tasks that run again here.
	Schedules []string `json:"schedules,omitempty"`
	// CompletedTasks name each task that was here already and now starts
	// something when it is done, and CompletedWorkspaces each workspace that was
	// and now has settings of the file's, with which.
	CompletedTasks      []string `json:"completedTasks,omitempty"`
	CompletedWorkspaces []string `json:"completedWorkspaces,omitempty"`
	// CompletedTaskTexts are what an agent is told more by each of
	// CompletedTasks, as the texts below.
	CompletedTaskTexts []string `json:"-"`
	// ActiveTriggerTexts, ActiveStepTexts and ScheduleTexts are the text an
	// agent gets of each of ActiveTriggers, ActiveSteps and Schedules, in their
	// order. Only a check answers them, and nothing keeps them.
	ActiveTriggerTexts []string `json:"-"`
	ActiveStepTexts    []string `json:"-"`
	ScheduleTexts      []string `json:"-"`
	// ScheduleTimes are when and where each of Schedules runs, as the texts.
	ScheduleTimes []string `json:"-"`
	// AgentTexts are every text agents may read without a task of the file
	// being started, and Notes what to know before approving it, with a link.
	// Only a check answers them.
	AgentTexts []AccountImportText `json:"-"`
	Notes      []addon.DataNote    `json:"-"`
	// Approval stands for all of these lists, "" when there is none of them: an
	// import runs, and tells agents, only what the person approved.
	Approval string `json:"-"`
	// Older is whether the file is of a server from before exports had events,
	// skills and workspace settings: a check says so.
	Older bool `json:"-"`
	// Unlinked is whether tasks or Pano docs come in from a file of a server
	// from before exports had their links, and the looks of docs.
	Unlinked bool `json:"-"`
	// HeldTasks and HeldPanoDocs count those left out as another account has
	// them, or their parent task; HeldLeaving is whether such an account is
	// being deleted.
	HeldTasks    int  `json:"heldTasks,omitempty"`
	HeldPanoDocs int  `json:"heldPanoDocs,omitempty"`
	HeldLeaving  bool `json:"heldLeaving,omitempty"`
	// Unchanged counts the records left as they are: older than the file
	// the account imported last, or already the account's.
	Unchanged int `json:"unchanged"`
	// Skipped says of each record left out that the person should know of
	// why, up to AccountImportMaxProblems, then how many more.
	Skipped []string `json:"skipped,omitempty"`
}

// AccountImportStatus is where an import is. The API names each in words.
type AccountImportStatus int

const (
	// AccountImportChecked is a file checked and not yet approved: no job.
	AccountImportChecked AccountImportStatus = iota
	AccountImportQueued
	AccountImportRunning
	AccountImportDone
	AccountImportFailed
)

// AccountImportOutcomes are every sub-action ActionAccountImport is counted
// under, as an upload is approved and as it ends.
var AccountImportOutcomes = []string{AccountImportOutcomeQueued, AccountImportOutcomeImported, AccountImportOutcomeRefused, AccountImportOutcomeFailed}

const (
	AccountImportOutcomeQueued   = "queued"
	AccountImportOutcomeImported = "imported"
	AccountImportOutcomeRefused  = "refused"
	AccountImportOutcomeFailed   = "failed"
)

// AccountImportUpload is a file a person uploads to be checked, and, once
// Confirm says they approved what that found, imported.
type AccountImportUpload struct {
	// Kind and Of are a DataFileRequest's; addon.AccountFileKind and 0 for an
	// account's.
	Kind     string
	Of       int64
	UserID   int64
	PersonID int64
	// File is read once there is room for it; Size is how long it says it
	// is, -1 when it does not.
	File    io.Reader
	Size    int64
	Confirm bool
	// Approved is the Approval of what they approved, or of what they read a
	// text of.
	Approved string
}

// AccountImportJob is an import into an account, or of an add-on's file, checked, waiting or over.
type AccountImportJob struct {
	ID         int64
	Kind       string
	Of         int64
	UserID     int64
	PersonID   int64
	Status     AccountImportStatus
	CreatedAt  time.Time
	FinishedAt *time.Time
	// File is where the upload waits for the worker that runs the job; Attempts
	// names its claim.
	File     AccountImportStored
	Attempts int
	// Approved is the Approval of what the person approved.
	Approved string
	// Notes are what to know before approving it, a sentence each.
	Notes []string
	AccountImportResult
	// FilesNow is how far its files are, with those of an earlier one.
	FilesNow AccountImportFilesNow
}

// AccountImportStored is a job's upload in the import store: its key, what
// unseals it, and the size and SHA-256, in hex, it had as it came.
type AccountImportStored struct {
	Key    string
	Secret []byte
	Size   int64
	Sum    string
}

// AccountImportResult is how an import ended. The server keeps it as JSON, so
// a field is never renamed.
type AccountImportResult struct {
	// Imported is what the import brings in: known once it is checked, and
	// again once it is done.
	Imported AccountImported `json:"imported"`
	// Reasons are why it was refused; none for one that failed on the
	// server's side.
	Reasons []string `json:"reasons,omitempty"`
}

// AccountImportError is an upload the server will not import now, with the
// HTTP status it is answered with and the sentence to show. RetryAt, for the
// daily cap reached, is when another import is taken.
type AccountImportError struct {
	Status  int
	Message string
	RetryAt time.Time
}

func (e *AccountImportError) Error() string { return e.Message }

type (
	// AccountImportState is what of the account an import is planned on: see
	// model.AccountImportState. Presets and Memories name the account's own
	// workspaces.
	AccountImportState struct {
		Last         *AccountImportLast
		SupervisorID int64
		// PersonLeft is whether whoever imports no longer works on the account.
		PersonLeft bool
		Workspaces []AccountImportWorkspace
		Presets    []AccountExportPreset
		Memories   []AccountExportMemory
		// Settings are the importing person's, as they are stored.
		Settings AccountSettings
		Tasks    map[int64]AccountImportHeld
		// Starting are those of the account's that the file has publish an event.
		Starting map[int64]AccountImportStarting
		Runs     map[int64][]time.Time
		PanoDocs map[int64]AccountImportHeld
		// Events and Workflows are the account's, a workflow with its start
		// event alone; Triggers are the ids of its triggers.
		Events    []AccountExportEvent
		Workflows []AccountExportWorkflow
		Triggers  map[int64]bool
		// Skills are the ids of the account's, by name.
		Skills map[string]int64
		Files  AccountImportFilesHere
	}

	// AccountImportFilesHere are model.AccountImportFilesHere: the names of the
	// files of what is here already, and which files are known, and whether to
	// be in or on their way.
	AccountImportFilesHere struct {
		Tasks    map[int64][]string
		Messages map[AccountImportMessageKey]AccountImportMessageHere
		Docs     map[int64][]string
		Known    map[AccountImportFileKey]bool
	}

	// AccountImportMessageKey is model.AccountImportMessageKey.
	AccountImportMessageKey struct {
		TaskID int64
		Text   [sha256.Size]byte
		At     int64
		Nth    int
	}

	// AccountImportMessageHere is such a message as the account has it.
	AccountImportMessageHere struct {
		ID    int64
		Files []string
	}

	// AccountImportFileKey is what a file is told from others by: the task, and
	// message of it, or the doc it is of, and its id on the server it is from.
	AccountImportFileKey struct {
		TaskID, MessageID, DocID int64
		SourceID                 string
	}

	// AccountImportFilesNow is how far the files of an import are, with those of
	// an earlier one still under way: Waiting to be fetched, In, or given up.
	AccountImportFilesNow struct {
		Waiting int
		In      int
		Failed  []AccountImportFilesFailed
	}

	// AccountImportFilesFailed is how many files at Host were given up for
	// Reason, Why in words, and Names the first AccountImportMaxFileNames of them.
	AccountImportFilesFailed struct {
		Host   string
		Reason string
		Why    string
		Files  int
		Names  []string
	}

	// AccountImportFile is a file to be fetched into UserID's account.
	AccountImportFile struct {
		AccountImportFileKey
		ID     int64
		UserID int64
		JobID  int64
		// Link is as good as a key to the file: it stands in no log, no audit
		// line and no answer.
		Link string
		// Linked is whether its doc names it, and Follows the schedule whose
		// file it is, for one of a run.
		Linked   bool
		Follows  int64
		Host     string
		Name     string
		MimeType string
		Size     int64
		// Attempts names the claim it is fetched under.
		Attempts int
	}

	// AccountImportWorkspace is one of the account's workspaces.
	AccountImportWorkspace struct {
		ID       int64
		Name     string
		ForkOfID int64
		Archived bool
		// Whether its agent may run all commands, or some tools, unasked.
		AllowAllCommands bool
		AllowedTools     bool
		// UpdatedAt and what follows are what completeWorkspaces goes by.
		UpdatedAt             time.Time
		Notifications         *NotificationSettings
		ClearContextDefault   bool
		InputSendDelaySeconds int
	}

	// AccountImportStarting is a task of the account's as it is here, and
	// whether it starts something when it is done.
	AccountImportStarting struct {
		Title        string
		Status       string
		CronSchedule string
		WorkspaceID  int64
		UpdatedAt    time.Time
		Starts       bool
	}

	// AccountImportHeld is a row holding an id of the file: whether it is the
	// account's, and if so, the workspace it is in.
	AccountImportHeld struct {
		Mine bool
		// Leaving is whether it is an account's that is being deleted.
		Leaving     bool
		WorkspaceID int64
		// Status and CronSchedule are a task's of the account.
		Status       string
		CronSchedule string
	}

	// AccountImportLast is the account's last import: the export time of its
	// file, when it came in, the export times of the last files whose add-on sections came in, by the
	// section's name, and the job that brought it in, with what.
	AccountImportLast struct {
		ExportedAt time.Time
		ImportedAt time.Time
		Sections   map[string]time.Time
		JobID      int64
		Imported   AccountImported
		Held       AccountImportHeldBack
	}

	// AccountImportHeldBack is what an import left out as another account had
	// it: the ids of the tasks and Pano docs, which may still come in from the
	// same file, and where the files' workspaces landed, for the tasks.
	AccountImportHeldBack struct {
		Files      []AccountImportHeldFile `json:"files,omitempty"`
		Workspaces map[int64]int64         `json:"workspaces,omitempty"`
	}

	// AccountImportHeldFile is what is missing by the latest file that had it,
	// told by its export time: an older one has it as it was before.
	AccountImportHeldFile struct {
		ExportedAt time.Time `json:"exportedAt"`
		IDs        []int64   `json:"ids"`
	}

	// AccountImportPlan is what an import writes into the account UserID.
	// Every time in it is no later than Now, and every id but a message's is
	// the row's here.
	AccountImportPlan struct {
		UserID   int64
		PersonID int64
		Now      time.Time
		// Workspaces have parents before their forks.
		Workspaces []Workspace
		Tasks      []AccountImportTask
		Memories   []AccountImportMemory
		Presets    []AccountImportPreset
		PanoDocs   []AccountImportPanoDoc
		// Events and what follows from them name the account's own rows.
		Events        []AccountExportEvent
		Triggers      []AccountExportTrigger
		Workflows     []AccountExportWorkflow
		WorkflowSteps []AccountExportWorkflowStep
		// Skills have their files stored, but for a check's, which have none.
		Skills          []AccountImportSkill
		SkillWorkspaces []AccountImportSkillWorkspace
		// TaskBlockers are what the tasks coming in wait on, and PanoDocTasks the
		// links of a doc or a task coming in.
		TaskBlockers []AccountExportTaskBlocker
		PanoDocTasks []AccountImportPanoDocTask
		// Files are fetched once the import is done.
		Files []AccountImportFile
		// TaskStarts are what tasks of the account's start from now on, and
		// WorkspaceSettings what is set of its workspaces: neither is new.
		TaskStarts        []AccountImportTaskStart
		WorkspaceSettings []AccountImportWorkspaceSettings
		// Settings are whole groups of the person's.
		Settings AccountSettings
		// TargetTriggers are the triggers into the add-ons' targets, asked once
		// the sections, which make the targets, are written; nil for none.
		TargetTriggers func() []AccountExportTrigger
		// Last is what the account keeps of the import, asked once all else is
		// written; nil keeps nothing new.
		Last func() AccountImportLast
	}

	// AccountImportPanoDocTask is a doc's link to a task in WorkspaceID.
	AccountImportPanoDocTask struct {
		AccountExportPanoDocTask
		ID          int64
		WorkspaceID int64
	}

	// AccountImportTask is a task coming in, with its next due time in Unix
	// seconds when it is scheduled.
	AccountImportTask struct {
		AccountExportTask
		CronDueAt int64
	}

	// AccountImportTaskStart is what the task ID of the account starts when it
	// is done, in the ids here.
	AccountImportTaskStart struct {
		ID                    int64
		CompletionTriggerType int16
		EventID               int64
		WorkflowID            int64
		WorkflowDepth         int
		FromEventID           int64
		// Status and UpdatedAt are the task's as it was read: one changed
		// since is not completed.
		Status    string
		UpdatedAt time.Time
	}

	// AccountImportWorkspaceSettings are settings of the account's workspace
	// ID, last changed at UpdatedAt; nil for one that stays.
	AccountImportWorkspaceSettings struct {
		ID                    int64
		UpdatedAt             time.Time
		Notifications         *NotificationSettings
		ClearContextDefault   *bool
		InputSendDelaySeconds *int
	}

	// AccountImportSkill is a skill coming in, with its files as they are
	// stored.
	AccountImportSkill struct {
		AccountExportSkill
		Description string
		SourceType  string
		TotalBytes  int
		Files       []AccountImportSkillFile
	}

	AccountImportSkillFile struct {
		ID        int64
		Path      string
		SizeBytes int
		SHA256    string
		StorageID string
	}

	// AccountImportSkillWorkspace turns a skill coming in on in a workspace
	// of the account.
	AccountImportSkillWorkspace struct {
		ID          int64
		SkillID     int64
		WorkspaceID int64
	}

	// AccountImportMemory is a memory coming in.
	AccountImportMemory struct {
		ID int64
		AccountExportMemory
	}

	// AccountImportPreset is a preset coming in.
	AccountImportPreset struct {
		ID int64
		AccountExportPreset
	}

	// AccountImportPanoDoc is a doc coming in, with what the server keeps of
	// it beside its markdown.
	AccountImportPanoDoc struct {
		// AccountExportPanoDoc has the Markdown with its paths to tasks here, and
		// FileMarkdown is the file's own: a check and the import that follows make
		// new workspaces of different ids, so only that one can be approved.
		AccountExportPanoDoc
		FileMarkdown                  string
		Excerpt                       string
		ChecklistDone, ChecklistTotal int
		ExpiresAt                     time.Time
	}
)

// HeldBack says what another account on this server has of the file, and what
// to do, "" for nothing. It never says whose account that is.
func (n AccountImported) HeldBack() string {
	var what []string
	for _, c := range []struct {
		n    int
		noun string
	}{{n.HeldTasks, "task"}, {n.HeldPanoDocs, "Pano doc"}} {
		switch {
		case c.n == 1:
			what = append(what, "1 "+c.noun)
		case c.n > 1:
			what = append(what, fmt.Sprintf("%d %ss", c.n, c.noun))
		}
	}
	if len(what) == 0 {
		return ""
	}
	todo := "To have them here, delete that account first, if it is yours. Then import this file again: it brings in what is missing."
	if n.HeldLeaving {
		todo = "Such an account is being deleted right now: import this file again in a few minutes, and it brings in what is missing."
	}
	return fmt.Sprintf("Left out, as they are in another account on this server: %s. %s", strings.Join(what, " and "), todo)
}
