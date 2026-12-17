// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package region is the regions a person can choose between: each a separate
// deployment with its own database, all of them told of the same list.
package region

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// ErrID is an id no host name can be made of.
	ErrID err = "must be 2-20 lowercase letters, digits or '-', starting with a letter and not ending in '-'"
	// ErrReserved is an id that already names a host of the domain.
	ErrReserved err = "is reserved: choose another id"
	// ErrDuplicate is an id two regions share.
	ErrDuplicate err = "is used by another region"
	// ErrName is a region with no name, or too long a one.
	ErrName err = "must be 1-40 characters"
	// ErrNoCurrent is a list on a server that was not told its own region.
	ErrNoCurrent err = "this server has no region of its own: set AGENTRQ_REGION in its environment to the id of one of the regions, and restart it"
	// ErrNotListed is a server whose own region is not in the list.
	ErrNotListed err = "is this server's own region (AGENTRQ_REGION), so the list must include it"
)

const maxNameLength = 40

var (
	validID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,18}[a-z0-9]$`)
	// reservedIDs name hosts of the domain already.
	reservedIDs = []string{"app", "mcp", "www", "api", "admin"}
)

type (
	// Region is one of the deployments, by the id in its host names.
	Region struct {
		ID   string `yaml:"id"`
		Name string `yaml:"name"`
	}

	// Config is the regions block: the list, the same on every deployment,
	// and which of them this one is, from its env vars.
	Config struct {
		Current string   `yaml:"current"`
		Home    bool     `yaml:"home"`
		List    []Region `yaml:"list"`
	}
)

// Enabled is whether there are regions at all; without any, the own region
// counts for nothing.
func (c Config) Enabled() bool { return len(c.List) > 0 }

// Check refuses regions the server could not run with, naming the setting at
// fault.
func Check(c Config) error {
	if c.Current != "" {
		if err := checkID(c.Current); err != nil {
			return fmt.Errorf("AGENTRQ_REGION: %q %w", c.Current, err)
		}
	}
	seen := map[string]bool{}
	for i, r := range c.List {
		at := fmt.Sprintf("regions.list[%d]", i)
		if err := checkID(r.ID); err != nil {
			return fmt.Errorf("%s.id: %q %w", at, r.ID, err)
		}
		if seen[r.ID] {
			return fmt.Errorf("%s.id: %q %w", at, r.ID, ErrDuplicate)
		}
		seen[r.ID] = true
		if strings.TrimSpace(r.Name) == "" || utf8.RuneCountInString(r.Name) > maxNameLength {
			return fmt.Errorf("%s.name: %w", at, ErrName)
		}
	}
	if !c.Enabled() {
		return nil
	}
	if c.Current == "" {
		return fmt.Errorf("regions: %w", ErrNoCurrent)
	}
	if !seen[c.Current] {
		return fmt.Errorf("regions.list: %q %w", c.Current, ErrNotListed)
	}
	return nil
}

func checkID(id string) error {
	if !validID.MatchString(id) {
		return ErrID
	}
	// The MCP handlers know an MCP host by "mcp." in its name, which
	// eu-mcp.app.example.com has too.
	if slices.Contains(reservedIDs, id) || strings.HasSuffix(id, "mcp") {
		return ErrReserved
	}
	return nil
}
