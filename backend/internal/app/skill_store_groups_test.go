// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// groupSkills stands in for the skills an add-on gives a workspace's agent
// besides the account's, and records each call as "<call> <user>@<workspace>
// <what>".
type groupSkills struct {
	// skill is the group skill of every name, nil for none; listed what a
	// search finds.
	skill  *addon.GroupSkill
	listed []addon.GroupSkill
	// home is the group a new skill goes to, 0 for the account.
	home int64
	// gone answers a delete.
	gone bool

	// err fails a read or a write of a skill found.
	searchErr, findErr, homeErr, err error

	calls []string
	saved []groupSave
	// fields are a new skill's, as the save sent them.
	fields map[string]any
}

type groupSave struct {
	group               int64
	name, path, content string
	version             int64
}

func (g *groupSkills) part() *addon.WorkspaceSkills {
	called := func(call, userID string, workspaceID int64, what string) {
		g.calls = append(g.calls, fmt.Sprintf("%s %s@%d %s", call, userID, workspaceID, what))
	}
	return &addon.WorkspaceSkills{
		Search: func(_ context.Context, userID string, workspaceID int64, q string) ([]addon.GroupSkill, error) {
			called("search", userID, workspaceID, q)
			return g.listed, g.searchErr
		},
		Find: func(_ context.Context, userID string, workspaceID int64, name string) (addon.GroupSkill, error) {
			called("find", userID, workspaceID, name)
			if g.findErr != nil {
				return addon.GroupSkill{}, g.findErr
			}
			if g.skill == nil {
				return addon.GroupSkill{}, addon.ErrNotFound
			}
			return *g.skill, nil
		},
		LoadFile: func(_ context.Context, userID string, workspaceID int64, name, path string) (string, int64, error) {
			called("load", userID, workspaceID, name+"/"+path)
			return "group " + path, 5, g.err
		},
		SaveFile: func(_ context.Context, userID string, workspaceID, groupID int64, name, path, content string, version *int64) (int64, error) {
			called("save", userID, workspaceID, name+"/"+path)
			s := groupSave{group: groupID, name: name, path: path, content: content}
			if version != nil {
				s.version = *version
			}
			g.saved = append(g.saved, s)
			return 6, g.err
		},
		DeleteFile: func(_ context.Context, userID string, workspaceID int64, name, path string) error {
			called("deleteFile", userID, workspaceID, name+"/"+path)
			return g.err
		},
		Delete: func(_ context.Context, userID string, workspaceID int64, name string) (bool, error) {
			called("delete", userID, workspaceID, name)
			return g.gone, g.err
		},
		Home: func(_ context.Context, userID string, workspaceID int64, name string, fields map[string]any) (int64, string, error) {
			called("home", userID, workspaceID, name)
			g.fields = fields
			if g.homeErr != nil || g.home == 0 {
				return 0, "", g.homeErr
			}
			return g.home, "Backend", nil
		},
		SaveFields: []addon.SkillField{
			{Name: "crew", Bool: true, Description: "For a new skill only: false keeps it this account's."},
			{Name: "crewName", Description: "For a new skill only: the crew it belongs to, by name."},
		},
		Texts: addon.SkillTexts{
			Listed: func(group string) string { return " (crew " + group + ")" },
			Loaded: func(group string, version int64) string {
				return fmt.Sprintf("\n\nA skill of crew %s, version %d.", group, version)
			},
			Saved: func(uri string, size int, group string, version int64) string {
				return fmt.Sprintf("Saved %s (%d bytes) in crew %s, version %d.", uri, size, group, version)
			},
			Left: func(uri, group string, gone bool) string {
				return fmt.Sprintf("Left %s of crew %s, gone %v.", uri, group, gone)
			},
			Hidden: func(name, group string) string {
				return fmt.Sprintf("skill %q of crew %q is off here", name, group)
			},
			Save:    ", except in a workspace of a crew, where it is the crew's unless crew is false.",
			Version: "The version skills load showed for this file. Needed to replace a file of a crew's skill.",
		},
	}
}

// groupsOn registers an add-on alone for the test that gives a workspace's
// agent skills and memory besides its own, and turns it on in the app's
// config: what the workspace's tools say of them is the add-on's.
func groupsOn(t *testing.T) func(*Config) {
	t.Helper()
	withAddOns(t, addon.AddOn{Name: "crews", Block: "crews", Defaults: []byte("enabled: false\n"), Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{
			WorkspaceSkills: (&groupSkills{}).part(),
			WorkspaceMemory: &addon.WorkspaceMemory{
				Peers:       func(context.Context, int64, int64) ([]addon.MemoryPeer, error) { return nil, nil },
				LoadName:    "In a workspace of a crew the index lists each member's memory, which this reads.",
				SaveName:    "In a workspace of a crew, your own is <workspaceId>/memory.md.",
				SaveDetails: "In a workspace of a crew, memory.md is the crew's index and saving it is refused.",
			},
		}, nil
	}})
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"crews": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

