// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// sharedTask is a task as the host's LiveTask reads it: the workspace it is
// in now, and its JSON as the owner's pages are sent it.
type sharedTask struct {
	workspaceID int64
	json        string
}

// taskReads is a host's LiveTask over tasks: an event's task as it is now,
// wherever it moved, under the page's event name.
func taskReads(tasks map[int64]sharedTask) func(context.Context, addon.Event) (addon.LiveTask, error) {
	return func(_ context.Context, e addon.Event) (addon.LiveTask, error) {
		t, ok := tasks[e.ResourceID]
		if !ok {
			return addon.LiveTask{}, addon.ErrNotFound
		}
		if e.Type == "task.deleted" {
			return addon.LiveTask{Type: e.Type, WorkspaceID: t.workspaceID, Payload: json.RawMessage(`{"id":"` + monoflake.ID(e.ResourceID).String() + `"}`)}, nil
		}
		return addon.LiveTask{Type: e.Type, WorkspaceID: t.workspaceID, Payload: json.RawMessage(t.json)}, nil
	}
}

// A teammate's open pages get the task events of every workspace shared
// with a team of theirs, as team.<type> tagged with the team, and stop
// getting them the moment the share, their membership or the workspace goes.
// The owner's own come from the server's stream, which the server's tests
// follow with Teams on.
func TestTaskChanged(t *testing.T) {
	for name, db := range teamStreamDBs(t) {
		t.Run(name, func(t *testing.T) {
			// Alice (1) shares 100 with team 10 (Alice, Bob) and team 20
			// (Alice, Erin); 101 is its fork; 102 is not shared. Dave (3) is
			// in no team.
			for _, row := range []any{
				&userRow{ID: 1, Name: "Alice", Email: "a@x"}, &userRow{ID: 2, Name: "Bob", Email: "b@x"}, &userRow{ID: 3, Name: "Dave", Email: "d@x"}, &userRow{ID: 5, Name: "Erin", Email: "e@x"},
				&workspaceRow{ID: 100, UserID: 1, Name: "backend"},
				&workspaceRow{ID: 101, UserID: 1, Name: "fork", ForkOfID: 100},
				&workspaceRow{ID: 102, UserID: 1, Name: "secret"},
				&teammodel.Team{ID: 10, Name: "core"}, &teammodel.Team{ID: 20, Name: "ops"},
				&teammodel.TeamMember{ID: 11, TeamID: 10, UserID: 1},
				&teammodel.TeamMember{ID: 12, TeamID: 10, UserID: 2},
				&teammodel.TeamMember{ID: 21, TeamID: 20, UserID: 1},
				&teammodel.TeamMember{ID: 25, TeamID: 20, UserID: 5},
				&teammodel.WorkspaceShare{ID: 31, TeamID: 10, WorkspaceID: 100, UserID: 1},
				&teammodel.WorkspaceShare{ID: 32, TeamID: 20, WorkspaceID: 100, UserID: 1},
			} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			id := func(n int64) string { return monoflake.ID(n).String() }
			tasks := map[int64]sharedTask{
				1000: {100, `{"id":"` + id(1000) + `","title":"shared","status":"ongoing",` +
					`"attachments":[{"id":"f1","filename":"a.html","mimeType":"text/html","url":"/storage/artifacts/w-1/1000/f1"}],` +
					`"messages":[{"id":"` + id(900) + `","sender":"agent","text":"see",` +
					`"attachments":[{"id":"f2","filename":"b.svg","mimeType":"image/svg+xml","url":"/storage/artifacts/w-1/1000/f2"}]}]}`},
				1010: {101, `{"id":"` + id(1010) + `","title":"forked","status":"ongoing"}`},
				1020: {102, `{"id":"` + id(1020) + `","title":"secret","status":"ongoing"}`},
			}
			repo := store(db)
			p := newPages()
			const alice, bob, dave, erin = int64(1), int64(2), int64(3), int64(5)
			p.opens(alice, bob, dave, erin)
			ten, twenty := id(10), id(20)
			live := p.live(taskReads(tasks))
			change := func(ws, task int64, name string) {
				TaskChanged(context.Background(), repo, live, addon.Event{Type: name, WorkspaceID: ws, UserID: 1, Resource: "task", ResourceID: task})
			}
			update := func(ws, task int64) { change(ws, task, "task.updated") }
			expect := func(what string, user int64, want string) []streamEvent {
				t.Helper()
				es := p.drain(t, user)
				if got := kinds(es); got != want {
					t.Errorf("%s: got %q, want %q", what, got, want)
				}
				return es
			}

			update(100, 1000)
			// A teammate's links to the task's files go through the team's
			// route, which ends with the share.
			files := func(e streamEvent) string {
				var out []string
				for _, list := range []any{e.Payload["attachments"], e.Payload["messages"]} {
					items, _ := list.([]any)
					for _, it := range items {
						o, _ := it.(map[string]any)
						if atts, ok := o["attachments"].([]any); ok {
							for _, a := range atts {
								out = append(out, a.(map[string]any)["url"].(string))
							}
						} else {
							out = append(out, o["url"].(string))
						}
					}
				}
				return strings.Join(out, " ")
			}
			teamFiles := func(team string) string {
				base := "/api/v1/teams/" + team + "/tasks/" + id(1000) + "/attachments/"
				return base + "f1 " + base + "f2"
			}
			for _, e := range expect("Alice, the owner, in both teams", alice, "team.task.updated@"+ten+" team.task.updated@"+twenty) {
				if got, want := files(e), teamFiles(e.TeamID); got != want {
					t.Errorf("Alice's %s@%s links to %q, want %q", e.Type, e.TeamID, got, want)
				}
			}
			es := expect("Bob, in team 10", bob, "team.task.updated@"+ten)
			if len(es) == 1 {
				owner, _ := es[0].Payload["owner"].(map[string]any)
				if es[0].Payload["id"] != id(1000) || es[0].Payload["sharedName"] != "backend" || es[0].Payload["group"] != nil || owner["name"] != "Alice" {
					t.Errorf("Bob's event carries %v", es[0].Payload)
				}
				if got := files(es[0]); got != teamFiles(ten) {
					t.Errorf("Bob's event links to %q", got)
				}
			}
			if es := expect("Erin, in team 20", erin, "team.task.updated@"+twenty); len(es) == 1 && es[0].Payload["sharedName"] != "backend" {
				t.Errorf("Erin's event is under %v, want the workspace's own name", es[0].Payload["sharedName"])
			}
			expect("Dave, in no team", dave, "")

			// An event naming a shared workspace for a task that is now in
			// an unshared one reaches no teammate.
			update(100, 1020)
			expect("Bob, for a task moved out of the shared workspace", bob, "")
			expect("Alice, for a task moved out of the shared workspace", alice, "")
			update(102, 1000)
			expect("Bob, for an event of an unshared workspace whose task is now in a shared one", bob, "")
			p.drain(t, alice)
			p.drain(t, erin)

			update(101, 1010)
			if es := expect("Bob, for the fork of a shared workspace", bob, "team.task.updated@"+ten); len(es) == 1 && es[0].Payload["sharedName"] != "backend" {
				t.Errorf("the fork's task is under %v, want its parent's name", es[0].Payload["sharedName"])
			}
			update(102, 1020)
			expect("Bob, for an unshared workspace", bob, "")
			p.drain(t, alice)
			p.drain(t, erin)

			change(100, 1000, "task.deleted")
			if es := expect("Bob, for a delete", bob, "team.task.deleted@"+ten); len(es) == 1 && es[0].Payload["id"] != id(1000) {
				t.Errorf("the delete carries %v", es[0].Payload)
			}
			p.drain(t, erin)

			// Each change is seen by the very next event.
			db.Delete(&teammodel.WorkspaceShare{}, 32)
			update(100, 1000)
			expect("Erin, after 100 was unshared from her team", erin, "")
			expect("Bob, whose team still has it", bob, "team.task.updated@"+ten)

			db.Delete(&teammodel.TeamMember{}, 12)
			update(100, 1000)
			update(101, 1010)
			expect("Bob, just removed from the team", bob, "")

			db.Create(&teammodel.TeamMember{ID: 13, TeamID: 10, UserID: 2})
			update(100, 1000)
			expect("Bob, back in the team", bob, "team.task.updated@"+ten)
			db.Model(&workspaceRow{}).Where("id = ?", 100).Update("archived_at", time.Now())
			update(100, 1000)
			update(101, 1010)
			expect("Bob, once 100 was archived", bob, "")
		})
	}
}

