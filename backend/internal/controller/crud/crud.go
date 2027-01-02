// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/slacklinks"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/avatar"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/ratelimit"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/fq"
)

type (
	// Turns are the agents' turns a person's change can end. Whether an agent
	// closed a task of its own, and so keeps its turn, is for them to tell.
	Turns interface {
		// EndTurn is the person's Stop for a task they completed or rejected.
		EndTurn(ctx context.Context, workspaceID int64, userID string, taskID int64)
		// EndMovedTurn is EndTurn for a task they moved out of the workspace,
		// true for an agent that cannot be stopped and may still be on it.
		EndMovedTurn(ctx context.Context, workspaceID int64, userID string, taskID int64) bool
		// TaskGoing says that a task is about to be deleted or moved away, while
		// a command of its agent's may still be asked for.
		TaskGoing(workspaceID int64, t entity.Task)
		// EndWorkspaceTurns is EndTurn for every task of an archived workspace.
		EndWorkspaceTurns(ctx context.Context, workspaceID int64, userID string)
	}

	Params struct {
		IDGen idgen.Service
		// BigWork is the server's one place for a whole account's data, which
		// an import takes too. Nil makes one.
		BigWork    *bigwork.Turns
		Repository base.Repository
		Storage    storage.Service
		// SkillStorage holds skill file content. Nil falls back to Storage.
		SkillStorage storage.Service
		// PanoStorage holds Pano docs and their files. Nil falls back to
		// Storage.
		PanoStorage storage.Service
		// HookStorage holds hook modules, which the hook controller writes:
		// a deleted account's are removed from it. Nil removes none.
		HookStorage storage.Service
		// ImportStorage holds the uploads of imports, as HookStorage does.
		ImportStorage storage.Service
		// LoginIconStorage holds sign-in providers' icons. Nil serves none.
		LoginIconStorage storage.Service
		// AvatarStorage holds sign-in pictures, written by Avatars. Nil
		// serves none.
		AvatarStorage storage.Service
		Image         image.Service
		// Avatars keeps a copy of each sign-in picture. Nil keeps the
		// provider's link.
		Avatars avatar.Service
		PubSub  pubsub.Service
		Limiter ratelimit.Limiter
		// SkillImport reads skills from GitHub. Nil turns importing off.
		SkillImport skillimport.Service
		// GitHubApp lets an import read private repositories. Nil, or not
		// configured, reads public ones only.
		GitHubApp githubapp.Service
		// GitLabApp lets an import read the private projects of an account
		// that connected GitLab. Nil, or not configured, turns that off.
		GitLabApp gitlabapp.Service
		// TokenKey encrypts the GitLab tokens kept for a connection.
		TokenKey string
		// TokenOtherKey only opens what TokenKey does not.
		TokenOtherKey string
		// GitSync pushes workspaces' skills and memory to GitHub or GitLab.
		// Nil turns that off.
		GitSync gitsync.Service
		// Queue keeps Queues on disk: the pushes changes queue, off when nil,
		// and the accounts to delete the rest of, deleted from memory when
		// nil.
		Queue fq.FileQueue
		// Machines are the daemon sockets this instance holds, to stop a
		// deleted account's agents. May be nil.
		Machines *machine.Registry
		// MachineGone hears of a machine removed or disabled here, so what
		// was kept of its terminals goes with it. Nil tells nobody.
		MachineGone func(machineID int64)
		// GitSyncRetryOnJoin, in cluster mode, leaves the accounts whose
		// last push failed out of StartGitSync: each is queued by
		// GitSyncJoined on the one instance it is routed to instead.
		GitSyncRetryOnJoin bool
		// GitSyncDelay is how long a queued push waits for more changes to
		// join it; 0 is 3 seconds.
		GitSyncDelay time.Duration
		// Closed is whether an account is closed: nothing of it is pushed
		// until it is open. nil closes nobody.
		Closed func(userID int64) bool
		// MemoryPeers is the workspaces whose memory a workspace's agent
		// reads, such as its team workspace's members'. Nil pushes only the
		// workspace's own. MemoryPeersBy names the add-on that gives them:
		// a push lists every peer's memory but the workspace's own as that
		// add-on's, so it stays on the branch while the add-on is off.
		MemoryPeers   MemoryPeers
		MemoryPeersBy string
		// GitSyncLegacyBy names the add-on that now gives what the server
		// pushed itself before add-ons took part in Git Sync: team skills
		// and teammates' memory. A sync's last claim lists that content
		// with no add-on named; it is taken as this add-on's, kept while
		// the add-on is off.
		GitSyncLegacyBy string
		// GitSyncAddOns are the add-ons' parts in Git Sync, in the order
		// they registered.
		GitSyncAddOns []GitSyncAddOn
		// TaskAgents names the agents in a task's history. Nil leaves them
		// unnamed.
		TaskAgents TaskAgentNames
		// AddOns are the parts of the add-ons that are on the controller
		// runs; none when empty.
		AddOns AddOns
		// License limits the accounts a sign-in may create; nil, none.
		License license.Limiter
		// Region is the one this server is in, where an account is made only
		// for who chose it; empty without regions.
		Region string
		// SignUpsOff makes an account only for an address that holds a seat.
		SignUpsOff bool
		// AccountDeleted hears of an account deleted here, as soon as it is:
		// its tokens stop working. Nil tells nobody.
		AccountDeleted func(userID int64)
		// AccountEmptied closes what this instance holds open for an account
		// just emptied, whose workspaces were workspaceIDs.
		AccountEmptied func(userID int64, workspaceIDs []int64)
		// AccountIDs reads an account id kept outside the database, root's
		// former one included. Nil knows of no former id.
		AccountIDs AccountIDs
		// Turns ends agents' turns on what a person takes from them; nil for
		// none.
		Turns Turns
		// SlackLinks ends the tokens of the Slack links a deletion takes;
		// nil ends none.
		SlackLinks slacklinks.Controller
		// News asks an add-on who gets news too; nil goes by the settings.
		News News
		// NewsToAll is whether whoever never chose gets news.
		NewsToAll bool
	}

	// AccountIDs is the part of the accountids controller this one reads.
	AccountIDs interface {
		Current(id int64) int64
		Former(id int64) []int64
	}

	// TaskAgentNames is the part of the taskagent controller a task's
	// history reads, and its chosen agent, model and level are filed with.
	TaskAgentNames interface {
		Names(ctx context.Context, agentIDs, modelIDs []int64) (agents, models map[int64]string, err error)
		Register(ctx context.Context, a entity.TaskAgent) entity.TaskAgent
		RegisterEffort(ctx context.Context, name string) int64
		Efforts(ctx context.Context, ids []int64) (map[int64]string, error)
		RegisterMode(ctx context.Context, name string) int64
		Modes(ctx context.Context, ids []int64) (map[int64]string, error)
		AgentID(name string) int64
	}

	Controller interface {
		WorkspaceController
		UserController
		TaskController
		EventController
		MemoryController
		PresetController
		AccountSettingsController
		AccountExportController
		AccountImportController
		DataFileController
		AccountDeletionController
		AccountMoveController
		PausedTaskController
		SkillController
		GitHubController
		GitLabController
		GitSyncController
		PanoController
		SiteShareController
		ACPController
		OAuthConsentController
		SignInController
		EventTriggerController
		WorkflowController
		WorkflowStepController
		WorkflowTextController
		TelemetryController
		TeamReadController
		MachineController
		MachineManageController
		SessionController
		PublicFileController
	}

	controller struct {
		turns Turns // see Params.Turns
		// started is when this server did: what it heard of agents begins then.
		bigWork *bigwork.Turns
		started time.Time

		shown      *shownFiles
		idgen      idgen.Service
		repository base.Repository
		storage    storage.Service
		image      image.Service
		avatars    avatar.Service
		pubsub     pubsub.Service
		limiter    ratelimit.Limiter
		license    license.Limiter
		headcount  headcount
		region     string
		signUpsOff bool
		news       News
		newsToAll  bool

		skillStorage  storage.Service
		panoStorage   storage.Service
		hookStorage   storage.Service
		importStorage storage.Service
		// loginIconStorage is read by the public file route only; the
		// admin page writes it through the loginicon controller.
		loginIconStorage storage.Service
		// avatarStorage is read by the public file route only; Avatars
		// writes it.
		avatarStorage storage.Service
		skillImport   skillimport.Service
		githubApp     githubapp.Service
		gitlabApp     gitlabapp.Service
		slackLinks    slacklinks.Controller
		tokenKey      string
		otherKey      string
		taskAgents    TaskAgentNames

		gitSync gitsync.Service
		// workers are those StartAccountDeletions and StartGitSync started.
		workers        sync.WaitGroup
		queue          fq.FileQueue
		gitSyncStarted atomic.Bool
		gitSyncOnJoin  bool
		// gitSyncJoined holds the accounts GitSyncJoined has checked: as
		// the boot retry runs once a process, so does an account's.
		gitSyncJoined  sync.Map
		gitSyncNotify  chan struct{}
		gitSyncPending sync.Map
		closed         func(userID int64) bool
		// gitSyncHeld are the pushes this process has put by until their
		// account is open.
		gitSyncHeld   sync.Map
		gitSyncDelay  time.Duration
		gitBreakerMu  sync.Mutex
		gitBreakers   map[string]gitBreaker
		memoryPeers   MemoryPeers
		memoryPeersBy string
		gitLegacyBy   string
		gitSyncAddOns []*GitSyncAddOn
		addOns        AddOns

		accountDeleted func(userID int64)
		accountEmptied func(userID int64, workspaceIDs []int64)
		accountIDs     AccountIDs
		machines       *machine.Registry
		machineGone    func(machineID int64)
		// deletionNotify wakes the worker clearing deleted accounts, and
		// deletionRetry is how long it waits after a failure.
		deletionNotify chan struct{}
		deletionRetry  time.Duration
		reconnectGrace time.Duration
		// deletionsHere are the accounts queued since this process started,
		// and filesNotify wakes the worker removing their files.
		deletionsHere sync.Map
		filesNotify   chan struct{}
		// detach runs work a request does not wait for; a test waits.
		detach func(func())
		// movesRun is what the moves of accounts run under, once started.
		movesRun    atomic.Pointer[context.Context]
		movesNotify chan struct{}
		moveTimes   moveTimes
	}

	// MemoryPeers lists the workspaces whose memory userID's workspace
	// reads, itself among them, as addon.WorkspaceMemory's Peers answers
	// them; none when no add-on gives any.
	MemoryPeers func(ctx context.Context, userID, workspaceID int64) ([]addon.MemoryPeer, error)
)

