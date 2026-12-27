// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The database's own error names the server's insides, so a workspace's agent
// reads a plain line in its place.
func TestAWorkspaceToolTellsADatabaseFailurePlainly(t *testing.T) {
	broken := fmt.Errorf("read: %w", &pgconn.PgError{Message: `relation "tasks" does not exist`, Code: "42P01"})
	ps := &WorkspaceServer{
		listTasks:    func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, broken },
		getNextTask:  func(context.Context, []string) (entity.Task, error) { return entity.Task{}, broken },
		getTask:      func(context.Context, int64) (entity.Task, error) { return entity.Task{}, broken },
		publishEvent: func(context.Context, string, string, []entity.EventFAQ, WorkflowRunContext) error { return broken },
		loadMemory: func(context.Context, string) (string, int64, bool, error) {
			return "", 0, false, broken
		},
	}
	ctx := context.Background()
	answers := map[string]func() *mcp.CallToolResult{
		"stats": func() *mcp.CallToolResult {
			res, _, _ := ps.handleGetWorkspace(ctx, nil, nil)
			return res
		},
		"next task": func() *mcp.CallToolResult {
			res, _, _ := ps.handleGetTask(ctx, nil, GetTaskParams{})
			return res
		},
		"task": func() *mcp.CallToolResult {
			res, _, _ := ps.handleGetTask(ctx, nil, GetTaskParams{TaskID: "1a"})
			return res
		},
		"event": func() *mcp.CallToolResult {
			res, _, _ := ps.handlePublishEvent(ctx, nil, PublishEventParams{Name: "done"})
			return res
		},
		"memory": func() *mcp.CallToolResult {
			res, _, _ := ps.handleLoadMemory(ctx, nil, LoadMemoryParams{})
			return res
		},
		// Wrapped on its way out, and told apart still.
		"card": func() *mcp.CallToolResult {
			_, err := ps.findCard(ctx, 1, "s")
			return toolError("%v", err)
		},
		"site": func() *mcp.CallToolResult { return siteToolError("failed to list shared websites: %v", broken) },
	}
	for name, answer := range answers {
		res := answer()
		got := res.Content[0].(*mcp.TextContent).Text
		if !res.IsError || !strings.HasSuffix(got, dberr.ErrFailed.Error()) || strings.Contains(got, "relation") {
			t.Errorf("%s answered %q", name, got)
		}
	}
	if got := toolError("failed: %v", entity.ErrNotFound).Content[0].(*mcp.TextContent).Text; got != "failed: "+entity.ErrNotFound.Error() {
		t.Errorf("an error an agent can act on reads %q", got)
	}
}

// An answer that formats an error itself, or hands toolError its words alone,
// gets past the filter.
func TestEveryErrorAnswerGoesThroughTheFilter(t *testing.T) {
	past := regexp.MustCompile(`TextContent\{Text:.*\berr\b|[tT]oolError\(.*\.Error\(\)`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if past.MatchString(line) {
				t.Errorf("%s:%d: give the error itself to toolError", file, i+1)
			}
		}
	}
}
