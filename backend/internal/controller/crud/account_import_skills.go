// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

// skillsCutoff is the cutoff of the skills, as eventsCutoff is the events'.
const skillsCutoff = "core.skills"

// dropWhenStopping is how long a stopping server goes on deleting the files of
// an import it cut short.
const dropWhenStopping = 3 * time.Second

// skillImport is what an import knows of the file's skills.
type skillImport struct {
	// read is each skill of the file held to the rules of one saved by hand,
	// in its order; nil until readSkills.
	read []skillRead
	// stored is each with its files in the storage, the zero value for one
	// that was not stored; nil for a check, which stores none.
	stored []entity.AccountImportSkill
	// coming are those of read that come in.
	coming []skillRead
}

// skillRead is a skill of the file as it would come in, or why it cannot.
type skillRead struct {
	entity.AccountImportSkill
	files []entity.AccountExportSkillFile
	why   string
}

// skillIDsMade has bad look at every id of the file's skills.
func skillIDsMade(file *entity.AccountExport, bad func(what string, ids ...int64)) {
	for _, s := range file.Skills {
		bad(fmt.Sprintf("skill %q", s.Name), s.ID)
	}
	for _, f := range file.SkillFiles {
		bad(fmt.Sprintf("skill file %q", f.Path), f.SkillID)
	}
	for _, w := range file.SkillWorkspaces {
		bad("a skill's workspace", w.SkillID, w.WorkspaceID)
	}
}

// readSkills holds each of the file's skills to the rules, once.
func (a *accountImport) readSkills() []skillRead {
	if a.sk.read != nil || a.file == nil {
		return a.sk.read
	}
	files := map[int64][]entity.AccountExportSkillFile{}
	for _, f := range a.file.SkillFiles {
		files[f.SkillID] = append(files[f.SkillID], f)
	}
	total := 0
	a.sk.read = make([]skillRead, len(a.file.Skills))
	for i, s := range a.file.Skills {
		// Another skill of the same id finds no files, so none is read twice,
		// nor any past the most.
		r := skillRead{files: files[s.ID]}
		delete(files, s.ID)
		if total += len(r.files); total > entity.AccountImportMaxSkillFiles {
			r.AccountExportSkill, r.files, r.why = s, nil, fmt.Sprintf("an import takes up to %d files of skills", entity.AccountImportMaxSkillFiles)
		} else {
			r.AccountExportSkill, r.Description, r.why = checkSkill(s, r.files)
		}
		r.CreatedAt, r.UpdatedAt = a.at(s.CreatedAt), a.at(s.UpdatedAt)
		r.ID, r.SourceType = a.c.idgen.NextID(), skillSourceManual
		a.sk.read[i] = r
	}
	return a.sk.read
}

// checkSkill holds a skill of the file, with its files, to what one saved by
// hand is: it answers it as it is stored, with its description, or why it
// cannot be.
func checkSkill(s entity.AccountExportSkill, files []entity.AccountExportSkillFile) (_ entity.AccountExportSkill, description, why string) {
	name, err := skill.CanonicalName(s.Name)
	if err != nil {
		return s, "", err.Error()
	}
	s.Name = name
	if len(files) > skill.MaxFiles {
		return s, "", fmt.Sprintf("it has %d files; the limit is %d", len(files), skill.MaxFiles)
	}
	paths := map[string]bool{}
	for _, f := range files {
		if _, err := skill.CleanPath(f.Path); err != nil {
			return s, "", err.Error()
		}
		if paths[f.Path] {
			return s, "", fmt.Sprintf("it has %s twice", f.Path)
		}
		paths[f.Path] = true
		if f.Path != skill.FileName {
			if err := skill.CheckContent(f.Path, []byte(f.Content)); err != nil {
				return s, "", err.Error()
			}
			continue
		}
		fm, err := skill.ParseSkillFile([]byte(f.Content), name)
		switch {
		case err != nil:
			return s, "", err.Error()
		case fm.Name != name:
			return s, "", fmt.Sprintf("%s names it %q", skill.FileName, fm.Name)
		case hasNUL(fm.Description):
			// YAML writes one as an escape, in a file that holds none.
			return s, "", "its description holds a NUL character"
		}
		description = fm.Description
	}
	if !paths[skill.FileName] {
		return s, "", "it has no " + skill.FileName
	}
	return s, description, ""
}

// storeSkills stores the files of the skills that may come in, before the
// import's transaction: a bucket may take a minute, which nothing else on the
// server is to wait. dropUnusedSkills follows, however the import ends.
func (a *accountImport) storeSkills(ctx context.Context) error {
	read := a.readSkills()
	a.sk.stored = make([]entity.AccountImportSkill, len(read))
	if len(read) == 0 {
		return nil
	}
	have, _, err := a.c.repository.SearchSkills(ctx, a.uid, "", base.SkillFilter{}, 0, 0)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, s := range have {
		taken[s.Name] = true
	}
	return eachAtOnce(ctx, len(read), func(i int) error {
		r := read[i]
		if r.why != "" || taken[r.Name] {
			return nil
		}
		contents := make([]SkillContent, len(r.files))
		for j, f := range r.files {
			contents[j] = SkillContent{Path: f.Path, Content: []byte(f.Content)}
		}
		s, rows, _, err := a.c.WriteAccountSkill(ctx, mapper.FromImportedSkillToModel(a.uid, r.AccountImportSkill), contents)
		if err != nil {
			return err
		}
		r.Files, r.TotalBytes = mapper.FromSkillFileModelsToImported(rows), s.TotalBytes
		a.sk.stored[i] = r.AccountImportSkill
		return nil
	})
}

