// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

func TestSessionAgent(t *testing.T) {
	for _, tc := range []struct{ kind, agent, want string }{
		{"claude-code", "", "claude-code"},
		{"claude-code", "anything", "claude-code"},
		{"acp-gateway", "codex-acp", "codex-acp"},
		{"acp-gateway", "", "acp-gateway"},
	} {
		if got := SessionAgent(tc.kind, tc.agent); got != tc.want {
			t.Errorf("SessionAgent(%q, %q) = %q, want %q", tc.kind, tc.agent, got, tc.want)
		}
	}
}

// A session from before sessions kept their agent runs Claude Code by its
// kind, and any ACP agent otherwise.
func TestRunsAgent(t *testing.T) {
	codex := SessionView{Kind: "acp-gateway", Agent: "codex-acp"}
	claude := SessionView{Kind: "claude-code"}
	oldGateway := SessionView{Kind: "acp-gateway"}
	for _, tc := range []struct {
		name  string
		s     SessionView
		agent string
		want  bool
	}{
		{"named, same", codex, "codex-acp", true},
		{"named, another", codex, "gemini", false},
		{"old Claude Code runs Claude Code", claude, "claude-code", true},
		{"old Claude Code runs no ACP agent", claude, "codex-acp", false},
		{"old gateway runs any ACP agent", oldGateway, "gemini", true},
		{"old gateway runs no Claude Code", oldGateway, "claude-code", false},
	} {
		if got := tc.s.RunsAgent(tc.agent); got != tc.want {
			t.Errorf("%s: RunsAgent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSharesAgent(t *testing.T) {
	codex := SessionView{Kind: "acp-gateway", Agent: "codex-acp"}
	gemini := SessionView{Kind: "acp-gateway", Agent: "gemini"}
	claude := SessionView{Kind: "claude-code", Agent: "claude-code"}
	oldGateway := SessionView{Kind: "acp-gateway"}
	for _, tc := range []struct {
		name string
		a, b SessionView
		want bool
	}{
		{"two Codex", codex, codex, true},
		{"Codex and Gemini", codex, gemini, false},
		{"Codex and Claude Code", codex, claude, false},
		{"an old gateway and Codex", oldGateway, codex, true},
		{"an old gateway and Claude Code", oldGateway, claude, false},
		{"Codex and an old gateway", codex, oldGateway, true},
	} {
		if got := tc.a.SharesAgent(tc.b); got != tc.want {
			t.Errorf("%s: SharesAgent = %v, want %v", tc.name, got, tc.want)
		}
	}
}
