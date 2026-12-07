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

// builtinSkillsWithoutProjects are the built-in skills a server with Projects
// off serves: its supervisor skill names neither the project nor the issue
// tool, which that server does not have.
var builtinSkillsWithoutProjects = mcpskill.MustLoad(must(withoutProjects(builtinSkillFiles)), "skills")

// skillsFor are the built-in skills a server with Projects on or off serves.
func skillsFor(projectsEnabled bool) *mcpskill.Set {
	if projectsEnabled {
		return builtinSkills
	}
	return builtinSkillsWithoutProjects
}

// projectSkillFiles are the supervisor skill's references to the project and
// issue tools, and projectSkillRows the rows of its tool table naming them.
var (
	projectSkillFiles = []string{"skills/agentrq/references/project.md", "skills/agentrq/references/issue.md"}
	projectSkillRows  = regexp.MustCompile("(?m)^\\| `(project|issue)` \\|.*\n")
)

// withoutProjects is the skills in fsys with the project and issue tools
// taken out of the supervisor skill.
func withoutProjects(fsys fs.FS) (fs.FS, error) {
	files := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || slices.Contains(projectSkillFiles, name) {
			return err
		}
		b, err := fs.ReadFile(fsys, name)
		if name == "skills/agentrq/SKILL.md" {
			b = projectSkillRows.ReplaceAll(b, nil)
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
