// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func promController(t *testing.T) (*controller, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	return New(Params{Registerer: reg}).(*controller), reg
}

func countOf(c *controller, action, subAction string) float64 {
	return hookCountOf(c, action, subAction, "")
}

func hookCountOf(c *controller, action, subAction, hook string) float64 {
	return testutil.ToFloat64(c.actions.WithLabelValues(action, subAction, hook))
}

// Without a registerer nothing is counted, and recording still queues.
func TestPrometheus_OffCountsNothing(t *testing.T) {
	c := New(Params{}).(*controller)
	if c.actions != nil {
		t.Fatal("actions counter exists with prometheus off")
	}
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskCreate})
	if got := len(queued(c)); got != 1 {
		t.Fatalf("queued %d rows, want 1", got)
	}
}

// Every CRUD action that is stored is counted under its real name, never
// "unknown", so a new action left out of Action.String() fails here.
func TestPrometheus_CRUDActionsUseTheirNames(t *testing.T) {
	c, reg := promController(t)
	for a := 0; a < 256; a++ {
		action := entity.Action(a)
		before := len(c.queue)
		c.recordCRUD(entity.CRUDEvent{Action: action})
		rows := len(c.queue) - before
		if rows == 0 {
			continue
		}
		if action.String() == "unknown" {
			t.Errorf("action %d is stored but has no name", a)
		}
		hook := ""
		if slices.Contains(entity.HookActions, action) {
			hook = entity.HookLabelUnknown
		}
		if got := hookCountOf(c, action.String(), "", hook); got != 1 {
			t.Errorf("%s counted %v, want 1", action, got)
		}
	}
	// A scheduled task is also a task create.
	if got := countOf(c, "task_create", ""); got != 2 {
		t.Errorf("task_create counted %v, want 2 (its own and the scheduled one's)", got)
	}
	if got := countOf(c, "unknown", ""); got != 0 {
		t.Errorf("unknown counted %v", got)
	}
	if n, err := testutil.GatherAndCount(reg, "agentrq_telemetry_actions_total"); err != nil || n == 0 {
		t.Fatalf("registry gathered %d series, err %v", n, err)
	}
}

// total sums every series of the actions counter.
func total(t *testing.T, reg *prometheus.Registry) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, f := range families {
		if f.GetName() != "agentrq_telemetry_actions_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			sum += m.GetCounter().GetValue()
		}
	}
	return sum
}

// series reads every action/sub_action series the registry holds, with its
// value, for no hook.
func series(t *testing.T, reg *prometheus.Registry) map[[2]string]float64 {
	t.Helper()
	out := map[[2]string]float64{}
	for k, v := range hookSeries(t, reg) {
		if k[2] == "" {
			out[[2]string{k[0], k[1]}] = v
		}
	}
	return out
}

// hookSeries reads every action/sub_action/hook series the registry holds,
// with its value.
func hookSeries(t *testing.T, reg *prometheus.Registry) map[[3]string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[[3]string]float64{}
	for _, f := range families {
		if f.GetName() != "agentrq_telemetry_actions_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			var key [3]string
			for _, l := range m.GetLabel() {
				switch l.GetName() {
				case "action":
					key[0] = l.GetValue()
				case "sub_action":
					key[1] = l.GetValue()
				case "hook":
					key[2] = l.GetValue()
				}
			}
			out[key] = m.GetCounter().GetValue()
		}
	}
	return out
}

