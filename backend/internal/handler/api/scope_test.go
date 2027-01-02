// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
)

// cutAPIPrefix is a route's path under /api/v1.
func cutAPIPrefix(path string) (string, bool) {
	return strings.CutPrefix(path, _routeBasePath)
}

// publicRoutes are the routes under /api/v1 registered before the sign-in
// check. Any other route there is behind it, and needs its scope.
var publicRoutes = map[string]bool{
	"GET /auth/config":      true,
	"POST /auth/root/login": true,
	"POST /auth/refresh":    true,
	// Signed in by the refresh cookie, as a refresh is.
	"POST /auth/refresh/account": true,
	"POST /auth/logout":          true,
	"POST /machines/enroll":      true,
	"POST /hooks/in/:id":         true,
}

// routeScopes is every route behind the sign-in, with its scope. A route's
// scope is its name; a scope is what an add-on's Authz is asked about, so
// renaming one changes what that add-on allows.
var routeScopes = map[string]string{
	// The person's session.
	"GET /auth/user": "auth_user:read",

	"GET /workspaces/:id/terminal-text": "workspace_terminal_text:read",

	// The account.
	"GET /account/settings":            "account_settings:read",
	"PUT /account/settings":            "account_settings:update",
	"GET /account/presets":             "account_preset:list",
	"GET /account/paused-tasks":        "paused_task:list",
	"POST /account/paused-tasks/start": "paused_task:start",
	"GET /account/paused-work":         "paused_work:list",
	"POST /account/paused-work/start":  "paused_work:start",
	"POST /account/presets":            "account_preset:create",
	"PUT /account/presets/:name":       "account_preset:update",
	"DELETE /account/presets/:name":    "account_preset:delete",
	"GET /account/export":              "account:export",
	"POST /account/import":             "account:import",
	"GET /account/import":              "account_import:read",
	"POST /account/import/files/stop":  "account_import_file:stop",
	"GET /data/:kind/export":           "data_file:export",
	"POST /data/:kind/import":          "data_file:import",
	"GET /data/:kind/import":           "data_file_import:read",
	"DELETE /account":                  "account:delete",
	"GET /stats":                       "stats:read",
	"GET /stats/latency":               "stats_latency:read",
	"POST /telemetry":                  "telemetry:create",
	"GET /sentry":                      "sentry:read",
	"GET /version":                     "version:read",
	"POST /sentry":                     "sentry:create",
	"POST /browser/ticket":             "browser_ticket:create",
	"GET /push/vapid-public-key":       "push_key:read",
	"GET /push/subscription":           "push_subscription:read",
	"POST /push/subscribe":             "push_subscription:create",
	"DELETE /push/subscribe":           "push_subscription:delete",
	"DELETE /push/subscription":        "push_subscription:delete",

	// Workspaces.
	"POST /workspaces":                         "workspace:create",
	"GET /workspaces":                          "workspace:list",
	"POST /workspaces/supervisor":              "workspace:create",
	"GET /workspaces/:id":                      "workspace:read",
	"PATCH /workspaces/:id":                    "workspace:update",
	"DELETE /workspaces/:id":                   "workspace:delete",
	"GET /workspaces/:id/token":                "workspace_token:read",
	"POST /workspaces/:id/archive":             "workspace:archive",
	"POST /workspaces/:id/unarchive":           "workspace:unarchive",
	"POST /workspaces/:id/reset-id":            "workspace_id:reset",
	"POST /workspaces/:id/forks":               "workspace_fork:create",
	"POST /workspaces/:id/merge":               "workspace_fork:merge",
	"GET /workspaces/:id/stats":                "workspace_stats:read",
	"GET /workspaces/:id/stats/latency":        "workspace_stats_latency:read",
	"GET /workspaces/:id/events":               "workspace_stream:read",
	"GET /workspaces/:id/memories":             "workspace_memory:list",
	"GET /workspaces/:id/memories/:name":       "workspace_memory:read",
	"GET /workspaces/:id/presets":              "workspace_preset:list",
	"POST /workspaces/:id/presets":             "workspace_preset:create",
	"PUT /workspaces/:id/presets/:name":        "workspace_preset:update",
	"DELETE /workspaces/:id/presets/:name":     "workspace_preset:delete",
	"GET /workspaces/:id/skills":               "workspace_skill:list",
	"GET /workspaces/:id/skills/:name":         "workspace_skill:read",
	"PATCH /workspaces/:id/skills/:name":       "workspace_skill:update",
	"GET /workspaces/:id/skills/:name/files/*": "workspace_skill_file:read",
	"GET /workspaces/:id/git-sync":             "workspace_git_sync:read",
	"PUT /workspaces/:id/git-sync":             "workspace_git_sync:update",
	"DELETE /workspaces/:id/git-sync":          "workspace_git_sync:delete",
	"PUT /workspaces/:id/slack":                "workspace_slack:update",
	"POST /workspaces/:id/slack":               "workspace_slack:update",
	"DELETE /workspaces/:id/slack":             "workspace_slack:delete",
	"POST /workspaces/:id/agent":               "workspace_agent:create",
	"GET /workspaces/:id/session":              "workspace_session:read",
	"GET /workspaces/:id/acp-models":           "workspace_acp_model:list",
	"POST /workspaces/:id/agent/model":         "workspace_agent_model:update",
	"POST /workspaces/:id/agent/effort":        "workspace_agent_effort:update",
	"POST /workspaces/:id/agent/mode":          "workspace_agent_mode:update",
	"POST /workspaces/:id/agent/sign-in":       "workspace_agent_sign_in:create",

	// Tasks, with their messages and files, asked as their workspace.
	"GET /tasks":                                                  "task:list",
	"GET /tasks/stats":                                            "task_stats:read",
	"GET /tasks/overview":                                         "task_overview:read",
	"POST /workspaces/:id/tasks":                                  "task:create",
	"GET /workspaces/:id/tasks":                                   "task:list",
	"GET /workspaces/:id/tasks/counts":                            "task_count:read",
	"GET /workspaces/:id/tasks/:taskID":                           "task:read",
	"DELETE /workspaces/:id/tasks/:taskID":                        "task:delete",
	"PATCH /workspaces/:id/tasks/:taskID/status":                  "task:update",
	"PATCH /workspaces/:id/tasks/:taskID/order":                   "task:update",
	"PATCH /workspaces/:id/tasks/:taskID/assignee":                "task:update",
	"PATCH /workspaces/:id/tasks/:taskID/title":                   "task:update",
	"PATCH /workspaces/:id/tasks/:taskID/blockers":                "task:update",
	"PUT /workspaces/:id/tasks/:taskID/scheduled":                 "task:update",
	"PATCH /workspaces/:id/tasks/:taskID/allow_all":               "task_allow_all:update",
	"PATCH /workspaces/:id/tasks/:taskID/workspace":               "task:move",
	"POST /workspaces/:id/tasks/:taskID/respond":                  "task:respond",
	"POST /workspaces/:id/tasks/:taskID/fork":                     "task:fork",
	"POST /workspaces/:id/tasks/:taskID/stop":                     "task:stop",
	"POST /workspaces/:id/tasks/:taskID/end-turn":                 "task:stop",
	"POST /workspaces/:id/tasks/:taskID/messages/:messageID/send": "task_message:create",
	"POST /workspaces/:id/tasks/:taskID/handoff":                  "task:hand_off",
	"POST /workspaces/:id/tasks/:taskID/reply":                    "task_message:create",
	"POST /workspaces/:id/tasks/:taskID/permission":               "task_permission:create",
	"POST /workspaces/:id/tasks/:taskID/elicitation":              "task_elicitation:create",
	"POST /workspaces/:id/tasks/:taskID/a2ui/actions":             "task_a2ui_action:create",
	"GET /workspaces/:id/tasks/:taskID/people":                    "task:read",
	"GET /workspaces/:id/tasks/:taskID/plan":                      "task_plan:read",
	"GET /workspaces/:id/tasks/:taskID/tool-calls":                "task_tool_call:list",
	"GET /workspaces/:id/tasks/:taskID/attachments/:attachmentID": "task_attachment:read",

	// Machines, and the sessions on them.
	"GET /machines":                               "machine:list",
	"GET /machines/:id":                           "machine:read",
	"PATCH /machines/:id":                         "machine:update",
	"DELETE /machines/:id":                        "machine:delete",
	"POST /machines/codes":                        "machine_code:create",
	"POST /machines/:id/update":                   "machine_daemon:update",
	"POST /machines/:id/restart":                  "machine_daemon:restart",
	"POST /machines/:id/confirm":                  "machine:confirm",
	"GET /machines/:id/acp-agents":                "machine_acp_agent:list",
	"GET /machines/:id/acp-gateway":               "machine_acp_gateway:read",
	"PUT /machines/:id/acp-gateway":               "machine_acp_gateway:update",
	"GET /machines/:id/custom-agents":             "machine_custom_agent:list",
	"PUT /machines/:id/custom-agents/:agentId":    "machine_custom_agent:update",
	"DELETE /machines/:id/custom-agents/:agentId": "machine_custom_agent:delete",
	"GET /machines/:id/agent-sign-in":             "machine_agent_sign_in:list",
	"PUT /machines/:id/agent-sign-in/key":         "machine_agent_key:update",
	"GET /machines/:id/sessions":                  "machine_session:list",
	"GET /sessions/:id":                           "session:read",
	"DELETE /sessions/:id":                        "session:delete",
	"POST /sessions/:id/restart":                  "session:restart",
	"POST /sessions/:id/terminal/ticket":          "session_terminal:create",
	// Typing Esc there is opening the terminal.
	"POST /sessions/:id/interrupt": "session_terminal:create",
	"GET /acp-registry/agents":     "acp_registry_agent:list",

	// Pano docs.
	"GET /pano":                   "pano:list",
	"POST /pano":                  "pano:create",
	"GET /pano/:id":               "pano:read",
	"PUT /pano/:id":               "pano:update",
	"DELETE /pano/:id":            "pano:delete",
	"POST /pano/:id/comments":     "pano_comment:create",
	"POST /pano/:id/attachments":  "pano_attachment:create",
	"GET /pano/:id/files/:fileId": "pano_file:read",

	// Skills, and the connections they are imported through.
	"GET /skills":                      "skill:list",
	"POST /skills/import":              "skill:import",
	"GET /skills/:name":                "skill:read",
	"PATCH /skills/:name":              "skill:update",
	"DELETE /skills/:name":             "skill:delete",
	"GET /skills/:name/files/*":        "skill_file:read",
	"GET /github":                      "github_connection:read",
	"POST /github/installations":       "github_installation:create",
	"DELETE /github/installations/:id": "github_installation:delete",
	"GET /gitlab":                      "gitlab_connection:read",
	"POST /gitlab/connection":          "gitlab_connection:create",
	"DELETE /gitlab/connection":        "gitlab_connection:delete",

	// Events and workflows.
	"GET /events":                            "event:list",
	"POST /events":                           "event:create",
	"GET /events/:id":                        "event:read",
	"PATCH /events/:id":                      "event:update",
	"DELETE /events/:id":                     "event:delete",
	"GET /events/:id/tasks":                  "event_task:list",
	"GET /events/:id/triggers":               "event_trigger:list",
	"POST /events/:id/triggers":              "event_trigger:create",
	"PATCH /events/:id/triggers/:triggerID":  "event_trigger:update",
	"DELETE /events/:id/triggers/:triggerID": "event_trigger:delete",
	"GET /workflows":                         "workflow:list",
	"POST /workflows":                        "workflow:create",
	"GET /workflows/:id":                     "workflow:read",
	"PATCH /workflows/:id":                   "workflow:update",
	"DELETE /workflows/:id":                  "workflow:delete",
	"GET /workflows/:id/tasks":               "workflow_task:list",
	"GET /workflows/:id/text":                "workflow_text:read",
	"PUT /workflows/:id/text":                "workflow_text:update",
	"GET /workflows/:id/steps":               "workflow_step:list",
	"POST /workflows/:id/steps":              "workflow_step:create",
	"DELETE /workflows/:id/steps/:stepID":    "workflow_step:delete",
	"PATCH /workflows/:id/steps/:stepID":     "workflow_step:update",

	// Hooks.
	"GET /hooks":                                                  "hook:list",
	"POST /hooks":                                                 "hook:create",
	"PUT /hooks/:id":                                              "hook:update",
	"DELETE /hooks/:id":                                           "hook:delete",
	"GET /hooks/registrations":                                    "hook_registration:list",
	"POST /hooks/registrations":                                   "hook_registration:create",
	"GET /hooks/registrations/:id":                                "hook_registration:read",
	"PATCH /hooks/registrations/:id":                              "hook_registration:update",
	"DELETE /hooks/registrations/:id":                             "hook_registration:delete",
	"POST /hooks/registrations/:id/rotateToken":                   "hook_registration_token:rotate",
	"GET /hooks/registrations/:id/deliveries":                     "hook_delivery:list",
	"POST /hooks/registrations/:id/deliveries/:deliveryId/replay": "hook_delivery:replay",
}

