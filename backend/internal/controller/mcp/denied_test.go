// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// native is a native agent's approval of command, waiting on task 42.
func (c *cards) native(t *testing.T, id, command string) string {
	t.Helper()
	request := "acp1:one:s1:" + id
	c.ask("one", agentlink.PermissionRequest{RequestID: request, ToolName: "Execute", Description: command, InputPreview: "{}"})
	return request
}

func (c *cards) answer(t *testing.T, request, behavior string) {
	t.Helper()
	if err := c.ps.SendPermissionVerdict(context.Background(), byID(42, request, behavior)); err != nil {
		t.Fatal(err)
	}
}

// The command of a turn's denial is the person's last answer in it, and only
// when that was a no.
func TestDeniedCommand(t *testing.T) {
	ctx := context.Background()
	since := time.Now().Add(-time.Second)
	denied := func(c *cards) string { return c.ps.DeniedCommand(ctx, 42, since).Command }
	start := func(t *testing.T) *cards {
		c := newCards(t)
		attachLink(c.ps, "one")
		return c
	}

	t.Run("a person's no, until they allow something after it", func(t *testing.T) {
		c := start(t)
		if got := denied(c); got != "" {
			t.Errorf("with no card: %q", got)
		}
		c.answer(t, c.native(t, "c1", "rm -rf build"), "deny")
		waiting := c.native(t, "c2", "ls")
		if got := denied(c); got != "rm -rf build" {
			t.Errorf("denied %q", got)
		}
		c.answer(t, waiting, "allow")
		if got := denied(c); got != "" {
			t.Errorf("after an allow: %q", got)
		}
	})

	t.Run("answered in the order given, not asked", func(t *testing.T) {
		c := start(t)
		first, second := c.native(t, "c1", "make"), c.native(t, "c2", "rm x")
		c.answer(t, second, "allow")
		time.Sleep(time.Millisecond)
		c.answer(t, first, "deny")
		if got := denied(c); got != "make" {
			t.Errorf("denied %q", got)
		}
	})

	t.Run("not a no of an earlier turn, nor of an MCP agent", func(t *testing.T) {
		c := start(t)
		c.answer(t, c.native(t, "c1", "rm x"), "deny")
		if got := c.ps.DeniedCommand(ctx, 42, time.Now().Add(time.Second)).Command; got != "" {
			t.Errorf("a turn begun since: %q", got)
		}
		c.msgs[42] = []entity.Message{{ID: 1, CreatedAt: time.Now(), MetadataJSON: []byte(`{"type":"permission_request","requestId":"mcp-1","status":"deny","description":"rm"}`)}}
		if got := denied(c); got != "" {
			t.Errorf("an MCP agent's: %q", got)
		}
	})

	t.Run("not the server's own no, and not a command without a title", func(t *testing.T) {
		c := start(t)
		card := func(metadata string) {
			c.msgs[42] = []entity.Message{{ID: 1, CreatedAt: time.Now(), MetadataJSON: []byte(`{"type":"permission_request","requestId":"acp1:x",` + metadata + `}`)}}
		}
		card(`"status":"deny","taskClosed":"archived","description":"rm"`)
		if got := denied(c); got != "" {
			t.Errorf("a refusal of the server's: %q", got)
		}
		card(`"status":"cancelled","description":"rm"`)
		if got := denied(c); got != "" {
			t.Errorf("a withdrawn request: %q", got)
		}
		card(`"status":"deny","toolName":"Execute","hadAnswerAt":"2026-12-27T10:00:00Z"`)
		if got := denied(c); got != "Execute" {
			t.Errorf("with no title: %q", got)
		}
		card(`"status":"deny","description":"` + strings.Repeat("a", deniedCommandRunes+1) + `"`)
		if got := denied(c); !strings.HasSuffix(got, "[1 more characters left out]") {
			t.Errorf("a long command ends %q", got[len(got)-40:])
		}
	})

	t.Run("not on a task the person is done with, or one that cannot be read", func(t *testing.T) {
		c := start(t)
		c.answer(t, c.native(t, "c1", "rm x"), "deny")
		read := c.ps.getTask
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := read(ctx, id)
			task.Status = "rejected"
			return task, err
		}
		if got := denied(c); got != "" {
			t.Errorf("a rejected task: %q", got)
		}
		c.ps.getTask, c.readErr = read, errNoDatabase
		if got := denied(c); got != "" {
			t.Errorf("an unread task: %q", got)
		}
	})
}

