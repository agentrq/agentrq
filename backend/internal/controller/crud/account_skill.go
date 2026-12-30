// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// AccountSkillStore reads and writes accounts' own skills' files for a
// change that creates or deletes the skills in its own transaction, as
// keeping team skills on leaving does, and an add-on through
// Host.AccountSkills.
type AccountSkillStore interface {
	// AccountSkillFiles is uid's own skill of that name, with its files
	// and their contents in the same order; base.ErrNotFound when the
	// account has none.
	AccountSkillFiles(ctx context.Context, uid int64, name string) (model.Skill, []model.SkillFile, [][]byte, error)
	// WriteAccountSkill writes the files of s, a new skill of an account,
	// and answers s with its count and size, its file rows, and their
	// blobs, to purge if s is never created. On a failure it purges what
	// it wrote.
	WriteAccountSkill(ctx context.Context, s model.Skill, files []SkillContent) (model.Skill, []model.SkillFile, []string, error)
}

// SkillContent is a file of a skill and its content.
type SkillContent struct {
	Path    string
	Content []byte
}

func (c *controller) AccountSkillFiles(ctx context.Context, uid int64, name string) (model.Skill, []model.SkillFile, [][]byte, error) {
	s, err := c.repository.GetSkill(ctx, uid, name)
	if err != nil {
		return model.Skill{}, nil, nil, err
	}
	files, err := c.repository.ListSkillFiles(ctx, s.ID)
	if err != nil {
		return model.Skill{}, nil, nil, err
	}
	contents := make([][]byte, len(files))
	for i, f := range files {
		if contents[i], err = c.skillStorage.LoadRaw(f.StorageID); err != nil {
			return model.Skill{}, nil, nil, &SkillFileReadError{Path: f.Path, Err: err}
		}
	}
	return s, files, contents, nil
}

func (c *controller) WriteAccountSkill(ctx context.Context, s model.Skill, files []SkillContent) (model.Skill, []model.SkillFile, []string, error) {
	now := s.UpdatedAt
	if now.IsZero() {
		now = time.Now()
	}
	s.FileCount, s.TotalBytes = len(files), 0
	rows := make([]model.SkillFile, 0, len(files))
	written := make([]string, 0, len(files))
	for _, f := range files {
		row := model.SkillFile{ID: c.idgen.NextID(), CreatedAt: now, UpdatedAt: now, SkillID: s.ID, Path: f.Path, Version: 1}
		err := ctx.Err()
		if err == nil {
			err = c.storeSkillBlob(s, &row, f.Content)
		}
		if err != nil {
			c.purge(written)
			return model.Skill{}, nil, nil, err
		}
		written = append(written, row.StorageID)
		s.TotalBytes += row.SizeBytes
		rows = append(rows, row)
	}
	return s, rows, written, nil
}

// SkillFileReadError is a skill file whose content could not be read.
type SkillFileReadError struct {
	Path string
	Err  error
}

func (e *SkillFileReadError) Error() string { return fmt.Sprintf("read %s: %v", e.Path, e.Err) }
func (e *SkillFileReadError) Unwrap() error { return e.Err }
