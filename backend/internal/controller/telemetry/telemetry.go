// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	telemetryrepo "github.com/agentrq/agentrq/backend/internal/repository/telemetry"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/prometheus/client_golang/prometheus"
	zlog "github.com/rs/zerolog/log"
)

type (
	Params struct {
		DB        dbconn.DBConn
		PubSub    pubsub.Service
		BatchSize int
		Interval  time.Duration
		// Registerer, when set, also counts every recorded action on
		// Prometheus, labelled by the action's name rather than its stored ID.
		Registerer prometheus.Registerer
		// SkipStorage records nothing in the database, while the Registerer
		// still counts every action.
		SkipStorage bool
		// AddOnActions are the add-ons' own actions, each counted as
		// ActionAddOn under its label, <add-on>.<action>.
		AddOnActions []AddOnAction
		// AddOnTools are the tools of the add-ons that are on, by name, each
		// a tool call counted under its label, <add-on>.<tool>.
		AddOnTools map[string]string
	}

	// AddOnAction is an add-on's action: its label, whether it is counted
	// on Prometheus only, and the outcomes a count of it may carry, each
	// counted under <label>.<outcome>.
	AddOnAction struct {
		Label     string
		NotStored bool
		Outcomes  []string
	}

	Controller interface {
		Start(ctx context.Context) error
		// Flush writes what is buffered now.
		Flush()
		Close()
	}

	controller struct {
		repo      telemetryrepo.Repository // nil with no database
		pubsub    pubsub.Service
		queue     chan model.Telemetry
		stop      chan struct{}
		flushNow  chan chan struct{}
		closeOnce sync.Once
		wg        sync.WaitGroup
		batchSize int
		interval  time.Duration
		// actions counts recorded actions for Prometheus; nil when it is off.
		actions *prometheus.CounterVec
		// hooksPrimed are the hook labels whose series are created already;
		// touched only by recordCRUD's goroutine.
		hooksPrimed map[string]struct{}
		// skipStorage writes no telemetry or MCP client row.
		skipStorage bool
		// subActions are crudSubActions with the add-ons' labels, and
		// notStored the package's with the add-on actions not stored.
		subActions map[entity.Action][]string
		notStored  map[fmt.Stringer]struct{}
		// addOnTools are Params.AddOnTools.
		addOnTools map[string]string
		// addOnLabels are the add-on actions' labels, an outcome's too, to
		// the action's own; addOnIDs their ids in the registry, which Start
		// fills before it counts anything.
		addOnLabels map[string]string
		addOnIDs    map[string]uint8

		// seenClients caches MCPClient IDs already persisted so recordMCPClient
		// doesn't hit the DB for every single event from an already-known client.
		seenClientsMu sync.Mutex
		seenClients   map[int64]struct{}

		// mergedForks are the forks merged since this process started, to
		// their parents: a merge deletes the row that says so, while what
		// happened in the fork last still waits to be written.
		mergedForks sync.Map
	}
)

func New(p Params) Controller {
	if p.BatchSize == 0 {
		p.BatchSize = 1000
	}
	if p.Interval == 0 {
		p.Interval = 5 * time.Second
	}

	c := &controller{
		pubsub:      p.PubSub,
		queue:       make(chan model.Telemetry, 10000),
		flushNow:    make(chan chan struct{}),
		stop:        make(chan struct{}),
		batchSize:   p.BatchSize,
		interval:    p.Interval,
		seenClients: make(map[int64]struct{}),
		hooksPrimed: make(map[string]struct{}),
		skipStorage: p.SkipStorage,
		subActions:  maps.Clone(crudSubActions),
		notStored:   maps.Clone(notStored),
		addOnTools:  p.AddOnTools,
	}
	if p.DB != nil {
		c.repo = telemetryrepo.New(p.DB)
	}
	c.addOnLabels = map[string]string{}
	for _, a := range p.AddOnActions {
		labels := []string{a.Label}
		for _, o := range a.Outcomes {
			labels = append(labels, a.Label+"."+o)
		}
		for _, l := range labels {
			c.addOnLabels[l] = a.Label
			c.subActions[entity.ActionAddOn] = append(c.subActions[entity.ActionAddOn], l)
			if a.NotStored {
				c.notStored[crudSubAction{entity.ActionAddOn, l}] = struct{}{}
			}
		}
	}
	if p.Registerer != nil {
		c.actions = prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agentrq_telemetry_actions_total",
			Help: "Telemetry actions recorded, by action name and, for MCP calls, the tool, resource or prompt; for hook actions, the hook.",
		}, []string{"action", "sub_action", "hook"})
		p.Registerer.MustRegister(c.actions)
		c.primeActions()
	}
	return c
}

// primeActions creates every series the controller can count at 0. A series
// born at 1 on its first event hides that event from increase() and rate(), so
// after each restart a rare action would read as never having happened. The
// names come from the same lookups recording uses: tool calls under each tool,
// method calls under each resource, prompt or method ("resource:", "prompt:"
// or "skills/list"), and every other action under no tool. Hook actions are
// primed under "custom" and "unknown" here, and under a built-in hook's name
// when that name is first counted: the names are the operator's uploads, not
// a list known at startup.
func (c *controller) primeActions() {
	for id := 0; id < 256; id++ {
		if _, ok := crudActionID(entity.Action(id)); ok && !slices.Contains(entity.HookActions, entity.Action(id)) {
			subs, ok := c.subActions[entity.Action(id)]
			if !ok {
				subs = []string{""}
			}
			for _, sub := range subs {
				c.actions.WithLabelValues(entity.Action(id).String(), sub, "")
			}
		}
		action := mcpAction(id)
		switch {
		case action.String() == "unknown":
		case !action.named():
			c.actions.WithLabelValues(action.String(), "", "")
		default:
			method := uint8(action) == model.ActionIDMCPMethodCall
			for name := range subActionIDByToolName {
				if strings.ContainsAny(name, ":/") == method {
					c.actions.WithLabelValues(action.String(), name, "")
				}
			}
			if !method {
				for _, label := range c.addOnTools {
					c.actions.WithLabelValues(action.String(), label, "")
				}
			}
		}
	}
	c.primeHook(entity.HookLabelCustom)
	c.primeHook(entity.HookLabelUnknown)
}

