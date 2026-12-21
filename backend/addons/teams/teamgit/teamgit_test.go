// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamgit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
)

// The team workspace 30 of team 20, which user 7 is a member of.
const (
	member        = int64(7)
	team          = int64(20)
	teamWorkspace = int64(30)
)

// store is a team workspace's git sync kept in memory, at the team's
// version; a member of team 20 reads and changes team workspace 30's, and
// anyone else's is addon.ErrNotFound. err fails every call.
type store struct {
	row     *teammodel.TeamWorkspaceGitSync
	version int64
	acts    []teammodel.TeamManagementActivity
	err     error
}

func (s *store) mine(userID, teamID, teamWorkspaceID int64) error {
	if s.err != nil {
		return s.err
	}
	if userID != member || teamID != team || teamWorkspaceID != teamWorkspace {
		return addon.ErrNotFound
	}
	return nil
}

func (s *store) GetTeamWorkspaceGitSync(_ context.Context, userID, teamID, teamWorkspaceID int64) (*teammodel.TeamWorkspaceGitSync, error) {
	if err := s.mine(userID, teamID, teamWorkspaceID); err != nil {
		return nil, err
	}
	return s.row, nil
}

func (s *store) change(userID, teamID, teamWorkspaceID, version int64, act teammodel.TeamManagementActivity) (int64, error) {
	if err := s.mine(userID, teamID, teamWorkspaceID); err != nil {
		return 0, err
	}
	if version != s.version {
		return s.version, &teamrepo.TeamVersionConflict{Current: s.version}
	}
	s.acts = append(s.acts, act)
	s.version++
	return s.version, nil
}

func (s *store) SaveTeamWorkspaceGitSync(_ context.Context, row teammodel.TeamWorkspaceGitSync, version int64, act teammodel.TeamManagementActivity) (int64, error) {
	next, err := s.change(row.UserID, row.TeamID, row.TeamWorkspaceID, version, act)
	if err == nil {
		s.row = &row
	}
	return next, err
}

func (s *store) DeleteTeamWorkspaceGitSync(_ context.Context, userID, teamID, teamWorkspaceID, version int64, act teammodel.TeamManagementActivity) (int64, error) {
	next, err := s.change(userID, teamID, teamWorkspaceID, version, act)
	if err == nil {
		s.row = nil
	}
	return next, err
}

// host is the addon.Host functions the controller is given, recording what
// it was told.
type host struct {
	ids     int64
	changed []int64
	counts  []addon.Count
	asked   []int64
}

func (h *host) params(s Store) Params {
	return Params{
		Store:  s,
		NextID: func() int64 { h.ids++; return 1000 + h.ids },
		GitTarget: func(provider, repo, branch string) (string, string, error) {
			if provider != "github" {
				return "", "", &addon.Refusal{Status: 422, Message: "unknown git host " + provider}
			}
			if branch == "" {
				branch = "agentrq"
			}
			return repo, branch, nil
		},
		GitRepositories: func(_ context.Context, userID int64) []addon.GitRepository {
			h.asked = append(h.asked, userID)
			return []addon.GitRepository{{Provider: "github", Repo: "acme/skills"}}
		},
		GitSyncChanged: func(_ context.Context, userID int64) { h.changed = append(h.changed, userID) },
		Count:          func(_ context.Context, c addon.Count) { h.counts = append(h.counts, c) },
	}
}

func req(userID, version int64) teamentity.TeamGitSyncRequest {
	return teamentity.TeamGitSyncRequest{UserID: userID, TeamID: team, TeamWorkspaceID: teamWorkspace, Version: version}
}

func save(userID, version int64, provider, repo string) teamentity.SaveTeamGitSyncRequest {
	return teamentity.SaveTeamGitSyncRequest{TeamGitSyncRequest: req(userID, version), Provider: provider, Repo: repo}
}

