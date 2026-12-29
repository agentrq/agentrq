// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// skillsAtOnce is how many skills an export reads, or an import stores, at a
// time: their files may be in a bucket, each a request, and are in memory.
const skillsAtOnce = 4

// eachAtOnce runs f for 0 to n-1, skillsAtOnce at a time, and starts no more
// once one failed, whose error it is.
func eachAtOnce(n int, f func(i int) error) error {
	var wg sync.WaitGroup
	var failed atomic.Bool
	errs := make([]error, n)
	room := make(chan struct{}, skillsAtOnce)
	for i := range n {
		room <- struct{}{}
		if failed.Load() {
			break
		}
		wg.Go(func() {
			defer func() {
				if errs[i] != nil {
					failed.Store(true)
				}
				<-room
			}()
			defer recovery.Into(&errs[i], "an account's skills")
			errs[i] = f(i)
		})
	}
	wg.Wait()
	if i := slices.IndexFunc(errs, func(err error) bool { return err != nil }); i >= 0 {
		return errs[i]
	}
	return nil
}

// exportSkills adds the account's own skills, with their files as text and
// the workspaces each is on in. One with a file that is gone from the storage
// is left out, and Notes says so: it would refuse every export otherwise.
func (c *controller) exportSkills(ctx context.Context, uid int64, out *entity.AccountExport) error {
	out.HasSkills = true
	skills, _, err := c.repository.SearchSkills(ctx, uid, "", base.SkillFilter{}, 0, 0)
	if err != nil {
		return err
	}
	files := make([][]entity.AccountExportSkillFile, len(skills))
	err = eachAtOnce(len(skills), func(i int) (err error) {
		files[i], err = c.exportSkillFiles(ctx, uid, skills[i].Name)
		if storage.NoFile(err) {
			// Saved again meanwhile, its old file is gone, and the new is there.
			files[i], err = c.exportSkillFiles(ctx, uid, skills[i].Name)
		}
		if storage.NoFile(err) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	ids := make([]int64, len(skills))
	for i, s := range skills {
		ids[i] = s.ID
	}
	on, err := c.repository.ListSkillWorkspaces(ctx, ids)
	if err != nil {
		return err
	}
	for i, s := range skills {
		if len(files[i]) == 0 {
			out.Notes = append(out.Notes, fmt.Sprintf("The skill %s is not in this file: it could not be read", s.Name))
			continue
		}
		out.Skills = append(out.Skills, mapper.FromSkillModelToAccountExport(s))
		out.SkillFiles = append(out.SkillFiles, files[i]...)
		for _, w := range on[s.ID] {
			out.SkillWorkspaces = append(out.SkillWorkspaces, entity.AccountExportSkillWorkspace{SkillID: s.ID, WorkspaceID: w})
		}
	}
	return nil
}

// exportSkillFiles are the files of the account's skill of that name, none
// for one deleted meanwhile.
func (c *controller) exportSkillFiles(ctx context.Context, uid int64, name string) ([]entity.AccountExportSkillFile, error) {
	s, rows, contents, err := c.AccountSkillFiles(ctx, uid, name)
	if errors.Is(err, base.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]entity.AccountExportSkillFile, len(rows))
	for i, f := range rows {
		out[i] = entity.AccountExportSkillFile{SkillID: s.ID, Path: f.Path, Content: string(contents[i])}
	}
	return out, nil
}
