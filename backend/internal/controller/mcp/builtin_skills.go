// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"embed"
	"slices"
	"strings"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"
)

// builtinSkillFiles are the skills every workspace server serves over the
// MCP Skills extension, so an agent needs no plugin to get them.
// skills/agentrq is the agentrq-workspace plugins' skill, kept identical to
// theirs by coremcp's plugin_docs_test.go.
//
//go:embed skills
var builtinSkillFiles embed.FS

// builtinSkills are the built-in skills, loaded once.
var builtinSkills = mcpskill.MustLoad(builtinSkillFiles, "skills")

const workspaceSkill = "skills/agentrq/SKILL.md"

// workspaceSkillTrims are what the workspace skill says of a tool outside
// its table of tools and its reference file, taken out on a server without
// it.
var workspaceSkillTrims = []mcpskill.Trim{
	{Tool: "project", File: workspaceSkill, Text: "Covers tasks, memory, skills, Pano docs, team projects and issues.", Instead: "Covers tasks, memory, skills and Pano docs."},
	{Tool: "project", File: workspaceSkill, Text: "| Mission, projects, events |", Instead: "| Mission, events |"},
	{Tool: "project", File: "skills/agentrq/references/workspace.md", Text: ", and the team projects it works on with their milestones, for the `project` and `issue` tools"},
}

// trimmedSkills are the built-in skills without some tools, by the tools
// they lack, each loaded once.
var trimmedSkills sync.Map

// builtinSkills are the built-in skills as this server serves them:
// without the tools it does not have, as in the open-source edition, which
// adds no project or issue tool.
func (ps *WorkspaceServer) builtinSkills() *mcpskill.Set {
	missing := mcpskill.MissingTools(builtinSkillFiles, workspaceSkill, ps.skillToolNames())
	if len(missing) == 0 {
		return builtinSkills
	}
	key := strings.Join(missing, ",")
	if set, ok := trimmedSkills.Load(key); ok {
		return set.(*mcpskill.Set)
	}
	set, _ := trimmedSkills.LoadOrStore(key, mcpskill.ForTools(builtinSkillFiles, "skills", workspaceSkill, ps.skillToolNames(), workspaceSkillTrims))
	return set.(*mcpskill.Set)
}

// skillToolNames are the tools the server registers, its own and its
// extension's, as the built-in skill's table names them.
func (ps *WorkspaceServer) skillToolNames() []string {
	names := append(slices.Clone(actionToolNames), "help")
	for _, t := range ps.extension.Tools {
		names = append(names, t.Name)
	}
	return names
}

// serveBuiltinSkills serves the built-in skills on srv, counting each call
// against this workspace.
func (ps *WorkspaceServer) serveBuiltinSkills(srv *mcp.Server) {
	ps.builtinSkills().Serve(srv, func(ctx context.Context, method string) {
		ps.emitTelemetry(ctx, ActionMCPMethodCall, method, clientIdentity{})
	})
}
