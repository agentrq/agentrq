// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

var errBoom = errors.New("database unavailable")

// fake is every dependency at once. The method named by fail fails; a task
// read is in workspace 100, which the team reads when canRead.
type fake struct {
	fail      string
	canRead   bool
	visible   []teamentity.TeamWorkspace
	task      teamrepo.Task
	tasks     []json.RawMessage // what a task list returns
	listedIn  []int64           // the workspaces the last list read
	counted   []addon.Count
	missing   string            // the attachment whose file is gone
	created   addon.NewTask     // the last task created
	statsReq  *addon.StatsQuery // the last statistics asked for
	noPlan    bool              // whether the task has no plan
	panoReq   string            // the account the last Pano read was made as
	panoFiles bool              // whether the last Pano read asked for attachments
	garbled   string            // the host read whose answer is not JSON
}

func (f *fake) err(name string) error {
	if f.fail == name {
		return errBoom
	}
	return nil
}

func (f *fake) GetTeam(_ context.Context, _, teamID int64) (teamentity.Team, error) {
	return teamentity.Team{ID: teamID, Name: "core"}, f.err("GetTeam")
}
func (f *fake) CanReadTasksInTeam(context.Context, int64, int64, int64) (bool, error) {
	return f.canRead, f.err("CanReadTasksInTeam")
}
func (f *fake) ListTeamWorkspaces(context.Context, int64, int64) ([]teamentity.TeamWorkspace, error) {
	return f.visible, f.err("ListTeamWorkspaces")
}

// hostReads are the host's task reads, over a fake.
type hostReads struct{ f *fake }

func (f *fake) reads() Reads { return hostReads{f} }

func (r hostReads) Tasks(_ context.Context, q addon.TaskQuery) ([]json.RawMessage, error) {
	r.f.listedIn = q.WorkspaceIDs
	return r.f.tasks, r.f.err("Tasks")
}
func (r hostReads) Task(context.Context, int64, int64) (json.RawMessage, error) {
	if r.f.garbled == "Task" {
		return json.RawMessage(`{"task":`), nil
	}
	return json.RawMessage(`{"task":{"id":"t"},"panoDocs":[{"id":"p"}]}`), r.f.err("Task")
}
func (r hostReads) TaskPlan(context.Context, int64, int64) (json.RawMessage, error) {
	if r.f.noPlan {
		return nil, addon.ErrNotFound
	}
	return json.RawMessage(`{"plan":{"id":"p"}}`), r.f.err("TaskPlan")
}
func (r hostReads) Attachment(_ context.Context, _, _ int64, id string) (addon.File, error) {
	if id == r.f.missing {
		return addon.File{}, addon.ErrNotFound
	}
	return addon.File{Data: []byte("x")}, r.f.err("Attachment")
}
func (r hostReads) TaskStats(_ context.Context, q addon.StatsQuery) (json.RawMessage, error) {
	r.f.statsReq = &q
	return json.RawMessage(`{"summary":{"tasksCompleted":3}}`), r.f.err("TaskStats")
}

// PostTask keeps the task the host is asked to create. How the host stores
// it, not started and its files typed as none a browser runs, is the
// server's to test.
func (f *fake) PostTask(_ context.Context, t addon.NewTask) (addon.PostedTask, error) {
	f.created = t
	return addon.PostedTask{ID: 9, Body: json.RawMessage(`{"task":{"id":"9"}}`)}, f.err("CreateTask")
}
func (f *fake) GetTask(context.Context, int64) (teamrepo.Task, error) {
	return f.task, f.err("GetTask")
}
func (f *fake) TeamWorkspaceInfo(_ context.Context, workspaceID int64) (teamrepo.TeamWorkspaceRow, error) {
	return teamrepo.TeamWorkspaceRow{ID: workspaceID, UserID: 1, Name: "api fork", SharedName: "API", TeamWorkspaceID: 1, OwnerName: "Alice"}, f.err("TeamWorkspaceInfo")
}
func (f *fake) count(_ context.Context, c addon.Count) { f.counted = append(f.counted, c) }

func newFake() (*fake, Controller) {
	f := &fake{
		canRead: true,
		visible: []teamentity.TeamWorkspace{{ID: 100, Tasks: true, OwnerID: 1, SharedName: "g", TeamWorkspaceID: 2}},
		task:    teamrepo.Task{ID: 1000, WorkspaceID: 100, Attachments: []byte(`[{"id":"a","filename":"f.txt"}]`)},
	}
	return f, New(Params{Teams: f, Tasks: f, Reads: f.reads(), Repository: f, Count: f.count})
}