// Every series exists at 0 before its first event, so increase() and rate()
// see that event rather than a series born at 1.
func TestPrometheus_SeriesStartAtZero(t *testing.T) {
	_, reg := promController(t)
	got := series(t, reg)
	for _, key := range [][2]string{
		{"team_create", ""},
		{"team_join", ""},
		{"user_signout", ""},
		{"pano_share", ""},
		{"team_skill_opt_in", ""},
		{"task_from_scheduled", ""},
		{"mcp_permission_deny", ""},
		{"mcp_connect", ""},
		{"agent_tool_call_fail", ""},
		{"mcp_tool_call", "getTask"},
		{"mcp_tool_call_error", "pano"},
		{"mcp_method_call", "resource:task"},
		{"mcp_method_call", "prompt:new-workspace"},
		{"mcp_method_call", "skills/list"},
	} {
		v, ok := got[key]
		if !ok {
			t.Errorf("%s/%q has no series", key[0], key[1])
		} else if v != 0 {
			t.Errorf("%s/%q starts at %v, want 0", key[0], key[1], v)
		}
	}
	// Tools are only tool calls, resources and prompts only method calls, and
	// a call by tool is never primed without one.
	for _, key := range [][2]string{
		{"mcp_tool_call", "resource:task"},
		{"mcp_tool_call_error", "prompt:new-workspace"},
		{"mcp_method_call", "getTask"},
		{"mcp_tool_call", ""},
		{"mcp_method_call", ""},
		{"unknown", ""},
		{"hook_receive", ""},
		{"git_sync_push", ""},
		{"team_git_sync_push", ""},
	} {
		if _, ok := got[key]; ok {
			t.Errorf("%s/%q is primed, want no series", key[0], key[1])
		}
	}
	// Every action recordCRUD counts, and every tool and method, is primed;
	// a hook action only under a hook.
	all := hookSeries(t, reg)
	for a := 0; a < 256; a++ {
		if _, ok := crudActionID(entity.Action(a)); ok {
			subs, ok := crudSubActions[entity.Action(a)]
			if !ok {
				subs = []string{""}
			}
			hooks := []string{""}
			if slices.Contains(entity.HookActions, entity.Action(a)) {
				hooks = []string{entity.HookLabelCustom, entity.HookLabelUnknown}
				if _, ok := got[[2]string{entity.Action(a).String(), subs[0]}]; ok {
					t.Errorf("%s is primed with no hook", entity.Action(a))
				}
			}
			for _, sub := range subs {
				for _, hook := range hooks {
					if _, ok := all[[3]string{entity.Action(a).String(), sub, hook}]; !ok {
						t.Errorf("%s/%q/%q has no series", entity.Action(a), sub, hook)
					}
				}
			}
		}
	}
	for name := range subActionIDByToolName {
		_, asTool := got[[2]string{"mcp_tool_call", name}]
		_, asMethod := got[[2]string{"mcp_method_call", name}]
		if asTool == asMethod {
			t.Errorf("%s primed as tool %v, as method %v; want exactly one", name, asTool, asMethod)
		}
	}
	if sum := total(t, reg); sum != 0 {
		t.Fatalf("primed series sum to %v, want 0", sum)
	}
}

// A team skill an agent changed is not stored, so it is not counted either.
func TestPrometheus_SkippedCRUDIsNotCounted(t *testing.T) {
	c, reg := promController(t)
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTeamSkillAdd, ResourceType: entity.ResourceTeamSkill, Origin: entity.OriginMCP})
	if got := total(t, reg); got != 0 {
		t.Fatalf("counted %v, want 0", got)
	}
}

func TestPrometheus_MCPActionsUseTheirNames(t *testing.T) {
	c, reg := promController(t)
	for _, tc := range []struct {
		event     mcp.MCPEvent
		action    string
		subAction string
	}{
		{mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "getTask"}, "mcp_tool_call", "getTask"},
		{mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "noSuchTool"}, "mcp_tool_call", "unknown"},
		{mcp.MCPEvent{Action: mcp.ActionMCPMethodCall, ToolName: "resource:task"}, "mcp_method_call", "resource:task"},
		{mcp.MCPEvent{Action: mcp.ActionMCPMethodCall, ToolName: "resource:made-up"}, "mcp_method_call", "unknown"},
		{mcp.MCPEvent{Action: mcp.ActionMCPConnect}, "mcp_connect", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPInitialize}, "mcp_initialize", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPReconnect}, "mcp_reconnect", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPClearContext}, "mcp_clear_context", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPPlanUpdate}, "mcp_plan_update", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPToolCallError, ToolName: "getTask"}, "mcp_tool_call_error", "getTask"},
		{mcp.MCPEvent{Action: mcp.ActionMCPToolCallError, ToolName: "noSuchTool"}, "mcp_tool_call_error", "unknown"},
		{mcp.MCPEvent{Action: mcp.ActionMCPAgentToolCallFail}, "agent_tool_call_fail", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_manual_allow"}, "mcp_permission_manual", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_auto_allow"}, "mcp_permission_auto", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_manual_deny"}, "mcp_permission_deny", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_extension_allow"}, "mcp_permission_extension_allow", ""},
		{mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_extension_deny"}, "mcp_permission_extension_deny", ""},
	} {
		c.recordMCP(tc.event)
		if got := countOf(c, tc.action, tc.subAction); got != 1 {
			t.Errorf("%s/%s counted %v, want 1", tc.action, tc.subAction, got)
		}
	}
	// Events that store nothing count nothing.
	c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPNotification, Method: "permission_request"})
	c.recordMCP(mcp.MCPEvent{Action: mcp.Action(255)})
	if got := total(t, reg); got != 17 {
		t.Fatalf("counted %v, want 17", got)
	}
}

// Only MCP actions have an MCP name; an empty tool is no tool at all.
func TestPrometheus_StringersFallBack(t *testing.T) {
	if got := mcpAction(model.ActionIDTaskCreate).String(); got != "unknown" {
		t.Errorf("mcpAction(task create) = %q, want unknown", got)
	}
	if got := mcpTool("").String(); got != "" {
		t.Errorf("mcpTool(\"\") = %q, want empty", got)
	}
}

