// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

// The server moves the tables teams had before the Teams add-on to these
// names, whether Teams is linked or not, and a server that skips releases
// does it years later: Teams reads each of them under its name still.
func TestTheTablesTheServerRenames(t *testing.T) {
	ours := map[string]bool{}
	for _, m := range Models() {
		s, err := schema.Parse(m, &sync.Map{}, schema.NamingStrategy{})
		if err != nil {
			t.Fatal(err)
		}
		ours[s.Table] = true
	}
	for _, name := range []string{"teams", "members", "invitations", "workspace_shares", "skill_choices", "workspaces", "pano_doc_shares",
		"memory_exclusions", "management_activities", "workspace_git_syncs"} {
		if !ours["addon_teams_"+name] {
			t.Errorf("no model reads addon_teams_%s, which the server gives an old table", name)
		}
	}
}

// The server also makes the team skill tables, to move the skills it kept
// into them, and a test of its own holds them to these lines. Teams' may
// come to have more: a line that changes here must be one migrating adds to
// a table without it.
func TestTheTablesTheServerHandsOver(t *testing.T) {
	for want, m := range map[string]any{
		`table addon_teams_skills
column created_at time size=0 pk=false notnull=false default=""
column description varchar(1024) size=0 pk=false notnull=false default=""
column file_count int size=64 pk=false notnull=false default=""
column id int size=64 pk=true notnull=false default=""
column locally_modified bool size=0 pk=false notnull=false default=""
column name varchar(64) size=0 pk=false notnull=false default=""
column source_commit varchar(40) size=0 pk=false notnull=false default=""
column source_path varchar(255) size=0 pk=false notnull=false default=""
column source_ref varchar(255) size=0 pk=false notnull=false default=""
column source_repo varchar(255) size=0 pk=false notnull=false default=""
column source_type varchar(16) size=0 pk=false notnull=false default=""
column team_workspace_id int size=64 pk=false notnull=true default=""
column total_bytes int size=64 pk=false notnull=false default=""
column updated_at time size=0 pk=false notnull=false default=""
index idx_addon_teams_skills_team_workspace_id  team_workspace_id@10
index uk_addon_teams_skills_team_workspace_id_name UNIQUE team_workspace_id@1,name@2`: TeamSkill{},
		`table addon_teams_skill_files
column created_at time size=0 pk=false notnull=false default=""
column id int size=64 pk=true notnull=false default=""
column path varchar(255) size=0 pk=false notnull=false default=""
column sha256 varchar(64) size=0 pk=false notnull=false default=""
column size_bytes int size=64 pk=false notnull=false default=""
column skill_id int size=64 pk=false notnull=false default=""
column storage_id varchar(64) size=0 pk=false notnull=false default=""
column updated_at time size=0 pk=false notnull=false default=""
column version int size=64 pk=false notnull=true default="1"
index idx_addon_teams_skill_files_skill_id  skill_id@10
index uk_addon_teams_skill_files_skill_id_path UNIQUE skill_id@1,path@2`: TeamSkillFile{},
	} {
		if got := tableShape(t, m); got != want {
			t.Errorf("%T is\n%s\nwant\n%s", m, got, want)
		}
	}
}

func tableShape(t *testing.T, m any) string {
	t.Helper()
	s, err := schema.Parse(m, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"table " + s.Table}
	for _, f := range s.Fields {
		if f.DBName == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("column %s %s size=%d pk=%v notnull=%v default=%q", f.DBName, f.DataType, f.Size, f.PrimaryKey, f.NotNull, f.DefaultValue))
	}
	for _, idx := range s.ParseIndexes() {
		var cols []string
		for _, f := range idx.Fields {
			cols = append(cols, fmt.Sprintf("%s@%d", f.DBName, f.Priority))
		}
		lines = append(lines, fmt.Sprintf("index %s %s %s", idx.Name, idx.Class, strings.Join(cols, ",")))
	}
	sort.Strings(lines[1:])
	return strings.Join(lines, "\n")
}
