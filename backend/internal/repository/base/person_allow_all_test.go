// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Allow-all is the person's for a supervisor and whatever was forked from it,
// at any depth, and for a fork whose parent is gone; only the first two are a
// supervisor to the account-wide server's tokens.
func TestPersonSetsAllowAll(t *testing.T) {
	db, repo := forkDB(t)
	const sup, supFork, forkOfFork, named, orphan, loop = int64(31), int64(32), int64(33), int64(34), int64(35), int64(36)
	now := time.Now()
	if err := db.Create(&[]model.Workspace{
		{ID: sup, CreatedAt: now, UserID: wfUser, Name: "supervisor"},
		{ID: supFork, CreatedAt: now, UserID: wfUser, Name: "night shift", ForkOfID: sup},
		{ID: forkOfFork, CreatedAt: now, UserID: wfUser, Name: "late shift", ForkOfID: supFork},
		{ID: named, CreatedAt: now, UserID: wfUser, Name: "supervisor", ForkOfID: wfParent},
		{ID: orphan, CreatedAt: now, UserID: wfUser, Name: "left over", ForkOfID: 99},
		{ID: loop, CreatedAt: now, UserID: wfUser, Name: "round", ForkOfID: loop},
	}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, tc := range map[string]struct {
		id                 int64
		persons, supervise bool
	}{
		"the supervisor":             {sup, true, true},
		"its fork":                   {supFork, true, true},
		"a fork of its fork":         {forkOfFork, true, true},
		"a fork with no parent left": {orphan, true, false},
		"a fork of itself":           {loop, true, false},
		"another workspace":          {wfParent, false, false},
		"that one's fork":            {wfFork, false, false},
		"its fork, named supervisor": {named, false, false},
	} {
		if got, err := repo.PersonSetsAllowAll(ctx, tc.id, wfUser); err != nil || got != tc.persons {
			t.Errorf("%s: allow-all is the person's %v, %v; want %v", name, got, err, tc.persons)
		}
		if got, err := repo.IsSupervisorWorkspace(ctx, tc.id, wfUser); err != nil || got != tc.supervise {
			t.Errorf("%s: a supervisor %v, %v; want %v", name, got, err, tc.supervise)
		}
	}

	if err := db.Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PersonSetsAllowAll(ctx, sup, wfUser); err == nil {
		t.Error("with no workspaces table: want an error")
	}
}
