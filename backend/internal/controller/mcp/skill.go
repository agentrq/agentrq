// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

// Workspace skills: playbooks an agent loads when a task matches one, a
// SKILL.md and the files it points to. The tools disclose progressively —
// searchSkills gives names and descriptions only, loadSkill one file at a time —
// because loading every skill up front would spend the context on the ones
// the task does not need.

// SkillSummary is one skill as searchSkills shows it. Group names the group
// of a skill an add-on gives, such as its team workspace; it is empty for
// the account's own.
type SkillSummary struct {
	Name        string
	Description string
	Group       string
}

// SkillFile is a file as loadSkill reads it: for a SKILL.md, the paths of
// every file in its skill too. Version is set when others write the skill.
type SkillFile struct {
	Content string
	Files   []string
	Version int64
	Group   string
}

// SkillTarget is where the agent asked a new skill to go: the save fields
// an add-on's WorkspaceSkills adds, by name, as the agent sent them. They
// do not apply to a skill that exists.
type SkillTarget struct {
	Fields map[string]any
}

// SkillSaved is a file written: its new version, and the group of its skill
// when an add-on gives the skill.
type SkillSaved struct {
	Version int64
	Group   string
}

// SkillDeleted is a skill deleted. For a skill in a group, Group names it:
// this workspace was taken out of it, and Gone says the skill was deleted,
// no workspace being on for it any more.
type SkillDeleted struct {
	Deleted bool
	Group   string
	Gone    bool
}

// SkillStore is the account's skills on in this workspace, and the skills
// in groups an add-on gives that this workspace is on for; of two with one
// name, the account's wins. It is bound to one workspace and its
// owner when the server is built, so no tool can name another workspace.
//
// A miss is reported as found or deleted being false, not as an error. A
// refusal the caller should read — a rule broken, a skill not on here — is a
// *SkillRefusal, passed to the agent word for word.
type SkillStore interface {
	// SearchSkills finds skills by name or description; an empty q matches
	// all, and a limit of 0 returns every match. total counts all matches.
	SearchSkills(ctx context.Context, q string, limit, offset int) (skills []SkillSummary, total int, err error)
	// LoadSkillFile returns a file's content and the paths of every file in
	// its skill, and its version when others write the skill too, as they do
	// a skill in a group.
	LoadSkillFile(ctx context.Context, name, path string) (file SkillFile, found bool, err error)
	// SaveSkillFile writes a file on the version the writer read, 0 for
	// none; a new skill goes where to says.
	SaveSkillFile(ctx context.Context, name, path, content string, version int64, to SkillTarget) (SkillSaved, error)
	DeleteSkill(ctx context.Context, name string) (SkillDeleted, error)
	DeleteSkillFile(ctx context.Context, name, path string) (deleted bool, err error)
}

// SkillRefusal is a refusal written for the agent, such as an invalid SKILL.md
// or a write to a skill that is not on in this workspace.
type SkillRefusal struct{ Message string }

func (r *SkillRefusal) Error() string { return r.Message }

// SearchSkillsParams is the input to the searchSkills tool. Every field is
// optional.
type SearchSkillsParams struct {
	Q      string `json:"q,omitempty" jsonschema:"Text to find in a skill's name or description, ignoring case; at least 3 characters. Leave it out to list every skill."`
	Limit  int    `json:"limit,omitempty" jsonschema:"How many skills to return, at most 100. Leave it out to return every match."`
	Offset int    `json:"offset,omitempty" jsonschema:"How many matches to skip, for the next page."`
}

// LoadSkillParams is the input to the loadSkill tool.
type LoadSkillParams struct {
	URI string `json:"uri" jsonschema:"The file to read, as skill://<name>/<path>. skill://<name> alone reads its SKILL.md."`
}

// SaveSkillParams is the input to the saveSkill tool.
type SaveSkillParams struct {
	URI     string `json:"uri" jsonschema:"The file to write, as skill://<name>/<path>. skill://<name> alone writes its SKILL.md."`
	Content string `json:"content" jsonschema:"The full new content of the file. This replaces it entirely — there is no append."`
	Version int64  `json:"version,omitempty" jsonschema:"The version skills load showed for this file, if it showed one, so nobody's change is lost; leave it out to add a new file."`
}

// DeleteSkillParams is the input to the deleteSkill tool.
type DeleteSkillParams struct {
	URI string `json:"uri" jsonschema:"skill://<name> deletes the whole skill; skill://<name>/<path> deletes one file."`
}

const skillsUnavailable = "skills are not available on this server"

func textResult(format string, args ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}}
}

// skillFailure is a refusal passed on as written, or any other error prefixed
// with what was being attempted.
func skillFailure(err error, doing string) *mcp.CallToolResult {
	var refusal *SkillRefusal
	if errors.As(err, &refusal) {
		return toolError("%s", refusal.Message)
	}
	return toolError("failed to %s: %v", doing, err)
}

