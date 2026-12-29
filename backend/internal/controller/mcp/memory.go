// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Per-workspace memory: what an agent chooses to remember about a workspace,
// so that what it learned in one task is still there in the next.
//
// The memory belongs to the workspace rather than to the agent that wrote it,
// so several agents working the same workspace share one set of notes. Any
// number of named memories can live side by side; memory.md is the one agents
// are told to read first, which makes it the natural place for an index to the
// rest.
//
// Both limits below are enforced here rather than in the repository, because
// this is where there is a caller to answer. An agent that is told its memory
// was too large can split it and try again; an agent whose memory was silently
// cut in half at the storage layer has no idea anything went wrong.

const (
	// DefaultMemoryName is what both tools read and write when given no name.
	// The index, by convention — an agent that calls loadMemory with no
	// arguments should land on something that tells it what else is here.
	//
	// Stored lowercase like every other name, so an agent that asks for
	// MEMORY.md — the spelling the README-style convention suggests — lands on
	// the same memory rather than creating a second one beside it.
	DefaultMemoryName = entity.DefaultMemoryName

	// MaxMemoryNameLength matches the column. Counted in characters, as the
	// column is.
	MaxMemoryNameLength = 32

	// DefaultMaxMemoryBytes is MaxMemoryBytes when memory.maxFileSize is unset.
	DefaultMaxMemoryBytes = 16 * 1024

	// BuiltMemoryVersion is the version LoadMemoryFunc gives a memory built at
	// load and never stored, like a team workspace's index: load offers no
	// version to save it with, since none would ever be accepted.
	BuiltMemoryVersion = entity.BuiltMemoryVersion
)

// MaxMemoryBytes caps one memory, in bytes of UTF-8. Set once at startup from
// memory.maxFileSize, before anything is served, and never above
// model.MaxMemoryContentBytes, which the database refuses.
var MaxMemoryBytes = DefaultMaxMemoryBytes

// LoadMemoryFunc reads one of the workspace's memories.
//
// `found` is separate from `err` because a memory that was never written is
// the ordinary case, not a failure: every agent's first call on a fresh
// workspace misses, and answering that with an error would teach agents to
// stop asking.
type LoadMemoryFunc func(ctx context.Context, name string) (content string, version int64, found bool, err error)

// SaveMemoryFunc writes one of the workspace's memories if it is still at
// version, the one its writer read (0 creates it), and returns its new
// version. A memory changed or created since is entity.ErrVersionConflict, one
// deleted since entity.ErrNotFound.
type SaveMemoryFunc func(ctx context.Context, name string, content string, version int64) (int64, error)

// DeleteMemoryFunc removes one of the workspace's memories.
//
// `deleted` mirrors LoadMemoryFunc's `found`: deleting a memory that was never
// written (or already deleted) is not a failure, so the tool can say plainly
// that there was nothing to remove instead of erroring on a harmless retry.
type DeleteMemoryFunc func(ctx context.Context, name string) (deleted bool, err error)

// LoadMemoryParams is the input to the loadMemory tool.
type LoadMemoryParams struct {
	Name string `json:"name,omitempty" jsonschema:"Which memory to read, at most 32 characters, a workspace id in front not counted. Defaults to memory.md, the index that says what else this workspace remembers."`
}

// SaveMemoryParams is the input to the saveMemory tool.
type SaveMemoryParams struct {
	Name    string `json:"name,omitempty" jsonschema:"Which memory to write, at most 32 characters, a workspace id in front not counted. Defaults to memory.md, the index that says what else this workspace remembers."`
	Content string `json:"content" jsonschema:"The full new content. This replaces the memory entirely — there is no append, so include everything worth keeping."`
	Version int64  `json:"version,omitempty" jsonschema:"The memory's version, as load last showed it. Required to change a memory that exists, refused if it has changed since; leave it out to create one."`
}

// DeleteMemoryParams is the input to the deleteMemory tool.
type DeleteMemoryParams struct {
	Name string `json:"name,omitempty" jsonschema:"Which memory to delete, at most 32 characters, a workspace id in front not counted. Defaults to memory.md, the index that says what else this workspace remembers."`
}

