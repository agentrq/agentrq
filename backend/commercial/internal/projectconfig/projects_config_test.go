// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectconfig

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"gopkg.in/yaml.v3"
)

// loadProjects reads the projects block from the real base.yaml, as main
// does, with each env var named set to its value, or unset when it is empty.
func loadProjects(t *testing.T, env map[string]string) ProjectsConfig {
	t.Helper()
	t.Setenv("ENV", "development")
	for name, v := range env {
		t.Setenv(name, v)
		if v == "" {
			os.Unsetenv(name) // t.Setenv restores it
		}
	}
	t.Chdir("../../../cmd/server")
	svc, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(svc)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The env var of each projects setting, by its key.
var projectsEnv = map[string]string{
	"enabled":                 "AGENTRQ_PROJECTS_ENABLED",
	"maxPerTeam":              "AGENTRQ_PROJECTS_MAX_PER_TEAM",
	"maxActivePerTeam":        "AGENTRQ_PROJECTS_MAX_ACTIVE_PER_TEAM",
	"maxIssuesPerProject":     "AGENTRQ_PROJECTS_MAX_ISSUES_PER_PROJECT",
	"maxMilestonesPerProject": "AGENTRQ_PROJECTS_MAX_MILESTONES_PER_PROJECT",
	"maxLinksPerProject":      "AGENTRQ_PROJECTS_MAX_LINKS_PER_PROJECT",
	"maxWorkspacesPerProject": "AGENTRQ_PROJECTS_MAX_WORKSPACES_PER_PROJECT",
	"maxLinksPerIssue":        "AGENTRQ_PROJECTS_MAX_LINKS_PER_ISSUE",
	"maxBlockersPerIssue":     "AGENTRQ_PROJECTS_MAX_BLOCKERS_PER_ISSUE",
	"maxCreatesPerMinute":     "AGENTRQ_PROJECTS_MAX_CREATES_PER_MINUTE",
}

func TestProjectsDefaultsWithNoEnv(t *testing.T) {
	unset := map[string]string{}
	for _, name := range projectsEnv {
		unset[name] = ""
	}
	want := ProjectsConfig{Enabled: true, MaxPerTeam: 100, MaxActivePerTeam: 20, MaxIssuesPerProject: 2000,
		MaxMilestonesPerProject: 50, MaxLinksPerProject: 100, MaxWorkspacesPerProject: 50, MaxLinksPerIssue: 500,
		MaxBlockersPerIssue: 50, MaxCreatesPerMinute: 10}
	if got := loadProjects(t, unset); got != want {
		t.Errorf("projects = %+v with no env, want %+v", got, want)
	}
}

func TestProjectsComeFromTheEnv(t *testing.T) {
	set := map[string]string{}
	for key, name := range projectsEnv {
		set[name] = "7"
		if key == "enabled" {
			set[name] = "false"
		}
	}
	want := ProjectsConfig{MaxPerTeam: 7, MaxActivePerTeam: 7, MaxIssuesPerProject: 7, MaxMilestonesPerProject: 7,
		MaxLinksPerProject: 7, MaxWorkspacesPerProject: 7, MaxLinksPerIssue: 7, MaxBlockersPerIssue: 7, MaxCreatesPerMinute: 7}
	if got := loadProjects(t, set); got != want {
		t.Errorf("projects = %+v from the env, want %+v", got, want)
	}
}

func TestCheckRefusesANegativeProjectsCap(t *testing.T) {
	for key, set := range map[string]func(*ProjectsConfig){
		"projects.maxPerTeam":              func(c *ProjectsConfig) { c.MaxPerTeam = -1 },
		"projects.maxActivePerTeam":        func(c *ProjectsConfig) { c.MaxActivePerTeam = -1 },
		"projects.maxIssuesPerProject":     func(c *ProjectsConfig) { c.MaxIssuesPerProject = -1 },
		"projects.maxMilestonesPerProject": func(c *ProjectsConfig) { c.MaxMilestonesPerProject = -1 },
		"projects.maxLinksPerProject":      func(c *ProjectsConfig) { c.MaxLinksPerProject = -1 },
		"projects.maxWorkspacesPerProject": func(c *ProjectsConfig) { c.MaxWorkspacesPerProject = -1 },
		"projects.maxLinksPerIssue":        func(c *ProjectsConfig) { c.MaxLinksPerIssue = -1 },
		"projects.maxBlockersPerIssue":     func(c *ProjectsConfig) { c.MaxBlockersPerIssue = -1 },
		"projects.maxCreatesPerMinute":     func(c *ProjectsConfig) { c.MaxCreatesPerMinute = -1 },
	} {
		t.Run(key, func(t *testing.T) {
			var cfg ProjectsConfig
			set(&cfg)
			err := Check(block(t, cfg))
			if err == nil || !strings.Contains(err.Error(), key+":") {
				t.Fatalf("Check = %v, want a %s error", err, key)
			}
		})
	}
}

// Every setting reaches the controller that meets it, under its own name.
func TestProjectsCapsReachTheControllers(t *testing.T) {
	c := ProjectsConfig{Enabled: true, MaxPerTeam: 1, MaxActivePerTeam: 2, MaxIssuesPerProject: 3, MaxMilestonesPerProject: 4,
		MaxLinksPerProject: 5, MaxWorkspacesPerProject: 6, MaxLinksPerIssue: 7, MaxBlockersPerIssue: 9, MaxCreatesPerMinute: 8}
	if got, want := ProjectCaps(c), (project.Caps{Enabled: true, MaxProjectsPerTeam: 1, MaxActiveProjectsPerTeam: 2,
		MaxIssuesPerProject: 3, MaxMilestonesPerProject: 4, MaxLinksPerProject: 5, MaxWorkspacesPerProject: 6, MaxLinksPerIssue: 7, MaxBlockersPerIssue: 9}); got != want {
		t.Errorf("ProjectCaps = %+v, want %+v", got, want)
	}
	if got, want := IssueCaps(c), (issue.Caps{Enabled: true, MaxIssuesPerProject: 3, MaxWorkspacesPerProject: 6, MaxLinksPerIssue: 7, MaxBlockersPerIssue: 9}); got != want {
		t.Errorf("IssueCaps = %+v, want %+v", got, want)
	}
}

// block is a config whose projects block is cfg.
func block(t *testing.T, cfg ProjectsConfig) config.Service {
	t.Helper()
	raw, err := yaml.Marshal(map[string]any{"app": map[string]any{}, Block: cfg})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := config.NewFS(fstest.MapFS{"_config/base.yaml": {Data: raw}, "_config/development.yaml": {Data: []byte("{}")}})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// A block that is not one refuses, naming it; a good one passes.
func TestLoadRefusesABlockThatIsNotOne(t *testing.T) {
	t.Setenv("ENV", "development")
	svc, err := config.NewFS(fstest.MapFS{"_config/base.yaml": {Data: []byte("projects: [1]\n")}, "_config/development.yaml": {Data: []byte("{}")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(svc); err == nil || !strings.HasPrefix(err.Error(), "projects:") {
		t.Errorf("Load = %v", err)
	}
	if err := Check(block(t, ProjectsConfig{Enabled: true})); err != nil {
		t.Errorf("Check = %v", err)
	}
}
