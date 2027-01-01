// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// accountSkill is the workspace_id every skill of an account carries; a
// non-zero one is a legacy skill the backfill has yet to move.
const accountSkill = 0

// SkillFilter narrows a skill search.
type SkillFilter struct {
	// InWorkspace keeps only the skills turned on in that workspace; 0 keeps
	// every skill of the account.
	InWorkspace int64
	// EnabledOnly leaves out the skills turned off for the whole account.
	EnabledOnly bool
}

// GetSkillByID is a skill by id, whoever owns it, for ConvertSkillLinks.
func (r *repository) GetSkillByID(ctx context.Context, id int64) (model.Skill, error) {
	var s model.Skill
	err := r.conn(ctx).Where("id = ? AND workspace_id = ?", id, accountSkill).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Skill{}, ErrNotFound
	}
	return s, err
}

// teamShareTables are the Teams add-on's tables readableSkills joins, by
// name: the server reads them without Teams, which may not be linked.
var teamShareTables = []string{"addon_teams_workspace_shares", "addon_teams_members"}

// readableSkills selects the skills userID could read through a team when a
// link to a teammate's skill still could: their owner's own, not turned off,
// on in an unarchived workspace of that owner shared with a team userID is
// in and not holding its skills back. The team tables must exist.
func readableSkills(db *gorm.DB, userID int64) *gorm.DB {
	return db.Model(&model.WorkspaceSkill{}).Select("workspace_skills.skill_id").
		Joins("JOIN skills AS src ON src.id = workspace_skills.skill_id AND src.linked_skill_id = 0 AND (src.disabled IS NULL OR src.disabled = ?)", false).
		Joins("JOIN workspaces AS owned ON owned.id = workspace_skills.workspace_id AND owned.user_id = src.user_id AND owned.archived_at IS NULL").
		Joins("JOIN addon_teams_workspace_shares AS share ON share.workspace_id = owned.id AND share.hide_skills = ?", false).
		Joins("JOIN addon_teams_members AS member ON member.team_id = share.team_id AND member.user_id = ?", userID)
}

// CanReadLinkedSkill reports whether a link of userID's to skillID still
// reads it, for ConvertSkillLinks: one that does not reads nothing. On a
// server without the team tables, which never had Teams, no workspace is
// shared with a team, so no link reads anything.
func (r *repository) CanReadLinkedSkill(ctx context.Context, userID, skillID int64) (bool, error) {
	db := r.conn(ctx)
	for _, table := range teamShareTables {
		if !db.Migrator().HasTable(table) {
			return false, nil
		}
	}
	var n int64
	err := readableSkills(db, userID).Where("workspace_skills.skill_id = ?", skillID).Count(&n).Error
	return n > 0, err
}

// ListSkillLinks is every link to a teammate's skill left from before team
// workspaces owned skills, for ConvertSkillLinks.
func (r *repository) ListSkillLinks(ctx context.Context) ([]model.Skill, error) {
	var links []model.Skill
	err := r.conn(ctx).Where("linked_skill_id <> ?", 0).Order("id ASC").Find(&links).Error
	return links, err
}

// ConvertSkillLink makes link, still a link to linkedTo, a skill of its own
// with files, which the caller has written; false when it is no longer that
// link.
func (r *repository) ConvertSkillLink(ctx context.Context, link model.Skill, linkedTo int64, files []model.SkillFile) (bool, error) {
	converted := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Skill{}).Where("id = ? AND linked_skill_id = ?", link.ID, linkedTo).Updates(map[string]any{
			"linked_skill_id": 0, "description": link.Description, "source_type": link.SourceType,
			"source_repo": link.SourceRepo, "source_ref": link.SourceRef, "source_commit": link.SourceCommit, "source_path": link.SourcePath,
			"locally_modified": link.LocallyModified, "file_count": link.FileCount, "total_bytes": link.TotalBytes, "updated_at": link.UpdatedAt,
		})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		if len(files) > 0 {
			if err := tx.Create(&files).Error; err != nil {
				return err
			}
		}
		converted = true
		return nil
	})
	return converted, err
}

