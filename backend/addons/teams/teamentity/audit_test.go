// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamentity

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

// Teams' actions follow the server's audit convention (docs/agents/audit.md),
// which backend/audit's scope_test.go holds for core's own. The lists below
// are that test's, as far as Teams goes: an add-on imports none of core's
// tests.

// notAudited are team actions taken out of the trail on purpose: sharing a
// workspace or a doc with a team, leaving a teammate's memory out and
// copying a teammate's task are a person's own choices and work.
var notAudited = []string{
	"workspace.share", "workspace.unshare", "pano.share", "pano.unshare",
	"teammate_memory.update", "task.clone",
}

// renamed are names a log search may still hold, now spelled to the
// convention: each maps to the name it has now.
var renamed = map[string]string{
	"team.member_remove":               "team.member.remove",
	"team.invitation_create":           "team.invitation.create",
	"team.invitation_revoke":           "team.invitation.revoke",
	"team.invitation_accept":           "team.invitation.accept",
	"team.invitation_decline":          "team.invitation.decline",
	"team.invitation_expire":           "team.invitation.expire",
	"team_workspace.update":            "team.workspace.update",
	"team.workspace_update":            "team.workspace.update",
	"skill.give_to_team":               "team.workspace.skill.give",
	"team.skill_give":                  "team.workspace.skill.give",
	"team.workspace_skill_give":        "team.workspace.skill.give",
	"team_skill.import":                "team.workspace.skill.import",
	"team.skill_import":                "team.workspace.skill.import",
	"team.workspace_skill_import":      "team.workspace.skill.import",
	"team_skill.delete":                "team.workspace.skill.delete",
	"team.skill_delete":                "team.workspace.skill.delete",
	"team.workspace_skill_delete":      "team.workspace.skill.delete",
	"team_skill.file_save":             "team.workspace.skill.file.save",
	"team.skill_file_save":             "team.workspace.skill.file.save",
	"team.workspace_skill_file_save":   "team.workspace.skill.file.save",
	"team_skill.file_delete":           "team.workspace.skill.file.delete",
	"team.skill_file_delete":           "team.workspace.skill.file.delete",
	"team.workspace_skill_file_delete": "team.workspace.skill.file.delete",
	"workspace_team_skill.update":      "workspace.team_skill.update",
	"team.workspace_skill_update":      "workspace.team_skill.update",
	"workspace.team_skill_update":      "workspace.team_skill.update",
	"team_git_sync.save":               "team.workspace.git_sync.save",
	"team.git_sync_save":               "team.workspace.git_sync.save",
	"team.workspace_git_sync_save":     "team.workspace.git_sync.save",
	"team_git_sync.delete":             "team.workspace.git_sync.delete",
	"team.git_sync_delete":             "team.workspace.git_sync.delete",
	"team.workspace_git_sync_delete":   "team.workspace.git_sync.delete",
}

// verbs are what an action's last part may be.
var verbs = []string{
	"create", "update", "delete", "save", "add", "remove", "connect", "disconnect", "expire", "sweep",
	"login", "logout", "sign_in", "enrol", "issue", "rotate", "reset", "decide", "receive", "suppress",
	"accept", "decline", "revoke", "leave", "give", "import", "replace", "upgrade", "enable", "upload",
	"start", "stop", "attach", "detach", "restart", "archive", "unarchive", "export", "release",
	"subscribe", "unsubscribe", "always_allow", "rename",
}

// domains are what an action's first part may be: who or what owns the
// thing changed.
var domains = []string{"auth", "admin", "account", "workspace", "team", "machine", "cluster", "audit"}

// initialisms keep their case in a constant's name.
var initialisms = map[string]string{"acp": "ACP", "id": "ID", "oauth": "OAuth", "github": "GitHub", "gitlab": "GitLab"}

var segment = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// declaredActions reads every audit.Action constant of audit.go: its
// string, and its name.
func declaredActions(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "audit.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if sel, ok := spec.Type.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Action" {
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
	if declared["team.create"] == "" {
		t.Fatal("read no actions: the file moved?")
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

// Every action is <domain>[.<part>...].<verb>, and its constant is Audit
// and every word in CamelCase.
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
		if want := "Audit" + camel(a); name != want {
			t.Errorf("%s is %s; want %s", a, name, want)
		}
	}
}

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
