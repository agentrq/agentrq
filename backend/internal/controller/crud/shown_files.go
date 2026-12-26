// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// shownDocsBatch is how many docs are read at once.
const shownDocsBatch = 100

// shownFiles remembers the tasks each doc shows a file of, so that a text is
// read once for each of its versions: finished tasks are deleted in many small
// calls, and each asks.
type shownFiles struct {
	turn chan struct{} // held by who reads
	docs map[int64]shownDoc
}

type shownDoc struct {
	version int64
	tasks   []model.ShownTask
}

func newShownFiles() *shownFiles {
	return &shownFiles{turn: make(chan struct{}, 1), docs: map[int64]shownDoc{}}
}

// shownTasks are the account's tasks whose files a doc, of any account, shows
// by their address, each once.
func (c *controller) shownTasks(ctx context.Context, userID int64) ([]int64, error) {
	s := c.shown
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	docs, err := c.repository.ListPanoDocVersions(ctx)
	if err != nil {
		return nil, err
	}
	versions := make(map[int64]int64, len(docs))
	var changed []int64
	for _, d := range docs {
		versions[d.ID] = d.Version
		if known, ok := s.docs[d.ID]; !ok || known.version != d.Version {
			changed = append(changed, d.ID)
		}
	}
	for id := range s.docs {
		if _, ok := versions[id]; !ok {
			delete(s.docs, id)
		}
	}
	for some := range slices.Chunk(changed, shownDocsBatch) {
		shown, err := c.repository.ListTasksShownInDocs(ctx, some)
		if err != nil {
			return nil, err
		}
		// The version is older than the text at worst, and is then read again.
		for _, id := range some {
			s.docs[id] = shownDoc{version: versions[id]}
		}
		for _, t := range shown {
			d := s.docs[t.DocID]
			d.tasks = append(d.tasks, t)
			s.docs[t.DocID] = d
		}
	}
	var ids []int64
	for _, d := range s.docs {
		for _, t := range d.tasks {
			if t.UserID == userID {
				ids = append(ids, t.TaskID)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