// DeleteSkillLink deletes link, still a link to linkedTo, which reads
// nothing any more; false when it is no longer that link.
func (r *repository) DeleteSkillLink(ctx context.Context, link, linkedTo int64) (bool, error) {
	deleted := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND linked_skill_id = ?", link, linkedTo).Delete(&model.Skill{})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		if err := tx.Where("skill_id = ?", link).Delete(&model.WorkspaceSkill{}).Error; err != nil {
			return err
		}
		deleted = true
		return nil
	})
	return deleted, err
}

func (r *repository) GetSkill(ctx context.Context, userID int64, name string) (model.Skill, error) {
	var s model.Skill
	err := r.conn(ctx).
		Where("user_id = ? AND workspace_id = ? AND name = ?", userID, accountSkill, name).
		First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Skill{}, ErrNotFound
	}
	return s, err
}

// SearchSkills returns an account's skills whose name or description contains
// q, ignoring case, by name; and how many match in all. A limit of 0 returns
// every match.
func (r *repository) SearchSkills(ctx context.Context, userID int64, q string, filter SkillFilter, limit, offset int) ([]model.Skill, int64, error) {
	query := r.conn(ctx).Model(&model.Skill{}).
		Where("user_id = ? AND workspace_id = ?", userID, accountSkill)
	if filter.InWorkspace != 0 {
		on := r.conn(ctx).Model(&model.WorkspaceSkill{}).Select("skill_id").
			Where("user_id = ? AND workspace_id = ?", userID, filter.InWorkspace)
		query = query.Where("id IN (?)", on)
	}
	if q != "" {
		// LIKE's own wildcards in q are matched literally.
		pattern := "%" + likeEscaper.Replace(strings.ToLower(q)) + "%"
		query = query.Where(`(LOWER(name) LIKE ? ESCAPE '\' OR LOWER(description) LIKE ? ESCAPE '\')`, pattern, pattern)
	}
	if filter.EnabledOnly {
		// A skill from before the switch has NULL here, and is on. A link not
		// yet converted by ConvertSkillLinks has no files of its own.
		query = query.Where("(disabled = ? OR disabled IS NULL)", false).Where("linked_skill_id = ?", 0)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := query.Order("name asc").Offset(offset)
	if limit > 0 {
		page = page.Limit(limit)
	}
	var skills []model.Skill
	if err := page.Find(&skills).Error; err != nil {
		return nil, 0, err
	}
	return skills, total, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// ReplaceSkill writes a skill and exactly the given files, a new skill with
// create and otherwise over the one that is still there, turns it on in the
// workspaces on names, and returns it as stored. It returns the storage ids of
// the files it dropped, for the caller to purge after the commit.
func (r *repository) ReplaceSkill(ctx context.Context, s model.Skill, create bool, files []model.SkillFile, on []model.WorkspaceSkill) (model.Skill, []string, error) {
	var dropped []string
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		dropped, err = replaceSkill(tx, &s, create, files, on)
		return err
	})
	if err != nil {
		return model.Skill{}, nil, err
	}
	return s, dropped, nil
}

// saveSkill writes the skill's row: a new one with create, which the
// ObjectCreated hooks then hear of, and otherwise the named fields over the
// row that is still there, or ErrNotFound. It leaves s as stored.
func saveSkill(tx *gorm.DB, s *model.Skill, create bool, columns []string) error {
	if create {
		if err := tx.Create(s).Error; err != nil {
			return err
		}
		return objectCreated(tx, addon.ObjectSkill, s.ID, s.UserID)
	}
	stored, err := updateRowIn(tx, *s, owned(s.ID, s.UserID), skillColumns, columns)
	if err != nil {
		return err
	}
	*s = stored
	return nil
}