// Every read passes a failure on, as it is.
func TestFailures(t *testing.T) {
	ctx := context.Background()
	clone := teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}
	for _, tc := range []struct {
		fail string
		call func(c Controller) error
	}{
		{"Tasks", func(c Controller) error {
			_, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10})
			return err
		}},
		{"GetTask", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"CanReadTasksInTeam", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"TeamWorkspaceInfo", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"Task", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"TaskPlan", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"GetTask", func(c Controller) error { _, err := c.GetAttachment(ctx, 2, 10, 1000, "a"); return err }},
		{"ListTeamWorkspaces", func(c Controller) error {
			_, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10})
			return err
		}},
		{"Attachment", func(c Controller) error { _, err := c.GetAttachment(ctx, 2, 10, 1000, "a"); return err }},
		{"ListTeamWorkspaces", func(c Controller) error {
			_, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10})
			return err
		}},
		{"TaskStats", func(c Controller) error {
			_, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10})
			return err
		}},
		{"GetTask", func(c Controller) error { _, err := c.CloneTask(ctx, clone); return err }},
		{"GetTeam", func(c Controller) error { _, err := c.CloneTask(ctx, clone); return err }},
		{"CreateTask", func(c Controller) error { _, err := c.CloneTask(ctx, clone); return err }},
	} {
		f, c := newFake()
		f.fail = tc.fail
		if err := tc.call(c); !errors.Is(err, errBoom) {
			t.Errorf("with %s failing: err = %v, want it passed on", tc.fail, err)
		}
		if len(f.counted) != 0 {
			t.Errorf("with %s failing, %d events were counted", tc.fail, len(f.counted))
		}
	}
}

// A host answer that is not JSON fails the read, and nothing is counted.
func TestHostAnswersThatAreNotJSON(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		garbled string
		call    func(c Controller) error
	}{
		{"Tasks", func(c Controller) error {
			_, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10})
			return err
		}},
		{"Task", func(c Controller) error { _, err := c.GetTask(ctx, 2, 10, 1000); return err }},
		{"Memory", func(c Controller) error { _, err := c.GetTeammateMemory(ctx, 2, 200, 100, "memory.md"); return err }},
	} {
		f, c := newFake()
		f.garbled = tc.garbled
		f.tasks = []json.RawMessage{json.RawMessage(`{"workspaceId":`)}
		var syntax *json.SyntaxError
		if err := tc.call(c); !errors.As(err, &syntax) {
			t.Errorf("with %s not JSON: err = %v, want a syntax error", tc.garbled, err)
		}
		if len(f.counted) != 0 {
			t.Errorf("with %s not JSON, %d events were counted", tc.garbled, len(f.counted))
		}
	}
}

// A workspace the team does not read is not found, and nothing past the
// check is read.
func TestNotReadable(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	f.canRead = false
	f.fail = "TeamWorkspaceInfo" // would surface if read
	if _, err := c.GetTask(ctx, 2, 10, 1000); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("GetTask: %v", err)
	}
	if _, err := c.GetAttachment(ctx, 2, 10, 1000, "a"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("GetAttachment: %v", err)
	}
	if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("CloneTask: %v", err)
	}
}

// A clone is counted as team actions, by whom and on what.
func TestTelemetry(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatal(err)
	}
	want := []addon.Count{
		{Action: teamentity.CountTeamTaskClone, WorkspaceID: 201, UserID: 2, Actor: "human"},
	}
	if len(f.counted) != len(want) {
		t.Fatalf("counted %v", f.counted)
	}
	for i, w := range want {
		if g := f.counted[i]; g != w {
			t.Errorf("count %d is %+v, want %+v", i, g, w)
		}
	}

	// With no Count nothing is counted, and nothing fails.
	quiet := New(Params{Teams: f, Tasks: f, Reads: f.reads(), Repository: f})
	if _, err := quiet.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatal(err)
	}
}

// A plan the task has none of is left out; a task whose attachments are not
// JSON clones with none.
func TestOptionalReads(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()

	f.noPlan = true
	if d, err := c.GetTask(ctx, 2, 10, 1000); err != nil || d.Plan != nil {
		t.Errorf("a task with no plan: %+v, %v", d.Plan, err)
	}

	f.task.Attachments = []byte(`not json`)
	if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil || f.created.Attachments != nil {
		t.Errorf("a clone of a task whose attachments are not JSON: %v, files %+v", err, f.created.Attachments)
	}
}