// namedInRequest is every route that writes, and each that reads an object's
// name or id from somewhere the check does not look, with what its request
// names beside the object in its path. The check is not asked about those:
// only the server's own queries hold them to the person. "" names none. A new
// route that writes must be listed here, and one that names something in
// docs/ADDONS.md too, as not asked yet.
var namedInRequest = map[string]string{
	"PUT /account/settings":            "",
	"POST /account/paused-tasks/start": "",
	"POST /account/paused-work/start":  "",
	"POST /account/presets":            "",
	"PUT /account/presets/:name":       "",
	"DELETE /account/presets/:name":    "",
	"DELETE /account":                  "",
	"POST /account/import":             "",
	"POST /account/import/files/stop":  "",
	"POST /data/:kind/import":          "what the file is of, which its add-on checks",
	"POST /telemetry":                  "a workspace",
	"POST /sentry":                     "",
	"POST /browser/ticket":             "",
	"GET /push/subscription":           "a workspace",
	"POST /push/subscribe":             "a workspace",
	"DELETE /push/subscribe":           "",
	"DELETE /push/subscription":        "a workspace",

	"POST /workspaces":                         "",
	"POST /workspaces/supervisor":              "",
	"PATCH /workspaces/:id":                    "",
	"DELETE /workspaces/:id":                   "",
	"POST /workspaces/:id/archive":             "",
	"POST /workspaces/:id/unarchive":           "",
	"POST /workspaces/:id/reset-id":            "",
	"POST /workspaces/:id/forks":               "",
	"POST /workspaces/:id/merge":               "the workspace it forked from",
	"POST /workspaces/:id/presets":             "",
	"PUT /workspaces/:id/presets/:name":        "",
	"DELETE /workspaces/:id/presets/:name":     "",
	"GET /workspaces/:id/skills/:name":         "a skill",
	"PATCH /workspaces/:id/skills/:name":       "a skill",
	"GET /workspaces/:id/skills/:name/files/*": "a skill",
	"PUT /workspaces/:id/git-sync":             "",
	"DELETE /workspaces/:id/git-sync":          "",
	"PUT /workspaces/:id/slack":                "",
	"POST /workspaces/:id/slack":               "",
	"DELETE /workspaces/:id/slack":             "",
	"POST /workspaces/:id/agent":               "a machine",
	"GET /workspaces/:id/acp-models":           "a machine",
	"POST /workspaces/:id/agent/model":         "",
	"POST /workspaces/:id/agent/effort":        "",
	"POST /workspaces/:id/agent/mode":          "",
	"POST /workspaces/:id/agent/sign-in":       "a machine",

	"POST /workspaces/:id/tasks":                                  "an event, a workflow, a Pano doc",
	"DELETE /workspaces/:id/tasks/:taskID":                        "",
	"PATCH /workspaces/:id/tasks/:taskID/status":                  "",
	"PATCH /workspaces/:id/tasks/:taskID/order":                   "",
	"PATCH /workspaces/:id/tasks/:taskID/assignee":                "",
	"PATCH /workspaces/:id/tasks/:taskID/title":                   "",
	"PATCH /workspaces/:id/tasks/:taskID/blockers":                "",
	"PUT /workspaces/:id/tasks/:taskID/scheduled":                 "",
	"PATCH /workspaces/:id/tasks/:taskID/allow_all":               "",
	"PATCH /workspaces/:id/tasks/:taskID/workspace":               "the workspace the task moves to",
	"POST /workspaces/:id/tasks/:taskID/respond":                  "",
	"POST /workspaces/:id/tasks/:taskID/fork":                     "",
	"POST /workspaces/:id/tasks/:taskID/stop":                     "",
	"POST /workspaces/:id/tasks/:taskID/end-turn":                 "",
	"POST /workspaces/:id/tasks/:taskID/messages/:messageID/send": "",
	"POST /workspaces/:id/tasks/:taskID/handoff":                  "",
	"POST /workspaces/:id/tasks/:taskID/reply":                    "",
	"POST /workspaces/:id/tasks/:taskID/permission":               "",
	"POST /workspaces/:id/tasks/:taskID/elicitation":              "",
	"POST /workspaces/:id/tasks/:taskID/a2ui/actions":             "",

	"PATCH /machines/:id":                         "",
	"DELETE /machines/:id":                        "",
	"POST /machines/codes":                        "",
	"POST /machines/:id/update":                   "",
	"POST /machines/:id/restart":                  "",
	"POST /machines/:id/confirm":                  "",
	"PUT /machines/:id/acp-gateway":               "",
	"PUT /machines/:id/custom-agents/:agentId":    "",
	"DELETE /machines/:id/custom-agents/:agentId": "",
	"PUT /machines/:id/agent-sign-in/key":         "",
	"DELETE /sessions/:id":                        "",
	"POST /sessions/:id/restart":                  "",
	"POST /sessions/:id/terminal/ticket":          "",
	"POST /sessions/:id/interrupt":                "",

	"POST /pano":                 "the tasks it links to",
	"PUT /pano/:id":              "the tasks it links to",
	"DELETE /pano/:id":           "",
	"POST /pano/:id/comments":    "",
	"POST /pano/:id/attachments": "",

	"POST /skills/import":              "workspaces",
	"PATCH /skills/:name":              "",
	"DELETE /skills/:name":             "",
	"POST /github/installations":       "",
	"DELETE /github/installations/:id": "",
	"POST /gitlab/connection":          "",
	"DELETE /gitlab/connection":        "",

	"POST /events":                                                "",
	"PATCH /events/:id":                                           "",
	"DELETE /events/:id":                                          "",
	"POST /events/:id/triggers":                                   "a workspace or an add-on's target, an event to emit",
	"PATCH /events/:id/triggers/:triggerID":                       "a workspace or an add-on's target, an event to emit",
	"DELETE /events/:id/triggers/:triggerID":                      "",
	"POST /workflows":                                             "its start event",
	"PATCH /workflows/:id":                                        "its start event",
	"DELETE /workflows/:id":                                       "",
	"PUT /workflows/:id/text":                                     "events and workspaces",
	"POST /workflows/:id/steps":                                   "events, a workspace",
	"DELETE /workflows/:id/steps/:stepID":                         "",
	"PATCH /workflows/:id/steps/:stepID":                          "an event to emit, a workspace",
	"POST /hooks":                                                 "",
	"PUT /hooks/:id":                                              "",
	"DELETE /hooks/:id":                                           "",
	"POST /hooks/registrations":                                   "a hook, events",
	"PATCH /hooks/registrations/:id":                              "a hook, events",
	"DELETE /hooks/registrations/:id":                             "",
	"POST /hooks/registrations/:id/rotateToken":                   "",
	"POST /hooks/registrations/:id/deliveries/:deliveryId/replay": "",
}