func (ps *WorkspaceServer) handleSearchSkills(ctx context.Context, req *mcp.CallToolRequest, params SearchSkillsParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "searchSkills", clientIdentityFromRequest(req))

	if ps.skills == nil {
		return toolError(skillsUnavailable), nil, nil
	}
	skills, total, err := ps.skills.SearchSkills(ctx, params.Q, params.Limit, params.Offset)
	if err != nil {
		return skillFailure(err, "search skills"), nil, nil
	}
	if total == 0 {
		if strings.TrimSpace(params.Q) != "" {
			return textResult("No skill's name or description contains %q. Call skills search with no q to see them all.", strings.TrimSpace(params.Q)), nil, nil
		}
		return textResult("This workspace has no skills yet. Write one with skills save, starting with skill://<name>/%s.", skill.FileName), nil, nil
	}
	if len(skills) == 0 {
		return textResult("%d skills match, but none from offset %d; call skills search with a smaller offset.", total, params.Offset), nil, nil
	}

	var b strings.Builder
	if len(skills) == total {
		fmt.Fprintf(&b, "%d skills.", total)
	} else {
		next := params.Offset + len(skills)
		fmt.Fprintf(&b, "Skills %d–%d of %d.", params.Offset+1, next, total)
		if next < total {
			fmt.Fprintf(&b, " Call skills search with offset %d for more.", next)
		}
	}
	fmt.Fprintf(&b, " Load the %s of any whose description matches your task with skills load.\n", skill.FileName)
	for _, s := range skills {
		group := ""
		if s.Group != "" && ps.skillGroups.Texts.Listed != nil {
			group = ps.skillGroups.Texts.Listed(s.Group)
		}
		fmt.Fprintf(&b, "\n- %s%s: %s\n  %s", s.Name, group, s.Description, skill.URI(s.Name, skill.FileName))
	}
	return textResult("%s", b.String()), nil, nil
}

func (ps *WorkspaceServer) handleLoadSkill(ctx context.Context, req *mcp.CallToolRequest, params LoadSkillParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "loadSkill", clientIdentityFromRequest(req))

	name, p, err := skill.ParseURI(params.URI)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if p == "" {
		p = skill.FileName
	}
	if ps.skills == nil {
		return toolError(skillsUnavailable), nil, nil
	}

	file, found, err := ps.skills.LoadSkillFile(ctx, name, p)
	if err != nil {
		return skillFailure(err, "load "+skill.URI(name, p)), nil, nil
	}
	if !found {
		// The built-in workspace skill, which help and its SKILL.md send an
		// agent to, may be read too when the account has no file there.
		if content, ok := builtinSkills.Files()[skill.URI(name, p)]; ok {
			file = SkillFile{Content: string(content)}
			for uri := range builtinSkills.Files() {
				if rest, ok := strings.CutPrefix(uri, skill.URI(name, "")); ok {
					file.Files = append(file.Files, rest)
				}
			}
			slices.Sort(file.Files)
		} else {
			// Not an error: a stale link or a guessed name, which
			// searchSkills answers.
			return textResult("No skill or file at %s. Call skills search to see the skills this workspace has.", skill.URI(name, p)), nil, nil
		}
	}
	content := file.Content
	switch {
	case file.Group != "" && ps.skillGroups.Texts.Loaded != nil:
		content += ps.skillGroups.Texts.Loaded(file.Group, file.Version)
	case file.Version != 0:
		content += fmt.Sprintf("\n\n---\nThis file is version %d. Send \"version\": %d with skills save to change it.", file.Version, file.Version)
	}
	if p != skill.FileName {
		return textResult("%s", content), nil, nil
	}

	var others []string
	for _, f := range file.Files {
		if f != skill.FileName {
			others = append(others, skill.URI(name, f))
		}
	}
	if len(others) == 0 {
		return textResult("%s", content), nil, nil
	}
	return textResult("%s\n\n---\nFiles in this skill:\n%s\n\nLoad one with skills load and its skill:// URI when %s points you to it.",
		content, strings.Join(others, "\n"), skill.FileName), nil, nil
}

func (ps *WorkspaceServer) handleSaveSkill(ctx context.Context, req *mcp.CallToolRequest, params SaveSkillParams) (*mcp.CallToolResult, any, error) {
	return ps.saveSkill(ctx, req, params, nil)
}