// primeHook creates every hook action's series under a hook label at 0, once.
func (c *controller) primeHook(hook string) {
	if _, ok := c.hooksPrimed[hook]; ok {
		return
	}
	c.hooksPrimed[hook] = struct{}{}
	for _, action := range entity.HookActions {
		subs, ok := c.subActions[action]
		if !ok {
			subs = []string{""}
		}
		for _, sub := range subs {
			c.actions.WithLabelValues(action.String(), sub, hook)
		}
	}
}

// notStored are the actions counted on Prometheus only, never written to the
// database: ones so frequent that a row each would outgrow what they tell,
// a failed git sync push, so a stored push is always one that happened, as is
// a stored data import, and an account's deletion, whose row would be the
// account's.
var notStored = map[fmt.Stringer]struct{}{
	entity.ActionHookReceive:   {},
	entity.ActionAccountDelete: {},
	crudSubAction{entity.ActionGitSyncPush, entity.GitSyncPushFailed}:             {},
	crudSubAction{entity.ActionTeamGitSyncPush, entity.GitSyncPushFailed}:         {},
	crudSubAction{entity.ActionAccountImport, entity.AccountImportOutcomeQueued}:  {},
	crudSubAction{entity.ActionAccountImport, entity.AccountImportOutcomeRefused}: {},
	crudSubAction{entity.ActionAccountImport, entity.AccountImportOutcomeFailed}:  {},
}

// crudSubActions are the sub-action labels a CRUD action may be counted
// under; any other is "unknown", so a caller cannot grow the label set.
var crudSubActions = map[entity.Action][]string{
	entity.ActionHookReceive:     entity.HookReceiveOutcomes,
	entity.ActionGitSyncPush:     entity.GitSyncPushOutcomes,
	entity.ActionTeamGitSyncPush: entity.GitSyncPushOutcomes,
	entity.ActionAccountImport:   entity.AccountImportOutcomes,
}

// crudSubAction is the label a CRUD event's sub-action is counted under.
type crudSubAction struct {
	action entity.Action
	name   string
}

func (s crudSubAction) String() string { return s.name }

// crudSub is the label an action's sub-action is counted under: one of its
// sub-actions, else "unknown", so a caller cannot grow the label set.
func (c *controller) crudSub(action entity.Action, name string) crudSubAction {
	if name != "" && !slices.Contains(c.subActions[action], name) {
		name = "unknown"
	}
	return crudSubAction{action, name}
}

// enqueue counts a telemetry row on Prometheus under the action's name and,
// for an MCP call, its tool's, then queues it unless storage is off or the
// action is never stored.
func (c *controller) enqueue(t model.Telemetry, action, tool fmt.Stringer) {
	c.enqueueHook(t, action, tool, "")
}

// enqueueHook is enqueue for an action counted under a hook label too.
func (c *controller) enqueueHook(t model.Telemetry, action, tool fmt.Stringer, hook string) {
	c.count(t, action, tool, hook, true)
}

// count is enqueueHook, storing nothing unless store.
func (c *controller) count(t model.Telemetry, action, tool fmt.Stringer, hook string, store bool) {
	if c.actions != nil {
		if hook != "" {
			c.primeHook(hook)
		}
		c.actions.WithLabelValues(action.String(), tool.String(), hook).Inc()
	}
	_, skip := c.notStored[action]
	_, skipSub := c.notStored[tool]
	if c.skipStorage || skip || skipSub || !store {
		return
	}
	c.queue <- t
}

func (c *controller) Start(ctx context.Context) error {
	// Telemetry never holds the server back: unread, an add-on's counts
	// are stored as unknown until the next start.
	if err := c.registerAddOnActions(ctx); err != nil {
		zlog.Warn().Err(err).Msg("[telemetry] failed to register the add-on actions: their counts are stored as unknown")
	}
	// Subscribe to Topic 0 (CRUD Events)
	crudRes, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return err
	}

	// Subscribe to Topic 2 (MCP Events)
	mcpRes, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicMCP})
	if err != nil {
		return err
	}

	c.wg.Add(1)
	go c.worker()

	zlog.Info().Msg("[telemetry] started controller")

	// Consume CRUD Events
	go func() {
		defer crudRes.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-crudRes.Events:
				if !ok {
					return
				}
				if event, ok := msg.(entity.CRUDEvent); ok {
					c.recordCRUD(event)
				}
			}
		}
	}()

	// Consume MCP Events
	go func() {
		defer mcpRes.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-mcpRes.Events:
				if !ok {
					return
				}
				if event, ok := msg.(mcp.MCPEvent); ok {
					c.recordMCP(event)
				}
			}
		}
	}()

	return nil
}