// teamReadersStub answers the fan-out's reads from fixed values, from any
// goroutine, as Run reads.
type teamReadersStub struct {
	mu        sync.Mutex
	readers   []teamrepo.TeamReader
	err       error
	infoErr   error
	listCalls int
	infoCalls int
}

func (s *teamReadersStub) ListTeamReaders(context.Context, int64) ([]teamrepo.TeamReader, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listCalls++
	return s.readers, s.err
}

func (s *teamReadersStub) TeamWorkspaceInfo(_ context.Context, workspaceID int64) (teamrepo.TeamWorkspaceRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infoCalls++
	return teamrepo.TeamWorkspaceRow{ID: workspaceID, SharedName: "g", OwnerName: "Alice"}, s.infoErr
}

func (s *teamReadersStub) ListTeamMembers(context.Context, int64) ([]teamrepo.TeamMemberWithUser, error) {
	return nil, nil
}

// With no account stream open nothing is read; a failed read sends nothing;
// a workspace that cannot be read sends nothing to anyone; a task gone,
// moved away, or whose files cannot be read, sends nothing.
func TestTaskChanged_Failures(t *testing.T) {
	task := []byte(`{"id":"x"}`)
	updated := addon.LiveTask{Type: "task.updated", WorkspaceID: 100, Payload: task}
	ev := addon.Event{Type: "task.updated", WorkspaceID: 100, Resource: "task", ResourceID: 1}
	var reads int

	p := newPages()
	repo := &teamReadersStub{readers: []teamrepo.TeamReader{{TeamID: 10, UserID: 2}}}
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), ev)
	if repo.listCalls != 0 || reads != 0 || len(p.sent) != 0 {
		t.Errorf("with no account stream open: %d reads of the readers, %d of the task", repo.listCalls, reads)
	}

	const bob, carol = int64(2), int64(4)
	p.opens(bob)
	repo.err = errors.New("database unavailable")
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), ev)
	if got := p.drain(t, bob); repo.listCalls != 1 || len(got) != 0 || reads != 0 {
		t.Errorf("a failed read of the readers sent %v", got)
	}

	// No reader listening reads no task.
	repo.err, repo.readers = nil, []teamrepo.TeamReader{{TeamID: 10, UserID: 9}}
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), ev)
	if reads != 0 {
		t.Errorf("with no reader listening the task was read %d times", reads)
	}

	repo.readers = []teamrepo.TeamReader{{TeamID: 10, UserID: bob}}
	for name, lt := range map[string]func(context.Context, addon.Event) (addon.LiveTask, error){
		"a task gone":          fixedTask(addon.LiveTask{}, addon.ErrNotFound, &reads),
		"a failed task read":   fixedTask(addon.LiveTask{}, errors.New("database unavailable"), &reads),
		"a task moved away":    fixedTask(addon.LiveTask{Type: "task.updated", WorkspaceID: 101, Payload: task}, nil, &reads),
		"no change of a task":  fixedTask(addon.LiveTask{}, nil, &reads),
		"a payload not a task": fixedTask(addon.LiveTask{Type: "task.updated", WorkspaceID: 100, Payload: []byte("[]")}, nil, &reads),
	} {
		TaskChanged(context.Background(), repo, p.live(lt), ev)
		if got := p.drain(t, bob); len(got) != 0 {
			t.Errorf("%s sent %v", name, got)
		}
	}
	// An event of no task's is no business of the fan-out.
	before := repo.listCalls
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), addon.Event{Type: "pano.updated", WorkspaceID: 100, Resource: "pano"})
	if repo.listCalls != before {
		t.Error("a Pano event read the team readers")
	}

	repo.infoErr = errors.New("database unavailable")
	repo.readers = []teamrepo.TeamReader{{TeamID: 10, UserID: bob}, {TeamID: 20, UserID: bob}}
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), ev)
	if got := p.drain(t, bob); len(got) != 0 || repo.infoCalls != 1 {
		t.Errorf("a failed read of the workspace sent %v after %d reads, want nothing after one", got, repo.infoCalls)
	}

	// Readers in two teams read the workspace once; one with no stream open
	// is passed over; an event that carries no task is sent as it is.
	repo.infoErr, repo.infoCalls = nil, 0
	repo.readers = []teamrepo.TeamReader{{TeamID: 10, UserID: bob}, {TeamID: 20, UserID: carol}, {TeamID: 10, UserID: 6}}
	p.opens(carol)
	TaskChanged(context.Background(), repo, p.live(fixedTask(updated, nil, &reads)), ev)
	b, c := p.drain(t, bob), p.drain(t, carol)
	if len(b) != 1 || len(c) != 1 || b[0].Payload["sharedName"] != "g" || c[0].Payload["sharedName"] != "g" || c[0].Type != "team.task.updated" ||
		c[0].TeamID != monoflake.ID(20).String() || repo.infoCalls != 1 {
		t.Errorf("Bob got %v, Carol %v, after %d reads of the workspace", b, c, repo.infoCalls)
	}
	deleted := addon.LiveTask{Type: "task.deleted", WorkspaceID: 100, Payload: []byte(`{"id":"x"}`)}
	TaskChanged(context.Background(), repo, p.live(fixedTask(deleted, nil, &reads)), ev)
	if b := p.drain(t, bob); len(b) != 1 || b[0].Type != "team.task.deleted" || b[0].Payload["id"] != "x" || repo.infoCalls != 1 {
		t.Errorf("a delete sent Bob %v after %d reads", b, repo.infoCalls)
	}
	// A task whose files cannot be read is sent to no one, never with their
	// public links.
	p.drain(t, carol)
	unreadable := addon.LiveTask{Type: "task.updated", WorkspaceID: 100, Payload: []byte(`{"id":"x","attachments":{"url":"/storage/a"}}`)}
	TaskChanged(context.Background(), repo, p.live(fixedTask(unreadable, nil, &reads)), ev)
	if b, c := p.drain(t, bob), p.drain(t, carol); len(b) != 0 || len(c) != 0 {
		t.Errorf("a task whose files cannot be read sent Bob %v and Carol %v", b, c)
	}
}