// A team workspace with no sync reads as not enabled; a member sets one
// from the team's version, which is pushed with their connection from now
// on, read back with how its last push went, and stopped from the next
// version.
func TestAMemberSetsAndStopsATeamWorkspacesSync(t *testing.T) {
	ctx := context.Background()
	s, h := &store{version: 1}, &host{}
	c := New(h.params(s))

	if rs, err := c.GetTeamGitSync(ctx, req(member, 0)); err != nil || !reflect.DeepEqual(rs, &teamentity.TeamGitSync{}) {
		t.Fatalf("none yet: %+v, %v", rs, err)
	}
	rs, err := c.SaveTeamGitSync(ctx, save(member, 1, "github", "acme/skills"))
	want := &teamentity.TeamGitSync{Version: 2, Enabled: true, Provider: "github", Repo: "acme/skills", Branch: "agentrq"}
	if err != nil || !reflect.DeepEqual(rs, want) {
		t.Fatalf("saved %+v, %v; want %+v", rs, err, want)
	}
	if r := s.row; r.ID != 1001 || r.UserID != member || r.TeamID != team || r.TeamWorkspaceID != teamWorkspace || r.CreatedAt.IsZero() || !r.CreatedAt.Equal(r.UpdatedAt) {
		t.Errorf("the row %+v", r)
	}
	if len(s.acts) != 1 || s.acts[0].ID != 1002 || !s.acts[0].CreatedAt.Equal(s.row.CreatedAt) {
		t.Errorf("the team activity %+v", s.acts)
	}
	if !reflect.DeepEqual(h.changed, []int64{member}) {
		t.Errorf("first push queued for %v", h.changed)
	}
	if !reflect.DeepEqual(h.counts, []addon.Count{{Action: teamentity.CountTeamGitSyncSave, UserID: member, Actor: "human"}}) {
		t.Errorf("counted %+v", h.counts)
	}

	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	s.row.LastSyncedAt, s.row.LastCommit, s.row.LastURL, s.row.LastError = &at, "c1", "https://example.com/c1", "earlier"
	rs, err = c.GetTeamGitSync(ctx, req(member, 0))
	want = &teamentity.TeamGitSync{Enabled: true, Provider: "github", Repo: "acme/skills", Branch: "agentrq",
		LastSyncedAt: &at, LastCommit: "c1", LastURL: "https://example.com/c1", LastError: "earlier"}
	if err != nil || !reflect.DeepEqual(rs, want) || len(h.asked) != 0 {
		t.Fatalf("read back %+v, %v (repositories asked for %v)", rs, err, h.asked)
	}

	if next, err := c.DeleteTeamGitSync(ctx, req(member, 2)); err != nil || next != 3 || s.row != nil {
		t.Fatalf("stopped: %d, %v, row %+v", next, err, s.row)
	}
	if len(s.acts) != 2 || s.acts[1].ID != 1003 {
		t.Errorf("the team activities %+v", s.acts)
	}
	if rs, err := c.GetTeamGitSync(ctx, req(member, 0)); err != nil || rs.Enabled {
		t.Fatalf("after stopping: %+v, %v", rs, err)
	}
}

// A member reads the repositories their own connections can push to beside
// a team workspace's sync, only when asked.
func TestAMemberReadsTheirRepositoriesWhenAsked(t *testing.T) {
	ctx := context.Background()
	h := &host{}
	c := New(h.params(&store{}))
	r := req(member, 0)
	r.Repositories = true
	rs, err := c.GetTeamGitSync(ctx, r)
	if err != nil || !reflect.DeepEqual(rs.Repositories, []addon.GitRepository{{Provider: "github", Repo: "acme/skills"}}) || !reflect.DeepEqual(h.asked, []int64{member}) {
		t.Fatalf("repositories %+v, %v, asked for %v", rs, err, h.asked)
	}
}

