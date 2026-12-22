// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
)

// A read that asks for them lists the repositories the reader's connections
// can push to: GitHub's installations first, then GitLab's projects. A host
// that cannot list them is left out, and an installation GitHub no longer has
// is forgotten.
func TestGitSync_Repositories(t *testing.T) {
	e := newGitSyncEnv(t)
	withRepos := e.syncReq()
	withRepos.Repositories = true

	if rs, err := e.c.GetGitSync(e.ctx, e.syncReq()); err != nil || rs.Repositories != nil {
		t.Fatalf("not asked: %+v, %v", rs, err)
	}
	if rs, err := e.c.GetGitSync(e.ctx, withRepos); err != nil || rs.Repositories == nil || len(rs.Repositories) != 0 {
		t.Fatalf("nothing connected: %+v, %v", rs, err)
	}

	if err := e.c.repository.ReplaceGitHubInstallations(e.ctx, skUser, []model.GitHubInstallation{
		{ID: 9, UserID: skUser, InstallationID: 9, Account: "acme"},
		{ID: 10, UserID: skUser, InstallationID: 10, Account: "gone"},
		{ID: 11, UserID: skUser, InstallationID: 11, Account: "broken"},
	}); err != nil {
		t.Fatal(err)
	}
	e.github.repos = map[int64][]string{9: {"acme/notes", "acme/skills"}, 11: {"broken/x"}}
	e.github.tokens[10] = githubapp.ErrInstallationGone
	e.github.tokens[11] = errors.New("GitHub answered 500")
	e.gitlab.projects = []string{"grp/sub/proj"}
	e.connectGitLab(t)

	rs, err := e.c.GetGitSync(e.ctx, withRepos)
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.GitRepository{{Provider: "github", Repo: "acme/notes"}, {Provider: "github", Repo: "acme/skills"}, {Provider: "gitlab", Repo: "grp/sub/proj"}}
	if fmt.Sprint(rs.Repositories) != fmt.Sprint(want) || rs.Enabled {
		t.Fatalf("listed %+v", rs)
	}
	if rows, _ := e.c.repository.ListGitHubInstallations(e.ctx, skUser); len(rows) != 2 {
		t.Fatalf("the gone installation is kept: %+v", rows)
	}

	// With a sync, the list comes beside it; an add-on reads the same for
	// its own syncs.
	e.saveGitHub(t)
	if rs, err := e.c.GetGitSync(e.ctx, withRepos); err != nil || !rs.Enabled || len(rs.Repositories) != 3 {
		t.Fatalf("beside a sync: %+v, %v", rs, err)
	}
	wantAddOn := []addon.GitRepository{{Provider: "github", Repo: "acme/notes"}, {Provider: "github", Repo: "acme/skills"}, {Provider: "gitlab", Repo: "grp/sub/proj"}}
	if got := AddOnGitRepositories(func() AddOnGitRepositoryLister { return e.c })(e.ctx, skUser); !slices.Equal(got, wantAddOn) {
		t.Fatalf("an add-on's: %+v", got)
	}

	// Hosts that cannot list: GitLab refuses, and the installations cannot
	// be read.
	e.gitlab.projectsErr = errors.New("GitLab answered 500")
	if err := e.db.Migrator().DropTable(&model.GitHubInstallation{}); err != nil {
		t.Fatal(err)
	}
	if rs, err := e.c.GetGitSync(e.ctx, withRepos); err != nil || rs.Repositories == nil || len(rs.Repositories) != 0 {
		t.Fatalf("nothing listed: %+v, %v", rs, err)
	}
}