func (c *controller) recordCRUD(event entity.CRUDEvent) {
	defer recovery.Log("[telemetry] counting an event")
	// A team skill changed by an agent is sent for its team's pages, and is
	// counted already as the skills tool call that made it.
	if event.ResourceType == entity.ResourceTeamSkill && event.Origin == entity.OriginMCP {
		return
	}
	if event.Action == entity.ActionWorkspaceForkMerge {
		c.mergedForks.Store(event.ResourceID, event.WorkspaceID)
	}
	action, ok := crudActionID(event.Action)
	if !ok {
		return
	}
	sub := c.crudSub(event.Action, event.SubAction)
	t := model.Telemetry{
		UserID:      event.UserID,
		WorkspaceID: event.WorkspaceID,
		OccurredAt:  time.Now().Unix(),
		Action:      action,
		Actor:       uint8(event.Actor),
	}
	// An add-on's count is stored as the add-on action it was.
	if event.Action == entity.ActionAddOn {
		t.SubActionID = c.addOnIDs[c.addOnLabels[sub.name]]
	}
	c.count(t, event.Action, sub, hookLabel(event), !event.NotStored)
	// A scheduled task is also a task create.
	if event.Action == entity.ActionTaskFromScheduled {
		c.enqueue(model.Telemetry{
			UserID:      event.UserID,
			WorkspaceID: event.WorkspaceID,
			OccurredAt:  time.Now().Unix(),
			Action:      model.ActionIDTaskCreate,
			Actor:       uint8(event.Actor),
		}, entity.ActionTaskCreate, crudSubAction{})
	}
}

// hookLabel is the hook label a CRUD event is counted under: "" for any but
// a hook action, and "unknown" for a hook action that names no hook.
func hookLabel(event entity.CRUDEvent) string {
	switch {
	case !slices.Contains(entity.HookActions, event.Action):
		return ""
	case event.Hook == "":
		return entity.HookLabelUnknown
	}
	return event.Hook
}

