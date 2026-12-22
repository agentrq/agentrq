// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// leaving is a server where Alice's alpha is opted into the team's deploy,
// lint and fresh but out of gone, and her beta into docs' notes. Her own
// account has deploy with the team's files, and a lint of its own, on in
// gamma.
func leaving(t *testing.T, o serving) *served {
	t.Helper()
	s := serve(t, o)
	for _, name := range []string{"deploy", "lint", "fresh", "gone"} {
		s.save(alpha, "skill://"+name, md(name, "About "+name+"."), 0)
	}
	s.save(beta, "skill://notes", md("notes", "About notes."), 0)
	s.ok(alice, "PUT", "/workspaces/"+b62(alpha)+"/team-skills/"+s.teamSkillID("gone"), `{"on":false}`)
	s.keep(gamma, "skill://deploy", md("deploy", "About deploy."))
	s.keep(gamma, "skill://lint", md("lint", "Ours."))
	return s
}

// leave has user leave the team core, on its version now.
func (s *served) leave(user int64) func() (int, string) {
	s.t.Helper()
	version, _ := at(s.ok(user, "GET", teamPath(""), ""), "version").(float64)
	return func() (int, string) {
		return s.Call(user, "POST", teamPath("/leave"), `{"version":`+strconv.Itoa(int(version))+`}`)
	}
}

func (s *served) wantOwn(user int64, want map[string][]int64) {
	s.t.Helper()
	ids := map[string][]string{}
	for name, on := range want {
		ids[name] = []string{}
		for _, ws := range on {
			ids[name] = append(ids[name], b62(ws))
		}
		slices.Sort(ids[name])
	}
	if got := s.ownSkills(user); !reflect.DeepEqual(got, ids) {
		s.t.Errorf("%d has the skills %v, want %v", user, got, ids)
	}
}

// ownFile is a file of an account's own skill.
func (s *served) ownFile(user int64, name string) string {
	s.t.Helper()
	content, _ := at(s.ok(user, "GET", "/skills/"+name+"/files/SKILL.md", ""), "file", "content").(string)
	return content
}

// A member who leaves keeps every team skill a workspace of theirs was
// opted into, on in it: their own skill when it has the same files, a copy
// under <name>-<team workspace> when theirs differs, and a copy of its own
// name otherwise. The last member's copies come before the team's skills go.
func TestServer_LeavingKeepsTheTeamSkills(t *testing.T) {
	s := leaving(t, serving{})
	s.wantBlobs("before anyone leaves", 5, 2)
	if status, body := s.leave(alice)(); status/100 != 2 {
		t.Fatalf("Alice leaving answered %d %s", status, body)
	}
	alices := map[string][]int64{"deploy": {alpha, gamma}, "lint": {gamma}, "lint-backend": {alpha}, "fresh": {alpha}, "notes": {beta}}
	s.wantOwn(alice, alices)
	s.wantBlobs("after Alice left", 5, 5)
	if got := s.ownFile(alice, "lint-backend"); !strings.Contains(got, "name: lint-backend\n") || !strings.Contains(got, "About lint.") {
		t.Errorf("the renamed copy reads %q", got)
	}
	var choices int64
	if s.db.Model(&teammodel.TeamSkillChoice{}).Where("workspace_id = ?", alpha).Count(&choices); choices != 0 {
		t.Errorf("alpha keeps %d choices of a team it left", choices)
	}

	// Bob, the last, keeps his workspace's four; the team's skills go with
	// the team.
	if status, body := s.leave(bob)(); status/100 != 2 {
		t.Fatalf("Bob leaving answered %d %s", status, body)
	}
	s.wantOwn(bob, map[string][]int64{"deploy": {theirs}, "lint": {theirs}, "fresh": {theirs}, "gone": {theirs}})
	s.wantBlobs("after the last left", 0, 9)
	if got := s.ownFile(bob, "deploy"); !strings.Contains(got, "About deploy.") {
		t.Errorf("Bob's deploy reads %q once the team's is gone", got)
	}
	s.wantOwn(alice, alices)
	s.refuses(bob, "GET", teamPath(""), "", http.StatusNotFound, "")
}

// meanwhile makes change as the last of a leaving member's copies is written,
// after every team skill was read for them, with how many times it was so.
func meanwhile(change func(n int) error) serving {
	n := 0
	return serving{host: func(h *addon.Host) {
		write := h.AccountSkills.Write
		h.AccountSkills.Write = func(ctx context.Context, userID int64, sk addon.NewAccountSkill) (addon.WrittenSkill, error) {
			if strings.HasPrefix(sk.Name, "notes") {
				n++
				if err := change(n); err != nil {
					return addon.WrittenSkill{}, err
				}
			}
			return write(ctx, userID, sk)
		}
	}}
}