// Each route that writes says what else its request names, and what it names
// is written where an add-on's author reads it.
func TestEveryWriteSaysWhatElseItNames(t *testing.T) {
	doc, err := os.ReadFile("../../../../docs/ADDONS.md")
	if err != nil {
		t.Fatal(err)
	}
	for route := range routeScopes {
		if _, ok := namedInRequest[route]; !ok && !strings.HasPrefix(route, "GET ") {
			t.Errorf("%s writes and is not in namedInRequest: say what its request names beside its path's object", route)
		}
	}
	rows := 0
	for route, names := range namedInRequest {
		if _, ok := routeScopes[route]; !ok {
			t.Errorf("%s is in namedInRequest and is no route", route)
		}
		if names == "" {
			continue
		}
		rows++
		if row := "| `" + route + "` | " + names + " |"; !strings.Contains(string(doc), row) {
			t.Errorf("docs/ADDONS.md lacks the row %s", row)
		}
	}
	if got := len(notAskedRow.FindAll(doc, -1)); got != rows {
		t.Errorf("docs/ADDONS.md lists %d routes as not asked yet, namedInRequest names %d", got, rows)
	}
}

// notAskedRow is a row of the routes docs/ADDONS.md lists as not asked yet.
var notAskedRow = regexp.MustCompile("(?m)^\\| `(GET|POST|PUT|PATCH|DELETE) /[^`]*` \\|")