// The note keeps the command until the agent has been told of it, whatever
// else is written meanwhile, an error of AgentRQ's own too.
func TestStoppedOnDeny(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	stopped := func() (string, int64) {
		d, note := c.ps.StoppedOnDeny(ctx, 42)
		return d.Command, note
	}
	if got, _ := stopped(); got != "" {
		t.Errorf("an empty task: %q", got)
	}
	for _, command := range []string{"rm old", "rm x"} {
		if err := c.ps.PostDeniedNote(ctx, "one", 42, "⚠️ The agent stopped because you denied a command.", agentlink.Denial{Command: command}); err != nil {
			t.Fatal(err)
		}
	}
	c.msgs[42] = append(c.msgs[42], entity.Message{ID: 900, Sender: "agent", Text: "⚠️ The agent hit an error: sign in", MetadataJSON: []byte(`{}`)},
		entity.Message{ID: 901, Sender: "human"})
	got, note := stopped()
	if got != "rm x" || note == 0 {
		t.Errorf("stopped on %q, note %d", got, note)
	}
	held := func() string {
		d, _ := stopped()
		return d
	}
	c.readErr = errNoDatabase // as for a task moved to another workspace
	c.ps.ToldOfDeny(ctx, 42, note)
	c.readErr = nil
	if held() != "rm x" {
		t.Error("ticked off on a task that is not this workspace's")
	}
	write := c.ps.updateMessageMetadata
	c.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return errNoDatabase }
	c.ps.ToldOfDeny(ctx, 42, note)
	c.ps.updateMessageMetadata = nil
	c.ps.ToldOfDeny(ctx, 42, note)
	c.ps.updateMessageMetadata = write
	c.ps.ToldOfDeny(ctx, 42, note)
	if got := held(); got != "" {
		t.Errorf("once told: %q", got)
	}
	c.readErr = errNoDatabase
	if got := held(); got != "" {
		t.Errorf("an unread task: %q", got)
	}
}

func TestPostDeniedNoteInAnArchivedWorkspace(t *testing.T) {
	c := newCards(t)
	archive(c.ps)
	if err := c.ps.PostDeniedNote(context.Background(), "one", 42, "note", agentlink.Denial{Command: "rm"}); !errors.Is(err, ErrWorkspaceArchived) {
		t.Errorf("err = %v", err)
	}
	if len(c.msgs[42]) != 0 {
		t.Errorf("posted %d", len(c.msgs[42]))
	}
}

// The command is what the call was given where it says so, since its title can
// be the tool's name alone.
func TestDeniedCommandFromTheInput(t *testing.T) {
	c := newCards(t)
	for name, k := range map[string]struct{ metadata, want, by string }{
		"cmd":                       {`"description":"Bash","toolName":"Bash","inputPreview":"{\"cmd\":\"ls -la\"}"`, "ls -la", ""},
		"command":                   {`"description":"rm -rf build","inputPreview":"{\"command\":\"sh -c 'rm -rf build'\"}"`, "sh -c 'rm -rf build'", ""},
		"an argument list":          {`"description":"Bash","toolName":"Bash","inputPreview":"{\"command\":[\"bash\",\"-lc\",\"ls\"]}"`, "bash -lc ls", ""},
		"a bare title, other input": {`"description":"Edit","toolName":"Edit","inputPreview":"{\"path\":\"a\"}"`, `Edit {"path":"a"}`, ""},
		"input cut short":           {`"description":"Bash","toolName":"Bash","inputPreview":"{\"cmd\":\"ls"`, `Bash {"cmd":"ls`, ""},
		"a title that says it":      {`"description":"Edit a","toolName":"Edit","inputPreview":"{\"path\":\"a\"}"`, "Edit a", ""},
		"an extension's no":         {`"description":"rm","inputPreview":"{}","decidedBy":"guard"`, "rm", "guard"},
	} {
		c.msgs[42] = []entity.Message{{ID: 1, CreatedAt: time.Now(), MetadataJSON: []byte(`{"type":"permission_request","requestId":"acp1:x","status":"deny",` + k.metadata + `}`)}}
		if got := c.ps.DeniedCommand(context.Background(), 42, time.Time{}); got.Command != k.want || got.By != k.by {
			t.Errorf("%s: %+v, want %q by %q", name, got, k.want, k.by)
		}
	}
}

// The note keeps who said no.
func TestPostDeniedNoteKeepsWhoDecided(t *testing.T) {
	c := newCards(t)
	ctx := context.Background()
	want := agentlink.Denial{Command: "rm", By: "guard"}
	if err := c.ps.PostDeniedNote(ctx, "one", 42, "note", want); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ps.StoppedOnDeny(ctx, 42); got != want {
		t.Errorf("got %+v", got)
	}
}

func TestBlockAfterDeny(t *testing.T) {
	c := newCards(t)
	ctx := context.Background()
	since := time.Now()
	if blocked, err := c.ps.BlockAfterDeny(ctx, "one", 42, since, nil); blocked || err != nil {
		t.Errorf("with no store: %v, %v", blocked, err)
	}
	c.ps.SetDenyBlock(func(_ context.Context, taskID int64, at time.Time, except []int64) (bool, error) {
		if taskID != 42 || !at.Equal(since) || len(except) != 1 {
			t.Errorf("asked %d since %v except %v", taskID, at, except)
		}
		return true, nil
	})
	if blocked, err := c.ps.BlockAfterDeny(ctx, "one", 42, since, []int64{5}); !blocked || err != nil {
		t.Errorf("%v, %v", blocked, err)
	}
}