// groupOnly is a workspace whose account has no skill of the name, and whose
// group has one.
func groupOnly(on bool) *fakeSkillCrud {
	return &fakeSkillCrud{getErr: base.ErrNotFound, fileErr: base.ErrNotFound, group: groupSkills{
		skill: &addon.GroupSkill{Name: "tdd", GroupID: 40, Group: "Backend", On: on, Files: []string{"SKILL.md", "b.md"}}}}
}

func refusalText(err error) string {
	var r *mcp.SkillRefusal
	if errors.As(err, &r) {
		return r.Message
	}
	return ""
}

// The agent sees its own skills and its groups' as one list by name, paged
// after merging; a group's skill sharing a name with its own is left out, as
// the agent's own wins it.
func TestSkillStore_SearchMergesTheGroupsSkills(t *testing.T) {
	ctx := context.Background()
	f := &fakeSkillCrud{
		skills: []entity.Skill{{Name: "review", Description: "own review"}, {Name: "tdd", Description: "own tdd"}},
		group: groupSkills{listed: []addon.GroupSkill{
			{Name: "tdd", Description: "group tdd", Group: "Backend"},
			{Name: "deploy", Description: "group deploy", Group: "Backend"},
		}},
	}
	got, total, err := newSkillStore(f).SearchSkills(ctx, " de ", 0, 0)
	want := []mcp.SkillSummary{{Name: "deploy", Description: "group deploy", Group: "Backend"}, {Name: "review", Description: "own review"}, {Name: "tdd", Description: "own tdd"}}
	if err != nil || total != 3 || !reflect.DeepEqual(got, want) {
		t.Errorf("the search gave %+v of %d (%v), want %+v of 3", got, total, err, want)
	}
	if !reflect.DeepEqual(f.group.calls, []string{"search owner@7 de"}) || f.search.Limit != 0 || f.search.Offset != 0 {
		t.Errorf("asked the add-on %v and the account's %+v, want one search and every own match", f.group.calls, f.search)
	}
	if got, total, _ := newSkillStore(f).SearchSkills(ctx, "", 1, 1); total != 3 || !reflect.DeepEqual(got, want[1:2]) {
		t.Errorf("the second page of one is %+v of %d, want %+v", got, total, want[1:2])
	}
	if got, total, _ := newSkillStore(f).SearchSkills(ctx, "", 2, 9); total != 3 || len(got) != 0 {
		t.Errorf("a page past the end is %+v of %d, want none of 3", got, total)
	}
	f.skills = make([]entity.Skill, crud.MaxSkillSearchLimit+5)
	for i := range f.skills {
		f.skills[i].Name = strings.Repeat("a", i+1)
	}
	if got, total, _ := newSkillStore(f).SearchSkills(ctx, "", 500, 0); len(got) != crud.MaxSkillSearchLimit || total != crud.MaxSkillSearchLimit+7 {
		t.Errorf("a limit over the most gave %d of %d, want %d", len(got), total, crud.MaxSkillSearchLimit)
	}
	g := groupSkills{listed: []addon.GroupSkill{{Name: "x"}}}
	s := &skillStore{crud: &secondSearchFails{fakeSkillCrud: &fakeSkillCrud{}}, workspaceID: 7, userID: "owner", groups: g.part()}
	if _, _, err := s.SearchSkills(ctx, "", 0, 0); refusalText(err) != "second" {
		t.Errorf("a failure listing every own match gave %v", err)
	}
}

type secondSearchFails struct {
	*fakeSkillCrud
	calls int
}

func (s *secondSearchFails) SearchSkills(ctx context.Context, req entity.SearchSkillsRequest) (*entity.SearchSkillsResponse, error) {
	if s.calls++; s.calls == 2 {
		return nil, &crud.SkillError{Message: "second"}
	}
	return s.fakeSkillCrud.SearchSkills(ctx, req)
}