// crudActionID is the stored action a CRUD event is recorded as, and false
// for one that is not recorded.
func crudActionID(a entity.Action) (uint8, bool) {
	var action uint8
	switch a {
	case entity.ActionWorkspaceCreate:
		action = model.ActionIDWorkspaceCreate
	case entity.ActionWorkspaceUpdate:
		action = model.ActionIDWorkspaceUpdate
	case entity.ActionWorkspaceDelete:
		action = model.ActionIDWorkspaceDelete
	case entity.ActionTaskCreate:
		action = model.ActionIDTaskCreate
	case entity.ActionTaskUpdate:
		action = model.ActionIDTaskUpdate
	case entity.ActionTaskDelete:
		action = model.ActionIDTaskDelete
	case entity.ActionMessageCreate:
		action = model.ActionIDMessageCreate
	case entity.ActionMessageUpdate:
		action = model.ActionIDMessageUpdate
	case entity.ActionMessageDelete:
		action = model.ActionIDMessageDelete
	case entity.ActionTaskComplete:
		action = model.ActionIDTaskComplete
	case entity.ActionTaskApproveManual:
		action = model.ActionIDTaskApproveManual
	case entity.ActionTaskFromScheduled:
		action = model.ActionIDTaskFromScheduled
	case entity.ActionTaskRejectManual:
		action = model.ActionIDTaskRejectManual
	case entity.ActionUserCreate:
		action = model.ActionIDUserCreate
	case entity.ActionLocalAITitleGenerate:
		action = model.ActionIDLocalAITitleGenerate
	case entity.ActionLocalAIRecordingEnd:
		action = model.ActionIDLocalAIRecordingEnd
	case entity.ActionUIShortcutUse:
		action = model.ActionIDUIShortcutUse
	case entity.ActionUISearch:
		action = model.ActionIDUISearch
	case entity.ActionUISearchOpen:
		action = model.ActionIDUISearchOpen
	case entity.ActionUICopyLink:
		action = model.ActionIDUICopyLink
	case entity.ActionUICopyMarkdown:
		action = model.ActionIDUICopyMarkdown
	case entity.ActionUITrajectoryView:
		action = model.ActionIDUITrajectoryView
	case entity.ActionUICopyCode:
		action = model.ActionIDUICopyCode
	case entity.ActionUIDictationEnd:
		action = model.ActionIDUIDictationEnd
	case entity.ActionAgentModelSelect:
		action = model.ActionIDAgentModelSelect
	case entity.ActionMachineAdd:
		action = model.ActionIDMachineAdd
	case entity.ActionMachineRemove:
		action = model.ActionIDMachineRemove
	case entity.ActionMachineDisable:
		action = model.ActionIDMachineDisable
	case entity.ActionMachineSessionCreate:
		action = model.ActionIDMachineSessionCreate
	case entity.ActionMachineSessionOpen:
		action = model.ActionIDMachineSessionOpen
	case entity.ActionMachineSessionClose:
		action = model.ActionIDMachineSessionClose
	case entity.ActionMachineTerminalOpen:
		action = model.ActionIDMachineTerminalOpen
	case entity.ActionMachineTerminalClose:
		action = model.ActionIDMachineTerminalClose
	case entity.ActionMachineEnable:
		action = model.ActionIDMachineEnable
	case entity.ActionMachineSessionKill:
		action = model.ActionIDMachineSessionKill
	case entity.ActionMachineEnrolCodeCreate:
		action = model.ActionIDMachineEnrolCodeCreate
	case entity.ActionMachineRestart:
		action = model.ActionIDMachineRestart
	case entity.ActionMachineUpdate:
		action = model.ActionIDMachineUpdate
	case entity.ActionMachineCustomAgentSave:
		action = model.ActionIDMachineCustomAgentSave
	case entity.ActionMachineCustomAgentRemove:
		action = model.ActionIDMachineCustomAgentRemove
	case entity.ActionMachineAcpGatewaySet:
		action = model.ActionIDMachineAcpGatewaySet
	case entity.ActionAddOn:
		action = model.ActionIDAddOn
	case entity.ActionAgentConcurrencySelect:
		action = model.ActionIDAgentConcurrencySelect
	case entity.ActionAgentLaunchClaudeCode:
		action = model.ActionIDAgentLaunchClaudeCode
	case entity.ActionAgentLaunchACPGateway:
		action = model.ActionIDAgentLaunchACPGateway
	case entity.ActionSkillImport:
		action = model.ActionIDSkillImport
	case entity.ActionSkillView:
		action = model.ActionIDSkillView
	case entity.ActionSkillSearch:
		action = model.ActionIDSkillSearch
	case entity.ActionTaskFork:
		action = model.ActionIDTaskFork
	case entity.ActionSiteShare:
		action = model.ActionIDSiteShare
	case entity.ActionSiteUnshare:
		action = model.ActionIDSiteUnshare
	case entity.ActionWorkspaceForkCreate:
		action = model.ActionIDWorkspaceForkCreate
	case entity.ActionWorkspaceForkMerge:
		action = model.ActionIDWorkspaceForkMerge
	case entity.ActionUISpinUp:
		action = model.ActionIDUISpinUp
	case entity.ActionUISidePanelOpen:
		action = model.ActionIDUISidePanelOpen
	case entity.ActionUISidePanelLink:
		action = model.ActionIDUISidePanelLink
	case entity.ActionOAuthConsentAllow:
		action = model.ActionIDOAuthConsentAllow
	case entity.ActionOAuthConsentDeny:
		action = model.ActionIDOAuthConsentDeny
	case entity.ActionTaskTitleUpdate:
		action = model.ActionIDTaskTitleUpdate
	case entity.ActionSkillEnable:
		action = model.ActionIDSkillEnable
	case entity.ActionSkillDisable:
		action = model.ActionIDSkillDisable
	case entity.ActionUIMessageReact:
		action = model.ActionIDUIMessageReact
	case entity.ActionUIAcpAgentPick:
		action = model.ActionIDUIAcpAgentPick
	case entity.ActionPanoCreate:
		action = model.ActionIDPanoCreate
	case entity.ActionPanoUpdate:
		action = model.ActionIDPanoUpdate
	case entity.ActionPanoDelete:
		action = model.ActionIDPanoDelete
	case entity.ActionPanoComment:
		action = model.ActionIDPanoComment
	case entity.ActionPanoAttach:
		action = model.ActionIDPanoAttach
	case entity.ActionPanoLink:
		action = model.ActionIDPanoLink
	case entity.ActionACPV1Connect:
		action = model.ActionIDACPV1Connect
	case entity.ActionACPV1Turn:
		action = model.ActionIDACPV1Turn
	case entity.ActionAgentLaunchACPNativeV1:
		action = model.ActionIDAgentLaunchACPNativeV1
	case entity.ActionAgentLaunchACPNativeV2:
		action = model.ActionIDAgentLaunchACPNativeV2
	case entity.ActionAgentEffortSelect:
		action = model.ActionIDAgentEffortSelect
	case entity.ActionACPV1Logout:
		action = model.ActionIDACPV1Logout
	case entity.ActionWorkspaceResetID:
		action = model.ActionIDWorkspaceResetID
	case entity.ActionUIPlanComment:
		action = model.ActionIDUIPlanComment
	case entity.ActionUITaskLinkOpen:
		action = model.ActionIDUITaskLinkOpen
	case entity.ActionUIOverviewTaskOpen:
		action = model.ActionIDUIOverviewTaskOpen
	case entity.ActionOAuthConsentAllowReadOnly:
		action = model.ActionIDOAuthConsentAllowReadOnly
	case entity.ActionHookRegister:
		action = model.ActionIDHookRegister
	case entity.ActionHookReceive:
		action = model.ActionIDHookReceive
	case entity.ActionHookReject:
		action = model.ActionIDHookReject
	case entity.ActionHookPublish:
		action = model.ActionIDHookPublish
	case entity.ActionTeamCreate:
		action = model.ActionIDTeamCreate
	case entity.ActionTeamInvite:
		action = model.ActionIDTeamInvite
	case entity.ActionTeamJoin:
		action = model.ActionIDTeamJoin
	case entity.ActionWorkspaceShare:
		action = model.ActionIDWorkspaceShare
	case entity.ActionPanoShare:
		action = model.ActionIDPanoShare
	case entity.ActionTeamTaskClone:
		action = model.ActionIDTeamTaskClone
	case entity.ActionTeamMemorySave:
		action = model.ActionIDTeamMemorySave
	case entity.ActionTeamSkillAdd:
		action = model.ActionIDTeamSkillAdd
	case entity.ActionTeammateMemoryInclude:
		action = model.ActionIDTeammateMemoryInclude
	case entity.ActionTeammateMemoryExclude:
		action = model.ActionIDTeammateMemoryExclude
	case entity.ActionTeammateMemoryView:
		action = model.ActionIDTeammateMemoryView
	case entity.ActionTeamSkillCreate:
		action = model.ActionIDTeamSkillCreate
	case entity.ActionTeamSkillDelete:
		action = model.ActionIDTeamSkillDelete
	case entity.ActionTeamSkillGive:
		action = model.ActionIDTeamSkillGive
	case entity.ActionTeamSkillOptIn:
		action = model.ActionIDTeamSkillOptIn
	case entity.ActionTeamSkillOptOut:
		action = model.ActionIDTeamSkillOptOut
	case entity.ActionUserSignIn:
		action = model.ActionIDUserSignIn
	case entity.ActionUserSignOut:
		action = model.ActionIDUserSignOut
	case entity.ActionPresetCreate:
		action = model.ActionIDPresetCreate
	case entity.ActionPresetDelete:
		action = model.ActionIDPresetDelete
	case entity.ActionUIPresetInsert:
		action = model.ActionIDUIPresetInsert
	case entity.ActionMachineSessionLimitSet:
		action = model.ActionIDMachineSessionLimitSet
	case entity.ActionTeamInviteEmailSent:
		action = model.ActionIDTeamInviteEmailSent
	case entity.ActionTeamInviteEmailFailed:
		action = model.ActionIDTeamInviteEmailFailed
	case entity.ActionTeamInviteRevoke:
		action = model.ActionIDTeamInviteRevoke
	case entity.ActionTeamInviteDecline:
		action = model.ActionIDTeamInviteDecline
	case entity.ActionTeamInviteExpire:
		action = model.ActionIDTeamInviteExpire
	case entity.ActionUIAutoscrollPause:
		action = model.ActionIDUIAutoscrollPause
	case entity.ActionA2UIReply:
		action = model.ActionIDA2UIReply
	case entity.ActionA2UIAction:
		action = model.ActionIDA2UIAction
	case entity.ActionA2UIElicit:
		action = model.ActionIDA2UIElicit
	case entity.ActionA2UIUpdate:
		action = model.ActionIDA2UIUpdate
	case entity.ActionA2UISlack:
		action = model.ActionIDA2UISlack
	case entity.ActionA2UIResource:
		action = model.ActionIDA2UIResource
	case entity.ActionA2UIChart:
		action = model.ActionIDA2UIChart
	case entity.ActionA2UIProgress:
		action = model.ActionIDA2UIProgress
	case entity.ActionPresetUpdate:
		action = model.ActionIDPresetUpdate
	case entity.ActionUISelectionQuote:
		action = model.ActionIDUISelectionQuote
	case entity.ActionUISelectionCopy:
		action = model.ActionIDUISelectionCopy
	case entity.ActionMachineSessionResume:
		action = model.ActionIDMachineSessionResume
	case entity.ActionMachineSessionRefuse:
		action = model.ActionIDMachineSessionRefuse
	case entity.ActionAccountSettingsUpdate:
		action = model.ActionIDAccountSettingsUpdate
	case entity.ActionAccountExport:
		action = model.ActionIDAccountExport
	case entity.ActionAccountImport:
		action = model.ActionIDAccountImport
	case entity.ActionTaskBlockersUpdate:
		action = model.ActionIDTaskBlockersUpdate
	case entity.ActionAccountDelete:
		action = model.ActionIDAccountDelete
	case entity.ActionUISessionRestart:
		action = model.ActionIDUISessionRestart
	case entity.ActionTeamWorkspaceTextsSave:
		action = model.ActionIDTeamWorkspaceTextsSave
	case entity.ActionGitSyncSave:
		action = model.ActionIDGitSyncSave
	case entity.ActionGitSyncPush:
		action = model.ActionIDGitSyncPush
	case entity.ActionTeamGitSyncSave:
		action = model.ActionIDTeamGitSyncSave
	case entity.ActionTeamGitSyncPush:
		action = model.ActionIDTeamGitSyncPush
	case entity.ActionACPV1SessionRestore:
		action = model.ActionIDACPV1SessionRestore
	case entity.ActionACPV1SessionRestoreFail:
		action = model.ActionIDACPV1SessionRestoreFail
	case entity.ActionACPV1SessionRestart:
		action = model.ActionIDACPV1SessionRestart
	case entity.ActionACPV1TurnStreamed:
		action = model.ActionIDACPV1TurnStreamed
	case entity.ActionUIToolActivityInspect:
		action = model.ActionIDUIToolActivityInspect
	case entity.ActionUIToolActivityVisibility:
		action = model.ActionIDUIToolActivityVisibility
	case entity.ActionSessionAsking:
		action = model.ActionIDSessionAsking
	case entity.ActionUIIssueReport:
		action = model.ActionIDUIIssueReport
	case entity.ActionAgentModeSelect:
		action = model.ActionIDAgentModeSelect
	case entity.ActionMessageSendHeld:
		action = model.ActionIDMessageSendHeld
	case entity.ActionACPV1TurnTakeOver:
		action = model.ActionIDACPV1TurnTakeOver
	default:
		return 0, false
	}
	return action, true
}