func New(p Params) Controller {
	skillStorage := p.SkillStorage
	if skillStorage == nil {
		skillStorage = p.Storage
	}
	panoStorage := p.PanoStorage
	if panoStorage == nil {
		panoStorage = p.Storage
	}
	bigWork := p.BigWork
	if bigWork == nil {
		bigWork = bigwork.New(1)
	}
	return &controller{
		bigWork:    bigWork,
		shown:      newShownFiles(),
		started:    time.Now(),
		idgen:      p.IDGen,
		repository: p.Repository,
		storage:    p.Storage,
		image:      p.Image,
		avatars:    p.Avatars,
		pubsub:     p.PubSub,
		limiter:    p.Limiter,

		skillStorage:     skillStorage,
		panoStorage:      panoStorage,
		hookStorage:      p.HookStorage,
		importStorage:    p.ImportStorage,
		loginIconStorage: p.LoginIconStorage,
		avatarStorage:    p.AvatarStorage,
		skillImport:      p.SkillImport,
		githubApp:        p.GitHubApp,
		gitlabApp:        p.GitLabApp,
		slackLinks:       p.SlackLinks,
		tokenKey:         p.TokenKey,
		otherKey:         p.TokenOtherKey,
		taskAgents:       p.TaskAgents,
		turns:            p.Turns,
		gitSync:          p.GitSync,
		queue:            p.Queue,
		movesNotify:      make(chan struct{}, 1),
		moveTimes:        defaultMoveTimes,
		gitSyncOnJoin:    p.GitSyncRetryOnJoin,
		closed:           p.Closed,
		gitSyncNotify:    make(chan struct{}, 1),
		gitSyncDelay:     cmp.Or(p.GitSyncDelay, gitSyncDelay),
		memoryPeers:      p.MemoryPeers,
		memoryPeersBy:    p.MemoryPeersBy,
		gitLegacyBy:      p.GitSyncLegacyBy,
		gitSyncAddOns:    gitSyncAddOns(p.GitSyncAddOns),
		addOns:           p.AddOns,
		license:          p.License,
		region:           p.Region,
		signUpsOff:       p.SignUpsOff,
		news:             p.News,
		newsToAll:        p.NewsToAll,
		accountDeleted:   p.AccountDeleted,
		accountEmptied:   p.AccountEmptied,
		accountIDs:       p.AccountIDs,
		machines:         p.Machines,
		machineGone:      p.MachineGone,
		deletionNotify:   make(chan struct{}, 1),
		deletionRetry:    deletionRetry,
		reconnectGrace:   reconnectGrace,
		filesNotify:      make(chan struct{}, 1),
		detach:           func(f func()) { recovery.Go("crud: background work", f) },
	}
}

