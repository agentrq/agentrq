// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// notAudited are actions taken out of the trail on purpose: work, runs and a
// person's own choices, which change nothing about how the system behaves
// and protect no one. See docs/agents/audit.md before putting one back.
var notAudited = []string{
	"task.create", "task.schedule_update", "task.respond", "task.status_update", "task.order_update", "task.assignee_update",
	"task.title_update", "task.body_update", "task.move", "task.fork", "task.handoff", "task.follow_up", "task.stop",
	"task.scheduled_run", "task.clone", "plan.save", "plan.delete",
	"message.create", "message.edit", "message.metadata_update", "preset.create", "preset.update", "preset.delete",
	"pano.save", "pano.edit", "pano.comment", "pano.attach", "teammate_memory.update",
	"event.publish", "event_trigger.fire", "workflow_step.run", "hook.delivery_replay",
	"session.kill", "site_tool.call", "agent.model_update", "agent.effort_update", "agent.mode_update",
	"workspace.fork", "fork.merge", "skill.legacy_move",
	"workspace.share", "workspace.unshare", "pano.share", "pano.unshare",
	"permission.request", "permission.verdict", "tool_call.record",
	"elicitation.respond", "elicitation.expire", "a2ui.action",
}

// renamed are names a log search may still hold, now spelled to the
// convention below: each maps to the name it has now.
var renamed = map[string]string{
	"agent.launch":                        "machine.terminal.start",
	"agent.stop":                          "machine.terminal.stop",
	"terminal.attach":                     "machine.terminal.attach",
	"terminal.detach":                     "machine.terminal.detach",
	"terminal.ticket_issue":               "machine.terminal.ticket.issue",
	"session.expire":                      "machine.terminal.sweep",
	"agent.sign_in":                       "machine.agent.sign_in",
	"agent.key_change":                    "machine.agent_key.save",
	"machine.restart":                     "machine.daemon.restart",
	"machine.update":                      "machine.daemon.update",
	"machine.custom_agent_change":         "machine.custom_agent.save",
	"machine.acp_gateway_change":          "machine.acp_gateway.update",
	"machine.fork_folder_remove":          "machine.fork_folder.delete",
	"team_workspace.update":               "team.workspace.update",
	"skill.give_to_team":                  "team.workspace.skill.give",
	"team_skill.import":                   "team.workspace.skill.import",
	"team_skill.delete":                   "team.workspace.skill.delete",
	"team_skill.file_save":                "team.workspace.skill.file.save",
	"team_skill.file_delete":              "team.workspace.skill.file.delete",
	"workspace_team_skill.update":         "workspace.team_skill.update",
	"team_git_sync.save":                  "team.workspace.git_sync.save",
	"team_git_sync.delete":                "team.workspace.git_sync.delete",
	"event_trigger.create":                "workspace.event_trigger.create",
	"event_trigger.update":                "workspace.event_trigger.update",
	"event_trigger.delete":                "workspace.event_trigger.delete",
	"workflow_step.create":                "account.workflow.step.create",
	"workflow_step.delete":                "account.workflow.step.delete",
	"slack.channel_set":                   "workspace.slack.channel.update",
	"slack.channel_remove":                "workspace.slack.disconnect",
	"attachment.cleanup":                  "workspace.attachment.sweep",
	"oauth.consent":                       "auth.oauth.consent.decide",
	"oauth.token":                         "auth.oauth.token.issue",
	"hook.request":                        "account.hook.request.receive",
	"audit.suppressed":                    "audit.suppress",
	"site_tool.allow_always":              "workspace.site_tool.always_allow",
	"memory.save":                         "workspace.memory.save",
	"memory.delete":                       "workspace.memory.delete",
	"task.allow_all_update":               "workspace.task.allow_all.update",
	"task.delete":                         "workspace.task.delete",
	"slack.connect":                       "workspace.slack.connect",
	"slack.channel_update":                "workspace.slack.channel.update",
	"slack.disconnect":                    "workspace.slack.disconnect",
	"git_sync.save":                       "workspace.git_sync.save",
	"git_sync.delete":                     "workspace.git_sync.delete",
	"site_tool.always_allow":              "workspace.site_tool.always_allow",
	"event.trigger_create":                "workspace.event_trigger.create",
	"event.trigger_update":                "workspace.event_trigger.update",
	"event.trigger_delete":                "workspace.event_trigger.delete",
	"skill.enabled_update":                "workspace.skill.enabled.update",
	"attachment.sweep":                    "workspace.attachment.sweep",
	"team.workspace_skill_update":         "workspace.team_skill.update",
	"skill.delete":                        "account.skill.delete",
	"skill.file_save":                     "account.skill.file.save",
	"skill.file_delete":                   "account.skill.file.delete",
	"skill.import":                        "account.skill.import",
	"pano.delete":                         "account.pano.delete",
	"pano.expire":                         "account.pano.expire",
	"event.create":                        "account.event.create",
	"event.update":                        "account.event.update",
	"event.delete":                        "account.event.delete",
	"workflow.create":                     "account.workflow.create",
	"workflow.update":                     "account.workflow.update",
	"workflow.delete":                     "account.workflow.delete",
	"workflow.replace":                    "account.workflow.replace",
	"workflow.step_create":                "account.workflow.step.create",
	"workflow.step_delete":                "account.workflow.step.delete",
	"hook.create":                         "account.hook.create",
	"hook.upgrade":                        "account.hook.upgrade",
	"hook.delete":                         "account.hook.delete",
	"hook.registration_create":            "account.hook.registration.create",
	"hook.registration_update":            "account.hook.registration.update",
	"hook.registration_delete":            "account.hook.registration.delete",
	"hook.token_rotate":                   "account.hook.token.rotate",
	"hook.request_receive":                "account.hook.request.receive",
	"hook.delivery_sweep":                 "account.hook.delivery.sweep",
	"push.subscribe":                      "workspace.push.subscribe",
	"push.unsubscribe":                    "workspace.push.unsubscribe",
	"browser.ticket_issue":                "account.browser.ticket.issue",
	"github.connect":                      "account.github.connect",
	"github.disconnect":                   "account.github.disconnect",
	"gitlab.connect":                      "account.gitlab.connect",
	"gitlab.disconnect":                   "account.gitlab.disconnect",
	"oauth.consent_decide":                "auth.oauth.consent.decide",
	"oauth.token_issue":                   "auth.oauth.token.issue",
	"team.skill_give":                     "team.workspace.skill.give",
	"team.skill_import":                   "team.workspace.skill.import",
	"team.skill_delete":                   "team.workspace.skill.delete",
	"team.skill_file_save":                "team.workspace.skill.file.save",
	"team.skill_file_delete":              "team.workspace.skill.file.delete",
	"team.git_sync_save":                  "team.workspace.git_sync.save",
	"team.git_sync_delete":                "team.workspace.git_sync.delete",
	"workspace.task_allow_all_update":     "workspace.task.allow_all.update",
	"workspace.task_delete":               "workspace.task.delete",
	"workspace.skill_enabled_update":      "workspace.skill.enabled.update",
	"workspace.skill_remove":              "workspace.skill.remove",
	"account.skill_delete":                "account.skill.delete",
	"account.skill_file_save":             "account.skill.file.save",
	"account.skill_file_delete":           "account.skill.file.delete",
	"account.skill_import":                "account.skill.import",
	"account.pano_delete":                 "account.pano.delete",
	"account.pano_expire":                 "account.pano.expire",
	"workspace.memory_save":               "workspace.memory.save",
	"workspace.memory_delete":             "workspace.memory.delete",
	"workspace.supervisor_create":         "workspace.supervisor.create",
	"workspace.auto_allowed_tools_update": "workspace.auto_allowed_tools.update",
	"workspace.slack_channel_update":      "workspace.slack.channel.update",
	"workspace.slack_disconnect":          "workspace.slack.disconnect",
	"workspace.slack_connect":             "workspace.slack.connect",
	"workspace.git_sync_save":             "workspace.git_sync.save",
	"workspace.git_sync_delete":           "workspace.git_sync.delete",
	"account.event_create":                "account.event.create",
	"account.event_update":                "account.event.update",
	"account.event_delete":                "account.event.delete",
	"workspace.event_trigger_create":      "workspace.event_trigger.create",
	"workspace.event_trigger_update":      "workspace.event_trigger.update",
	"workspace.event_trigger_delete":      "workspace.event_trigger.delete",
	"account.workflow_create":             "account.workflow.create",
	"account.workflow_update":             "account.workflow.update",
	"account.workflow_delete":             "account.workflow.delete",
	"account.workflow_replace":            "account.workflow.replace",
	"account.workflow_step_create":        "account.workflow.step.create",
	"account.workflow_step_delete":        "account.workflow.step.delete",
	"account.browser_ticket_issue":        "account.browser.ticket.issue",
	"workspace.site_tool_always_allow":    "workspace.site_tool.always_allow",
	"account.hook_create":                 "account.hook.create",
	"account.hook_upgrade":                "account.hook.upgrade",
	"account.hook_delete":                 "account.hook.delete",
	"account.hook_registration_create":    "account.hook.registration.create",
	"account.hook_registration_update":    "account.hook.registration.update",
	"account.hook_registration_delete":    "account.hook.registration.delete",
	"account.hook_token_rotate":           "account.hook.token.rotate",
	"account.hook_request_receive":        "account.hook.request.receive",
	"account.hook_delivery_sweep":         "account.hook.delivery.sweep",
	"account.settings_update":             "account.settings.update",
	"account.push_subscribe":              "workspace.push.subscribe",
	"account.push_unsubscribe":            "workspace.push.unsubscribe",
	"workspace.attachment_sweep":          "workspace.attachment.sweep",
	"cluster.account_release":             "cluster.account.release",
	"auth.oauth_consent_decide":           "auth.oauth.consent.decide",
	"auth.oauth_token_issue":              "auth.oauth.token.issue",
	"workspace.token_issue":               "workspace.token.issue",
	"workspace.id_reset":                  "workspace.id.reset",
	"team.member_remove":                  "team.member.remove",
	"team.invitation_create":              "team.invitation.create",
	"team.invitation_revoke":              "team.invitation.revoke",
	"team.invitation_accept":              "team.invitation.accept",
	"team.invitation_decline":             "team.invitation.decline",
	"team.invitation_expire":              "team.invitation.expire",
	"team.workspace_update":               "team.workspace.update",
	"team.workspace_skill_give":           "team.workspace.skill.give",
	"team.workspace_skill_import":         "team.workspace.skill.import",
	"team.workspace_skill_delete":         "team.workspace.skill.delete",
	"team.workspace_skill_file_save":      "team.workspace.skill.file.save",
	"team.workspace_skill_file_delete":    "team.workspace.skill.file.delete",
	"workspace.team_skill_update":         "workspace.team_skill.update",
	"team.workspace_git_sync_save":        "team.workspace.git_sync.save",
	"team.workspace_git_sync_delete":      "team.workspace.git_sync.delete",
	"account.github_connect":              "account.github.connect",
	"account.github_disconnect":           "account.github.disconnect",
	"account.gitlab_connect":              "account.gitlab.connect",
	"account.gitlab_disconnect":           "account.gitlab.disconnect",
	"admin.config_update":                 "admin.config.update",
	"admin.login_icon_upload":             "admin.login_icon.upload",
	"admin.hook_create":                   "admin.hook.create",
	"admin.hook_upgrade":                  "admin.hook.upgrade",
	"admin.hook_enable":                   "admin.hook.enable",
	"admin.hook_delete":                   "admin.hook.delete",
	"machine.enrolment_code_create":       "machine.enrolment_code.create",
	"machine.settings_update":             "machine.settings.update",
	"machine.daemon_restart":              "machine.daemon.restart",
	"machine.daemon_update":               "machine.daemon.update",
	"machine.terminal_start":              "machine.terminal.start",
	"machine.terminal_stop":               "machine.terminal.stop",
	"machine.terminal_ticket_issue":       "machine.terminal.ticket.issue",
	"machine.terminal_attach":             "machine.terminal.attach",
	"machine.terminal_detach":             "machine.terminal.detach",
	"machine.terminal_sweep":              "machine.terminal.sweep",
	"machine.fork_folder_delete":          "machine.fork_folder.delete",
	"machine.agent_sign_in":               "machine.agent.sign_in",
	"machine.agent_key_save":              "machine.agent_key.save",
	"machine.agent_key_delete":            "machine.agent_key.delete",
	"machine.custom_agent_save":           "machine.custom_agent.save",
	"machine.custom_agent_delete":         "machine.custom_agent.delete",
	"machine.acp_gateway_update":          "machine.acp_gateway.update",
}

