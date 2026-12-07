// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/controller/issue"
	"github.com/agentrq/agentrq/backend/internal/controller/project"
)

// ProjectsConfig is the projects block: teams' projects and issues. Off,
// every projects and issues route answers 403 and teams say projects are
// off. Every cap's 0 is no cap.
type ProjectsConfig struct {
	Enabled                 bool `yaml:"enabled"`
	MaxPerTeam              int  `yaml:"maxPerTeam"`
	MaxActivePerTeam        int  `yaml:"maxActivePerTeam"`
	MaxIssuesPerProject     int  `yaml:"maxIssuesPerProject"`
	MaxMilestonesPerProject int  `yaml:"maxMilestonesPerProject"`
	MaxLinksPerProject      int  `yaml:"maxLinksPerProject"`
	MaxWorkspacesPerProject int  `yaml:"maxWorkspacesPerProject"`
	MaxLinksPerIssue        int  `yaml:"maxLinksPerIssue"`
	MaxBlockersPerIssue     int  `yaml:"maxBlockersPerIssue"`
	// How many projects, and apart from them issues, one account may create
	// in a minute, at most one a second; 0 is no limit. Issues an event
	// creates are not counted.
	MaxCreatesPerMinute int `yaml:"maxCreatesPerMinute"`
}

// checkProjects refuses a negative cap, naming its key.
func checkProjects(c ProjectsConfig) error {
	for _, n := range []struct {
		key string
		v   int
	}{
		{"projects.maxPerTeam", c.MaxPerTeam},
		{"projects.maxActivePerTeam", c.MaxActivePerTeam},
		{"projects.maxIssuesPerProject", c.MaxIssuesPerProject},
		{"projects.maxMilestonesPerProject", c.MaxMilestonesPerProject},
		{"projects.maxLinksPerProject", c.MaxLinksPerProject},
		{"projects.maxWorkspacesPerProject", c.MaxWorkspacesPerProject},
		{"projects.maxLinksPerIssue", c.MaxLinksPerIssue},
		{"projects.maxBlockersPerIssue", c.MaxBlockersPerIssue},
		{"projects.maxCreatesPerMinute", c.MaxCreatesPerMinute},
	} {
		if n.v < 0 {
			return fmt.Errorf("%s: %d is negative", n.key, n.v)
		}
	}
	return nil
}

// projectCaps are the caps the projects controller meets.
func projectCaps(c ProjectsConfig) project.Caps {
	return project.Caps{
		Enabled:                  c.Enabled,
		MaxProjectsPerTeam:       c.MaxPerTeam,
		MaxActiveProjectsPerTeam: c.MaxActivePerTeam,
		MaxIssuesPerProject:      c.MaxIssuesPerProject,
		MaxMilestonesPerProject:  c.MaxMilestonesPerProject,
		MaxLinksPerProject:       c.MaxLinksPerProject,
		MaxWorkspacesPerProject:  c.MaxWorkspacesPerProject,
		MaxLinksPerIssue:         c.MaxLinksPerIssue,
		MaxBlockersPerIssue:      c.MaxBlockersPerIssue,
	}
}

// issueCaps are the caps the issues controller meets.
func issueCaps(c ProjectsConfig) issue.Caps {
	return issue.Caps{
		Enabled:                 c.Enabled,
		MaxIssuesPerProject:     c.MaxIssuesPerProject,
		MaxWorkspacesPerProject: c.MaxWorkspacesPerProject,
		MaxLinksPerIssue:        c.MaxLinksPerIssue,
		MaxBlockersPerIssue:     c.MaxBlockersPerIssue,
	}
}
