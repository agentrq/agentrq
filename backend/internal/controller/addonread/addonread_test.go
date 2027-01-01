// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addonread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/mustafaturan/monoflake"
)

// owner answers the owner's reads, and records whom each was made as.
type owner struct {
	err    error
	as     []string
	listed []int64
	list   entity.ListTasksRequest
	stats  entity.GetStatsOfWorkspacesRequest
}

func (o *owner) GetTask(_ context.Context, rq entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.GetTaskResponse{Task: entity.Task{ID: rq.TaskID, WorkspaceID: rq.WorkspaceID, Title: "t"}}, o.err
}

func (o *owner) GetTaskPlan(_ context.Context, rq entity.GetTaskPlanRequest) (*entity.GetTaskPlanResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.GetTaskPlanResponse{Plan: &entity.TaskPlan{ID: 8, Content: "# Plan"}}, o.err
}

func (o *owner) GetAttachment(_ context.Context, rq entity.GetAttachmentRequest) (*entity.GetAttachmentResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.GetAttachmentResponse{Filename: rq.AttachmentID + ".txt", MimeType: "text/plain", Data: []byte("x")}, o.err
}

func (o *owner) SystemListTasksInWorkspaces(_ context.Context, rq entity.ListTasksRequest, ids []int64) (*entity.ListTasksResponse, error) {
	o.list, o.listed = rq, ids
	return &entity.ListTasksResponse{Tasks: []entity.Task{{ID: 1, WorkspaceID: ids[0]}, {ID: 2, WorkspaceID: ids[0]}}}, o.err
}

func (o *owner) SystemGetDetailedStatsOfWorkspaces(_ context.Context, rq entity.GetStatsOfWorkspacesRequest) (*entity.GetDetailedWorkspaceStatsResponse, error) {
	o.stats = rq
	return &entity.GetDetailedWorkspaceStatsResponse{Summary: entity.WorkspaceStatsSummary{TasksCompleted: 3}}, o.err
}

func (o *owner) ListMemories(_ context.Context, rq entity.ListMemoriesRequest) (*entity.ListMemoriesResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.ListMemoriesResponse{Memories: []entity.Memory{{ID: 3, WorkspaceID: rq.WorkspaceID, Name: "memory.md", SizeBytes: 5}}}, o.err
}

func (o *owner) GetMemory(_ context.Context, rq entity.GetMemoryRequest) (*entity.GetMemoryResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.GetMemoryResponse{Memory: entity.Memory{ID: 3, WorkspaceID: rq.WorkspaceID, Name: rq.Name, Content: "notes"}}, o.err
}

func (o *owner) GetPanoDoc(_ context.Context, rq entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error) {
	o.as = append(o.as, rq.UserID)
	if !rq.IncludeComments || !rq.IncludeAttachments {
		return nil, errors.New("read as the doc route reads it: with comments and attachments")
	}
	return &entity.GetPanoDocResponse{Doc: entity.PanoDoc{ID: rq.ID, Title: "Plan", Comments: []entity.PanoComment{{ID: 4, Body: "c"}}}}, o.err
}

func (o *owner) GetPanoFile(_ context.Context, rq entity.GetPanoFileRequest) (*entity.GetAttachmentResponse, error) {
	o.as = append(o.as, rq.UserID)
	return &entity.GetAttachmentResponse{Filename: "chart.png", MimeType: "image/png", Data: []byte("png")}, o.err
}

// workspaces has one owner for every workspace; 0 is a deleted one.
type workspaces struct {
	userID int64
	err    error
}

func (w *workspaces) SystemGetWorkspace(_ context.Context, id int64) (model.Workspace, error) {
	return model.Workspace{ID: id, UserID: w.userID}, w.err
}

// The accounts: 1 and 2 only, and as many accounts as counted.
func (w *workspaces) SystemListUsers(_ context.Context, ids []int64) ([]model.User, error) {
	var out []model.User
	for _, id := range ids {
		if id == 1 || id == 2 {
			out = append(out, model.User{ID: id, Name: fmt.Sprint("user ", id), Email: fmt.Sprintf("U%d@example.com", id), Picture: "https://s3/b/p"})
		}
	}
	return out, w.err
}

func (w *workspaces) FindUserByEmailFold(_ context.Context, email string) (model.User, error) {
	if w.err != nil {
		return model.User{}, w.err
	}
	if strings.EqualFold(email, "u1@example.com") {
		return model.User{ID: 1, Name: "user 1", Email: "U1@example.com"}, nil
	}
	return model.User{}, entity.ErrNotFound
}

func (w *workspaces) CountUsers(context.Context) (int64, error) { return 3, w.err }

type maxUsers int

func (m maxUsers) Limits(context.Context) license.Limits { return license.Limits{MaxUsers: int(m)} }

