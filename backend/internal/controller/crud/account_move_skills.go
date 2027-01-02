// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

// followSkillFiles has the files of skills that came with a moved account name
// each other as they are called now. Any server may go on with it, and two at
// once do no harm. What fails is tried again at the next round.
func (c *controller) followSkillFiles(ctx context.Context) {
	defer recovery.Log("accounts: the skill files of a moved account")
	rows, err := c.repository.ListMovedSkills(ctx)
	if err != nil && ctx.Err() == nil {
		zlog.Warn().Err(err).Msg("Could not read the skills that moved")
	}
	for moved := mapper.FromMovedSkillModelsToMovedSkillEntities(rows); len(moved) > 0; {
		of := moved
		if n := slices.IndexFunc(moved, func(s entity.MovedSkill) bool { return s.UserID != moved[0].UserID }); n > 0 {
			of = moved[:n]
		}
		moved = moved[len(of):]
		err := c.renameInSkills(ctx, of)
		if errors.Is(err, base.ErrMoveLost) {
			return
		}
		if err != nil && ctx.Err() == nil {
			zlog.Warn().Err(err).Str("user_id", monoflake.ID(of[0].UserID).String()).Msg("Could not rename the skills in every file of a moved account; tried again")
		}
	}
}

// renameInSkills does the files of one account's moved skills. One skill that
// fails does not keep the others from theirs. ErrMoveLost is a server that
// stops.
func (c *controller) renameInSkills(ctx context.Context, moved []entity.MovedSkill) error {
	names, ids := map[string]string{}, make([]int64, len(moved))
	for i, s := range moved {
		ids[i] = s.SkillID
		if s.FormerName != "" {
			names[s.FormerName] = s.Name
		}
	}
	in := base.SkillNames(names)
	var failed error
	for _, s := range moved {
		for more := true; more; {
			var err error
			if more, err = c.renameInNextFile(ctx, s, in); errors.Is(err, base.ErrMoveLost) {
				return err
			}
			failed = cmp.Or(failed, err)
		}
	}
	if failed != nil {
		return failed
	}
	end, ok := writepass.Begin(ctx)
	if !ok {
		return base.ErrMoveLost
	}
	defer end()
	// Before the rows go, or a restart in between would lose the push.
	c.GitSyncChanged(ctx, moved[0].UserID)
	return c.repository.EndMovedSkills(ctx, moved[0].UserID, ids)
}

// renameInNextFile does the next file of s, in a round of its own, and says
// whether to go on with the one after it. A file that somebody saved meanwhile
// is still the next one, and read again.
func (c *controller) renameInNextFile(ctx context.Context, s entity.MovedSkill, in func(string) string) (bool, error) {
	end, ok := writepass.Begin(ctx)
	if !ok {
		return false, base.ErrMoveLost
	}
	defer end()
	row, err := c.repository.NextMovedSkillFile(ctx, s.SkillID)
	if err != nil {
		if errors.Is(err, base.ErrNotFound) {
			err = nil
		}
		return false, err
	}
	read := mapper.FromSkillFileModelToMovedSkillFileEntity(row)
	now, left := c.renamedSkillFile(s, read, in)
	if left != nil {
		now = read
	}
	err = c.repository.SaveMovedSkillFile(ctx, row, mapper.FromMovedSkillFileEntityToSkillFileModel(now))
	switch {
	case errors.Is(err, base.ErrVersionConflict):
		if now.StorageID != read.StorageID {
			c.dropUnused(ctx, read, now)
		}
		return true, nil
	case err != nil:
		// It may have been saved all the same, so nothing is deleted: the next
		// try writes the same blob.
		return false, err
	case left != nil:
		zlog.Warn().Err(left).Str("user_id", monoflake.ID(s.UserID).String()).Str("skill_id", monoflake.ID(s.SkillID).String()).Str("file_id", monoflake.ID(read.ID).String()).
			Msg("A skill file of a moved account is left as it is, and may name skills as they were called before")
	case now.StorageID != read.StorageID:
		auditedFor(ctx, audit.AccountSkillFileSave, s.UserID).Str("skill_id", monoflake.ID(s.SkillID).String()).Str("skill_name", s.Name).
			Str("path", read.Path).Bool("created", false).Msg("skill file names moved skills anew")
		c.removeReplaced(ctx, read.StorageID)
	}
	return true, nil
}

// renamedSkillFile is read with the new names, its content in a new blob, or
// read itself when nothing in it changes.
func (c *controller) renamedSkillFile(s entity.MovedSkill, read entity.MovedSkillFile, in func(string) string) (entity.MovedSkillFile, error) {
	raw, err := c.skillStorage.LoadRaw(read.StorageID)
	if err != nil {
		return read, err
	}
	text := []byte(in(string(raw)))
	if read.Path == skill.FileName && s.FormerName != "" {
		if text, err = skill.WithName(text, s.Name); err != nil {
			return read, err
		}
	}
	if string(text) == string(raw) {
		return read, nil
	}
	if read.Path == skill.FileName {
		_, err = skill.ParseSkillFile(text, s.Name)
	} else {
		err = skill.CheckContent(read.Path, text)
	}
	if err != nil {
		return read, err
	}
	now := read
	now.StorageID, now.SizeBytes = renamedStorageID(s, read.StorageID), len(text)
	now.SHA256, err = c.saveSkillBlob(now.StorageID, text)
	return now, err
}

// renamedStorageID is the blob that takes the place of former: the same at each
// try, so one that was cut short leaves none behind.
func renamedStorageID(s entity.MovedSkill, former string) string {
	sum := sha256.Sum256([]byte(former))
	return skillKey(s.UserID, s.SkillID, int64(binary.BigEndian.Uint64(sum[:8])>>1))
}

// dropUnused deletes the blob of now, which was not saved, unless another
// server saved the same one or still may.
func (c *controller) dropUnused(ctx context.Context, read, now entity.MovedSkillFile) {
	f, err := c.repository.GetSkillFile(ctx, read.SkillID, read.Path)
	if errors.Is(err, base.ErrNotFound) || err == nil && f.StorageID != now.StorageID && f.StorageID != read.StorageID {
		c.purge([]string{now.StorageID})
	}
}
