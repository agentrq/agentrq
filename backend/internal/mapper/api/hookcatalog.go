// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// FromHookCatalogEntityToHTTPResponse renders the hooks catalog.
func FromHookCatalogEntityToHTTPResponse(e entity.HookCatalog) []byte {
	v := view.HookCatalogResponse{Enabled: e.Enabled, Reachable: e.Reachable, Hooks: make([]view.HookCatalogEntry, len(e.Entries))}
	for i, x := range e.Entries {
		h := view.HookCatalogEntry{
			Name: x.Name, Version: x.Version, Description: x.Description, Group: x.Group, Category: x.Category, Icon: x.Icon,
			Inputs: make([]view.HookInput, len(x.Inputs)), Events: make([]view.HookEvent, len(x.Events)),
			DocsURL: x.DocsURL, Release: view.HookRelease{Tag: x.ReleaseTag, URL: x.ReleaseURL},
		}
		for j, in := range x.Inputs {
			h.Inputs[j] = view.HookInput(in)
		}
		for j, ev := range x.Events {
			h.Events[j] = view.HookEvent(ev)
		}
		if s := x.Setup; s != nil {
			h.Setup = &view.HookSetup{Vendor: s.Vendor, Docs: s.Docs, Steps: make([]view.HookSetupStep, len(s.Steps))}
			for j, st := range s.Steps {
				h.Setup.Steps[j] = view.HookSetupStep(st)
			}
		}
		if in := x.Installed; in != nil {
			h.Installed = &view.HookInstalled{HookID: monoflake.ID(in.HookID).String(), Version: in.Version, BuiltIn: in.BuiltIn,
				FromCatalog: in.FromCatalog}
		}
		v.Hooks[i] = h
	}
	b, _ := json.Marshal(v)
	return b
}