// subActionIDByToolName maps every tool/resource/prompt name either MCP
// server can emit as MCPEvent.ToolName to the model.SubActionID that records
// which one it was. Resources and prompts keep the "resource:"/"prompt:"
// prefix emitTelemetry gives them, so this map's keys are exactly what
// ToolName carries on the wire.
//
// sub_action_test.go checks this against the tools/resources/prompts each
// live server actually registers, so a new one left out here fails that test
// instead of silently recording SubActionIDUnknown.
var subActionIDByToolName = map[string]uint8{
	"createEnrolmentCode":     model.SubActionIDMCPCreateEnrolmentCode,
	"createEvent":             model.SubActionIDMCPCreateEvent,
	"createEventTrigger":      model.SubActionIDMCPCreateEventTrigger,
	"callSiteTool":            model.SubActionIDMCPCallSiteTool,
	"createTask":              model.SubActionIDMCPCreateTask,
	"createWorkflow":          model.SubActionIDMCPCreateWorkflow,
	"createWorkflowStep":      model.SubActionIDMCPCreateWorkflowStep,
	"createWorkspace":         model.SubActionIDMCPCreateWorkspace,
	"deleteEvent":             model.SubActionIDMCPDeleteEvent,
	"deleteEventTrigger":      model.SubActionIDMCPDeleteEventTrigger,
	"deleteMemory":            model.SubActionIDMCPDeleteMemory,
	"deleteSkill":             model.SubActionIDMCPDeleteSkill,
	"deleteTask":              model.SubActionIDMCPDeleteTask,
	"deleteWorkflow":          model.SubActionIDMCPDeleteWorkflow,
	"deleteWorkflowStep":      model.SubActionIDMCPDeleteWorkflowStep,
	"elicit":                  model.SubActionIDMCPElicit,
	"forkWorkspace":           model.SubActionIDMCPForkWorkspace,
	"getAttachment":           model.SubActionIDMCPGetAttachment,
	"getEvent":                model.SubActionIDMCPGetEvent,
	"getEventTrigger":         model.SubActionIDMCPGetEventTrigger,
	"getMemory":               model.SubActionIDMCPGetMemory,
	"getSkill":                model.SubActionIDMCPGetSkill,
	"getTask":                 model.SubActionIDMCPGetTask,
	"getTaskMessages":         model.SubActionIDMCPGetTaskMessages,
	"taskChanges":             model.SubActionIDMCPTaskChanges,
	"followUpTask":            model.SubActionIDMCPFollowUpTask,
	"updateTaskBody":          model.SubActionIDMCPUpdateTaskBody,
	"updateBlockerTaskIds":    model.SubActionIDMCPUpdateBlockerTaskIDs,
	"getWorkflow":             model.SubActionIDMCPGetWorkflow,
	"getWorkflowText":         model.SubActionIDMCPGetWorkflowText,
	"getWorkspace":            model.SubActionIDMCPGetWorkspace,
	"getWorkspaceStats":       model.SubActionIDMCPGetWorkspaceStats,
	"launchAgent":             model.SubActionIDMCPLaunchAgent,
	"listAllTasks":            model.SubActionIDMCPListAllTasks,
	"listEvents":              model.SubActionIDMCPListEvents,
	"listEventTasks":          model.SubActionIDMCPListEventTasks,
	"listEventTriggers":       model.SubActionIDMCPListEventTriggers,
	"listMachines":            model.SubActionIDMCPListMachines,
	"listMemories":            model.SubActionIDMCPListMemories,
	"listSiteTools":           model.SubActionIDMCPListSiteTools,
	"getSiteToolDefinition":   model.SubActionIDMCPGetSiteToolDefinition,
	"searchSkills":            model.SubActionIDMCPSearchSkills,
	"listTasks":               model.SubActionIDMCPListTasks,
	"listWorkflows":           model.SubActionIDMCPListWorkflows,
	"listWorkflowSteps":       model.SubActionIDMCPListWorkflowSteps,
	"listWorkflowTasks":       model.SubActionIDMCPListWorkflowTasks,
	"listWorkspaces":          model.SubActionIDMCPListWorkspaces,
	"loadMemory":              model.SubActionIDMCPLoadMemory,
	"loadSkill":               model.SubActionIDMCPLoadSkill,
	"mergeFork":               model.SubActionIDMCPMergeFork,
	"publishEvent":            model.SubActionIDMCPPublishEvent,
	"replaceWorkflowFromText": model.SubActionIDMCPReplaceWorkflowFromText,
	"reply":                   model.SubActionIDMCPReply,
	"replyToTask":             model.SubActionIDMCPReplyToTask,
	"respondToTask":           model.SubActionIDMCPRespondToTask,
	"saveMemory":              model.SubActionIDMCPSaveMemory,
	"saveSkill":               model.SubActionIDMCPSaveSkill,
	"pano":                    model.SubActionIDMCPPano,
	"task":                    model.SubActionIDMCPTask,
	"workspace":               model.SubActionIDMCPWorkspace,
	"memory":                  model.SubActionIDMCPMemory,
	"skills":                  model.SubActionIDMCPSkills,
	"siteTools":               model.SubActionIDMCPSiteTools,
	"events":                  model.SubActionIDMCPEvents,
	"workflows":               model.SubActionIDMCPWorkflows,
	"machines":                model.SubActionIDMCPMachines,
	"help":                    model.SubActionIDMCPHelp,
	"stopAgent":               model.SubActionIDMCPStopAgent,
	"restartAgent":            model.SubActionIDMCPRestartAgent,
	"updateEvent":             model.SubActionIDMCPUpdateEvent,
	"updateEventTrigger":      model.SubActionIDMCPUpdateEventTrigger,
	"updateScheduledTask":     model.SubActionIDMCPUpdateScheduledTask,
	"updateTaskAllowAll":      model.SubActionIDMCPUpdateTaskAllowAll,
	"updateTaskAssignee":      model.SubActionIDMCPUpdateTaskAssignee,
	"updateTaskOrder":         model.SubActionIDMCPUpdateTaskOrder,
	"updateTaskStatus":        model.SubActionIDMCPUpdateTaskStatus,
	"updateWorkflow":          model.SubActionIDMCPUpdateWorkflow,
	"updateWorkspace":         model.SubActionIDMCPUpdateWorkspace,

	"resource:new-workspace-guide":  model.SubActionIDMCPResourceNewWorkspaceGuide,
	"resource:agentrqd-setup-guide": model.SubActionIDMCPResourceAgentrqdSetupGuide,
	"resource:task":                 model.SubActionIDMCPResourceTask,
	"resource:workspace-tasks":      model.SubActionIDMCPResourceWorkspaceTasks,
	"resource:delegated-tasks":      model.SubActionIDMCPResourceDelegatedTasks,
	"subscriptions/listen":          model.SubActionIDMCPSubscriptionsListen,
	"resource:agentrq":              model.SubActionIDMCPResourceAgentrqSkill,
	"resource:agentrq-handoff":      model.SubActionIDMCPResourceHandoffSkill,
	"skills/list":                   model.SubActionIDMCPSkillsList,
	"skills/get":                    model.SubActionIDMCPSkillsGet,
	"resources/directory/read":      model.SubActionIDMCPDirectoryRead,

	"prompt:new-workspace":    model.SubActionIDMCPPromptNewWorkspace,
	"prompt:setup-agentrqd":   model.SubActionIDMCPPromptSetupAgentrqd,
	"prompt:workspace-status": model.SubActionIDMCPPromptWorkspaceStatus,
}

