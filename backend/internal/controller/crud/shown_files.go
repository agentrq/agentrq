// Copyright 2026 Contextual, Inc. https://agentrq.com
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

// shownFiles remembers the tasks' files each doc shows by their address, so
// that a text is read once for each of its versions: every finished task to
// delete asks.
type shownFiles struct {
	turn chan struct{} // held by who reads
	docs map[int64]shownDoc
	all  *shownInAll // over all docs, nil when it is to be made again
	// stamp is the docs' when all was made: while it is the same, so is all.
	stamp entity.DocsStamp
}

// shownInAll never changes once made.
type shownInAll struct {
	// owners is the account of each shown file's task, 0 for one gone.
	owners map[int64]int64
	// tasks are those each file is shown as one of.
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
	if s.all != nil && s.stamp == stamp {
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
		s.stamp = stamp
		return s.all, nil
	}
	all := &shownInAll{tasks: map[string][]int64{}}
	var ids []int64
	for _, d := range s.docs {
		for _, f := range d.files {
			all.tasks[f.ID] = append(all.tasks[f.ID], f.TaskID)
			ids = append(ids, f.TaskID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if all.owners, err = c.repository.ListTaskOwners(ctx, ids); err != nil {
		return nil, err
	}
	for _, id := range ids {
		all.owners[id] += 0 // one gone is there too
	}
	s.all, s.stamp = all, stamp
	return all, nil
}

// tasksShown are the account's tasks a doc shows a file of.
func (c *controller) tasksShown(ctx context.Context, userID int64) ([]int64, error) {
	shown, err := c.shownNow(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for id, owner := range shown.owners {
		if owner == userID {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// showsFileOf says whether a doc would lose a file it shows with the account's
// task: one of the task's own, or one it names of a schedule that is gone, as a
// run does.
func (c *controller) showsFileOf(ctx context.Context, userID, taskID int64) (bool, error) {
	shown, err := c.shownNow(ctx)
	if err != nil {
		return false, err
	}
	if _, own := shown.owners[taskID]; own || len(shown.tasks) == 0 {
		return own, nil
	}
	named, err := c.repository.ListTaskFiles(ctx, userID, []int64{taskID})
	if err != nil {
		return false, err
	}
	var as []int64
	for _, f := range modelMapper.FromTaskAttachmentModelsToTaskFileEntities(named) {
		as = append(as, shown.tasks[f.ID]...)
	}
	if len(as) == 0 {
		return false, nil
	}
	slices.Sort(as)
	as = slices.Compact(as)
	there, err := c.repository.ListTaskOwners(ctx, as)
	return err == nil && len(there) < len(as), err
}
