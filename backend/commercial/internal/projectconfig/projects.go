// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectconfig

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/internal/service/config"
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

// Block is the config block the projects are read from.
const Block = "projects"

// Load reads the projects block, refusing a negative cap.
func Load(c config.Service) (ProjectsConfig, error) {
	var cfg ProjectsConfig
	if err := c.Populate(Block, &cfg); err != nil {
		return ProjectsConfig{}, fmt.Errorf("%s: %w", Block, err)
	}
	if err := checkProjects(cfg); err != nil {
		return ProjectsConfig{}, err
	}
	return cfg, nil
}

// Check refuses a config whose projects block Load refuses.
func Check(c config.Service) error {
	_, err := Load(c)
	return err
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

// ProjectCaps are the caps the projects controller meets.
func ProjectCaps(c ProjectsConfig) project.Caps {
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

// IssueCaps are the caps the issues controller meets.
func IssueCaps(c ProjectsConfig) issue.Caps {
	return issue.Caps{
		Enabled:                 c.Enabled,
		MaxIssuesPerProject:     c.MaxIssuesPerProject,
		MaxWorkspacesPerProject: c.MaxWorkspacesPerProject,
		MaxLinksPerIssue:        c.MaxLinksPerIssue,
		MaxBlockersPerIssue:     c.MaxBlockersPerIssue,
	}
}
