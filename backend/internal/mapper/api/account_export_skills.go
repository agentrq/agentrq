// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// exportSkillsView puts the skills of rs in out, with their files and where
// they are on.
func exportSkillsView(out *view.AccountExport, rs *entity.AccountExport) {
	out.Skills = make([]view.AccountExportSkill, len(rs.Skills))
	out.SkillFiles = make([]view.AccountExportSkillFile, len(rs.SkillFiles))
	out.SkillWorkspaces = make([]view.AccountExportSkillWorkspace, len(rs.SkillWorkspaces))
	for i, s := range rs.Skills {
		out.Skills[i] = view.AccountExportSkill{ID: exportID(s.ID), Name: s.Name, Disabled: s.Disabled, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
	}
	for i, f := range rs.SkillFiles {
		out.SkillFiles[i] = view.AccountExportSkillFile{SkillID: exportID(f.SkillID), Path: f.Path, Content: f.Content}
	}
	for i, w := range rs.SkillWorkspaces {
		out.SkillWorkspaces[i] = view.AccountExportSkillWorkspace{SkillID: exportID(w.SkillID), WorkspaceID: exportID(w.WorkspaceID)}
	}
}

// skillField is eventField for the skills.
func (f *importFile) skillField(key string, out *entity.AccountExport) (known bool, err error) {
	switch key {
	case "skills":
		out.HasSkills = true
		return true, f.array(func() error {
			var s view.AccountExportSkill
			err := f.value(&s)
			out.Skills = append(out.Skills, entity.AccountExportSkill{ID: importID(s.ID), Name: s.Name, Disabled: s.Disabled, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt})
			return err
		})
	case "skillFiles":
		return true, f.array(func() error {
			var s view.AccountExportSkillFile
			err := f.value(&s)
			out.SkillFiles = append(out.SkillFiles, entity.AccountExportSkillFile{SkillID: importID(s.SkillID), Path: s.Path, Content: s.Content})
			return err
		})
	case "skillWorkspaces":
		return true, f.array(func() error {
			var w view.AccountExportSkillWorkspace
			err := f.value(&w)
			out.SkillWorkspaces = append(out.SkillWorkspaces, entity.AccountExportSkillWorkspace{SkillID: importID(w.SkillID), WorkspaceID: importID(w.WorkspaceID)})
			return err
		})
	}
	return false, nil
}