// A group's skill the workspace is on for reads as the agent's own would,
// with its version and group, and its files listed with SKILL.md.
func TestSkillStore_LoadsAGroupsSkill(t *testing.T) {
	ctx := context.Background()
	f := groupOnly(true)
	file, found, err := newSkillStore(f).LoadSkillFile(ctx, "tdd", "SKILL.md")
	want := mcp.SkillFile{Content: "group SKILL.md", Files: []string{"SKILL.md", "b.md"}, Version: 5, Group: "Backend"}
	if err != nil || !found || !reflect.DeepEqual(file, want) {
		t.Errorf("loading the group's skill gave %+v %v %v, want %+v", file, found, err, want)
	}
	if want := []string{"find owner@7 tdd", "load owner@7 tdd/SKILL.md"}; !reflect.DeepEqual(f.group.calls, want) {
		t.Errorf("asked the add-on %v, want %v", f.group.calls, want)
	}
	if file, found, _ := newSkillStore(groupOnly(true)).LoadSkillFile(ctx, "tdd", "b.md"); !found || file.Files != nil || file.Content != "group b.md" {
		t.Errorf("a group skill's other file read %+v %v", file, found)
	}
	// An own skill hidden here gives way to the group's: the human chose it.
	hidden := groupOnly(true)
	hidden.getErr, hidden.notHere = nil, true
	if file, found, _ := newSkillStore(hidden).LoadSkillFile(ctx, "tdd", "SKILL.md"); !found || file.Group != "Backend" {
		t.Errorf("an own skill hidden here hid the group's: %+v %v", file, found)
	}
	// One the workspace is not on for is not there for the agent, nor a
	// missing file.
	if _, found, err := newSkillStore(groupOnly(false)).LoadSkillFile(ctx, "tdd", "SKILL.md"); found || err != nil {
		t.Errorf("a group's skill that is off here was found (%v, %v)", found, err)
	}
	missing := groupOnly(true)
	missing.group.err = addon.ErrNotFound
	if _, found, err := newSkillStore(missing).LoadSkillFile(ctx, "tdd", "c.md"); found || err != nil {
		t.Errorf("a missing file of the group's was found (%v, %v)", found, err)
	}
	failing := groupOnly(true)
	failing.group.err = &crud.SkillError{Message: "bad path"}
	if _, _, err := newSkillStore(failing).LoadSkillFile(ctx, "tdd", "../x"); refusalText(err) != "bad path" {
		t.Errorf("a refused read of the group's gave %v", err)
	}
}

// A write to a group's skill goes to its group on the version read; one the
// workspace is not on for is refused, in the add-on's words.
func TestSkillStore_WritesAGroupsSkill(t *testing.T) {
	ctx := context.Background()
	f := groupOnly(true)
	s := newSkillStore(f)
	saved, err := s.SaveSkillFile(ctx, "tdd", "b.md", "x", 5, mcp.SkillTarget{Fields: map[string]any{"crewName": "ignored"}})
	if err != nil || saved != (mcp.SkillSaved{Version: 6, Group: "Backend"}) {
		t.Errorf("saving a file of the group's gave %+v, %v", saved, err)
	}
	if want := []groupSave{{group: 40, name: "tdd", path: "b.md", content: "x", version: 5}}; !reflect.DeepEqual(f.group.saved, want) || len(f.saved) != 0 || f.group.fields != nil {
		t.Errorf("the save was sent as %+v and %+v, placed by %v", f.group.saved, f.saved, f.group.fields)
	}
	if ok, err := s.DeleteSkillFile(ctx, "tdd", "b.md"); !ok || err != nil {
		t.Errorf("deleting a file of the group's gave %v, %v", ok, err)
	}
	f.group.gone = true
	if d, err := s.DeleteSkill(ctx, "tdd"); err != nil || d != (mcp.SkillDeleted{Deleted: true, Group: "Backend", Gone: true}) {
		t.Errorf("deleting the group's skill gave %+v, %v", d, err)
	}
	if want := []string{"find owner@7 tdd", "save owner@7 tdd/b.md", "find owner@7 tdd", "deleteFile owner@7 tdd/b.md", "find owner@7 tdd", "delete owner@7 tdd"}; !reflect.DeepEqual(f.group.calls, want) {
		t.Errorf("asked the add-on %v, want %v", f.group.calls, want)
	}

	f.group.err = &crud.SkillError{Message: "conflict"}
	if _, err := s.SaveSkillFile(ctx, "tdd", "b.md", "x", 1, mcp.SkillTarget{}); refusalText(err) != "conflict" {
		t.Errorf("a refused save to the group's gave %v", err)
	}
	if d, err := s.DeleteSkill(ctx, "tdd"); d.Deleted || refusalText(err) != "conflict" {
		t.Errorf("a refused delete of the group's gave %+v, %v", d, err)
	}

	off := newSkillStore(groupOnly(false))
	want := `skill "tdd" of crew "Backend" is off here`
	if _, err := off.SaveSkillFile(ctx, "tdd", "SKILL.md", "x", 0, mcp.SkillTarget{}); refusalText(err) != want {
		t.Errorf("a save to a group's skill that is off here gave %v", err)
	}
	if _, err := off.DeleteSkill(ctx, "tdd"); refusalText(err) != want {
		t.Errorf("a delete of a group's skill that is off here gave %v", err)
	}

	none := &fakeSkillCrud{getErr: base.ErrNotFound}
	if d, err := newSkillStore(none).DeleteSkill(ctx, "tdd"); d.Deleted || err != nil {
		t.Errorf("deleting no skill gave %+v, %v", d, err)
	}
	if ok, err := newSkillStore(none).DeleteSkillFile(ctx, "tdd", "a.md"); ok || err != nil {
		t.Errorf("deleting a file of no skill gave %v, %v", ok, err)
	}
	if len(none.deleted) != 0 {
		t.Errorf("nothing to delete still asked the controller: %+v", none.deleted)
	}
}