// pagesTold is a Live for Run's tests, safe from any goroutine: every
// page is open, LiveTask reads a deleted task named by its event's id, as
// read decides, and each id sent is passed to sent.
func pagesTold(read func(ctx context.Context, e addon.Event) error, sent chan<- string) Live {
	return Live{
		Live:         func(_ int64, e addon.LiveEvent) { sent <- fmt.Sprintf("%s", e.Payload) },
		Listening:    func(int64) bool { return true },
		AnyListening: func() bool { return true },
		LiveTask: func(ctx context.Context, e addon.Event) (addon.LiveTask, error) {
			if err := read(ctx, e); err != nil {
				return addon.LiveTask{}, err
			}
			return addon.LiveTask{Type: "task.deleted", WorkspaceID: e.WorkspaceID, Payload: fmt.Appendf(nil, "%d", e.ResourceID)}, nil
		},
	}
}

// within is what ch gives, or a failure after a while.
func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: nothing after 5s", what)
		var zero T
		return zero
	}
}

// Run tells teammates of each event in its own goroutine, as the server's
// own pages are told: a change whose read is slow holds up neither the
// events after it nor their changes. Once the events end, Run returns only
// when every change in flight is told.
func TestRun(t *testing.T) {
	repo := &teamReadersStub{readers: []teamrepo.TeamReader{{TeamID: 10, UserID: 2}}}
	release := make(chan struct{})
	sent := make(chan string, 2)
	slowFirst := func(_ context.Context, e addon.Event) error {
		if e.ResourceID == 1 {
			<-release
		}
		return nil
	}
	events := make(chan addon.Event)
	done := make(chan struct{})
	go func() {
		Run(context.Background(), repo, pagesTold(slowFirst, sent), events)
		close(done)
	}()

	taken := make(chan struct{})
	go func() {
		events <- addon.Event{Type: "task.deleted", WorkspaceID: 100, Resource: "task", ResourceID: 1}
		events <- addon.Event{Type: "task.deleted", WorkspaceID: 100, Resource: "task", ResourceID: 2}
		close(events)
		close(taken)
	}()
	within(t, taken, "the event after a slow one taken")
	if got := within(t, sent, "the event after a slow one told"); got != "2" {
		t.Fatalf("told %s first, want 2, the one whose read is not held", got)
	}
	select {
	case <-done:
		t.Fatal("Run returned with a change in flight")
	default:
	}
	close(release)
	if got := within(t, sent, "the slow event told"); got != "1" {
		t.Errorf("told %s, want 1", got)
	}
	within(t, done, "Run's return once every change is told")
}

