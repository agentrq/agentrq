// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/addons/teams/teamlive"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// teamLive is the Teams fan-out's add-on API as the server's host gives it
// over s: its pages' bus, and the task as the server's own stream builds it.
func teamLive(s *addOnServices) teamlive.Live {
	return teamlive.Live{Live: s.live, Listening: s.listening, AnyListening: s.anyListening, LiveTask: s.liveTask}
}

// liveEvent is one event read off a page's stream.
type liveEvent struct {
	Type    string         `json:"type"`
	TeamID  string         `json:"teamId"`
	Payload map[string]any `json:"payload"`
}

// drainLive is every event waiting on a page's stream.
func drainLive(t *testing.T, ch chan []byte) []liveEvent {
	t.Helper()
	var out []liveEvent
	for {
		select {
		case line := <-ch:
			var e liveEvent
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &e); err != nil {
				t.Fatal(err)
			}
			out = append(out, e)
		default:
			return out
		}
	}
}

// liveKinds is the events as "type@team", sorted.
func liveKinds(es []liveEvent) string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Type + "@" + e.TeamID
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// With Teams' fan-out on the server's own host, a shared task's change
// reaches the owner's pages from the server's stream, with the task's own
// file links, and a teammate's as the team's event, built from the task the
// server's stream sends, its file links the team's. A task moved out of the
// shared workspace since the event reaches its owner alone.
func TestTeamTaskEventsReachTeammates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := addontest.Migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.User{ID: 1, Name: "Alice", Email: "a@x"}, &model.User{ID: 2, Name: "Bob", Email: "b@x"},
		&model.Workspace{ID: 100, UserID: 1, Name: "backend"},
		&model.Workspace{ID: 102, UserID: 1, Name: "secret"},
		&teammodel.Team{ID: 10, Name: "core"},
		&teammodel.TeamMember{ID: 11, TeamID: 10, UserID: 1},
		&teammodel.TeamMember{ID: 12, TeamID: 10, UserID: 2},
		&teammodel.WorkspaceShare{ID: 31, TeamID: 10, WorkspaceID: 100, UserID: 1},
		&model.Task{ID: 1000, WorkspaceID: 100, UserID: 1, Title: "shared", Status: "ongoing",
			Attachments: []byte(`[{"id":"f1","filename":"a.html","mimeType":"text/html","url":"/storage/artifacts/w-1/1000/f1"}]`)},
		&model.Message{ID: 900, TaskID: 1000, UserID: 1, Sender: "agent", Text: "see",
			Attachments: []byte(`[{"id":"f2","filename":"b.svg","mimeType":"image/svg+xml","url":"/storage/artifacts/w-1/1000/f2"}]`)},
		&model.Task{ID: 1020, WorkspaceID: 102, UserID: 1, Title: "secret", Status: "ongoing"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	teams := teamrepo.New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, teamrepo.Deps{})
	bus := eventbus.New()
	alice, bob := bus.Subscribe(0, monoflake.ID(1).String()), bus.Subscribe(0, monoflake.ID(2).String())
	live := teamLive(&addOnServices{repo: repo, bus: bus})
	change := func(ws, task int64, action entity.Action, name string) {
		livestream.ForwardCRUDEvent(context.Background(), repo, nil, bus, entity.CRUDEvent{
			WorkspaceID: ws, UserID: 1, ResourceType: entity.ResourceTask, Action: action, ResourceID: task,
		})
		teamlive.TaskChanged(context.Background(), teams, live, addon.Event{Type: name, WorkspaceID: ws, UserID: 1, Resource: "task", ResourceID: task})
	}
	ten := monoflake.ID(10).String()
	expect := func(what string, ch chan []byte, want string) []liveEvent {
		t.Helper()
		es := drainLive(t, ch)
		if got := liveKinds(es); got != want {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
		return es
	}
	files := func(e liveEvent) string {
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
	teamFiles := "/api/v1/teams/" + ten + "/tasks/" + monoflake.ID(1000).String() + "/attachments/f1 " +
		"/api/v1/teams/" + ten + "/tasks/" + monoflake.ID(1000).String() + "/attachments/f2"

	change(100, 1000, entity.ActionTaskUpdate, "task.updated")
	for _, e := range expect("Alice, the owner", alice, "task.updated@ team.task.updated@"+ten) {
		want := map[string]string{"": "/storage/artifacts/w-1/1000/f1 /storage/artifacts/w-1/1000/f2", ten: teamFiles}[e.TeamID]
		if got := files(e); got != want {
			t.Errorf("Alice's %s@%s links to %q, want %q", e.Type, e.TeamID, got, want)
		}
	}
	if es := expect("Bob, a teammate", bob, "team.task.updated@"+ten); len(es) == 1 {
		owner, _ := es[0].Payload["owner"].(map[string]any)
		if es[0].Payload["id"] != monoflake.ID(1000).String() || es[0].Payload["title"] != "shared" || es[0].Payload["sharedName"] != "backend" || owner["name"] != "Alice" {
			t.Errorf("Bob's event carries %v", es[0].Payload)
		}
		if got := files(es[0]); got != teamFiles {
			t.Errorf("Bob's event links to %q, want %q", got, teamFiles)
		}
	}

	change(100, 1020, entity.ActionTaskUpdate, "task.updated")
	expect("Bob, for a task moved out of the shared workspace", bob, "")
	expect("Alice, for a task moved out of the shared workspace", alice, "task.updated@")

	change(100, 1000, entity.ActionTaskDelete, "task.deleted")
	if es := expect("Bob, for a delete", bob, "team.task.deleted@"+ten); len(es) == 1 && es[0].Payload["id"] != monoflake.ID(1000).String() {
		t.Errorf("the delete carries %v", es[0].Payload)
	}
}

// remoteForwarder stands in for cluster mode: every user's pages are on
// another instance, and the events offered for them are kept.
type remoteForwarder struct{ offered []string }

func (*remoteForwarder) Elsewhere(string) bool { return true }
func (f *remoteForwarder) Offer(_ int64, userID string, _ []byte) {
	f.offered = append(f.offered, userID)
}

// teamRows answers the Teams fan-out's reads: Bob reads workspace 100 in
// team 10, and Carol is a member of team 11.
type teamRows struct{}

func (teamRows) ListTeamReaders(context.Context, int64) ([]teamrepo.TeamReader, error) {
	return []teamrepo.TeamReader{{TeamID: 10, UserID: 2}}, nil
}

func (teamRows) TeamWorkspaceInfo(_ context.Context, workspaceID int64) (teamrepo.TeamWorkspaceRow, error) {
	return teamrepo.TeamWorkspaceRow{ID: workspaceID}, nil
}

func (teamRows) ListTeamMembers(context.Context, int64) ([]teamrepo.TeamMemberWithUser, error) {
	return []teamrepo.TeamMemberWithUser{{TeamMember: teammodel.TeamMember{UserID: 4}}}, nil
}

// In cluster mode a teammate whose pages are on another instance is still
// sent a team's task and skill events, for the bus to forward: no page
// open here is no reason for the host to answer that nobody listens.
func TestTeamEventsReachTeammatesElsewhere(t *testing.T) {
	bus := eventbus.New()
	fwd := &remoteForwarder{}
	bus.Forward(fwd)
	live := teamLive(&addOnServices{bus: bus})
	live.LiveTask = func(context.Context, addon.Event) (addon.LiveTask, error) {
		return addon.LiveTask{Type: "task.deleted", WorkspaceID: 100, Payload: []byte(`{"id":"x"}`)}, nil
	}
	teamlive.TaskChanged(context.Background(), teamRows{}, live, addon.Event{Type: "task.deleted", WorkspaceID: 100, Resource: "task", ResourceID: 1})
	teamlive.SkillChanged(context.Background(), teamRows{}, live, "team_skill_create", 11, 50)
	if want := []string{monoflake.ID(2).String(), monoflake.ID(4).String()}; strings.Join(fwd.offered, ",") != strings.Join(want, ",") {
		t.Errorf("offered %v, want %v", fwd.offered, want)
	}
}