// A new skill goes where the add-on says, from the fields the save sent: to
// a group, or with none to the account; its refusal saves nothing.
func TestSkillStore_ANewSkillsHome(t *testing.T) {
	ctx := context.Background()
	to := mcp.SkillTarget{Fields: map[string]any{"crew": true, "crewName": "Backend"}}
	save := func(g groupSkills) (*fakeSkillCrud, mcp.SkillSaved, error) {
		f := &fakeSkillCrud{getErr: base.ErrNotFound, group: g}
		saved, err := newSkillStore(f).SaveSkillFile(ctx, "new", "SKILL.md", "x", 0, to)
		if want := []string{"find owner@7 new", "home owner@7 new"}; !reflect.DeepEqual(f.group.calls[:2], want) || !reflect.DeepEqual(f.group.fields, to.Fields) {
			t.Errorf("asked the add-on %v with %v, want %v with the save's fields", f.group.calls, f.group.fields, want)
		}
		return f, saved, err
	}
	f, saved, err := save(groupSkills{home: 40})
	if want := []groupSave{{group: 40, name: "new", path: "SKILL.md", content: "x"}}; err != nil || saved != (mcp.SkillSaved{Version: 6, Group: "Backend"}) || !reflect.DeepEqual(f.group.saved, want) || len(f.saved) != 0 {
		t.Errorf("a group's: gave %+v %v, saving %+v and %+v", saved, err, f.group.saved, f.saved)
	}
	f, saved, err = save(groupSkills{})
	if err != nil || saved != (mcp.SkillSaved{Version: 9}) || len(f.group.saved) != 0 || len(f.saved) != 1 {
		t.Errorf("the account's: gave %+v %v, saving %+v and %+v", saved, err, f.group.saved, f.saved)
	}
	f, _, err = save(groupSkills{homeErr: &addon.Refusal{Status: 422, Message: "pick one"}})
	if refusalText(err) != "pick one" || len(f.group.saved)+len(f.saved) != 0 {
		t.Errorf("refused: gave %v, saving %+v and %+v", err, f.group.saved, f.saved)
	}
}

// With no add-on's skills the store is the account's alone: nothing else is
// searched or found, a hidden account skill is refused as the account's,
// and a new skill stays the account's whatever the save sent.
func TestSkillStoreWithNoGroups(t *testing.T) {
	ctx := context.Background()
	f := &fakeSkillCrud{skills: []entity.Skill{{Name: "tdd", Description: "own tdd"}}}
	s := &skillStore{crud: f, workspaceID: 7, userID: "owner"}
	if got, total, err := s.SearchSkills(ctx, "", 0, 0); err != nil || len(got) != 1 || got[0].Group != "" {
		t.Errorf("search %+v of %d, %v", got, total, err)
	}
	f.notHere = true
	if _, found, err := s.LoadSkillFile(ctx, "tdd", "SKILL.md"); found || err != nil {
		t.Errorf("a skill not on here loaded: %v %v", found, err)
	}
	if _, err := s.SaveSkillFile(ctx, "tdd", "SKILL.md", "x", 0, mcp.SkillTarget{}); !strings.Contains(refusalText(err), "belongs to the account but is not on in this workspace") {
		t.Errorf("a write to a skill not on here: %v", err)
	}
	f.notHere, f.getErr = false, base.ErrNotFound
	if _, err := s.SaveSkillFile(ctx, "new", "SKILL.md", "x", 0, mcp.SkillTarget{Fields: map[string]any{"crew": true}}); err != nil || len(f.saved) != 1 {
		t.Errorf("a new skill went to %v, %v", f.saved, err)
	}
}

// An add-on's refusal reaches the agent word for word, as the server's own.
func TestSkillRefusalOfAnAddOn(t *testing.T) {
	if refusalText(refusal(&addon.Refusal{Status: 422, Message: "pick one"})) != "pick one" {
		t.Error("an add-on's refusal is not the agent's")
	}
}
