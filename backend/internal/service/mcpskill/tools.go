// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcpskill

import (
	"bytes"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"testing/fstest"
)

// A built-in skill is written for a server with every tool, the plugins'
// copy of it word for word. A server without some of them, such as the
// open-source edition's without project and issue, serves it without them:
// ForTools takes out the rows of the skill's table of tools that name one,
// their reference files, and the trims written for them.

// Trim is a piece of a skill file's text that is about Tool, and Instead
// what the file says in its place on a server without that tool.
type Trim struct {
	Tool, File, Text, Instead string
}

// toolRow is a row of a skill's table of tools.
var toolRow = regexp.MustCompile("(?m)^\\| `([a-zA-Z]+)` \\|.*\n")

// ForTools is the skills under root in fsys as a server with the tools
// named serves them: from the skill at skill (its SKILL.md's path in fsys),
// every tool its table names that is not among tools is taken out, with
// its trims.
func ForTools(fsys fs.FS, root, skill string, tools []string, trims []Trim) *Set {
	missing := MissingTools(fsys, skill, tools)
	if len(missing) == 0 {
		return MustLoad(fsys, root)
	}
	without, err := WithoutTools(fsys, skill, missing, trims)
	if err != nil {
		panic(err)
	}
	return MustLoad(without, root)
}

// MissingTools are the tools the table of the skill at skill names that
// are not among tools. A skill that cannot be read is a build bug.
func MissingTools(fsys fs.FS, skill string, tools []string) []string {
	b, err := fs.ReadFile(fsys, skill)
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

// WithoutTools is fsys with the tools named taken out of the skill at
// skill: their rows of its table, their reference files beside it
// (references/<tool>.md), and their trims. A trim whose text is not in its
// file exactly once is an error, so a skill edited out from under one
// fails its tests rather than keep naming the tool.
func WithoutTools(fsys fs.FS, skill string, tools []string, trims []Trim) (fs.FS, error) {
	dir := skill[:len(skill)-len("SKILL.md")]
	files := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || slices.ContainsFunc(tools, func(t string) bool { return name == dir+"references/"+t+".md" }) {
			return err
		}
		b, err := fs.ReadFile(fsys, name)
		if name == skill {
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
	if err != nil {
		return nil, err
	}
	for _, t := range trims {
		if !slices.Contains(tools, t.Tool) {
			continue
		}
		f := files[t.File]
		if f == nil || bytes.Count(f.Data, []byte(t.Text)) != 1 {
			return nil, fmt.Errorf("%s: the trim for %s must find %q exactly once", t.File, t.Tool, t.Text)
		}
		f.Data = bytes.Replace(f.Data, []byte(t.Text), []byte(t.Instead), 1)
	}
	return files, nil
}