// A change in flight when the server stops ends with it: its read ends
// with the context, nothing is told, and Run returns.
func TestRun_StopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reading := make(chan struct{})
	sent := make(chan string, 1)
	untilStopped := func(ctx context.Context, _ addon.Event) error {
		close(reading)
		<-ctx.Done()
		return ctx.Err()
	}
	events := make(chan addon.Event, 1)
	events <- addon.Event{Type: "task.deleted", WorkspaceID: 100, Resource: "task", ResourceID: 1}
	close(events)
	done := make(chan struct{})
	go func() {
		Run(ctx, &teamReadersStub{readers: []teamrepo.TeamReader{{TeamID: 10, UserID: 2}}}, pagesTold(untilStopped, sent), events)
		close(done)
	}()
	within(t, reading, "the read begun")
	cancel()
	within(t, done, "Run's return once the context ends")
	if len(sent) != 0 {
		t.Errorf("a change stopped in flight told %s", <-sent)
	}
}

// taskJSON is each task as the server's task view sends it.
var taskJSON = map[string]string{
	"t1": `{"id":"t1","createdAt":"0001-01-01T00:00:00Z","updatedAt":"0001-01-01T00:00:00Z","workspaceId":"","createdBy":"","assignee":"","status":"ongoing",` +
		`"title":"ship","body":"","attachments":[{"id":"f1","filename":"a.html","mimeType":"","data":"","url":"/storage/a"},{"id":"f2","filename":"b.png","mimeType":"","data":""}],` +
		`"messages":[{"id":"m1","createdAt":"0001-01-01T00:00:00Z","taskId":"","userId":"","sender":"","text":"see","attachments":[{"id":"f3","filename":"","mimeType":"","data":"","url":"/storage/c"}]},` +
		`{"id":"m2","createdAt":"0001-01-01T00:00:00Z","taskId":"","userId":"","sender":"","text":"no files"}],"sortOrder":0,"allowAllCommands":false,"clearContext":false}`,
	"t2": `{"id":"t2","createdAt":"0001-01-01T00:00:00Z","updatedAt":"0001-01-01T00:00:00Z","workspaceId":"","createdBy":"","assignee":"","status":"","title":"bare","body":"",` +
		`"sortOrder":0,"allowAllCommands":false,"clearContext":false}`,
}