// With storage off every action is still counted, and nothing is queued or
// written: the controller has no database to write to here.
func TestPrometheus_SkipStorageStillCounts(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := New(Params{Registerer: reg, SkipStorage: true}).(*controller)
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskCreate})
	c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "getTask", ClientID: 7, ClientName: "claude"})
	if got := countOf(c, "task_create", ""); got != 1 {
		t.Errorf("task_create counted %v, want 1", got)
	}
	if got := countOf(c, "mcp_tool_call", "getTask"); got != 1 {
		t.Errorf("mcp_tool_call counted %v, want 1", got)
	}
	if got := len(queued(c)); got != 0 {
		t.Fatalf("queued %d rows, want 0", got)
	}
}

// hook_receive is counted under its outcome, starting at 0, and never
// stored; an outcome not in the list is "unknown".
func TestPrometheus_HookReceiveOutcomes(t *testing.T) {
	c, _ := promController(t)
	for _, o := range entity.HookReceiveOutcomes {
		if got := countOf(c, "hook_receive", o); got != 0 {
			t.Fatalf("%s primed at %v, want 0", o, got)
		}
	}
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookReceive, SubAction: "ignored", Hook: "github"})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookReceive, SubAction: "made-up", Hook: "github"})
	if got := hookCountOf(c, "hook_receive", "ignored", "github"); got != 1 {
		t.Errorf("ignored counted %v, want 1", got)
	}
	if got := hookCountOf(c, "hook_receive", "unknown", "github"); got != 1 {
		t.Errorf("unknown counted %v, want 1", got)
	}
	if got := len(queued(c)); got != 0 {
		t.Fatalf("queued %d rows, want 0", got)
	}
}

// A git sync push is counted under its outcome, each starting at 0; a
// failed one is never stored, so a stored push is one that happened.
func TestPrometheus_GitSyncPushOutcomes(t *testing.T) {
	c, _ := promController(t)
	for _, action := range []entity.Action{entity.ActionGitSyncPush, entity.ActionTeamGitSyncPush} {
		for _, o := range entity.GitSyncPushOutcomes {
			if got := countOf(c, action.String(), o); got != 0 {
				t.Fatalf("%s/%s primed at %v, want 0", action, o, got)
			}
		}
		c.recordCRUD(entity.CRUDEvent{Action: action, SubAction: entity.GitSyncPushSuccess, WorkspaceID: 5})
		c.recordCRUD(entity.CRUDEvent{Action: action, SubAction: entity.GitSyncPushFailed, WorkspaceID: 5})
		c.recordCRUD(entity.CRUDEvent{Action: action, SubAction: entity.GitSyncPushFailed, WorkspaceID: 5})
		if got := countOf(c, action.String(), "success"); got != 1 {
			t.Errorf("%s success counted %v, want 1", action, got)
		}
		if got := countOf(c, action.String(), "failed"); got != 2 {
			t.Errorf("%s failed counted %v, want 2", action, got)
		}
	}
	rows := queued(c)
	if len(rows) != 2 || rows[0].Action != model.ActionIDGitSyncPush || rows[1].Action != model.ActionIDTeamGitSyncPush {
		t.Fatalf("queued %+v, want one git sync push and one team git sync push", rows)
	}
}

// A hook action is counted under the hook the event names: a built-in's name,
// or "custom"; with none named it is "unknown". Any other action has no hook,
// whatever its event says.
func TestPrometheus_HookLabel(t *testing.T) {
	c, reg := promController(t)
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookReceive, SubAction: "published", Hook: "github"})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookReceive, SubAction: "rejected", Hook: entity.HookLabelCustom})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookPublish})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskCreate, Hook: "github"})
	for _, tc := range []struct{ action, sub, hook string }{
		{"hook_receive", "published", "github"},
		{"hook_receive", "rejected", "custom"},
		{"hook_publish", "", "unknown"},
		{"task_create", "", ""},
	} {
		if got := hookCountOf(c, tc.action, tc.sub, tc.hook); got != 1 {
			t.Errorf("%s/%s/%s counted %v, want 1", tc.action, tc.sub, tc.hook, got)
		}
	}
	// A hook first counted has its other series created at 0 with it, once.
	got := hookSeries(t, reg)
	for _, key := range [][3]string{
		{"hook_receive", "failed", "github"},
		{"hook_register", "", "github"},
		{"hook_reject", "", "github"},
	} {
		if v, ok := got[key]; !ok || v != 0 {
			t.Errorf("%v = %v (exists %v), want 0", key, v, ok)
		}
	}
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionHookReceive, SubAction: "published", Hook: "github"})
	if got := hookCountOf(c, "hook_receive", "published", "github"); got != 2 {
		t.Errorf("published/github counted %v, want 2", got)
	}
	if sum := total(t, reg); sum != 5 {
		t.Fatalf("counted %v, want 5", sum)
	}
}

