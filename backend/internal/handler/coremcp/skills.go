// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"embed"
	"io/fs"
	"regexp"
	"slices"
	"testing/fstest"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
)

// builtinSkillFiles are the skills the server serves, built into the binary.
// skills/agentrq is the supervisor skill the plugins ship, kept identical to
// theirs by plugin_docs_test.go.
//
//go:embed skills
var builtinSkillFiles embed.FS

// builtinSkills are the built-in skills, loaded once.
var builtinSkills = mcpskill.MustLoad(builtinSkillFiles, "skills")

// skillsFor are the built-in skills a server with the tools named serves:
// its supervisor skill names no tool the server does not have, neither in
// its table of tools nor as a reference file.
func skillsFor(tools []string) *mcpskill.Set {
	missing := missingTools(builtinSkillFiles, tools)
	if len(missing) == 0 {
		return builtinSkills
	}
	return mcpskill.MustLoad(must(withoutTools(builtinSkillFiles, missing)), "skills")
}

const supervisorSkill = "skills/agentrq/SKILL.md"

// toolRow is a row of the supervisor skill's table of tools.
var toolRow = regexp.MustCompile("(?m)^\\| `([a-zA-Z]+)` \\|.*\n")

// missingTools are the tools the supervisor skill's table names that are
// not among tools.
func missingTools(fsys fs.FS, tools []string) []string {
	b, err := fs.ReadFile(fsys, supervisorSkill)
	if err != nil {
		panic(err)
	}
	var missing []string
	for _, m := range toolRow.FindAllSubmatch(b, -1) {
		if name := string(m[1]); !slices.Contains(tools, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// withoutTools is the skills in fsys with the tools named taken out of the
// supervisor skill: their rows of its table, and their reference files.
func withoutTools(fsys fs.FS, tools []string) (fs.FS, error) {
	files := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || slices.ContainsFunc(tools, func(t string) bool { return name == "skills/agentrq/references/"+t+".md" }) {
			return err
		}
		b, err := fs.ReadFile(fsys, name)
		if name == supervisorSkill {
			b = toolRow.ReplaceAllFunc(b, func(row []byte) []byte {
				if slices.Contains(tools, string(toolRow.FindSubmatch(row)[1])) {
					return nil
				}
				return row
			})
		}
		files[name] = &fstest.MapFile{Data: b}
		return err
	})
	return files, err
}

// must is fsys, or a panic: the skills built into the binary are read
// before the server starts, and a broken one is a build bug.
func must(fsys fs.FS, err error) fs.FS {
	if err != nil {
		panic(err)
	}
	return fsys
}

// skillsCapabilities are what the mcp package infers, plus the Skills
// extension. Setting any capability drops the package's default logging one, so it is kept
// here to leave every other capability as it was.
func skillsCapabilities() *mcp.ServerCapabilities {
	caps := &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}}
	mcpskill.AddCapability(caps)
	return caps
}

// registerSkills serves the built-in skills over the Skills extension.
func (s *WorkspaceServer) registerSkills() {
	s.skills.Serve(s.server, func(ctx context.Context, method string) {
		s.emitTelemetry(ctx, mcpevent.ActionMCPMethodCall, method, 0)
	})
}
