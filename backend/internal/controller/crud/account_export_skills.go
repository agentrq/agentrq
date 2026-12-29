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

// exportSkills adds the account's own skills, with their files as text and
// the workspaces each is on in. One with a file that is gone from the storage
// is left out, and Notes says so: it would refuse every export otherwise.
func (c *controller) exportSkills(ctx context.Context, uid int64, out *entity.AccountExport) error {
	out.HasSkills = true
	skills, _, err := c.repository.SearchSkills(ctx, uid, "", base.SkillFilter{}, 0, 0)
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
	files, lost := make([][]entity.AccountExportSkillFile, len(skills)), make([]bool, len(skills))
	err = eachAtOnce(ctx, len(skills), func(i int) (err error) {
		files[i], err = c.exportSkillFiles(ctx, uid, skills[i].ID, skills[i].Name)
		if missing(err) {
			// Saved again meanwhile, its old file is gone, and the new is there.
			files[i], err = c.exportSkillFiles(ctx, uid, skills[i].ID, skills[i].Name)
		}
		if lost[i] = missing(err); lost[i] {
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
	var left []string
	for i, s := range skills {
		if lost[i] {
			left = append(left, s.Name)
		}
		if len(files[i]) == 0 {
			continue
		}
		out.Skills = append(out.Skills, mapper.FromSkillModelToAccountExport(s))
		out.SkillFiles = append(out.SkillFiles, files[i]...)
		for _, w := range on[s.ID] {
			out.SkillWorkspaces = append(out.SkillWorkspaces, entity.AccountExportSkillWorkspace{SkillID: s.ID, WorkspaceID: w})
		}
	}
	if len(left) > 0 {
		out.Notes = append(out.Notes, leftOutNote(left))
	}
	return nil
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