// An add-on's action is counted as addon under its label, each starting at
// 0; one it does not list is "unknown", and one it counts on Prometheus only
// is never stored.
func TestPrometheus_AddOnActions(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := New(Params{Registerer: reg, AddOnActions: []AddOnAction{
		{Label: "notes.add"}, {Label: "notes.sync", NotStored: true},
	}}).(*controller)
	for _, l := range []string{"notes.add", "notes.sync"} {
		if got := countOf(c, "addon", l); got != 0 {
			t.Fatalf("%s primed at %v, want 0", l, got)
		}
	}
	for _, sub := range []string{"notes.add", "notes.sync", "notes.made_up"} {
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: sub, WorkspaceID: 5, ResourceType: entity.ResourceAddOn})
	}
	for _, l := range []string{"notes.add", "notes.sync", "unknown"} {
		if got := countOf(c, "addon", l); got != 1 {
			t.Errorf("%s counted %v, want 1", l, got)
		}
	}
	rows := queued(c)
	if len(rows) != 2 || rows[0].Action != model.ActionIDAddOn || rows[1].Action != model.ActionIDAddOn || rows[0].WorkspaceID != 5 {
		t.Fatalf("queued %+v, want notes.add and the unknown one", rows)
	}
}

// A call of an add-on's tool is a tool call counted under its label, each
// starting at 0, and stored as an add-on's tool; a failed one too. A method
// call is never counted under one.
func TestPrometheus_AddOnTools(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := New(Params{Registerer: reg, AddOnTools: map[string]string{"pad": "notes.pad"}}).(*controller)
	for _, action := range []string{"mcp_tool_call", "mcp_tool_call_error"} {
		if got := countOf(c, action, "notes.pad"); got != 0 {
			t.Fatalf("%s primed at %v, want 0", action, got)
		}
	}
	if got := total(t, reg); got != 0 {
		t.Fatalf("primed at %v", got)
	}
	c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "pad", WorkspaceID: 5})
	c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPToolCallError, ToolName: "pad", WorkspaceID: 5})
	c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "getTask", WorkspaceID: 5})
	for action, want := range map[string]float64{"mcp_tool_call": 1, "mcp_tool_call_error": 1, "mcp_method_call": 0} {
		if got := countOf(c, action, "notes.pad"); got != want {
			t.Errorf("%s counted %v, want %v", action, got, want)
		}
	}
	if got := countOf(c, "mcp_tool_call", "unknown"); got != 0 {
		t.Errorf("counted %v as unknown", got)
	}
	rows := queued(c)
	if len(rows) != 3 || rows[0].SubActionID != model.SubActionIDMCPAddOnTool || rows[1].SubActionID != model.SubActionIDMCPAddOnTool ||
		rows[2].SubActionID != model.SubActionIDMCPGetTask {
		t.Fatalf("queued %+v", rows)
	}
}

// A count with an outcome is counted under <label>.<outcome>, each outcome
// starting at 0, and one the action does not list as unknown; a count the
// add-on marks not stored is never stored, its outcome or not.
func TestPrometheus_AddOnOutcomes(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := New(Params{Registerer: reg, AddOnActions: []AddOnAction{
		{Label: "teams.push", Outcomes: []string{"success", "failed"}},
	}}).(*controller)
	for _, l := range []string{"teams.push", "teams.push.success", "teams.push.failed"} {
		if got := countOf(c, "addon", l); got != 0 {
			t.Fatalf("%s primed at %v, want 0", l, got)
		}
	}
	c.addOnIDs = map[string]uint8{"teams.push": 7}
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: "teams.push.success", ResourceType: entity.ResourceAddOn})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: "teams.push.failed", ResourceType: entity.ResourceAddOn, NotStored: true})
	c.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: "teams.push.lost", ResourceType: entity.ResourceAddOn})
	for l, want := range map[string]float64{"teams.push.success": 1, "teams.push.failed": 1, "unknown": 1, "teams.push": 0} {
		if got := countOf(c, "addon", l); got != want {
			t.Errorf("%s counted %v, want %v", l, got, want)
		}
	}
	rows := queued(c)
	if len(rows) != 2 || rows[0].SubActionID != 7 || rows[1].SubActionID != model.SubActionIDUnknown {
		t.Fatalf("queued %+v, want the success under 7 and the unknown one", rows)
	}
}
