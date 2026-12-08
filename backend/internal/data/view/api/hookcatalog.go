// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// HookCatalogResponse is the hooks catalog, each hook marked with the one
// of its name already on the server.
type HookCatalogResponse struct {
	Enabled   bool               `json:"enabled"`
	Reachable bool               `json:"reachable"`
	Hooks     []HookCatalogEntry `json:"hooks"`
}

// HookCatalogEntry is one hook the catalog publishes.
type HookCatalogEntry struct {
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Description string         `json:"description"`
	Group       string         `json:"group"`
	Category    string         `json:"category"`
	Icon        string         `json:"icon"`
	Inputs      []HookInput    `json:"inputs"`
	Events      []HookEvent    `json:"events"`
	Setup       *HookSetup     `json:"setup"`
	DocsURL     string         `json:"docsUrl"`
	Release     HookRelease    `json:"release"`
	Installed   *HookInstalled `json:"installed"`
}

// HookRelease is the module released for a catalog hook's version.
type HookRelease struct {
	Tag string `json:"tag"`
	URL string `json:"url"`
}

// HookInstalled is the hook of a catalog hook's name already on the server.
type HookInstalled struct {
	HookID  string `json:"hookId"`
	Version string `json:"version"`
	BuiltIn bool   `json:"builtIn"`
	// FromCatalog says the catalog installed it, and so can upgrade it.
	FromCatalog bool `json:"fromCatalog"`
}

// HookSetup is the outside service's side of a hook, step by step.
type HookSetup struct {
	Vendor string          `json:"vendor"`
	Docs   string          `json:"docs"`
	Steps  []HookSetupStep `json:"steps"`
}

// HookSetupStep is one step of a hook's setup.
type HookSetupStep struct {
	Text     string   `json:"text"`
	Copy     string   `json:"copy,omitempty"`
	Events   []string `json:"events,omitempty"`
	Input    string   `json:"input,omitempty"`
	Template string   `json:"template,omitempty"`
	Language string   `json:"language,omitempty"`
}
