// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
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
// convention below.
var renamed = map[string]string{
	"agent.launch":                "machine.terminal_start",
	"agent.stop":                  "machine.terminal_stop",
	"terminal.attach":             "machine.terminal_attach",
	"terminal.detach":             "machine.terminal_detach",
	"terminal.ticket_issue":       "machine.terminal_ticket_issue",
	"session.expire":              "machine.terminal_sweep",
	"agent.sign_in":               "machine.agent_sign_in",
	"agent.key_change":            "machine.agent_key_save",
	"machine.restart":             "machine.daemon_restart",
	"machine.update":              "machine.daemon_update",
	"machine.custom_agent_change": "machine.custom_agent_save",
	"machine.acp_gateway_change":  "machine.acp_gateway_update",
	"machine.fork_folder_remove":  "machine.fork_folder_delete",
	"team_workspace.update":       "team.workspace_update",
	"skill.give_to_team":          "team.skill_give",
	"team_skill.import":           "team.skill_import",
	"team_skill.delete":           "team.skill_delete",
	"team_skill.file_save":        "team.skill_file_save",
	"team_skill.file_delete":      "team.skill_file_delete",
	"workspace_team_skill.update": "team.workspace_skill_update",
	"team_git_sync.save":          "team.git_sync_save",
	"team_git_sync.delete":        "team.git_sync_delete",
	"event_trigger.create":        "event.trigger_create",
	"event_trigger.update":        "event.trigger_update",
	"event_trigger.delete":        "event.trigger_delete",
	"workflow_step.create":        "workflow.step_create",
	"workflow_step.delete":        "workflow.step_delete",
	"slack.channel_set":           "slack.channel_update",
	"slack.channel_remove":        "slack.disconnect",
	"attachment.cleanup":          "attachment.sweep",
	"oauth.consent":               "oauth.consent_decide",
	"oauth.token":                 "oauth.token_issue",
	"hook.request":                "hook.request_receive",
	"audit.suppressed":            "audit.suppress",
	"site_tool.allow_always":      "site_tool.always_allow",
}

// verbs are the words an action may end with. create, update and delete are
// a record's life; save is one call that creates or replaces; add and remove
// are joining or leaving a set and outliving it; connect and disconnect are a
// link to an outside account or a live connection; expire and sweep are the
// server's housekeeping. The rest each name one act.
var verbs = []string{
	"create", "update", "delete", "save", "add", "remove", "connect", "disconnect", "expire", "sweep",
	"login", "logout", "sign_in", "enrol", "issue", "rotate", "reset", "decide", "receive", "suppress",
	"accept", "decline", "revoke", "leave", "give", "import", "replace", "upgrade", "enable", "upload",
	"start", "stop", "attach", "detach", "restart", "archive", "unarchive", "export", "release",
	"subscribe", "unsubscribe", "allow", "rename",
}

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

// Every action is <group>.<action>, ends in a verb of the list, and its
// constant is the same words in CamelCase.
func TestEveryActionFollowsTheConvention(t *testing.T) {
	for a, name := range declaredActions(t) {
		group, rest, ok := strings.Cut(a, ".")
		if !ok || strings.Contains(rest, ".") {
			t.Errorf("%s is not <group>.<action>", a)
			continue
		}
		if want := camel(group) + camel(rest); name != want {
			t.Errorf("%s is %s; want %s", a, name, want)
		}
		if !endsInVerb(rest) {
			t.Errorf("%s does not end in a verb of the list", a)
		}
	}
}

func endsInVerb(action string) bool {
	for _, v := range verbs {
		if action == v || strings.HasSuffix(action, "_"+v) {
			return true
		}
	}
	return false
}

// camel is snake_case in CamelCase, keeping an initialism's case.
func camel(s string) string {
	var b strings.Builder
	for _, w := range strings.Split(s, "_") {
		if up, ok := initialisms[w]; ok {
			b.WriteString(up)
		} else if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}