func (c *controller) recordMCP(event mcp.MCPEvent) {
	defer recovery.Log("[telemetry] counting an MCP call")
	var action mcpAction
	switch event.Action {
	case mcp.ActionMCPToolCall:
		action = mcpAction(model.ActionIDMCPToolCall)
	case mcp.ActionMCPMethodCall:
		action = mcpAction(model.ActionIDMCPMethodCall)
	case mcp.ActionMCPToolCallError:
		action = mcpAction(model.ActionIDMCPToolCallError)
	case mcp.ActionMCPAgentToolCallFail:
		action = mcpAction(model.ActionIDAgentToolCallFail)
	case mcp.ActionMCPConnect:
		action = mcpAction(model.ActionIDMCPConnect)
	case mcp.ActionMCPInitialize:
		action = mcpAction(model.ActionIDMCPInitialize)
	case mcp.ActionMCPReconnect:
		action = mcpAction(model.ActionIDMCPReconnect)
	case mcp.ActionMCPClearContext:
		action = mcpAction(model.ActionIDMCPClearContext)
	case mcp.ActionMCPPlanUpdate:
		action = mcpAction(model.ActionIDMCPPlanUpdate)
	case mcp.ActionMCPNotification:
		switch event.Method {
		case "permission_manual_allow":
			action = mcpAction(model.ActionIDMCPPermissionManual)
		case "permission_auto_allow":
			action = mcpAction(model.ActionIDMCPPermissionAuto)
		case "permission_manual_deny":
			action = mcpAction(model.ActionIDMCPPermissionDeny)
		case "permission_extension_allow":
			action = mcpAction(model.ActionIDMCPPermissionExtensionAllow)
		case "permission_extension_deny":
			action = mcpAction(model.ActionIDMCPPermissionExtensionDeny)
		default:
			return
		}
	default:
		return
	}

	var tool fmt.Stringer = mcpTool("")
	var sub uint8
	if action.named() {
		tool, sub = c.toolOf(event.ToolName)
	}

	c.recordMCPClient(event.ClientID, event.ClientName, event.ClientVersion)

	c.enqueue(model.Telemetry{
		UserID:      event.UserID,
		WorkspaceID: event.WorkspaceID,
		OccurredAt:  time.Now().Unix(),
		Action:      uint8(action),
		Actor:       uint8(event.Actor),
		ClientID:    event.ClientID,
		SubActionID: sub,
	}, action, tool)
}

