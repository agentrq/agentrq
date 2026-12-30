// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang/mock/gomock"
)

func TestCreateTaskAttachmentSchema(t *testing.T) {
	ctx := context.Background()
	ps := &WorkspaceServer{}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "createTask"}, ps.handleCreateTask)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 1 {
		t.Fatalf("expected one tool, got %d", len(listed.Tools))
	}
	raw, err := json.Marshal(listed.Tools[0].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Items struct {
				Type       string `json:"type"`
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("attachment items must have an object schema: %v", err)
	}
	items := schema.Properties["attachments"].Items
	if items.Type != "object" {
		t.Fatalf("attachment items type = %q, want object", items.Type)
	}
	for _, field := range []string{"id", "filename", "mimeType", "data", "textContent"} {
		if items.Properties[field].Type != "string" {
			t.Errorf("attachment field %s must have a string schema", field)
		}
	}
	// Only the server makes an attachment's link.
	if _, ok := items.Properties["url"]; ok {
		t.Error("createTask offers an attachment url")
	}
}

// TestCreateTaskStoresAttachments checks createTask files an attachment's
// content in storage, as reply does, rather than in the task row, and keeps
// the link a public store gives it.
func TestCreateTaskStoresAttachments(t *testing.T) {
	for name, tc := range map[string]struct {
		input string
		link  string
		want  []entity.Attachment
	}{
		"none": {input: `{"title":"test","body":"test"}`},
		"local": {
			input: `{"title":"test","body":"test","attachments":[{"id":"att-1","filename":"hello.txt","mimeType":"text/plain","data":"aGVsbG8K"}]}`,
			want:  []entity.Attachment{{Filename: "hello.txt", MimeType: "text/plain"}},
		},
		"public": {
			input: `{"title":"test","body":"test","attachments":[{"id":"att-1","filename":"hello.txt","mimeType":"text/plain","data":"aGVsbG8K"}]}`,
			link:  "https://agentrq.example/storage/artifacts",
			want:  []entity.Attachment{{Filename: "hello.txt", MimeType: "text/plain", URL: "https://agentrq.example/storage/artifacts/w-00000000007/0000000001z/"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var params CreateTaskParams
			if err := json.Unmarshal([]byte(tc.input), &params); err != nil {
				t.Fatal(err)
			}
			ctrl := gomock.NewController(t)
			ids := mock_idgen.NewMockService(ctrl)
			ids.EXPECT().NextID().Return(int64(123)).AnyTimes()
			psub := mock_pubsub.NewMockService(ctrl)
			psub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)
			local, err := storage.NewNested(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			store := local
			if tc.link != "" {
				if store, err = storage.NewNestedPublic(t.TempDir(), tc.link); err != nil {
					t.Fatal(err)
				}
				local = store
			}
			var stored entity.Task
			ps := &WorkspaceServer{
				workspaceID: 7, idgen: ids, bus: eventbus.New(), pubsub: psub, storage: store,
				createTask: func(_ context.Context, task entity.Task) (entity.Task, error) {
					stored = task
					return task, nil
				},
			}
			result, _, err := ps.handleCreateTask(context.Background(), nil, params)
			if err != nil || result.IsError {
				t.Fatalf("createTask failed: %v, %v", result, err)
			}
			got := stored.Attachments
			// A fresh server-made id, which the link names.
			for i := range got {
				if got[i].ID != "0000000001z" {
					t.Fatalf("id %q", got[i].ID)
				}
				tc.want[i].ID, tc.want[i].Size = got[i].ID, int64(len("hello\n"))
				if tc.want[i].URL != "" {
					tc.want[i].URL += got[i].ID
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("stored attachments = %#v, want %#v", got, tc.want)
			}
			// Filed under the task being created, whose id is the one it is stored with.
			for _, a := range got {
				if raw, err := storage.LoadAttachment(local, 0, 7, storage.AttachmentRef{TaskID: stored.ID, ID: a.ID}); err != nil || stored.ID != 123 || string(raw) != "hello\n" {
					t.Errorf("stored file %s = %q, %v", a.ID, raw, err)
				}
			}
		})
	}
}

// A file over the server's limit is named to the agent, and nothing is written.
func TestAFileTooLargeIsRefusedByName(t *testing.T) {
	ids := mock_idgen.NewMockService(gomock.NewController(t))
	ids.EXPECT().NextID().Return(int64(123)).AnyTimes()
	store, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ps := &WorkspaceServer{
		workspaceID: 7, idgen: ids, bus: eventbus.New(), storage: store,
		createTask: func(context.Context, entity.Task) (entity.Task, error) {
			t.Error("a task was made")
			return entity.Task{}, nil
		},
	}
	files := []AttachmentParam{{Filename: "big.log", TextContent: strings.Repeat("x", entity.AttachmentMaxBytes()+1)}}
	created, _, _ := ps.handleCreateTask(context.Background(), nil, CreateTaskParams{Title: "t", Body: "b", Attachments: files})
	replied, _, _ := ps.handleReply(context.Background(), nil, ReplyParams{TaskID: "00000000010", Text: "hi", Attachments: files})
	for name, res := range map[string]*mcp.CallToolResult{"create": created, "reply": replied} {
		if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.HasPrefix(text, `"big.log" is 4.1 MB, and a file may be at most 4 MB`) {
			t.Errorf("%s answered %q", name, text)
		}
	}
}