// dropUnusedSkills deletes the stored files of each skill that did not come
// in, of an import that ended with err. One whose commit failed may still be
// written: its files stay, or a skill would have none.
func (a *accountImport) dropUnusedSkills(ctx context.Context, err error) {
	if errors.Is(err, base.ErrCommit) {
		return
	}
	stopping := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx)
	if stopping {
		// The server waits for this to stop: what is left then stays behind.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dropWhenStopping)
		defer cancel()
	}
	_ = eachAtOnce(ctx, len(a.sk.stored), func(i int) error {
		s := a.sk.stored[i]
		if s.ID == 0 {
			return nil
		}
		if _, err := a.c.repository.GetSkillByID(ctx, s.ID); !errors.Is(err, base.ErrNotFound) {
			return nil
		}
		for _, f := range s.Files {
			if ctx.Err() == nil {
				a.c.purge([]string{f.StorageID})
			}
		}
		return nil
	})
}

// planSkills makes the skills' rows. None of them ever refuses the file: one
// that cannot come in, or whose name the account has, is left out and said
// so. Each is on in the workspaces it was on in, and says nothing of where it
// was imported from, which a file could make up.
func (a *accountImport) planSkills(file *entity.AccountExport) {
	var cutoff time.Time
	if a.state.Last != nil {
		cutoff = a.state.Last.Sections[skillsCutoff]
	}
	seen, taken := map[int64]bool{}, map[string]bool{}
	came, here := map[int64]entity.AccountImportSkill{}, map[int64]int64{}
	for i, r := range a.readSkills() {
		id, what := file.Skills[i].ID, fmt.Sprintf("skill %q", file.Skills[i].Name)
		if id == 0 || seen[id] {
			a.skip("%s is left out: its id is missing, or another skill's", what)
			continue
		}
		seen[id] = true
		mine := a.state.Skills[r.Name]
		if mine != 0 {
			here[id] = mine
		}
		switch {
		case !cutoff.IsZero() && !idgen.Time(id).After(cutoff):
			a.n.Unchanged++
			continue
		case a.later(id):
			a.skip("%s is left out: %s", what, madeLater)
			continue
		case r.why != "":
			a.skip("%s is left out: %s", what, r.why)
			continue
		case mine != 0 || taken[r.Name]:
			a.skip("%s is left out: you have one by that name, which stays as it is", what)
			continue
		}
		s := r.AccountImportSkill
		if a.sk.stored != nil {
			if s = a.sk.stored[i]; s.ID == 0 {
				a.skip("%s is left out: you deleted yours by that name while the import ran", what)
				continue
			}
		}
		taken[r.Name] = true
		came[id] = s
		a.rows.Skills = append(a.rows.Skills, s)
		a.sk.coming = append(a.sk.coming, r)
	}
	for _, f := range file.SkillFiles {
		if !seen[f.SkillID] {
			a.skip("skill file %q is left out: its skill is not in the file", f.Path)
		}
	}
	a.planSkillWorkspaces(file.SkillWorkspaces, came, here)
	a.n.Skills = len(a.rows.Skills)
}

// planSkillWorkspaces turns each skill on where it was: one of came, which
// comes in, in every workspace that is here, and one of here, which the
// account has under that name, in those that come in with this file. Where the
// person has both, it is as they left it.
func (a *accountImport) planSkillWorkspaces(on []entity.AccountExportSkillWorkspace, came map[int64]entity.AccountImportSkill, here map[int64]int64) {
	turned := map[[2]int64]bool{}
	for _, w := range on {
		id := here[w.SkillID]
		if s, ok := came[w.SkillID]; ok {
			if why, gone := a.unplaced[w.WorkspaceID]; gone {
				a.skip("skill %q is not on in one of its workspaces: %s", s.Name, why)
				continue
			}
			id = s.ID
		} else if a.existing[w.WorkspaceID] {
			continue
		}
		// A workspace the file does not have, or that is refused, has no place.
		pair := [2]int64{id, a.skillPlace(w.WorkspaceID)}
		if pair[0] == 0 || pair[1] == 0 || turned[pair] {
			continue
		}
		turned[pair] = true
		a.rows.SkillWorkspaces = append(a.rows.SkillWorkspaces, entity.AccountImportSkillWorkspace{ID: a.c.idgen.NextID(), SkillID: pair[0], WorkspaceID: pair[1]})
	}
}

// skillPlace is the workspace here that keeps the skills of one of the file's,
// 0 for none: a fork uses its parent's.
func (a *accountImport) skillPlace(id int64) int64 {
	if parent := a.workspaces[id].ForkOfID; parent != 0 && !a.existing[id] {
		id = parent
	}
	place := a.dest[id]
	if parent := a.accountWorkspaces[place].ForkOfID; parent != 0 {
		return parent
	}
	return place
}