// Another team's workspace is not found; an unknown host is refused as the
// server refuses it; a change from a replaced version is a
// *teamentity.TeamVersionError at the team's version; and a store's
// failure is the controller's. Nothing refused is pushed, counted or
// audited.
func TestATeamWorkspacesSyncRefusals(t *testing.T) {
	ctx := context.Background()
	l := auditCapture(t)
	s, h := &store{version: 4}, &host{}
	c := New(h.params(s))

	if _, err := c.GetTeamGitSync(ctx, req(member+1, 0)); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("another team's read: %v", err)
	}
	var refusal *addon.Refusal
	if _, err := c.SaveTeamGitSync(ctx, save(member, 4, "svn", "a/b")); !errors.As(err, &refusal) || refusal.Message != "unknown git host svn" {
		t.Errorf("an unknown host: %v", err)
	}
	var ve *teamentity.TeamVersionError
	if _, err := c.SaveTeamGitSync(ctx, save(member, 1, "github", "acme/skills")); !errors.As(err, &ve) || ve.Version != 4 {
		t.Errorf("a save from a replaced version: %v", err)
	}
	if next, err := c.DeleteTeamGitSync(ctx, req(member, 2)); !errors.As(err, &ve) || ve.Version != 4 || next != 4 {
		t.Errorf("a stop from a replaced version: %d, %v", next, err)
	}
	if _, err := c.DeleteTeamGitSync(ctx, req(member+1, 4)); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("another team's stop: %v", err)
	}

	boom := errors.New("boom")
	s.err = boom
	if _, err := c.GetTeamGitSync(ctx, req(member, 0)); !errors.Is(err, boom) {
		t.Errorf("a failed read: %v", err)
	}
	if _, err := c.SaveTeamGitSync(ctx, save(member, 4, "github", "acme/skills")); !errors.Is(err, boom) {
		t.Errorf("a failed save: %v", err)
	}
	if _, err := c.DeleteTeamGitSync(ctx, req(member, 4)); !errors.Is(err, boom) {
		t.Errorf("a failed stop: %v", err)
	}
	if len(h.changed)+len(h.counts) != 0 || s.row != nil || l.buf.Len() != 0 {
		t.Errorf("refused changes queued %v, counted %+v, saved %+v, audited %s", h.changed, h.counts, s.row, l.buf.String())
	}
}

// A sync saved and stopped writes its audit lines, by the request's client
// when it names one and by the member otherwise.
func TestATeamWorkspacesSyncIsAudited(t *testing.T) {
	l := auditCapture(t)
	c := New((&host{}).params(&store{version: 1}))
	where := map[string]any{"team_id": monoflake.ID(team).String(), "team_workspace_id": monoflake.ID(teamWorkspace).String()}

	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: "human", RequestSource: "web", UserID: "u-client"})
	if _, err := c.SaveTeamGitSync(ctx, save(member, 1, "github", "acme/skills")); err != nil {
		t.Fatal(err)
	}
	l.only(t, teamentity.AuditTeamWorkspaceGitSyncSave, with(where, map[string]any{"user_id": "u-client", "actor": "human", "provider": "github"}))
	if _, err := c.DeleteTeamGitSync(context.Background(), req(member, 2)); err != nil {
		t.Fatal(err)
	}
	l.only(t, teamentity.AuditTeamWorkspaceGitSyncDelete, with(where, map[string]any{"user_id": monoflake.ID(member).String(), "provider": nil}))
}

// auditLog captures the audit lines written while a test runs.
type auditLog struct{ buf bytes.Buffer }

func auditCapture(t *testing.T) *auditLog {
	t.Helper()
	l := &auditLog{}
	old := log.Logger
	log.Logger = zerolog.New(&l.buf)
	t.Cleanup(func() { log.Logger = old })
	return l
}

// only checks the one audit line written since the last check: a success of
// action a carrying every field of want, nil for a field it must not carry.
func (l *auditLog) only(t *testing.T, a audit.Action, want map[string]any) {
	t.Helper()
	var lines []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m["audit"] == float64(1) {
			lines = append(lines, m)
		}
	}
	l.buf.Reset()
	if len(lines) != 1 {
		t.Fatalf("wrote %d audit lines, want one %s: %v", len(lines), a, lines)
	}
	got := lines[0]
	if got["action"] != string(a) || got["outcome"] != "success" {
		t.Errorf("wrote %v, want a %s success", got, a)
	}
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s is %v, want %v", a, k, got[k], v)
		}
	}
}

func with(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