// Accounts read as the host reads them; seats are counted only under a
// limit.
func TestAccounts(t *testing.T) {
	ctx := context.Background()
	// A picture saved at a bucket that is private now is one an add-on can show.
	storedlink.SetMoves(storedlink.Move{From: "https://s3/b", To: "https://app/storage"})
	defer storedlink.SetMoves()
	ws := &workspaces{}
	r := New(nil, ws, nil, false)
	us, err := r.Users(ctx, []int64{1, 2, 9})
	if err != nil || len(us) != 2 || us[1] != (addon.User{ID: 1, Name: "user 1", Email: "U1@example.com", Picture: "https://app/storage/p"}) || us[2].Name != "user 2" {
		t.Errorf("users %+v, %v", us, err)
	}
	if u, err := r.UserByEmail(ctx, "u1@EXAMPLE.com"); err != nil || u.ID != 1 {
		t.Errorf("by email %+v, %v", u, err)
	}
	if _, err := r.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("no account: %v", err)
	}
	if s, err := r.Seats(ctx); err != nil || s != (addon.Seats{}) {
		t.Errorf("no limit: %+v, %v", s, err)
	}
	if s, err := New(nil, ws, maxUsers(5), false).Seats(ctx); err != nil || s != (addon.Seats{Max: 5, Taken: 3}) {
		t.Errorf("a limit of 5: %+v, %v", s, err)
	}
	// Nobody may sign up: a new invitation holds no seat, limit or none.
	for _, l := range []license.Limiter{nil, maxUsers(5)} {
		if s, err := New(nil, ws, l, true).Seats(ctx); err != nil || s.Max <= 0 || int64(s.Max) != s.Taken {
			t.Errorf("sign-ups off: %+v, %v", s, err)
		}
	}
	boom := errors.New("database unavailable")
	ws.err = boom
	if _, err := New(nil, ws, maxUsers(5), false).Seats(ctx); !errors.Is(err, boom) {
		t.Errorf("a failed count: %v", err)
	}
	if _, err := r.UserByEmail(ctx, "u1@example.com"); !errors.Is(err, boom) {
		t.Errorf("a failed find: %v", err)
	}
	if _, err := r.Users(ctx, []int64{1}); !errors.Is(err, boom) {
		t.Errorf("a failed read: %v", err)
	}
}

// The reads read as the workspace's owner and answer the REST API's bodies.
func TestReads(t *testing.T) {
	ctx := context.Background()
	o := &owner{}
	r := New(func() Owner { return o }, &workspaces{userID: 7}, nil, false)
	as := monoflake.ID(7).String()

	ts, err := r.Tasks(ctx, addon.TaskQuery{WorkspaceIDs: []int64{5, 6}, Status: []string{"ongoing"}, Limit: 20, Offset: 40})
	want, _ := json.Marshal(mapper.FromEntityTaskToView(entity.Task{ID: 1, WorkspaceID: 5}))
	if err != nil || len(ts) != 2 || string(ts[0]) != string(want) || !slices.Equal(o.listed, []int64{5, 6}) ||
		!slices.Equal(o.list.Status, []string{"ongoing"}) || o.list.Limit != 20 || o.list.Offset != 40 || !o.list.PreloadMessages || !o.list.PreloadAgents || !o.list.WithPaused {
		t.Errorf("tasks %s, %v; asked %+v in %v", ts, err, o.list, o.listed)
	}
	o.listed = nil
	if ts, err := r.Tasks(ctx, addon.TaskQuery{}); err != nil || ts == nil || len(ts) != 0 || o.listed != nil {
		t.Errorf("no workspace: %v, %v, read %v", ts, err, o.listed)
	}

	task, err := r.Task(ctx, 5, 9)
	if want := mapper.FromGetTaskResponseEntityToHTTPResponse(&entity.GetTaskResponse{Task: entity.Task{ID: 9, WorkspaceID: 5, Title: "t"}}); err != nil || string(task) != string(want) {
		t.Errorf("task %s, %v", task, err)
	}
	plan, err := r.TaskPlan(ctx, 5, 9)
	if want := mapper.FromGetTaskPlanResponseEntityToHTTPResponse(&entity.GetTaskPlanResponse{Plan: &entity.TaskPlan{ID: 8, Content: "# Plan"}}); err != nil || string(plan) != string(want) {
		t.Errorf("plan %s, %v", plan, err)
	}
	f, err := r.Attachment(ctx, 5, 9, "a")
	if err != nil || f.Filename != "a.txt" || f.MimeType != "text/plain" || string(f.Data) != "x" {
		t.Errorf("attachment %+v, %v", f, err)
	}
	ms, err := r.Memories(ctx, 5)
	if want := mapper.FromListMemoriesResponseEntityToHTTPResponse(&entity.ListMemoriesResponse{Memories: []entity.Memory{{ID: 3, WorkspaceID: 5, Name: "memory.md", SizeBytes: 5}}}); err != nil || string(ms) != string(want) {
		t.Errorf("memories %s, %v", ms, err)
	}
	m, err := r.Memory(ctx, 5, "notes.md")
	if want := mapper.FromGetMemoryResponseEntityToHTTPResponse(&entity.GetMemoryResponse{Memory: entity.Memory{ID: 3, WorkspaceID: 5, Name: "notes.md", Content: "notes"}}); err != nil || string(m) != string(want) {
		t.Errorf("memory %s, %v", m, err)
	}
	if !slices.Equal(o.as, []string{as, as, as, as, as}) {
		t.Errorf("read as %v, want the owner %s", o.as, as)
	}

	stats, err := r.TaskStats(ctx, addon.StatsQuery{WorkspaceIDs: []int64{5}, Range: "custom", From: 1, To: 2})
	var got entity.GetDetailedWorkspaceStatsResponse
	if err != nil || json.Unmarshal(stats, &got) != nil || got.Summary.TasksCompleted != 3 ||
		o.stats.Range != "custom" || o.stats.From != 1 || o.stats.To != 2 || !slices.Equal(o.stats.WorkspaceIDs, []int64{5}) {
		t.Errorf("stats %s, %v; asked %+v", stats, err, o.stats)
	}
}