// toolOf is the label an MCP call naming name is counted under, and the
// sub-action it is stored as: an add-on's tool is stored as one, and only
// its label says which.
func (c *controller) toolOf(name string) (fmt.Stringer, uint8) {
	if label, ok := c.addOnTools[name]; ok {
		return addOnToolLabel(label), model.SubActionIDMCPAddOnTool
	}
	return mcpTool(name), subActionIDByToolName[name]
}

// addOnToolLabel is an add-on tool's label, <add-on>.<tool>.
type addOnToolLabel string

func (l addOnToolLabel) String() string { return string(l) }

// mcpAction is a stored MCP telemetry action; its String is the name
// Prometheus counts it under.
type mcpAction uint8

func (a mcpAction) String() string {
	switch uint8(a) {
	case model.ActionIDMCPToolCall:
		return "mcp_tool_call"
	case model.ActionIDMCPMethodCall:
		return "mcp_method_call"
	case model.ActionIDMCPConnect:
		return "mcp_connect"
	case model.ActionIDMCPInitialize:
		return "mcp_initialize"
	case model.ActionIDMCPReconnect:
		return "mcp_reconnect"
	case model.ActionIDMCPClearContext:
		return "mcp_clear_context"
	case model.ActionIDMCPPlanUpdate:
		return "mcp_plan_update"
	case model.ActionIDMCPToolCallError:
		return "mcp_tool_call_error"
	case model.ActionIDAgentToolCallFail:
		return "agent_tool_call_fail"
	case model.ActionIDMCPPermissionManual:
		return "mcp_permission_manual"
	case model.ActionIDMCPPermissionAuto:
		return "mcp_permission_auto"
	case model.ActionIDMCPPermissionDeny:
		return "mcp_permission_deny"
	case model.ActionIDMCPPermissionExtensionAllow:
		return "mcp_permission_extension_allow"
	case model.ActionIDMCPPermissionExtensionDeny:
		return "mcp_permission_extension_deny"
	}
	return "unknown"
}

// named is whether the action is counted by the tool, resource or prompt
// it called.
func (a mcpAction) named() bool {
	switch uint8(a) {
	case model.ActionIDMCPToolCall, model.ActionIDMCPToolCallError, model.ActionIDMCPMethodCall:
		return true
	}
	return false
}

// mcpTool is the tool, resource or prompt an MCP call named, empty for any
// other action. Its String is "unknown" for a name not in
// subActionIDByToolName, so a caller cannot grow the label set by inventing
// names.
type mcpTool string