// memoryNamePattern is the shape a stored name takes: a lowercase slug with a
// .md suffix. Hyphens separate words and never double up or sit at an edge.
//
// Being this strict is what lets `memory://<name>` links inside a memory be
// parsed at all — a name with a space in it is not a URL — and it rules out
// path separators, control characters and everything else in one rule rather
// than a list of individual refusals.
var memoryNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*\.md$`)

// workspaceIDPattern is a workspace id as a memory name may start with one,
// "<workspaceId>/memory.md": 11 base62 characters, as ids are written, case
// kept. Any other first part, like "notes/", is still refused.
var workspaceIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{11}$`)

// resolveMemoryName turns what an agent asked for into the name to store under.
//
// Strict about what is kept, forgiving about what is accepted: case is folded
// and surrounding whitespace dropped, so MEMORY.md, Memory.md and memory.md are
// one memory rather than three that each look like the only one. Anything that
// is still not a valid name after that is refused rather than repaired — a name
// bent into shape files the memory somewhere the agent did not choose, and its
// next load will miss.
//
// Folding here rather than in a query is deliberate. AgentRQ runs on SQLite and
// Postgres, `=` is case-sensitive by default in both, and a NOCASE collation
// does not port between them — so canonicalising once at this boundary is what
// makes the unique key behave the same on either database.
//
// A name may start with a workspace id and a slash, as a team's memory index
// lists a member's: the id keeps its case, and the rest is resolved as any
// name is.
func resolveMemoryName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if id, rest, ok := strings.Cut(trimmed, "/"); ok {
		if !workspaceIDPattern.MatchString(id) {
			return "", fmt.Errorf("memory name %q is not usable; a name may start with a workspace id and a slash, like %q", name, "0ZzhYQG2qtl/"+DefaultMemoryName)
		}
		resolved, err := resolvePlainMemoryName(rest)
		if err != nil {
			// The example keeps the workspace, or a retry would use our own.
			if withMD := strings.ToLower(strings.TrimSpace(rest)) + ".md"; memoryNamePattern.MatchString(withMD) {
				return "", memoryNameError(trimmed, id+"/"+withMD)
			}
			return "", err
		}
		return id + "/" + resolved, nil
	}
	return resolvePlainMemoryName(trimmed)
}

// resolvePlainMemoryName is resolveMemoryName for a name with no workspace.
func resolvePlainMemoryName(trimmed string) (string, error) {
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return DefaultMemoryName, nil
	}

	canonical := strings.ToLower(trimmed)
	if n := utf8.RuneCountInString(canonical); n > MaxMemoryNameLength {
		return "", fmt.Errorf("memory name is %d characters; the limit is %d", n, MaxMemoryNameLength)
	}
	if !memoryNamePattern.MatchString(canonical) {
		// The name left without .md is refused too, with itself as the example.
		if memoryNamePattern.MatchString(canonical + ".md") {
			return "", memoryNameError(trimmed, canonical+".md")
		}
		return "", memoryNameError(trimmed, "release-notes.md")
	}
	return canonical, nil
}

// MemoryRule holds a memory written some other way than saveMemory, as an
// account import writes one, to saveMemory's rules: its name as stored, or
// why it cannot be.
func MemoryRule(name, content string) (string, error) {
	resolved, err := resolvePlainMemoryName(name)
	if err != nil {
		return "", err
	}
	return resolved, validateMemoryContent(content)
}

// memoryNameError refuses name, with example as the one to send instead.
func memoryNameError(name, example string) error {
	return fmt.Errorf("memory name %q is not usable; names are lowercase words joined by single hyphens and ending in .md, like %q", name, example)
}

// validateMemoryContent refuses a memory that is over the cap.
//
// Refusing rather than truncating: an agent told that its memory is too large
// can decide what to drop, which is a judgement only it can make.
func validateMemoryContent(content string) error {
	if n := len(content); n > MaxMemoryBytes {
		return fmt.Errorf("memory is %d bytes; the limit is %d bytes (%d KiB). Split it across named memories and list them in %s", n, MaxMemoryBytes, MaxMemoryBytes/1024, DefaultMemoryName)
	}
	return nil
}

