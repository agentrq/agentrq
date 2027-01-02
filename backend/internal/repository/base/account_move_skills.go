// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Give each side its own names before a merge puts their texts together.
func renameMovedSkills(tx *gorm.DB, m model.AccountMoveRequest, out model.MovedAccount, workspaces []model.Workspace) error {
	changed := map[int64]model.RenamedRow{}
	for _, row := range out.Renamed {
		if row.Table == "skills" {
			changed[row.ID] = row
		}
	}
	if len(changed) == 0 {
		return nil
	}
	var skills []model.Skill
	if err := tx.Where("user_id = ?", m.UserID).Find(&skills).Error; err != nil {
		return err
	}
	names := map[int64]renames{0: {skills: map[string]string{}}}
	for _, s := range skills {
		if row, ok := changed[s.ID]; ok {
			id := skillWorkspace(s)
			if names[id].skills == nil {
				names[id] = renames{skills: map[string]string{}}
			}
			names[id].skills[row.From] = row.To
		}
	}
	for id, r := range names {
		if id != 0 {
			for from, to := range names[0].skills {
				if r.skills[from] == "" {
					r.skills[from] = to
				}
			}
		}
	}
	in := func(id int64) renames {
		if r, ok := names[id]; ok {
			return r
		}
		return names[0]
	}
	var common []int64
	for _, id := range out.WorkspaceIDs {
		if r, ok := names[id]; ok {
			if err := r.inTasks(tx, []int64{id}); err != nil {
				return err
			}
		} else {
			common = append(common, id)
		}
	}
	if err := names[0].inTasks(tx, common); err != nil {
		return err
	}
	for i := range workspaces {
		w := &workspaces[i]
		if w.UserID != m.UserID {
			continue
		}
		r := in(w.ID)
		description, note := r.in(w.Description), r.in(w.SelfLearningLoopNote)
		if description != w.Description || note != w.SelfLearningLoopNote {
			w.Description, w.SelfLearningLoopNote = description, note
			if err := tx.Model(w).UpdateColumns(map[string]any{"description": description, "self_learning_loop_note": note}).Error; err != nil {
				return err
			}
		}
	}
	var memories []model.Memory
	if err := tx.Where("user_id = ? AND workspace_id IN ? AND content LIKE ?", m.UserID, out.WorkspaceIDs, "%/%").Find(&memories).Error; err != nil {
		return err
	}
	for _, v := range memories {
		if text := in(v.WorkspaceID).in(v.Content); text != v.Content {
			if err := tx.Model(&v).UpdateColumns(map[string]any{"content": text, "version": gorm.Expr("version + 1")}).Error; err != nil {
				return err
			}
		}
	}
	var presets []model.Preset
	if err := tx.Where("user_id = ? AND body LIKE ?", m.UserID, "%/%").Find(&presets).Error; err != nil {
		return err
	}
	for _, p := range presets {
		if text := in(p.WorkspaceID).in(p.Body); text != p.Body {
			if err := tx.Model(&p).UpdateColumn("body", text).Error; err != nil {
				return err
			}
		}
	}
	for _, s := range skills {
		r := in(skillWorkspace(s))
		if text := r.in(s.Description); text != s.Description {
			if err := tx.Model(&s).UpdateColumn("description", text).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func skillWorkspace(s model.Skill) int64 {
	if s.WorkspaceID != 0 {
		return s.WorkspaceID
	}
	return s.TeamWorkspaceID
}