// saveSkill is skills save with the fields an add-on's WorkspaceSkills adds,
// by name, as the agent sent them.
func (ps *WorkspaceServer) saveSkill(ctx context.Context, req *mcp.CallToolRequest, params SaveSkillParams, fields map[string]any) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "saveSkill", clientIdentityFromRequest(req))

	name, p, err := skill.ParseURI(params.URI)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if p == "" {
		p = skill.FileName
	}
	if ps.skills == nil {
		return toolError(skillsUnavailable), nil, nil
	}

	saved, err := ps.skills.SaveSkillFile(ctx, name, p, params.Content, params.Version, SkillTarget{Fields: fields})
	if err != nil {
		return skillFailure(err, "save "+skill.URI(name, p)), nil, nil
	}
	if saved.Group != "" && ps.skillGroups.Texts.Saved != nil {
		return textResult("%s", ps.skillGroups.Texts.Saved(skill.URI(name, p), len(params.Content), saved.Group, saved.Version)), nil, nil
	}
	return textResult("Saved %s (%d bytes), version %d.", skill.URI(name, p), len(params.Content), saved.Version), nil, nil
}

func (ps *WorkspaceServer) handleDeleteSkill(ctx context.Context, req *mcp.CallToolRequest, params DeleteSkillParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "deleteSkill", clientIdentityFromRequest(req))

	name, p, err := skill.ParseURI(params.URI)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if p == skill.FileName {
		return toolError("a skill cannot lose its %s; delete the whole skill with skill://%s instead", skill.FileName, name), nil, nil
	}
	if ps.skills == nil {
		return toolError(skillsUnavailable), nil, nil
	}

	var deleted bool
	target := "skill://" + name
	if p == "" {
		var d SkillDeleted
		d, err = ps.skills.DeleteSkill(ctx, name)
		if err == nil && d.Group != "" && ps.skillGroups.Texts.Left != nil {
			return textResult("%s", ps.skillGroups.Texts.Left(target, d.Group, d.Gone)), nil, nil
		}
		deleted = d.Deleted
	} else {
		target = skill.URI(name, p)
		deleted, err = ps.skills.DeleteSkillFile(ctx, name, p)
	}
	if err != nil {
		return skillFailure(err, "delete "+target), nil, nil
	}
	if !deleted {
		// Not an error: the state the caller asked for already holds.
		return textResult("Nothing at %s; nothing to delete.", target), nil, nil
	}
	return textResult("Deleted %s.", target), nil, nil
}

// SetSkillGroups gives the skills tool an add-on's WorkspaceSkills: what it
// says of a skill in a group, and the fields save takes for where a new
// skill goes.
func (ps *WorkspaceServer) SetSkillGroups(g addon.WorkspaceSkills) {
	ps.skillGroups = g
}

// saveSkillAction is skills save, taking the fields an add-on's
// WorkspaceSkills adds after its own, and its words for the version field:
// a payload type made at run time, so help lists them and a payload is
// still checked field by field.
func (ps *WorkspaceServer) saveSkillAction(summary string) ToolAction {
	if len(ps.skillGroups.SaveFields) == 0 && ps.skillGroups.Texts.Version == "" {
		return NewToolAction("save", summary, ps.handleSaveSkill)
	}
	base := reflect.TypeFor[SaveSkillParams]()
	fields := make([]reflect.StructField, 0, base.NumField()+len(ps.skillGroups.SaveFields))
	for i := range base.NumField() {
		f := base.Field(i)
		if f.Name == "Version" && ps.skillGroups.Texts.Version != "" {
			f.Tag = reflect.StructTag(`json:"version,omitempty" jsonschema:` + strconv.Quote(ps.skillGroups.Texts.Version))
		}
		fields = append(fields, f)
	}
	for i, f := range ps.skillGroups.SaveFields {
		t := reflect.TypeFor[string]()
		if f.Bool {
			t = reflect.TypeFor[*bool]()
		}
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("Extra%d", i), Type: t,
			Tag: reflect.StructTag(`json:` + strconv.Quote(f.Name+",omitempty") + ` jsonschema:` + strconv.Quote(f.Description)),
		})
	}
	payload := reflect.StructOf(fields)
	extra := base.NumField()
	return NewTypedToolAction("save", summary, payload, func(ctx context.Context, req *mcp.CallToolRequest, p any) (*mcp.CallToolResult, any, error) {
		v := reflect.ValueOf(p)
		var params SaveSkillParams
		pv := reflect.ValueOf(&params).Elem()
		for i := range extra {
			pv.Field(i).Set(v.Field(i))
		}
		sent := map[string]any{}
		for i, f := range ps.skillGroups.SaveFields {
			switch fv := v.Field(extra + i); {
			case f.Bool && !fv.IsNil():
				sent[f.Name] = fv.Elem().Bool()
			case !f.Bool && fv.String() != "":
				sent[f.Name] = fv.String()
			}
		}
		return ps.saveSkill(ctx, req, params, sent)
	})
}