var scopeName = regexp.MustCompile(`^[a-z0-9_]+:[a-z_]+$`)

// TestEveryRouteBehindTheSignInHasItsScope walks the routes the server's own
// constructor registers, so one added without a scope fails here.
func TestEveryRouteBehindTheSignInHasItsScope(t *testing.T) {
	app := fiber.New()
	// Sentry and push on: their routes are only served then.
	_, err := New(Params{
		Router:   app.Group("/api/v1"),
		Root:     app,
		PushCtrl: struct{ pushctrl.Controller }{},
		Sentry:   Sentry{DSN: "https://key@sentry.example.com/1"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	seen := map[string]bool{}
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		if !under {
			continue
		}
		route := r.Method + " " + path
		seen[route] = true
		want, listed := routeScopes[route]
		switch {
		case publicRoutes[route]:
			if r.Name != "" {
				t.Errorf("%s is public and named %q", route, r.Name)
			}
		case r.Name == "":
			t.Errorf("%s has no scope: name it, and list it in routeScopes", route)
		case !listed:
			t.Errorf("%s has the scope %q and is not in routeScopes", route, r.Name)
		case r.Name != want:
			t.Errorf("%s has the scope %q, routeScopes has %q", route, r.Name, want)
		}
	}
	for route, scope := range routeScopes {
		if !seen[route] {
			t.Errorf("%s is in routeScopes and is no route", route)
		}
		if !scopeName.MatchString(scope) {
			t.Errorf("%s: %q is not object:action", route, scope)
		}
	}
	for route := range publicRoutes {
		if !seen[route] {
			t.Errorf("%s is in publicRoutes and is no route", route)
		}
	}
}
