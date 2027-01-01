// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"embed"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"
)

// builtinSkillFiles are the skills every workspace server serves over the
// MCP Skills extension, so an agent needs no plugin to get them.
// skills/agentrq is the agentrq-workspace plugins' skill, kept identical to
// theirs by coremcp's plugin_docs_test.go. skills/agentrq-handoff is served
// from here alone.
//
//go:embed skills
var builtinSkillFiles embed.FS

// builtinSkills are the built-in skills, loaded once.
var builtinSkills = mcpskill.MustLoad(builtinSkillFiles, "skills")

// builtinSkillName is the skill the add-ons' tools' references join, and
// builtinSkillURI its SKILL.md.
const (
	builtinSkillName = "agentrq"
	builtinSkillURI  = "skill://agentrq/SKILL.md"
)

// PersonSkills are the built-in skills only a person starts, the ones whose
// frontmatter says disable-model-invocation: the composer's / menu offers
// them, and leaves out the guide an agent reads by itself.
func PersonSkills() []entity.BuiltinSkill {
	var out []entity.BuiltinSkill
	for _, e := range builtinSkills.Entries() {
		if e.Frontmatter["disable-model-invocation"] == true {
			out = append(out, entity.BuiltinSkill{Name: e.Frontmatter["name"].(string), Description: e.Frontmatter["description"].(string)})
		}
	}
	return out
}

// serveBuiltinSkills serves the built-in skills on srv, counting each call
// against this workspace.
func (ps *WorkspaceServer) serveBuiltinSkills(srv *mcp.Server) {
	set := builtinSkills
	if files := AddOnSkillFiles(builtinSkills.Files()[builtinSkillURI], ps.addOnTools); files != nil {
		set = builtinSkills.With(builtinSkillName, files)
	}
	set.Serve(srv, func(ctx context.Context, method string) {
		ps.emitTelemetry(ctx, ActionMCPMethodCall, method, clientIdentity{})
	})
}
