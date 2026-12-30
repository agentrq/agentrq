// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/agentrq/agentrq/backend/addon"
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
// once one failed, whose error it is, or ctx ended.
func eachAtOnce(ctx context.Context, n int, f func(i int) error) error {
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
			if errs[i] = ctx.Err(); errs[i] == nil {
				errs[i] = f(i)
			}
		})
	}
	wg.Wait()
	if i := slices.IndexFunc(errs, func(err error) bool { return err != nil }); i >= 0 {
		return errs[i]
	}
	return nil
}

// skills writes the account's skills: their files first, skillsAtOnce skills at
// a time, then those that had any and the workspaces they are on in. A skill
// whose file is lost is left out, and named.
func (x *accountExport) skills(ctx context.Context) error {
	c := x.c
	skills, _, err := c.repository.SearchSkills(ctx, x.uid, "", base.SkillFilter{}, 0, 0)
	if err != nil {
		return err
	}
	// A bucket without s3:ListBucket refuses to say that a file is missing.
	refusesMissing := sync.OnceValue(func() bool {
		return storage.RefusalMeansMissing(c.skillStorage, skillStorageID(skills[0], c.idgen.NextID())) == nil
	})
	missing := func(err error) bool {
		return storage.NoFile(err) || storage.Refused(err) && refusesMissing()
	}
	ids := make([]int64, len(skills))
	for i, s := range skills {
		ids[i] = s.ID
	}
	on, err := c.repository.ListSkillWorkspaces(ctx, ids)
	if err != nil {
		return err
	}
	var last entity.AccountExport
	var left []string
	for some := range slices.Chunk(skills, skillsAtOnce) {
		files, lost := make([][]entity.AccountExportSkillFile, len(some)), make([]bool, len(some))
		err := eachAtOnce(ctx, len(some), func(i int) (err error) {
			files[i], err = c.exportSkillFiles(ctx, x.uid, some[i].ID, some[i].Name)
			if missing(err) {
				// Saved again meanwhile, its old file is gone, and the new is there.
				files[i], err = c.exportSkillFiles(ctx, x.uid, some[i].ID, some[i].Name)
			}
			if lost[i] = missing(err); lost[i] {
				return nil
			}
			return err
		})
		if err != nil {
			return err
		}
		if err := x.part(entity.AccountExport{SkillFiles: slices.Concat(files...)}); err != nil {
			return err
		}
		for i, s := range some {
			if lost[i] {
				left = append(left, s.Name)
			}
			if len(files[i]) == 0 {
				continue
			}
			last.Skills = append(last.Skills, mapper.FromSkillModelToAccountExport(s))
			for _, w := range on[s.ID] {
				last.SkillWorkspaces = append(last.SkillWorkspaces, entity.AccountExportSkillWorkspace{SkillID: s.ID, WorkspaceID: w})
			}
		}
	}
	if len(left) > 0 {
		x.notes = append(x.notes, addon.DataNote{Text: leftOutNote(left)})
	}
	return x.part(last)
}

// skillsNamed is how many skills a note names: it is sent in a header.
const skillsNamed = 5

// leftOutNote says which skills an export leaves out. An import takes all of
// a file's skills for seen, so a later file would not bring them.
func leftOutNote(names []string) string {
	named := strings.Join(names[:min(len(names), skillsNamed)], ", ")
	if more := len(names) - skillsNamed; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	return "Some skills are not in this file, as their files could not be read: " + named +
		". Save them again here and export once more before you import: after this file, a later one does not bring them"
}

// exportSkillFiles are the files of the account's skill id of that name, none for one
// deleted meanwhile, also when another has its name now.
func (c *controller) exportSkillFiles(ctx context.Context, uid, id int64, name string) ([]entity.AccountExportSkillFile, error) {
	s, rows, contents, err := c.AccountSkillFiles(ctx, uid, name)
	if errors.Is(err, base.ErrNotFound) || err == nil && s.ID != id {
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