// A clone carries the task's own files as they are typed, for the host to
// store as it stores any add-on's (none a browser could run as a page), and
// leaves out a file that is gone rather than failing.
func TestCloneFiles(t *testing.T) {
	f, c := newFake()
	f.task.Attachments = []byte(`[{"id":"a","filename":"a.html","mimeType":"text/html"},{"id":"gone","filename":"g.txt","mimeType":"text/plain"},` +
		`{"id":"s","filename":"s.svg","mimeType":"image/svg+xml"},{"id":"p","filename":"p.png","mimeType":"image/png"}]`)
	f.missing = "gone"
	if _, err := c.CloneTask(context.Background(), teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatalf("a clone with a file gone: %v", err)
	}
	var got []string
	for _, a := range f.created.Attachments {
		got = append(got, a.Filename+" "+a.MimeType+" "+string(a.Data))
	}
	want := []string{"a.html text/html x", "s.svg image/svg+xml x", "p.png image/png x"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("the clone's files are %q, want %q", got, want)
	}
}

// A task is read as its owner reads it, with its workspace's shared name,
// its plan when it has one, and no Pano docs; a file is served likewise.
func TestGetTaskAndAttachment(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	d, err := c.GetTask(ctx, 2, 10, 1000)
	if err != nil || d.Plan == nil || d.Workspace.SharedName != "API" || d.Workspace.Name != "api fork" || d.Workspace.OwnerName != "Alice" ||
		string(d.Detail) != `{"task":{"id":"t"}}` || string(d.Plan) != `{"plan":{"id":"p"}}` {
		t.Errorf("GetTask: %+v, %v", d, err)
	}
	a, err := c.GetAttachment(ctx, 2, 10, 1000, "a")
	if err != nil || string(a.Data) != "x" {
		t.Errorf("GetAttachment: %+v, %v", a, err)
	}
	// What is not there is addon.ErrNotFound, as every read here answers it.
	f.missing = "a"
	if _, err := c.GetAttachment(ctx, 2, 10, 1000, "a"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a file that is gone: %v", err)
	}
}

// A clone is made by the member, for a human unless an agent is asked for;
// any other assignee is refused before anything is created. The host makes
// it as a person makes a task, not started.
func TestCloneAssignee(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ in, want string }{{"", "human"}, {"human", "human"}, {"agent", "agent"}} {
		f, c := newFake()
		if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201, Assignee: tc.in}); err != nil {
			t.Fatalf("assignee %q: %v", tc.in, err)
		}
		task := f.created
		if task.Assignee != tc.want || task.WorkspaceID != 201 || task.UserID != 2 || task.BySupervisor {
			t.Errorf("assignee %q: the clone is %+v, want %s, by the member", tc.in, task, tc.want)
		}
		if !strings.Contains(task.Body, "Cloned from [core / Alice / api fork]") {
			t.Errorf("the clone's body is %q", task.Body)
		}
	}
	f, c := newFake()
	_, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201, Assignee: "robot"})
	var te *teamentity.TeamError
	if !errors.As(err, &te) || te.Kind != teamentity.TeamInvalid || te.Message != `a clone is for a human or an agent, not "robot"` {
		t.Errorf("an assignee robot: %v", err)
	}
	if f.created.Title != "" || len(f.counted) != 0 {
		t.Errorf("a refused clone created %+v", f.created)
	}
}

// The task list reads the team's workspaces of one team workspace, by its
// shared name ignoring case and spaces, and of one owner; with none left it
// reads nothing.
func TestListTasksFilters(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	f.visible = []teamentity.TeamWorkspace{
		{ID: 1, Tasks: true, SharedName: "API", TeamWorkspaceID: 1, OwnerID: 7},
		{ID: 2, Tasks: true, SharedName: " api ", TeamWorkspaceID: 1, OwnerID: 8},
		{ID: 3, Tasks: true, SharedName: "docs", TeamWorkspaceID: 3, OwnerID: 7},
	}
	task := json.RawMessage(`{"id":"` + monoflake.ID(50).String() + `","workspaceId":"` + monoflake.ID(2).String() + `"}`)
	f.tasks = []json.RawMessage{task}
	got, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10, Workspace: "Api"})
	if err != nil || len(f.listedIn) != 2 || f.listedIn[0] != 1 || f.listedIn[1] != 2 {
		t.Fatalf("by workspace: read %v, %v", f.listedIn, err)
	}
	if len(got) != 1 || string(got[0].Task) != string(task) || got[0].Workspace.ID != 2 || got[0].Workspace.OwnerID != 8 {
		t.Errorf("by workspace: %+v", got)
	}
	if _, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10, Workspace: "api", Member: 7}); err != nil || len(f.listedIn) != 1 || f.listedIn[0] != 1 {
		t.Errorf("by workspace and member: read %v, %v", f.listedIn, err)
	}
	if _, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10}); err != nil || len(f.listedIn) != 3 {
		t.Errorf("unfiltered: read %v, %v", f.listedIn, err)
	}
	f.listedIn = nil
	got, err = c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10, Workspace: "none"})
	if err != nil || got == nil || len(got) != 0 || f.listedIn != nil {
		t.Errorf("no workspace left: %v, %v, read %v", got, err, f.listedIn)
	}
}