// replaceSkill is ReplaceSkill inside tx.
func replaceSkill(tx *gorm.DB, s *model.Skill, create bool, files []model.SkillFile, on []model.WorkspaceSkill) ([]string, error) {
	var dropped []string
	// The content and where it came from: the switch that turns it off is
	// not the writer's. With files of its own it is a link to no other.
	s.LinkedSkillID = 0
	content := []string{"LinkedSkillID", "Description", "SourceType", "SourceRepo", "SourceRef", "SourceCommit", "SourcePath", "LocallyModified"}
	if err := saveSkill(tx, s, create, content); err != nil {
		return nil, err
	}
	if err := tx.Model(&model.SkillFile{}).Where("skill_id = ?", s.ID).Pluck("storage_id", &dropped).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("skill_id = ?", s.ID).Delete(&model.SkillFile{}).Error; err != nil {
		return nil, err
	}
	for i := range files {
		files[i].SkillID = s.ID
	}
	if len(files) > 0 {
		if err := tx.Create(&files).Error; err != nil {
			return nil, err
		}
	}
	if err := turnOn(tx, s.ID, on); err != nil {
		return nil, err
	}
	return dropped, recount(tx, s)
}

// UpsertSkillFile writes one file of a skill, a new skill with create and
// otherwise the named fields over the one that is still there, turns it on in the workspaces on names, and returns the
// skill, the file as stored and the storage id of the content it replaced
// ("" for a new file). Each write moves the file to its next version. With
// expect, the write is made only on that version, 0 being no file yet:
// another is ErrVersionConflict, as is a write that loses a race.
func (r *repository) UpsertSkillFile(ctx context.Context, s model.Skill, create bool, f model.SkillFile, on []model.WorkspaceSkill, expect *int64, columns ...string) (model.Skill, model.SkillFile, string, error) {
	var replaced string
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		replaced, err = upsertSkillFile(tx, &s, create, &f, on, expect, columns)
		return err
	})
	if err != nil {
		return model.Skill{}, model.SkillFile{}, "", err
	}
	return s, f, replaced, nil
}

// upsertSkillFile is UpsertSkillFile inside tx: it returns the storage id
// of the content f replaced.
func upsertSkillFile(tx *gorm.DB, s *model.Skill, create bool, f *model.SkillFile, on []model.WorkspaceSkill, expect *int64, columns []string) (string, error) {
	var replaced string
	if err := saveSkill(tx, s, create, columns); err != nil {
		return "", err
	}
	var old model.SkillFile
	err := tx.Where("skill_id = ? AND path = ?", s.ID, f.Path).First(&old).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		if expect != nil && *expect != 0 {
			return "", ErrVersionConflict
		}
		f.SkillID, f.Version = s.ID, 1
		if err := tx.Create(f).Error; err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	default:
		if expect != nil && *expect != old.Version {
			return "", ErrVersionConflict
		}
		replaced = old.StorageID
		f.ID, f.CreatedAt, f.SkillID, f.Version = old.ID, old.CreatedAt, s.ID, old.Version+1
		res := tx.Model(&model.SkillFile{}).Where("id = ? AND version = ?", old.ID, old.Version).Updates(map[string]any{
			"updated_at": f.UpdatedAt,
			"size_bytes": f.SizeBytes,
			"sha256":     f.SHA256,
			"storage_id": f.StorageID,
			"version":    f.Version,
		})
		if res.Error != nil {
			return "", res.Error
		}
		if res.RowsAffected == 0 {
			return "", ErrVersionConflict
		}
	}
	if err := turnOn(tx, s.ID, on); err != nil {
		return "", err
	}
	return replaced, recount(tx, s)
}

// turnOn turns a skill on in each workspace of on; one where it is on
// already is left as it is.
func turnOn(tx *gorm.DB, skillID int64, on []model.WorkspaceSkill) error {
	if len(on) == 0 {
		return nil
	}
	for i := range on {
		on[i].SkillID = skillID
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&on).Error
}

// DeleteSkillFile removes one file and returns the storage id of its content.
func (r *repository) DeleteSkillFile(ctx context.Context, s model.Skill, path string, columns ...string) (model.Skill, string, error) {
	var storageID string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		storageID, err = deleteSkillFile(tx, &s, path, columns)
		return err
	})
	if err != nil {
		return model.Skill{}, "", err
	}
	return s, storageID, nil
}

