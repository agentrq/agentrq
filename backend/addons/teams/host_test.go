// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

// The team code's reads are the host's own: each passes its arguments
// through and answers what the host answers.
func TestHostReadsAreTheHosts(t *testing.T) {
	ctx := context.Background()
	var asked []string
	ask := func(name string, args ...any) {
		asked = append(asked, strings.TrimSpace(fmt.Sprintln(append([]any{name}, args...)...)))
	}
	body := json.RawMessage(`{"ok":true}`)
	file := addon.File{Filename: "a.txt", Data: []byte("a")}
	r := hostReads{addon.Host{
		Users: func(_ context.Context, ids []int64) (map[int64]addon.User, error) {
			ask("Users", ids)
			return map[int64]addon.User{1: {ID: 1, Name: "Alice"}}, nil
		},
		UserByEmail: func(_ context.Context, email string) (addon.User, error) {
			ask("UserByEmail", email)
			return addon.User{ID: 2, Email: email}, nil
		},
		Seats: func(context.Context) (addon.Seats, error) {
			ask("Seats")
			return addon.Seats{Max: 5, Taken: 3}, nil
		},
		PostTask: func(_ context.Context, t addon.NewTask) (addon.PostedTask, error) {
			ask("PostTask", t.Title)
			return addon.PostedTask{ID: 9, Body: body}, nil
		},
		Tasks: func(_ context.Context, q addon.TaskQuery) ([]json.RawMessage, error) {
			ask("Tasks", q.WorkspaceIDs)
			return []json.RawMessage{body}, nil
		},
		Task: func(_ context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
			ask("Task", workspaceID, taskID)
			return body, nil
		},
		TaskPlan: func(_ context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
			ask("TaskPlan", workspaceID, taskID)
			return body, nil
		},
		Attachment: func(_ context.Context, workspaceID, taskID int64, id string) (addon.File, error) {
			ask("Attachment", workspaceID, taskID, id)
			return file, nil
		},
		TaskStats: func(_ context.Context, q addon.StatsQuery) (json.RawMessage, error) {
			ask("TaskStats", q.Range)
			return body, nil
		},
		Memories: func(_ context.Context, workspaceID int64) (json.RawMessage, error) {
			ask("Memories", workspaceID)
			return body, nil
		},
		Memory: func(_ context.Context, workspaceID int64, name string) (json.RawMessage, error) {
			ask("Memory", workspaceID, name)
			return body, nil
		},
		PanoDoc: func(_ context.Context, userID, docID int64) (json.RawMessage, error) {
			ask("PanoDoc", userID, docID)
			return body, nil
		},
		PanoFile: func(_ context.Context, userID, docID, fileID int64) (addon.File, error) {
			ask("PanoFile", userID, docID, fileID)
			return file, nil
		},
	}}
	var got []any
	keep := func(v any, err error) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	keep(r.Users(ctx, []int64{1}))
	keep(r.UserByEmail(ctx, "b@example.com"))
	keep(r.Seats(ctx))
	keep(r.PostTask(ctx, addon.NewTask{Title: "hi"}))
	keep(r.Tasks(ctx, addon.TaskQuery{WorkspaceIDs: []int64{7}}))
	keep(r.Task(ctx, 7, 8))
	keep(r.TaskPlan(ctx, 7, 8))
	keep(r.Attachment(ctx, 7, 8, "att"))
	keep(r.TaskStats(ctx, addon.StatsQuery{Range: "7d"}))
	keep(r.Memories(ctx, 7))
	keep(r.Memory(ctx, 7, "notes"))
	keep(r.PanoDoc(ctx, 1, 3))
	keep(r.PanoFile(ctx, 1, 3, 4))

	wantAsked := []string{
		"Users [1]", "UserByEmail b@example.com", "Seats", "PostTask hi", "Tasks [7]", "Task 7 8", "TaskPlan 7 8",
		"Attachment 7 8 att", "TaskStats 7d", "Memories 7", "Memory 7 notes", "PanoDoc 1 3", "PanoFile 1 3 4",
	}
	if !reflect.DeepEqual(asked, wantAsked) {
		t.Errorf("asked the host %q, want %q", asked, wantAsked)
	}
	want := []any{
		map[int64]addon.User{1: {ID: 1, Name: "Alice"}}, addon.User{ID: 2, Email: "b@example.com"}, addon.Seats{Max: 5, Taken: 3},
		addon.PostedTask{ID: 9, Body: body}, []json.RawMessage{body}, body, body, file, body, body, body, body, file,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answered %v, want %v", got, want)
	}
}

// A workspace request that names no account is refused as an invalid
// request, in those words.
func TestAnInvalidRequestSaysSo(t *testing.T) {
	_, _, err := skillOwner(addon.Host{})(context.Background(), 7, "")
	if err == nil || err.Error() != "invalid request" {
		t.Errorf("err = %v, want invalid request", err)
	}
}
