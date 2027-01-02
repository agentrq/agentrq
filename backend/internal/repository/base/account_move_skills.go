// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/column"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Give each side its own names before a merge puts their texts together.
func renameMovedSkills(tx *gorm.DB, from, to int64, out model.MovedAccount, workspaces []model.Workspace) error {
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
	return listMovedSkills(tx, to, skills, changed)
}

// listMovedSkills leaves the files of skills to the controller, as they are in
// storage. Those of a skill filed under a workspace are written anew at a start.
func listMovedSkills(tx *gorm.DB, to int64, skills []model.Skill, changed map[int64]model.RenamedRow) error {
	var moved []model.MovedSkill
	renamed := false
	for _, s := range skills {
		if skillWorkspace(s) == accountSkill {
			moved = append(moved, model.MovedSkill{SkillID: s.ID, UserID: to, Name: s.Name, FormerName: changed[s.ID].From})
			renamed = renamed || changed[s.ID].From != ""
		}
	}
	if !renamed {
		return nil
	}
	return tx.CreateInBatches(moved, 500).Error
}

// SkillNames gives a text the new names of skills, by what they were called.
func SkillNames(names map[string]string) func(text string) string {
	return renames{skills: names}.in
}

// ListMovedSkills are the skills with files still to be looked at, those of an
// account together.
func (r *repository) ListMovedSkills(ctx context.Context) ([]model.MovedSkill, error) {
	var moved []model.MovedSkill
	err := r.conn(ctx).Order("user_id, skill_id").Find(&moved).Error
	return moved, err
}

// NextMovedSkillFile is the first file of a moved skill that is not done;
// ErrNotFound with none.
func (r *repository) NextMovedSkillFile(ctx context.Context, skillID int64) (model.SkillFile, error) {
	db := r.conn(ctx)
	var f model.SkillFile
	done := db.Model(&model.MovedSkill{}).Select("done_file_id").Where("skill_id = ?", skillID)
	err := db.Where("skill_id = ? AND id > (?)", skillID, done).Order("id").Take(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SkillFile{}, ErrNotFound
	}
	return f, err
}

// SaveMovedSkillFile makes read, a file of a moved skill, now, and it is done:
// in one transaction, so none is done twice. What read kept in storage is then
// listed to be removed. With now as it was read, it is only done.
// ErrVersionConflict, changing nothing, when the file is no longer as it was
// read or another server was first.
func (r *repository) SaveMovedSkillFile(ctx context.Context, read, now model.SkillFile) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		// The skill first, as every write of a file of it holds it.
		var s model.Skill
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", read.SkillID).Limit(1).Find(&s).Error; err != nil {
			return err
		}
		if err := oneWritten(tx.Model(&model.MovedSkill{}).Where("skill_id = ? AND done_file_id < ?", read.SkillID, read.ID).UpdateColumn("done_file_id", read.ID)); err != nil {
			return err
		}
		same := tx.Model(&model.SkillFile{}).Where("id = ? AND version = ? AND storage_id = ?", read.ID, read.Version, read.StorageID)
		if now.StorageID == read.StorageID {
			var n int64
			err := same.Count(&n).Error
			if err == nil && n == 0 {
				err = ErrVersionConflict
			}
			return err
		}
		if err := oneWritten(same.Updates(map[string]any{"storage_id": now.StorageID, "size_bytes": now.SizeBytes, "sha256": now.SHA256, "version": read.Version + 1})); err != nil {
			return err
		}
		if err := recount(tx, &s); err != nil {
			return err
		}
		return keepFiles(tx, time.Now().UTC(), map[string][]string{model.FileStoreSkills: {read.StorageID}})
	})
}

func oneWritten(res *gorm.DB) error {
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrVersionConflict
	}
	return res.Error
}

// EndMovedSkills forgets skills of userID's, whose files are all done.
func (r *repository) EndMovedSkills(ctx context.Context, userID int64, skillIDs []int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		for some := range slices.Chunk(skillIDs, 500) {
			if err := tx.Where("user_id = ? AND skill_id IN ?", userID, some).Delete(&model.MovedSkill{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func skillWorkspace(s model.Skill) int64 {
	if s.WorkspaceID != 0 {
		return s.WorkspaceID
	}
	return s.TeamWorkspaceID
}
