// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "github.com/agentrq/agentrq/backend/addon"

// The kinds of file of the add-ons that an admin can keep on the server, and
// the names of those add-ons, whose data is in other files too.
const (
	teamFileKind    = "team"
	projectFileKind = "project"
	teamsAddOn      = "teams"
	projectsAddOn   = "projects"
)

// ErrExportOff is an export the server's admin switched off.
const ErrExportOff err = "The admin of this server has switched this export off"

// ExportsOff is what the server's admin lets nobody export, as account.exportsOff,
// teamExportsOff and projectExportsOff say.
var ExportsOff ExportSwitches

// ExportSwitches has a switch for each kind of export; on is off.
type ExportSwitches struct{ Accounts, Teams, Projects bool }

// File is whether no file of kind is given out.
func (s ExportSwitches) File(kind string) bool {
	return kind == addon.AccountFileKind && s.Accounts || kind == teamFileKind && s.Teams || kind == projectFileKind && s.Projects
}

// Files are the kinds of file not given out.
func (s ExportSwitches) Files() []string {
	out := []string{}
	for _, kind := range []string{addon.AccountFileKind, teamFileKind, projectFileKind} {
		if s.File(kind) {
			out = append(out, kind)
		}
	}
	return out
}

// AddOns are the add-ons whose data stays out of every file.
func (s ExportSwitches) AddOns() []string {
	var out []string
	if s.Teams {
		out = append(out, teamsAddOn)
	}
	if s.Projects {
		out = append(out, projectsAddOn)
	}
	return out
}