// deleteSkillFile is DeleteSkillFile inside tx.
func deleteSkillFile(tx *gorm.DB, s *model.Skill, path string, columns []string) (string, error) {
	var f model.SkillFile
	err := tx.Where("skill_id = ? AND path = ?", s.ID, path).First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if err := tx.Delete(&f).Error; err != nil {
		return "", err
	}
	if err := saveSkill(tx, s, false, columns); err != nil {
		return "", err
	}
	return f.StorageID, recount(tx, s)
}

// DeleteSkill removes a skill, its files and every workspace it is on in, and
// returns the storage ids of the files' content.
func (r *repository) DeleteSkill(ctx context.Context, skillID int64) ([]string, error) {
	var storageIDs []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		storageIDs, err = deleteSkill(tx, skillID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return storageIDs, nil
}

// deleteSkill is DeleteSkill inside tx.
func deleteSkill(tx *gorm.DB, skillID int64) ([]string, error) {
	var storageIDs []string
	if err := tx.Model(&model.SkillFile{}).Where("skill_id = ?", skillID).Pluck("storage_id", &storageIDs).Error; err != nil {
		return nil, err
	}
	for _, m := range []any{&model.SkillFile{}, &model.WorkspaceSkill{}} {
		if err := tx.Where("skill_id = ?", skillID).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	res := tx.Where("id = ?", skillID).Delete(&model.Skill{})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return storageIDs, nil
}

// SetSkillDisabled turns a skill off for agents in every workspace, or back
// on. It leaves updated_at alone: the skill's content did not change.
func (r *repository) SetSkillDisabled(ctx context.Context, skillID int64, disabled bool) error {
	res := r.conn(ctx).Model(&model.Skill{}).Where("id = ?", skillID).UpdateColumn("disabled", disabled)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repository) GetSkillFile(ctx context.Context, skillID int64, path string) (model.SkillFile, error) {
	var f model.SkillFile
	err := r.conn(ctx).Where("skill_id = ? AND path = ?", skillID, path).First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SkillFile{}, ErrNotFound
	}
	return f, err
}

// ListSkillFiles returns a skill's files, by path.
func (r *repository) ListSkillFiles(ctx context.Context, skillID int64) ([]model.SkillFile, error) {
	var files []model.SkillFile
	err := r.conn(ctx).Where("skill_id = ?", skillID).Order("path asc").Find(&files).Error
	return files, err
}

// ListSkillWorkspaces returns the workspaces each of the skills is on in, in
// the order they were turned on. A skill on in none is not in the map.
func (r *repository) ListSkillWorkspaces(ctx context.Context, skillIDs []int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	if len(skillIDs) == 0 {
		return out, nil
	}
	var rows []model.WorkspaceSkill
	if err := r.conn(ctx).Where("skill_id IN ?", skillIDs).Order("created_at asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.SkillID] = append(out[row.SkillID], row.WorkspaceID)
	}
	return out, nil
}

// TurnSkillOn turns a skill on in a workspace. Turning it on again is not an
// error: the state the caller asked for already holds.
func (r *repository) TurnSkillOn(ctx context.Context, on model.WorkspaceSkill) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&on).Error
}

// TurnSkillOff turns a skill off in a workspace, and says whether it was on.
func (r *repository) TurnSkillOff(ctx context.Context, skillID, workspaceID int64) (bool, error) {
	res := r.conn(ctx).
		Where("skill_id = ? AND workspace_id = ?", skillID, workspaceID).
		Delete(&model.WorkspaceSkill{})
	return res.RowsAffected > 0, res.Error
}

// ListLegacySkills returns every skill still filed under a workspace, from
// before skills belonged to the account, oldest first.
func (r *repository) ListLegacySkills(ctx context.Context) ([]model.Skill, error) {
	var skills []model.Skill
	err := r.conn(ctx).Where("workspace_id <> ?", accountSkill).Order("created_at asc, id asc").Find(&skills).Error
	return skills, err
}