// What is not there is addon.ErrNotFound; a refusal keeps the REST API's
// status and message; a workspace that is gone is read no further.
func TestReadErrors(t *testing.T) {
	ctx := context.Background()
	o := &owner{err: entity.ErrNotFound}
	ws := &workspaces{userID: 7}
	r := New(func() Owner { return o }, ws, nil, false)
	if _, err := r.Task(ctx, 5, 9); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a task not there: %v", err)
	}
	if _, err := r.TaskPlan(ctx, 5, 9); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("no plan: %v", err)
	}
	if _, err := r.Memory(ctx, 5, "gone.md"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("no memory: %v", err)
	}
	o.err = entity.ErrStatsWindow
	var refusal *addon.Refusal
	if _, err := r.TaskStats(ctx, addon.StatsQuery{}); !errors.As(err, &refusal) || refusal.Status != http.StatusUnprocessableEntity || refusal.Message != entity.ErrStatsWindow.Error() {
		t.Errorf("a window refused: %v", err)
	}
	boom := errors.New("database unavailable")
	o.err = boom
	if _, err := r.Tasks(ctx, addon.TaskQuery{WorkspaceIDs: []int64{5}}); !errors.Is(err, boom) {
		t.Errorf("a failure: %v", err)
	}

	o.err, o.as = nil, nil
	ws.userID = 0
	if _, err := r.Attachment(ctx, 5, 9, "a"); !errors.Is(err, addon.ErrNotFound) || o.as != nil {
		t.Errorf("a deleted workspace: %v, read as %v", err, o.as)
	}
	if _, err := r.Memories(ctx, 5); !errors.Is(err, addon.ErrNotFound) || o.as != nil {
		t.Errorf("a deleted workspace's memories: %v, read as %v", err, o.as)
	}
	ws.err = entity.ErrNotFound
	if _, err := r.Task(ctx, 5, 9); !errors.Is(err, addon.ErrNotFound) || o.as != nil {
		t.Errorf("no workspace: %v, read as %v", err, o.as)
	}
	ws.err = boom
	if _, err := r.TaskPlan(ctx, 5, 9); !errors.Is(err, boom) {
		t.Errorf("a failed workspace read: %v", err)
	}
}

// A Pano doc is read as the account named, as its own doc route reads it;
// what is not there is addon.ErrNotFound.
func TestPanoReads(t *testing.T) {
	ctx := context.Background()
	o := &owner{}
	r := New(func() Owner { return o }, &workspaces{}, nil, false)
	as := monoflake.ID(7).String()
	doc, err := r.PanoDoc(ctx, 7, 500)
	if want := mapper.FromPanoDocEntityToHTTPResponse(entity.PanoDoc{ID: 500, Title: "Plan", Comments: []entity.PanoComment{{ID: 4, Body: "c"}}}); err != nil || string(doc) != string(want) {
		t.Errorf("doc %s, %v", doc, err)
	}
	f, err := r.PanoFile(ctx, 7, 500, 600)
	if err != nil || f.Filename != "chart.png" || f.MimeType != "image/png" || string(f.Data) != "png" {
		t.Errorf("file %+v, %v", f, err)
	}
	if !slices.Equal(o.as, []string{as, as}) {
		t.Errorf("read as %v, want %s", o.as, as)
	}
	o.err = entity.ErrNotFound
	if _, err := r.PanoDoc(ctx, 7, 501); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a doc not there: %v", err)
	}
	if _, err := r.PanoFile(ctx, 7, 500, 601); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a file not there: %v", err)
	}
}
