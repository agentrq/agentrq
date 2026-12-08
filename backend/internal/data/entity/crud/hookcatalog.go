// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// HookCatalog is the hooks catalog as one account sees it. Enabled is false
// when the server reads none; Reachable is false when it could not be read.
// Entries is empty in both cases.
type HookCatalog struct {
	Enabled   bool
	Reachable bool
	Entries   []HookCatalogEntry
}

// HookCatalogEntry is one hook the catalog publishes, from its hook.json.
type HookCatalogEntry struct {
	Name        string
	Version     string
	Description string
	Group       string
	Category    string
	// Icon is a data: URI of the hook's SVG or PNG icon, or "".
	Icon   string
	Inputs []HookInput
	Events []HookEvent
	// Setup is how to connect the outside service, when hook.json has it.
	Setup *HookSetup
	// DocsURL is the hook's folder in the catalog, when it can be named.
	DocsURL string
	// ReleaseTag and ReleaseURL name the module released for Version.
	ReleaseTag string
	ReleaseURL string
	// Installed is the hook of this name already on the server for the
	// account, nil when there is none.
	Installed *HookInstalled
}

// HookInstalled is a catalog hook already on the server.
type HookInstalled struct {
	HookID  int64
	Version string
	BuiltIn bool
	// FromCatalog says this catalog installed it, so may upgrade it. One
	// it did not, an upload or a hook shipped with the server, it never
	// replaces.
	FromCatalog bool
}

// HookSetup is the outside service's side of a hook, step by step.
type HookSetup struct {
	Vendor string
	Docs   string
	Steps  []HookSetupStep
}

// HookSetupStep is one step: Text is markdown with bold and code only; Copy
// is a value to copy, with {{url}} and {{input.NAME}} filled in by the page;
// Events the service's own event names to tick; Input the hook input this
// step yields; Template a body template, in Language.
type HookSetupStep struct {
	Text     string
	Copy     string
	Events   []string
	Input    string
	Template string
	Language string
}