// Copies made from what changed before the member was out are made again; a
// team whose skills change each time refuses, and leaves no copy behind.
func TestServer_LeavingWhileTheSkillsChange(t *testing.T) {
	var s *served
	tries, change := 0, func(int) {}
	s = leaving(t, meanwhile(func(n int) error { tries = n; change(n); return nil }))
	leave := s.leave(alice)
	change = func(n int) {
		s.save(theirs, "skill://fresh", md("fresh", "Change "+strconv.Itoa(n)+"."), int64(n))
	}
	if status, body := leave(); status != http.StatusConflict || !strings.Contains(body, "kept changing") || tries != 3 {
		t.Errorf("leaving a team whose skills change each time answered %d %s after %d tries", status, body, tries)
	}
	s.wantBlobs("after the refusal", 5, 2)

	// Once, a team skill; then, a name the copies were to take.
	change = func(n int) {
		switch n {
		case 4:
			s.save(theirs, "skill://fresh", md("fresh", "The last change."), 4)
		case 5:
			s.keep(gamma, "skill://notes", md("notes", "Mine now."))
		}
	}
	if status, body := leave(); status/100 != 2 || tries != 6 {
		t.Fatalf("leaving a team whose skills changed twice answered %d %s after %d tries", status, body, tries)
	}
	s.wantOwn(alice, map[string][]int64{"deploy": {alpha, gamma}, "lint": {gamma}, "lint-backend": {alpha}, "fresh": {alpha}, "notes": {gamma}, "notes-docs": {beta}})
	if got := s.ownFile(alice, "fresh"); !strings.Contains(got, "The last change.") {
		t.Errorf("Alice kept fresh as %q", got)
	}
	s.wantBlobs("after leaving", 5, 6)
}

// A name the account holds as a link, or that a copy already took, is never
// free; a member with nothing to keep leaves with nothing.
func TestServer_TheNamesOfSkillsKept(t *testing.T) {
	s := leaving(t, serving{})
	s.linkSkill("notes")
	s.keep(gamma, "skill://fresh", md("fresh", "Mine."))
	s.keep(gamma, "skill://lint-backend", md("lint-backend", "Taken."))
	if status, body := s.leave(alice)(); status/100 != 2 {
		t.Fatalf("leaving answered %d %s", status, body)
	}
	got := slices.Sorted(maps.Keys(s.ownSkills(alice)))
	for _, name := range []string{"fresh-backend", "lint-backend-2", "notes-docs"} {
		if !slices.Contains(got, name) {
			t.Errorf("Alice has %v, without %s", got, name)
		}
	}
	if status, body := s.Call(dave, "POST", "/teams/"+b62(ops)+"/leave", `{"version":1}`); status/100 != 2 || len(s.ownSkills(dave)) != 0 {
		t.Errorf("Dave, with nothing to keep, leaving answered %d %s", status, body)
	}
}

// Leaving fails with whichever of its statements fails, or with a file that
// does not read; the member stays, and no copy is left behind.
func TestServer_LeavingFailures(t *testing.T) {
	full := false
	o := meanwhile(func(int) error {
		if full {
			return errors.New("disk full")
		}
		return nil
	})
	o.config = quiet
	s := leaving(t, o)
	fileOf := func(name string) string {
		t.Helper()
		var f teammodel.TeamSkillFile
		if err := s.db.Joins("JOIN addon_teams_skills ON addon_teams_skills.id = addon_teams_skill_files.skill_id AND addon_teams_skills.name = ?", name).First(&f).Error; err != nil {
			t.Fatal(err)
		}
		return s.dir + "/addon-files/teams/" + f.StorageID
	}
	leave := s.leave(alice)
	for name, broken := range map[string]struct {
		of      string
		content []byte
	}{"a file that is gone": {of: "notes"}, "a copy that cannot be renamed": {of: "lint", content: []byte("no frontmatter")}} {
		path := fileOf(broken.of)
		kept, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if broken.content != nil {
			if err := os.WriteFile(path, broken.content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if status, body := leave(); status != http.StatusInternalServerError {
			t.Errorf("leaving with %s answered %d %s", name, status, body)
		}
		if err := os.WriteFile(path, kept, 0o600); err != nil {
			t.Fatal(err)
		}
		s.wantBlobs("after leaving with "+name, 5, 2)
	}
	full = true
	if status, body := leave(); status != http.StatusInternalServerError {
		t.Errorf("leaving with storage failing on the last copy answered %d %s", status, body)
	}
	full = false
	s.wantBlobs("after leaving with storage failing", 5, 2)
	s.failEach("leaving", false, func() (bool, string) {
		status, body := leave()
		if status/100 != 2 && status != http.StatusInternalServerError {
			t.Errorf("leaving refused for another reason: %d %s", status, body)
		}
		if status/100 == 2 {
			s.FailDB(nil)
			s.wantBlobs("once Alice left", 5, 5)
			for _, k := range []string{"fresh", "lint-backend", "notes"} {
				s.ok(alice, "DELETE", "/skills/"+k, "")
			}
		}
		return status/100 == 2, body
	})
}
