// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"maps"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/column"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Give each side its own names before a merge puts their texts together.
func renameMovedSkills(tx *gorm.DB, from int64, out model.MovedAccount, workspaces []model.Workspace) error {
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
	if err := tx.Where("user_id = ?", from).Find(&skills).Error; err != nil {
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
			local := maps.Clone(names[0].skills)
			maps.Copy(local, r.skills)
			names[id] = renames{skills: local}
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
		if w.UserID != from {
			continue
		}
		r := in(w.ID)
		description, note := r.in(w.Description), w.SelfLearningLoopNote
		if w.ForkOfID == 0 {
			note = r.in(note)
		}
		set := map[string]any{}
		if description != w.Description {
			w.Description = description
			set["description"] = description
		}
		if note != w.SelfLearningLoopNote {
			w.SelfLearningLoopNote = note
			set["self_learning_loop_note"] = note
		}
		if len(set) > 0 {
			if err := tx.Model(w).UpdateColumns(set).Error; err != nil {
				return err
			}
		}
	}
	var memories []model.Memory
	if err := tx.Where("user_id = ? AND workspace_id IN ? AND content LIKE ?", from, out.WorkspaceIDs, "%/%").Find(&memories).Error; err != nil {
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
	if err := tx.Where("user_id = ? AND body LIKE ?", from, "%/%").Find(&presets).Error; err != nil {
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
			if err := tx.Model(&s).UpdateColumn("description", column.Fit(text, 1024)).Error; err != nil {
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
