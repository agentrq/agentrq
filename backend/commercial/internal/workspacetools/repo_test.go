// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package workspacetools

import (
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// The repository's transactions run the projects' hooks, as in the app.
func init() { base.SetHooks(projectrepo.Hooks()) }

type (
	coreRepo    = base.Repository
	projectRepo = projectrepo.Repository
)

// bothRepos is the core and projects repositories on one connection, as
// the app hands them to the controller.
type bothRepos struct {
	coreRepo
	projectRepo
}

func newRepo(c dbconn.DBConn) bothRepos { return bothRepos{base.New(c), projectrepo.New(c)} }