func (c *controller) emitEvent(ctx context.Context, e entity.CRUDEvent) {
	EmitEvent(ctx, c.pubsub, e)
}

// EmitEvent publishes a change on the CRUD topic, as the controller does,
// its origin the context's when it names none; nil ps publishes nothing.
func EmitEvent(ctx context.Context, ps interface {
	Publish(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}, e entity.CRUDEvent) {
	if ps == nil {
		return
	}
	if e.Origin == entity.OriginInvalid {
		e.Origin = entity.GetOrigin(ctx)
		if e.Origin == entity.OriginInvalid {
			e.Origin = entity.OriginAPI
		}
	}
	_, _ = ps.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event:    e,
	})
}

// gitSyncAddOns are the add-ons that take part in Git Sync.
func gitSyncAddOns(in []GitSyncAddOn) []*GitSyncAddOn {
	var out []*GitSyncAddOn
	for i := range in {
		if in[i].GitSync != nil {
			out = append(out, &in[i])
		}
	}
	return out
}

// WorkspaceController defines workspace operations.
type WorkspaceController interface {
	CreateWorkspace(ctx context.Context, req entity.CreateWorkspaceRequest) (*entity.CreateWorkspaceResponse, error)
	DeleteWorkspace(ctx context.Context, req entity.DeleteWorkspaceRequest) error
	GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
	EnsureSupervisorWorkspace(ctx context.Context, req entity.EnsureSupervisorWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
	CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error)
	HasObject(ctx context.Context, kind addon.ObjectType, id int64, userID string) (bool, error)
	IsSupervisorWorkspace(ctx context.Context, id int64, userID string) (bool, error)
	ListWorkspaces(ctx context.Context, req entity.ListWorkspacesRequest) (*entity.ListWorkspacesResponse, error)
	ArchiveWorkspace(ctx context.Context, req entity.ArchiveWorkspaceRequest) error
	ResetWorkspaceID(ctx context.Context, req entity.ResetWorkspaceIDRequest) (*entity.ResetWorkspaceIDResponse, error)
	MoveWorkspace(ctx context.Context, id, from, to int64, by string, allowed base.AccountCheck) error
	UnarchiveWorkspace(ctx context.Context, req entity.UnarchiveWorkspaceRequest) error
	UpdateWorkspace(ctx context.Context, req entity.UpdateWorkspaceRequest) (*entity.UpdateWorkspaceResponse, error)
	AllowWorkspaceTool(ctx context.Context, req entity.AllowWorkspaceToolRequest) ([]string, error)
	ForkWorkspace(ctx context.Context, req entity.ForkWorkspaceRequest) (*entity.ForkWorkspaceResponse, error)
	// ForksWithoutTheirTask lists every account's forks that were made for a task
	// before a time and never got it.
	ForksWithoutTheirTask(ctx context.Context, before time.Time) ([]entity.Workspace, error)
	CheckForkMerge(ctx context.Context, req entity.MergeForkRequest) error
	MergeFork(ctx context.Context, req entity.MergeForkRequest) (*entity.MergeForkResponse, error)
	RecordForkDirectory(ctx context.Context, req entity.RecordForkDirectoryRequest) error
	GetDetailedWorkspaceStats(ctx context.Context, req entity.GetWorkspaceStatsRequest) (*entity.GetDetailedWorkspaceStatsResponse, error)
	GetDetailedUserStats(ctx context.Context, req entity.GetUserStatsRequest) (*entity.GetDetailedUserStatsResponse, error)
	GetTaskLatencyStats(ctx context.Context, req entity.GetTaskLatencyStatsRequest) (*entity.GetTaskLatencyStatsResponse, error)
}