// teamTaskJSON is each task's team JSON as the server's own API mapper gave
// it when team mode was the server's.
var teamTaskJSON = map[string]string{
	"t1": `{"allowAllCommands":false,"assignee":"","attachments":[{"data":"","filename":"a.html","id":"f1","mimeType":"","url":"/api/v1/teams/0000000000A/tasks/t1/attachments/f1"},` +
		`{"data":"","filename":"b.png","id":"f2","mimeType":"","url":"/api/v1/teams/0000000000A/tasks/t1/attachments/f2"}],"body":"","clearContext":false,` +
		`"createdAt":"0001-01-01T00:00:00Z","createdBy":"","id":"t1","messages":[{"attachments":[{"data":"","filename":"","id":"f3","mimeType":"","url":"/api/v1/teams/0000000000A/tasks/t1/attachments/f3"}],` +
		`"createdAt":"0001-01-01T00:00:00Z","id":"m1","sender":"","taskId":"","text":"see","userId":""},{"createdAt":"0001-01-01T00:00:00Z","id":"m2","sender":"","taskId":"","text":"no files","userId":""}],` +
		`"owner":{"userId":"00000000007","name":"Alice","picture":"p.png"},"sharedName":"backend","sortOrder":0,"status":"ongoing","title":"ship","updatedAt":"0001-01-01T00:00:00Z","workspaceId":""}`,
	"t2": `{"allowAllCommands":false,"assignee":"","body":"","clearContext":false,"createdAt":"0001-01-01T00:00:00Z","createdBy":"","id":"t2",` +
		`"owner":{"userId":"00000000007","name":"Alice","picture":"p.png"},"sharedName":"backend","sortOrder":0,"status":"","title":"bare","updatedAt":"0001-01-01T00:00:00Z","workspaceId":""}`,
}

// A task's team JSON is the one the server's API mapper gave it, field for
// field: its owner, its shared name and the team's file links.
func TestTeamTaskIsTheMappersTeamTask(t *testing.T) {
	w := teamrepo.TeamWorkspaceRow{ID: 100, Name: "fork", ForkOfID: 99, SharedName: "backend", UserID: 7, OwnerName: "Alice", OwnerPicture: "p.png"}
	for _, id := range []string{"t1", "t2"} {
		var in map[string]json.RawMessage
		if err := json.Unmarshal([]byte(taskJSON[id]), &in); err != nil {
			t.Fatal(err)
		}
		got, err := teamapi.FromTaskViewToTeamTaskView(in, teamWorkspace(w), 10)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON := []byte(teamTaskJSON[id])
		var g, wnt any
		_ = json.Unmarshal(gotJSON, &g)
		_ = json.Unmarshal(wantJSON, &wnt)
		if !reflect.DeepEqual(g, wnt) {
			t.Errorf("%s:\n got %s\nwant %s", id, gotJSON, wantJSON)
		}
	}
	// The task the server sent is left as it was: one event goes to several
	// teams.
	var in map[string]json.RawMessage
	_ = json.Unmarshal([]byte(taskJSON["t1"]), &in)
	before := string(in["attachments"])
	if _, err := teamapi.FromTaskViewToTeamTaskView(in, teamWorkspace(w), 10); err != nil || string(in["attachments"]) != before || in["owner"] != nil {
		t.Errorf("the server's task was changed: %s (%v)", in["attachments"], err)
	}
}