// verbs are what an action's last part may be. create, update and delete are
// a record's life; save is one call that creates or replaces; add and remove
// are joining or leaving a set and outliving it; connect and disconnect are a
// link to an outside account or a live connection; expire and sweep are the
// server's housekeeping. The rest each name one act.
var verbs = []string{
	"create", "update", "delete", "save", "add", "remove", "connect", "disconnect", "expire", "sweep",
	"login", "logout", "sign_in", "enrol", "issue", "rotate", "reset", "decide", "receive", "suppress",
	"accept", "decline", "revoke", "leave", "give", "import", "replace", "upgrade", "enable", "upload",
	"start", "stop", "attach", "detach", "restart", "archive", "unarchive", "export", "release",
	"subscribe", "unsubscribe", "always_allow", "rename",
}

// domains are what an action's first part may be: who or what owns the
// thing changed. A workspace's task is workspace.task.<verb>, a team
// workspace's skill team.workspace.skill.<verb>, the account's hook
// account.hook.<verb>.
var domains = []string{"auth", "admin", "account", "workspace", "team", "machine", "cluster", "audit"}

// initialisms keep their case in a constant's name.
var initialisms = map[string]string{"acp": "ACP", "id": "ID", "oauth": "OAuth", "github": "GitHub", "gitlab": "GitLab"}