// UserController defines user operations.
type UserController interface {
	FindUserByEmail(ctx context.Context, email string) (entity.User, error)
	FindUserByID(ctx context.Context, id int64) (entity.User, error)
	FindOrCreateUser(ctx context.Context, req entity.FindOrCreateUserRequest) (*entity.FindOrCreateUserResponse, error)
	AccountName(userID int64) string
	LicenseSeats(ctx context.Context, fresh bool) (entity.LicenseSeats, error)
}

// TaskController defines task operations.
type TaskController interface {
	CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error)
	// CreateTaskStoring is CreateTask, calling store in the transaction that
	// writes the task: an error from store creates nothing.
	CreateTaskStoring(ctx context.Context, req entity.CreateTaskRequest, store TaskStore) (*entity.CreateTaskResponse, error)
	GetTask(ctx context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error)
	ListTaskToolCalls(ctx context.Context, req entity.ListTaskToolCallsRequest) (*entity.ListTaskToolCallsResponse, error)
	GetTaskPlan(ctx context.Context, req entity.GetTaskPlanRequest) (*entity.GetTaskPlanResponse, error)
	GetTaskPeople(ctx context.Context, req entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error)
	ListTasks(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error)
	// ListTaskChanges answers the tasks that changed after req.Since.
	ListTaskChanges(ctx context.Context, req entity.ListTaskChangesRequest) (*entity.ListTaskChangesResponse, error)
	// LastTaskAgents names, by task ID, the agent, model and reasoning level
	// behind each task's latest status change made by an agent. A task no agent has changed is left out.
	LastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]entity.TaskAgent, error)
	// MessageWriters names, by message ID, the agent, model and reasoning
	// level that wrote each agent's message. A message no agent is recorded
	// on is left out.
	MessageWriters(ctx context.Context, msgs []model.Message) (map[int64]entity.TaskAgent, error)
	RespondToTask(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error)
	// SendHeldMessage has a message a Stop left undelivered wait for the
	// agent again, reopening its task as a reply does.
	SendHeldMessage(ctx context.Context, req entity.SendHeldMessageRequest) (*entity.SendHeldMessageResponse, error)
	ForkTask(ctx context.Context, req entity.ForkTaskRequest) (*entity.ForkTaskResponse, error)
	UpdateTaskStatus(ctx context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error)
	UpdateTaskOrder(ctx context.Context, req entity.UpdateTaskOrderRequest) (*entity.UpdateTaskOrderResponse, error)
	UpdateTaskAssignee(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error)
	UpdateTaskTitle(ctx context.Context, req entity.UpdateTaskTitleRequest) (*entity.UpdateTaskTitleResponse, error)
	UpdateBlockerTaskIDs(ctx context.Context, req entity.UpdateBlockerTaskIDsRequest) (*entity.UpdateBlockerTaskIDsResponse, error)
	MoveTask(ctx context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error)
	UpdateTaskAllowAllCommands(ctx context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error)
	UpdateTaskBody(ctx context.Context, req entity.UpdateTaskBodyRequest) (*entity.UpdateTaskBodyResponse, error)
	ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error)
	FollowUpTask(ctx context.Context, req entity.FollowUpTaskRequest) (*entity.FollowUpTaskResponse, error)
	// HandOffTask gives an agent's task to another agent, which starts it
	// afresh and reads the thread.
	HandOffTask(ctx context.Context, req entity.HandOffTaskRequest) (*entity.HandOffTaskResponse, error)
	UpdateScheduledTask(ctx context.Context, req entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error)
	UpdateMessageMetadata(ctx context.Context, req entity.UpdateMessageMetadataRequest) error
	CloseExpiredElicitation(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error)
	SendA2uiAction(ctx context.Context, req entity.SendA2uiActionRequest) (*entity.SendA2uiActionResponse, error)
	GetGlobalTaskStats(ctx context.Context, userID string) (*entity.GlobalTaskStatsResponse, error)
	GetTaskOverview(ctx context.Context, userID string) (*entity.GetTaskOverviewResponse, error)
	DeleteTask(ctx context.Context, req entity.DeleteTaskRequest) (*entity.DeleteTaskResponse, error)
	CountFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (int64, error)
	DeleteFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (entity.FinishedTasksResponse, error)
	GetAttachment(ctx context.Context, req entity.GetAttachmentRequest) (*entity.GetAttachmentResponse, error)
	GetWorkspaceTaskCounts(ctx context.Context, req entity.GetWorkspaceTaskCountsRequest) (map[string]int64, error)
}
