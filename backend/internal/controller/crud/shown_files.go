// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// shownDocsBatch is how many docs are read at once.
const shownDocsBatch = 100

// shownFiles remembers the tasks each doc links to, and the tasks' files it
// shows by their address, so that a text is read once for each of its versions: every finished task to
// delete asks.
type shownFiles struct {
	turn chan struct{} // held by who reads
	docs map[int64]shownDoc
	all  *shownInAll // over all docs, nil when it is to be made again
}

// lost are the files a doc shows whose own task is not among there.
func (s *shownInAll) lost(there map[int64]int64) map[string]bool {
	files := map[string]bool{}
	for f, tasks := range s.tasks {
		if slices.ContainsFunc(tasks, func(id int64) bool { _, ok := there[id]; return !ok }) {
			files[f] = true
		}
	}
	return files
}

// shownInAll never changes once made.
type shownInAll struct {
	// stamp is the docs' when this was made: while it is the same, so is this.
	stamp entity.DocsStamp
	// ids are the tasks linked to, or a file is shown as one of, in order, gone
	// ones too.
	ids []int64
	// tasks are those of ids each file is shown as one of.
	tasks map[string][]int64
}

type shownDoc struct {
	version entity.DocVersion
	files   []entity.ShownFile
}

func newShownFiles() *shownFiles {
	return &shownFiles{turn: make(chan struct{}, 1), docs: map[int64]shownDoc{}}
}

// shownNow is what the docs, of any account, show now.
func (c *controller) shownNow(ctx context.Context) (*shownInAll, error) {
	s := c.shown
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	read, err := c.repository.GetPanoDocsStamp(ctx)
	if err != nil {
		return nil, err
	}
	stamp := modelMapper.FromDocsStampModelToEntity(read)
	if s.all != nil && s.all.stamp == stamp {
		return s.all, nil
	}
	docs, err := c.repository.ListPanoDocVersions(ctx)
	if err != nil {
		return nil, err
	}
	versions := make(map[int64]entity.DocVersion, len(docs))
	var changed []int64
	for _, d := range modelMapper.FromDocVersionModelsToEntities(docs) {
		versions[d.ID] = d
		if known, ok := s.docs[d.ID]; !ok || known.version != d {
			changed = append(changed, d.ID)
		}
	}
	for id := range s.docs {
		if _, ok := versions[id]; !ok {
			delete(s.docs, id)
			s.all = nil
		}
	}
	for some := range slices.Chunk(changed, shownDocsBatch) {
		shown, err := c.repository.ListFilesShownInDocs(ctx, some)
		if err != nil {
			return nil, err
		}
		s.all = nil
		// The version is older than the text at worst, and is then read again.
		for _, id := range some {
			s.docs[id] = shownDoc{version: versions[id]}
		}
		for _, f := range modelMapper.FromShownFileModelsToEntities(shown) {
			d := s.docs[f.DocID]
			d.files = append(d.files, f)
			s.docs[f.DocID] = d
		}
	}
	if s.all != nil {
		// Another may be reading the old one: it keeps its stamp.
		s.all = &shownInAll{stamp: stamp, ids: s.all.ids, tasks: s.all.tasks}
		return s.all, nil
	}
	all := &shownInAll{stamp: stamp, tasks: map[string][]int64{}}
	for _, d := range s.docs {
		for _, f := range d.files {
			if f.ID != "" {
				all.tasks[f.ID] = append(all.tasks[f.ID], f.TaskID)
			}
			all.ids = append(all.ids, f.TaskID)
		}
	}
	slices.Sort(all.ids)
	all.ids = slices.Compact(all.ids)
	s.all = all
	return all, nil
}

// tasksShown are the account's tasks a doc links to or would lose a file it
// shows with: those showsFileOf says yes to.
func (c *controller) tasksShown(ctx context.Context, userID int64) ([]int64, error) {
	shown, err := c.shownNow(ctx)
	if err != nil {
		return nil, err
	}
	there, err := c.repository.ListTaskOwners(ctx, shown.ids)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for id, owner := range there {
		if owner == userID {
			ids = append(ids, id)
		}
	}
	if lost := shown.lost(there); len(lost) > 0 {
		named, err := c.repository.ListAccountFiles(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, f := range modelMapper.FromTaskAttachmentModelsToTaskFileEntities(named) {
			if lost[f.ID] {
				ids = append(ids, f.TaskID)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// showsFileOf says whether a doc links to the account's task, or would lose a
// file it shows with it: one of the task's own, or one it names of a schedule that is gone, as a
// run does. The stamp is the docs' it was asked at.
func (c *controller) showsFileOf(ctx context.Context, userID, taskID int64) (bool, entity.DocsStamp, error) {
	shown, err := c.shownNow(ctx)
	if err != nil {
		return false, entity.DocsStamp{}, err
	}
	if _, own := slices.BinarySearch(shown.ids, taskID); own || len(shown.tasks) == 0 {
		return own, shown.stamp, nil
	}
	named, err := c.repository.ListTaskFiles(ctx, userID, []int64{taskID})
	if err != nil {
		return false, shown.stamp, err
	}
	of := &shownInAll{tasks: map[string][]int64{}}
	for _, f := range modelMapper.FromTaskAttachmentModelsToTaskFileEntities(named) {
		if as := shown.tasks[f.ID]; len(as) > 0 {
			of.tasks[f.ID] = as
			of.ids = append(of.ids, as...)
		}
	}
	if len(of.ids) == 0 {
		return false, shown.stamp, nil
	}
	slices.Sort(of.ids)
	there, err := c.repository.ListTaskOwners(ctx, slices.Compact(of.ids))
	return err == nil && len(of.lost(there)) > 0, shown.stamp, err
}