// ListLegacySkillShares returns the workspaces a legacy skill was shared into.
func (r *repository) ListLegacySkillShares(ctx context.Context, skillID int64) ([]int64, error) {
	var targets []int64
	err := r.conn(ctx).Model(&model.SkillShare{}).Where("skill_id = ?", skillID).
		Order("created_at asc, id asc").Pluck("target_workspace_id", &targets).Error
	return targets, err
}

// MoveLegacySkill makes a legacy skill the account's: s as it is to be saved,
// with its files' new storage ids, turned on in the workspaces of on, and its
// shares gone. It reports false, changing nothing, when the skill is no
// longer filed under fromWorkspaceID, because another instance moved it first.
func (r *repository) MoveLegacySkill(ctx context.Context, fromWorkspaceID int64, s model.Skill, files []model.SkillFile, on []model.WorkspaceSkill) (bool, error) {
	moved := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Skill{}).Where("id = ? AND workspace_id = ?", s.ID, fromWorkspaceID).
			Updates(map[string]any{"workspace_id": accountSkill, "name": s.Name, "description": s.Description})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		for _, f := range files {
			if err := tx.Model(&model.SkillFile{}).Where("id = ?", f.ID).
				Updates(map[string]any{"storage_id": f.StorageID, "size_bytes": f.SizeBytes, "sha256": f.SHA256}).Error; err != nil {
				return err
			}
		}
		if err := turnOn(tx, s.ID, on); err != nil {
			return err
		}
		if err := tx.Where("skill_id = ?", s.ID).Delete(&model.SkillShare{}).Error; err != nil {
			return err
		}
		if err := recount(tx, &s); err != nil {
			return err
		}
		moved = true
		return nil
	})
	return moved, err
}

// MergeLegacySkill folds a legacy skill into the account skill into, which
// has the same files: into is turned on in the workspaces of on, and from is
// deleted with its files and shares. It returns the storage ids of from's
// files, for the caller to purge after the commit.
func (r *repository) MergeLegacySkill(ctx context.Context, from model.Skill, into int64, on []model.WorkspaceSkill) ([]string, error) {
	var storageIDs []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.SkillFile{}).Where("skill_id = ?", from.ID).Pluck("storage_id", &storageIDs).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND workspace_id = ?", from.ID, from.WorkspaceID).Delete(&model.Skill{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// Another instance got here first.
			storageIDs = nil
			return nil
		}
		if err := tx.Where("skill_id = ?", from.ID).Delete(&model.SkillFile{}).Error; err != nil {
			return err
		}
		if err := tx.Where("skill_id = ?", from.ID).Delete(&model.SkillShare{}).Error; err != nil {
			return err
		}
		return turnOn(tx, into, on)
	})
	if err != nil {
		return nil, err
	}
	return storageIDs, nil
}

// recount keeps a skill's file count and size in step with its files, and
// the links to it in step with it.
func recount(tx *gorm.DB, s *model.Skill) error {
	var agg struct {
		N     int
		Bytes int
	}
	if err := tx.Model(&model.SkillFile{}).
		Select("COUNT(*) AS n, COALESCE(SUM(size_bytes), 0) AS bytes").
		Where("skill_id = ?", s.ID).
		Scan(&agg).Error; err != nil {
		return err
	}
	s.FileCount, s.TotalBytes = agg.N, agg.Bytes
	if err := tx.Model(&model.Skill{}).Where("id = ?", s.ID).
		Updates(map[string]any{"file_count": agg.N, "total_bytes": agg.Bytes}).Error; err != nil {
		return err
	}
	// A link shows what it links to, so a search finds it by the same words.
	return tx.Model(&model.Skill{}).Where("linked_skill_id = ?", s.ID).
		Updates(map[string]any{"description": s.Description, "file_count": agg.N, "total_bytes": agg.Bytes, "updated_at": s.UpdatedAt}).Error
}