// Statistics sum the team's workspaces, or one team workspace's by its
// shared name, over the window asked for.
func TestGetStatsScope(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	f.visible = []teamentity.TeamWorkspace{
		{ID: 1, Tasks: true, SharedName: "API", TeamWorkspaceID: 1, OwnerID: 7},
		{ID: 2, Tasks: true, SharedName: " api ", TeamWorkspaceID: 1, OwnerID: 8},
		{ID: 3, Tasks: true, SharedName: "docs", TeamWorkspaceID: 3, OwnerID: 7},
	}
	rs, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10, Workspace: "Api", Range: "custom", From: 5, To: 9})
	if err != nil || string(rs) != `{"summary":{"tasksCompleted":3}}` {
		t.Fatalf("by workspace: %s, %v", rs, err)
	}
	if got := *f.statsReq; len(got.WorkspaceIDs) != 2 || got.WorkspaceIDs[0] != 1 || got.WorkspaceIDs[1] != 2 || got.Range != "custom" || got.From != 5 || got.To != 9 {
		t.Errorf("by workspace: asked for %+v", got)
	}
	if _, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10}); err != nil || len(f.statsReq.WorkspaceIDs) != 3 {
		t.Errorf("whole team: asked for %+v, %v", f.statsReq, err)
	}
	if _, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10, Workspace: "none"}); err != nil || f.statsReq.WorkspaceIDs == nil || len(f.statsReq.WorkspaceIDs) != 0 {
		t.Errorf("no workspace left: asked for %+v, %v", f.statsReq, err)
	}
}

// A workspace whose share holds its tasks back is left out of the task list
// and the statistics.
func TestSharePartsLeaveWorkspacesOut(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	f.visible = []teamentity.TeamWorkspace{
		{ID: 1, SharedName: "api", TeamWorkspaceID: 1, OwnerID: 7, Tasks: true},
		{ID: 2, SharedName: "api", TeamWorkspaceID: 1, OwnerID: 8},
	}
	if _, err := c.ListTasks(ctx, teamentity.ListTeamTasksRequest{UserID: 2, TeamID: 10}); err != nil || fmt.Sprint(f.listedIn) != "[1]" {
		t.Errorf("tasks read in %v, %v; want 1 alone", f.listedIn, err)
	}
	if _, err := c.GetStats(ctx, teamentity.GetTeamStatsRequest{UserID: 2, TeamID: 10}); err != nil || fmt.Sprint(f.statsReq.WorkspaceIDs) != "[1]" {
		t.Errorf("statistics of %v, %v; want 1 alone", f.statsReq.WorkspaceIDs, err)
	}
}

func TestWorkspaceKey(t *testing.T) {
	if WorkspaceKey("  API Server ") != "api server" {
		t.Errorf("WorkspaceKey: %q", WorkspaceKey("  API Server "))
	}
}

// A task with no body clones as the note alone.
func TestCloneNote(t *testing.T) {
	ctx := context.Background()
	f, c := newFake()
	if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatal(err)
	}
	if body := f.created.Body; !strings.HasPrefix(body, "Cloned from [core / Alice / api fork](/teams/0000000000A/workspaces/") || strings.Contains(body, "---") {
		t.Errorf("a clone of a task with no body reads %q", body)
	}
	f.task.Body = "Ship it."
	if _, err := c.CloneTask(ctx, teamentity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatal(err)
	}
	if body := f.created.Body; !strings.HasPrefix(body, "Ship it.\n\n---\nCloned from [core / Alice / api fork]") {
		t.Errorf("a clone of a task with a body reads %q", body)
	}
}