// toolError is a tool's failure as the agent reads it. Every answer that
// carries an error is made here, so that the database's own stays in the log:
// pass the error itself, and wrap one with %w, or it cannot be told apart.
func toolError(format string, args ...any) *mcp.CallToolResult {
	for i, a := range args {
		if err, ok := a.(error); ok {
			args[i] = dberr.Public(err, "[mcp] a tool call failed in the database")
		}
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}},
	}
}

func (ps *WorkspaceServer) handleLoadMemory(ctx context.Context, req *mcp.CallToolRequest, params LoadMemoryParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "loadMemory", clientIdentityFromRequest(req))

	name, err := resolveMemoryName(params.Name)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if ps.loadMemory == nil {
		return toolError("memory is not available on this server"), nil, nil
	}

	content, version, found, err := ps.loadMemory(ctx, name)
	if err != nil {
		return toolError("failed to load memory %q: %v", name, err), nil, nil
	}
	if !found {
		// Not an error: this is what a fresh workspace looks like, and saying
		// so plainly is what tells the agent to write one.
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{
				Text: fmt.Sprintf("No memory saved under %q yet. Use memory save to write one.", name),
			}},
		}, nil, nil
	}

	if version == BuiltMemoryVersion {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: content},
				&mcp.TextContent{Text: "Built at each load, never saved: to change your own memory, load the one marked as yours by its full name and save it under that name, with the version that load shows."},
			},
		}, nil, nil
	}

	// The version is a block of its own, so the first block is the memory
	// exactly as saved.
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: content},
			&mcp.TextContent{Text: fmt.Sprintf("Version %d: send \"version\": %d with memory save.", version, version)},
		},
	}, nil, nil
}

func (ps *WorkspaceServer) handleSaveMemory(ctx context.Context, req *mcp.CallToolRequest, params SaveMemoryParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "saveMemory", clientIdentityFromRequest(req))

	name, err := resolveMemoryName(params.Name)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if err := validateMemoryContent(params.Content); err != nil {
		return toolError("%v", err), nil, nil
	}
	if ps.saveMemory == nil {
		return toolError("memory is not available on this server"), nil, nil
	}

	version, err := ps.saveMemory(ctx, name, params.Content, params.Version)
	switch {
	case errors.Is(err, entity.ErrVersionConflict) && params.Version == 0:
		return toolError("memory %q already exists. Load it, merge your change into what is there, and save with the version load shows.", name), nil, nil
	case errors.Is(err, entity.ErrVersionConflict):
		return toolError("memory %q has changed since version %d, probably saved by another agent. Load it again, merge your change into what is there now, and save with the new version.", name, params.Version), nil, nil
	case errors.Is(err, entity.ErrNotFound):
		return toolError("memory %q was deleted since you read it. Save it without a version to create it again.", name), nil, nil
	case err != nil:
		return toolError("failed to save memory %q: %v", name, err), nil, nil
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{
			Text: fmt.Sprintf("Saved %q (%d bytes), now at version %d.", name, len(params.Content), version),
		}},
	}, nil, nil
}

func (ps *WorkspaceServer) handleDeleteMemory(ctx context.Context, req *mcp.CallToolRequest, params DeleteMemoryParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "deleteMemory", clientIdentityFromRequest(req))

	name, err := resolveMemoryName(params.Name)
	if err != nil {
		return toolError("%v", err), nil, nil
	}
	if ps.deleteMemory == nil {
		return toolError("memory is not available on this server"), nil, nil
	}

	deleted, err := ps.deleteMemory(ctx, name)
	if err != nil {
		return toolError("failed to delete memory %q: %v", name, err), nil, nil
	}
	if !deleted {
		// Not an error: deleting something that was never written, or was
		// already removed, ends in the same state the caller wanted.
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{
				Text: fmt.Sprintf("No memory was stored under %q; nothing to delete.", name),
			}},
		}, nil, nil
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Deleted %q.", name)}},
	}, nil, nil
}
