// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromSkillModelToAccountExport is a skill as an export has it.
func FromSkillModelToAccountExport(s model.Skill) entity.AccountExportSkill {
	return entity.AccountExportSkill{ID: s.ID, Name: s.Name, Disabled: s.Disabled, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
}

// FromImportedSkillToModel is a skill coming into the account uid.
func FromImportedSkillToModel(uid int64, s entity.AccountImportSkill) model.Skill {
	return model.Skill{
		ID: s.ID, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, UserID: uid, Name: s.Name, Description: s.Description,
		SourceType: s.SourceType, FileCount: len(s.Files), TotalBytes: s.TotalBytes, Disabled: s.Disabled,
	}
}

// FromSkillFileModelsToImported are a skill's files, stored.
func FromSkillFileModelsToImported(files []model.SkillFile) []entity.AccountImportSkillFile {
	out := make([]entity.AccountImportSkillFile, len(files))
	for i, f := range files {
		out[i] = entity.AccountImportSkillFile{ID: f.ID, Path: f.Path, SizeBytes: f.SizeBytes, SHA256: f.SHA256, StorageID: f.StorageID}
	}
	return out
}

// addImportedSkills puts the rows of p's skills in rows.
func addImportedSkills(rows *model.AccountImportRows, p entity.AccountImportPlan) {
	for _, s := range p.Skills {
		rows.Skills = append(rows.Skills, FromImportedSkillToModel(p.UserID, s))
	}
	rows.SkillFiles = func(yield func(model.SkillFile) bool) {
		for _, s := range p.Skills {
			for _, f := range s.Files {
				if !yield(model.SkillFile{
					ID: f.ID, CreatedAt: s.UpdatedAt, UpdatedAt: s.UpdatedAt, SkillID: s.ID, Path: f.Path,
					SizeBytes: f.SizeBytes, SHA256: f.SHA256, StorageID: f.StorageID, Version: 1,
				}) {
					return
				}
			}
		}
	}
	rows.WorkspaceSkills = each(p.SkillWorkspaces, func(w entity.AccountImportSkillWorkspace) model.WorkspaceSkill {
		return model.WorkspaceSkill{ID: w.ID, CreatedAt: p.Now, UserID: p.UserID, SkillID: w.SkillID, WorkspaceID: w.WorkspaceID}
	})
}