// declaredActions reads every Action constant of the package: its string,
// and its name.
func declaredActions(t *testing.T) map[string]string {
	t.Helper()
	declared := map[string]string{}
	for _, file := range []string{"actions.go", "audit.go", "limit.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if id, ok := spec.Type.(*ast.Ident); !ok || id.Name != "Action" {
				return true
			}
			for i, v := range spec.Values {
				if lit, ok := v.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					declared[s] = spec.Names[i].Name
				}
			}
			return true
		})
	}
	if declared["auth.login"] == "" {
		t.Fatal("read no actions: the files moved?")
	}
	return declared
}

// An action taken out of the trail, or renamed, stays gone.
func TestNoActionOutOfScope(t *testing.T) {
	declared := declaredActions(t)
	for _, a := range notAudited {
		if name, ok := declared[a]; ok {
			t.Errorf("%s (%s) is declared again; it is out of the trail's scope", name, a)
		}
	}
	for old, now := range renamed {
		if name, ok := declared[old]; ok {
			t.Errorf("%s (%s) is declared again; it is %s now", name, old, now)
		}
		if declared[now] == "" {
			t.Errorf("%s, which %s became, is not declared", now, old)
		}
	}
}

// Every action is <domain>[.<part>...].<verb>: the domain it belongs to,
// each level below it, then the verb. A noun of two words keeps an
// underscore (git_sync). Its constant is every word in CamelCase.
func TestEveryActionFollowsTheConvention(t *testing.T) {
	for a, name := range declaredActions(t) {
		parts := strings.Split(a, ".")
		if len(parts) < 2 {
			t.Errorf("%s is not <domain>.<verb>", a)
			continue
		}
		for _, p := range parts {
			if !segment.MatchString(p) {
				t.Errorf("%s: %q is not a lower-case word or words_joined", a, p)
			}
		}
		if !slices.Contains(domains, parts[0]) {
			t.Errorf("%s is not under a domain: %v", a, domains)
		}
		if !slices.Contains(verbs, parts[len(parts)-1]) {
			t.Errorf("%s does not end in a verb of the list", a)
		}
		if want := camel(a); name != want {
			t.Errorf("%s is %s; want %s", a, name, want)
		}
	}
}

var segment = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// camel is an action's words in CamelCase, keeping an initialism's case.
func camel(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '_' }) {
		if up, ok := initialisms[w]; ok {
			b.WriteString(up)
		} else if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}