func (t mcpTool) String() string {
	if _, ok := subActionIDByToolName[string(t)]; t != "" && !ok {
		return "unknown"
	}
	return string(t)
}

// recordMCPClient upserts a lookup row for a newly-seen MCP client identity so
// Telemetry.ClientID can reference "which agent" without repeating the raw
// name/version on every row. A cache of already-persisted IDs keeps this from
// hitting the DB on every single event once a client has been seen once.
func (c *controller) recordMCPClient(id int64, name, version string) {
	if id == 0 || c.skipStorage {
		return
	}

	c.seenClientsMu.Lock()
	_, known := c.seenClients[id]
	c.seenClientsMu.Unlock()
	if known {
		return
	}

	err := c.repo.AddMCPClient(context.Background(), model.MCPClient{
		ID:      id,
		Name:    column.Fit(name, 255),
		Version: column.Fit(version, 64),
	})
	if err != nil {
		zlog.Error().Err(err).Int64("client_id", id).Msg("[telemetry] failed to record mcp client")
		return
	}

	c.seenClientsMu.Lock()
	c.seenClients[id] = struct{}{}
	c.seenClientsMu.Unlock()
}

func (c *controller) worker() {
	defer c.wg.Done()

	buffer := make([]model.Telemetry, 0, c.batchSize)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	flush := func() {
		if len(buffer) == 0 {
			return
		}
		c.write(buffer)
		buffer = buffer[:0]
	}

	// drain takes in what is still queued.
	drain := func() {
		for {
			select {
			case record := <-c.queue:
				buffer = append(buffer, record)
			default:
				return
			}
		}
	}

	for {
		select {
		case done := <-c.flushNow:
			drain()
			flush()
			close(done)
		case record := <-c.queue:
			buffer = append(buffer, record)
			if len(buffer) >= c.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-c.stop:
			// Drain anything still queued so a shutdown flush loses nothing, then flush.
			drain()
			flush()
			return
		}
	}
}

// write stores a batch. One that panics is dropped, not tried again for ever.
func (c *controller) write(batch []model.Telemetry) {
	defer recovery.Log("[telemetry] writing a batch")
	c.countForParents(context.Background(), batch)
	if err := c.repo.AddRecords(context.Background(), batch); err != nil {
		zlog.Error().Err(err).Msg("[telemetry] flush error")
	}
}

// countForParents counts for its parent what happened in a fork, which has no
// statistics of its own. Every record passes here, so forks are read once a
// batch, and not kept: a parent's id can be reset. When they cannot be read
// the batch is stored as it came, and the next start moves it.
func (c *controller) countForParents(ctx context.Context, batch []model.Telemetry) {
	seen := map[int64]struct{}{}
	for _, t := range batch {
		if t.WorkspaceID != 0 {
			seen[t.WorkspaceID] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return
	}
	parents, err := c.repo.ForkParents(ctx, slices.Collect(maps.Keys(seen)))
	if err != nil {
		zlog.Warn().Err(err).Msg("[telemetry] failed to read which workspaces are forks")
	}
	for i, t := range batch {
		if parent, ok := parents[t.WorkspaceID]; ok {
			batch[i].WorkspaceID = parent
		} else if parent, ok := c.mergedForks.Load(t.WorkspaceID); ok {
			batch[i].WorkspaceID = parent.(int64)
		}
	}
}

func (c *controller) Flush() {
	done := make(chan struct{})
	select {
	case c.flushNow <- done:
		<-done
	case <-c.stop:
	}
}

// Close stops the worker, draining and flushing any buffered telemetry so shutdown does
// not drop up to a batch interval of events. It is idempotent.
func (c *controller) Close() {
	c.closeOnce.Do(func() { close(c.stop) })
	c.wg.Wait()
}

// addOnActionPrefix starts an add-on action's name in the registry:
// addon.<add-on>.<action>.
const addOnActionPrefix = "addon."

// registerAddOnActions gives every add-on action an id in the registry, one
// never given before, and reads them all: an action already there keeps its
// own, and one no add-on lists any more keeps its id for good. Instances
// starting together may race for an id: each takes what it can and reads
// again until every action has one. Past the last id an action is stored as
// unknown. With no database, or storage off, nothing is stored to name.
func (c *controller) registerAddOnActions(ctx context.Context) error {
	c.addOnIDs = map[string]uint8{}
	if c.repo == nil || c.skipStorage {
		return nil
	}
	var labels []string
	for _, l := range c.addOnLabels {
		if !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	slices.Sort(labels)
	for range 5 {
		rows, err := c.repo.AddOnActions(ctx)
		if err != nil {
			return err
		}
		next := 1
		for _, r := range rows {
			if strings.HasPrefix(r.Name, addOnActionPrefix) {
				c.addOnIDs[strings.TrimPrefix(r.Name, addOnActionPrefix)] = r.ID
			}
			next = max(next, int(r.ID)+1)
		}
		var missing []model.TelemetryAddOnAction
		for _, l := range labels {
			if _, ok := c.addOnIDs[l]; ok {
				continue
			}
			if next > math.MaxUint8 {
				zlog.Warn().Str("action", l).Msg("[telemetry] no id is left for an add-on action: it is stored as unknown")
				continue
			}
			missing = append(missing, model.TelemetryAddOnAction{ID: uint8(next), Name: addOnActionPrefix + l})
			next++
		}
		if len(missing) == 0 {
			return nil
		}
		if err := c.repo.AddAddOnActions(ctx, missing); err != nil {
			return err
		}
	}
	return nil
}
